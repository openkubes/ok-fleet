package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/ai"
	"github.com/openkubes/ok-fleet/internal/diagnose"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// :diagnose shows deterministic findings over the read-only observations of
// every connected cluster. Next steps are read-only commands, shown and
// copyable, never run. An optional AI explanation sends only a previewed,
// redacted evidence bundle after an explicit Enter; the AI has no access to
// clusters, credentials, commands or a shell.

const diagItem = "finding"

type aiStage int

const (
	aiIdle aiStage = iota
	aiPreview
	aiWaiting
	aiDone
	aiFailed
)

// aiState is the explanation flow of the finding open in the details.
type aiState struct {
	stage   aiStage
	key     groupKey
	bundle  ai.Bundle
	names   *ai.Pseudonyms
	answer  string
	unknown []string
	cites   bool
	err     string
	seq     int
	copied  string
	at      time.Time // when the evidence snapshot was sent
}

type aiAnswerMsg struct {
	seq    int
	answer string
	err    error
}

// SetAI configures the optional explanation provider (nil: none).
func (m *Model) SetAI(p ai.Provider, share ai.Level) {
	m.aiProvider, m.aiShare = p, share
	if m.aiShare == "" {
		m.aiShare = ai.Findings
	}
}

func newDiagnoseLiveSet(trusted []string) *liveSet {
	s := newLiveSet()
	s.open = func(t topology.Target) (topology.Source, error) {
		return topology.NewDiagnoseLiveSource([]topology.Target{t}, trusted)
	}
	return s
}

func (m *Model) launchDiagnose() tea.Cmd {
	m.enterLiveTopology(newDiagnoseLiveSet(m.gpuTrusted))
	m.topo.diag, m.topo.table = true, true
	m.syncLive()
	return nil
}

func findingKey(f diagnose.Finding) groupKey {
	return groupKey{ns: diagItem, name: f.Rule + "|" + f.Subject.Cluster + "|" + f.Subject.String() + "|" + f.Detail}
}

func (m *Model) diagReport() diagnose.Report { return diagnose.Analyze(m.topo.snap) }

type diagColumn struct {
	title string
	value func(f diagnose.Finding) string
	order func(a, b diagnose.Finding) int
}

func diagColumns() []diagColumn {
	text := func(get func(diagnose.Finding) string) func(a, b diagnose.Finding) int {
		return func(a, b diagnose.Finding) int { return cmp.Compare(get(a), get(b)) }
	}
	subject := func(f diagnose.Finding) string { return f.Subject.String() }
	return []diagColumn{
		{"SEVERITY", func(f diagnose.Finding) string { return f.Severity.String() }, func(a, b diagnose.Finding) int { return cmp.Compare(a.Severity, b.Severity) }},
		{"CLUSTER", func(f diagnose.Finding) string { return f.Subject.Cluster }, text(func(f diagnose.Finding) string { return f.Subject.Cluster })},
		{"SUBJECT", subject, text(subject)},
		{"RULE", func(f diagnose.Finding) string { return f.Rule }, text(func(f diagnose.Finding) string { return f.Rule })},
		{"EVIDENCE", func(f diagnose.Finding) string { return fmt.Sprint(len(f.Facts)) }, func(a, b diagnose.Finding) int { return cmp.Compare(len(a.Facts), len(b.Facts)) }},
		{"SUMMARY", func(f diagnose.Finding) string { return f.Summary }, text(func(f diagnose.Finding) string { return f.Summary })},
	}
}

func (m *Model) diagRows() []diagnose.Finding {
	all := m.diagReport().Findings
	terms := strings.Fields(strings.ToLower(m.topo.filter))
	var rows []diagnose.Finding
	for _, f := range all {
		hay := strings.ToLower(strings.Join([]string{f.Severity.String(), f.Subject.Cluster, f.Subject.String(), f.Rule, f.Summary}, " "))
		if !slices.ContainsFunc(terms, func(t string) bool { return !strings.Contains(hay, t) }) {
			rows = append(rows, f)
		}
	}
	cols := diagColumns()
	col := cols[min(m.topo.sortCol, len(cols)-1)]
	slices.SortStableFunc(rows, func(a, b diagnose.Finding) int {
		o := col.order(a, b)
		if m.topo.sortDesc {
			o = -o
		}
		return cmp.Or(o, cmp.Compare(a.Severity, b.Severity), cmp.Compare(a.Subject.Cluster, b.Subject.Cluster), cmp.Compare(a.Subject.String(), b.Subject.String()))
	})
	return rows
}

func (m *Model) findFinding(k groupKey) (diagnose.Finding, diagnose.Report, bool) {
	r := m.diagReport()
	for _, f := range r.Findings {
		if findingKey(f) == k {
			return f, r, true
		}
	}
	return diagnose.Finding{}, r, false
}

