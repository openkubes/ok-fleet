package tui

import (
	"fmt"
	"math"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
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

	// Fleet integration: the topology renders in the dashboard body beside the
	// persistent fleet sidebar. sel is the workload cursor, drill the Pod list.
	width, height int
	sel           groupKey
	drill         bool
	follow        bool // viewport follows the selection; paging turns it off
	sidebar       bool // sidebar focus to restore on exit

	// VM mode (:vm-topology, :vms): the same live view over KubeVirt VMs. table
	// selects the VM table; the rest is the table's sort, filter and columns.
	vm, gpu, diag, table bool
	ai                   aiState
	filter               string
	filtering, menu      bool
	menuIndex, sortCol   int
	sortDesc             bool
	colOffset            int
}

// extended reports a VM or GPU view (table, topology and details modes).
func (t *topologyState) extended() bool { return t.vm || t.gpu || t.diag }

// topoW is the width available to the topology: the dashboard body column.
func (m *Model) topoW() int {
	if m.topo != nil && m.topo.width > 0 {
		return m.topo.width
	}
	return m.width
}

// openTopology replaces any active topology, stopping its source first so a
// re-entry never leaks watches, and focuses the topology body.
func (m *Model) openTopology(state *topologyState) {
	sidebar := m.sidebar
	if m.topo != nil {
		sidebar = m.topo.sidebar
		m.stopTopology()
	}
	state.sidebar = sidebar
	m.topo = state
	m.sidebar = false
	m.screen, m.scroll = topologyScreen, 0
}

func (m *Model) stopTopology() {
	if m.topo == nil {
		return
	}
	switch {
	case m.topo.isLive && m.topo.live != nil:
		m.topo.live.Stop()
	case !m.topo.isLive && m.topo.source != nil:
		m.topo.source.Stop()
	}
	m.sidebar = m.topo.sidebar
	m.topo = nil
}

// enterTopology opens the topology screen on the first fixture scenario.
func (m *Model) enterTopology() tea.Cmd {
	scenarios := topology.Catalog()
	if len(scenarios) == 0 {
		return nil
	}
	state := &topologyState{scenarios: scenarios, playing: true}
	state.load(0)
	m.openTopology(state)
	return nil
}

// launchLiveTopology opens live topology over the connected read-only clusters
// and keeps following the fleet: connecting or disconnecting a cluster in the
// sidebar adds or stops that cluster's source. With none connected it shows a
// notice and contacts no cluster.
func (m *Model) launchLiveTopology() tea.Cmd {
	cmd := m.enterLiveTopology(newLiveSet())
	m.syncLive()
	return cmd
}

// enterLiveTopology opens the topology screen on a live topology.Source. A nil
// source means no read-only cluster is connected yet: the screen shows a notice
// and never contacts a cluster. Live observation stays strictly read-only.
func (m *Model) enterLiveTopology(src topology.Source) tea.Cmd {
	state := &topologyState{isLive: true, live: src, playing: true,
		gatedNote: "No connected clusters. Connect a read-only cluster in the fleet: press Tab, select it and press Enter."}
	if src != nil {
		state.snap = src.Snapshot()
	}
	m.openTopology(state)
	return nil
}

