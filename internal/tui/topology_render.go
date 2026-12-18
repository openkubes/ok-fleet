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
// path (and any monochrome terminal) stays fully legible.

const (
	topoCardBox  = 24 // lipgloss content width (incl. padding)
	topoTextArea = topoCardBox - 2
	topoColTotal = topoCardBox + 2 // + border
	topoGap      = 2
)

type topoTheme struct {
	dark, mono bool
}

func (m *Model) topoTheme() topoTheme {
	return topoTheme{dark: m.dark, mono: m.topo != nil && m.topo.mono}
}

func (t topoTheme) pick(light, dark string) color.Color {
	return lipgloss.LightDark(t.dark)(lipgloss.Color(light), lipgloss.Color(dark))
}

// style maps a semantic role to a lipgloss style, collapsing hues in mono mode.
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

// glyphRole returns the state glyph and its colour role for a pod.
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

// renderTopology is the rich entry point; topologyLines falls back to the plain
// renderer on narrow terminals.
func (m *Model) renderTopology(sc topology.Scenario) []string {
	t := m.topoTheme()
	snap := m.topo.snap
	out := m.topoBanner(sc.Name, t)
	switch sc.Name {
	case "blue-green", "rolling-update":
		if len(snap.Clusters) > 0 {
			out = append(out, m.renderRollout(snap.Clusters[0], t)...)
		}
	case "node-drain":
		if len(snap.Clusters) > 0 {
			out = append(out, m.renderDrain(snap.Clusters[0], t)...)
		}
	case "timeline":
		if len(snap.Clusters) > 0 {
			out = append(out, m.renderTimelineRich(snap.Clusters[0], t)...)
		}
	default:
		out = append(out, m.renderFleet(snap, t)...)
	}
	return out
}

func (m *Model) topoBanner(name string, t topoTheme) []string {
	tag := lipgloss.NewStyle().Bold(true).Padding(0, 1).
		Foreground(t.pick("#fffbe6", "#20160a")).
		Background(t.pick("#b45309", "#e0a44a")).
		Render("FIXTURE PLAYBACK")
	play := "paused"
	if m.topo.playing {
		play = "playing"
	}
	mode := "color"
	if t.mono {
		mode = "mono"
	}
	info := t.style("muted").Render(fmt.Sprintf("  no live cluster  ·  %s  (%d/%d)  ·  %s  ·  %s  ·  observed %s",
		name, m.topo.index+1, len(m.topo.scenarios), play, mode, m.topo.snap.Observed.Format("15:04:05")))
	return []string{tag + info, ""}
}

// renderFleet lays cluster columns side by side, wrapping to terminal width.
func (m *Model) renderFleet(snap topology.Snapshot, t topoTheme) []string {
	cols := make([]string, 0, len(snap.Clusters))
	for _, c := range snap.Clusters {
		cols = append(cols, m.clusterColumn(c, t))
	}
	out := joinColumns(cols, m.width, topoGap)
	out = append(out, "", m.topoLegend(t))
	return out
}

func (m *Model) clusterColumn(c topology.ClusterView, t topoTheme) string {
	header := fit(t.style("accent").Render(clusterDisplayName(c))+"  "+m.watchBadge(c, t), topoColTotal)
	blocks := []string{header}
	for _, n := range c.Nodes {
		blocks = append(blocks, m.nodeCard(n, t))
	}
	if len(c.Unscheduled) > 0 {
		blocks = append(blocks, m.pendingCard(c.Unscheduled, t))
	}
	if c.Note != "" && len(c.Nodes) == 0 {
		blocks = append(blocks, t.style("muted").Render(fit(c.Note, topoColTotal)))
	}
	return lipgloss.JoinVertical(lipgloss.Left, blocks...)
}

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
	s := t.style(role).Render(strings.ToLower(string(c.Watch)))
	switch c.Metrics {
	case topology.FeedStale:
		s += t.style("muted").Render(" · metrics stale")
	case topology.FeedAbsent:
		s += t.style("muted").Render(" · metrics n/a")
	}
	return s
}