func sevRole(s diagnose.Severity) (string, string) {
	switch s {
	case diagnose.Critical:
		return "!", "failed"
	case diagnose.Warning:
		return "▲", "pending"
	}
	return "·", "muted"
}

func (m *Model) diagTableLines() []string {
	t := m.topoTheme()
	width := m.topoW()
	report := m.diagReport()
	rows := m.diagRows()
	cols := diagColumns()
	count := map[diagnose.Severity]int{}
	for _, f := range report.Findings {
		count[f.Severity]++
	}
	arrow := map[bool]string{false: "↑", true: "↓"}[m.topo.sortDesc]
	summary := fmt.Sprintf("  read-only diagnostics  ·  %d critical · %d warning · %d info  ·  %d of %d shown  ·  sort %s %s",
		count[diagnose.Critical], count[diagnose.Warning], count[diagnose.Info], len(rows), len(report.Findings), cols[min(m.topo.sortCol, len(cols)-1)].title, arrow)
	if m.topo.filter != "" || m.topo.filtering {
		summary += "  ·  filter " + safe(m.topo.filter) + map[bool]string{true: "▌"}[m.topo.filtering]
	}
	tag := lipgloss.NewStyle().Bold(true).Padding(0, 1).Foreground(t.pick("#eafff2", "#06220f")).Background(t.pick("#047857", "#54d08a")).Render("LIVE")
	out := []string{fit(tag+t.style("muted").Render(summary), width)}
	if len(report.Coverage) > 0 {
		out = append(out, t.style("pending").Render(fmt.Sprintf("coverage gaps (%d) — not assessed, not healthy:", len(report.Coverage))))
		for _, g := range report.Coverage {
			line := fmt.Sprintf("  %s: %s %s", g.Cluster, g.Area, g.State)
			if g.Note != "" {
				line += " · " + g.Note
			}
			out = append(out, t.style("muted").Render(fit(safe(line), width)))
		}
	}
	ai := "AI explanation off (--ai-provider)"
	if m.aiProvider != nil {
		ai = fmt.Sprintf("AI explanation: %s → %s · share %s · preview and Enter before each send", m.aiProvider.Name(), m.aiProvider.Destination(), m.aiShare)
	}
	out = append(out, t.style("muted").Render(fit(safe(ai), width)), "")
	if m.topo.menu {
		out = append(out, t.style("accent").Render("Sort by")+t.style("muted").Render("   ↑ ↓ choose · Enter apply · d direction · Esc close"))
		for i, c := range cols {
			out = append(out, map[bool]string{true: " › ", false: "   "}[i == m.topo.menuIndex]+c.title)
		}
		return out
	}
	const summaryCol = 5
	widths := make([]int, len(cols))
	for i, c := range cols {
		widths[i] = len(c.title)
		for _, f := range rows {
			widths[i] = max(widths[i], ansi.StringWidth(safe(c.value(f))))
		}
		widths[i] = min(widths[i], 44)
	}
	visible := []int{0, 1, 2, 3, 4, 5}
	if off := m.topo.colOffset; off > 0 {
		visible = append([]int{2}, []int{0, 1, 3, 4, 5}[min(off, 4):]...)
	}
	// SUMMARY (always last) takes the remaining width and wraps onto a second line.
	prefix := 0
	for _, i := range visible {
		if i != summaryCol {
			prefix += widths[i] + 2
		}
	}
	widths[summaryCol] = max(24, width-4-prefix)
	render := func(get func(i int) string) string {
		var parts []string
		for _, i := range visible {
			parts = append(parts, cell(get(i), widths[i]))
		}
		return strings.Join(parts, "  ")
	}
	out = append(out, t.style("muted").Render(fit("    "+render(func(i int) string { return cols[i].title }), width)))
	if len(rows) == 0 {
		msg := "No findings in the observed fleet."
		if len(report.Coverage) > 0 {
			msg = "No findings in what could be observed (see coverage gaps above)."
		}
		if m.topo.filter != "" {
			msg = "No findings match the filter."
		}
		return append(out, t.style("muted").Render(msg))
	}
	for _, f := range rows {
		glyph, role := sevRole(f.Severity)
		summary := wrapTo(safe(f.Summary), widths[summaryCol])
		if len(summary) > 2 {
			summary = []string{summary[0], fit(summary[1]+" "+strings.Join(summary[2:], " "), widths[summaryCol])}
		}
		line := render(func(i int) string {
			if i == summaryCol {
				return summary[0]
			}
			return cols[i].value(f)
		})
		if m.topo.sel == findingKey(f) && !m.sidebarFocused() {
			out = append(out, selMarker+" "+t.style(role).Render(glyph)+" "+lipgloss.NewStyle().Reverse(true).Render(fit(line, width-4)))
		} else {
			out = append(out, "  "+t.style(role).Render(glyph)+" "+fit(line, width-4))
		}
		if len(summary) > 1 && slices.Contains(visible, summaryCol) {
			out = append(out, t.style("muted").Render(fit(strings.Repeat(" ", 4+prefix)+summary[1], width)))
		}
	}
	return out
}

