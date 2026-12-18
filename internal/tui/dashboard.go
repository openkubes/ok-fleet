package tui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func (m *Model) targetName(e fleet.Entry) string {
	name := e.DisplayName()
	for _, other := range m.fleetRows {
		if other.ID != e.ID && other.DisplayName() == name {
			return name + " · " + e.ID.Context + "@" + filepath.Base(e.ID.Source)
		}
	}
	return name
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

func (m *Model) unmonitoredStatus(e fleet.Entry) string {
	switch {
	case e.Blocked != "":
		return "Blocked"
	case e.ID == m.opening:
		return "Connecting"
	case errors.Is(m.notes[e.ID], fleet.ErrChanged):
		return "Rescan required"
	case m.notes[e.ID] != nil:
		return "Connection failed"
	default:
		return "Not connected"
	}
}

func (m *Model) cols() (sidebar, body int) {
	if m.full || m.width < 68 {
		return 0, m.width
	}
	sidebar = min(26, max(17, m.width/6))
	return sidebar, m.width - sidebar - 3
}

func (m *Model) sidebarFocused() bool {
	left, _ := m.cols()
	return left > 0 && m.sidebar
}

func (m *Model) identity() (target, scope, view string) {
	if len(m.fleetRows) == 0 {
		return "—", "—", "Overview"
	}
	e := m.fleetRows[m.active]
	target = safe(m.targetName(e))
	scope, view = "cluster-wide", "Overview"
	switch {
	case m.screen == namespaces:
		scope, view = scopeLabel(m.selectedScope()), "Namespaces"
	case m.browser != nil:
		view = safe(m.browser.collection.Label())
		scope = safe(m.resourceScopeLabel())
	case m.detail:
		view = "Health"
	}
	return target, scope, view
}

func (m *Model) breadcrumb() string {
	target, scope, view := m.identity()
	suffix := " · " + fit(scope, max(8, m.width/3)) + " · " + fit(view, max(8, m.width/4))
	return "Target  " + fit(target, m.width-8-ansi.StringWidth(suffix)) + suffix
}

func (m *Model) dashboardLines() []string {
	leftWidth, bodyWidth := m.cols()
	heading := []string{m.breadcrumb()}
	if m.width < 68 && len(m.fleetRows) != 0 {
		target, scope, view := m.identity()
		heading = []string{"Target  " + target, view + " · " + scope}
	}
	height := max(1, m.panelHeight()-len(heading))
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
	lines := heading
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
	if m.sidebarFocused() {
		title = m.accent("▶ FLEET")
	}
	out := []string{title}
	count := max(1, (height-1)/3)
	start, end := selectedRange(m.active, len(m.fleetRows), count)
	for i := start; i < end; i++ {
		e := m.fleetRows[i]
		name := safe(m.targetName(e))
		prefix := "  "
		if i == m.active {
			prefix = "› "
			name = m.accent(name)
		}
		s, monitored := m.monitor.Status(e.ID)
		status, reason := m.unmonitoredStatus(e), "Discovered"
		tone := resource.Neutral
		if monitored {
			snapshot := s.Latest
			coverage := snapshot.Coverage(now)
			if snapshot.Observed.IsZero() {
				status, reason = connection(s), "Monitored"
			} else {
				health := snapshot.Health(now)
				status, reason = string(health), string(coverage)
				switch health {
				case app.Healthy:
					tone = resource.Healthy
				case app.Degraded:
					tone = resource.Degraded
				default:
					tone = resource.Pending
				}
				if coverage == app.CoverageUnchecked {
					status, reason, tone = connection(s), snapshot.ConnectionReason(), resource.Failed
				} else if i == m.active {
					reason = snapshot.Reason(now)
					label := status + " · " + string(coverage)
					compact := status + "/" + string(coverage)
					switch {
					case ansi.StringWidth(label)+2 <= width:
						status = label
					case ansi.StringWidth(compact)+2 <= width:
						status = compact
					default:
						reason = string(coverage) + " · " + reason
					}
				}
			}
		}
		out = append(out, fit(prefix+name, width), "  "+m.conditionStyle(tone, safe(status)), m.muted(fit("  "+reason, width)))
	}
	return out
}

func selectedRange(active, length, count int) (int, int) {
	start := min(max(0, active-count+1), max(0, length-count))
	return start, min(length, start+count)
}

func (m *Model) overview(width, height int, now time.Time) []string {
	head := m.focusTitle("FLEET HEALTH · CLUSTER-WIDE")
	out := []string{head}
	var fleetMetrics metrics.NodeReport
	fleetMetrics.Complete = true
	var contributing, connected int
	var cpuStale, memStale bool
	for _, e := range m.fleetRows {
		if status, ok := m.monitor.Status(e.ID); ok {
			if status.Latest.Summary.Connection.State == kube.Responded && status.Latest.Fresh(now) {
				connected++
			}
			report := status.Latest.Summary.Utilization.Current(now)
			if report.CPU.Observed > 0 || report.Memory.Observed > 0 {
				contributing++
			}
			cpuStale = cpuStale || report.CPU.Used.State == metrics.Stale
			memStale = memStale || report.Memory.Used.State == metrics.Stale
			fleetMetrics.Combine(report, now)
		}
	}
	out = append(out, m.muted(fmt.Sprintf("%d discovered  ·  %d connected  ·  %d monitored", len(m.fleetRows), connected, m.monitor.Count())))
	if m.monitor.Count() > 0 {
		if cpuStale && fleetMetrics.CPU.Observed == 0 {
			fleetMetrics.CPU.Used.State = metrics.Stale
		}
		if memStale && fleetMetrics.Memory.Observed == 0 {
			fleetMetrics.Memory.Used.State = metrics.Stale
		}
		out = append(out, m.muted(fmt.Sprintf("Metrics coverage  %d/%d monitored targets", contributing, m.monitor.Count())))
		out = append(out, m.bar(utilizationBar{Label: "CPU", Basis: "cores allocatable", Used: fleetMetrics.CPU.Used,
			Total: fleetMetrics.CPU.Allocated, Format: metrics.Value.Cores, Partial: !fleetMetrics.Complete}, width)...)
		out = append(out, m.bar(utilizationBar{Label: "MEM", Basis: "allocatable", Used: fleetMetrics.Memory.Used,
			Total: fleetMetrics.Memory.Allocated, Format: metrics.Value.GiB, Partial: !fleetMetrics.Complete}, width)...)
	}
	if m.startupNote != "" {
		out = append(out, m.muted(m.startupNote+" Select a target with Enter."))
	} else if m.catalog != nil {
		current, _ := m.catalog.Active()
		if current.Blocked != "" {
			out = append(out, m.muted("Current context blocked · "+current.Blocked))
		}
	}
	out = append(out, "")
	wide := width >= 91
	count := max(1, height-len(out)-1)
	if wide {
		out = append(out, m.muted(cell("TARGET", width-82)+cell("CONNECTION", 19)+cell("HEALTH", 11)+
			cell("COVERAGE", 12)+cell("NODES", 8)+cell("DEPLOYS", 8)+cell("CPU/A", 8)+cell("MEM/A", 8)+"AGE"))
	} else {
		count = max(1, (height-len(out))/3)
	}
	start, end := selectedRange(m.active, len(m.fleetRows), count)
	for i := start; i < end; i++ {
		e := m.fleetRows[i]
		s, monitored := m.monitor.Status(e.ID)
		name := safe(m.targetName(e))
		conn, health, coverage, stamp := m.unmonitoredStatus(e), "—", "—", "—"
		n, d, cpu, memory := "—", "—", "—", "—"
		if monitored {
			conn = connection(s)
			if !s.Latest.Observed.IsZero() {
				health = string(s.Latest.Health(now))
				coverage = string(s.Latest.Coverage(now))
				stamp = age(now, s.Latest.Observed)
				if s.Latest.Fresh(now) {
					n, d = countEvidence(s.Latest.Summary.Nodes), countEvidence(s.Latest.Summary.Deployments)
					u := s.Latest.Summary.Utilization.Current(now)
					cpu, memory = u.CPU.Percent().Percent()+coverageMark(u), u.Memory.Percent().Percent()+coverageMark(u)
				}
			}
		}
		marker := "  "
		if i == m.active {
			marker = "› "
		}
		if wide {
			out = append(out, marker+cell(name, width-84)+cell(conn, 19)+cell(health, 11)+cell(coverage, 12)+
				cell(n, 8)+cell(d, 8)+cell(cpu, 8)+cell(memory, 8)+stamp)
		} else {
			out = append(out, marker+fit(name, max(1, width-14))+"  "+health,
				m.muted("  "+conn+"  ·  Coverage "+coverage),
				m.muted("  "+stamp+"  ·  N "+n+"  D "+d+"  CPU "+cpu+"  MEM "+memory))
		}
	}
	return out
}

func countEvidence(e kube.Evidence) string {
	if !e.Observed() {
		return "—"
	}
	if e.Complete() && e.Total == 0 {
		return "Empty"
	}
	if e.Complete() && e.ScaledToZero != 0 && e.Total == e.ScaledToZero {
		return "0 active"
	}
	s := fmt.Sprintf("%d/%d", e.Good, e.Total-e.ScaledToZero)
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
		m.focusTitle("TARGET HEALTH"), "",
		"Target   " + safe(e.DisplayName()),
		"Context  " + safe(e.ID.Context),
		"Cluster  " + safe(e.Cluster),
		"Source   " + safe(e.ID.Source),
		"Scope    Cluster-wide · Nodes and all-namespaces Deployments",
		"",
	}
	switch {
	case !monitored && e.Blocked != "":
		out = append(out, "Blocked  ·  "+e.Blocked)
	case !monitored && m.notes[e.ID] != nil:
		out = append(out, safe(m.notes[e.ID].Error()))
	case !monitored && e.ID == m.opening:
		out = append(out, "Connecting…")
	case !monitored:
		out = append(out, "Not connected. Press Enter to connect.")
	case s.Latest.Observed.IsZero():
		out = append(out, "Connection  "+connection(s), "Health      Waiting for first check", "Coverage    Not checked")
	default:
		last := s.Latest
		health := last.Health(now)
		coverage := last.Coverage(now)
		probe := connection(s)
		if version := last.Summary.Connection.Version; version != "" {
			probe += "  ·  " + safe(version)
		}
		out = append(out,
			"Connection  "+probe,
			"Health      "+string(health),
			"Coverage    "+string(coverage)+"  ·  sampled "+age(now, last.Observed)+" ago",
			"Evidence    "+safe(last.Reason(now)))
		if reason := last.ConnectionReason(); reason != "" {
			out = append(out, "API probe   "+safe(reason))
		}
		if s.Checking {
			out = append(out, "Refresh in progress")
		}
		if health == app.Unknown && !s.LastEvaluated.Observed.IsZero() && s.LastEvaluated.Observed != last.Observed {
			prior := s.LastEvaluated
			out = append(out, "Last known  "+string(prior.Health(prior.Observed))+"  ·  "+age(now, prior.Observed)+" ago")
		}
		if coverage != app.CoverageStale {
			out = append(out, evidenceLine("Nodes", last.Summary.Nodes, "ready", "not ready"),
				evidenceLine("Deployments", last.Summary.Deployments, "available", "below desired"))
			u := last.Summary.Utilization.Current(now)
			out = append(out, "",
				fmt.Sprintf("CPU / allocatable  %s  ·  %d/%d observed", u.CPU.Percent().Percent(), u.CPU.Observed, u.Expected),
				fmt.Sprintf("MEM / allocatable  %s  ·  %d/%d observed", u.Memory.Percent().Percent(), u.Memory.Observed, u.Expected))
			if line := metricState(u.FeedState, !u.Complete && (u.CPU.Observed > 0 || u.Memory.Observed > 0)); line != "" {
				out = append(out, line)
			}
		}
	}
	out = append(out, "", "Server   "+safe(e.Server), "Account  "+safe(e.Account), "Auth     "+safe(e.Auth))
	return strings.Split(ansi.Hardwrap(strings.Join(out, "\n"), max(1, width), true), "\n")
}

func evidenceLine(label string, e kube.Evidence, good, bad string) string {
	note := e.Note()
	if !e.Observed() || e.Total == 0 {
		if note == "" {
			note = "Empty"
		}
		return label + "  ·  " + note
	}
	line := fmt.Sprintf("%s  ·  %d/%d %s", label, e.Good, e.Total, good)
	if e.Bad > 0 {
		line += fmt.Sprintf("  ·  %d %s", e.Bad, bad)
	}
	if e.ScaledToZero > 0 {
		line += fmt.Sprintf("  ·  %d scaled to zero", e.ScaledToZero)
	}
	if note != "" {
		line += "  ·  " + note
	}
	return line
}

func coverageMark(r metrics.NodeReport) string {
	if !r.Complete && (r.CPU.Observed > 0 || r.Memory.Observed > 0) {
		return "*"
	}
	return ""
}
