package tui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// Rich topology rendering. The pure internal/topology renderers stay the
// monochrome-safe baseline (and the narrow-terminal fallback); this file draws
// the bordered, coloured, side-by-side view in the style of the UX prototype,
// using lipgloss with the model's light/dark detection and a mono toggle.
//
// Colour is redundant: state is always carried by a glyph as well, so the mono
// path (and any monochrome terminal) stays fully legible. Every watch state is
// tagged "sim" here because Run 7A plays fixtures — there is no real connectivity.

type topoTheme struct {
	dark, mono, live bool
}

// topoLayout holds the adaptive card geometry for the current terminal width.
type topoLayout struct {
	box, text, gap int // box = lipgloss content width; text = inner text (box-2 padding)
}

func (l topoLayout) colTotal() int { return l.box + 2 } // + border

func (m *Model) topoTheme() topoTheme {
	return topoTheme{
		dark: m.dark,
		mono: m.topo != nil && m.topo.mono,
		live: m.topo != nil && m.topo.isLive,
	}
}

// topoLayoutFor sizes cards to the terminal: ~3 columns on wide terminals, 2 on
// medium, 1 on narrow, each card expanding to use the available width.
func (m *Model) topoLayoutFor() topoLayout {
	gap := 2
	total := m.topoW()/3 - gap
	if total < 30 {
		total = (m.topoW() - gap) / 2
	}
	if total < 30 {
		total = m.topoW()
	}
	if total > 48 {
		total = 48
	}
	if total < 24 {
		total = 24
	}
	return topoLayout{box: total - 2, text: total - 4, gap: gap}
}

func (t topoTheme) pick(light, dark string) color.Color {
	return lipgloss.LightDark(t.dark)(lipgloss.Color(light), lipgloss.Color(dark))
}

func (t topoTheme) style(role string) lipgloss.Style {
	base := lipgloss.NewStyle()
	if t.mono {
		switch role {
		case "muted", "terminating", "dim", "barEmpty", "inactive", "border":
			return base.Foreground(t.pick("#8a97a4", "#6b7a89"))
		case "accent", "active", "revBlue", "revGreen":
			return base.Foreground(t.pick("#111827", "#f1f5f9")).Bold(true)
		default:
			return base.Foreground(t.pick("#1f2937", "#e5ebf1"))
		}
	}
	switch role {
	case "ready", "active", "live", "revGreen":
		return base.Foreground(t.pick("#047857", "#54d08a"))
	case "progressing", "pending":
		return base.Foreground(t.pick("#b45309", "#e0a44a"))
	case "failed":
		return base.Foreground(t.pick("#b42318", "#ec6a6a"))
	case "terminating", "dim", "inactive":
		return base.Foreground(t.pick("#6b7280", "#6b7a89"))
	case "muted":
		return base.Foreground(t.pick("#64748b", "#94a3b8"))
	case "accent":
		return base.Foreground(t.pick("#096862", "#5eead4")).Bold(true)
	case "revBlue", "barUsed":
		return base.Foreground(t.pick("#1d4ed8", "#4fb0ff"))
	case "barEmpty":
		return base.Foreground(t.pick("#cbd5e1", "#38506a"))
	case "border":
		return base.Foreground(t.pick("#94a3b8", "#334155"))
	default:
		return base
	}
}

func glyphRole(p topology.Pod) (string, string) {
	switch {
	case p.Terminating:
		return "×", "terminating"
	case p.Phase == topology.PhaseFailed:
		return "!", "failed"
	case p.Phase == topology.PhasePending:
		return "○", "pending"
	case p.Phase == topology.PhaseRunning && p.Ready:
		return "●", "ready"
	case p.Phase == topology.PhaseRunning && !p.Ready:
		return "◐", "progressing"
	default:
		return "·", "dim"
	}
}

func clusterDisplayName(c topology.ClusterView) string {
	if c.Name != "" {
		return c.Name
	}
	return c.ID.Context
}

func (m *Model) borderColor(t topoTheme) color.Color { return t.pick("#94a3b8", "#334155") }

func (m *Model) card(body string, border color.Color, L topoLayout) string {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(border).
		Padding(0, 1).Width(L.box).Render(body)
}

