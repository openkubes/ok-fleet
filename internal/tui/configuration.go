package tui

import (
	"fmt"
	"strings"
)

func (m *Model) configurationLines() []string {
	var out []string
	if m.app != nil {
		if path := m.app.ConfigPath(); path != "" {
			out = append(out, "File  "+safe(path))
		}
	}
	if m.loading {
		return append(out, "Loading fleet configuration…")
	}
	if m.failure != "" {
		return append(out, "", safe(m.failure))
	}
	if m.catalog == nil {
		return out
	}
	targets := m.catalog.ConfiguredTargets()
	if len(targets) == 0 {
		return append(out, "", "No configured clusters. Use ok2 config init and ok2 config add.")
	}
	if target := m.catalog.ConfiguredDefault(); target != "" {
		out = append(out, "Default active  "+safe(target))
	}
	if active, _ := m.catalog.Active(); active.ID.Source != "" {
		out = append(out, "Startup target  "+safe(m.targetName(active)))
	}
	out = append(out, fmt.Sprintf("%d configured clusters", len(targets)), "")
	for _, t := range targets {
		startup := "Manual"
		if t.AutoConnect {
			startup = "Auto-connect"
		}
		if t.Entry.ID.Source != "" && t.Entry.ID == m.current {
			startup = "Active at startup"
			if t.AutoConnect {
				startup += " · Auto-connect"
			}
		}
		state := ""
		switch {
		case t.Problem != "":
			state = t.Problem
		case t.Entry.ID.Source != "":
			if s, ok := m.monitor.Status(t.Entry.ID); ok {
				state = "Monitored · " + connection(s)
			} else {
				state = m.unmonitoredStatus(t.Entry)
				if err := m.notes[t.Entry.ID]; err != nil {
					state += " · " + err.Error()
				}
			}
		}
		contextName := t.Entry.ID.Context
		if contextName == "" {
			contextName = t.Context
			if contextName == "" {
				contextName = "(file current-context)"
			}
		}
		out = append(out, m.accent(safe(t.Name))+"  ·  "+startup+"  ·  "+safe(state),
			"  Kubeconfig  "+safe(t.File), "  Context     "+safe(strings.TrimSpace(contextName)), "")
	}
	return out
}
