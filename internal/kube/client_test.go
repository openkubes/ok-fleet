package kube

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/openkubes/ok-fleet/internal/resource"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadOnlyVersionEnvelope(t *testing.T) {
	allowed := "https://fixture.invalid:6443/prefix/version"
	u, err := url.Parse(allowed)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	guard := readPolicy{origin: *u, routes: routes{version: u.Path, nodes: "/prefix/api/v1/nodes", deployments: "/prefix/apis/apps/v1/deployments"}, next: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	})}
	for _, test := range []struct {
		name, method, endpoint string
		change                 func(*http.Request)
	}{
		{name: "mutation", method: http.MethodPost, endpoint: allowed},
		{name: "secrets", method: http.MethodGet, endpoint: "https://fixture.invalid:6443/prefix/api/v1/secrets"},
		{name: "query", method: http.MethodGet, endpoint: allowed + "?watch=true"},
		{name: "encoded", method: http.MethodGet, endpoint: "https://fixture.invalid:6443/prefix/%76ersion"},
		{name: "alternate host", method: http.MethodGet, endpoint: "https://different.invalid:6443/prefix/version"},
		{name: "http", method: http.MethodGet, endpoint: "http://fixture.invalid:6443/prefix/version"},
		{name: "override", method: http.MethodGet, endpoint: allowed, change: func(r *http.Request) { r.Host = "other.invalid" }},
		{name: "upgrade", method: http.MethodGet, endpoint: allowed, change: func(r *http.Request) { r.Header.Set("Upgrade", "websocket") }},
		{name: "method override", method: http.MethodGet, endpoint: allowed, change: func(r *http.Request) { r.Header.Set("X-HTTP-Method-Override", "PATCH") }},
		{name: "impersonation", method: http.MethodGet, endpoint: allowed, change: func(r *http.Request) { r.Header.Set("Impersonate-User", "fixture") }},
		{name: "body", method: http.MethodGet, endpoint: allowed, change: func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader("body")) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			req, err := http.NewRequest(test.method, test.endpoint, nil)
			if err != nil {
				t.Fatal(err)
			}
			if test.change != nil {
				test.change(req)
			}
			if _, err := guard.RoundTrip(req); err == nil {
				t.Fatal("request was allowed")
			}
		})
	}
	if calls != 0 {
		t.Fatalf("denied requests reached transport: %d", calls)
	}
	req, err := http.NewRequest(http.MethodGet, allowed, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	if _, err := guard.RoundTrip(req); err != nil || calls != 1 {
		t.Fatalf("GET version = %v with %d transport calls", err, calls)
	}
}

func TestHealthAllowsOnlyBoundedClusterLists(t *testing.T) {
	r := routes{version: "/p/version", nodes: "/p/api/v1/nodes", deployments: "/p/apis/apps/v1/deployments"}
	for _, q := range []string{"", "limit=251", "limit=250&limit=250", "limit=250&watch=true",
		"limit=250&continue=", "continue=%0A&limit=250", "continue=x&fieldSelector=y&limit=250", "limit=250;watch=true"} {
		if r.allows(r.nodes, q) || r.allows(r.deployments, q) {
			t.Fatalf("allowed unexpected query %q", q)
		}
	}
	for _, p := range []string{"/p/api/v1/nodes/fixture", "/p/apis/apps/v1/namespaces/ops/deployments",
		"/p/apis/apps/v1/namespaces/default/deployments", "/p/api/v1/nodes/proxy"} {
		if r.allows(p, "limit=250") {
			t.Fatalf("allowed unexpected route %q", p)
		}
	}
	if !r.allows(r.nodes, "continue=valid%2Btoken%3D&limit=250") || !r.allows(r.deployments, "limit=250") {
		t.Fatal("declared lists should accept bounded pagination")
	}
}

func TestExplorerGuardExactResources(t *testing.T) {
	host, err := url.Parse("https://unit.invalid/p")
	if err != nil {
		t.Fatal(err)
	}
	r := readPolicy{origin: *host, explorer: true, custom: []resource.CustomKey{
		{Group: "fleet.example.test", Version: "v1", Plural: "widgets", Namespaced: true},
	}}
	for _, path := range []string{
		"/p/api/v1/namespaces/ops/secrets", "/p/api/v1/namespaces/ops/pods/demo/log",
		"/p/api/v1/namespaces/ops/pods/demo/exec", "/p/api/v1/namespaces/ops/pods/demo/status",
		"/p/api/v1/namespaces/ops/pods/demo/portforward",
		"/p/apis/networking.k8s.io/v1/namespaces/ops/ingresses/demo/status",
		"/p/apis/networking.k8s.io/v1/ingresses/demo",
		"/p/apis/networking.k8s.io/v1/networkpolicies",
		"/p/apis/fleet.example.test/v2/namespaces/ops/widgets", "/wrong/api/v1/pods",
		"/p/apis/fleet.example.test/v1/widgets/demo", "/p/apis/rbac.authorization.k8s.io/v1/clusterroles",
	} {
		if r.inventoryRoute(path, "") || r.inventoryRoute(path, "limit=250") {
			t.Fatalf("allowed unexpected explorer path %q", path)
		}
	}
	if !r.inventoryRoute("/p/api/v1/pods", "limit=250") || !r.inventoryRoute("/p/api/v1/namespaces/ops/pods/demo", "") ||
		!r.inventoryRoute("/p/apis/fleet.example.test/v1", "") ||
		!r.inventoryRoute("/p/api/v1/namespaces", "limit=250") ||
		!r.inventoryRoute("/p/apis/networking.k8s.io/v1/ingresses", "limit=250") ||
		!r.inventoryRoute("/p/apis/networking.k8s.io/v1/namespaces/ops/ingresses/demo", "") ||
		r.inventoryRoute("/p/api/v1/namespaces/ops/pods/demo", "limit=250") {
		t.Fatal("list, scoped detail or discovery policy did not match contract")
	}
}

func TestMetricsGuardAllowsOnlyReviewedResourceShapes(t *testing.T) {
	host, err := url.Parse("https://unit.invalid/p")
	if err != nil {
		t.Fatal(err)
	}
	g := readPolicy{origin: *host, explorer: true}
	for _, path := range []string{
		"/p/apis/metrics.k8s.io/v1beta1/deployments", "/p/apis/metrics.k8s.io/v1beta1/nodes/node-a",
		"/p/apis/metrics.k8s.io/v1beta1/namespaces/ops/pods/demo/log", "/p/apis/metrics.k8s.io/v1beta2/nodes",
		"/p/apis/metrics.k8s.io/v1beta1/namespaces/Ops/pods", "/p/apis/metrics.k8s.io/v1beta1/pods/demo",
	} {
		if g.metricRoute(path, "") || g.metricRoute(path, "limit=250") {
			t.Fatalf("unexpected metrics route accepted: %s", path)
		}
	}
	if !g.metricRoute("/p/apis/metrics.k8s.io/v1beta1/namespaces/ops/pods/demo", "") ||
		!g.metricRoute("/p/apis/metrics.k8s.io/v1beta1/nodes", "limit=250") ||
		g.metricRoute("/p/apis/metrics.k8s.io/v1beta1/pods", "limit=250&watch=true") {
		t.Fatal("metrics guard does not match the read-only envelope")
	}
}