// renderTopology is the rich entry point; topologyLines falls back to the plain
// renderer on narrow terminals. Run 7A is fixtures only, so every state is sim.
func (m *Model) renderTopology(sc topology.Scenario) []string {
	t := m.topoTheme()
	L := m.topoLayoutFor()
	snap := m.topo.snap
	out := m.topoBanner(sc.Name, t)
	switch sc.Name {
	case "blue-green", "rolling-update":
		if len(snap.Clusters) > 0 {
			out = append(out, m.renderRollout(snap.Clusters[0], t, L)...)
		}
	case "node-drain":
		if len(snap.Clusters) > 0 {
			out = append(out, m.renderDrain(snap.Clusters[0], t, L)...)
		}
	case "timeline":
		if len(snap.Clusters) > 0 {
			out = append(out, m.renderTimelineRich(snap.Clusters[0], t, L)...)
		}
	default:
		out = append(out, m.renderFleet(snap, t, L)...)
	}
	return out
}

func (m *Model) topoBanner(name string, t topoTheme) []string {
	tag := lipgloss.NewStyle().Bold(true).Padding(0, 1).
		Foreground(t.pick("#fffbe6", "#20160a")).
		Background(t.pick("#b45309", "#e0a44a")).
		Render("DEMO — Simulation")
	play := "paused"
	if m.topo.playing {
		play = "playing"
	}
	mode := "color"
	if t.mono {
		mode = "mono"
	}
	info := t.style("muted").Render(fmt.Sprintf("  simulated data — no cluster contacted  ·  %s  (%d/%d)  ·  %s  ·  %s  ·  observed %s",
		name, m.topo.index+1, len(m.topo.scenarios), play, mode, m.topo.snap.Observed.Format("15:04:05")))
	return []string{tag + info, ""}
}

// ----- fleet -----

func (m *Model) renderFleet(snap topology.Snapshot, t topoTheme, L topoLayout) []string {
	cols := make([]string, 0, len(snap.Clusters))
	for _, c := range snap.Clusters {
		cols = append(cols, m.clusterColumn(c, t, L))
	}
	out := joinColumns(cols, m.topoW(), L.gap)
	out = append(out, "", m.topoLegend(t))
	return out
}

func (m *Model) clusterColumn(c topology.ClusterView, t topoTheme, L topoLayout) string {
	if len(c.Nodes) == 0 {
		return m.statusCard(c, t, L)
	}
	header := fit(t.style("accent").Render(safe(clusterDisplayName(c)))+"  "+m.watchBadge(c, t), L.colTotal())
	blocks := []string{header}
	for _, n := range c.Nodes {
		blocks = append(blocks, m.nodeCard(n, t, L, ""))
	}
	if len(c.Unscheduled) > 0 {
		blocks = append(blocks, m.pendingCard(c.Unscheduled, t, L))
	}
	return lipgloss.JoinVertical(lipgloss.Left, blocks...)
}

// watchBadge marks the state as simulated so a green "live" is never mistaken
// for a real connection.
func (m *Model) watchBadge(c topology.ClusterView, t topoTheme) string {
	var role string
	switch c.Watch {
	case topology.WatchLive:
		role = "ready"
	case topology.WatchReconnecting:
		role = "progressing"
	case topology.WatchRestricted, topology.WatchDisconnected:
		role = "failed"
	default:
		role = "muted"
	}
	prefix := "sim·"
	if t.live {
		prefix = ""
	}
	s := t.style("muted").Render(prefix) + t.style(role).Render(strings.ToLower(string(c.Watch)))
	if t.live {
		switch c.Sync {
		case topology.SyncSyncing:
			s += t.style("progressing").Render(" · syncing")
		case topology.SyncPartial:
			s += t.style("pending").Render(" · partial")
		}
	}
	switch c.Metrics {
	case topology.FeedStale:
		s += t.style("muted").Render(" · metrics stale")
	case topology.FeedAbsent:
		s += t.style("muted").Render(" · metrics n/a")
	}
	return s
}

// renderLive draws the fleet view from a live topology.Source, with a LIVE tag
// (distinct from the FIXTURE PLAYBACK banner) and per-cluster sync state.
func (m *Model) renderLive() []string {
	t := m.topoTheme()
	L := m.topoLayoutFor()
	snap := m.topo.snap
	tag := lipgloss.NewStyle().Bold(true).Padding(0, 1).
		Foreground(t.pick("#eafff2", "#06220f")).
		Background(t.pick("#047857", "#54d08a")).
		Render("LIVE")
	info := t.style("muted").Render(fmt.Sprintf("  read-only observation  ·  %d clusters  ·  observed %s",
		len(snap.Clusters), snap.Observed.Format("15:04:05")))
	out := []string{tag + info, ""}
	out = append(out, m.renderFleet(snap, t, L)...)
	return out
}

