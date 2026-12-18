package tui

import (
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type sidebarStatus struct {
	tone     resource.Condition
	label    string
	badge    string
	coverage app.Coverage
	reasons  []string
}

func (m *Model) fleetSidebar(width, height int, now time.Time) []string {
	title := m.muted("FLEET")
	if m.sidebarFocused() {
		title = m.accent("▶ FLEET")
	}
	out := []string{title}
	if height <= 1 || len(m.fleetRows) == 0 {
		return out
	}

	selected := m.sidebarStatus(m.fleetRows[m.active], now)
	details := m.sidebarDetails(selected, width)
	details = details[:min(len(details), height-2)]
	start, end := selectedRange(m.active, len(m.fleetRows), height-1-len(details))
	for i := start; i < end; i++ {
		e := m.fleetRows[i]
		name := safe(m.targetName(e))
		prefix := "  "
		state := selected
		if i == m.active {
			prefix = "› "
		} else {
			state = m.sidebarStatus(e, now)
		}

		glyph := conditionGlyph(state.tone)
		switch {
		case state.label == string(app.Unknown) && state.tone == resource.Pending:
			glyph = "?"
		case state.tone == resource.Neutral:
			glyph = "–"
		}
		prefix += m.conditionStyle(state.tone, glyph) + " "
		var badge string
		if state.badge != "" {
			badge = " " + m.muted(fit(state.badge, width-7))
		}
		name = fit(name, width-ansi.StringWidth(prefix)-ansi.StringWidth(badge))
		if i == m.active {
			name = m.accent(name)
		}
		out = append(out, prefix+name+badge)
		if i == m.active {
			out = append(out, details...)
		}
	}
	return out
}

func (m *Model) sidebarStatus(e fleet.Entry, now time.Time) sidebarStatus {
	if s, ok := m.monitor.Status(e.ID); ok {
		return sidebarObservation(s, now)
	}
	label := m.unmonitoredStatus(e)
	state := sidebarStatus{tone: resource.Neutral, label: label}
	switch label {
	case "Connecting":
		state.tone, state.badge = resource.Pending, "Connecting"
	case "Blocked":
		state.tone, state.badge = resource.Failed, "Blocked"
	case "Connection failed":
		state.tone, state.badge = resource.Failed, "Failed"
	case "Rescan required":
		state.tone, state.badge = resource.Failed, "Rescan"
	}
	return state
}

func sidebarObservation(s app.Status, now time.Time) sidebarStatus {
	last := s.Latest
	if last.Observed.IsZero() {
		label := connection(s)
		return sidebarStatus{tone: resource.Pending, label: label, badge: label, coverage: app.CoverageUnchecked}
	}

	health, coverage := last.Health(now), last.Coverage(now)
	state := sidebarStatus{tone: resource.Pending, label: string(health), coverage: coverage}
	switch health {
	case app.Healthy:
		state.tone = resource.Healthy
	case app.Degraded:
		state.tone = resource.Degraded
	}

	restricted := func(read kube.State) bool { return read == kube.Forbidden || read == kube.Unauthorized }
	nodes, deployments, probe := last.Summary.Nodes, last.Summary.Deployments, last.Summary.Connection.State
	limited := restricted(nodes.Read) || restricted(deployments.Read) || restricted(probe)
	stale := coverage == app.CoverageStale || nodes.Stale > 0 || deployments.Stale > 0
	switch {
	case stale && limited:
		state.badge = "Stale/RBAC"
	case stale:
		state.badge = "Stale"
	case limited:
		state.badge = "RBAC"
	case coverage == app.CoveragePartial:
		state.badge = "Partial"
	case coverage == app.CoverageUnavailable:
		state.badge = "No data"
	case coverage == app.CoverageUnchecked:
		state.badge = connection(s)
	}
	if coverage == app.CoverageUnchecked {
		state.tone = resource.Failed
	}
	if reason := last.Reason(now); reason != "" && coverage != app.CoverageUnchecked {
		state.reasons = append(state.reasons, reason)
	}
	if reason := last.ConnectionReason(); reason != "" {
		state.reasons = append(state.reasons, reason)
	}
	return state
}

func (m *Model) sidebarDetails(state sidebarStatus, width int) []string {
	const indent = "  "
	space := width - len(indent)
	status := m.conditionStyle(state.tone, fit(state.label, space))
	out := []string{indent + status}
	if state.coverage != "" {
		coverage := string(state.coverage)
		if ansi.StringWidth(status)+3+len(coverage) <= space {
			out[0] += m.muted(" · " + coverage)
		} else {
			out = append(out, indent+m.muted(fit("Obs "+coverage, space)))
		}
	}
	for _, reason := range state.reasons {
		for _, line := range strings.Split(ansi.Wrap(safe(reason), space, ""), "\n") {
			out = append(out, indent+m.muted(line))
		}
	}
	return out
}
