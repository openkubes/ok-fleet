package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// tallTopology is taller than any test viewport: 2 clusters × 4 nodes × 6 workloads.
func tallTopology() topology.Snapshot {
	var s topology.Snapshot
	for c := range 2 {
		cluster := topology.ClusterView{ID: fleet.ID{Source: fmt.Sprint(c), Context: fmt.Sprint(c)}, Name: fmt.Sprintf("cluster-%d", c), Watch: topology.WatchLive}
		for n := range 4 {
			node := topology.Node{Name: fmt.Sprintf("cluster-%d-node-%d", c, n), Ready: true}
			for w := range 6 {
				node.Pods = append(node.Pods, topology.Pod{UID: fmt.Sprintf("%d-%d-%d", c, n, w), Name: fmt.Sprintf("app-%d-x", w),
					Namespace: "demo", OwnerKind: "DaemonSet", OwnerName: fmt.Sprintf("app-%d", w), Phase: topology.PhaseRunning, Ready: true})
			}
			cluster.Nodes = append(cluster.Nodes, node)
		}
		s.Clusters = append(s.Clusters, cluster)
	}
	return s
}

func tallModel(t *testing.T) *Model {
	t.Helper()
	m := &Model{width: 80, height: 20, dark: true}
	m.enterLiveTopology(topology.NewFixtureSource(topology.Scenario{Name: "tall", Frames: []topology.Snapshot{tallTopology()}}))
	m.syncLive()
	return m
}

func frame(m *Model, w, h int) string { return ansi.Strip(strings.Join(m.topologyLines(w, h), "\n")) }

func TestLiveArrowNavigationRestoresTopOnReturn(t *testing.T) {
	m := tallModel(t)
	const w, h = 80, 20
	groups := len(m.liveGroups())
	if !strings.Contains(frame(m, w, h), "LIVE") {
		t.Fatal("initial view must show the top of the topology")
	}
	for i := 1; i < groups; i++ {
		m.topologyKey("down")
		if f := frame(m, w, h); !strings.Contains(f, selMarker) {
			t.Fatalf("selection hidden after %d steps down\n%s", i, f)
		}
	}
	if m.selectedGroup(m.liveGroups()) != groups-1 || m.scroll == 0 {
		t.Fatal("arrowing down should reach the last workload and scroll")
	}
	if !strings.Contains(frame(m, w, h), "terminating") {
		t.Fatal("the last workload should show the complete bottom (legend)")
	}
	for i := 1; i < groups; i++ {
		m.topologyKey("up")
		if f := frame(m, w, h); !strings.Contains(f, selMarker) {
			t.Fatalf("selection hidden after %d steps up\n%s", i, f)
		}
	}
	f := frame(m, w, h)
	if m.selectedGroup(m.liveGroups()) != 0 || m.scroll != 0 || !strings.Contains(f, "LIVE") ||
		!strings.Contains(f, "cluster-0  live") || !strings.Contains(f, "cluster-0-node-0") {
		t.Fatalf("returning to the first workload must restore the complete top\n%s", f)
	}
}

