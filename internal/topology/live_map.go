package topology

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/metrics"
)

// live_map decodes the minimal fields the topology view needs from raw watch/list
// objects into small records, and composes them into a ClusterView. It decodes
// only the fields it uses (not full k8s types), keeping ingest light and bounded.

type metaJSON struct {
	UID               string            `json:"uid"`
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace"`
	DeletionTimestamp *string           `json:"deletionTimestamp"`
	Labels            map[string]string `json:"labels"`
	Annotations       map[string]string `json:"annotations"`
	CreationTimestamp string            `json:"creationTimestamp"`
	OwnerReferences   []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		UID  string `json:"uid"`
	} `json:"ownerReferences"`
}

type nodeRec struct {
	name            string
	roles           []string
	ready, cordoned bool
	allocCPU        string // status.allocatable.cpu, verbatim quantity
	allocMem        string // status.allocatable.memory, verbatim quantity
	providerID      string // spec.providerID (e.g. kubevirt://<VM name>)
	// GPU facts (GPU topology): extended-resource capacity and allocatable,
	// NVIDIA node labels (GPU feature discovery) and the HAMi device register.
	extCap, extAlloc map[string]int64
	nvidia           map[string]string
	hamiRegister     string
}

// nodeSample is one node's observed usage from the metrics.k8s.io API.
type nodeSample struct {
	cpu, mem string // usage quantities, verbatim
}

type podRec struct {
	uid, name, namespace       string
	node, ownerKind, ownerName string
	revision, reason           string
	ownerUID, kubevirt         string           // owner UID; value of the kubevirt.io label
	gpu                        map[string]int64 // extended-resource requests (GPU topology)
	ports                      []int32          // declared container ports
	app                        string           // app / app.kubernetes.io/name / component labels
	hamiAlloc                  string           // HAMi vGPU allocation annotation
	containers                 []string         // container names, in spec order
	phase                      Phase
	ready, terminating         bool
}

type deploymentRec struct {
	namespace, name, strategy                string
	desired, updated, available, unavailable int
}

type replicaSetRec struct {
	namespace, name, ownerDeploy string
	revision, hash, image        string
	desired                      int
}

type serviceRec struct {
	namespace, name, svcType string
	selector                 map[string]string
}

type endpointRec struct {
	podUID string
	ready  bool
}

type endpointSliceRec struct {
	namespace, name, service string
	endpoints                []endpointRec
}

// sliceKey identifies an EndpointSlice cache entry (slices group by service in
// buildServices).
func sliceKey(r endpointSliceRec) string {
	n := r.name
	if n == "" {
		n = r.service
	}
	return nsName(r.namespace, n)
}

// caches holds a cluster's per-resource record maps (keyed by UID for pods, by
// name for nodes, by namespace/name for the rest).
type caches struct {
	nodes          map[string]nodeRec
	pods           map[string]podRec
	deployments    map[string]deploymentRec
	replicaSets    map[string]replicaSetRec
	services       map[string]serviceRec
	endpointSlices map[string]endpointSliceRec
	metrics        map[string]nodeSample // nodeName → usage; nil when unavailable
	metricsState   FeedState             // cluster-wide metrics feed state
}

