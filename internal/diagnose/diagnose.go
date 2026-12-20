// Package diagnose derives evidence-based findings from read-only fleet
// observations. It is deterministic and has no AI dependency: every finding
// names its rule, the observed facts it rests on (with source and freshness)
// and read-only next steps; what could not be observed is reported as coverage,
// never as healthy. It performs no I/O.
package diagnose

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/openkubes/ok-fleet/internal/topology"
)

type Severity int

const (
	Critical Severity = iota
	Warning
	Info
)

func (s Severity) String() string {
	return [...]string{"critical", "warning", "info"}[s]
}

// Ref identifies an observed object. Names appear only in Refs, so they can be
// pseudonymized as a whole before anything is shared.
type Ref struct {
	Kind, Cluster, Namespace, Name string
	Context                        string // kubeconfig context (local commands only)
	Source                         string // kubeconfig file (local commands only)
}

func (r Ref) String() string {
	if r.Namespace != "" {
		return r.Kind + " " + r.Namespace + "/" + r.Name
	}
	return r.Kind + " " + r.Name
}

// Fact is one observed value. Values are states and numbers, never names.
type Fact struct {
	ID      string // E1, E2, … unique within a Report
	Subject Ref
	Key     string
	Value   string
	Source  string // e.g. "node status", "metrics.k8s.io", "KubeVirt virt-handler"
	State   string // "fresh", "stale" or "" (state fields)
}

// Finding is one rule result about one subject.
type Finding struct {
	ID       string // F1, F2, …
	Rule     string
	Severity Severity
	Subject  Ref
	Detail   string // distinguishes several findings of one rule on one subject (never shared)
	Summary  string // human text with real names; never shared
	Facts    []Fact
	Related  []Ref
	Next     []string // read-only commands, shown and copyable, never run
}

// Gap is an area that could not be assessed, and why (a state, not a name).
type Gap struct {
	Cluster, Area, State string
	Note                 string // detail for display; may contain names, never shared
}

type Report struct {
	Findings []Finding
	Coverage []Gap
}

// Rules describes every rule without names (shared with the AI).
var Rules = map[string]string{
	"node-not-ready":       "A Kubernetes node reports Ready=False or Unknown.",
	"node-cordoned":        "A node is cordoned (scheduling disabled).",
	"host-pressure":        "A node's observed CPU or memory use is at or above 90% of allocatable.",
	"pod-failing":          "Pods of a workload are failing to run (crash loop, image pull or configuration errors, or Failed phase).",
	"pod-unschedulable":    "Pods of a workload are pending without a node.",
	"workload-unavailable": "A Deployment has fewer available replicas than desired.",
	"service-no-endpoints": "A Service with a selector has no ready endpoints.",
	"vm-error":             "A KubeVirt virtual machine reports an error status.",
	"vm-not-running":       "A virtual machine that should run (run strategy Always) is not running.",
	"vm-guest-memory-high": "A virtual machine's guest memory in use is at or above 90%.",
	"gpu-fully-allocated":  "All of a node's advertised GPU resource is allocated to Pods (a scheduling fact, not utilization or a failure).",
	"gpu-unhealthy":        "A physical GPU is reported unhealthy, or GPU allocations cannot be verified.",
}

type builder struct {
	r     Report
	facts int
}

func (b *builder) fact(subject Ref, key, value, source, state string) Fact {
	b.facts++
	return Fact{ID: fmt.Sprintf("E%d", b.facts), Subject: subject, Key: key, Value: value, Source: source, State: state}
}

func (b *builder) add(f Finding) {
	f.ID = fmt.Sprintf("F%d", len(b.r.Findings)+1)
	b.r.Findings = append(b.r.Findings, f)
}

func cmdPrefix(r Ref) string {
	p := "kubectl"
	if r.Source != "" {
		p += " --kubeconfig " + quote(r.Source)
	}
	if r.Context != "" {
		p += " --context " + quote(r.Context)
	}
	return p
}

