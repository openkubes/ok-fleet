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
)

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
	Watch(ctx context.Context, d resource.Definition, ns, rv string, timeoutSeconds int, fn func(string, json.RawMessage) error) (string, kube.State)
	Close()
}

type resState struct {
	synced, partial bool
	health          WatchHealth
	note            string
}

type clusterEngine struct {
	target Target
	client liveClient

	mu    sync.Mutex
	nodes map[string]nodeRec
	pods  map[string]podRec
	res   map[string]*resState
}

func newClusterEngine(t Target, c liveClient) *clusterEngine {
	return &clusterEngine{
		target: t, client: c,
		nodes: map[string]nodeRec{}, pods: map[string]podRec{},
		res: map[string]*resState{"nodes": {health: WatchReconnecting}, "pods": {health: WatchReconnecting}},
	}
}

func (e *clusterEngine) run(ctx context.Context, wg *sync.WaitGroup) {
	nodes, _ := resource.Nodes.Definition()
	pods, _ := resource.Pods.Definition()
	wg.Add(2)
	go func() { defer wg.Done(); e.loop(ctx, "nodes", nodes) }()
	go func() { defer wg.Done(); e.loop(ctx, "pods", pods) }()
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
			e.setState(label, resState{health: healthFor(st), note: noteFor(st)})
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
				e.setState(label, resState{synced: true, health: healthFor(wst), note: noteFor(wst)})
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
	switch label {
	case "nodes":
		m := make(map[string]nodeRec, len(items))
		for _, raw := range items {
			if len(m) >= maxObjectsPerResource {
				truncated = true
				break
			}
			if rec, ok := decodeNode(raw); ok {
				m[rec.name] = rec
			}
		}
		e.nodes = m
	case "pods":
		m := make(map[string]podRec, len(items))
		for _, raw := range items {
			if len(m) >= maxObjectsPerResource {
				truncated = true
				break
			}
			if rec, ok := decodePod(raw); ok {
				m[rec.uid] = rec
			}
		}
		e.pods = m
	}
	return truncated
}

func (e *clusterEngine) apply(label, ev string, raw json.RawMessage) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch label {
	case "nodes":
		rec, ok := decodeNode(raw)
		if !ok {
			return
		}
		if ev == "DELETED" {
			delete(e.nodes, rec.name)
		} else if _, present := e.nodes[rec.name]; present || len(e.nodes) < maxObjectsPerResource {
			e.nodes[rec.name] = rec
		} else {
			e.res["nodes"].partial = true
		}
	case "pods":
		rec, ok := decodePod(raw)
		if !ok {
			return
		}
		if ev == "DELETED" {
			delete(e.pods, rec.uid)
		} else if _, present := e.pods[rec.uid]; present || len(e.pods) < maxObjectsPerResource {
			e.pods[rec.uid] = rec
		} else {
			e.res["pods"].partial = true
		}
	}
}

func (e *clusterEngine) setState(label string, s resState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.res[label] = &s
}

// view composes the cluster's current ClusterView, aggregating per-resource
// health and sync. A partial or restricted facet yields a Partial sync state.
func (e *clusterEngine) view() ClusterView {
	e.mu.Lock()
	defer e.mu.Unlock()
	health := WatchLive
	sync := SyncSynced
	partial := false
	note := ""
	for _, label := range []string{"nodes", "pods"} {
		r := e.res[label]
		health = worseHealth(health, r.health)
		if !r.synced {
			sync = SyncSyncing
		}
		partial = partial || r.partial
		if note == "" {
			note = r.note
		}
	}
	if partial && sync == SyncSynced {
		sync = SyncPartial
	}
	return buildClusterView(e.target.ID, e.target.Name, health, sync, note, e.nodes, e.pods)
}

// worseHealth returns the more degraded of two watch-health states.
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
	default: // TimedOut, Throttled, Unavailable, Unexpected, Redirect, …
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
	ctx, cancel := context.WithCancel(context.Background())
	l := &LiveSource{updates: make(chan Snapshot, 1), cancel: cancel, now: time.Now}
	for _, t := range targets {
		client, err := kube.NewWatchClient(t.Material)
		if err != nil {
			cancel()
			l.Stop()
			return nil, err
		}
		l.engines = append(l.engines, newClusterEngine(t, client))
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
