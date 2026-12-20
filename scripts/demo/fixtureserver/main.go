// Command fixtureserver serves simulated, read-only Kubernetes API fixtures on
// loopback (HTTPS with HTTP/2, like a real API server) for the README demo.
// It answers GET only; LIST and GET come from a JSON file, WATCH streams are
// held open without events.
//
// Usage: fixtureserver -fixtures f.json -cert c.pem -key k.pem -log requests.log
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
)

type object = map[string]any

var kinds = map[string]string{
	"nodes": "Node", "pods": "Pod", "services": "Service", "namespaces": "Namespace", "events": "Event",
	"deployments": "Deployment", "replicasets": "ReplicaSet", "endpointslices": "EndpointSlice",
	"virtualmachines": "VirtualMachine", "virtualmachineinstances": "VirtualMachineInstance",
	"kubevirts": "KubeVirt", "clusterpolicies": "ClusterPolicy",
}

// Collections every cluster has, served empty when the fixture has no items.
var core = map[string]bool{
	"/api/v1/nodes": true, "/api/v1/pods": true, "/api/v1/services": true, "/api/v1/namespaces": true,
	"/api/v1/events": true, "/apis/apps/v1/deployments": true, "/apis/apps/v1/replicasets": true,
	"/apis/discovery.k8s.io/v1/endpointslices": true, "/apis/metrics.k8s.io/v1beta1/nodes": true,
	"/apis/metrics.k8s.io/v1beta1/pods": true,
}

func main() {
	fixtures := flag.String("fixtures", "", "fixture JSON")
	cert := flag.String("cert", "", "TLS certificate")
	key := flag.String("key", "", "TLS key")
	logPath := flag.String("log", "", "request log")
	flag.Parse()

	data, err := os.ReadFile(*fixtures)
	if err != nil {
		log.Fatal(err)
	}
	var clusters map[string]map[string][]object
	if err := json.Unmarshal(data, &clusters); err != nil {
		log.Fatal(err)
	}
	reqLog, err := os.Create(*logPath)
	if err != nil {
		log.Fatal(err)
	}
	var mu sync.Mutex
	done := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fmt.Fprintf(reqLog, "%s %s\n", r.Method, r.URL.RequestURI())
		mu.Unlock()
		if r.Method != http.MethodGet {
			http.Error(w, "read-only fixture", http.StatusMethodNotAllowed)
			return
		}
		name, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		store, ok := clusters[name]
		if !ok {
			notFound(w)
			return
		}
		if r.URL.Query().Get("watch") == "true" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-done:
			}
			return
		}
		serve(w, r, store, "/"+rest)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(ln.Addr().(*net.TCPAddr).Port)
	srv := &http.Server{Handler: handler}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() { <-sig; close(done); srv.Close() }()
	if err := srv.ServeTLS(ln, *cert, *key); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func serve(w http.ResponseWriter, r *http.Request, store map[string][]object, path string) {
	if path == "/version" {
		writeJSON(w, object{"major": "1", "minor": "34", "gitVersion": "v1.34.2", "platform": "linux/amd64"})
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	var root []string
	switch {
	case len(parts) >= 2 && parts[0] == "api":
		root = parts[:2]
	case len(parts) >= 3 && parts[0] == "apis":
		root = parts[:3]
	default:
		notFound(w)
		return
	}
	rest := parts[len(root):]
	namespace, name := "", ""
	if len(rest) >= 3 && rest[0] == "namespaces" {
		namespace, rest = rest[1], rest[2:]
	} else if len(rest) == 2 && rest[0] == "namespaces" { // a Namespace object
		name, rest = rest[1], rest[:1]
	}
	if len(rest) == 2 {
		name, rest = rest[1], rest[:1]
	}
	if len(rest) != 1 {
		notFound(w)
		return
	}
	collection := "/" + strings.Join(append(append([]string{}, root...), rest[0]), "/")
	items, known := store[collection]
	if !known && !core[collection] {
		notFound(w)
		return
	}
	selector := r.URL.Query().Get("labelSelector")
	out := []object{}
	for _, o := range items {
		md, _ := o["metadata"].(map[string]any)
		if namespace != "" && md["namespace"] != namespace {
			continue
		}
		if name != "" && md["name"] != name {
			continue
		}
		if !matches(md, selector) {
			continue
		}
		out = append(out, o)
	}
	if name != "" {
		if len(out) == 0 {
			notFound(w)
			return
		}
		writeJSON(w, out[0])
		return
	}
	kind := kinds[rest[0]]
	if root[1] == "metrics.k8s.io" {
		kind += "Metrics"
	}
	writeJSON(w, object{"apiVersion": strings.Join(root[1:], "/"), "kind": kind + "List",
		"metadata": object{"resourceVersion": "100"}, "items": out})
}

func matches(md map[string]any, selector string) bool {
	labels, _ := md["labels"].(map[string]any)
	for _, term := range strings.Split(selector, ",") {
		if term == "" {
			continue
		}
		if k, v, ok := strings.Cut(term, "!="); ok {
			if labels[k] == v {
				return false
			}
		} else if k, v, ok := strings.Cut(strings.Replace(term, "==", "=", 1), "="); ok {
			if labels[k] != v {
				return false
			}
		} else if _, ok := labels[term]; !ok {
			return false
		}
	}
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(object{"kind": "Status", "apiVersion": "v1", "status": "Failure",
		"reason": "NotFound", "code": 404})
}
