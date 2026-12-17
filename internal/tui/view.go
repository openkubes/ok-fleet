package tui

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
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

func (m *Model) title() string {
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
	case review:
		title = "Context review"
	case issues:
		title = "Discovery issues"
	case help:
		title = "Help"
	}
	width := max(1, m.width)
	left := fit(safe(m.brand)+"  |  "+title, width-11)
	gap := max(1, width-ansi.StringWidth(left)-9)
	return m.accent(left) + strings.Repeat(" ", gap) + m.accent("READ ONLY")
}

func (m *Model) View() tea.View {
	lines := []string{m.title(), m.muted(strings.Repeat("─", max(1, m.width)))}
	if m.screen == dashboard {
		lines = append(lines, m.dashboardLines()...)
	} else if m.screen == palette {
		lines = append(lines, m.paletteLines()...)
	} else if m.screen == explorer {
		lines = append(lines, m.explorerLines()...)
	} else {
		panel := m.panelLines()
		start := min(m.scroll, max(0, len(panel)-m.panelHeight()))
		lines = append(lines, panel[start:min(len(panel), start+m.panelHeight())]...)
	}
	for len(lines) < m.height-1 {
		lines = append(lines, "")
	}
	lines = append(lines, m.muted(m.footer()))
	for i := range lines {
		lines[i] = fit(lines[i], m.width)
	}
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

func (m *Model) panelHeight() int { return max(1, m.height-3) }

func (m *Model) explorerLines() []string {
	lines := []string{m.filter.View(), ""}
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
	lines = append(lines, count, "")
	if len(m.rows) == 0 {
		return append(lines, "No contexts match. Press / to change your filter or i to inspect source issues.")
	}
	available := max(1, m.height-9)
	start := min(max(0, m.selected-available+1), max(0, len(m.rows)-available))
	wide := m.width >= 76
	contextWidth := 19
	aliasWidth := 15
	sourceWidth := m.width - 4 - aliasWidth - contextWidth - 28
	if wide {
		lines = append(lines, m.muted("   "+cell("ALIAS", aliasWidth)+cell("CONTEXT", contextWidth)+
			cell("SOURCE", sourceWidth)+" "+cell("TRUST", 14)+"CONNECTION"))
	} else {
		lines = append(lines, m.muted("   CONTEXT / SOURCE / TRUST"))
	}
	for i := start; i < min(start+available, len(m.rows)); i++ {
		e := m.rows[i]
		name := e.ID.Context
		if e.Duplicate {
			name = "* " + name
		}
		status := "Disconnected"
		if sample, ok := m.monitor.Status(e.ID); ok {
			status = connection(sample)
		}
		trust := m.trust(e)
		var row string
		if wide {
			alias := strings.Join(e.Aliases, ", ")
			if alias == "" {
				alias = "—"
			}
			link := tail(safe(e.ID.Source), sourceWidth)
			row = cell(alias, aliasWidth) + cell(name, contextWidth) + cell(link, sourceWidth) + " " +
				cell(trust, 14) + status
		} else {
			nameWidth := max(8, m.width/3)
			sourceWidth := max(1, m.width-nameWidth-17)
			source := tail(safe(e.ID.Source), sourceWidth)
			row = cell(name, nameWidth) + cell(source, sourceWidth) + " " + trust
		}
		if i == m.selected {
			lines = append(lines, m.accent(" › "+row))
		} else {
			lines = append(lines, "   "+row)
		}
	}
	if m.rows[m.selected].Duplicate {
		lines = append(lines, "", "* Same context name in multiple files. Inspect the source before trusting.")
	}
	return lines
}

func (m *Model) trust(e fleet.Entry) string {
	switch {
	case e.Blocked != "":
		return "Blocked"
	case m.notes[e.ID] != "":
		return "Recheck"
	default:
		if _, ok := m.monitor.Status(e.ID); ok {
			return "Trusted"
		}
		return "Review"
	}
}

func (m *Model) panelLines() []string {
	var body []string
	switch m.screen {
	case review:
		body = m.reviewLines(m.reviewed)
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
		body = []string{
			"/  Search contexts by alias, name, cluster, or source",
			"Tab  Move focus between the fleet sidebar and content",
			"c  Context explorer    o  Fleet overview    :  Command palette",
			"f  Toggle fullscreen    r  Retry selected trusted target",
			"↑ ↓  Select a context or scroll details",
			"Enter  Review the selected context",
			"t  Trust the reviewed context for this session and probe",
			"r  Rescan sources in the explorer, or retry a trusted context in review",
			"i  List discovery issues", "Esc  Back", "q  Quit",
		}
	}
	return strings.Split(ansi.Hardwrap(strings.Join(body, "\n"), max(1, m.width), true), "\n")
}

func (m *Model) reviewLines(e fleet.Entry) []string {
	var refs []string
	for _, ref := range []struct {
		set  bool
		name string
	}{{e.FileCA, "CA"}, {e.FileCert, "client certificate"}, {e.FileKey, "client key"}, {e.FileToken, "token"}} {
		if ref.set {
			refs = append(refs, ref.name)
		}
	}
	files := "None"
	if len(refs) != 0 {
		files = strings.Join(refs, ", ") + " (within the source directory)"
	}
	ca := "System trust"
	if e.CertificateAuthority {
		ca = "Kubeconfig CA"
	}
	body := []string{
		"Context      " + safe(e.ID.Context),
		"Source       " + safe(e.ID.Source),
		"Cluster      " + safe(e.Cluster),
		"Namespace    " + safe(e.Namespace),
		"Account      " + safe(e.Account),
		"Server       " + safe(e.Server),
		"TLS name     " + safe(e.TLSServerName),
		"TLS roots    " + ca,
		"Auth         " + e.Auth,
		"File refs    " + files,
		"",
	}
	if e.Duplicate {
		body = append(body, "* This context name also exists in another source.")
	}
	status, trusted := m.monitor.Status(e.ID)
	switch {
	case e.Blocked != "":
		body = append(body, "Blocked  •  "+e.Blocked)
	case m.busy:
		body = append(body, "Preparing the reviewed target…")
	case m.failure != "":
		body = append(body, safe(m.failure))
	case m.notes[e.ID] != "":
		body = append(body, safe(m.notes[e.ID]))
	case !trusted:
		body = append(body, "Disconnected  •  review only", "Trust approves this target and its listed file references for this session.")
	default:
		result := status.Latest.Summary.Connection
		line := "Trusted this session  •  " + connection(status)
		if result.State == kube.Responded {
			line += "  •  " + safe(result.Version)
		}
		body = append(body, line, "The version probe reports API reachability.")
	}
	return body
}

func (m *Model) footer() string {
	switch m.screen {
	case dashboard:
		if m.browser != nil {
			return m.resourceFooter()
		}
		if m.width < 76 {
			return "Tab Focus  Enter Open  x Resources  c Contexts  : Menu  f Full  r Retry"
		}
		return "Tab Focus   Enter Open   x Resources   c Contexts   : Commands   f Fullscreen   r Retry"
	case palette:
		return "↑ ↓ Select   Enter Run   Esc Back"
	case review:
		e := m.reviewed
		_, trusted := m.monitor.Status(e.ID)
		switch {
		case e.Blocked != "", m.busy, m.notes[e.ID] != "":
			return "↑ ↓ Scroll   Esc Back   q Quit"
		case trusted:
			return "r Retry   ↑ ↓ Scroll   Esc Back   q Quit"
		default:
			return "t Trust & probe   ↑ ↓ Scroll   Esc Back   q Quit"
		}
	case issues, help:
		return "↑ ↓ Scroll   Esc Back   q Quit"
	default:
		if m.filter.Focused() {
			return "Type to filter   Enter Done   Esc Clear"
		}
		if m.width < 76 {
			return "/ Filter  Enter Review  i Issues  r Rescan  Esc Fleet"
		}
		return "/ Filter   ↑ ↓ Select   Enter Review   i Issues   r Rescan   Esc Fleet"
	}
}
