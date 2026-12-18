package kube

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func operationMaterial(api *httptest.Server) fleet.Material {
	return fleet.Material{Server: api.URL, Token: "ops-fixture", Namespace: "ops",
		CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw})}
}

func TestLogStreamBoundsOptionsAndCancellation(t *testing.T) {
	closed := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(closed)
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/namespaces/ops/pods/worker/log" ||
			r.Header.Get("Authorization") != "Bearer ops-fixture" || r.URL.RawQuery != "container=main&follow=true&previous=false&tailLines=42&timestamps=true" {
			t.Errorf("unexpected log request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// The API server negotiates a Kubernetes response type before streaming
		// the log body, whose actual Content-Type is text/plain.
		if r.Header.Get("Accept") != "application/json, */*" {
			w.WriteHeader(http.StatusNotAcceptable)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintln(w, strings.Repeat("x", maxLogLine*3))
		fmt.Fprintln(w, "a subsequent line")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var lines []string
	err := StreamLogs(ctx, operationMaterial(server), resource.Key{UID: "uid", Namespace: "ops", Name: "worker"},
		LogOptions{Container: "main", Tail: 42, Follow: true, Timestamps: true}, func(line string) bool {
			lines = append(lines, line)
			if len(lines) == 2 {
				cancel()
			}
			return true
		})
	if err == nil || len(lines) != 2 || !strings.HasSuffix(lines[0], "[line truncated]") || len(lines[0]) > maxLogLine+32 || lines[1] != "a subsequent line" {
		t.Fatalf("unexpected stream result (%d lines): %v", len(lines), err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("stream still open")
	}
}

func TestPodLogErrorsShowHTTPStatusWithoutServerContent(t *testing.T) {
	const remoteMessage = "\x1b]0;fixture-title-injection\a"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, remoteMessage)
	}))
	defer server.Close()
	err := StreamLogs(t.Context(), operationMaterial(server), resource.Key{UID: "uid", Namespace: "ops", Name: "worker"},
		LogOptions{Container: "main", Tail: 10}, func(line string) bool {
			t.Errorf("HTTP error body reached the log renderer: %q", line)
			return false
		})
	if err == nil || err.Error() != "Pod logs: Unexpected response (HTTP 400)" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOperationsReadPolicyAndAuthorization(t *testing.T) {
	var rejected atomic.Int32
	sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { rejected.Add(1) }))
	defer sink.Close()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer ops-fixture" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/v1/events":
			w.WriteHeader(http.StatusForbidden)
		case "/api/v1/namespaces/ops/events":
			if r.URL.Query().Get("fieldSelector") != "involvedObject.uid=pod-1" {
				t.Error("wrong resource correlation")
			}
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"EventList","items":[
			{"metadata":{"namespace":"ops"},"involvedObject":{"uid":"pod-1","name":"worker"},"type":"Warning","reason":"FailedScheduling","message":"fixture","reportingComponent":"scheduler","series":{"count":3,"lastObservedTime":"2026-01-02T03:04:05.123456Z"}},
			{"metadata":{"namespace":"ops"},"involvedObject":{"uid":"replaced","name":"worker"},"type":"Normal"}]}`)
		case "/api/v1/namespaces/ops/pods/worker/log":
			if r.URL.Query().Get("previous") != "true" {
				t.Error("expected previous logs")
			}
			w.Header().Set("Location", sink.URL)
			w.WriteHeader(http.StatusTemporaryRedirect)
		default:
			t.Errorf("unexpected route %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	material := operationMaterial(api)
	c, err := New(material)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	events := c.Events(t.Context(), "ops", "pod-1")
	if events.State != Responded || len(events.Items) != 1 || events.Items[0].Count != 3 || events.Items[0].Reason != "FailedScheduling" || events.Items[0].Source != "scheduler" {
		t.Fatalf("wrong events: %+v", events)
	}
	if got := c.Events(t.Context(), "", ""); got.State != Forbidden {
		t.Fatalf("expected RBAC denial: %+v", got)
	}
	err = StreamLogs(t.Context(), material, resource.Key{UID: "pod-1", Namespace: "ops", Name: "worker"}, LogOptions{Container: "main", Tail: 10, Previous: true}, func(string) bool { return true })
	if err == nil || err.Error() != "Pod logs: Redirect rejected (HTTP 307)" || rejected.Load() != 0 {
		t.Fatalf("redirect behavior: %v, %d", err, rejected.Load())
	}
	guard := readPolicy{origin: c.endpoint, explorer: true, logsOnly: false, next: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("disallowed operation reached transport")
		return nil, nil
	})}
	for _, request := range []struct{ method, path string }{
		{"GET", "/api/v1/namespaces/ops/pods/worker/portforward"},
		{"POST", "/api/v1/namespaces/ops/pods/worker/portforward"},
		{"GET", "/api/v1/namespaces/ops/pods/worker/exec"},
		{"GET", "/api/v1/namespaces/ops/pods/worker/log?container=main&follow=true&previous=false&tailLines=2&timestamps=false"},
		{"GET", "/api/v1/events?limit=250&watch=true"},
		{"DELETE", "/api/v1/namespaces/ops/pods/worker"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), request.method, api.URL+request.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := guard.RoundTrip(req); err == nil {
			t.Errorf("allowed %s", request.path)
		}
	}
}

func TestServiceForwardResolvesNamedTCPAndRevalidatesID(t *testing.T) {
	var replaced atomic.Bool
	pod := `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"worker","uid":"pod-1","namespace":"ops","labels":{"app":"demo"}},"status":{"phase":"Running"},"spec":{"containers":[{"name":"main","ports":[{"name":"tcp-web","containerPort":8080,"protocol":"TCP"},{"name":"datagram","containerPort":4444,"protocol":"UDP"}]}]}}`
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer ops-fixture" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/api/v1/namespaces/ops/services/demo":
			fmt.Fprint(w, `{"kind":"Service","apiVersion":"v1","metadata":{"name":"demo","uid":"svc-1","namespace":"ops"},"spec":{"selector":{"app":"demo"},"ports":[{"name":"http","port":80,"targetPort":"tcp-web","protocol":"TCP"},{"name":"udp","port":53,"targetPort":"datagram","protocol":"UDP"}]}}`)
		case "/api/v1/namespaces/ops/pods":
			other := strings.NewReplacer("\"name\":\"worker\"", "\"name\":\"other\"", "pod-1", "pod-2", "\"demo\"", "\"unrelated\"").Replace(pod)
			fmt.Fprintf(w, `{"kind":"PodList","apiVersion":"v1","items":[%s,%s]}`, pod, other)
		case "/api/v1/namespaces/ops/pods/worker":
			if replaced.Load() {
				fmt.Fprint(w, strings.Replace(pod, "pod-1", "replacement", 1))
			} else {
				fmt.Fprint(w, pod)
			}
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	c, err := New(operationMaterial(api))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	key := resource.Key{UID: "svc-1", Namespace: "ops", Name: "demo"}
	options, err := c.ForwardOptions(t.Context(), resource.Services, key)
	if err != nil || len(options.Choices) != 1 {
		t.Fatalf("resolution %+v: %v", options, err)
	}
	choice := options.Choices[0]
	if choice.Pod.UID != "pod-1" || choice.Port != 8080 || choice.ServicePort != 80 {
		t.Fatalf("bad choice: %+v", choice)
	}
	if err := c.ConfirmForward(t.Context(), resource.Services, key, choice); err != nil {
		t.Fatal(err)
	}
	replaced.Store(true)
	if err := c.ConfirmForward(t.Context(), resource.Services, key, choice); err == nil || err.Error() != string(Replaced) {
		t.Fatalf("replacement was accepted: %v", err)
	}
}
