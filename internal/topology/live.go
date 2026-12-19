package topology

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"sync"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

// LiveSource observes one or more clusters through bounded, read-only list+watch
// and presents them as topology Snapshots. It is the live implementation of the
// Source contract; per ADR-002 it performs no mutations and each cluster is
// isolated. Gate A qualifies it offline against fake API servers; live cluster
// access is Gate B.

// Budgets (ADR-002 §4). Enforced at ingest; a breach marks the cluster Partial.
const (
	maxObjectsPerResource = 5000
	maxListPages          = 40
	watchSeconds          = 300
	baseBackoff           = 1 * time.Second
	maxBackoff            = 30 * time.Second
	coalesceEvery         = 1 * time.Second
	metricsEvery          = 15 * time.Second // list-only node-metrics poll (no watch)
	maxNodeMetrics        = 5000
)

// Collection definitions for resources not in resource.Builtins. The route
// (group/version + plural) matches the kube watcher policy allowlist exactly.
var (
	defReplicaSets    = resource.Definition{GroupVersion: "apps/v1", Plural: "replicasets", ListKind: "ReplicaSetList", ItemKind: "ReplicaSet", Namespaced: true}
	defEndpointSlices = resource.Definition{GroupVersion: "discovery.k8s.io/v1", Plural: "endpointslices", ListKind: "EndpointSliceList", ItemKind: "EndpointSlice", Namespaced: true}
	// defNodeMetrics is the metrics.k8s.io node-usage collection — LIST-only
	// (the Metrics API has no watch), matching the kube watcher policy allowlist.
	defNodeMetrics = resource.Definition{GroupVersion: "metrics.k8s.io/v1beta1", Plural: "nodes", ListKind: "NodeMetricsList", ItemKind: "NodeMetrics", Namespaced: false}
)

var watchLabels = []string{"nodes", "pods", "deployments", "replicasets", "services", "endpointslices"}

// Target is a cluster and its read-only credentials for live observation.
type Target struct {
	ID       fleet.ID
	Name     string
	Material fleet.Material
}

// liveClient is the bounded list+watch surface the engine depends on (satisfied
// by *kube.WatchClient; a fake is injected in tests).
type liveClient interface {
	List(ctx context.Context, d resource.Definition, ns string, maxPages, maxItems int, fn func(json.RawMessage) error) (string, bool, kube.State)
	ListLabeled(ctx context.Context, d resource.Definition, selector string, maxPages, maxItems int, fn func(json.RawMessage) error) (string, bool, kube.State)
	Scrape(ctx context.Context, namespace, pod string, fn func(line []byte) error) kube.State
	ScrapeExporter(ctx context.Context, e kube.Exporter, namespace, pod string, fn func(line []byte) error) kube.State
	Watch(ctx context.Context, d resource.Definition, ns, rv string, timeoutSeconds int, fn func(string, json.RawMessage) error) (string, kube.State)
	Close()
}

type resState struct {
	synced, partial bool
	health          WatchHealth
	note            string
	state           kube.State // last failed read; "" after a successful list
}

type clusterEngine struct {
	target Target
	client liveClient

	mu             sync.Mutex
	nodes          map[string]nodeRec
	pods           map[string]podRec
	deployments    map[string]deploymentRec
	replicaSets    map[string]replicaSetRec
	services       map[string]serviceRec
	endpointSlices map[string]endpointSliceRec
	res            map[string]*resState
	lastActiveRev  map[string]string
	metricsSamples map[string]nodeSample // nodeName → observed usage
	metricsFeed    FeedState             // Absent until a poll succeeds

	// VM observation (VM topology only): core labels decide cluster health; the
	// optional KubeVirt facets never do.
	labels, core []string
	vmMode       bool
	vms          map[string]vmRec
	vmis         map[string]vmiRec
	guest        map[string]guestSample
	guestFeed    FeedState
	guestNote    string
	launcher     map[string]launcherSample
	launcherFeed FeedState
	now          func() time.Time

	// GPU observation (GPU topology only).
	gpuMode            bool
	gpuConfigured      []string
	gpuTrusted         []string
	pci, mdev          map[string]bool
	dcgm               map[string]dcgmSample
	hami               map[string]hamiSample
	dcgmFeed, hamiFeed FeedState
	dcgmNote, hamiNote string
}