func (m *Model) nodeCard(n topology.Node, t topoTheme, L topoLayout, tag string) string {
	status, role := "ready", "ready"
	if !n.Ready {
		status, role = "not ready", "failed"
	}
	if n.Cordoned {
		status, role = "cordoned", "progressing"
	}
	title := t.style("accent").Render(fit(n.Name, 14)) + "  " + t.style(role).Render(status)
	if tag != "" {
		title += "  " + t.style("muted").Render(tag)
	}
	lines := append([]string{title}, m.nodeMeterLines(n, t, L)...)
	lines = append(lines, m.tileLines(n.Pods, t, L.text)...)
	return m.card(strings.Join(lines, "\n"), m.borderColor(t), L)
}

// nodeMeterLines renders one meter per line so the label, percentage and bar
// stay together and never wrap inside the card.
func (m *Model) nodeMeterLines(n topology.Node, t topoTheme, L topoLayout) []string {
	return []string{inlineMeter("cpu", n.CPU, t, L.text), inlineMeter("mem", n.Mem, t, L.text)}
}

// inlineMeter renders "label NN% [bar]" — the percentage inline, before the bar.
// It sizes the bar to leave a column of slack so the line never wraps.
func inlineMeter(label string, mt topology.Meter, t topoTheme, budget int) string {
	pct := mt.Percent()
	if pct < 0 {
		state := "n/a"
		if mt.State == topology.FeedStale {
			state = "stale"
		}
		dots := budget - 6 - len(state)
		if dots < 3 {
			dots = 3
		}
		return t.style("muted").Render(label + " " + strings.Repeat("·", dots) + " " + state)
	}
	cells := budget - 10
	if cells < 3 {
		cells = 3
	}
	filled := pct * cells / 100
	if filled > cells {
		filled = cells
	}
	bar := t.style("barUsed").Render(strings.Repeat("▓", filled)) + t.style("barEmpty").Render(strings.Repeat("░", cells-filled))
	return t.style("muted").Render(label) + " " + t.style("accent").Render(fmt.Sprintf("%3d%%", pct)) + " " + bar
}

func (m *Model) tileLines(pods []topology.Pod, t topoTheme, width int) []string {
	if len(pods) == 0 {
		return []string{t.style("muted").Render("·")}
	}
	var lines []string
	var cur []string
	curw := 0
	for _, p := range pods {
		g, role := glyphRole(p)
		label := g
		if p.Revision != "" {
			label += p.Revision
		}
		w := lipgloss.Width(label)
		if curw > 0 && curw+1+w > width {
			lines = append(lines, strings.Join(cur, " "))
			cur, curw = nil, 0
		}
		cur = append(cur, t.style(role).Render(label))
		if curw > 0 {
			curw++
		}
		curw += w
	}
	if len(cur) > 0 {
		lines = append(lines, strings.Join(cur, " "))
	}
	return lines
}

func (m *Model) pendingCard(pods []topology.Pod, t topoTheme, L topoLayout) string {
	lines := []string{t.style("progressing").Render("pending / unscheduled")}
	for _, p := range pods {
		reason := p.Reason
		if reason == "" {
			reason = "Unschedulable"
		}
		lines = append(lines, t.style("pending").Render("○ ")+t.style("muted").Render(fit(safe(p.Name+" · "+reason), L.text-2)))
	}
	return m.card(strings.Join(lines, "\n"), t.pick("#d6a44a", "#8a6a2a"), L)
}

// statusCard is a dedicated bordered card for a cluster with no observable nodes
// (restricted or disconnected), showing the verbatim error wrapped to width.
func (m *Model) statusCard(c topology.ClusterView, t topoTheme, L topoLayout) string {
	role, border := "failed", t.pick("#d66a6a", "#7a2a2a")
	if c.Watch == topology.WatchReconnecting {
		role, border = "progressing", t.pick("#d6a44a", "#8a6a2a")
	}
	lines := []string{
		t.style("accent").Render(fit(safe(clusterDisplayName(c)), 14)) + "  " + m.watchBadge(c, t),
		t.style(role).Render(strings.ToLower(string(c.Watch))),
	}
	note := c.Note
	if note == "" {
		note = "no further detail"
	}
	for _, w := range wrapTo(safe(note), L.text) {
		lines = append(lines, t.style("muted").Render(w))
	}
	return m.card(strings.Join(lines, "\n"), border, L)
}

func (m *Model) topoLegend(t topoTheme) string {
	return t.style("ready").Render("● ready") + "  " +
		t.style("progressing").Render("◐ progressing") + "  " +
		t.style("pending").Render("○ pending") + "  " +
		t.style("failed").Render("! failed") + "  " +
		t.style("terminating").Render("× terminating")
}

// ----- rollout (blue-green / rolling) -----

