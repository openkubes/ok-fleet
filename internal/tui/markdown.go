package tui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// renderMarkdown renders the small Markdown subset language models use —
// headings, paragraphs, bullet and numbered lists, fenced code blocks, bold and
// inline code — as plain terminal lines of at most width columns. Every line
// is sanitized; nothing is interpreted or executed. Code blocks are marked as
// AI-written: the deterministic, verified commands are the numbered next steps.
func (m *Model) renderMarkdown(text string, width int) []string {
	t := m.topoTheme()
	width = max(width, 20)
	var out []string
	blank := func() {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
	}
	inCode := false
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, " \t")
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			if !inCode {
				blank()
				for _, l := range hanging("  ", "AI-written — not verified, never run by OK Fleet; use the numbered next steps", width) {
					out = append(out, t.style("pending").Render(l))
				}
			} else {
				out = append(out, "")
			}
			inCode = !inCode
			continue
		}
		if inCode {
			out = append(out, t.style("muted").Render("  │ ")+fit(safe(line), width-4))
			continue
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			blank()
		case heading.MatchString(trimmed):
			blank()
			out = append(out, t.style("accent").Render(fit(inline(heading.ReplaceAllString(trimmed, "")), width)))
		case bullet.MatchString(line):
			body := bullet.ReplaceAllString(line, "")
			out = append(out, hanging("  • ", inline(body), width)...)
		case numbered.MatchString(line):
			n := numbered.FindStringSubmatch(line)
			out = append(out, hanging("  "+n[1]+". ", inline(numbered.ReplaceAllString(line, "")), width)...)
		case rule.MatchString(trimmed):
			blank()
		default:
			out = append(out, wrapTo(inline(trimmed), width)...)
		}
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

var (
	heading  = regexp.MustCompile(`^#{1,6}\s+`)
	bullet   = regexp.MustCompile(`^\s*[-*+]\s+`)
	numbered = regexp.MustCompile(`^\s*(\d{1,3})[.)]\s+`)
	rule     = regexp.MustCompile(`^(-{3,}|\*{3,}|_{3,})$`)
	emphasis = regexp.MustCompile(`\*\*|__`)
)

// inline drops bold markers and sanitizes; inline code keeps its backticks so
// a command-looking fragment stays recognizable as quoted text.
func inline(s string) string {
	return safe(emphasis.ReplaceAllString(s, ""))
}

// hanging wraps text after a list marker with the continuation indented.
func hanging(marker, text string, width int) []string {
	pad := strings.Repeat(" ", ansi.StringWidth(marker))
	var out []string
	for i, l := range wrapTo(text, max(8, width-len(pad))) {
		if i == 0 {
			out = append(out, marker+l)
		} else {
			out = append(out, pad+l)
		}
	}
	return out
}
