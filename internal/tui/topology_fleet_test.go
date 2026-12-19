package tui

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// liveAPI is a read-only fake API server: lists are empty, watches are held
// open until the client hangs up, and open watches are counted. Any non-GET
// request fails the test.
func liveAPI(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var watches atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("read-only fixture received %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch {
		case r.URL.Path == "/version":
			json.NewEncoder(w).Encode(map[string]any{"gitVersion": "v1.34.1"})
		case strings.Contains(r.URL.Path, "metrics.k8s.io"):
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Query().Get("watch") == "true":
			watches.Add(1)
			defer watches.Add(-1)
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			json.NewEncoder(w).Encode(map[string]any{"apiVersion": "v1", "kind": "List",
				"metadata": map[string]any{"resourceVersion": "1"}, "items": []any{}})
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &watches
}

func liveMaterial(srv *httptest.Server) fleet.Material {
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	return fleet.Material{Server: srv.URL, Namespace: "default", Token: "t", CA: ca}
}

// Membership changes start and stop exactly one LiveSource each: a cluster
// that leaves releases all of its watches while the others keep theirs.
func TestLiveSetMembershipReleasesWatches(t *testing.T) {
	a, aw := liveAPI(t)
	b, bw := liveAPI(t)
	cand := func(name string, srv *httptest.Server) liveCandidate {
		return liveCandidate{id: fleet.ID{Source: name, Context: name}, name: name,
			material: func() (fleet.Material, error) { return liveMaterial(srv), nil }}
	}
	set := newLiveSet()
	t.Cleanup(set.Stop)

	set.sync([]liveCandidate{cand("a", a)})
	waitFor(t, "cluster a watches", func() bool { return aw.Load() > 0 })
	if bw.Load() != 0 || len(set.members) != 1 {
		t.Fatal("only the connected cluster may be watched")
	}

	set.sync([]liveCandidate{cand("a", a), cand("b", b)})
	waitFor(t, "cluster b watches", func() bool { return bw.Load() > 0 })
	if got := len(set.Snapshot().Clusters); got != 2 {
		t.Fatalf("merged snapshot has %d clusters, want 2", got)
	}

	set.sync([]liveCandidate{cand("b", b)})
	waitFor(t, "cluster a watches released", func() bool { return aw.Load() == 0 })
	if bw.Load() == 0 || len(set.members) != 1 {
		t.Fatal("removing a must not disturb b")
	}

	set.Stop()
	waitFor(t, "all watches released", func() bool { return bw.Load() == 0 })
	if _, open := <-set.Updates(); open || len(set.members) != 0 {
		t.Fatal("Stop must release every member and close Updates")
	}
}

// Run 5 regression inside live topology: the persistent fleet sidebar stays
// visible, Tab / arrows / Enter keep their fleet meaning, connecting adds the
// cluster to the topology, stopping a target drops it on the next tick, and
// Esc returns to the dashboard with focus restored.
func TestLiveTopologyKeepsFleetNavigationAndFollowsConnections(t *testing.T) {
	a, aw := liveAPI(t)
	b, bw := liveAPI(t)
	dir := t.TempDir()
	aPath, bPath := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	contextSource(t, a, aPath, "token: t")
	contextSource(t, b, bPath, "token: t")
	m := New(t.Context(), app.New(fleet.Inputs{Files: []string{aPath, bPath}}), "Fixture Fleet")
	t.Cleanup(m.Close)
	m.width, m.height = 160, 40

	_, connect := m.Update(m.discover()())
	if connect == nil {
		t.Fatal("startup did not connect the current context")
	}
	first := m.activeID()
	msg := connect()
	if batch, ok := msg.(tea.BatchMsg); ok {
		msg = batch[0]()
	}
	m.Update(msg)
	if m.monitor.Session(first) == nil {
		t.Fatal("current context was not connected")
	}

	m.launchLiveTopology()
	set := m.topo.live.(*liveSet)
	if len(set.members) != 1 || m.sidebarFocused() {
		t.Fatal("live topology should watch the connected cluster with the body focused")
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "FLEET") || !strings.Contains(view, "Live topology") {
		t.Fatalf("fleet sidebar must stay visible beside live topology\n%s", view)
	}
	if strings.Contains(view, "Play/Pause") {
		t.Fatal("live footer must not offer fixture playback")
	}

	// Tab focuses the fleet; ↓ selects the other target; Enter connects it.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !m.sidebarFocused() {
		t.Fatal("Tab did not focus the fleet sidebar")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	second := m.activeID()
	if second == first || m.screen != topologyScreen {
		t.Fatal("↓ in the focused sidebar must select the next target and stay in topology")
	}
	_, open := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if open == nil {
		t.Fatal("Enter on a disconnected target must connect it")
	}
	m.Update(open())
	if m.monitor.Session(second) == nil || len(set.members) != 2 || m.screen != topologyScreen {
		t.Fatal("connecting from the sidebar must add the cluster to live topology")
	}
	waitFor(t, "both clusters watched", func() bool { return aw.Load() > 0 && bw.Load() > 0 })
	// Not yet polled: the connection state is explicit and no health is claimed.
	if !strings.Contains(ansi.Strip(m.View().Content), "Connecting") {
		t.Fatal("selected target should state its connection explicitly")
	}

	// Stopping a target (palette action) drops it from topology on the next tick.
	m.monitor.Remove(first)
	m.Update(tick(1))
	if len(set.members) != 1 {
		t.Fatal("a stopped target must leave live topology")
	}
	waitFor(t, "stopped target watches released", func() bool { return aw.Load() == 0 })

	// Esc in the fleet leaves topology, stops all live sources and restores focus.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != dashboard || m.topo != nil {
		t.Fatal("Esc did not return to the fleet dashboard")
	}
	waitFor(t, "all live watches released", func() bool { return bw.Load() == 0 })
	if m.monitor.Session(second) == nil {
		t.Fatal("leaving topology must not disconnect fleet targets")
	}
}

