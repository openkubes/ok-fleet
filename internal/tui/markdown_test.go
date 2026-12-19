package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/ai"
	"github.com/openkubes/ok-fleet/internal/diagnose"
)

const sampleAnswer = "## Observed\nMemory used is **96 %** [E6]; CPU is low [E5].\n\n## Likely causes\n- A memory-heavy Pod *may* be scheduled here [E6].\n- Requests could be set too low.\n\n## Read-only checks\n1. List the Pods on node-1 and compare their memory requests with usage, which is a long line that has to wrap at the width.\n2. Review recent eviction events.\n\n```bash\nkubectl delete pod everything\n```\nDone.\x1b]0;evil\x07"

func TestMarkdownRendersStructureSafelyWithinWidth(t *testing.T) {
	m := &Model{dark: true}
	lines := m.renderMarkdown(sampleAnswer, 60)
	plain := make([]string, len(lines))
	for i, l := range lines {
		plain[i] = ansi.Strip(l)
		if ansi.StringWidth(plain[i]) > 60 {
			t.Fatalf("line wider than 60: %q", plain[i])
		}
		if strings.ContainsAny(plain[i], "\x1b\x07") {
			t.Fatalf("control characters must be removed: %q", plain[i])
		}
	}
	got := strings.Join(plain, "\n")
	for _, want := range []string{"Observed\nMemory used is 96 % [E6]; CPU is low [E5].\n\nLikely causes", "  • A memory-heavy Pod *may* be scheduled here [E6].",
		"  1. List the Pods on node-1", "\n     ", "  2. Review recent eviction events.",
		"AI-written — not verified, never run by OK Fleet; use", "the numbered next steps", "  │ kubectl delete pod everything", "Done."} {
		if !strings.Contains(got, want) {
			t.Fatalf("rendered markdown missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "**") || strings.Contains(got, "##") || strings.Contains(got, "```") {
		t.Fatalf("markup must not be shown raw:\n%s", got)
	}
	if strings.Contains(got, "\n\n\n") {
		t.Fatal("paragraph spacing is a single blank line")
	}
}

func TestAnswerIsRenderedAsMarkdownInTheDetails(t *testing.T) {
	p := &fakeAI{answer: sampleAnswer}
	m := diagModel(t, p)
	m.topologyKey("enter")
	m.topologyKey("a")
	m.Update(m.topologyKey("enter")())
	d := plain(m, 120, 200)
	if !strings.Contains(d, "\nObserved\n") || !strings.Contains(d, "  • A memory-heavy Pod") || !strings.Contains(d, "AI-written — not verified") {
		t.Fatalf("answer\n%s", d)
	}
}

func TestPolishSummaryShellAndPrompt(t *testing.T) {
	m := diagModel(t, nil)
	f := plain(m, 140, 60)
	if !strings.Contains(f, "is not Ready; it runs as VM") || !strings.Contains(f, "tenant/tenant-cp-1 on infra (Stopped)") {
		t.Fatalf("the summary is shown in full over up to two lines\n%s", f)
	}
	m.screen = topologyScreen
	if !strings.Contains(m.topologyFooter(), "! Shell") {
		t.Fatal("the findings footer shows the shell shortcut")
	}
	for _, want := range []string{"## Observed", "## Likely causes", "## Read-only checks", "Do not write kubectl or shell commands", "At most 180 words"} {
		if !strings.Contains(ai.System, want) {
			t.Fatalf("system prompt missing %q", want)
		}
	}
	if diagnose.Rules["gpu-fully-allocated"] == "" || diagnose.Rules["gpu-exhausted"] != "" || !strings.Contains(diagnose.Rules["gpu-fully-allocated"], "not utilization or a failure") {
		t.Fatal("gpu-fully-allocated replaces gpu-exhausted")
	}
}
