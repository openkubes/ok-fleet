package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const signetWidth = 8

type signetFace struct {
	dark, light string
}

type signetRun struct {
	face   signetFace
	glyphs string
}

// Derived from the eight fills and open channels of openkubes-cube-v2.svg.
// Each run uses one face's palette. Gaps and the unfilled parts of the
// block glyphs retain the terminal background in every color profile.
var cubeSignet = func() [4][]signetRun {
	space := signetFace{}
	crown := signetFace{"#27A8F2", "#087FED"}
	top := signetFace{"#76D1FF", "#2E75CF"}
	left := signetFace{"#176BC4", "#083C86"}
	right := signetFace{"#25C5CE", "#087C98"}
	lowerBlue := signetFace{"#287DE0", "#1559B5"}
	green := signetFace{"#42D98E", "#158B4A"}
	rightOrange := signetFace{"#FFA52D", "#E68E15"}
	lowerOrange := signetFace{"#F47B16", "#EB5414"}
	return [4][]signetRun{
		// Flip the lower glyphs vertically and retain the four upper colors.
		{{green, "▗▄▟▘"}, {rightOrange, "▝▙▄▖"}},
		{{green, "▀"}, {space, " "}, {crown, "◢▌"}, {top, "▐◣"}, {space, " "}, {rightOrange, "▀"}},
		{{lowerBlue, "▄"}, {space, " "}, {left, "◥▌"}, {right, "▐◤"}, {space, " "}, {lowerOrange, "▄"}},
		{{lowerBlue, "▝▀▜▖"}, {lowerOrange, "▗▛▀▘"}},
	}
}()

func (m *Model) showSignet() bool {
	return !m.noBranding && m.width >= 90 && m.height >= 24
}

func (m *Model) headerHeight() int {
	if m.showSignet() {
		return len(cubeSignet)
	}
	return 2
}

func (m *Model) headerLines() []string {
	width := max(1, m.width)
	if !m.showSignet() {
		return []string{m.title(width), m.muted(strings.Repeat("─", width))}
	}
	signet := m.signetLines()
	contentWidth := width - signetWidth - 1
	blank := strings.Repeat(" ", contentWidth)
	title := m.title(contentWidth)
	return []string{
		blank + " " + signet[0],
		title + strings.Repeat(" ", contentWidth+1-ansi.StringWidth(title)) + signet[1],
		blank + " " + signet[2],
		m.muted(strings.Repeat("─", contentWidth)) + " " + signet[3],
	}
}

func (m *Model) signetLines() [4]string {
	if m.ascii {
		return [4]string{
			`  /^^\  `,
			`| /--\ |`,
			`| \||/ |`,
			` \_  _/ `,
		}
	}
	var lines [4]string
	for i, row := range cubeSignet {
		var line strings.Builder
		for _, run := range row {
			if run.face.dark == "" {
				line.WriteString(run.glyphs)
				continue
			}
			shade := run.face.dark
			if !m.dark {
				shade = run.face.light
			}
			line.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(shade)).Render(run.glyphs))
		}
		lines[i] = line.String()
	}
	return lines
}
