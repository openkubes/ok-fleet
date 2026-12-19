package topology

import (
	"fmt"
	"sort"
	"strings"
)

// Rendering is monochrome-safe by construction: pod state is carried by a glyph
// and revision by a text label, so the output never depends on colour. The TUI
// palette layer may add colour on top as redundant reinforcement. Render emits
// plain lines in the same style as the rest of the ok2 views.

// State glyphs. Each state has a distinct glyph, so the view reads correctly in
// a monochrome terminal.
const (
	glyphReady       = "●"
	glyphProgressing = "◐"
	glyphPending     = "○"
	glyphFailed      = "!"
	glyphTerminating = "×"
	glyphUnknown     = "·"
)

// podGlyph maps an observed pod to its state glyph.
func podGlyph(p Pod) string {
	switch {
	case p.Terminating:
		return glyphTerminating
	case p.Phase == PhaseFailed:
		return glyphFailed
	case p.Phase == PhasePending:
		return glyphPending
	case p.Phase == PhaseRunning && p.Ready:
		return glyphReady
	case p.Phase == PhaseRunning && !p.Ready:
		return glyphProgressing
	default:
		return glyphUnknown
	}
}

// tile renders one pod as "<glyph><revision>", e.g. "●r12". Revision is omitted
// when the pod carries none.
func tile(p Pod) string {
	if p.Revision == "" {
		return podGlyph(p)
	}
	return podGlyph(p) + p.Revision
}

// meter renders a used/allocatable bar with its percentage, or an explicit
// freshness label when the feed is not fresh — never a misleading 0%.
func meter(label string, m Meter, cells int) string {
	pct := m.Percent()
	if pct < 0 {
		state := "n/a"
		if m.State == FeedStale {
			state = "stale"
		}
		return fmt.Sprintf("%s %s %s", label, strings.Repeat("·", cells), state)
	}
	filled := (pct * cells) / 100
	if filled > cells {
		filled = cells
	}
	bar := strings.Repeat("▓", filled) + strings.Repeat("░", cells-filled)
	return fmt.Sprintf("%s %s %d%%", label, bar, pct)
}

// watchLabel renders a cluster's watch + metrics freshness, explicitly.
func watchLabel(c ClusterView) string {
	s := strings.ToLower(string(c.Watch))
	switch c.Metrics {
	case FeedFresh:
		s += " · metrics fresh"
	case FeedStale:
		s += " · metrics stale"
	case FeedAbsent:
		s += " · metrics n/a"
	}
	if c.Note != "" {
		s += " · " + c.Note
	}
	return s
}

// nodeLines renders one node as two lines: an identity + utilization line and a
// pod-tile line. Cordoned and not-ready states are labelled, never implied.
func nodeLines(n Node, width int) []string {
	status := "ready"
	if !n.Ready {
		status = "not ready"
	}
	if n.Cordoned {
		status += " · cordoned"
	}
	head := fmt.Sprintf("  %-10s %-14s %s   %s",
		clip(n.Name, 10), status, meter("cpu", n.CPU, 8), meter("mem", n.Mem, 8))
	lines := []string{clip(head, width)}
	if len(n.Pods) > 0 {
		tiles := make([]string, 0, len(n.Pods))
		for _, p := range n.Pods {
			tiles = append(tiles, tile(p))
		}
		lines = append(lines, clip("    "+strings.Join(tiles, " "), width))
	}
	return lines
}

// clusterLines renders one cluster: a header, its nodes, and a pending tray.
func clusterLines(c ClusterView, width int) []string {
	name := c.Name
	if name == "" {
		name = c.ID.Context
	}
	out := []string{clip(fmt.Sprintf("%s  %s", name, watchLabel(c)), width)}
	for _, n := range c.Nodes {
		out = append(out, nodeLines(n, width)...)
	}
	if len(c.Unscheduled) > 0 {
		out = append(out, clip("  pending / unscheduled", width))
		for _, p := range c.Unscheduled {
			reason := p.Reason
			if reason == "" {
				reason = "Unschedulable"
			}
			out = append(out, clip(fmt.Sprintf("    %s %s (%s)", glyphPending, p.Name, reason), width))
		}
	}
	return out
}

