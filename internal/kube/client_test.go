package kube

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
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
	guard := versionOnly{endpoint: *u, next: roundTripFunc(func(*http.Request) (*http.Response, error) {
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
