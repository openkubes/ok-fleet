package kube

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func watcherPolicy(t *testing.T, next http.RoundTripper) readPolicy {
	t.Helper()
	u, err := url.Parse("https://unit.invalid")
	if err != nil {
		t.Fatal(err)
	}
	return readPolicy{origin: *u, routes: routes{version: "/version"}, watcher: true, next: next}
}

func enc(v url.Values) string { return v.Encode() }

func TestWatchPolicyAllowsOnlyBoundedListAndWatch(t *testing.T) {
	g := watcherPolicy(t, nil)

	watch := enc(url.Values{"watch": {"true"}, "allowWatchBookmarks": {"true"}, "timeoutSeconds": {"300"}})
	for _, c := range []struct{ path, raw string }{
		{"/version", ""},
		{"/api/v1/pods", "limit=250"},
		{"/api/v1/pods", enc(url.Values{"limit": {"250"}, "continue": {"abc"}})},
		{"/api/v1/namespaces/ops/pods", "limit=250"},
		{"/api/v1/pods", watch},
		{"/api/v1/pods", enc(url.Values{"watch": {"true"}, "allowWatchBookmarks": {"true"}, "timeoutSeconds": {"300"}, "resourceVersion": {"100"}, "fieldSelector": {"spec.nodeName=node-1"}})},
		{"/api/v1/nodes", watch},
		{"/apis/apps/v1/deployments", watch},
		{"/apis/apps/v1/replicasets", watch},
		{"/apis/discovery.k8s.io/v1/namespaces/ops/endpointslices", watch},
		{"/api/v1/events", "limit=250"},                     // events: bounded LIST allowed
		{"/apis/metrics.k8s.io/v1beta1/nodes", "limit=250"}, // node metrics: bounded LIST allowed
		{"/apis/metrics.k8s.io/v1beta1/nodes", ""},          // node metrics: bare LIST allowed
	} {
		if !g.allows(c.path, c.raw) {
			t.Errorf("should allow %s?%s", c.path, c.raw)
		}
	}

	for _, c := range []struct{ path, raw string }{
		{"/api/v1/secrets", watch},
		{"/api/v1/configmaps", watch},
		{"/api/v1/pods/foo", ""},              // single object, not a collection
		{"/apis/apps/v1/replicasets/foo", ""}, // single object
		{"/api/v1/pods", enc(url.Values{"watch": {"true"}, "sendInitialEvents": {"true"}, "resourceVersionMatch": {"NotOlderThan"}, "allowWatchBookmarks": {"true"}})}, // WatchList denied
		{"/api/v1/pods", enc(url.Values{"watch": {"true"}, "resourceVersionMatch": {"Exact"}})},
		{"/api/v1/pods", enc(url.Values{"watch": {"true"}, "fieldSelector": {"metadata.name=foo"}})},
		{"/apis/apps/v1/deployments", enc(url.Values{"watch": {"true"}, "fieldSelector": {"spec.nodeName=x"}})}, // fieldSelector pods-only
		{"/api/v1/pods", enc(url.Values{"watch": {"true"}, "timeoutSeconds": {"601"}})},
		{"/api/v1/pods", "watch=false"},
		{"/api/v1/pods", "limit=100"},
		{"/api/v1/events", watch},                          // events WATCH denied (list-only)
		{"/apis/metrics.k8s.io/v1beta1/nodes", watch},      // node metrics WATCH denied (list-only)
		{"/apis/metrics.k8s.io/v1beta1/pods", "limit=250"}, // pod metrics not in the watcher allowlist
	} {
		if g.allows(c.path, c.raw) {
			t.Errorf("should deny %s?%s", c.path, c.raw)
		}
	}
}

func TestWatchPolicyRejectsNonGetAndHeaders(t *testing.T) {
	calls := 0
	g := watcherPolicy(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	}))
	endpoint := "https://unit.invalid/api/v1/pods?" + enc(url.Values{"watch": {"true"}, "allowWatchBookmarks": {"true"}, "timeoutSeconds": {"300"}})

	post, _ := http.NewRequest(http.MethodPost, endpoint, nil)
	post.Header.Set("Accept", "application/json")
	if _, err := g.RoundTrip(post); err == nil {
		t.Fatal("POST watch should be rejected")
	}
	bad, _ := http.NewRequest(http.MethodGet, endpoint, nil)
	bad.Header.Set("Accept", "application/json")
	bad.Header.Set("X-Extra", "1")
	if _, err := g.RoundTrip(bad); err == nil {
		t.Fatal("extra header should be rejected")
	}
	ok, _ := http.NewRequest(http.MethodGet, endpoint, nil)
	ok.Header.Set("Accept", "application/json")
	if _, err := g.RoundTrip(ok); err != nil || calls != 1 {
		t.Fatalf("GET watch = %v with %d transport calls", err, calls)
	}
}

