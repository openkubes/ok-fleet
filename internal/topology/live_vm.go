package topology

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/openkubes/ok-fleet/internal/kube"
)

// launcherSample is one virt-launcher Pod's summed container usage.
type launcherSample struct {
	cpu, mem       float64 // cores, GiB
	hasCPU, hasMem bool
}

// decodePodMetric decodes one metrics.k8s.io PodMetrics item, summing its
// containers' usage.
func decodePodMetric(raw []byte) (string, launcherSample, bool) {
	var m struct {
		Metadata   metaJSON `json:"metadata"`
		Containers []struct {
			Usage struct {
				CPU    string `json:"cpu"`
				Memory string `json:"memory"`
			} `json:"usage"`
		} `json:"containers"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Metadata.Name == "" || len(m.Containers) == 0 {
		return "", launcherSample{}, false
	}
	var s launcherSample
	for _, c := range m.Containers {
		if v, ok := cores(c.Usage.CPU); ok {
			s.cpu, s.hasCPU = s.cpu+v, true
		}
		if v, ok := gib(c.Usage.Memory); ok {
			s.mem, s.hasMem = s.mem+v, true
		}
	}
	return nsName(m.Metadata.Namespace, m.Metadata.Name), s, true
}

type handlerRef struct{ namespace, name, node string }

type scrapeResult struct {
	node  string
	at    time.Time
	acc   map[string]*guestRaw
	state kube.State
}

// vmMetricsLoop polls launcher Pod usage and every observed virt-handler's VM
// metrics on the node-metrics cadence. Both reads are optional: a denial marks
// only that feed Restricted.
func (e *clusterEngine) vmMetricsLoop(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			e.mu.Lock()
			e.guestFeed, e.guestNote = FeedStale, "internal error"
			e.mu.Unlock()
		}
	}()
	for {
		e.pollLaunchers(ctx)
		wait := metricsEvery
		if !e.pollGuests(ctx) {
			wait = baseBackoff // Pods not synced yet: look for virt-handlers again soon
		}
		if !sleepCtx(ctx, wait) {
			return
		}
	}
}

func (e *clusterEngine) pollLaunchers(ctx context.Context) {
	samples := map[string]launcherSample{}
	_, _, st := e.client.ListLabeled(ctx, defPodMetrics, kube.LauncherSelector, maxListPages, maxLauncherRows, func(raw json.RawMessage) error {
		if key, s, ok := decodePodMetric(raw); ok {
			samples[key] = s
		}
		return nil
	})
	if ctx.Err() != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case st == kube.Responded:
		e.launcher, e.launcherFeed = samples, FeedFresh
	case st == kube.Forbidden:
		e.launcher, e.launcherFeed = map[string]launcherSample{}, FeedRestricted
	case e.launcherFeed == FeedFresh:
		e.launcherFeed = FeedStale
	}
}

// installNamespaces lists the namespaces of the cluster's KubeVirt
// installations (KubeVirt CRs). Only virt-handler Pods there are scraped, so a
// look-alike Pod elsewhere is never read.
func (e *clusterEngine) installNamespaces(ctx context.Context) (map[string]bool, kube.State) {
	ns := map[string]bool{}
	_, _, st := e.client.List(ctx, defKubeVirts, "", 1, 16, func(raw json.RawMessage) error {
		var kv struct {
			Metadata metaJSON `json:"metadata"`
		}
		if json.Unmarshal(raw, &kv) == nil && kv.Metadata.Namespace != "" {
			ns[kv.Metadata.Namespace] = true
		}
		return nil
	})
	return ns, st
}

// handlers lists the observed, running virt-handler Pods — in a KubeVirt
// installation namespace, labelled kubevirt.io=virt-handler and owned by the
// DaemonSet virt-handler — one per node, once Pods are synced.
func (e *clusterEngine) handlers(installs map[string]bool) ([]handlerRef, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r := e.res["pods"]; r == nil || !r.synced {
		return nil, false
	}
	byNode := map[string]handlerRef{}
	for _, p := range e.pods {
		if !installs[p.namespace] || p.kubevirt != "virt-handler" || p.ownerKind != "DaemonSet" || p.ownerName != "virt-handler" ||
			p.phase != PhaseRunning || p.node == "" || p.terminating {
			continue
		}
		if cur, ok := byNode[p.node]; !ok || p.name < cur.name {
			byNode[p.node] = handlerRef{namespace: p.namespace, name: p.name, node: p.node}
		}
	}
	out := make([]handlerRef, 0, len(byNode))
	for _, h := range byNode {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].node < out[j].node })
	if len(out) > maxHandlers {
		out = out[:maxHandlers]
	}
	return out, true
}

// pollGuests scrapes every virt-handler once; false when Pods are not synced.
func (e *clusterEngine) pollGuests(ctx context.Context) bool {
	installs, st := e.installNamespaces(ctx)
	if ctx.Err() != nil {
		return true
	}
	if st != kube.Responded {
		e.mu.Lock()
		e.guest = map[string]guestSample{}
		e.guestFeed, e.guestNote = FeedAbsent, "KubeVirt installation not readable ("+string(st)+"): VM metrics need list kubevirts.kubevirt.io"
		if st == kube.Forbidden {
			e.guestFeed = FeedRestricted
		}
		e.mu.Unlock()
		return true
	}
	hs, ok := e.handlers(installs)
	if !ok {
		return false
	}
	results := make([]scrapeResult, 0, len(hs))
	for _, h := range hs {
		acc := map[string]*guestRaw{}
		st := e.client.Scrape(ctx, h.namespace, h.name, func(line []byte) error {
			if name, labels, v, ok := parseSeries(line); ok {
				addSeries(acc, name, labels, v)
			}
			return nil
		})
		if ctx.Err() != nil {
			return true
		}
		results = append(results, scrapeResult{node: h.node, at: e.now(), acc: acc, state: st})
	}
	e.setGuests(results)
	return true
}

// setGuests replaces each answering node's samples (VMs gone from a scrape are
// dropped), keeps a failing node's samples marked stale, and forgets nodes that
// no longer run a virt-handler.
func (e *clusterEngine) setGuests(results []scrapeResult) {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := map[string]guestSample{}
	answered, denied := 0, 0
	var failure kube.State
	for _, r := range results {
		if r.state == kube.Responded {
			answered++
			for key, g := range r.acc {
				gk := key + "@" + r.node
				prev, had := e.guest[gk]
				next[gk] = nextSample(r.node, r.at, g, prev, had)
			}
			continue
		}
		if r.state == kube.Forbidden {
			denied++
		} else {
			failure = r.state
		}
		for gk, s := range e.guest {
			if s.node == r.node {
				s.stale = true
				next[gk] = s
			}
		}
	}
	e.guest = next
	switch n := len(results); {
	case n == 0:
		e.guestFeed, e.guestNote = FeedAbsent, "no running virt-handler Pods observed"
	case answered == 0 && denied == n:
		e.guestFeed, e.guestNote = FeedRestricted, "VM metrics need the optional get pods/proxy read on virt-handler Pods"
	case answered == 0:
		if e.guestFeed == FeedFresh || e.guestFeed == FeedStale {
			e.guestFeed = FeedStale
		} else {
			e.guestFeed = FeedAbsent
		}
		e.guestNote = "virt-handler metrics unavailable: " + string(failure)
	case answered < n:
		e.guestFeed, e.guestNote = FeedFresh, fmt.Sprintf("VM metrics from %d of %d hosts", answered, n)
	default:
		e.guestFeed, e.guestNote = FeedFresh, ""
	}
}