func (m *Model) exitTopology() {
	m.stopTopology()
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
	if m.topo.extended() && m.topo.filtering { // typed text, never a command
		m.tableKey2(k)
		return nil
	}
	// Fleet keys keep their Run 5 meaning while the topology is open.
	switch k {
	case "tab", "f":
		return m.dashboardKey(k)
	case ":":
		m.exitTopology()
		return m.dashboardKey(k)
	}
	if m.sidebarFocused() {
		return m.topologyFleetKey(k)
	}
	if m.topo.extended() && !m.topo.drill {
		if m.topo.table && m.tableKey2(k) {
			return nil
		}
		if k == "v" && !m.topo.diag {
			m.topo.table, m.scroll, m.topo.follow = !m.topo.table, 0, true
			return nil
		}
		if m.topo.table && k == "enter" {
			if m.selectedRow() >= 0 {
				m.topo.drill, m.scroll = true, 0
			}
			return nil
		}
		if m.topo.table && k != "esc" && k != "o" && k != "c" {
			return nil
		}
	}
	if m.topo.drill && m.topo.diag {
		return m.diagDetailKey(k)
	}
	if m.topo.drill {
		if k == "esc" || k == "o" {
			m.topo.drill, m.scroll, m.topo.follow = false, 0, true
			return nil
		}
		m.scrollKey(k)
		return nil
	}
	switch k {
	case "esc", "o":
		m.exitTopology()
		return nil
	case "c":
		m.topo.mono = !m.topo.mono
	}
	if m.topo.isLive {
		switch k {
		case "up", "k":
			m.moveGroup(-1, false)
		case "down", "j":
			m.moveGroup(1, false)
		case "left", "h":
			m.moveGroup(-1, true)
		case "right", "l":
			m.moveGroup(1, true)
		case "home":
			m.selectEnd(false)
		case "end":
			m.selectEnd(true)
		case "pgup":
			m.pageTopology(-1)
		case "pgdown":
			m.pageTopology(1)
		case "enter":
			if m.selectedGroup(m.liveGroups()) >= 0 {
				m.topo.drill, m.scroll = true, 0
			}
		}
		return nil
	}
	switch k {
	case " ", "space":
		m.topo.playing = !m.topo.playing
	case "right", "l", ".":
		m.topo.playing = false
		m.topo.advance()
	case "]", "n":
		m.topo.load(m.topo.index + 1)
		m.scroll = 0
	case "[", "p":
		m.topo.load(m.topo.index - 1)
		m.scroll = 0
	default:
		m.scrollKey(k)
	}
	return nil
}

// scrollKey scrolls a plain view (fixtures, Pod list); topologyLines clamps.
func (m *Model) scrollKey(k string) {
	page := max(1, m.topo.height)
	switch k {
	case "up", "k":
		m.scroll = max(0, m.scroll-1)
	case "down", "j":
		m.scroll++
	case "pgup":
		m.scroll = max(0, m.scroll-page)
	case "pgdown":
		m.scroll += page
	case "home":
		m.scroll = 0
	case "end":
		m.scroll = math.MaxInt / 2
	}
}

// topologyFleetKey handles the focused fleet sidebar inside the topology:
// select a cluster, connect it with Enter, retry with r. Connecting adds the
// cluster to live topology on the next sync; nothing else is opened.
func (m *Model) topologyFleetKey(k string) tea.Cmd {
	switch k {
	case "esc", "o":
		m.exitTopology()
	case "up", "k":
		m.active = max(0, m.active-1)
		return m.schedule()
	case "down", "j":
		m.active = min(m.active+1, max(0, len(m.fleetRows)-1))
		return m.schedule()
	case "enter":
		if !m.loading && len(m.fleetRows) > 0 {
			return m.connect(m.fleetRows[m.active])
		}
	case "r":
		if !m.loading && len(m.fleetRows) > 0 {
			return m.dashboardKey(k)
		}
	}
	return nil
}

