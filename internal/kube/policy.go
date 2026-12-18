package kube

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/openkubes/ok-fleet/internal/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	pageLimit       = "250"
	maxContinuation = 4096
)

type routes struct {
	version, nodes, deployments string
}

// readPolicy guards the configured origin and exact read routes.
// It runs outside the credential wrappers.
type readPolicy struct {
	origin   url.URL
	routes   routes
	next     http.RoundTripper
	explorer bool
	logsOnly bool
	watcher  bool
	custom   []resource.CustomKey
}

func (g readPolicy) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL
	if req.Method != http.MethodGet || u == nil || u.Opaque != "" || u.User != nil ||
		u.Scheme != g.origin.Scheme || u.Host != g.origin.Host ||
		u.RawPath != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" ||
		req.Host != "" && req.Host != g.origin.Host ||
		req.RequestURI != "" || req.Body != nil && req.Body != http.NoBody ||
		req.Close || len(req.TransferEncoding) != 0 || len(req.Trailer) != 0 ||
		!g.allows(u.Path, u.RawQuery) {
		return nil, errors.New("request outside the read-only fleet policy")
	}
	for name := range req.Header {
		if !strings.EqualFold(name, "Accept") {
			return nil, errors.New("header outside the read-only fleet policy")
		}
	}
	return g.next.RoundTrip(req)
}

func (g readPolicy) allows(path, raw string) bool {
	if g.logsOnly {
		return g.logRoute(path, raw)
	}
	if g.watcher {
		return g.watchAllows(path, raw)
	}
	return g.routes.allows(path, raw) || g.explorer &&
		(g.inventoryRoute(path, raw) || g.metricRoute(path, raw) || g.eventRoute(path, raw))
}

func (r routes) allows(path, raw string) bool {
	switch {
	case path == r.version:
		return raw == ""
	case path != r.nodes && path != r.deployments:
		return false
	}
	return listQuery(raw)
}

func listQuery(raw string) bool { return inventoryQuery(raw, false) }

func inventoryQuery(raw string, pods bool) bool {
	if len(raw) > 3*maxContinuation+320 {
		return false
	}
	q, err := url.ParseQuery(raw)
	if err != nil || q.Encode() != raw || len(q["limit"]) != 1 || q.Get("limit") != pageLimit {
		return false
	}
	q.Del("limit")
	if token, found := q["continue"]; found {
		if len(token) != 1 || !validContinuation(token[0]) {
			return false
		}
		q.Del("continue")
	}
	if len(q) == 0 {
		return true
	}
	sel := q["fieldSelector"]
	if !pods || len(q) != 1 || len(sel) != 1 {
		return false
	}
	name, ok := strings.CutPrefix(sel[0], "spec.nodeName=")
	return ok && len(validation.IsDNS1123Subdomain(name)) == 0
}

func validContinuation(token string) bool {
	return token != "" && len(token) <= maxContinuation && !strings.ContainsFunc(token, unicode.IsControl)
}

func (g readPolicy) inventoryRoute(path, query string) bool {
	if listQuery(query) && g.matchesCollection(endpointSlices, path, query) {
		return true
	}
	for _, kind := range resource.Builtins() {
		d, _ := kind.Definition()
		if g.matchesCollection(d, path, query) {
			return true
		}
	}
	for _, key := range g.custom {
		d := (resource.CustomType{Key: key}).Definition()
		if g.matchesCollection(d, path, query) || path == g.origin.Path+definitionRoot(d) && query == "" {
			return true
		}
	}
	return false
}

func (g readPolicy) matchesCollection(d resource.Definition, path, query string) bool {
	rest, found := strings.CutPrefix(path, g.origin.Path+definitionRoot(d)+"/")
	if !found {
		return false
	}
	pods := d.GroupVersion == "v1" && d.Plural == "pods"
	if d.Namespaced {
		if rest == d.Plural {
			return inventoryQuery(query, pods)
		}
		ns, remaining, scoped := strings.Cut(strings.TrimPrefix(rest, "namespaces/"), "/")
		if !strings.HasPrefix(rest, "namespaces/") || !scoped || len(validation.IsDNS1123Label(ns)) != 0 {
			return false
		}
		rest = remaining
	}
	if rest == d.Plural {
		return inventoryQuery(query, pods)
	}
	name, get := strings.CutPrefix(rest, d.Plural+"/")
	return get && len(validation.IsDNS1123Subdomain(name)) == 0 && query == ""
}