func TestLivePageAndHomeEndNavigation(t *testing.T) {
	m := tallModel(t)
	const w, h = 80, 20
	frame(m, w, h)
	total := len(m.renderLiveGrouped())

	m.topologyKey("pgdown")
	if m.scroll != h {
		t.Fatalf("PgDn should scroll one viewport: scroll=%d, want %d", m.scroll, h)
	}
	if f := frame(m, w, h); !strings.Contains(f, selMarker) || m.selectedGroup(m.liveGroups()) <= 0 {
		t.Fatalf("PgDn should select a workload visible on the new page\n%s", f)
	}
	before := m.scroll
	m.syncLive() // a live tick must not snap the page back to the selection
	frame(m, w, h)
	if m.scroll != before {
		t.Fatal("a live update moved the paged viewport")
	}
	for prev := -1; prev != m.scroll; frame(m, w, h) { // page until the view stops moving
		prev = m.scroll
		m.topologyKey("pgdown")
	}
	if frame(m, w, h); m.scroll != total-h {
		t.Fatalf("PgDn should stop at the end: scroll=%d, want %d", m.scroll, total-h)
	}
	for prev := -1; prev != m.scroll; frame(m, w, h) {
		prev = m.scroll
		m.topologyKey("pgup")
	}
	if f := frame(m, w, h); m.scroll != 0 || !strings.Contains(f, "LIVE") || !strings.Contains(f, selMarker) {
		t.Fatalf("PgUp should return to the top with a visible selection\n%s", f)
	}

	m.topologyKey("end")
	if f := frame(m, w, h); m.selectedGroup(m.liveGroups()) != len(m.liveGroups())-1 || !strings.Contains(f, "terminating") || !strings.Contains(f, selMarker) {
		t.Fatalf("End should select the last workload and show the bottom\n%s", f)
	}
	m.topologyKey("home")
	if f := frame(m, w, h); m.selectedGroup(m.liveGroups()) != 0 || m.scroll != 0 || !strings.Contains(f, "LIVE") {
		t.Fatalf("Home should select the first workload and show the top\n%s", f)
	}
	m.topologyKey("pgdown")
	m.topologyKey("down") // arrows resume from the page and follow again
	if f := frame(m, w, h); !strings.Contains(f, selMarker) {
		t.Fatalf("arrow after paging must keep the selection visible\n%s", f)
	}
}

func TestLiveSelectionSurvivesResize(t *testing.T) {
	m := New(t.Context(), app.New(fleet.Inputs{}), "Fixture Fleet")
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
	m.enterLiveTopology(topology.NewFixtureSource(topology.Scenario{Name: "tall", Frames: []topology.Snapshot{tallTopology()}}))
	m.syncLive()
	m.View()
	for range 9 {
		m.topologyKey("down")
		m.View()
	}
	want := m.topo.sel
	for _, size := range [][2]int{{90, 16}, {70, 12}, {240, 80}, {120, 24}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := ansi.Strip(m.View().Content)
		if m.topo.sel != want || !strings.Contains(view, selMarker) {
			t.Fatalf("resize to %v lost the selection\n%s", size, view)
		}
		if lines := len(m.renderLiveGrouped()); m.scroll > max(0, lines-m.topo.height) {
			t.Fatalf("resize to %v left scroll %d past the end (%d lines, %d visible)", size, m.scroll, lines, m.topo.height)
		}
	}
}

func TestPodListScrollIsBounded(t *testing.T) {
	m := tallModel(t)
	frame(m, 80, 6)
	m.topologyKey("enter")
	frame(m, 80, 6)
	for range 100 {
		m.topologyKey("down")
	}
	frame(m, 80, 6)
	end := m.scroll
	m.topologyKey("up")
	if frame(m, 80, 6); m.scroll != end-1 || end == 0 {
		t.Fatalf("one ↑ after over-scrolling must move the view: end=%d scroll=%d", end, m.scroll)
	}
	m.topologyKey("home")
	if frame(m, 80, 6); m.scroll != 0 {
		t.Fatal("Home should return to the top of the Pod list")
	}
	m.topologyKey("pgdown")
	if frame(m, 80, 6); m.scroll == 0 {
		t.Fatal("PgDn should page the Pod list")
	}
	m.topologyKey("end")
	if frame(m, 80, 6); m.scroll != end {
		t.Fatal("End should reach the bottom of the Pod list")
	}
	if f := m.footer(); !strings.Contains(f, "PgUp PgDn") || !strings.Contains(f, "Home End") {
		t.Fatalf("Pod list footer = %q", f)
	}
	m.topologyKey("esc")
	if f := m.footer(); !strings.Contains(f, "PgUp PgDn") || !strings.Contains(f, "Home End") {
		t.Fatalf("live footer = %q", f)
	}
}

func BenchmarkLivePageDown(b *testing.B) {
	m := &Model{width: 160, height: 40, dark: true}
	m.enterLiveTopology(topology.NewFixtureSource(topology.Scenario{Name: "tall", Frames: []topology.Snapshot{tallTopology()}}))
	m.syncLive()
	m.topologyLines(160, 20)
	for b.Loop() {
		m.topologyKey("pgdown")
		if m.scroll > 0 {
			m.topologyKey("home")
		}
	}
}
