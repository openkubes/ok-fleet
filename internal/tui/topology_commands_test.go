package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
)

// runCommand types a palette command and presses Enter, as a user would.
func runCommand(t *testing.T, m *Model, cmd string) string {
	t.Helper()
	m.Update(key(':'))
	if m.screen != palette {
		t.Fatal(": did not open the command palette")
	}
	m.command.SetValue(cmd)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return ansi.Strip(m.View().Content)
}

// Live Topology and the Topology Demo are distinct commands with distinct
// titles; live never shows simulated data, and switching releases the other.
func TestTopologyCommandsSeparateLiveFromDemo(t *testing.T) {
	m := New(t.Context(), app.New(fleet.Inputs{}), "OpenKubes OK Fleet")
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})

	for _, cmd := range []string{":topology", ":topology-live"} {
		view := runCommand(t, m, cmd)
		if m.screen != topologyScreen || m.topo == nil || !m.topo.isLive {
			t.Fatalf("%s did not open Live Topology", cmd)
		}
		if !strings.Contains(view, "OpenKubes OK Fleet  |  Live Topology") {
			t.Fatalf("%s: wrong title\n%s", cmd, view)
		}
		// No clusters connected: a notice, never a silent fallback to simulation.
		if m.topo.source != nil || len(m.topo.scenarios) != 0 || len(m.topo.snap.Clusters) != 0 ||
			strings.Contains(view, "DEMO") || strings.Contains(view, "ok-infra") || !strings.Contains(view, ":demo") {
			t.Fatalf("%s: live topology must not show simulated data\n%s", cmd, view)
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	}

	for _, cmd := range []string{":demo", ":topology-demo"} {
		view := runCommand(t, m, cmd)
		if m.screen != topologyScreen || m.topo == nil || m.topo.isLive || m.topo.live != nil {
			t.Fatalf("%s did not open the Topology Demo", cmd)
		}
		if !strings.Contains(view, "OpenKubes OK Fleet  |  Topology Demo") || !strings.Contains(view, "DEMO — Simulation") ||
			strings.Contains(view, "FIXTURE") || strings.Contains(view, "Fixture") {
			t.Fatalf("%s: demo must be labelled as a simulation\n%s", cmd, view)
		}
		if len(m.topo.scenarios) != 6 || !strings.Contains(m.footer(), "Play/Pause") {
			t.Fatalf("%s: demo must keep all six scenarios and playback controls", cmd)
		}
		m.topologyKey("]")
		if m.topo.index != 1 {
			t.Fatalf("%s: scenario control did not advance", cmd)
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	}

	// Switching from the demo straight to live stops the demo source.
	runCommand(t, m, ":demo")
	demo := m.topo.source
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	runCommand(t, m, ":topology")
	if !m.topo.isLive || m.topo.source != nil {
		t.Fatal("live topology must not carry the demo source")
	}
	if demo.Advance() {
		t.Fatal("the demo source must be stopped when leaving the demo")
	}

	// The palette lists both, clearly named.
	m.Update(key(':'))
	m.command.SetValue("topo")
	listed := map[string]bool{}
	for _, l := range m.paletteLines() {
		f := strings.Fields(ansi.Strip(l))
		if len(f) >= 3 && f[0] == "›" {
			f = f[1:]
		}
		if len(f) >= 3 {
			listed[f[0]+" "+f[1]+" "+f[2]] = true
		}
	}
	if !listed[":topology Live Topology"] || !listed[":demo Topology Demo"] {
		t.Fatalf("palette should list :topology Live Topology and :demo Topology Demo: %v", listed)
	}
}
