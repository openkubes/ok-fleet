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
	mu        sync.Mutex
	podLists  [][]string
	podListIx int
	podWatchN int
	listErr   kube.State
}

func (f *fakeClient) List(ctx context.Context, d resource.Definition, ns string, mp, mi int, fn func(json.RawMessage) error) (string, bool, kube.State) {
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
