package kube

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/openkubes/ok-fleet/internal/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

// replicaSets is the apps/v1 ReplicaSet collection used for rollout/revision
// observation. It is not a browsable Builtin, only a watched/listed collection.
var replicaSets = resource.Definition{
	GroupVersion: "apps/v1", Plural: "replicasets", ListKind: "ReplicaSetList",
	ItemKind: "ReplicaSet", Namespaced: true,
}

// nodeMetrics is the metrics.k8s.io node-usage collection. It is LIST-only (the
// Metrics API supports no watch); used for live CPU/memory utilization.
var nodeMetrics = resource.Definition{
	GroupVersion: "metrics.k8s.io/v1beta1", Plural: "nodes",
	ListKind: "NodeMetricsList", ItemKind: "NodeMetrics", Namespaced: false,
}

// watchCollections is the exact allowlist of collections the LiveSource may list
// and watch. Events are deliberately excluded here — they are LIST-only (§1) and
// handled by eventRoute.
func watchCollections() []resource.Definition {
	nodes, _ := resource.Nodes.Definition()
	pods, _ := resource.Pods.Definition()
	deployments, _ := resource.Deployments.Definition()
	services, _ := resource.Services.Definition()
	return []resource.Definition{nodes, pods, deployments, replicaSets, services, endpointSlices}
}

// watchAllows is the LiveSource read envelope: the version probe, bounded Events
// LIST only, and bounded LIST or WATCH on the exact collection allowlist. Nothing
// else. Fail-closed.
func (g readPolicy) watchAllows(path, raw string) bool {
	if path == g.routes.version {
		return raw == ""
	}
	if g.eventRoute(path, raw) { // events: list-only (shared with the read client)
		return true
	}
	if g.matchesWatchCollection(nodeMetrics, path) { // node metrics: LIST-only, never watch
		return listQuery(raw)
	}
	for _, d := range watchCollections() {
		if g.matchesWatchCollection(d, path) {
			return listQuery(raw) || watchQuery(raw, d)
		}
	}
	return false
}

// matchesWatchCollection matches only a collection route (cluster-wide, or an
// all-namespaces or single-namespace collection) — never a single-object route.
func (g readPolicy) matchesWatchCollection(d resource.Definition, path string) bool {
	rest, ok := strings.CutPrefix(path, g.origin.Path+definitionRoot(d)+"/")
	if !ok {
		return false
	}
	if rest == d.Plural { // cluster-wide or all-namespaces collection
		return true
	}
	if !d.Namespaced {
		return false
	}
	ns, remaining, scoped := strings.Cut(strings.TrimPrefix(rest, "namespaces/"), "/")
	return strings.HasPrefix(rest, "namespaces/") && scoped && remaining == d.Plural &&
		len(validation.IsDNS1123Label(ns)) == 0
}

// watchQuery accepts only a bounded watch query: watch=true plus a closed set of
// bounded params. Anything else — including sendInitialEvents and
// resourceVersionMatch (WatchList) — is denied, so the classic list+watch surface
// is enforced at the policy layer.
func watchQuery(raw string, d resource.Definition) bool {
	if len(raw) > 3*maxContinuation+320 {
		return false
	}
	q, err := url.ParseQuery(raw)
	if err != nil || q.Encode() != raw {
		return false
	}
	if len(q["watch"]) != 1 || q.Get("watch") != "true" {
		return false
	}
	q.Del("watch")
	if v, ok := q["resourceVersion"]; ok {
		if len(v) != 1 || !validResourceVersion(v[0]) {
			return false
		}
		q.Del("resourceVersion")
	}
	if v, ok := q["timeoutSeconds"]; ok {
		if len(v) != 1 || !validTimeoutSeconds(v[0]) {
			return false
		}
		q.Del("timeoutSeconds")
	}
	if v, ok := q["allowWatchBookmarks"]; ok {
		if len(v) != 1 || v[0] != "true" {
			return false
		}
		q.Del("allowWatchBookmarks")
	}
	if v, ok := q["labelSelector"]; ok {
		if len(v) != 1 || !validSelectorValue(v[0]) {
			return false
		}
		q.Del("labelSelector")
	}
	if v, ok := q["fieldSelector"]; ok {
		pods := d.GroupVersion == "v1" && d.Plural == "pods"
		name, hit := strings.CutPrefix(v[0], "spec.nodeName=")
		if !pods || len(v) != 1 || !hit || len(validation.IsDNS1123Subdomain(name)) != 0 {
			return false
		}
		q.Del("fieldSelector")
	}
	return len(q) == 0
}

func validResourceVersion(s string) bool {
	if s == "" || len(s) > 20 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func validTimeoutSeconds(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n >= 1 && n <= 600 && strconv.Itoa(n) == s
}

func validSelectorValue(s string) bool {
	return s != "" && len(s) <= 256 && !strings.ContainsFunc(s, unicode.IsControl)
}