// fakeAPI emulates the minimal apiserver surface the spike exercises.
func fakeAPI(t *testing.T, watchMode *string) *httptest.Server {
	t.Helper()
	pod := func(name, rv string, pad int) map[string]any {
		meta := map[string]any{"name": name, "namespace": "shop", "uid": name + "-uid", "resourceVersion": rv}
		if pad > 0 {
			meta["annotations"] = map[string]any{"x": strings.Repeat("x", pad)}
		}
		return map[string]any{"metadata": meta}
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/version":
			json.NewEncoder(w).Encode(map[string]any{"gitVersion": "v1.37.4"})
		case r.URL.Path == "/api/v1/pods" && q.Get("watch") != "true":
			if q.Get("continue") == "" {
				json.NewEncoder(w).Encode(map[string]any{
					"metadata": map[string]any{"resourceVersion": "100", "continue": "c1"},
					"items":    []any{pod("a", "1", 0)},
				})
			} else {
				json.NewEncoder(w).Encode(map[string]any{
					"metadata": map[string]any{"resourceVersion": "100"},
					"items":    []any{pod("b", "2", 0)},
				})
			}
		case r.URL.Path == "/api/v1/pods" && q.Get("watch") == "true":
			fl, _ := w.(http.Flusher)
			ev := json.NewEncoder(w)
			if *watchMode == "expired" {
				ev.Encode(map[string]any{"type": "ERROR", "object": map[string]any{"kind": "Status", "reason": "Expired", "code": 410}})
				return
			}
			ev.Encode(map[string]any{"type": "ADDED", "object": pod("c", "103", 0)})
			ev.Encode(map[string]any{"type": "ADDED", "object": pod("big", "104", 300*1024)}) // over per-object budget
			if fl != nil {
				fl.Flush()
			}
			ev.Encode(map[string]any{"type": "BOOKMARK", "object": map[string]any{"metadata": map[string]any{"resourceVersion": "105"}}})
		default:
			t.Errorf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newSpikeClient(t *testing.T, srv *httptest.Server) *WatchClient {
	t.Helper()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	wc, err := NewWatchClient(fleet.Material{Server: srv.URL, Namespace: "default", Token: "t", CA: ca})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wc.Close)
	return wc
}

func TestSpikeListPaginatesAndTakesRVFromFirstPage(t *testing.T) {
	mode := "stream"
	wc := newSpikeClient(t, fakeAPI(t, &mode))
	d, _ := resource.Pods.Definition()

	var items []string
	rv, complete, state := wc.List(context.Background(), d, "", 10, 1000, func(raw json.RawMessage) error {
		items = append(items, objectRV(raw)) // use rv field as a proxy to confirm decode
		return nil
	})
	if state != Responded || !complete {
		t.Fatalf("list state=%v complete=%v", state, complete)
	}
	if rv != "100" {
		t.Fatalf("list rv = %q, want 100 (first page)", rv)
	}
	if len(items) != 2 {
		t.Fatalf("want 2 paginated items, got %d", len(items))
	}
}

func TestSpikeListItemBudgetTruncatesIncomplete(t *testing.T) {
	mode := "stream"
	wc := newSpikeClient(t, fakeAPI(t, &mode))
	d, _ := resource.Pods.Definition()
	n := 0
	_, complete, state := wc.List(context.Background(), d, "", 10, 1, func(json.RawMessage) error { n++; return nil })
	if state != Responded || complete {
		t.Fatalf("expected incomplete truncation, state=%v complete=%v", state, complete)
	}
	if n != 1 {
		t.Fatalf("item budget should cap at 1, got %d", n)
	}
}

func TestSpikeWatchStreamsBookmarkAndDropsOversized(t *testing.T) {
	mode := "stream"
	wc := newSpikeClient(t, fakeAPI(t, &mode))
	d, _ := resource.Pods.Definition()

	var types []string
	rv, state := wc.Watch(context.Background(), d, "", "100", 300, func(evType string, _ json.RawMessage) error {
		types = append(types, evType)
		return nil
	})
	if state != Responded {
		t.Fatalf("watch state = %v, want Responded (clean close)", state)
	}
	if rv != "105" {
		t.Fatalf("watch rv = %q, want 105 (bookmark)", rv)
	}
	if len(types) != 1 || types[0] != "ADDED" {
		t.Fatalf("want exactly one applied ADDED (oversized dropped), got %v", types)
	}
}

func TestSpikeWatchExpiredTriggersRelist(t *testing.T) {
	mode := "expired"
	wc := newSpikeClient(t, fakeAPI(t, &mode))
	d, _ := resource.Pods.Definition()
	_, state := wc.Watch(context.Background(), d, "", "1", 300, func(string, json.RawMessage) error { return nil })
	if state != Expired {
		t.Fatalf("watch state = %v, want Expired (410 -> relist)", state)
	}
}
