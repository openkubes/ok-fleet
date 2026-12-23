package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type command struct {
	key, name string
	aliases   []string // exact-match alternatives, not listed
	run       func() tea.Cmd
}

var resourceCommands = map[resource.Kind]string{
	resource.Pods: "po", resource.Services: "svc", resource.Deployments: "deploy",
	resource.Nodes: "no", resource.Ingresses: "ing", resource.Definitions: "crd",
}

func (m *Model) commands() []command {
	cmds := []command{
		{key: "pf", name: "Port forward manager", run: func() tea.Cmd { return m.beginOperation(forwardManager, false) }},
		{key: "events", name: "Namespace events", run: func() tea.Cmd { return m.beginOperation(clusterEvents, false) }},
		{name: "Fleet overview", run: func() tea.Cmd { return m.dashboardKey("o") }},
		{key: "topology", aliases: []string{"topology-live"}, name: "Live Topology (connected clusters, read-only)", run: m.launchLiveTopology},
		{key: "vms", aliases: []string{"vm"}, name: "Virtual Machines (KubeVirt, connected clusters, read-only)", run: func() tea.Cmd { return m.launchVMs(true) }},
		{key: "vm-topology", name: "VM Topology (KubeVirt hosts and VMs, read-only)", run: func() tea.Cmd { return m.launchVMs(false) }},
		{key: "gpus", aliases: []string{"gpu"}, name: "GPUs (NVIDIA, HAMi; connected clusters, read-only)", run: func() tea.Cmd { return m.launchGPUs(true) }},
		{key: "gpu-topology", name: "GPU Topology (hosts, GPUs and their workloads, read-only)", run: func() tea.Cmd { return m.launchGPUs(false) }},
		{key: "diagnose", aliases: []string{"diag"}, name: "Diagnostics (evidence-based findings; optional AI explanation)", run: m.launchDiagnose},
		{key: "shell", name: "Operator shell — also ! from any view (local, outside the read-only boundary)", run: m.openShellConfirm},
		{key: "demo", aliases: []string{"topology-demo"}, name: "Topology Demo (simulation, no cluster needed)", run: m.enterTopology},
		{key: "config", name: "Fleet configuration", run: func() tea.Cmd {
			m.screen, m.back, m.scroll = configuration, dashboard, 0
			return nil
		}},
		{name: "Context explorer", run: func() tea.Cmd { return m.dashboardKey("c") }},
		{name: "Toggle fullscreen", run: func() tea.Cmd { return m.dashboardKey("f") }},
	}
	if !m.loading && m.activeID().Source != "" {
		cmds = append(cmds, command{name: "Open selected target", run: func() tea.Cmd { return m.dashboardKey("enter") }})
		if m.monitor.Session(m.activeID()) != nil {
			cmds = append(cmds, command{key: "ns", name: "Select namespace", run: m.openNamespacePicker})
		}
		for _, kind := range resource.Builtins() {
			cmds = append(cmds, command{key: resourceCommands[kind], name: "Browse " + string(kind), run: func() tea.Cmd {
				return m.openResource(resource.Collection{Kind: kind})
			}})
		}
	}
	if m.monitor.Session(m.activeID()) != nil {
		cmds = append(cmds,
			command{name: "Retry selected target", run: func() tea.Cmd { return m.dashboardKey("r") }},
			command{name: "Stop monitoring selected target", run: func() tea.Cmd {
				m.monitor.Remove(m.activeID())
				m.resetResource()
				return m.schedule()
			}},
		)
	}
	if collection, _, ok := m.selectedObject(); ok && m.monitor.Session(m.activeID()) != nil {
		cmds = append(cmds, command{key: "describe", name: "Describe selected resource", run: func() tea.Cmd { return m.beginOperation(describeObject, true) }},
			command{key: "events-resource", name: "Selected resource events", run: func() tea.Cmd { return m.beginOperation(clusterEvents, true) }})
		if collection.Kind == resource.Pods {
			cmds = append(cmds, command{key: "logs", name: "Selected Pod logs", run: func() tea.Cmd { return m.beginOperation(podLogs, true) }})
		}
		if collection.Kind == resource.Pods || collection.Kind == resource.Services {
			cmds = append(cmds, command{key: "forward", name: "Review port forward", run: func() tea.Cmd { return m.beginOperation(forwardSetup, true) }})
		}
	}
	if _, _, ok := m.boundInvestigation(); ok {
		cmds = append(cmds, command{key: "investigate", name: "Investigate selected workload", run: m.startInvestigation})
	}
	query := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(m.command.Value())), ":")
	var matches []command
	for _, c := range cmds {
		if query != "" && (query == c.key || slices.Contains(c.aliases, query)) {
			return []command{c}
		}
		if strings.Contains(strings.ToLower(c.name), query) || c.key != "" && strings.HasPrefix(c.key, query) {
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
	lines := []string{m.breadcrumb(), m.command.View(), ""}
	matches := m.commands()
	if len(matches) == 0 {
		return append(lines, "No matching commands.")
	}
	start, end := selectedRange(m.scroll, len(matches), max(1, m.panelHeight()-len(lines)))
	for i := start; i < end; i++ {
		c := matches[i]
		name := c.name
		if c.key != "" {
			name = cell(":"+c.key, 14) + name
		}
		if i == m.scroll {
			lines = append(lines, m.accent(" › "+name))
		} else {
			lines = append(lines, "   "+name)
		}
	}
	return lines
}
