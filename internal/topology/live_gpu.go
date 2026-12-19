package topology

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openkubes/ok-fleet/internal/kube"
)

var defClusterPolicies = kube.ClusterPolicies

// newGPUEngine observes nodes and Pods (resources, allocations, exporters) and,
// optionally, KubeVirt VMIs (GPU VMs behind launcher Pods), plus node metrics
// and trusted GPU exporters. configured are namespaces the user explicitly
// trusts for GPU exporters, in addition to GPU Operator installations.
func newGPUEngine(t Target, c liveClient, configured []string) *clusterEngine {
	e := newVMEngine(t, c)
	e.vmMode, e.gpuMode = false, true
	e.gpuConfigured = slices.Clone(configured)
	return e
}

// newDiagnoseEngine observes everything the diagnostics correlate: workloads
// and Services (the core, deciding health), KubeVirt VMs with guest and
// launcher metrics, and GPUs with trusted exporters. Each facet keeps its own
// optional, explicit state.
func newDiagnoseEngine(t Target, c liveClient, trusted []string) *clusterEngine {
	e := newClusterEngine(t, c)
	e.vmMode, e.gpuMode = true, true
	e.gpuConfigured = slices.Clone(trusted)
	e.labels = append(slices.Clone(watchLabels), vmLabels...)
	for _, l := range vmLabels {
		e.res[l] = &resState{health: WatchReconnecting}
	}
	return e
}

// NewDiagnoseLiveSource observes the targets for :diagnose through the same
// bounded, read-only engine.
func NewDiagnoseLiveSource(targets []Target, trusted []string) (*LiveSource, error) {
	return newLiveSource(targets, func(t Target, c liveClient) *clusterEngine { return newDiagnoseEngine(t, c, trusted) })
}

// NewGPULiveSource observes the GPUs of the targets through the same bounded,
// read-only engine (GPU topology and the GPU table).
func NewGPULiveSource(targets []Target, trusted []string) (*LiveSource, error) {
	return newLiveSource(targets, func(t Target, c liveClient) *clusterEngine { return newGPUEngine(t, c, trusted) })
}

type exporterRef struct{ namespace, name, node string }

type gpuScrape struct {
	node     string
	at       time.Time
	dcgm     map[string]*dcgmGPU
	hami     map[string]*hamiUsage
	state    kube.State
	mismatch int
}

func (e *clusterEngine) gpuMetricsLoop(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			e.mu.Lock()
			e.dcgmFeed, e.dcgmNote = FeedStale, "internal error"
			e.mu.Unlock()
		}
	}()
	for {
		wait := metricsEvery
		if !e.pollGPU(ctx) {
			wait = baseBackoff
		}
		if !sleepCtx(ctx, wait) {
			return
		}
	}
}

// trustAnchors lists GPU Operator namespaces (ClusterPolicy status) and the
// KubeVirt permitted host-device resource names. Both are optional reads.
func (e *clusterEngine) trustAnchors(ctx context.Context) (operator []string, opState kube.State, pci, mdev map[string]bool) {
	_, _, opState = e.client.List(ctx, defClusterPolicies, "", 1, 16, func(raw json.RawMessage) error {
		var cp struct {
			Status struct {
				Namespace string `json:"namespace"`
			} `json:"status"`
		}
		if json.Unmarshal(raw, &cp) == nil && cp.Status.Namespace != "" {
			operator = append(operator, cp.Status.Namespace)
		}
		return nil
	})
	pci, mdev = map[string]bool{}, map[string]bool{}
	_, _, _ = e.client.List(ctx, defKubeVirts, "", 1, 16, func(raw json.RawMessage) error {
		var kv struct {
			Spec struct {
				Configuration struct {
					PermittedHostDevices struct {
						PCI []struct {
							ResourceName string `json:"resourceName"`
						} `json:"pciHostDevices"`
						Mediated []struct {
							ResourceName string `json:"resourceName"`
						} `json:"mediatedDevices"`
					} `json:"permittedHostDevices"`
				} `json:"configuration"`
			} `json:"spec"`
		}
		if json.Unmarshal(raw, &kv) == nil {
			for _, d := range kv.Spec.Configuration.PermittedHostDevices.PCI {
				pci[d.ResourceName] = true
			}
			for _, d := range kv.Spec.Configuration.PermittedHostDevices.Mediated {
				mdev[d.ResourceName] = true
			}
		}
		return nil
	})
	return operator, opState, pci, mdev
}

