package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type command struct {
	name string
	run  func() tea.Cmd
}

func (m *Model) commands() []command {
	cmds := []command{
		{"Fleet overview", func() tea.Cmd { return m.dashboardKey("o") }},
		{"Context explorer", func() tea.Cmd { return m.dashboardKey("c") }},
		{"Toggle fullscreen", func() tea.Cmd { return m.dashboardKey("f") }},
	}
	if m.activeID().Source != "" {
		cmds = append(cmds, command{"Review selected context", func() tea.Cmd {
			m.openReview(m.fleetRows[m.active], dashboard)
			return nil
		}})
	}
	if m.activeID().Source != "" {
		for _, kind := range resource.Builtins() {
			cmds = append(cmds, command{"Browse " + string(kind), func() tea.Cmd {
				return m.openResource(resource.Collection{Kind: kind})
			}})
		}
	}
	if _, ok := m.monitor.Status(m.activeID()); ok {
		cmds = append(cmds,
			command{"Selected target health", func() tea.Cmd { m.leaveResources(); return m.dashboardKey("enter") }},
			command{"Retry selected target", func() tea.Cmd { return m.dashboardKey("r") }},
			command{"Stop monitoring selected target", func() tea.Cmd {
				m.monitor.Remove(m.activeID())
				m.resetResource()
				return m.schedule()
			}},
		)
	}
	query := strings.ToLower(m.command.Value())
	var matches []command
	for _, c := range cmds {
		if strings.Contains(strings.ToLower(c.name), query) {
			matches = append(matches, c)
		}
	}
	return matches
}

func (m *Model) paletteKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.screen, m.scroll = dashboard, 0
		m.command.Blur()
	case "up":
		m.scroll = max(0, m.scroll-1)
	case "down":
		m.scroll = min(m.scroll+1, max(0, len(m.commands())-1))
	case "enter":
		matches := m.commands()
		if len(matches) > 0 {
			chosen := matches[min(m.scroll, len(matches)-1)]
			m.screen, m.scroll = dashboard, 0
			m.command.Blur()
			return chosen.run()
		}
	default:
		return m.updateInput(msg)
	}
	return nil
}

func (m *Model) paletteLines() []string {
	lines := []string{m.command.View(), ""}
	matches := m.commands()
	if len(matches) == 0 {
		return append(lines, "No matching commands.")
	}
	for i, c := range matches {
		if i == m.scroll {
			lines = append(lines, m.accent(" › "+c.name))
		} else {
			lines = append(lines, "   "+c.name)
		}
	}
	return lines
}
