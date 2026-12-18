package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSignetHeaderTracksTerminalSize(t *testing.T) {
	m := New(t.Context(), nil, "Fixture Fleet")
	for _, tc := range []struct {
		width, height, header int
		enabled               bool
	}{
		{90, 24, 4, true},
		{89, 24, 2, true},
		{90, 23, 2, true},
		{120, 35, 2, false},
		{120, 35, 4, true},
	} {
		m.SetBranding(tc.enabled)
		m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
		lines := strings.Split(ansi.Strip(m.View().Content), "\n")
		if len(lines) != tc.height || !strings.Contains(lines[tc.header], "Target") {
			t.Fatalf("%dx%d with branding %t: unexpected layout %q", tc.width, tc.height, tc.enabled, lines)
		}
		labelRow := 0
		if tc.header == 4 {
			labelRow = 1
			for i, line := range m.signetLines() {
				if ansi.StringWidth(line) != signetWidth {
					t.Errorf("signet row %d exceeds its reserved width: %q", i, line)
				}
			}
		}
		if !strings.Contains(lines[labelRow], "Fixture Fleet") || strings.Contains(lines[labelRow], "READ ONLY") {
			t.Errorf("%dx%d displayed an unexpected header: %q", tc.width, tc.height, lines[labelRow])
		}
	}
}
