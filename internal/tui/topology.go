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

	// Live mode (Gate B): isLive true drives the screen from a topology.Source
	// instead of fixtures. live == nil marks the Gate-B gate (live access not
	// enabled in this build); gatedNote carries the explanation.
	isLive    bool
	live      topology.Source
	gatedNote string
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

// liveTargets builds read-only live-topology targets from the clusters the user
// has already connected (monitored) in the fleet. It reuses each session's
// existing read-only material; a cluster whose material cannot be rebuilt is
// skipped. No endpoint is dialed here — the LiveSource dials when it lists.
func (m *Model) liveTargets() []topology.Target {
	if m.monitor == nil {
		return nil
	}
	var out []topology.Target
	for _, s := range m.monitor.Monitored() {
		mat, err := s.Material()
		if err != nil {
			continue
		}
		e := s.Entry()
		out = append(out, topology.Target{ID: e.ID, Name: e.DisplayName(), Material: mat})
	}
	return out
}

// launchLiveTopology opens live topology over the connected read-only clusters.
// With none connected it shows a notice instead of contacting any cluster.
func (m *Model) launchLiveTopology() tea.Cmd {
	targets := m.liveTargets()
	if len(targets) == 0 {
		return m.enterLiveTopology(nil)
	}
	src, err := topology.NewLiveSource(targets)
	if err != nil {
		return m.enterLiveTopology(nil)
	}
	return m.enterLiveTopology(src)
}

// enterLiveTopology opens the topology screen on a live topology.Source. A nil
// source means no read-only cluster is connected yet: the screen shows a notice
// and never contacts a cluster. Live observation stays strictly read-only.
func (m *Model) enterLiveTopology(src topology.Source) tea.Cmd {
	m.topo = &topologyState{isLive: true, live: src, playing: true}
	if src != nil {
		m.topo.snap = src.Snapshot()
	} else {
		m.topo.gatedNote = "No connected clusters. Connect a read-only cluster in the fleet, then run :topology-live."
	}
	m.screen, m.scroll = topologyScreen, 0
	return nil
}

func (m *Model) exitTopology() {
	if m.topo != nil {
		switch {
		case m.topo.isLive && m.topo.live != nil:
			m.topo.live.Stop()
		case !m.topo.isLive && m.topo.source != nil:
			m.topo.source.Stop()
		}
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
	if t.isLive {
		if t.live != nil {
			t.snap = t.live.Snapshot()
		}
		return
	}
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
		if !m.topo.isLive {
			m.topo.load(m.topo.index + 1)
			m.scroll = 0
		}
	case "[", "p":
		if !m.topo.isLive {
			m.topo.load(m.topo.index - 1)
			m.scroll = 0
		}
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
	var lines []string
	switch {
	case m.topo.isLive && m.topo.live == nil:
		lines = []string{
			m.focusTitle("LIVE TOPOLOGY"), "",
			m.muted(m.topo.gatedNote),
			m.muted("Live topology observes the clusters you've connected, read-only — no mutations."),
		}
	case m.topo.isLive:
		if m.width < 64 {
			lines = m.topoPlainLive()
		} else {
			lines = m.renderLive()
		}
	default:
		sc := m.topo.scenario()
		if m.width < 64 {
			lines = m.topoPlain(sc) // monochrome-safe fallback on narrow terminals
		} else {
			lines = m.renderTopology(sc)
		}
	}
	avail := max(1, m.panelHeight())
	start := min(m.scroll, max(0, len(lines)-avail))
	return lines[start:min(len(lines), start+avail)]
}

// topoPlainLive is the narrow-terminal fallback for live mode.
func (m *Model) topoPlainLive() []string {
	head := []string{
		m.focusTitle("LIVE TOPOLOGY"),
		m.muted("read-only live observation · observed " + m.topo.snap.Observed.Format("15:04:05")),
		"",
	}
	return append(head, topology.Render(m.topo.snap, m.width, 0)...)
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