// newVMEngine observes nodes, Pods (launcher and virt-handler correlation) and
// the KubeVirt VMs and VMIs of one cluster, plus node, guest and launcher
// metrics. Workload collections are not read.
func newVMEngine(t Target, c liveClient) *clusterEngine {
	e := newClusterEngine(t, c)
	e.vmMode = true
	e.core = []string{"nodes", "pods"}
	e.labels = append(append([]string{}, e.core...), vmLabels...)
	e.res = map[string]*resState{}
	for _, l := range e.labels {
		e.res[l] = &resState{health: WatchReconnecting}
	}
	return e
}

func newClusterEngine(t Target, c liveClient) *clusterEngine {
	e := &clusterEngine{
		target: t, client: c,
		nodes: map[string]nodeRec{}, pods: map[string]podRec{},
		deployments: map[string]deploymentRec{}, replicaSets: map[string]replicaSetRec{},
		services: map[string]serviceRec{}, endpointSlices: map[string]endpointSliceRec{},
		res: map[string]*resState{}, lastActiveRev: map[string]string{},
		metricsSamples: map[string]nodeSample{}, metricsFeed: FeedAbsent,
		labels: watchLabels, core: watchLabels,
		vms: map[string]vmRec{}, vmis: map[string]vmiRec{}, guest: map[string]guestSample{},
		guestFeed: FeedAbsent, launcher: map[string]launcherSample{}, launcherFeed: FeedAbsent,
		dcgmFeed: FeedAbsent, hamiFeed: FeedAbsent,
		now: time.Now,
	}
	for _, l := range watchLabels {
		e.res[l] = &resState{health: WatchReconnecting}
	}
	return e
}

func (e *clusterEngine) definition(label string) resource.Definition {
	switch label {
	case "nodes":
		d, _ := resource.Nodes.Definition()
		return d
	case "pods":
		d, _ := resource.Pods.Definition()
		return d
	case "deployments":
		d, _ := resource.Deployments.Definition()
		return d
	case "services":
		d, _ := resource.Services.Definition()
		return d
	case "replicasets":
		return defReplicaSets
	case "virtualmachines":
		return defVMs
	case "virtualmachineinstances":
		return defVMIs
	default: // endpointslices
		return defEndpointSlices
	}
}

func (e *clusterEngine) run(ctx context.Context, wg *sync.WaitGroup) {
	for _, label := range e.labels {
		label, d := label, e.definition(label)
		wg.Add(1)
		go func() { defer wg.Done(); e.loop(ctx, label, d) }()
	}
	wg.Add(1)
	go func() { defer wg.Done(); e.metricsLoop(ctx) }()
	if e.vmMode {
		wg.Add(1)
		go func() { defer wg.Done(); e.vmMetricsLoop(ctx) }()
	}
	if e.gpuMode {
		wg.Add(1)
		go func() { defer wg.Done(); e.gpuMetricsLoop(ctx) }()
	}
}