func TestSidebarSeparatesConnectionFromHealth(t *testing.T) {
	for _, tc := range []struct {
		probe kube.State
		glyph string
		label string
	}{
		{kube.Responded, "●", "Connected"},
		{kube.Forbidden, "●", "Connected"},
		{kube.Throttled, "●", "Connected"},
		{"", "◌", "Connecting"},
		{kube.Offline, "×", "Offline"},
		{kube.Unauthorized, "×", "Unauthorized"},
		{kube.TLSRejected, "×", "TLS rejected"},
	} {
		l := monitoredLink(app.Status{Latest: app.Snapshot{Summary: kube.Summary{Connection: kube.Result{State: tc.probe}}}})
		if l.glyph != tc.glyph || l.label != tc.label {
			t.Errorf("probe %q: link = %q %q, want %q %q", tc.probe, l.glyph, l.label, tc.glyph, tc.label)
		}
	}

	m := &Model{width: 120, height: 30}
	connected := m.sidebarDetails(sidebarStatus{tone: resource.Healthy, label: "Healthy", coverage: app.CoverageComplete,
		link: link{"●", linkConnected, resource.Healthy}}, 24)
	if len(connected) < 2 || !strings.Contains(ansi.Strip(connected[0]), "Connected") || !strings.Contains(ansi.Strip(connected[1]), "Healthy") {
		t.Fatalf("connected target must show connection, then health: %q", connected)
	}
	offline := m.sidebarDetails(sidebarStatus{tone: resource.Failed, label: "Unknown",
		link: link{"×", "Offline", resource.Failed}, reasons: []string{"HTTPS endpoint could not be reached"}}, 24)
	if text := ansi.Strip(strings.Join(offline, " ")); !strings.Contains(text, "Offline") || strings.Contains(text, "Unknown") {
		t.Fatalf("a disconnected target must not claim health: %q", offline)
	}
}

