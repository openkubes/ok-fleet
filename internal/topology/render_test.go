package topology

import (
	"strings"
	"testing"
)

func joinLines(ls []string) string { return strings.Join(ls, "\n") }

func TestRenderShowsBothClustersAndNodes(t *testing.T) {
	out := joinLines(Render(TwoClusterBaseline().Frames[0], 100, 0))
	for _, want := range []string{"FLEET TOPOLOGY", "ok-infra", "ok-ai", "worker-01", "gpu-01", glyphReady} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q\n%s", want, out)
		}
	}
	// Tiles are glyph+revision (kube-ops-view style), not workload names. Both
	// clusters' distinct revisions must appear — evidence the tiles rendered and
	// the two clusters are not conflated.
	for _, rev := range []string{"r12", "r13"} {
		if !strings.Contains(out, rev) {
			t.Errorf("expected revision tile %q in render\n%s", rev, out)
		}
	}
}

func TestGlyphsAreDistinct(t *testing.T) {
	// Monochrome safety: every pod state must map to a distinct glyph, so state
	// is legible without colour.
	states := []Pod{
		{Phase: PhaseRunning, Ready: true},
		{Phase: PhaseRunning, Ready: false},
		{Phase: PhasePending},
		{Phase: PhaseFailed},
		{Phase: PhaseRunning, Terminating: true},
	}
	seen := map[string]bool{}
	for _, p := range states {
		g := podGlyph(p)
		if seen[g] {
			t.Fatalf("glyph %q is not unique across states", g)
		}
		seen[g] = true
	}
	if len(seen) != len(states) {
		t.Fatalf("got %d distinct glyphs, want %d", len(seen), len(states))
	}
}

func TestMeterStaleShowsNoPercent(t *testing.T) {
	stale := meter("cpu", Meter{State: FeedStale}, 8)
	if strings.Contains(stale, "%") {
		t.Errorf("stale meter must not show a percentage: %q", stale)
	}
	if !strings.Contains(stale, "stale") {
		t.Errorf("stale meter must say 'stale': %q", stale)
	}
	absent := meter("mem", Meter{State: FeedAbsent}, 8)
	if strings.Contains(absent, "%") {
		t.Errorf("absent meter must not show a percentage: %q", absent)
	}
	fresh := meter("cpu", Meter{Used: 4, Allocatable: 8, State: FeedFresh}, 8)
	if !strings.Contains(fresh, "50%") {
		t.Errorf("fresh 4/8 meter should read 50%%: %q", fresh)
	}
	if strings.Count(fresh, "▓") != 4 {
		t.Errorf("fresh 50%% meter should have 4 filled cells: %q", fresh)
	}
}

func TestRenderPendingVisibleWithReason(t *testing.T) {
	out := joinLines(Render(NodeDrain().Frames[1], 100, 0))
	if !strings.Contains(out, "pending") {
		t.Errorf("drain render should show a pending tray\n%s", out)
	}
	if !strings.Contains(out, "Insufficient cpu") {
		t.Errorf("pending pod must show its scheduler reason\n%s", out)
	}
	if !strings.Contains(out, "cordoned") {
		t.Errorf("cordoned node must be labelled\n%s", out)
	}
}

func TestRenderUnavailabilityExplicit(t *testing.T) {
	out := joinLines(Render(StaleRestricted().Frames[0], 120, 0))
	for _, want := range []string{"metrics stale", "reconnecting", "restricted", "disconnected", "RBAC denied"} {
		if !strings.Contains(strings.ToLower(out), strings.ToLower(want)) {
			t.Errorf("unavailability not explicit: missing %q\n%s", want, out)
		}
	}
}

func TestRenderHeightBounded(t *testing.T) {
	ls := Render(StaleRestricted().Frames[0], 100, 5)
	if len(ls) > 5 {
		t.Fatalf("render exceeded height bound: %d lines", len(ls))
	}
	if !strings.Contains(ls[len(ls)-1], "more lines") {
		t.Errorf("truncated render should note hidden lines, got %q", ls[len(ls)-1])
	}
}

func TestRenderTimelineShowsEvents(t *testing.T) {
	out := joinLines(RenderTimeline(Timeline().Frames[0].Clusters[0], 120, 0))
	for _, want := range []string{"TIMELINE", string(EventEndpointChanged), string(EventScheduled), "svc/checkout"} {
		if !strings.Contains(out, want) {
			t.Errorf("timeline missing %q\n%s", want, out)
		}
	}
}

func TestRenderRolloutBlueGreenShowsObservedSwitch(t *testing.T) {
	c := BlueGreen().Frames[1].Clusters[0]
	out := joinLines(RenderRollout(c, 120, 0))
	for _, want := range []string{
		"ROLLOUT", "Service shop/checkout", "selector  app=checkout rev=r13",
		"active backend  r13", "previous r12", "traffic share not inferred", "was r12",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rollout render missing %q\n%s", want, out)
		}
	}
}

func TestRenderRolloutRollingShowsRevisionLadder(t *testing.T) {
	c := RollingUpdate().Frames[1].Clusters[0]
	out := strings.ToLower(joinLines(RenderRollout(c, 120, 0)))
	for _, want := range []string{"web:1.9.0", "web:1.8.3", "rolling", "superseded"} {
		if !strings.Contains(out, want) {
			t.Errorf("rolling render missing %q\n%s", want, out)
		}
	}
}

func TestClipRuneSafe(t *testing.T) {
	if got := clip("hello", 10); got != "hello" {
		t.Errorf("short string should be unchanged, got %q", got)
	}
	if got := clip("hello world", 5); got != "hell…" {
		t.Errorf("clip to 5 = %q, want %q", got, "hell…")
	}
	// Multi-byte glyphs must not be split mid-rune.
	g := clip("●◐○!×", 3)
	if len([]rune(g)) != 3 {
		t.Errorf("rune-aware clip expected 3 runes, got %q (%d)", g, len([]rune(g)))
	}
}
