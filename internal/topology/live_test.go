package topology

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

// fakeClient is a scripted liveClient. Nodes always list empty and block on
// watch; pods follow podLists across relists and (optionally) fail with listErr.
type fakeClient struct {
	mu         sync.Mutex
	podLists   [][]string
	podListIx  int
	podWatchN  int
	listErr    kube.State
	nodeList   []string   // v1 Node objects (optional)
	metricList []string   // metrics.k8s.io NodeMetrics objects (optional)
	metricErr  kube.State // when set, the node-metrics list fails
}

func (f *fakeClient) List(ctx context.Context, d resource.Definition, ns string, mp, mi int, fn func(json.RawMessage) error) (string, bool, kube.State) {
	if d.GroupVersion == "metrics.k8s.io/v1beta1" {
		f.mu.Lock()
		me := f.metricErr
		f.mu.Unlock()
		if me != "" {
			return "", false, me
		}
		for _, m := range f.metricList {
			if err := fn(json.RawMessage(m)); err != nil {
				return "", false, kube.Unexpected
			}
		}
		return "0", true, kube.Responded
	}
	if d.Plural == "nodes" {
		for _, n := range f.nodeList {
			if err := fn(json.RawMessage(n)); err != nil {
				return "", false, kube.Unexpected
			}
		}
		return "0", true, kube.Responded
	}
	if d.Plural != "pods" {
		return "0", true, kube.Responded
	}
	f.mu.Lock()
	if f.listErr != "" {
		err := f.listErr
		f.mu.Unlock()
		return "", false, err
	}
	ix := f.podListIx
	if ix < len(f.podLists)-1 {
		f.podListIx++
	}
	f.mu.Unlock()
	if len(f.podLists) == 0 {
		return "100", true, kube.Responded
	}
	for _, p := range f.podLists[ix] {
		if err := fn(json.RawMessage(p)); err != nil {
			return "", false, kube.Unexpected
		}
	}
	return "100", true, kube.Responded
}

func (f *fakeClient) ListLabeled(ctx context.Context, d resource.Definition, sel string, mp, mi int, fn func(json.RawMessage) error) (string, bool, kube.State) {
	return "", false, kube.Forbidden
}

func (f *fakeClient) Scrape(ctx context.Context, ns, pod string, fn func([]byte) error) kube.State {
	return kube.Forbidden
}

func (f *fakeClient) ScrapeExporter(ctx context.Context, e kube.Exporter, ns, pod string, fn func([]byte) error) kube.State {
	return kube.Forbidden
}

func (f *fakeClient) Watch(ctx context.Context, d resource.Definition, ns, rv string, ts int, fn func(string, json.RawMessage) error) (string, kube.State) {
	if d.Plural != "pods" {
		<-ctx.Done()
		return rv, kube.Cancelled
	}
	f.mu.Lock()
	n := f.podWatchN
	f.podWatchN++
	f.mu.Unlock()
	if n == 0 && f.listErr == "" {
		return rv, kube.Expired // force exactly one relist
	}
	<-ctx.Done()
	return rv, kube.Cancelled
}

func (f *fakeClient) Close() {}

func waitFor(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}

func podUIDs(cv ClusterView) map[string]bool {
	m := map[string]bool{}
	for _, n := range cv.Nodes {
		for _, p := range n.Pods {
			m[p.UID] = true
		}
	}
	for _, p := range cv.Unscheduled {
		m[p.UID] = true
	}
	return m
}

func pod(uid string) string {
	return `{"metadata":{"uid":"` + uid + `","name":"` + uid + `","namespace":"shop"},"spec":{"nodeName":"n1"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}`
}

func testTarget() Target {
	return Target{ID: fleet.ID{Source: "s", Context: "c"}, Name: "c"}
}

func TestEngineRelistReplaceRemovesGhost(t *testing.T) {
	fake := &fakeClient{podLists: [][]string{{pod("a"), pod("b")}, {pod("b")}}}
	e := newClusterEngine(testTarget(), fake)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	e.run(ctx, &wg)
	defer func() { cancel(); wg.Wait() }()

	// After the 410-driven relist, the cache is replaced and ghost "a" is gone.
	waitFor(t, 5*time.Second, func() bool {
		u := podUIDs(e.view())
		return len(u) == 1 && u["b"]
	})
}

