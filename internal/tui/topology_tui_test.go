package tui

import (
	"strings"
	"testing"

	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/topology"
)

func scenarioIndex(m *Model, name string) int {
	for i, s := range m.topo.scenarios {
		if s.Name == name {
			return i
		}
	}
	return -1
}

func TestTopologyScreenWiring(t *testing.T) {
	m := &Model{width: 120, height: 30, dark: true}
	if cmd := m.enterTopology(); cmd != nil {
		t.Fatal("enterTopology should not return a command")
	}
	if m.screen != topologyScreen || m.topo == nil {
		t.Fatal("enterTopology did not open the topology screen")
	}
	if len(m.topo.scenarios) != 6 {
		t.Fatalf("want 6 fixture scenarios, got %d", len(m.topo.scenarios))
	}

	out := strings.Join(m.topologyLines(m.width, m.panelHeight()), "\n")
	for _, want := range []string{"FIXTURE PLAYBACK", "ok-infra"} {
		if !strings.Contains(out, want) {
			t.Fatalf("topology render missing %q\n%s", want, out)
		}
	}
	// Mono toggle must not panic and must still render.
	m.topologyKey("c")
	if len(m.topologyLines(m.width, m.panelHeight())) == 0 {
		t.Fatal("mono render produced no lines")
	}
	m.topologyKey("c")

	// ] switches scenario.
	start := m.topo.index
	m.topologyKey("]")
	if m.topo.index == start {
		t.Fatal("] did not switch scenario")
	}

	// blue-green advances the observed endpoint switch.
	bg := scenarioIndex(m, "blue-green")
	if bg < 0 {
		t.Fatal("blue-green scenario missing")
	}
	m.topo.load(bg)
	if got := m.topo.snap.Clusters[0].Services[0].ActiveRev; got != "r12" {
		t.Fatalf("blue-green frame 0 active rev = %q, want r12", got)
	}
	m.topo.advance()
	if got := m.topo.snap.Clusters[0].Services[0].ActiveRev; got != "r13" {
		t.Fatalf("after advance active rev = %q, want r13", got)
	}

	// Stepping past the last frame loops back to the start.
	last := m.topo.scenario()
	for i := 0; i < len(last.Frames)+2; i++ {
		m.topo.advance()
	}
	if m.topo.snap.Observed.IsZero() {
		t.Fatal("looped snapshot should still be a valid frame")
	}

	// esc exits and tears down the source.
	m.topologyKey("esc")
	if m.screen != dashboard || m.topo != nil {
		t.Fatal("esc did not exit the topology screen")
	}
}

func TestTopologyPaletteCommand(t *testing.T) {
	m := &Model{width: 100, height: 28, dark: true, monitor: app.NewMonitor()}
	found := false
	for _, c := range m.commands() {
		if c.key == "topology" {
			found = true
			c.run()
		}
	}
	if !found {
		t.Fatal(":topology command not registered")
	}
	if m.screen != topologyScreen {
		t.Fatal(":topology did not open the topology screen")
	}
}

func TestTopologyLiveModeRendersFromSource(t *testing.T) {
	m := &Model{width: 120, height: 30, dark: true}
	src := topology.NewFixtureSource(topology.TwoClusterBaseline())
	m.enterLiveTopology(src)
	if m.screen != topologyScreen || !m.topo.isLive {
		t.Fatal("did not enter live mode")
	}
	out := strings.Join(m.topologyLines(m.width, m.panelHeight()), "\n")
	if !strings.Contains(out, "LIVE") || strings.Contains(out, "FIXTURE PLAYBACK") {
		t.Fatalf("expected LIVE banner, not fixture\n%s", out)
	}
	if !strings.Contains(out, "ok-infra") {
		t.Fatalf("live render missing cluster\n%s", out)
	}
	// Scenario-switch keys are inert in live mode (no scenarios, no panic).
	m.topologyKey("]")
	m.topologyKey("[")
	m.topologyKey("esc")
	if m.screen != dashboard || m.topo != nil {
		t.Fatal("esc did not exit live mode")
	}
}

func TestTopologyLiveNoClustersShowsNotice(t *testing.T) {
	m := &Model{width: 100, height: 28, dark: true}
	m.enterLiveTopology(nil)
	out := strings.Join(m.topologyLines(m.width, m.panelHeight()), "\n")
	if !strings.Contains(out, "Connect a read-only cluster") {
		t.Fatalf("no-cluster live should prompt to connect a read-only cluster\n%s", out)
	}
	if !strings.Contains(out, "read-only") {
		t.Fatalf("notice should state read-only\n%s", out)
	}
}

// launchLiveTopology with nothing connected must not contact a cluster: it falls
// back to the notice (live == nil) rather than constructing a LiveSource.
func TestLaunchLiveTopologyNoTargetsFallsBack(t *testing.T) {
	m := &Model{width: 100, height: 28, dark: true} // monitor == nil → no targets
	m.launchLiveTopology()
	if m.topo == nil || !m.topo.isLive {
		t.Fatal("did not enter live mode")
	}
	// Membership follows the fleet, so an empty set waits for connections; it
	// must hold no LiveSource and contact no cluster while none are connected.
	if set, ok := m.topo.live.(*liveSet); !ok || len(set.members) != 0 {
		t.Fatal("expected no LiveSource when no clusters are connected")
	}
	out := strings.Join(m.topologyLines(m.width, m.panelHeight()), "\n")
	if !strings.Contains(out, "Connect a read-only cluster") {
		t.Fatalf("expected connect-a-cluster notice\n%s", out)
	}
}
