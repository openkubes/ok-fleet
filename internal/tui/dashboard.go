package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
)

func targetName(e fleet.Entry) string {
	if len(e.Aliases) > 0 {
		return e.Aliases[0]
	}
	if e.Duplicate {
		return e.ID.Context + " · " + filepath.Base(e.ID.Source)
	}
	return e.ID.Context
}

func connection(s app.Status) string {
	r := s.Latest.Summary.Connection
	if r.State != "" {
		return string(r.State)
	}
	if s.Checking {
		return "Checking"
	}
	return "Disconnected"
}

func age(now, stamp time.Time) string {
	if stamp.IsZero() {
		return "—"
	}
	return max(0, now.Sub(stamp)).Truncate(time.Second).String()
}

func (m *Model) cols() (sidebar, body int) {
	if m.full || m.width < 42 {
		return 0, m.width
	}
	sidebar = min(25, max(16, m.width/5))
	return sidebar, m.width - sidebar - 3
}

func (m *Model) breadcrumb() string {
	if len(m.fleetRows) == 0 {
		return "Target  —"
	}
	e := m.fleetRows[m.active]
	target := safe(e.Cluster + "/" + e.ID.Context)
	scope := " · ns " + fit(safe(e.Namespace), max(8, m.width/4))
	view := " · Overview"
	if m.detail {
		view = " · Health"
	}
	if m.browser != nil {
		view = " · " + fit(safe(m.browser.collection.Label()), max(8, m.width/4))
		scope = " · " + fit(safe(m.resourceScopeLabel()), max(12, m.width/3))
	}
	return "Target  " + fit(target, m.width-8-ansi.StringWidth(scope+view)) + scope + view
}

func (m *Model) dashboardLines() []string {
	leftWidth, bodyWidth := m.cols()
	height := max(1, m.panelHeight()-2)
	now := m.now()
	var body []string
	switch {
	case m.loading:
		body = []string{"Discovering kubeconfig sources…"}
	case m.failure != "":
		body = []string{safe(m.failure)}
	case len(m.fleetRows) == 0:
		body = []string{"No contexts found. Open Contexts to inspect sources."}
	case m.browser != nil:
		body = m.resourceLines(bodyWidth, height)
	case m.detail:
		lines := m.detailBody(bodyWidth, now)
		start := min(m.scroll, max(0, len(lines)-height))
		body = lines[start:min(len(lines), start+height)]
	default:
		body = m.overview(bodyWidth, height, now)
	}
	lines := []string{m.breadcrumb(), ""}
	if leftWidth == 0 {
		return append(lines, body[:min(len(body), height)]...)
	}
	left := m.fleetSidebar(leftWidth, height, now)
	for i := range height {
		l, r := "", ""
		if i < len(left) {
			l = fit(left[i], leftWidth)
		}
		if i < len(body) {
			r = fit(body[i], bodyWidth)
		}
		lines = append(lines, l+strings.Repeat(" ", leftWidth-ansi.StringWidth(l))+m.muted(" │ ")+r)
	}
	return lines
}

func (m *Model) fleetSidebar(width, height int, now time.Time) []string {
	title := m.muted("FLEET")
	if m.sidebar {
		title = m.accent("FLEET  [focus]")
	}
	out := []string{title, ""}
	count := max(1, (height-2)/2)
	start, end := selectedRange(m.active, len(m.fleetRows), count)
	for i := start; i < end; i++ {
		e := m.fleetRows[i]
		name := safe(targetName(e))
		prefix := "  "
		if i == m.active {
			prefix = "› "
			name = m.accent(name)
		}
		s, monitored := m.monitor.Status(e.ID)
		status := "Review to trust"
		switch {
		case e.Blocked != "":
			status = "Blocked"
		case m.notes[e.ID] != "":
			status = "Review again"
		case monitored && s.Latest.Observed.IsZero():
			status = connection(s)
		case monitored && s.Latest.Summary.Connection.State != kube.Responded:
			status = connection(s)
		case monitored:
			status = string(s.Latest.Health(now))
		}
		out = append(out, fit(prefix+name, width), m.muted("  "+status))
	}
	return out
}

func selectedRange(active, length, count int) (int, int) {
	start := min(max(0, active-count+1), max(0, length-count))
	return start, min(length, start+count)
}