// exporters finds trusted exporter Pods, one per node: in a trusted namespace,
// controlled by a DaemonSet, labelled as the exporter, named like it and
// declaring its metrics port. Look-alikes elsewhere are only counted.
func (e *clusterEngine) exporters(trusted map[string]bool, app, port string, ex kube.Exporter) ([]exporterRef, int, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r := e.res["pods"]; r == nil || !r.synced {
		return nil, 0, false
	}
	byNode := map[string]exporterRef{}
	untrusted := 0
	for _, p := range e.pods {
		if !slices.Contains(strings.Split(p.app, "|"), app) || !strings.Contains(p.name, ex.NamePart) {
			continue
		}
		if !trusted[p.namespace] {
			untrusted++
			continue
		}
		if p.ownerKind != "DaemonSet" || p.phase != PhaseRunning || p.node == "" || p.terminating || !declares(p.ports, port) {
			continue
		}
		if cur, ok := byNode[p.node]; !ok || p.name < cur.name {
			byNode[p.node] = exporterRef{namespace: p.namespace, name: p.name, node: p.node}
		}
	}
	out := make([]exporterRef, 0, len(byNode))
	for _, r := range byNode {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].node < out[j].node })
	if len(out) > maxHandlers {
		out = out[:maxHandlers]
	}
	return out, untrusted, true
}

func declares(ports []int32, port string) bool {
	for _, p := range ports {
		if fmt.Sprint(p) == port {
			return true
		}
	}
	return false
}