// decodeNodeMetric decodes one metrics.k8s.io NodeMetrics item.
func decodeNodeMetric(raw []byte) (string, nodeSample, bool) {
	var m struct {
		Metadata metaJSON `json:"metadata"`
		Usage    struct {
			CPU    string `json:"cpu"`
			Memory string `json:"memory"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Metadata.Name == "" {
		return "", nodeSample{}, false
	}
	return m.Metadata.Name, nodeSample{cpu: m.Usage.CPU, mem: m.Usage.Memory}, true
}

// cores parses a CPU quantity to cores; ok is false when absent/invalid.
func cores(raw string) (float64, bool) {
	v := metrics.Quantity(raw, metrics.Missing)
	if !v.Current() {
		return 0, false
	}
	f, _ := v.Number.Float64()
	return f, true
}

// gib parses a memory quantity to GiB; ok is false when absent/invalid.
func gib(raw string) (float64, bool) {
	v := metrics.Quantity(raw, metrics.Missing)
	if !v.Current() {
		return 0, false
	}
	f, _ := v.Number.Float64()
	return f / (1 << 30), true
}

// nodeMeters builds the CPU/memory meters for one node from its allocatable
// capacity and (when present and the feed is fresh) its observed usage. A meter
// is Fresh only with both a positive allocatable and a usage sample; otherwise
// Absent — utilization is never implied from capacity alone.
func nodeMeters(rec nodeRec, s nodeSample, feed FeedState) (cpu, mem Meter) {
	cpu, mem = Meter{Unit: "cores", State: FeedAbsent}, Meter{Unit: "GiB", State: FeedAbsent}
	if a, ok := cores(rec.allocCPU); ok {
		cpu.Allocatable = a
	}
	if a, ok := gib(rec.allocMem); ok {
		mem.Allocatable = a
	}
	if feed != FeedFresh {
		return cpu, mem
	}
	if u, ok := cores(s.cpu); ok && cpu.Allocatable > 0 {
		cpu.Used, cpu.State = u, FeedFresh
	}
	if u, ok := gib(s.mem); ok && mem.Allocatable > 0 {
		mem.Used, mem.State = u, FeedFresh
	}
	return cpu, mem
}

func nsName(ns, name string) string { return ns + "/" + name }

func decodeNode(raw []byte) (nodeRec, bool) {
	var n struct {
		Metadata metaJSON `json:"metadata"`
		Spec     struct {
			Unschedulable bool   `json:"unschedulable"`
			ProviderID    string `json:"providerID"`
		} `json:"spec"`
		Status struct {
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
			} `json:"conditions"`
			Capacity    map[string]string `json:"capacity"`
			Allocatable map[string]string `json:"allocatable"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &n) != nil || n.Metadata.Name == "" {
		return nodeRec{}, false
	}
	rec := nodeRec{
		name: n.Metadata.Name, cordoned: n.Spec.Unschedulable, providerID: n.Spec.ProviderID,
		allocCPU: n.Status.Allocatable["cpu"], allocMem: n.Status.Allocatable["memory"],
		extCap: extended(n.Status.Capacity), extAlloc: extended(n.Status.Allocatable),
		hamiRegister: n.Metadata.Annotations["hami.io/node-nvidia-register"],
	}
	for k, v := range n.Metadata.Labels {
		if strings.HasPrefix(k, "nvidia.com/") {
			if rec.nvidia == nil {
				rec.nvidia = map[string]string{}
			}
			rec.nvidia[k] = v
		}
	}
	for label := range n.Metadata.Labels {
		if role, ok := strings.CutPrefix(label, "node-role.kubernetes.io/"); ok && role != "" {
			rec.roles = append(rec.roles, role)
		}
	}
	sort.Strings(rec.roles)
	for _, c := range n.Status.Conditions {
		if c.Type == "Ready" {
			rec.ready = c.Status == "True"
		}
	}
	return rec, true
}

func decodePod(raw []byte) (podRec, bool) {
	var p struct {
		Metadata metaJSON `json:"metadata"`
		Spec     struct {
			NodeName       string          `json:"nodeName"`
			Containers     []containerJSON `json:"containers"`
			InitContainers []containerJSON `json:"initContainers"`
		} `json:"spec"`
		Status struct {
			Phase      string `json:"phase"`
			Reason     string `json:"reason"`
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
				Reason string `json:"reason"`
			} `json:"conditions"`
			ContainerStatuses []struct {
				State struct {
					Waiting *struct {
						Reason string `json:"reason"`
					} `json:"waiting"`
				} `json:"state"`
			} `json:"containerStatuses"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Metadata.Name == "" {
		return podRec{}, false
	}
	uid := p.Metadata.UID
	if uid == "" {
		uid = nsName(p.Metadata.Namespace, p.Metadata.Name)
	}
	rec := podRec{
		uid: uid, name: p.Metadata.Name, namespace: p.Metadata.Namespace,
		node: p.Spec.NodeName, revision: p.Metadata.Labels["pod-template-hash"],
		terminating: p.Metadata.DeletionTimestamp != nil,
	}
	if len(p.Metadata.OwnerReferences) > 0 {
		rec.ownerKind = p.Metadata.OwnerReferences[0].Kind
		rec.ownerName = p.Metadata.OwnerReferences[0].Name
		rec.ownerUID = p.Metadata.OwnerReferences[0].UID
	}
	rec.kubevirt = p.Metadata.Labels["kubevirt.io"]
	rec.app = strings.Join([]string{p.Metadata.Labels["app"], p.Metadata.Labels["app.kubernetes.io/name"], p.Metadata.Labels["app.kubernetes.io/component"]}, "|")
	rec.hamiAlloc = p.Metadata.Annotations["hami.io/vgpu-devices-allocated"]
	rec.gpu = podExtended(p.Spec.Containers, p.Spec.InitContainers)
	for _, c := range p.Spec.Containers {
		rec.containers = append(rec.containers, c.Name)
		for _, port := range c.Ports {
			rec.ports = append(rec.ports, port.ContainerPort)
		}
	}
	switch p.Status.Phase {
	case "Running":
		rec.phase = PhaseRunning
	case "Succeeded":
		rec.phase = PhaseSucceeded
	case "Failed":
		rec.phase = PhaseFailed
	default:
		rec.phase = PhasePending
	}
	for _, c := range p.Status.Conditions {
		if c.Type == "Ready" {
			rec.ready = c.Status == "True"
		}
	}
	rec.reason = p.Status.Reason
	if rec.reason == "" {
		for _, cs := range p.Status.ContainerStatuses {
			if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
				rec.reason = cs.State.Waiting.Reason
				break
			}
		}
	}
	if rec.reason == "" && rec.phase == PhasePending {
		for _, c := range p.Status.Conditions {
			if c.Type == "PodScheduled" && c.Status != "True" && c.Reason != "" {
				rec.reason = c.Reason
			}
		}
	}
	return rec, true
}

type containerJSON struct {
	Name      string `json:"name"`
	Resources struct {
		Requests map[string]string `json:"requests"`
		Limits   map[string]string `json:"limits"`
	} `json:"resources"`
	Ports []struct {
		ContainerPort int32 `json:"containerPort"`
	} `json:"ports"`
}

// extended keeps the integer extended resources (vendor/name) of a resource
// list, except KubeVirt's own device counters.
func extended(list map[string]string) map[string]int64 {
	var out map[string]int64
	for k, v := range list {
		if !strings.Contains(k, "/") || strings.HasPrefix(k, "devices.kubevirt.io/") || strings.HasPrefix(k, "hugepages-") {
			continue
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			continue
		}
		if out == nil {
			out = map[string]int64{}
		}
		out[k] = n
	}
	return out
}

// podExtended is the Pod's effective extended-resource request: the sum over
// containers, or the largest init container when that is higher (Kubernetes'
// effective request rule). Extended resources have requests equal to limits.
func podExtended(containers, inits []containerJSON) map[string]int64 {
	of := func(c containerJSON) map[string]int64 {
		r := extended(c.Resources.Limits)
		for k, v := range extended(c.Resources.Requests) {
			if _, ok := r[k]; !ok {
				if r == nil {
					r = map[string]int64{}
				}
				r[k] = v
			}
		}
		return r
	}
	var out map[string]int64
	for _, c := range containers {
		for k, v := range of(c) {
			if out == nil {
				out = map[string]int64{}
			}
			out[k] += v
		}
	}
	for _, c := range inits {
		for k, v := range of(c) {
			if v > out[k] {
				if out == nil {
					out = map[string]int64{}
				}
				out[k] = v
			}
		}
	}
	return out
}

func decodeDeployment(raw []byte) (deploymentRec, bool) {
	var d struct {
		Metadata metaJSON `json:"metadata"`
		Spec     struct {
			Replicas *int `json:"replicas"`
			Strategy struct {
				Type string `json:"type"`
			} `json:"strategy"`
		} `json:"spec"`
		Status struct {
			UpdatedReplicas     int `json:"updatedReplicas"`
			AvailableReplicas   int `json:"availableReplicas"`
			UnavailableReplicas int `json:"unavailableReplicas"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &d) != nil || d.Metadata.Name == "" {
		return deploymentRec{}, false
	}
	desired := 1
	if d.Spec.Replicas != nil {
		desired = *d.Spec.Replicas
	}
	strategy := d.Spec.Strategy.Type
	if strategy == "" {
		strategy = "RollingUpdate"
	}
	return deploymentRec{
		namespace: d.Metadata.Namespace, name: d.Metadata.Name, strategy: strategy,
		desired: desired, updated: d.Status.UpdatedReplicas,
		available: d.Status.AvailableReplicas, unavailable: d.Status.UnavailableReplicas,
	}, true
}

func decodeReplicaSet(raw []byte) (replicaSetRec, bool) {
	var r struct {
		Metadata metaJSON `json:"metadata"`
		Spec     struct {
			Replicas *int `json:"replicas"`
			Template struct {
				Spec struct {
					Containers []struct {
						Image string `json:"image"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Metadata.Name == "" {
		return replicaSetRec{}, false
	}
	rec := replicaSetRec{
		namespace: r.Metadata.Namespace, name: r.Metadata.Name,
		revision: r.Metadata.Annotations["deployment.kubernetes.io/revision"],
		hash:     r.Metadata.Labels["pod-template-hash"],
	}
	if r.Spec.Replicas != nil {
		rec.desired = *r.Spec.Replicas
	}
	for _, o := range r.Metadata.OwnerReferences {
		if o.Kind == "Deployment" {
			rec.ownerDeploy = o.Name
		}
	}
	if len(r.Spec.Template.Spec.Containers) > 0 {
		rec.image = r.Spec.Template.Spec.Containers[0].Image
	}
	return rec, true
}

func decodeService(raw []byte) (serviceRec, bool) {
	var s struct {
		Metadata metaJSON `json:"metadata"`
		Spec     struct {
			Selector map[string]string `json:"selector"`
			Type     string            `json:"type"`
		} `json:"spec"`
	}
	if json.Unmarshal(raw, &s) != nil || s.Metadata.Name == "" {
		return serviceRec{}, false
	}
	return serviceRec{namespace: s.Metadata.Namespace, name: s.Metadata.Name, svcType: s.Spec.Type, selector: s.Spec.Selector}, true
}

func decodeEndpointSlice(raw []byte) (endpointSliceRec, bool) {
	var e struct {
		Metadata  metaJSON `json:"metadata"`
		Endpoints []struct {
			Conditions struct {
				Ready *bool `json:"ready"`
			} `json:"conditions"`
			TargetRef *struct {
				UID string `json:"uid"`
			} `json:"targetRef"`
		} `json:"endpoints"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return endpointSliceRec{}, false
	}
	svc := e.Metadata.Labels["kubernetes.io/service-name"]
	if svc == "" {
		return endpointSliceRec{}, false
	}
	rec := endpointSliceRec{namespace: e.Metadata.Namespace, name: e.Metadata.Name, service: svc}
	for _, ep := range e.Endpoints {
		if ep.TargetRef == nil || ep.TargetRef.UID == "" {
			continue
		}
		rec.endpoints = append(rec.endpoints, endpointRec{podUID: ep.TargetRef.UID, ready: ep.Conditions.Ready != nil && *ep.Conditions.Ready})
	}
	return rec, true
}

// buildClusterView composes a ClusterView from the per-resource record caches.
// `derive` gates conclusions (G6): when the backing observations are partial,
// restricted or unsynced it is false, and the observed active backend is left
// indeterminate rather than asserted.
func buildClusterView(id fleet.ID, name string, watch WatchHealth, sync SyncState, note string, derive bool, c caches) ClusterView {
	metricsState := c.metricsState
	if metricsState == "" {
		metricsState = FeedAbsent
	}
	cv := ClusterView{ID: id, Name: name, Watch: watch, Sync: sync, Metrics: metricsState, Note: note}

	byNode := map[string][]Pod{}
	var unsched []Pod
	for _, p := range c.pods {
		tp := Pod{
			UID: p.uid, Name: p.name, Namespace: p.namespace,
			OwnerKind: p.ownerKind, OwnerName: p.ownerName, Revision: p.revision,
			Phase: p.phase, Ready: p.ready, Terminating: p.terminating, Reason: p.reason,
		}
		if p.node == "" {
			if p.phase == PhasePending {
				unsched = append(unsched, tp)
			}
			continue
		}
		byNode[p.node] = append(byNode[p.node], tp)
	}
	for node := range byNode {
		sort.Slice(byNode[node], func(i, j int) bool { return byNode[node][i].UID < byNode[node][j].UID })
	}
	sort.Slice(unsched, func(i, j int) bool { return unsched[i].UID < unsched[j].UID })

	nameSet := make(map[string]bool, len(c.nodes)+len(byNode))
	for n := range c.nodes {
		nameSet[n] = true
	}
	for n := range byNode {
		nameSet[n] = true
	}
	names := make([]string, 0, len(nameSet))
	for n := range nameSet {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		node := Node{Name: n, CPU: Meter{State: FeedAbsent}, Mem: Meter{State: FeedAbsent}, Pods: byNode[n]}
		if rec, known := c.nodes[n]; known {
			node.Roles, node.Ready, node.Cordoned, node.ProviderID = rec.roles, rec.ready, rec.cordoned, rec.providerID
			node.CPU, node.Mem = nodeMeters(rec, c.metrics[n], metricsState)
		}
		cv.Nodes = append(cv.Nodes, node)
	}
	cv.Unscheduled = unsched
	cv.Workloads = buildWorkloads(c)
	cv.Services = buildServices(c, derive)
	return cv
}

func buildWorkloads(c caches) []Workload {
	// group replicasets by owning deployment
	rsByDeploy := map[string][]replicaSetRec{}
	for _, rs := range c.replicaSets {
		if rs.ownerDeploy != "" {
			key := nsName(rs.namespace, rs.ownerDeploy)
			rsByDeploy[key] = append(rsByDeploy[key], rs)
		}
	}
	keys := make([]string, 0, len(c.deployments))
	for k := range c.deployments {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Workload
	for _, k := range keys {
		d := c.deployments[k]
		revs := rsByDeploy[k]
		sort.Slice(revs, func(i, j int) bool { return revNum(revs[i].revision) > revNum(revs[j].revision) })
		w := Workload{Namespace: d.namespace, Name: d.name, Strategy: d.strategy, Desired: d.desired, Updated: d.updated, Available: d.available, Unavailable: d.unavailable}
		for i, rs := range revs {
			state := RevSuperseded
			switch {
			case rs.desired == 0:
				state = RevScaledToZero
			case i == 0 && d.updated < d.desired:
				state = RevRollingOut
			case i == 0:
				state = RevActive
			}
			short := rs.revision
			if short != "" {
				short = "r" + short
			}
			w.Revisions = append(w.Revisions, Revision{Short: short, Hash: rs.hash, Image: rs.image, Desired: rs.desired, State: state})
		}
		out = append(out, w)
	}
	return out
}

func buildServices(c caches, derive bool) []Service {
	slicesBySvc := map[string][]endpointSliceRec{}
	for _, es := range c.endpointSlices {
		key := nsName(es.namespace, es.service)
		slicesBySvc[key] = append(slicesBySvc[key], es)
	}
	keys := make([]string, 0, len(c.services))
	for k := range c.services {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Service
	for _, k := range keys {
		s := c.services[k]
		svc := Service{Namespace: s.namespace, Name: s.name, Selector: s.selector}
		for _, es := range slicesBySvc[k] {
			for _, ep := range es.endpoints {
				svc.Endpoints = append(svc.Endpoints, Endpoint{PodUID: ep.podUID, Ready: ep.ready})
			}
		}
		sort.Slice(svc.Endpoints, func(i, j int) bool { return svc.Endpoints[i].PodUID < svc.Endpoints[j].PodUID })
		if derive {
			svc.ActiveRev = activeRevision(svc.Endpoints, c.pods)
		}
		out = append(out, svc)
	}
	return out
}

// activeRevision returns the revision backing the ready endpoints, from observed
// endpoint→pod→revision only, or "" when it is mixed or unknown (never guessed).
func activeRevision(endpoints []Endpoint, pods map[string]podRec) string {
	rev := ""
	for _, e := range endpoints {
		if !e.Ready {
			continue
		}
		p, ok := pods[e.PodUID]
		if !ok || p.revision == "" {
			continue
		}
		if rev == "" {
			rev = p.revision
		} else if rev != p.revision {
			return "" // mixed backends → indeterminate
		}
	}
	return rev
}

func revNum(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}