// topologyLines renders the current frame. Fixture scenarios named "timeline"
// use the event-timeline renderer; the rest use the fleet topology renderer.
func (m *Model) topologyLines(width, height int) []string {
	if m.topo == nil {
		return []string{"No topology source."}
	}
	m.topo.width, m.topo.height = width, height
	var lines []string
	switch {
	case m.topo.isLive && m.topo.drill && m.topo.vm:
		lines = m.vmDetailLines()
	case m.topo.isLive && m.topo.drill && m.topo.gpu:
		lines = m.gpuDetailLines()
	case m.topo.isLive && m.topo.drill && m.topo.diag:
		lines = m.diagDetailLines()
	case m.topo.isLive && m.topo.drill:
		lines = m.podDetailLines()
	case m.topo.isLive && (m.topo.live == nil || len(m.topo.snap.Clusters) == 0):
		title := "LIVE TOPOLOGY"
		if m.topo.vm {
			title = "VIRTUAL MACHINES"
		}
		if m.topo.gpu {
			title = "GPUS"
		}
		if m.topo.diag {
			title = "DIAGNOSTICS"
		}
		lines = []string{
			m.focusTitle(title), "",
			m.muted(m.topo.gatedNote),
			m.muted("Live Topology observes only the clusters you've connected, read-only — no mutations."),
			m.muted("It never shows simulated data. For a simulated topology without a cluster, run :demo."),
		}
	case m.topo.isLive && m.topo.vm && m.topo.table:
		lines = m.vmTableLines()
	case m.topo.isLive && m.topo.gpu && m.topo.table:
		lines = m.gpuTableLines()
	case m.topo.isLive && m.topo.diag:
		lines = m.diagTableLines()
	case m.topo.isLive:
		if width < liveMinCard && !m.topo.extended() {
			lines = m.topoPlainLive()
		} else {
			lines = m.renderLiveGrouped()
		}
	default:
		sc := m.topo.scenario()
		if width < 64 {
			lines = m.topoPlain(sc) // monochrome-safe fallback on narrow terminals
		} else {
			lines = m.renderTopology(sc)
		}
	}
	avail := max(1, height)
	if m.topo.isLive && !m.topo.drill && m.topo.follow {
		m.scroll = followSelection(lines, m.scroll, avail)
	}
	m.scroll = min(max(0, m.scroll), max(0, len(lines)-avail)) // never past the end, also after a resize
	return lines[m.scroll:min(len(lines), m.scroll+avail)]
}

// followSelection keeps the selected workload visible. When the selection is
// within the first (last) viewport it shows the complete top (bottom), so
// cluster headers and node information are never left hidden; moving up keeps
// a few lines of node context above the selection.
func followSelection(lines []string, scroll, avail int) int {
	const context = 4 // node title and meters above the first workload line
	for i, l := range lines {
		if !strings.Contains(ansi.Strip(l), selMarker) {
			continue
		}
		switch {
		case i < avail:
			return 0
		case i >= len(lines)-avail:
			return len(lines) - avail
		case i < scroll+context:
			return max(0, i-context)
		case i >= scroll+avail:
			return i - avail + 1
		}
		return scroll
	}
	return scroll
}

// topoPlainLive is the narrow-terminal fallback for live mode.
func (m *Model) topoPlainLive() []string {
	head := []string{
		m.focusTitle("LIVE TOPOLOGY"),
		m.muted("read-only live observation · observed " + m.topo.snap.Observed.Format("15:04:05")),
		"",
	}
	return append(head, topology.Render(m.topo.snap, m.topoW(), 0)...)
}

// topoPlain is the plain line fallback (narrow terminals), reusing the
// monochrome-safe renderers in internal/topology.
func (m *Model) topoPlain(sc topology.Scenario) []string {
	play := "paused"
	if m.topo.playing {
		play = "playing"
	}
	status := fmt.Sprintf("DEMO — Simulation · %s · %d/%d · %s · observed %s",
		sc.Name, m.topo.index+1, len(m.topo.scenarios), play, m.topo.snap.Observed.Format("15:04:05"))
	head := []string{
		m.focusTitle("TOPOLOGY DEMO · " + strings.ToUpper(sc.Name)),
		m.muted(status),
		m.muted("simulated data · no cluster contacted · no live traffic claims"),
		"",
	}
	var body []string
	if len(m.topo.snap.Clusters) > 0 {
		switch sc.Name {
		case "timeline":
			body = topology.RenderTimeline(m.topo.snap.Clusters[0], m.topoW(), 0)
		case "blue-green", "rolling-update":
			body = topology.RenderRollout(m.topo.snap.Clusters[0], m.topoW(), 0)
		}
	}
	if body == nil {
		body = topology.Render(m.topo.snap, m.topoW(), 0)
	}
	return append(head, body...)
}
