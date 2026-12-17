package kube

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

const (
	pageLimit       = "250"
	maxContinuation = 4096
)

type routes struct {
	version, nodes, deployments string
}

// readPolicy guards the reviewed origin and the three exact Run 2 routes.
// It runs outside the credential wrappers.
type readPolicy struct {
	origin url.URL
	routes routes
	next   http.RoundTripper
}

func (g readPolicy) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL
	if req.Method != http.MethodGet || u == nil || u.Opaque != "" || u.User != nil ||
		u.Scheme != g.origin.Scheme || u.Host != g.origin.Host ||
		u.RawPath != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" ||
		req.Host != "" && req.Host != g.origin.Host ||
		req.RequestURI != "" || req.Body != nil && req.Body != http.NoBody ||
		req.Close || len(req.TransferEncoding) != 0 || len(req.Trailer) != 0 ||
		!g.routes.allows(u.Path, u.RawQuery) {
		return nil, errors.New("request outside the read-only fleet policy")
	}
	for name := range req.Header {
		if !strings.EqualFold(name, "Accept") {
			return nil, errors.New("header outside the read-only fleet policy")
		}
	}
	return g.next.RoundTrip(req)
}

func (r routes) allows(path, raw string) bool {
	switch {
	case path == r.version:
		return raw == ""
	case path != r.nodes && path != r.deployments:
		return false
	}
	if len(raw) > 3*maxContinuation+40 {
		return false
	}
	q, err := url.ParseQuery(raw)
	if err != nil || q.Encode() != raw || len(q["limit"]) != 1 || q.Get("limit") != pageLimit {
		return false
	}
	if len(q) == 1 {
		return true
	}
	token := q["continue"]
	return len(q) == 2 && len(token) == 1 && validContinuation(token[0])
}

func validContinuation(token string) bool {
	return token != "" && len(token) <= maxContinuation && !strings.ContainsFunc(token, unicode.IsControl)
}
