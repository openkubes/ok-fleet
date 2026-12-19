package kube

import (
	"net/url"
	"slices"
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

// podMetrics is the metrics.k8s.io Pod-usage collection. The watcher may LIST it
// only with the exact virt-launcher label selector (launcherSelector): launcher
// resource usage for the VM views, never Pod usage in general.
var podMetrics = resource.Definition{
	GroupVersion: "metrics.k8s.io/v1beta1", Plural: "pods",
	ListKind: "PodMetricsList", ItemKind: "PodMetrics", Namespaced: true,
}

// LauncherSelector selects KubeVirt virt-launcher Pods.
const LauncherSelector = "kubevirt.io=virt-launcher"

// KubeVirt VirtualMachines and VirtualMachineInstances (read-only list+watch).
var (
	VirtualMachines = resource.Definition{
		GroupVersion: "kubevirt.io/v1", Plural: "virtualmachines",
		ListKind: "VirtualMachineList", ItemKind: "VirtualMachine", Namespaced: true,
	}
	VirtualMachineInstances = resource.Definition{
		GroupVersion: "kubevirt.io/v1", Plural: "virtualmachineinstances",
		ListKind: "VirtualMachineInstanceList", ItemKind: "VirtualMachineInstance", Namespaced: true,
	}
	PodMetrics = podMetrics
	// KubeVirts locates KubeVirt installations (the virt-handler namespace).
	// LIST only; the cluster-scoped KubeVirt CR is installer-controlled.
	KubeVirts = resource.Definition{
		GroupVersion: "kubevirt.io/v1", Plural: "kubevirts",
		ListKind: "KubeVirtList", ItemKind: "KubeVirt", Namespaced: true,
	}
)

// ClusterPolicies are NVIDIA GPU Operator installations (cluster-scoped,
// admin-created); their status names the operator namespace, a trust anchor for
// the DCGM exporter. LIST only.
var ClusterPolicies = resource.Definition{
	GroupVersion: "nvidia.com/v1", Plural: "clusterpolicies",
	ListKind: "ClusterPolicyList", ItemKind: "ClusterPolicy", Namespaced: false,
}

// Exporter identifies a GPU metrics exporter reachable through the Pod proxy.
type Exporter struct {
	Scheme, Port, NamePart string // the Pod name must contain NamePart
}

var (
	// DCGM is the NVIDIA DCGM exporter (plain HTTP metrics on 9400).
	DCGM = Exporter{Scheme: "http", Port: "9400", NamePart: "dcgm-exporter"}
	// HAMiMonitor is the HAMi device plugin's vGPU monitor (9394).
	HAMiMonitor = Exporter{Scheme: "http", Port: "9394", NamePart: "hami-device-plugin"}
	exporters   = []Exporter{DCGM, HAMiMonitor}
)

// ExporterPath is the policy-allowed proxy path of one exporter Pod.
func ExporterPath(e Exporter, namespace, pod string) (string, bool) {
	if !slices.Contains(exporters, e) || len(validation.IsDNS1123Label(namespace)) != 0 ||
		!strings.Contains(pod, e.NamePart) || len(validation.IsDNS1123Subdomain(pod)) != 0 {
		return "", false
	}
	return "/api/v1/namespaces/" + namespace + "/pods/" + e.Scheme + ":" + pod + ":" + e.Port + "/proxy/metrics", true
}

// exporterRoute matches exactly an ExporterPath of a known exporter.
func (g readPolicy) exporterRoute(path string) bool {
	rest, ok := strings.CutPrefix(path, g.origin.Path+"/api/v1/namespaces/")
	if !ok {
		return false
	}
	ns, rest, ok := strings.Cut(rest, "/pods/")
	if !ok {
		return false
	}
	for _, e := range exporters {
		target, found := strings.CutSuffix(rest, ":"+e.Port+"/proxy/metrics")
		if pod, scheme := strings.CutPrefix(target, e.Scheme+":"); found && scheme {
			if p, ok := ExporterPath(e, ns, pod); ok && g.origin.Path+p == path {
				return true
			}
		}
	}
	return false
}

// virt-handler metrics are reached only through the API server Pod proxy, on the
// standard KubeVirt metrics port, for Pods named like the virt-handler DaemonSet.
const (
	handlerPrefix = "virt-handler-"
	handlerPort   = "8443"
)

// watchCollections is the exact allowlist of collections the LiveSource may list
// and watch. Events are deliberately excluded here — they are LIST-only (§1) and
// handled by eventRoute.
func watchCollections() []resource.Definition {
	nodes, _ := resource.Nodes.Definition()
	pods, _ := resource.Pods.Definition()
	deployments, _ := resource.Deployments.Definition()
	services, _ := resource.Services.Definition()
	return []resource.Definition{nodes, pods, deployments, replicaSets, services, endpointSlices,
		VirtualMachines, VirtualMachineInstances}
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
	if path == g.origin.Path+definitionRoot(podMetrics)+"/"+podMetrics.Plural { // launcher usage: LIST-only
		return launcherQuery(raw)
	}
	if path == g.origin.Path+definitionRoot(KubeVirts)+"/"+KubeVirts.Plural { // installations: LIST-only
		return listQuery(raw)
	}
	if path == g.origin.Path+definitionRoot(ClusterPolicies)+"/"+ClusterPolicies.Plural { // GPU Operator: LIST-only
		return listQuery(raw)
	}
	if g.exporterRoute(path) {
		return raw == ""
	}
	if g.handlerMetricsRoute(path) {
		return raw == ""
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

// launcherQuery accepts a bounded LIST carrying exactly the virt-launcher label
// selector, plus an optional continuation token.
func launcherQuery(raw string) bool {
	if len(raw) > 3*maxContinuation+320 {
		return false
	}
	q, err := url.ParseQuery(raw)
	if err != nil || q.Encode() != raw || len(q["labelSelector"]) != 1 || q.Get("labelSelector") != LauncherSelector {
		return false
	}
	q.Del("labelSelector")
	return listQuery(q.Encode())
}

// handlerMetricsRoute matches exactly
// /api/v1/namespaces/<ns>/pods/https:virt-handler-<suffix>:8443/proxy/metrics.
func (g readPolicy) handlerMetricsRoute(path string) bool {
	rest, ok := strings.CutPrefix(path, g.origin.Path+"/api/v1/namespaces/")
	if !ok {
		return false
	}
	ns, rest, ok := strings.Cut(rest, "/pods/https:")
	if !ok || len(validation.IsDNS1123Label(ns)) != 0 {
		return false
	}
	pod, ok := strings.CutSuffix(rest, ":"+handlerPort+"/proxy/metrics")
	return ok && strings.HasPrefix(pod, handlerPrefix) && len(validation.IsDNS1123Subdomain(pod)) == 0
}

// HandlerMetricsPath is the policy-allowed proxy path of one virt-handler Pod.
func HandlerMetricsPath(namespace, pod string) (string, bool) {
	if len(validation.IsDNS1123Label(namespace)) != 0 || !strings.HasPrefix(pod, handlerPrefix) ||
		len(validation.IsDNS1123Subdomain(pod)) != 0 {
		return "", false
	}
	return "/api/v1/namespaces/" + namespace + "/pods/https:" + pod + ":" + handlerPort + "/proxy/metrics", true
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