// Render produces the fleet topology screen for a snapshot, bounded to width and
// height. The output is plain text and monochrome-safe.
func Render(s Snapshot, width, height int) []string {
	if width < 20 {
		width = 20
	}
	header := fmt.Sprintf("FLEET TOPOLOGY · %s · observed %s",
		plural(len(s.Clusters), "cluster"), s.Observed.Format("15:04:05"))
	out := []string{clip(header, width), ""}
	for _, c := range s.Clusters {
		out = append(out, clusterLines(c, width)...)
		out = append(out, "")
	}
	legend := fmt.Sprintf("%s ready  %s progressing  %s pending  %s failed  %s terminating",
		glyphReady, glyphProgressing, glyphPending, glyphFailed, glyphTerminating)
	out = append(out, clip(legend, width))

	if height > 0 && len(out) > height {
		hidden := len(out) - (height - 1)
		out = out[:height-1]
		out = append(out, clip(fmt.Sprintf("  … %d more lines (scroll)", hidden), width))
	}
	return out
}

// RenderTimeline produces the event-timeline view for one cluster's events,
// newest-relevant last, with explicit event kinds.
func RenderTimeline(c ClusterView, width, height int) []string {
	out := []string{clip(fmt.Sprintf("TIMELINE · %s · %s", c.Name, watchLabel(c)), width), ""}
	for _, n := range c.Nodes {
		out = append(out, nodeLines(n, width)...)
	}
	out = append(out, "")
	for _, e := range c.Events {
		line := fmt.Sprintf("  %s  %-14s %s  %s", e.At.Format("15:04:05"), e.Kind, e.Ref, e.Note)
		out = append(out, clip(line, width))
	}
	if height > 0 && len(out) > height {
		out = out[:height]
	}
	return out
}

// renderSelector formats a label selector deterministically (sorted keys).
func renderSelector(sel map[string]string) string {
	if len(sel) == 0 {
		return "(none)"
	}
	keys := make([]string, 0, len(sel))
	for k := range sel {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+sel[k])
	}
	return strings.Join(parts, " ")
}

// podsByRevision groups a cluster's pods by revision for per-revision readiness.
func podsByRevision(c ClusterView) map[string][]Pod {
	out := map[string][]Pod{}
	for _, n := range c.Nodes {
		for _, p := range n.Pods {
			out[p.Revision] = append(out[p.Revision], p)
		}
	}
	return out
}

// RenderRollout shows the revision ladder and observed Service endpoint state for
// blue-green and rolling updates. The active backend comes only from the observed
// selector and EndpointSlice membership — traffic share is never inferred.
func RenderRollout(c ClusterView, width, height int) []string {
	out := []string{clip("ROLLOUT · "+c.Name+" · "+watchLabel(c), width), ""}
	byRev := podsByRevision(c)
	for _, w := range c.Workloads {
		line := fmt.Sprintf("%s/%s  %s  desired %d · updated %d · available %d",
			w.Namespace, w.Name, w.Strategy, w.Desired, w.Updated, w.Available)
		if w.Unavailable > 0 {
			line += fmt.Sprintf(" · unavailable %d", w.Unavailable)
		}
		out = append(out, clip(line, width))
		for _, r := range w.Revisions {
			out = append(out, clip(fmt.Sprintf("    %-4s %-4s %-18s %-13s desired %d",
				r.Short, r.Hash, r.Image, r.State, r.Desired), width))
			if tiles := byRev[r.Short]; len(tiles) > 0 {
				gs := make([]string, 0, len(tiles))
				for _, p := range tiles {
					gs = append(gs, podGlyph(p))
				}
				out = append(out, clip("      "+strings.Join(gs, " "), width))
			}
		}
		out = append(out, "")
	}
	for _, s := range c.Services {
		out = append(out, clip(fmt.Sprintf("Service %s/%s", s.Namespace, s.Name), width))
		out = append(out, clip("  selector  "+renderSelector(s.Selector), width))
		ep := fmt.Sprintf("  endpoints %d ready → %s", s.ReadyEndpoints(), s.ActiveRev)
		if s.Switched() {
			ep += fmt.Sprintf("  (was %s)", s.PrevRev)
		}
		out = append(out, clip(ep, width))
		active := "  active backend  " + s.ActiveRev
		if s.PrevRev != "" {
			active += "   previous " + s.PrevRev
		}
		out = append(out, clip(active, width))
		out = append(out, clip("  ⓘ traffic share not inferred — endpoint membership only", width))
	}
	if height > 0 && len(out) > height {
		out = out[:height]
	}
	return out
}

// clip truncates a string to width runes, appending an ellipsis when cut. It is
// rune-aware so multi-byte glyphs are not split.
func clip(s string, width int) string {
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width <= 1 {
		return string(r[:width])
	}
	return string(r[:width-1]) + "…"
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