func (m *Model) diagDetailLines() []string {
	t := m.topoTheme()
	width := m.topoW()
	head := t.style("accent").Render("FINDING")
	f, report, ok := m.findFinding(m.topo.sel)
	a := &m.topo.ai
	if !ok {
		out := []string{head, "", t.style("muted").Render("This finding no longer holds in the current observations. Esc returns.")}
		if a.stage == aiDone && a.key == m.topo.sel { // keep the analysis and its original evidence
			out = append(out, "", t.style("accent").Render("AI interpretation")+t.style("muted").Render("  unverified · recommendations only"))
			out = append(out, m.aiAnswerLines(false, width)...)
		}
		return out
	}
	if a.stage == aiPreview && a.key == m.topo.sel {
		lines := []string{t.style("accent").Render("SEND TO AI?") + t.style("muted").Render("  exactly this payload, nothing else"), "",
			fit(safe(fmt.Sprintf("Destination  %s", m.aiProvider.Destination())), width),
			fit(safe(fmt.Sprintf("Model        %s · share level %s · %d bytes", m.aiProvider.Name(), a.bundle.Level, len(a.bundle.JSON()))), width)}
		if m.aiProvider.Remote() {
			lines = append(lines, t.style("pending").Render("This leaves your workstation."))
		}
		lines = append(lines, t.style("muted").Render("Enter send · Esc cancel · ↑ ↓ scroll"), "")
		for _, l := range strings.Split(a.bundle.JSON(), "\n") {
			lines = append(lines, fit(safe(l), width))
		}
		return lines
	}
	glyph, role := sevRole(f.Severity)
	row := func(label, value string) string {
		return t.style("muted").Render(cell(label, 8)) + fit(safe(value), max(4, width-8))
	}
	out := []string{head + "  " + t.style(role).Render(glyph+" "+f.Severity.String()) + "  " + t.style("accent").Render(fit(safe(f.Rule), width-24)), "",
		fit(safe(f.Summary), width), t.style("muted").Render(fit(diagnose.Rules[f.Rule], width)), "",
		t.style("accent").Render("Evidence") + t.style("muted").Render("  observed facts"),
	}
	for _, fact := range f.Facts {
		v := fact.Key + " = " + fact.Value + "  (" + fact.Subject.Cluster + " " + fact.Subject.String() + " · " + fact.Source
		if fact.State != "" {
			v += " · " + fact.State
		}
		out = append(out, row(fact.ID, v+")"))
	}
	if len(f.Related) > 0 {
		out = append(out, "", t.style("accent").Render("Correlated"))
		for _, r := range f.Related {
			out = append(out, "  "+fit(safe(r.Cluster+"  "+r.String()), width-2))
		}
	}
	var gaps []string
	for _, g := range report.Coverage {
		if g.Cluster == f.Subject.Cluster {
			gaps = append(gaps, g.Area+" "+g.State)
		}
	}
	if len(gaps) > 0 {
		out = append(out, "", t.style("pending").Render("Not assessed in "+f.Subject.Cluster+": ")+t.style("muted").Render(fit(safe(strings.Join(gaps, " · ")), width-20)))
	}
	out = append(out, "", t.style("accent").Render("Next steps")+t.style("muted").Render("  read-only · shown, never run · 1–9 copies"))
	for i, c := range f.Next {
		out = append(out, t.style("muted").Render(fmt.Sprintf(" %d ", i+1))+fit(safe(c), width-3))
	}
	if a.copied != "" {
		out = append(out, t.style("ready").Render("   copied to the clipboard: "+fit(safe(a.copied), width-30)))
	}
	out = append(out, "", t.style("accent").Render("AI interpretation")+t.style("muted").Render("  unverified · recommendations only"))
	switch {
	case m.aiProvider == nil:
		out = append(out, t.style("muted").Render("off — start ok2 with --ai-provider ollama|anthropic to enable"))
	case a.key != m.topo.sel || a.stage == aiIdle:
		out = append(out, t.style("muted").Render(fit(safe(fmt.Sprintf("a  preview what would be sent to %s", m.aiProvider.Name())), width)))
	case a.stage == aiWaiting:
		out = append(out, t.style("progressing").Render("waiting for "+m.aiProvider.Name()+" …"))
	case a.stage == aiFailed:
		out = append(out, t.style("failed").Render(fit(safe(a.err), width)))
	case a.stage == aiDone:
		current, _ := ai.Build(diagnose.Report{Findings: []diagnose.Finding{f}}, nil, m.aiShare)
		out = append(out, m.aiAnswerLines(sameEvidence(a.bundle, current), width)...)
	}
	return out
}