func (m *Model) overview(width, height int, now time.Time) []string {
	head := m.accent("FLEET HEALTH")
	if m.sidebar && !m.full {
		head = m.muted("FLEET HEALTH")
	}
	out := []string{head, m.muted(fmt.Sprintf("%d monitored  ·  %d discovered", m.monitor.Count(), len(m.fleetRows))), ""}
	wide := width >= 77
	count := max(1, height-len(out)-1)
	if wide {
		out = append(out, m.muted(cell("TARGET", width-54)+cell("CONNECTION", 19)+cell("HEALTH", 12)+
			cell("NODES", 8)+cell("DEPLOYS", 9)+"AGE"))
	} else {
		count = max(1, (height-len(out))/2)
	}
	start, end := selectedRange(m.active, len(m.fleetRows), count)
	for i := start; i < end; i++ {
		e := m.fleetRows[i]
		s, monitored := m.monitor.Status(e.ID)
		name := safe(targetName(e))
		conn, health, stamp := "Review to trust", "—", "—"
		n, d := "—", "—"
		switch {
		case e.Blocked != "":
			conn = "Blocked"
		case m.notes[e.ID] != "":
			conn = "Review again"
		case monitored:
			conn = connection(s)
			if !s.Latest.Observed.IsZero() {
				health, stamp = string(s.Latest.Health(now)), age(now, s.Latest.Observed)
				if s.Latest.Health(now) != app.Stale {
					n, d = countEvidence(s.Latest.Summary.Nodes), countEvidence(s.Latest.Summary.Deployments)
				}
			}
		}
		marker := "  "
		if i == m.active {
			marker = "› "
		}
		if wide {
			out = append(out, marker+cell(name, width-56)+cell(conn, 19)+cell(health, 12)+cell(n, 8)+cell(d, 9)+stamp)
		} else {
			out = append(out, marker+fit(name, max(1, width-14))+"  "+health,
				m.muted("  "+conn+"  ·  "+stamp+"  ·  N "+n+"  D "+d))
		}
	}
	return out
}

func countEvidence(e kube.Evidence) string {
	if e.Read == "" || e.Total == 0 && e.Read != kube.Responded {
		return "—"
	}
	s := fmt.Sprintf("%d/%d", e.Good+e.ScaledToZero, e.Total)
	if !e.Complete() {
		s += "*"
	}
	return s
}

func (m *Model) detailBody(width int, now time.Time) []string {
	if len(m.fleetRows) == 0 {
		return nil
	}
	e := m.fleetRows[m.active]
	s, monitored := m.monitor.Status(e.ID)
	out := []string{
		m.accent("TARGET HEALTH"), "",
		"Context  " + safe(e.ID.Context),
		"Cluster  " + safe(e.Cluster),
		"Source   " + safe(e.ID.Source),
		"Scope    Nodes across cluster · Deployments in " + safe(e.Namespace),
		"",
	}
	switch {
	case !monitored && e.Blocked != "":
		out = append(out, "Blocked  ·  "+e.Blocked)
	case !monitored && m.notes[e.ID] != "":
		out = append(out, safe(m.notes[e.ID]))
	case !monitored:
		out = append(out, "Session trust is required before checking this target.")
	case s.Latest.Observed.IsZero():
		out = append(out, "Connection  "+connection(s), "Health      Waiting for first check")
	default:
		last := s.Latest
		health := last.Health(now)
		out = append(out,
			"Connection  "+connection(s)+"  ·  "+safe(last.Summary.Connection.Version),
			"Health      "+string(health)+"  ·  sampled "+age(now, last.Observed)+" ago", "")
		if s.Checking {
			out = append(out, "Refresh in progress")
		}
		if health == app.Stale || (health == app.Unknown || health == app.Partial) && !s.LastEvaluated.Observed.IsZero() {
			if prior := s.LastEvaluated; !prior.Observed.IsZero() {
				out = append(out, "Last known  "+string(prior.Health(prior.Observed))+"  ·  "+age(now, prior.Observed)+" ago")
			}
		}
		if health == app.Stale {
			out = append(out, "Readiness evidence is stale.")
		} else {
			out = append(out, evidenceLine("Nodes", last.Summary.Nodes, "ready", "not ready"),
				evidenceLine("Deployments", last.Summary.Deployments, "available", "below desired"))
		}
	}
	return strings.Split(ansi.Hardwrap(strings.Join(out, "\n"), max(1, width), true), "\n")
}

func evidenceLine(label string, e kube.Evidence, good, bad string) string {
	if e.Read == "" {
		return label + "  ·  No evidence"
	}
	if e.Total == 0 && e.Read == kube.Responded && !e.Truncated {
		return label + "  ·  Empty"
	}
	if e.Total == 0 && e.Read != kube.Responded {
		return label + "  ·  " + string(e.Read)
	}
	line := fmt.Sprintf("%s  ·  %d/%d %s", label, e.Good, e.Total, good)
	if e.Bad > 0 {
		line += fmt.Sprintf("  ·  %d %s", e.Bad, bad)
	}
	if e.ScaledToZero > 0 {
		line += fmt.Sprintf("  ·  %d scaled to zero", e.ScaledToZero)
	}
	if e.Unknown > 0 {
		line += fmt.Sprintf("  ·  %d unknown", e.Unknown)
	}
	if e.Truncated {
		line += "  ·  Page limit reached"
	} else if e.Read != kube.Responded {
		line += "  ·  " + string(e.Read)
	}
	return line
}