func (m *Model) renderRollout(c topology.ClusterView, t topoTheme, L topoLayout) []string {
	byRev := map[string][]topology.Pod{}
	for _, n := range c.Nodes {
		for _, p := range n.Pods {
			byRev[p.Revision] = append(byRev[p.Revision], p)
		}
	}
	var out []string
	for _, w := range c.Workloads {
		out = append(out, t.style("accent").Render(w.Namespace+"/"+w.Name)+t.style("muted").Render(fmt.Sprintf("  %s  desired %d · updated %d · available %d", w.Strategy, w.Desired, w.Updated, w.Available)))
		var cols []string
		for i, r := range w.Revisions {
			cols = append(cols, m.revisionBox(r, byRev[r.Short], revColor(i), t, L))
		}
		out = append(out, joinColumns(cols, m.topoW(), L.gap)...)
		out = append(out, "")
	}
	for _, s := range c.Services {
		out = append(out, m.serviceConnector(s, c, t, L)...)
	}
	return out
}

func revColor(index int) string {
	if index == 0 {
		return "revGreen"
	}
	return "revBlue"
}

func (m *Model) revisionBox(r topology.Revision, pods []topology.Pod, revRole string, t topoTheme, L topoLayout) string {
	head := t.style(revRole).Render(r.Short) + t.style("muted").Render("  "+string(r.State))
	lines := []string{head, t.style("muted").Render(fit(r.Image, L.text)), t.style("muted").Render(fmt.Sprintf("desired %d", r.Desired))}
	lines = append(lines, m.tileLines(pods, t, L.text)...)
	return m.card(strings.Join(lines, "\n"), m.borderColor(t), L)
}

// serviceConnector draws a visual connector that drops from the ACTIVE revision
// card into the Service line, aligned to that card's column. The active backend
// is derived only from the observed selector and EndpointSlice membership;
// traffic share is never inferred.
func (m *Model) serviceConnector(s topology.Service, c topology.ClusterView, t topoTheme, L topoLayout) []string {
	revs := revisionOrder(c)
	activeIdx := 0
	for i, rev := range revs {
		if rev == s.ActiveRev {
			activeIdx = i
		}
	}
	cardWidth := L.box + 2
	rowWidth := len(revs)*cardWidth + max(0, len(revs)-1)*L.gap
	offset := 2 // fallback: left-aligned if the revision boxes wrapped
	if len(revs) > 0 && rowWidth <= m.topoW() {
		offset = activeIdx*(cardWidth+L.gap) + 2
	}
	pad := strings.Repeat(" ", offset)
	indent := strings.Repeat(" ", offset+4)
	prev := ""
	if s.Switched() {
		prev = "  ·  was " + s.PrevRev + " (0 endpoints)"
	}
	return []string{
		pad + t.style("active").Render("│"),
		pad + t.style("active").Render("└─▶ ") + t.style("accent").Render("Service "+s.Namespace+"/"+s.Name) +
			t.style("muted").Render("  active backend ") + t.style("active").Render(fmt.Sprintf("%s · %d endpoints", s.ActiveRev, s.ReadyEndpoints())),
		indent + t.style("muted").Render("selector "+selectorText(s.Selector)+prev),
		indent + t.style("muted").Render("ⓘ traffic share not inferred — observed selector + EndpointSlice membership only"),
	}
}

func revisionOrder(c topology.ClusterView) []string {
	for _, w := range c.Workloads {
		if len(w.Revisions) > 0 {
			out := make([]string, 0, len(w.Revisions))
			for _, r := range w.Revisions {
				out = append(out, r.Short)
			}
			return out
		}
	}
	return nil
}

func selectorText(sel map[string]string) string {
	if len(sel) == 0 {
		return "(none)"
	}
	keys := make([]string, 0, len(sel))
	for k := range sel {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+sel[k])
	}
	return strings.Join(parts, " ")
}

// ----- node drain -----

// renderDrain shows persistent source + destination node cards every frame
// (including the initial one) and, while draining, a correlation panel pairing
// each terminating pod with its new-UID replacement.
func (m *Model) renderDrain(c topology.ClusterView, t topoTheme, L topoLayout) []string {
	var cols []string
	for _, n := range c.Nodes {
		tag := ""
		switch {
		case n.Cordoned:
			tag = "source"
		case len(n.Pods) > 0:
			tag = "destination"
		}
		cols = append(cols, m.nodeCard(n, t, L, tag))
	}
	out := joinColumns(cols, m.topoW(), L.gap)
	if len(c.Unscheduled) > 0 {
		out = append(out, "")
		for _, p := range c.Unscheduled {
			reason := p.Reason
			if reason == "" {
				reason = "Unschedulable"
			}
			out = append(out, t.style("pending").Render("  ○ ")+t.style("accent").Render(p.Name)+t.style("muted").Render("  pending · "+reason))
		}
	}
	if rows := m.drainCorrelation(c, t); len(rows) > 0 {
		out = append(out, "", t.style("accent").Render("reschedule — observed UIDs (distinct, not migration)"))
		out = append(out, rows...)
	}
	out = append(out, "", t.style("muted").Render("ⓘ distinct pod UIDs · ok2 never implies a live pod moved between nodes"))
	return out
}

