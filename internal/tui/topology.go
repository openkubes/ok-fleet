package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// topologyState drives the live topology screen. For Run 7 it replays the
// deterministic fixture scenarios (no live cluster access); a bounded-watch live
// source is deferred and owner-gated. It consumes only the topology.Source
// contract, so swapping in the live source later needs no change here.
type topologyState struct {
	scenarios []topology.Scenario
	index     int
	source    *topology.FixtureSource
	snap      topology.Snapshot
	playing   bool
	mono      bool
}

// enterTopology opens the topology screen on the first fixture scenario.
func (m *Model) enterTopology() tea.Cmd {
	scenarios := topology.Catalog()
	if len(scenarios) == 0 {
		return nil
	}
	m.topo = &topologyState{scenarios: scenarios, playing: true}
	m.topo.load(0)
	m.screen, m.scroll = topologyScreen, 0
	return nil
}

func (m *Model) exitTopology() {
	if m.topo != nil {
		m.topo.source.Stop()
		m.topo = nil
	}
	m.screen, m.scroll = dashboard, 0
}

// load positions the state on scenario i and resets its source to frame 0.
func (t *topologyState) load(i int) {
	if len(t.scenarios) == 0 {
		return
	}
	if t.source != nil {
		t.source.Stop()
	}
	t.index = ((i % len(t.scenarios)) + len(t.scenarios)) % len(t.scenarios)
	t.source = topology.NewFixtureSource(t.scenarios[t.index])
	t.snap = t.source.Snapshot()
}

// advance steps one frame, looping back to the start at the end so the scenario
// visibly animates.
func (t *topologyState) advance() {
	if t.source == nil {
		return
	}
	if !t.source.Advance() {
		t.load(t.index) // loop
		return
	}
	t.snap = t.source.Snapshot()
}

func (t *topologyState) scenario() topology.Scenario { return t.scenarios[t.index] }

func (m *Model) topologyKey(k string) tea.Cmd {
	if m.topo == nil {
		m.exitTopology()
		return nil
	}
	switch k {
	case "esc", "o":
		m.exitTopology()
	case " ", "space":
		m.topo.playing = !m.topo.playing
	case "c":
		m.topo.mono = !m.topo.mono
	case "right", "l", ".":
		m.topo.playing = false
		m.topo.advance()
	case "]", "n":
		m.topo.load(m.topo.index + 1)
		m.scroll = 0
	case "[", "p":
		m.topo.load(m.topo.index - 1)
		m.scroll = 0
	case "up", "k":
		m.scroll = max(0, m.scroll-1)
	case "down", "j":
		m.scroll = m.scroll + 1
	}
	return nil
}

// topologyLines renders the current frame. Fixture scenarios named "timeline"
// use the event-timeline renderer; the rest use the fleet topology renderer.
func (m *Model) topologyLines() []string {
	if m.topo == nil {
		return []string{"No topology source."}
	}
	sc := m.topo.scenario()
	var lines []string
	if m.width < 64 {
		lines = m.topoPlain(sc) // monochrome-safe fallback on narrow terminals
	} else {
		lines = m.renderTopology(sc)
	}
	avail := max(1, m.panelHeight())
	start := min(m.scroll, max(0, len(lines)-avail))
	return lines[start:min(len(lines), start+avail)]
}

// topoPlain is the plain line fallback (narrow terminals), reusing the
// monochrome-safe renderers in internal/topology.
func (m *Model) topoPlain(sc topology.Scenario) []string {
	play := "paused"
	if m.topo.playing {
		play = "playing"
	}
	status := fmt.Sprintf("FIXTURE PLAYBACK · %s · %d/%d · %s · observed %s",
		sc.Name, m.topo.index+1, len(m.topo.scenarios), play, m.topo.snap.Observed.Format("15:04:05"))
	head := []string{
		m.focusTitle("LIVE TOPOLOGY · " + strings.ToUpper(sc.Name)),
		m.muted(status),
		m.muted("fixtures · read-only · observed evidence only · no live traffic claims"),
		"",
	}
	var body []string
	if len(m.topo.snap.Clusters) > 0 {
		switch sc.Name {
		case "timeline":
			body = topology.RenderTimeline(m.topo.snap.Clusters[0], m.width, 0)
		case "blue-green", "rolling-update":
			body = topology.RenderRollout(m.topo.snap.Clusters[0], m.width, 0)
		}
	}
	if body == nil {
		body = topology.Render(m.topo.snap, m.width, 0)
	}
	return append(head, body...)
}