func (m *Model) nodeCard(n topology.Node, t topoTheme) string {
	status, role := "ready", "ready"
	if !n.Ready {
		status, role = "not ready", "failed"
	}
	if n.Cordoned {
		status, role = "cordoned", "progressing"
	}
	title := t.style("accent").Render(fit(n.Name, 12)) + "  " + t.style(role).Render(status)
	lines := []string{title, m.meterBar("cpu", n.CPU, t), m.meterBar("mem", n.Mem, t)}
	lines = append(lines, m.tileLines(n.Pods, t)...)
	body := strings.Join(lines, "\n")
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(t.pick("#94a3b8", "#334155")).
		Padding(0, 1).Width(topoCardBox).
		Render(body)
}

func (m *Model) pendingCard(pods []topology.Pod, t topoTheme) string {
	lines := []string{t.style("progressing").Render("pending")}
	for _, p := range pods {
		reason := p.Reason
		if reason == "" {
			reason = "Unschedulable"
		}
		lines = append(lines, t.style("pending").Render("○ ")+t.style("muted").Render(fit(p.Name+" · "+reason, topoTextArea-2)))
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(t.pick("#d6a44a", "#8a6a2a")).
		Padding(0, 1).Width(topoCardBox).
		Render(strings.Join(lines, "\n"))
}

func (m *Model) meterBar(label string, mt topology.Meter, t topoTheme) string {
	cells := topoTextArea - 9
	if cells < 5 {
		cells = 5
	}
	pct := mt.Percent()
	if pct < 0 {
		state := "n/a"
		if mt.State == topology.FeedStale {
			state = "stale"
		}
		return t.style("muted").Render(fmt.Sprintf("%s %s %s", label, strings.Repeat("·", cells), state))
	}
	filled := pct * cells / 100
	if filled > cells {
		filled = cells
	}
	bar := t.style("barUsed").Render(strings.Repeat("▓", filled)) + t.style("barEmpty").Render(strings.Repeat("░", cells-filled))
	return t.style("muted").Render(label) + " " + bar + " " + t.style("muted").Render(fmt.Sprintf("%d%%", pct))
}

// tileLines wraps coloured pod tiles to the card's inner width.
func (m *Model) tileLines(pods []topology.Pod, t topoTheme) []string {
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
		if curw > 0 && curw+1+w > topoTextArea {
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

func (m *Model) topoLegend(t topoTheme) string {
	return t.style("ready").Render("● ready") + "  " +
		t.style("progressing").Render("◐ progressing") + "  " +
		t.style("pending").Render("○ pending") + "  " +
		t.style("failed").Render("! failed") + "  " +
		t.style("terminating").Render("× terminating")
}

// renderRollout draws revision boxes side by side plus a Service panel whose
// connector points at the observed active backend. No traffic share is inferred.
func (m *Model) renderRollout(c topology.ClusterView, t topoTheme) []string {
	byRev := map[string][]topology.Pod{}
	for _, n := range c.Nodes {
		for _, p := range n.Pods {
			byRev[p.Revision] = append(byRev[p.Revision], p)
		}
	}
	var out []string
	for _, w := range c.Workloads {
		out = append(out, t.style("accent").Render(w.Namespace+"/"+w.Name)+t.style("muted").Render("  "+w.Strategy+fmt.Sprintf("  desired %d · updated %d · available %d", w.Desired, w.Updated, w.Available)))
		var cols []string
		for i, r := range w.Revisions {
			cols = append(cols, m.revisionBox(r, byRev[r.Short], revColor(i), t))
		}
		out = append(out, joinColumns(cols, m.width, topoGap)...)
		out = append(out, "")
	}
	for _, s := range c.Services {
		out = append(out, m.serviceConnector(s, c, t)...)
	}
	return out
}

// revColor assigns the newest revision green and the previous blue.
func revColor(index int) string {
	if index == 0 {
		return "revGreen"
	}
	return "revBlue"
}

func (m *Model) revisionBox(r topology.Revision, pods []topology.Pod, revRole string, t topoTheme) string {
	head := t.style(revRole).Render(r.Short) + t.style("muted").Render("  "+string(r.State))
	lines := []string{head, t.style("muted").Render(fit(r.Image, topoTextArea)), t.style("muted").Render(fmt.Sprintf("desired %d", r.Desired))}
	lines = append(lines, m.tileLines(pods, t)...)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(t.pick("#94a3b8", "#334155")).
		Padding(0, 1).Width(topoCardBox).
		Render(strings.Join(lines, "\n"))
}

func (m *Model) serviceConnector(s topology.Service, c topology.ClusterView, t topoTheme) []string {
	out := []string{
		t.style("accent").Render("Service "+s.Namespace+"/"+s.Name) + t.style("muted").Render("   selector "+selectorText(s.Selector)),
	}
	// One connector line per revision, pointing at the active backend.
	revs := revisionOrder(c)
	for i, rev := range revs {
		role := revColor(i)
		active := rev == s.ActiveRev
		count := 0
		if active {
			count = s.ReadyEndpoints()
		}
		arrow := t.style("inactive").Render(" ──✗ ")
		tail := t.style("muted").Render(fmt.Sprintf("%d endpoints", count))
		if active {
			arrow = t.style("active").Render(" ──●▶ ")
			tail = t.style("active").Render(fmt.Sprintf("%d endpoints  ACTIVE", count))
		}
		line := "  " + t.style(role).Render(fit(rev, 5)) + arrow + tail
		if s.Switched() && rev == s.PrevRev {
			line += t.style("muted").Render("  (was active)")
		}
		out = append(out, line)
	}
	out = append(out, t.style("muted").Render("  ⓘ traffic share not inferred — endpoint membership only"))
	return out
}

// revisionOrder returns the workload revisions newest-first (for connector rows).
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
	// deterministic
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

// renderDrain pairs terminating pods on a cordoned node with their replacements
// (same owner, new UID) elsewhere, with an explicit arrow — never a migration.
func (m *Model) renderDrain(c topology.ClusterView, t topoTheme) []string {
	var cordoned string
	for _, n := range c.Nodes {
		if n.Cordoned {
			cordoned = n.Name
		}
	}
	out := []string{
		t.style("accent").Render("NODE "+cordoned) + t.style("progressing").Render("  cordoned · draining") + t.style("muted").Render("  (observed, not initiated by ok2)"),
		"",
		t.style("muted").Render("  leaving " + cordoned + "              replacement (new pod UID)"),
	}
	// replacements by owner: non-terminating pods on other nodes + unscheduled.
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
	// leaving = terminating pods on the cordoned node.
	seen := map[string]bool{}
	for _, n := range c.Nodes {
		if !n.Cordoned {
			continue
		}
		for _, p := range n.Pods {
			if p.Terminating {
				seen[p.OwnerName] = true
				out = append(out, m.drainRow(p, repl[p.OwnerName], replNode[p.OwnerName], t))
			}
		}
	}
	// settled frame: replacements with no visible leaving pod.
	for owner, r := range repl {
		if !seen[owner] {
			out = append(out, m.drainRow(topology.Pod{}, r, replNode[owner], t))
		}
	}
	out = append(out, "", t.style("muted").Render("  ⓘ distinct pod UIDs · ok2 never implies a live pod moved between nodes"))
	return out
}

func (m *Model) drainRow(leaving, repl topology.Pod, node string, t topoTheme) string {
	left := t.style("muted").Render(fmt.Sprintf("  %-26s", "(rescheduled)"))
	if leaving.UID != "" {
		lg, lr := glyphRole(leaving)
		left = "  " + t.style(lr).Render(lg+leaving.Revision) + " " + t.style("muted").Render(fit(leaving.Name, 20))
		left = fit(left, 28)
	}
	rg, rr := glyphRole(repl)
	where := "on " + node
	if node == "" {
		where = "pending"
	}
	right := t.style(rr).Render(rg+repl.Revision) + " " + t.style("accent").Render(fit(repl.Name, 18)) + " " + t.style("muted").Render(where)
	return left + t.style("active").Render("  ──▶  ") + right
}

func (m *Model) renderTimelineRich(c topology.ClusterView, t topoTheme) []string {
	out := []string{t.style("accent").Render("TIMELINE · "+clusterDisplayName(c)) + "  " + m.watchBadge(c, t), ""}
	for _, n := range c.Nodes {
		out = append(out, "  "+m.meterBar("cpu", n.CPU, t)+"   "+m.meterBar("mem", n.Mem, t))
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
		line := t.style("muted").Render("  "+e.At.Format("15:04:05")+"  ") +
			t.style(role).Render(fmt.Sprintf("%-15s", e.Kind)) +
			t.style("accent").Render(e.Ref) + t.style("muted").Render("  "+e.Note)
		out = append(out, line)
	}
	return out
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