func TestWorkloadNamesReplaceRevisionHashes(t *testing.T) {
	deployments := map[string]bool{"kube-system/coredns": true}
	for _, tc := range []struct {
		pod        topology.Pod
		node       string
		kind, name string
	}{
		{topology.Pod{Namespace: "kube-system", OwnerKind: "ReplicaSet", OwnerName: "coredns-7d94bccc68", Revision: "7d94bccc68"}, "n1", "Deployment", "coredns"},
		{topology.Pod{Namespace: "demo", OwnerKind: "ReplicaSet", OwnerName: "web-5c8", Revision: "5c8"}, "n1", "ReplicaSet", "web"},
		{topology.Pod{Namespace: "demo", OwnerKind: "ReplicaSet", OwnerName: "plain-rs"}, "n1", "ReplicaSet", "plain-rs"},
		{topology.Pod{Name: "cilium-x1", OwnerKind: "DaemonSet", OwnerName: "cilium"}, "n1", "DaemonSet", "cilium"},
		{topology.Pod{Name: "db-0", OwnerKind: "StatefulSet", OwnerName: "db"}, "n1", "StatefulSet", "db"},
		{topology.Pod{Name: "kube-apiserver-ok-ai-cp-v45mv", OwnerKind: "Node", OwnerName: "ok-ai-cp-v45mv"}, "ok-ai-cp-v45mv", "Static Pod", "kube-apiserver"},
		{topology.Pod{Name: "debug"}, "n1", "Pod", "debug"},
	} {
		if kind, name := workloadOf(tc.pod, tc.node, deployments); kind != tc.kind || name != tc.name {
			t.Errorf("%+v: got %s %q, want %s %q", tc.pod, kind, name, tc.kind, tc.name)
		}
	}
}

func liveFixture() topology.Snapshot {
	long := "ok-iot-cp-7f5dd4276432-1c5a2efd-wjtl6"
	pod := func(name, ns, owner, rev string, phase topology.Phase, ready bool) topology.Pod {
		return topology.Pod{UID: name, Name: name, Namespace: ns, OwnerKind: "ReplicaSet", OwnerName: owner, Revision: rev, Phase: phase, Ready: ready}
	}
	cluster := func(name string) topology.ClusterView {
		return topology.ClusterView{
			ID: fleet.ID{Source: name, Context: name}, Name: name, Watch: topology.WatchLive,
			Workloads: []topology.Workload{{Namespace: "kube-system", Name: "coredns"}},
			Nodes: []topology.Node{{Name: long, Ready: true, Pods: []topology.Pod{
				pod("coredns-7d94bccc68-a", "kube-system", "coredns-7d94bccc68", "7d94bccc68", topology.PhaseRunning, true),
				pod("coredns-7d94bccc68-b", "kube-system", "coredns-7d94bccc68", "7d94bccc68", topology.PhasePending, false),
				{UID: "x", Name: "evil", Namespace: "demo", Phase: topology.PhasePending, Reason: "bad\x1b]0;pwned\x07reason"},
			}}},
		}
	}
	return topology.Snapshot{Clusters: []topology.ClusterView{cluster("ok-ai"), cluster("ok-iot")}}
}

func TestLiveTopologyGroupsWorkloadsResponsivelyWithDrillDown(t *testing.T) {
	m := &Model{width: 200, height: 60, dark: true}
	m.enterLiveTopology(topology.NewFixtureSource(topology.Scenario{Name: "live", Frames: []topology.Snapshot{liveFixture()}}))
	m.syncLive()
	wide := ansi.Strip(strings.Join(m.topologyLines(200, 60), "\n"))
	for _, want := range []string{"ok-iot-cp-7f5dd4276432-1c5a2efd-wjtl6", "coredns", "1/2 · 1 pending", selMarker} {
		if !strings.Contains(wide, want) {
			t.Fatalf("live render missing %q\n%s", want, wide)
		}
	}
	if strings.Contains(wide, "7d94bccc68") || strings.Contains(wide, "\x1b]0;") {
		t.Fatalf("live render must show workload names, not hashes or raw escapes\n%s", wide)
	}
	sideBySide := false
	for _, l := range strings.Split(wide, "\n") {
		sideBySide = sideBySide || (strings.Contains(l, "ok-ai") && strings.Contains(l, "ok-iot"))
	}
	if !sideBySide {
		t.Fatal("two clusters should render side by side when the body is wide")
	}
	for _, l := range strings.Split(ansi.Strip(strings.Join(m.topologyLines(60, 80), "\n")), "\n") {
		if ansi.StringWidth(l) > 60 || (strings.Contains(l, "ok-ai") && strings.Contains(l, "ok-iot")) {
			t.Fatalf("narrow body must stack clusters within its width: %q", l)
		}
	}

	m.topologyKey("enter")
	pods := ansi.Strip(strings.Join(m.topologyLines(200, 60), "\n"))
	for _, want := range []string{"kube-system/coredns", "(Deployment)", "coredns-7d94bccc68-a", "coredns-7d94bccc68-b", "Pending"} {
		if !strings.Contains(pods, want) {
			t.Fatalf("drill-down missing %q\n%s", want, pods)
		}
	}
	m.topologyKey("esc")
	if !m.topo.isLive || m.topo.drill || m.screen != topologyScreen {
		t.Fatal("Esc in the Pod list should return to the topology")
	}
	m.topologyKey("down")
	m.topologyKey("enter")
	if pods := ansi.Strip(strings.Join(m.topologyLines(200, 60), "\n")); strings.Contains(pods, "\x1b") || !strings.Contains(pods, "evil") {
		t.Fatalf("drill-down must sanitize cluster text\n%q", pods)
	}
}