func quote(s string) string {
	if strings.ContainsFunc(s, func(c rune) bool {
		return !(c == '-' || c == '_' || c == '.' || c == '/' || c == ':' || c == '@' || c == '~' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
	}) {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

func pct(m topology.Meter) (int, bool) {
	p := m.Percent()
	return p, p >= 0 && m.State == topology.FeedFresh
}

// Analyze derives the findings and coverage of a snapshot.
func Analyze(snap topology.Snapshot) Report {
	b := &builder{}
	vms := vmIndex(snap)
	for _, c := range snap.Clusters {
		b.cluster(c, vms)
	}
	slices.SortStableFunc(b.r.Findings, func(x, y Finding) int {
		return cmp.Or(cmp.Compare(x.Severity, y.Severity), cmp.Compare(x.Subject.Cluster, y.Subject.Cluster), cmp.Compare(x.Subject.String(), y.Subject.String()),
			cmp.Compare(x.Rule, y.Rule), cmp.Compare(x.Detail, y.Detail))
	})
	n := 0
	for i := range b.r.Findings { // display-order IDs after sorting
		b.r.Findings[i].ID = fmt.Sprintf("F%d", i+1)
		for j := range b.r.Findings[i].Facts {
			n++
			b.r.Findings[i].Facts[j].ID = fmt.Sprintf("E%d", n)
		}
	}
	return b.r
}

type vmAt struct {
	cluster topology.ClusterView
	vm      topology.VM
}

// vmIndex maps VM name → every observed VM of that name (any cluster).
func vmIndex(snap topology.Snapshot) map[string][]vmAt {
	out := map[string][]vmAt{}
	for _, c := range snap.Clusters {
		for _, v := range c.VMs {
			out[v.Name] = append(out[v.Name], vmAt{c, v})
		}
	}
	return out
}

func ref(c topology.ClusterView, kind, ns, name string) Ref {
	return Ref{Kind: kind, Cluster: clusterName(c), Namespace: ns, Name: name, Context: c.ID.Context, Source: c.ID.Source}
}

func clusterName(c topology.ClusterView) string {
	if c.Name != "" {
		return c.Name
	}
	return c.ID.Context
}

func (b *builder) gap(c topology.ClusterView, area, state, note string) {
	b.r.Coverage = append(b.r.Coverage, Gap{Cluster: clusterName(c), Area: area, State: state, Note: note})
}

func feed(f topology.FeedState) string { return strings.ToLower(string(f)) }

func (b *builder) cluster(c topology.ClusterView, vms map[string][]vmAt) {
	switch {
	case c.Watch == topology.WatchDisconnected || c.Watch == topology.WatchRestricted && len(c.Nodes) == 0:
		b.gap(c, "cluster", strings.ToLower(string(c.Watch)), c.Note)
		return
	case c.Sync == topology.SyncSyncing:
		b.gap(c, "cluster", "syncing", "")
		return
	case c.Watch == topology.WatchRestricted:
		b.gap(c, "part of the cluster", "restricted", c.Note)
	case c.Sync == topology.SyncPartial:
		b.gap(c, "part of the cluster", "partial", "an observation budget truncated the view")
	}
	if c.Metrics != topology.FeedFresh {
		b.gap(c, "node utilization", feed(c.Metrics), "metrics.k8s.io")
	}
	switch c.KubeVirt {
	case topology.KubeVirtRestricted, topology.KubeVirtUnavailable, topology.KubeVirtSyncing:
		b.gap(c, "virtual machines", strings.ToLower(string(c.KubeVirt)), c.KubeVirtNote)
	case topology.KubeVirtLive:
		if c.KubeVirtNote != "" {
			b.gap(c, "virtual machine inventory", "partial", c.KubeVirtNote)
		}
		if c.Guest != topology.FeedFresh {
			b.gap(c, "VM guest utilization", feed(c.Guest), c.GuestNote)
		}
	}
	if len(c.GPUHosts) > 0 && c.DCGM != topology.FeedFresh {
		b.gap(c, "GPU utilization (DCGM)", feed(c.DCGM), c.DCGMNote)
	}

	for _, n := range c.Nodes {
		b.node(c, n, vms)
	}
	b.pods(c)
	for _, w := range c.Workloads {
		if w.Desired > 0 && (w.Unavailable > 0 || w.Available < w.Desired) {
			s := ref(c, "Deployment", w.Namespace, w.Name)
			b.add(Finding{Rule: "workload-unavailable", Severity: Warning, Subject: s,
				Summary: fmt.Sprintf("Deployment %s/%s: %d of %d replicas available", w.Namespace, w.Name, w.Available, w.Desired),
				Facts: []Fact{b.fact(s, "available replicas", fmt.Sprint(w.Available), "Deployment status", ""),
					b.fact(s, "desired replicas", fmt.Sprint(w.Desired), "Deployment spec", "")},
				Next: []string{cmdPrefix(s) + " -n " + w.Namespace + " describe deployment " + w.Name,
					cmdPrefix(s) + " -n " + w.Namespace + " get pods -o wide"}})
		}
	}
	if c.Sync == topology.SyncSynced && c.Watch == topology.WatchLive {
		for _, svc := range c.Services {
			if len(svc.Selector) > 0 && svc.ReadyEndpoints() == 0 {
				// Info: ok2 cannot tell an outage from a workload scaled to zero on purpose.
				s := ref(c, "Service", svc.Namespace, svc.Name)
				b.add(Finding{Rule: "service-no-endpoints", Severity: Info, Subject: s,
					Summary: fmt.Sprintf("Service %s/%s has no ready endpoints (expected if its workload is scaled to zero)", svc.Namespace, svc.Name),
					Facts: []Fact{b.fact(s, "ready endpoints", "0", "EndpointSlices", ""),
						b.fact(s, "endpoints", fmt.Sprint(len(svc.Endpoints)), "EndpointSlices", "")},
					Next: []string{cmdPrefix(s) + " -n " + svc.Namespace + " describe service " + svc.Name,
						cmdPrefix(s) + " -n " + svc.Namespace + " get endpointslices -l kubernetes.io/service-name=" + svc.Name}})
			}
		}
	}
	for _, v := range c.VMs {
		b.vm(c, v, c.KubeVirtNote == "")
	}
	for _, h := range c.GPUHosts {
		b.gpu(c, h)
	}
}

func (b *builder) node(c topology.ClusterView, n topology.Node, vms map[string][]vmAt) {
	s := ref(c, "Node", "", n.Name)
	describe := cmdPrefix(s) + " describe node " + n.Name
	if !n.Ready {
		f := Finding{Rule: "node-not-ready", Severity: Critical, Subject: s,
			Summary: fmt.Sprintf("Node %s is not Ready", n.Name),
			Facts:   []Fact{b.fact(s, "Ready", "false", "node status", "")},
			Next:    []string{describe, cmdPrefix(s) + " get events -A --field-selector involvedObject.kind=Node,involvedObject.name=" + n.Name}}
		// Cross-cluster: the node's VM (providerID kubevirt://<name>), when unique.
		if name, ok := strings.CutPrefix(n.ProviderID, "kubevirt://"); ok && name != "" {
			switch m := vms[name]; len(m) {
			case 1:
				v, hc := m[0].vm, m[0].cluster
				vr := ref(hc, "VirtualMachine", v.Namespace, v.Name)
				f.Related = append(f.Related, vr)
				f.Facts = append(f.Facts, b.fact(vr, "VM status", v.Status, "KubeVirt (host cluster)", ""))
				if v.Host != "" {
					hr := ref(hc, "Node", "", v.Host)
					f.Related = append(f.Related, hr)
					for _, hn := range hc.Nodes {
						if hn.Name == v.Host {
							f.Facts = append(f.Facts, b.fact(hr, "host Ready", fmt.Sprint(hn.Ready), "node status (host cluster)", ""))
						}
					}
				}
				f.Summary += fmt.Sprintf("; it runs as VM %s/%s on %s (%s)", v.Namespace, v.Name, clusterName(hc), v.Status)
				f.Next = append(f.Next, cmdPrefix(vr)+" -n "+v.Namespace+" describe vmi "+v.Name)
			case 0:
			default:
				f.Facts = append(f.Facts, b.fact(s, "host VM", "ambiguous", "providerID", ""))
			}
		}
		b.add(f)
	}
	if n.Cordoned {
		b.add(Finding{Rule: "node-cordoned", Severity: Info, Subject: s, Summary: fmt.Sprintf("Node %s is cordoned", n.Name),
			Facts: []Fact{b.fact(s, "unschedulable", "true", "node spec", "")}, Next: []string{describe}})
	}
	cpu, cok := pct(n.CPU)
	mem, mok := pct(n.Mem)
	if cok && cpu >= 90 || mok && mem >= 90 {
		f := Finding{Rule: "host-pressure", Severity: Warning, Subject: s, Summary: fmt.Sprintf("Node %s is under resource pressure", n.Name),
			Next: []string{describe, cmdPrefix(s) + " get pods -A -o wide --field-selector spec.nodeName=" + n.Name}}
		if cok {
			f.Facts = append(f.Facts, b.fact(s, "CPU used %", fmt.Sprint(cpu), "metrics.k8s.io", "fresh"))
		}
		if mok {
			f.Facts = append(f.Facts, b.fact(s, "memory used %", fmt.Sprint(mem), "metrics.k8s.io", "fresh"))
		}
		b.add(f)
	}
}

var failing = map[string]bool{"CrashLoopBackOff": true, "ImagePullBackOff": true, "ErrImagePull": true,
	"CreateContainerConfigError": true, "CreateContainerError": true, "InvalidImageName": true, "RunContainerError": true}

// failedPod is a Failed Pod that indicates a problem: evicted Pods and finished
// Job Pods are left behind by design.
func failedPod(p topology.Pod) bool {
	return p.Phase == topology.PhaseFailed && p.Reason != "Evicted" && p.OwnerKind != "Job"
}

func owner(p topology.Pod) string {
	if p.OwnerName != "" {
		return p.OwnerName
	}
	return p.Name
}

// pods groups failing and unschedulable Pods by namespace and owner.
func (b *builder) pods(c topology.ClusterView) {
	type group struct {
		ns, owner string
		pods      []topology.Pod
		reasons   map[string]int
	}
	collect := func(pods []topology.Pod, match func(topology.Pod) bool) []*group {
		idx := map[string]*group{}
		var out []*group
		for _, p := range pods {
			if !match(p) {
				continue
			}
			k := p.Namespace + "/" + owner(p)
			g := idx[k]
			if g == nil {
				g = &group{ns: p.Namespace, owner: owner(p), reasons: map[string]int{}}
				idx[k] = g
				out = append(out, g)
			}
			g.pods = append(g.pods, p)
			g.reasons[firstOr(p.Reason, string(p.Phase))]++
		}
		return out
	}
	var placed []topology.Pod
	for _, n := range c.Nodes {
		placed = append(placed, n.Pods...)
	}
	reasons := func(g *group) string {
		var parts []string
		for r, n := range g.reasons {
			parts = append(parts, fmt.Sprintf("%s ×%d", r, n))
		}
		slices.Sort(parts)
		return strings.Join(parts, ", ")
	}
	for _, g := range collect(placed, func(p topology.Pod) bool {
		return !p.Terminating && (failing[p.Reason] || failedPod(p))
	}) {
		s := ref(c, "Workload", g.ns, g.owner)
		b.add(Finding{Rule: "pod-failing", Severity: Warning, Subject: s,
			Summary: fmt.Sprintf("%d Pod(s) of %s/%s failing: %s", len(g.pods), g.ns, g.owner, reasons(g)),
			Facts: []Fact{b.fact(s, "failing Pods", fmt.Sprint(len(g.pods)), "Pod status", ""),
				b.fact(s, "reasons", reasons(g), "Pod status", "")},
			Next: []string{cmdPrefix(s) + " -n " + g.ns + " describe pod " + g.pods[0].Name,
				cmdPrefix(s) + " -n " + g.ns + " logs " + g.pods[0].Name + " --previous --tail=100"}})
	}
	exhausted := 0
	for _, h := range c.GPUHosts {
		for _, r := range h.Resources {
			if r.Allocatable > 0 && r.Allocated >= r.Allocatable {
				exhausted++
			}
		}
	}
	// Only Pods the scheduler has rejected (PodScheduled reason Unschedulable),
	// not Pods still waiting for their first scheduling attempt.
	for _, g := range collect(c.Unscheduled, func(p topology.Pod) bool { return !p.Terminating && p.Reason == "Unschedulable" }) {
		s := ref(c, "Workload", g.ns, g.owner)
		f := Finding{Rule: "pod-unschedulable", Severity: Warning, Subject: s,
			Summary: fmt.Sprintf("%d Pod(s) of %s/%s pending without a node: %s", len(g.pods), g.ns, g.owner, reasons(g)),
			Facts: []Fact{b.fact(s, "pending Pods", fmt.Sprint(len(g.pods)), "Pod status", ""),
				b.fact(s, "reasons", reasons(g), "Pod status", "")},
			Next: []string{cmdPrefix(s) + " -n " + g.ns + " describe pod " + g.pods[0].Name}}
		if exhausted > 0 {
			f.Facts = append(f.Facts, b.fact(ref(c, "Cluster", "", clusterName(c)), "fully allocated GPU resources", fmt.Sprint(exhausted), "node status + Pod requests", ""))
		}
		b.add(f)
	}
}

func firstOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

var vmOK = map[string]bool{"Running": true, "Stopped": true, "Starting": true, "Provisioning": true, "Migrating": true,
	"Paused": true, "Stopping": true, "Terminating": true, "WaitingForVolumeBinding": true, "Scheduling": true, "Scheduled": true,
	"Pending": true, "Succeeded": true, "WaitingForReceiver": true, "Unknown": true}

// vm judges one VM; inventory-based rules need a complete VM inventory.
func (b *builder) vm(c topology.ClusterView, v topology.VM, complete bool) {
	s := ref(c, "VirtualMachine", v.Namespace, v.Name)
	next := []string{cmdPrefix(s) + " -n " + v.Namespace + " describe vm " + v.Name}
	switch {
	case !vmOK[v.Status]:
		f := Finding{Rule: "vm-error", Severity: Critical, Subject: s, Summary: fmt.Sprintf("VM %s/%s: %s", v.Namespace, v.Name, v.Status),
			Facts: []Fact{b.fact(s, "status", v.Status, "KubeVirt", "")}, Next: next}
		b.add(f)
	case complete && v.RunStrategy == "Always" && v.VMIUID == "" && v.Status != "Starting" && v.Status != "Provisioning":
		b.add(Finding{Rule: "vm-not-running", Severity: Warning, Subject: s, Summary: fmt.Sprintf("VM %s/%s should run but has no instance (%s)", v.Namespace, v.Name, v.Status),
			Facts: []Fact{b.fact(s, "run strategy", v.RunStrategy, "KubeVirt", ""), b.fact(s, "status", v.Status, "KubeVirt", "")}, Next: next})
	}
	if p, ok := pct(v.Mem); ok && p >= 90 {
		b.add(Finding{Rule: "vm-guest-memory-high", Severity: Warning, Subject: s, Summary: fmt.Sprintf("VM %s/%s guest memory %d%% in use", v.Namespace, v.Name, p),
			Facts: []Fact{b.fact(s, "guest memory used %", fmt.Sprint(p), "KubeVirt virt-handler", "fresh")},
			Next:  append(next, cmdPrefix(s)+" -n "+v.Namespace+" get vmi "+v.Name+" -o yaml")})
	}
}

func (b *builder) gpu(c topology.ClusterView, h topology.GPUHost) {
	s := ref(c, "Node", "", h.Node)
	describe := cmdPrefix(s) + " describe node " + h.Node
	for _, r := range h.Resources {
		if r.Allocatable > 0 && r.Allocated >= r.Allocatable {
			sev := Info
			if r.Allocated > r.Allocatable {
				sev = Warning
			}
			b.add(Finding{Rule: "gpu-fully-allocated", Severity: sev, Subject: s, Detail: r.Name,
				Summary: fmt.Sprintf("%s on %s fully allocated (%d/%d)", r.Name, h.Node, r.Allocated, r.Allocatable),
				Facts: []Fact{b.fact(s, "resource kind", string(r.Kind), "node status", ""),
					b.fact(s, "allocated", fmt.Sprint(r.Allocated), "Pod requests", ""),
					b.fact(s, "allocatable", fmt.Sprint(r.Allocatable), "node status", "")},
				Next: []string{describe}})
		}
	}
	for _, g := range h.GPUs {
		if g.Healthy == "no" {
			b.add(Finding{Rule: "gpu-unhealthy", Severity: Critical, Subject: s, Detail: g.UUID, Summary: fmt.Sprintf("GPU %s on %s reported unhealthy", g.UUID, h.Node),
				Facts: []Fact{b.fact(s, "GPU healthy", "false", "HAMi register", "")}, Next: []string{describe}})
		}
	}
	if h.Unverified > 0 {
		b.add(Finding{Rule: "gpu-unhealthy", Severity: Warning, Subject: s, Detail: "unverified", Summary: fmt.Sprintf("%d GPU allocation(s) on %s name unregistered GPUs", h.Unverified, h.Node),
			Facts: []Fact{b.fact(s, "unverified HAMi allocations", fmt.Sprint(h.Unverified), "HAMi annotations", "")}, Next: []string{describe}})
	}
}