func (m *Model) drainCorrelation(c topology.ClusterView, t topoTheme) []string {
	repl := map[string]topology.Pod{}
	replNode := map[string]string{}
	for _, n := range c.Nodes {
		if n.Cordoned {
			continue
		}
		for _, p := range n.Pods {
			if !p.Terminating {
				repl[p.OwnerName] = p
				replNode[p.OwnerName] = n.Name
			}
		}
	}
	for _, p := range c.Unscheduled {
		repl[p.OwnerName] = p
		replNode[p.OwnerName] = ""
	}
	var rows []string
	for _, n := range c.Nodes {
		if !n.Cordoned {
			continue
		}
		for _, p := range n.Pods {
			if p.Terminating {
				rows = append(rows, m.drainRow(p, repl[p.OwnerName], replNode[p.OwnerName], t))
			}
		}
	}
	return rows
}

func (m *Model) drainRow(leaving, repl topology.Pod, node string, t topoTheme) string {
	lg, lr := glyphRole(leaving)
	left := fit("  "+t.style(lr).Render(lg+leaving.Revision)+" "+t.style("muted").Render(leaving.Name), 30)
	rg, rr := glyphRole(repl)
	where := "on " + node
	if node == "" {
		where = "pending"
	}
	right := t.style(rr).Render(rg+repl.Revision) + " " + t.style("accent").Render(repl.Name) + " " + t.style("muted").Render(where)
	return left + t.style("active").Render("  ──▶  ") + right
}

// ----- timeline -----

func (m *Model) renderTimelineRich(c topology.ClusterView, t topoTheme, L topoLayout) []string {
	out := []string{t.style("accent").Render("TIMELINE · "+clusterDisplayName(c)) + "  " + m.watchBadge(c, t), ""}
	for _, n := range c.Nodes {
		out = append(out, "  "+strings.Join(m.nodeMeterLines(n, t, L), "   "))
	}
	out = append(out, "")
	for _, e := range c.Events {
		role := "muted"
		switch e.Kind {
		case topology.EventReady:
			role = "ready"
		case topology.EventEndpointChanged:
			role = "active"
		case topology.EventTerminated:
			role = "terminating"
		case topology.EventPending, topology.EventStale:
			role = "progressing"
		}
		kind := string(e.Kind)
		pad := 17 - len(kind) // longest kind is "EndpointChanged" (15); keep ≥2 cols
		if pad < 2 {
			pad = 2
		}
		out = append(out, t.style("muted").Render("  "+e.At.Format("15:04:05")+"  ")+
			t.style(role).Render(kind)+strings.Repeat(" ", pad)+
			t.style("accent").Render(e.Ref)+t.style("muted").Render("  "+e.Note))
	}
	return out
}

// ----- helpers -----

// wrapTo word-wraps s to width columns (byte length; fine for ASCII messages).
func wrapTo(s string, width int) []string {
	if width < 8 {
		width = 8
	}
	var lines []string
	cur := ""
	for _, w := range strings.Fields(s) {
		switch {
		case cur == "":
			cur = w
		case len(cur)+1+len(w) > width:
			lines = append(lines, cur)
			cur = w
		default:
			cur += " " + w
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	return lines
}

// joinColumns packs multi-line blocks left to right within maxWidth, wrapping to
// new rows; returns the composed lines.
func joinColumns(cols []string, maxWidth, gap int) []string {
	if len(cols) == 0 {
		return nil
	}
	sep := strings.Repeat(" ", gap)
	var out []string
	i := 0
	for i < len(cols) {
		row := []string{cols[i]}
		w := lipgloss.Width(cols[i])
		i++
		for i < len(cols) {
			cw := lipgloss.Width(cols[i])
			if w+gap+cw > maxWidth {
				break
			}
			row = append(row, cols[i])
			w += gap + cw
			i++
		}
		parts := make([]string, 0, len(row)*2-1)
		for j, c := range row {
			if j > 0 {
				parts = append(parts, sep)
			}
			parts = append(parts, c)
		}
		joined := lipgloss.JoinHorizontal(lipgloss.Top, parts...)
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, strings.Split(joined, "\n")...)
	}
	return out
}