func TestLiveFooterOmitsFixtureControls(t *testing.T) {
	m := &Model{width: 160, height: 40}
	m.enterTopology()
	if !strings.Contains(m.footer(), "Play/Pause") {
		t.Fatal("fixture playback keeps its controls")
	}
	m.enterLiveTopology(topology.NewFixtureSource(topology.TwoClusterBaseline()))
	if f := m.footer(); strings.Contains(f, "Play/Pause") || strings.Contains(f, "Scenario") || !strings.Contains(f, "Enter Pods") {
		t.Fatalf("live footer = %q", f)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if f := m.footer(); !strings.Contains(f, "Enter Connect") {
		t.Fatalf("focused fleet footer = %q", f)
	}
}

func simulatedClusters(n int) topology.Snapshot {
	var s topology.Snapshot
	for i := range n {
		name := fmt.Sprintf("c%02d", i+1)
		s.Clusters = append(s.Clusters, topology.ClusterView{
			ID: fleet.ID{Source: name, Context: name}, Name: name, Watch: topology.WatchLive,
			Nodes: []topology.Node{{Name: name + "-node-1", Ready: true, Pods: []topology.Pod{
				{UID: name, Name: "web-1", Namespace: "demo", OwnerKind: "DaemonSet", OwnerName: "web", Phase: topology.PhaseRunning, Ready: true},
			}}},
		})
	}
	return s
}

// Live topology lays out any number of clusters: as many columns as fit at the
// minimum card width, wrapping the rest onto further rows, in fleet order and
// never wider than the available body.
func TestLiveTopologyWrapsAnyNumberOfClusters(t *testing.T) {
	header := regexp.MustCompile(`c(\d\d)  live`)
	for _, n := range []int{1, 2, 3, 4, 10} {
		for _, width := range []int{40, 60, 100, 140, 200, 300} {
			t.Run(fmt.Sprintf("%d clusters at %d columns", n, width), func(t *testing.T) {
				m := &Model{width: width, height: 50, dark: true}
				m.enterLiveTopology(topology.NewFixtureSource(topology.Scenario{Name: "n", Frames: []topology.Snapshot{simulatedClusters(n)}}))
				m.syncLive()
				perRow := min(n, max(1, (width+liveGap)/(liveMinCard+liveGap)))

				var order []string
				rows := 0
				for _, line := range m.topologyLines(width, 1000) {
					plain := ansi.Strip(line)
					if w := ansi.StringWidth(plain); w > width {
						t.Fatalf("line is %d wide, body is %d: %q", w, width, plain)
					}
					found := header.FindAllStringSubmatch(plain, -1)
					if len(found) == 0 {
						continue
					}
					want := perRow
					if rows == (n-1)/perRow { // last row holds the remainder
						want = n - rows*perRow
					}
					if len(found) != want {
						t.Fatalf("row %d has %d clusters, want %d: %q", rows+1, len(found), want, plain)
					}
					for _, f := range found {
						order = append(order, f[1])
					}
					rows++
				}
				if len(order) != n {
					t.Fatalf("rendered %d cluster headers, want %d", len(order), n)
				}
				for i, id := range order {
					if id != fmt.Sprintf("%02d", i+1) {
						t.Fatalf("clusters out of fleet order: %v", order)
					}
				}
			})
		}
	}
}
