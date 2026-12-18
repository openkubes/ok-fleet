package app_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/forwarding"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func TestLogsUseSeparateConnectionAndCancelWithSession(t *testing.T) {
	streamClosed := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer ops-token" {
			t.Errorf("wrong method or account for %s", r.URL)
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/api/v1/namespaces/ops/pods/worker":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Pod","metadata":{"uid":"p1","namespace":"ops","name":"worker"},"spec":{"containers":[{"name":"main"}]}}`)
		case "/api/v1/namespaces/ops/pods/worker/log":
			defer close(streamClosed)
			fmt.Fprintln(w, "a line from the worker")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/version":
			writeVersion(w)
		default:
			t.Errorf("unexpected route %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	path := withSource(t, dir, "ops.yaml", server.URL, serverCA(server), "    token: ops-token")
	before := inventory(t, dir)
	catalog := discover(t, path)
	session := openSession(t, catalog, catalog.Search("")[0])
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	lines := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- session.Logs(ctx, resource.Key{UID: "p1", Namespace: "ops", Name: "worker"},
			kube.LogOptions{Container: "main", Tail: 10, Follow: true}, func(line string) bool { lines <- line; return true })
	}()
	select {
	case line := <-lines:
		if line != "a line from the worker" {
			t.Fatalf("incorrect log line %q", line)
		}
	case <-ctx.Done():
		t.Fatal("did not receive live logs")
	}
	if result, err := session.Probe(ctx); err != nil || result.State != kube.Responded {
		t.Fatalf("follow blocked inventory: %+v %v", result, err)
	}
	session.Close()
	select {
	case <-streamClosed:
	case <-ctx.Done():
		t.Fatal("server log connection did not close")
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("log worker did not exit")
	}
	if !maps.Equal(before, inventory(t, dir)) {
		t.Fatal("operation changed the kubeconfig")
	}
}

func TestReplacedPodNeverOpensLogOrForwardStream(t *testing.T) {
	var streams atomic.Int32
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/namespaces/ops/pods/worker" {
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Pod","metadata":{"uid":"replacement","namespace":"ops","name":"worker"},"status":{"phase":"Running"},"spec":{"containers":[{"name":"main"}]}}`)
			return
		}
		streams.Add(1)
		w.WriteHeader(403)
	}))
	t.Cleanup(api.Close)
	path := withSource(t, t.TempDir(), "ops.yaml", api.URL, serverCA(api), "    token: ops-token")
	catalog := discover(t, path)
	session := openSession(t, catalog, catalog.Search("")[0])
	pod := resource.Key{UID: "original", Namespace: "ops", Name: "worker"}
	err := session.Logs(t.Context(), pod, kube.LogOptions{Container: "main", Tail: 10}, func(string) bool { t.Error("unexpected logs"); return false })
	if err == nil || err.Error() != string(kube.Replaced) {
		t.Fatalf("wrong log result %v", err)
	}
	var manager forwarding.Manager
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err := session.StartForward(ctx, &manager, resource.Pods, pod, kube.ForwardChoice{Pod: pod, Port: 8080}, 0); err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	timer := time.NewTicker(5 * time.Millisecond)
	defer timer.Stop()
	for {
		status := manager.Snapshot()[0]
		if status.State == "Failed" {
			if !strings.Contains(status.Reason, string(kube.Replaced)) || streams.Load() != 0 {
				t.Fatalf("wrong forwarding result %+v", status)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("replacement was not rejected: %+v", status)
		case <-timer.C:
		}
	}
}