// metricsLoop polls node utilization from the metrics.k8s.io API on a fixed
// cadence. It is LIST-only (no watch — the Metrics API has none) and bounded by
// the same page/item budgets. A successful poll marks the feed Fresh; a failure
// keeps the last samples but marks the feed Stale, and a feed that never
// succeeds (e.g. no metrics-server, or RBAC denied) stays Absent so utilization
// is shown only when genuinely observed.
func (e *clusterEngine) metricsLoop(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			e.setMetrics(nil, FeedStale)
		}
	}()
	t := time.NewTicker(metricsEvery)
	defer t.Stop()
	for {
		samples := make(map[string]nodeSample, 16)
		_, _, st := e.client.List(ctx, defNodeMetrics, "", maxListPages, maxNodeMetrics, func(raw json.RawMessage) error {
			if name, s, ok := decodeNodeMetric(raw); ok {
				samples[name] = s
			}
			return nil
		})
		if st == kube.Responded {
			e.setMetrics(samples, FeedFresh)
		} else {
			e.setMetrics(nil, FeedStale) // keep prior samples; mark not-fresh
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// setMetrics replaces the usage samples (when fresh) and records the feed state.
// A non-fresh update keeps the previous samples but never upgrades Absent.
func (e *clusterEngine) setMetrics(samples map[string]nodeSample, feed FeedState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if feed == FeedFresh {
		e.metricsSamples = samples
		e.metricsFeed = FeedFresh
		return
	}
	if e.metricsFeed == FeedFresh {
		e.metricsFeed = FeedStale // had data, now stale
	}
}

// loop runs the bounded list→watch→relist cycle for one resource with isolated
// panic recovery, so a decode fault in one resource never takes down another.
func (e *clusterEngine) loop(ctx context.Context, label string, d resource.Definition) {
	defer func() {
		if r := recover(); r != nil {
			e.setState(label, resState{health: WatchDisconnected, note: "internal error"})
		}
	}()
	backoff := baseBackoff
	for ctx.Err() == nil {
		items := make([]json.RawMessage, 0, 64)
		rv, complete, st := e.client.List(ctx, d, "", maxListPages, maxObjectsPerResource, func(raw json.RawMessage) error {
			items = append(items, raw)
			return nil
		})
		if st != kube.Responded {
			e.setState(label, resState{health: healthFor(st), note: noteFor(st), state: st})
			if !sleepCtx(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}
		partial := e.replace(label, items) || !complete
		e.setState(label, resState{synced: true, partial: partial, health: WatchLive})
		backoff = baseBackoff

		relist := false
		for ctx.Err() == nil && !relist {
			nrv, wst := e.client.Watch(ctx, d, "", rv, jitterSeconds(e.target.ID), func(ev string, raw json.RawMessage) error {
				e.apply(label, ev, raw)
				return nil
			})
			rv = nrv
			switch wst {
			case kube.Responded:
				continue // clean close / timeout → re-watch from rv
			case kube.Expired:
				relist = true // 410 → relist (Replace)
			default:
				e.setState(label, resState{synced: true, health: healthFor(wst), note: noteFor(wst), state: wst})
				if !sleepCtx(ctx, backoff) {
					return
				}
				backoff = nextBackoff(backoff)
				relist = true
			}
		}
	}
}

// replace swaps a resource cache wholesale (relist Replace semantics — deleted
// objects are removed, no ghosts). Returns true if a budget truncated the set.
func (e *clusterEngine) replace(label string, items []json.RawMessage) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	truncated := false
	capped := func(n int) bool {
		if n >= maxObjectsPerResource {
			truncated = true
			return true
		}
		return false
	}
	switch label {
	case "nodes":
		m := make(map[string]nodeRec)
		for _, raw := range items {
			if capped(len(m)) {
				break
			}
			if r, ok := decodeNode(raw); ok {
				m[r.name] = r
			}
		}
		e.nodes = m
	case "pods":
		m := make(map[string]podRec)
		for _, raw := range items {
			if capped(len(m)) {
				break
			}
			if r, ok := decodePod(raw); ok {
				m[r.uid] = r
			}
		}
		e.pods = m
	case "deployments":
		m := make(map[string]deploymentRec)
		for _, raw := range items {
			if capped(len(m)) {
				break
			}
			if r, ok := decodeDeployment(raw); ok {
				m[nsName(r.namespace, r.name)] = r
			}
		}
		e.deployments = m
	case "replicasets":
		m := make(map[string]replicaSetRec)
		for _, raw := range items {
			if capped(len(m)) {
				break
			}
			if r, ok := decodeReplicaSet(raw); ok {
				m[nsName(r.namespace, r.name)] = r
			}
		}
		e.replicaSets = m
	case "services":
		m := make(map[string]serviceRec)
		for _, raw := range items {
			if capped(len(m)) {
				break
			}
			if r, ok := decodeService(raw); ok {
				m[nsName(r.namespace, r.name)] = r
			}
		}
		e.services = m
	case "endpointslices":
		m := make(map[string]endpointSliceRec)
		for _, raw := range items {
			if capped(len(m)) {
				break
			}
			if r, ok := decodeEndpointSlice(raw); ok {
				m[sliceKey(r)] = r
			}
		}
		e.endpointSlices = m
	case "virtualmachines":
		m := make(map[string]vmRec)
		for _, raw := range items {
			if capped(len(m)) {
				break
			}
			if r, ok := decodeVM(raw); ok {
				m[nsName(r.namespace, r.name)] = r
			}
		}
		e.vms = m
	case "virtualmachineinstances":
		m := make(map[string]vmiRec)
		for _, raw := range items {
			if capped(len(m)) {
				break
			}
			if r, ok := decodeVMI(raw); ok {
				m[nsName(r.namespace, r.name)] = r
			}
		}
		e.vmis = m
	}
	return truncated
}

func (e *clusterEngine) apply(label, ev string, raw json.RawMessage) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch label {
	case "nodes":
		if r, ok := decodeNode(raw); ok {
			applyMap(ev, e.nodes, r.name, r, func() { e.res["nodes"].partial = true })
		}
	case "pods":
		if r, ok := decodePod(raw); ok {
			applyMap(ev, e.pods, r.uid, r, func() { e.res["pods"].partial = true })
		}
	case "deployments":
		if r, ok := decodeDeployment(raw); ok {
			applyMap(ev, e.deployments, nsName(r.namespace, r.name), r, func() { e.res["deployments"].partial = true })
		}
	case "replicasets":
		if r, ok := decodeReplicaSet(raw); ok {
			applyMap(ev, e.replicaSets, nsName(r.namespace, r.name), r, func() { e.res["replicasets"].partial = true })
		}
	case "services":
		if r, ok := decodeService(raw); ok {
			applyMap(ev, e.services, nsName(r.namespace, r.name), r, func() { e.res["services"].partial = true })
		}
	case "endpointslices":
		if r, ok := decodeEndpointSlice(raw); ok {
			applyMap(ev, e.endpointSlices, sliceKey(r), r, func() { e.res["endpointslices"].partial = true })
		}
	case "virtualmachines":
		if r, ok := decodeVM(raw); ok {
			applyMap(ev, e.vms, nsName(r.namespace, r.name), r, func() { e.res["virtualmachines"].partial = true })
		}
	case "virtualmachineinstances":
		if r, ok := decodeVMI(raw); ok {
			applyMap(ev, e.vmis, nsName(r.namespace, r.name), r, func() { e.res["virtualmachineinstances"].partial = true })
		}
	}
}

// applyMap applies ADDED/MODIFIED/DELETED to a typed cache map, respecting the
// per-resource object budget (a new object beyond the cap is dropped + partial).
func applyMap[V any](ev string, m map[string]V, key string, val V, onOverflow func()) {
	if ev == "DELETED" {
		delete(m, key)
		return
	}
	if _, present := m[key]; present || len(m) < maxObjectsPerResource {
		m[key] = val
	} else {
		onOverflow()
	}
}

func (e *clusterEngine) setState(label string, s resState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.res[label] = &s
}

// view composes the cluster's current ClusterView, aggregating per-resource
// health/sync and gating derived conclusions (G6) on synced, unrestricted facets.
func (e *clusterEngine) view() ClusterView {
	e.mu.Lock()
	defer e.mu.Unlock()
	health := WatchLive
	sync := SyncSynced
	partial := false
	note := ""
	synced := map[string]bool{}
	restricted := map[string]bool{}
	partialL := map[string]bool{}
	for _, l := range e.core {
		r := e.res[l]
		health = worseHealth(health, r.health)
		if !r.synced {
			sync = SyncSyncing
		}
		synced[l] = r.synced
		restricted[l] = r.health == WatchRestricted
		partialL[l] = r.partial
		partial = partial || r.partial
		if note == "" {
			note = r.note
		}
	}
	if partial && sync == SyncSynced {
		sync = SyncPartial
	}
	derive := synced["services"] && synced["endpointslices"] && synced["pods"] &&
		!restricted["services"] && !restricted["endpointslices"] && !restricted["pods"] &&
		!partialL["services"] && !partialL["endpointslices"] && !partialL["pods"]

	c := caches{
		nodes: e.nodes, pods: e.pods, deployments: e.deployments,
		replicaSets: e.replicaSets, services: e.services, endpointSlices: e.endpointSlices,
		metrics: e.metricsSamples, metricsState: e.metricsFeed,
	}
	cv := buildClusterView(e.target.ID, e.target.Name, health, sync, note, derive, c)
	if e.gpuMode {
		cv.GPUObserved = true
		cv.DCGM, cv.DCGMNote, cv.HAMi, cv.HAMiNote = e.dcgmFeed, e.dcgmNote, e.hamiFeed, e.hamiNote
		cv.GPUTrusted = e.gpuTrusted
		cv.GPUHosts = buildGPU(gpuCaches{
			nodes: e.nodes, pods: e.pods, vmis: e.vmis, pci: e.pci, mdev: e.mdev,
			dcgm: e.dcgm, hami: e.hami, metrics: e.metricsSamples, feed: e.metricsFeed, now: e.now(),
		})
	}
	if e.vmMode {
		cv.KubeVirt, cv.KubeVirtNote = kubeVirtState(e.res)
		cv.Guest, cv.GuestNote, cv.Launcher = e.guestFeed, e.guestNote, e.launcherFeed
		if cv.KubeVirt == KubeVirtLive {
			cv.VMs = buildVMs(vmCaches{
				vms: e.vms, vmis: e.vmis, pods: e.pods, guest: e.guest,
				launcher: e.launcher, launchers: e.launcherFeed, now: e.now(),
			})
		}
	}

	// Observed active-backend switch: remember the last derived active revision
	// per service and surface PrevRev when it changes (G6-gated via derive).
	for i := range cv.Services {
		s := &cv.Services[i]
		key := nsName(s.Namespace, s.Name)
		if s.ActiveRev != "" {
			if prev := e.lastActiveRev[key]; prev != "" && prev != s.ActiveRev {
				s.PrevRev = prev
			}
			e.lastActiveRev[key] = s.ActiveRev
		}
	}
	return cv
}

func worseHealth(a, b WatchHealth) WatchHealth {
	rank := map[WatchHealth]int{WatchLive: 0, WatchReconnecting: 1, WatchRestricted: 2, WatchDisconnected: 3}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

func healthFor(st kube.State) WatchHealth {
	switch st {
	case kube.Forbidden:
		return WatchRestricted
	case kube.Unauthorized, kube.Offline, kube.TLSRejected, kube.Missing:
		return WatchDisconnected
	default: // TimedOut, Throttled, Unavailable, Unexpected, Redirect, Cancelled, …
		return WatchReconnecting
	}
}

func noteFor(st kube.State) string {
	switch st {
	case kube.Forbidden:
		return "RBAC denied for part of the read"
	case kube.Unauthorized:
		return "credentials rejected"
	default:
		return string(st)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func nextBackoff(d time.Duration) time.Duration {
	d *= 2
	if d > maxBackoff {
		d = maxBackoff
	}
	return d
}

// jitterSeconds keeps watch durations from re-establishing in lockstep.
func jitterSeconds(id fleet.ID) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id.Source + "\x00" + id.Context))
	return watchSeconds - int(h.Sum32()%60)
}

// --- LiveSource ---

type LiveSource struct {
	engines  []*clusterEngine
	updates  chan Snapshot
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	now      func() time.Time
	stopOnce sync.Once
}

// NewLiveSource builds a watcher client per target and starts observing. It is
// read-only; targets carry separately-authorized read-only credentials.
func NewLiveSource(targets []Target) (*LiveSource, error) {
	return newLiveSource(targets, newClusterEngine)
}

// NewVMLiveSource observes the KubeVirt virtual machines of the targets through
// the same bounded, read-only engine (VM topology and the VM table).
func NewVMLiveSource(targets []Target) (*LiveSource, error) {
	return newLiveSource(targets, newVMEngine)
}

func newLiveSource(targets []Target, engine func(Target, liveClient) *clusterEngine) (*LiveSource, error) {
	ctx, cancel := context.WithCancel(context.Background())
	l := &LiveSource{updates: make(chan Snapshot, 1), cancel: cancel, now: time.Now}
	for _, t := range targets {
		client, err := kube.NewWatchClient(t.Material)
		if err != nil {
			cancel()
			l.Stop()
			return nil, err
		}
		l.engines = append(l.engines, engine(t, client))
	}
	l.start(ctx)
	return l, nil
}

// startWith is the test entry point: inject engines (with fake clients) directly.
func startWith(engines []*clusterEngine) *LiveSource {
	ctx, cancel := context.WithCancel(context.Background())
	l := &LiveSource{engines: engines, updates: make(chan Snapshot, 1), cancel: cancel, now: time.Now}
	l.start(ctx)
	return l
}

func (l *LiveSource) start(ctx context.Context) {
	for _, e := range l.engines {
		e.run(ctx, &l.wg)
	}
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		t := time.NewTicker(coalesceEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				l.emit()
			}
		}
	}()
}

func (l *LiveSource) emit() {
	snap := l.Snapshot()
	select {
	case l.updates <- snap:
	default:
		select {
		case <-l.updates:
		default:
		}
		select {
		case l.updates <- snap:
		default:
		}
	}
}

// Snapshot composes the current view across all clusters.
func (l *LiveSource) Snapshot() Snapshot {
	snap := Snapshot{Observed: l.now()}
	for _, e := range l.engines {
		snap.Clusters = append(snap.Clusters, e.view())
	}
	return snap
}

func (l *LiveSource) Updates() <-chan Snapshot { return l.updates }

// Stop cancels every watch, joins all goroutines, closes clients and the update
// channel. Idempotent and leak-free.
func (l *LiveSource) Stop() {
	l.stopOnce.Do(func() {
		l.cancel()
		l.wg.Wait()
		for _, e := range l.engines {
			e.client.Close()
		}
		close(l.updates)
	})
}