// sameEvidence compares the evidence of the analysed finding with its current
// evidence by subject, key and value (IDs are renumbered on refresh).
func sameEvidence(sent, now ai.Bundle) bool {
	facts := func(b ai.Bundle) []string {
		var out []string
		for _, f := range b.Findings {
			out = append(out, f.Rule+"|"+f.Subject)
			for _, e := range f.Evidence {
				out = append(out, e.Subject+"|"+e.Key+"|"+e.Value+"|"+e.State)
			}
		}
		return out
	}
	return slices.Equal(facts(sent), facts(now))
}

// aiAnswerLines renders a finished analysis: when it was made, whether the
// evidence has changed since, the answer, and the evidence exactly as sent.
// A changed finding is never re-sent automatically.
func (m *Model) aiAnswerLines(unchanged bool, width int) []string {
	t := m.topoTheme()
	a := &m.topo.ai
	out := []string{t.style("muted").Render("analysed at " + a.at.Format("15:04:05") + " — evidence snapshot kept below")}
	if !unchanged {
		out = append(out, t.style("pending").Render(fit("Evidence changed since analysis — refresh recommended. (a previews a new analysis)", width)))
	}
	if len(a.unknown) > 0 {
		out = append(out, t.style("failed").Render(fit(safe("cites evidence that does not exist: "+strings.Join(a.unknown, ", ")+" — treat with care"), width)))
	}
	if !a.cites {
		out = append(out, t.style("pending").Render("cites no evidence — treat as unsupported"))
	}
	out = append(out, m.renderMarkdown(a.answer, width)...)
	out = append(out, "", t.style("muted").Render("Evidence as sent (the IDs the answer cites):"))
	for _, bf := range a.bundle.Findings {
		for _, e := range bf.Evidence {
			out = append(out, t.style("muted").Render(fit(safe(fmt.Sprintf("  %s  %s = %s  (%s)", e.ID, e.Key, e.Value, a.names.Reveal(e.Subject))), width)))
		}
	}
	return out
}

// diagDetailKey handles the finding details: copy, AI preview/send, back.
func (m *Model) diagDetailKey(k string) tea.Cmd {
	a := &m.topo.ai
	if a.stage == aiPreview && a.key == m.topo.sel {
		switch k {
		case "enter":
			if _, _, ok := m.findFinding(m.topo.sel); !ok { // the preview is no longer on screen
				a.stage = aiIdle
				return nil
			}
			m.aiSeq++ // never resets, so a late answer can never match another request
			a.stage, a.seq, a.at = aiWaiting, m.aiSeq, m.clock()
			m.scroll = 0
			return m.askAI(a.seq, a.bundle)
		case "esc":
			a.stage = aiIdle
			m.scroll = 0
		default:
			m.scrollKey(k)
		}
		return nil
	}
	switch k {
	case "esc", "o":
		m.topo.drill, m.scroll, m.topo.follow = false, 0, true
		a.copied = ""
		return nil
	case "a":
		if m.aiProvider == nil || a.stage == aiWaiting {
			return nil
		}
		f, report, ok := m.findFinding(m.topo.sel)
		if !ok {
			return nil
		}
		// Only this finding and the coverage of its own cluster.
		a.bundle, a.names = ai.Build(report, []string{f.ID}, m.aiShare)
		a.stage, a.key, a.answer, a.err, a.unknown = aiPreview, m.topo.sel, "", "", nil
		m.scroll = 0
		return nil
	}
	if len(k) == 1 && k[0] >= '1' && k[0] <= '9' {
		if f, _, ok := m.findFinding(m.topo.sel); ok {
			if i := int(k[0] - '1'); i < len(f.Next) {
				a.copied = f.Next[i]
				return tea.SetClipboard(f.Next[i])
			}
		}
		return nil
	}
	m.scrollKey(k)
	return nil
}

// askAI sends the previewed bundle; the result returns as an aiAnswerMsg.
func (m *Model) askAI(seq int, b ai.Bundle) tea.Cmd {
	p := m.aiProvider
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
		defer cancel()
		answer, err := p.Explain(ctx, b)
		return aiAnswerMsg{seq: seq, answer: answer, err: err}
	}
}

func (m *Model) applyAIAnswer(msg aiAnswerMsg) {
	if m.topo == nil || !m.topo.diag || msg.seq != m.topo.ai.seq || m.topo.ai.stage != aiWaiting {
		return
	}
	a := &m.topo.ai
	if msg.err != nil {
		a.stage, a.err = aiFailed, "AI explanation failed: "+msg.err.Error()
		return
	}
	a.unknown, a.cites = a.bundle.Check(msg.answer)
	a.stage, a.answer = aiDone, a.names.Reveal(msg.answer)
}