func TestEngineForbiddenMarksRestricted(t *testing.T) {
	e := newClusterEngine(testTarget(), &fakeClient{listErr: kube.Forbidden})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	e.run(ctx, &wg)
	defer func() { cancel(); wg.Wait() }()

	waitFor(t, 5*time.Second, func() bool {
		cv := e.view()
		return cv.Watch == WatchRestricted && cv.Note != ""
	})
}

func TestLiveSourceStopIsCleanAndIdempotent(t *testing.T) {
	e := newClusterEngine(testTarget(), &fakeClient{podLists: [][]string{{pod("a")}}})
	l := startWith([]*clusterEngine{e})
	_ = l.Snapshot()

	done := make(chan struct{})
	go func() { l.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop hung — goroutines not joined (leak)")
	}
	l.Stop() // idempotent
	if _, open := <-l.Updates(); open {
		t.Fatal("Updates channel should be closed after Stop")
	}
}

func nodeObj(name, cpu, mem string) string {
	return `{"metadata":{"name":"` + name + `"},"status":{"conditions":[{"type":"Ready","status":"True"}],` +
		`"allocatable":{"cpu":"` + cpu + `","memory":"` + mem + `"}}}`
}

func nodeMetric(name, cpu, mem string) string {
	return `{"metadata":{"name":"` + name + `"},"usage":{"cpu":"` + cpu + `","memory":"` + mem + `"}}`
}

func clusterNode(cv ClusterView, name string) (Node, bool) {
	for _, n := range cv.Nodes {
		if n.Name == name {
			return n, true
		}
	}
	return Node{}, false
}

// Live node utilization: allocatable from the Node object and usage from the
// metrics.k8s.io poll compose into Fresh meters with the observed percentage.
func TestLiveNodeMetricsPopulateMeters(t *testing.T) {
	f := &fakeClient{
		nodeList:   []string{nodeObj("n1", "4", "8Gi")},
		metricList: []string{nodeMetric("n1", "1", "2Gi")},
	}
	e := newClusterEngine(testTarget(), f)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	e.run(ctx, &wg)
	defer func() { cancel(); wg.Wait() }()

	waitFor(t, 5*time.Second, func() bool {
		cv := e.view()
		n, ok := clusterNode(cv, "n1")
		return cv.Metrics == FeedFresh && ok && n.CPU.State == FeedFresh && n.Mem.State == FeedFresh
	})
	cv := e.view()
	n, _ := clusterNode(cv, "n1")
	if got := n.CPU.Percent(); got != 25 { // 1 of 4 cores
		t.Fatalf("CPU percent = %d, want 25", got)
	}
	if got := n.Mem.Percent(); got != 25 { // 2 of 8 GiB
		t.Fatalf("Mem percent = %d, want 25", got)
	}
}

// Metrics unavailable (e.g. no metrics-server or RBAC denied): the feed stays
// Absent and meters never imply utilization, but allocatable is still observed.
func TestLiveNodeMetricsAbsentKeepsAllocatableOnly(t *testing.T) {
	f := &fakeClient{
		nodeList:  []string{nodeObj("n1", "4", "8Gi")},
		metricErr: kube.Forbidden,
	}
	e := newClusterEngine(testTarget(), f)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	e.run(ctx, &wg)
	defer func() { cancel(); wg.Wait() }()

	waitFor(t, 5*time.Second, func() bool {
		_, ok := clusterNode(e.view(), "n1")
		return ok
	})
	cv := e.view()
	if cv.Metrics == FeedFresh {
		t.Fatal("metrics feed must not be Fresh when the poll fails")
	}
	n, _ := clusterNode(cv, "n1")
	if n.CPU.State == FeedFresh || n.Mem.State == FeedFresh {
		t.Fatalf("meters must not be Fresh without usage: cpu=%s mem=%s", n.CPU.State, n.Mem.State)
	}
	if n.CPU.Allocatable != 4 || n.Mem.Allocatable != 8 {
		t.Fatalf("allocatable should still be observed: cpu=%v mem=%v", n.CPU.Allocatable, n.Mem.Allocatable)
	}
	if n.CPU.Percent() != -1 {
		t.Fatalf("percent should be -1 (uncomputable), got %d", n.CPU.Percent())
	}
}
