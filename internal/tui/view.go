package tui

import (
	"fmt"
	"image/color"
	"strings"
	"unicode"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func safe(s string) string {
	s = ansi.Strip(s)
	var b strings.Builder
	for _, c := range s {
		if unicode.IsPrint(c) && c != unicode.ReplacementChar {
			b.WriteRune(c)
		}
		if b.Len() >= 4096 {
			break
		}
	}
	return b.String()
}

func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

func tail(s string, width int) string {
	if size := ansi.StringWidth(s); size > width {
		return ansi.TruncateLeft(s, size-width+1, "…")
	}
	return s
}

func cell(s string, width int) string {
	s = fit(safe(s), width)
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func (m *Model) accent(s string) string {
	color := lipgloss.LightDark(m.dark)(lipgloss.Color("#096862"), lipgloss.Color("#5eead4"))
	return lipgloss.NewStyle().Foreground(color).Bold(true).Render(s)
}

func (m *Model) muted(s string) string {
	color := lipgloss.LightDark(m.dark)(lipgloss.Color("#4b5563"), lipgloss.Color("#94a3b8"))
	return lipgloss.NewStyle().Foreground(color).Render(s)
}

func (m *Model) styleSearch(input *textinput.Model) {
	styles := textinput.DefaultStyles(m.dark)
	colors := lipgloss.LightDark(m.dark)
	ink := colors(lipgloss.Color("#101419"), lipgloss.Color("#f1f5f9"))
	canvas := colors(lipgloss.Color("#e2e8f0"), lipgloss.Color("#253349"))
	hint := colors(lipgloss.Color("#334155"), lipgloss.Color("#cbd5e1"))
	styles.Focused.Prompt = lipgloss.NewStyle().Foreground(ink).Bold(true)
	styles.Focused.Text = lipgloss.NewStyle().Foreground(ink).Background(canvas)
	styles.Focused.Placeholder = lipgloss.NewStyle().Foreground(hint).Background(canvas)
	input.SetStyles(styles)
}

func (m *Model) focusTitle(label string) string {
	if m.sidebarFocused() {
		return m.muted(label)
	}
	return m.accent("▶ " + label)
}

func (m *Model) conditionStyle(condition resource.Condition, s string) string {
	var shade color.Color
	switch condition {
	case resource.Healthy:
		shade = lipgloss.LightDark(m.dark)(lipgloss.Color("#116329"), lipgloss.Color("#4ade80"))
	case resource.Degraded, resource.Pending:
		shade = lipgloss.LightDark(m.dark)(lipgloss.Color("#8a4b08"), lipgloss.Color("#fbbf24"))
	case resource.Failed:
		shade = lipgloss.LightDark(m.dark)(lipgloss.Color("#b42318"), lipgloss.Color("#fb7185"))
	default:
		return s
	}
	return lipgloss.NewStyle().Foreground(shade).Bold(true).Render(s)
}

func conditionGlyph(condition resource.Condition) string {
	switch condition {
	case resource.Healthy:
		return "✓"
	case resource.Degraded:
		return "!"
	case resource.Pending:
		return "…"
	case resource.Failed:
		return "×"
	default:
		return " "
	}
}

func (m *Model) title(width int) string {
	title := "Context explorer"
	switch m.screen {
	case dashboard:
		title = "Fleet overview"
		if m.detail {
			title = "Target health"
		}
		if m.browser != nil {
			title = "Resource explorer"
		}
	case palette:
		title = "Command palette"
	case namespaces:
		title = "Namespace selector"
	case configuration:
		title = "Fleet configuration"
	case issues:
		title = "Discovery issues"
	case help:
		title = "Help"
	case operationScreen:
		title = m.operationTitle()
	case topologyScreen:
		title = "Topology Demo"
		if m.topo != nil && m.topo.isLive {
			title = "Live Topology"
		}
		if m.topo != nil && m.topo.extended() {
			title = m.extTitle()
		}
	}
	return m.accent(fit(safe(m.brand)+"  |  "+title, width))
}

func (m *Model) View() tea.View {
	lines := m.headerLines()
	if m.shellConfirm {
		lines = append(lines, m.shellConfirmLines()...)
	} else if m.screen == dashboard || m.screen == topologyScreen {
		lines = append(lines, m.dashboardLines()...)
	} else if m.screen == palette {
		lines = append(lines, m.paletteLines()...)
	} else if m.screen == explorer {
		lines = append(lines, m.explorerLines()...)
	} else if m.screen == namespaces {
		lines = append(lines, m.namespaceLines()...)
	} else if m.screen == operationScreen {
		lines = append(lines, m.operationLines()...)
	} else {
		panel := m.panelLines()
		start := min(m.scroll, max(0, len(panel)-m.panelHeight()))
		lines = append(lines, panel[start:min(len(panel), start+m.panelHeight())]...)
	}
	for len(lines) < m.height-1 {
		lines = append(lines, "")
	}
	switch {
	case m.shellConfirm:
		lines = append(lines, m.muted("Enter Open operator shell   any other key Cancel"))
	case m.shellNote != "":
		lines = append(lines, m.accent(m.shellNote))
	default:
		lines = append(lines, m.muted(m.footer()))
	}
	for i := range lines {
		lines[i] = fit(lines[i], m.width)
	}
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

func (m *Model) panelHeight() int { return max(1, m.height-m.headerHeight()-1) }

func (m *Model) explorerLines() []string {
	lines := []string{m.breadcrumb(), m.filter.View(), ""}
	switch {
	case m.loading:
		return append(lines, "Discovering kubeconfig sources…")
	case m.failure != "":
		return append(lines, m.failure)
	case m.catalog == nil:
		return lines
	}
	noun := "contexts"
	if len(m.rows) == 1 {
		noun = "context"
	}
	count := fmt.Sprintf("%d %s  •  %d discovery issues", len(m.rows), noun, len(m.catalog.Issues()))
	lines = append(lines, count)
	if m.startupNote != "" {
		lines = append(lines, m.startupNote)
	}
	lines = append(lines, "")
	if len(m.rows) == 0 {
		return append(lines, "No contexts match. Press / to change your filter or i to inspect source issues.")
	}
	available := max(1, m.panelHeight()-len(lines)-4)
	start := min(max(0, m.selected-available+1), max(0, len(m.rows)-available))
	wide := m.width >= 76
	contextWidth := 19
	aliasWidth := 14
	sourceWidth := m.width - 4 - aliasWidth - contextWidth - 26
	if wide {
		lines = append(lines, m.muted("   "+cell("TARGET", aliasWidth)+cell("CONTEXT", contextWidth)+
			cell("SOURCE", sourceWidth)+" "+cell("CURRENT", 9)+"CONNECTION"))
	} else {
		lines = append(lines, m.muted("   CONTEXT / SOURCE / CONNECTION"))
	}
	for i := start; i < min(start+available, len(m.rows)); i++ {
		e := m.rows[i]
		name := e.ID.Context
		if e.Duplicate {
			name = "* " + name
		}
		status := m.unmonitoredStatus(e)
		if sample, ok := m.monitor.Status(e.ID); ok {
			status = connection(sample)
		}
		current := ""
		if e.ID == m.current {
			current = "Yes"
		}
		var row string
		if wide {
			alias := e.DisplayName()
			link := tail(safe(e.ID.Source), sourceWidth)
			row = cell(alias, aliasWidth) + cell(name, contextWidth) + cell(link, sourceWidth) + " " +
				cell(current, 9) + status
		} else {
			if current != "" {
				name = "+ " + name
			}
			nameWidth := max(8, m.width/3)
			sourceWidth := max(1, m.width-nameWidth-19)
			source := tail(safe(e.ID.Source), sourceWidth)
			row = cell(name, nameWidth) + cell(source, sourceWidth) + " " + status
		}
		if i == m.selected {
			lines = append(lines, m.accent(" › "+row))
		} else {
			lines = append(lines, "   "+row)
		}
	}
	if m.rows[m.selected].Duplicate {
		lines = append(lines, "* Same context name in multiple files. Each source is a separate target.")
	}
	if !wide && m.current.Source != "" {
		lines = append(lines, "+ Current context")
	}
	return lines
}

func (m *Model) panelLines() []string {
	var body []string
	switch m.screen {
	case investigationScreen:
		body = m.investigationLines()
	case configuration:
		body = m.configurationLines()
	case issues:
		if len(m.catalog.Issues()) == 0 {
			body = []string{"No discovery issues."}
		}
		for _, issue := range m.catalog.Issues() {
			s := issue.Reason
			if issue.Path != "" {
				s = safe(issue.Path) + "  •  " + s
			}
			body = append(body, s)
		}
	case help:
		if m.back == explorer {
			body = []string{m.breadcrumb(), "",
				"/  Search contexts    ↑ ↓  Select a source    Enter  Connect",
				"i  Discovery issues    r  Rescan kubeconfig sources    Esc  Fleet    q  Quit",
			}
			break
		}
		body = []string{m.breadcrumb(), "",
			"Tab  Focus fleet or content    f  Fullscreen    o  Fleet overview",
			":ns or n  Select a namespace    c  Contexts    x  Pods",
			":po  Pods    :svc  Services    :deploy  Deployments    :no  Nodes",
			":ing  Ingresses    :crd  CRDs    :config  Fleet configuration",
			"↑ ↓  Select or scroll     r  Refresh    Esc  Back    q  Quit",
			":events  Namespace events    :pf  Port forward manager",
			"Selected resource   d Describe    e Events    l Pod logs    F Port forward",
			":topology  Live Topology of connected clusters    :demo  Topology Demo (simulation)",
			":vms  Virtual Machines (KubeVirt)    :vm-topology  VM Topology    v  Table/Topology",
			":gpus  GPUs (NVIDIA, HAMi)    :gpu-topology  GPU Topology    :diagnose  Diagnostics",
			"!  or :shell  Operator shell (your local shell, outside OK Fleet's read-only boundary; exit returns here)",
			"Fleet   connection ● connected  ◌ connecting  ○ not connected  × failed,   then health ✓ ! … × (· when not connected)",
		}
		if m.browser != nil {
			body = append(body, "", strings.Join(m.resourceActions(), "    "),
				"Status   ✓ healthy   ! degraded   … pending   × failed")
			switch m.browser.collection.Kind {
			case resource.Pods, resource.Nodes:
				body = append(body, "Ratios   ! warning   !! critical   ~ stale   N/A unavailable   partial incomplete")
			}
		} else {
			body = append(body, "Enter  Connect and show target health")
		}
	}
	return strings.Split(ansi.Hardwrap(strings.Join(body, "\n"), max(1, m.width), true), "\n")
}

func (m *Model) footer() string {
	switch m.screen {
	case dashboard:
		if m.browser != nil {
			return m.resourceFooter()
		}
		if m.width < 76 {
			return "Tab Focus  n NS  : Go  ? Help  f Full  Enter Target  x Pods"
		}
		return "Tab Focus   n Namespace   : Go   ? Help   f Fullscreen   Enter Target   x Pods   c Contexts   r Retry   ! Shell"
	case palette:
		return "↑ ↓ Select   Enter Run   Esc Back"
	case namespaces:
		return "Type to search   ↑ ↓ Select   Enter Apply   Esc Back"
	case investigationScreen:
		if v := m.investigation; v != nil && v.message == "" && v.report.InvocationID == "" {
			return "Esc Cancel    q Quit"
		}
		return "↑ ↓ Scroll   Esc Back   q Quit"
	case operationScreen:
		return m.operationFooter()
	case topologyScreen:
		return m.topologyFooter()
	case configuration:
		return "↑ ↓ Scroll   r Reload configuration   Esc Fleet   q Quit"
	case issues, help:
		return "↑ ↓ Scroll   Esc Back   q Quit"
	default:
		if m.filter.Focused() {
			return "Type to filter   Enter Done   Esc Clear"
		}
		if m.width < 76 {
			return "/ Filter  Enter Connect  i Issues  r Rescan  Esc Fleet"
		}
		return "/ Filter   ↑ ↓ Select   Enter Connect   i Issues   r Rescan   Esc Fleet"
	}
}