// pollGPU refreshes trust anchors and scrapes trusted exporters; false when
// Pods are not synced yet.
func (e *clusterEngine) pollGPU(ctx context.Context) bool {
	operator, opState, pci, mdev := e.trustAnchors(ctx)
	if ctx.Err() != nil {
		return true
	}
	trusted := map[string]bool{}
	for _, ns := range append(slices.Clone(e.gpuConfigured), operator...) {
		trusted[ns] = true
	}
	dcgmPods, dcgmUntrusted, ok := e.exporters(trusted, "nvidia-dcgm-exporter", kube.DCGM.Port, kube.DCGM)
	if !ok {
		return false
	}
	if more, n, _ := e.exporters(trusted, "dcgm-exporter", kube.DCGM.Port, kube.DCGM); len(more) > 0 || n > 0 {
		dcgmPods, dcgmUntrusted = mergeRefs(dcgmPods, more), dcgmUntrusted+n
	}
	hamiPods, hamiUntrusted, _ := e.exporters(trusted, "hami-device-plugin", kube.HAMiMonitor.Port, kube.HAMiMonitor)

	scrape := func(refs []exporterRef, ex kube.Exporter, dcgm bool) []gpuScrape {
		out := make([]gpuScrape, 0, len(refs))
		for _, r := range refs {
			s := gpuScrape{node: r.node, dcgm: map[string]*dcgmGPU{}, hami: map[string]*hamiUsage{}}
			s.state = e.client.ScrapeExporter(ctx, ex, r.namespace, r.name, func(line []byte) error {
				if dcgm {
					if name, l, v, ok := parseSeriesIn(line, dcgmSeries); ok && addDCGM(s.dcgm, name, l, v, r.node, r.name) {
						s.mismatch++
					}
				} else if name, l, v, ok := parseSeriesIn(line, hamiSeries); ok {
					addHAMi(s.hami, name, l, v)
				}
				return nil
			})
			s.at = e.now()
			out = append(out, s)
		}
		return out
	}
	dres := scrape(dcgmPods, kube.DCGM, true)
	hres := scrape(hamiPods, kube.HAMiMonitor, false)
	if ctx.Err() != nil {
		return true
	}
	names := make([]string, 0, len(trusted))
	for ns := range trusted {
		names = append(names, ns)
	}
	sort.Strings(names)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.pci, e.mdev, e.gpuTrusted = pci, mdev, names
	nextD := map[string]dcgmSample{}
	nextH := map[string]hamiSample{}
	dOK, dDenied, dMismatch := 0, 0, 0
	for _, r := range dres {
		dMismatch += r.mismatch
		switch {
		case r.state == kube.Responded:
			dOK++
			nextD[r.node] = dcgmSample{at: r.at, gpus: r.dcgm}
		default:
			if r.state == kube.Forbidden {
				dDenied++
			}
			if prev, had := e.dcgm[r.node]; had {
				prev.stale = true
				nextD[r.node] = prev
			}
		}
	}
	hOK, hDenied := 0, 0
	for _, r := range hres {
		if r.state == kube.Responded {
			hOK++
			nextH[r.node] = hamiSample{at: r.at, shares: r.hami}
			continue
		}
		if r.state == kube.Forbidden {
			hDenied++
		}
		if prev, had := e.hami[r.node]; had {
			prev.stale = true
			nextH[r.node] = prev
		}
	}
	e.dcgm, e.hami = nextD, nextH
	e.dcgmFeed, e.dcgmNote = exporterFeed(e.dcgmFeed, "DCGM", len(dres), dOK, dDenied, dcgmUntrusted, names, opState)
	if dMismatch > 0 {
		e.dcgmNote = strings.TrimPrefix(e.dcgmNote+fmt.Sprintf(" · %d series naming another host rejected", dMismatch), " · ")
	}
	e.hamiFeed, e.hamiNote = exporterFeed(e.hamiFeed, "HAMi monitor", len(hres), hOK, hDenied, hamiUntrusted, names, opState)
	return true
}

func mergeRefs(a, b []exporterRef) []exporterRef {
	seen := map[string]bool{}
	for _, r := range a {
		seen[r.node] = true
	}
	for _, r := range b {
		if !seen[r.node] {
			a = append(a, r)
		}
	}
	sort.Slice(a, func(i, j int) bool { return a[i].node < a[j].node })
	return a
}

// exporterFeed states an exporter feed and why, without guessing.
func exporterFeed(prev FeedState, what string, n, ok, denied, untrusted int, trusted []string, opState kube.State) (FeedState, string) {
	ignored := ""
	if untrusted > 0 {
		ignored = fmt.Sprintf(" · %d %s Pod(s) outside trusted namespaces ignored", untrusted, what)
	}
	switch {
	case n == 0 && len(trusted) == 0:
		note := "no trusted namespace (GPU Operator ClusterPolicy or --gpu-metrics-namespace)"
		if opState == kube.Forbidden {
			note += "; ClusterPolicy read denied"
		}
		return FeedAbsent, "no " + what + ": " + note + ignored
	case n == 0:
		return FeedAbsent, "no " + what + " in " + strings.Join(trusted, ", ") + ignored
	case ok == 0 && denied == n:
		return FeedRestricted, what + " metrics need the optional get pods/proxy in " + strings.Join(trusted, ", ") + ignored
	case ok == 0:
		if prev == FeedFresh || prev == FeedStale {
			return FeedStale, what + " unreachable" + ignored
		}
		return FeedAbsent, what + " unreachable" + ignored
	case ok < n:
		return FeedFresh, fmt.Sprintf("%s from %d of %d hosts", what, ok, n) + ignored
	}
	return FeedFresh, strings.TrimPrefix(ignored, " · ")
}
