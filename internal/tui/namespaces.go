package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

type namespacePicker struct {
	target    fleet.ID
	input     textinput.Model
	cancel    context.CancelFunc
	inventory kube.Inventory
	names     []string
	selected  int
	loading   bool
	failed    bool
}

type namespacesLoaded struct {
	picker    *namespacePicker
	inventory kube.Inventory
	err       error
}

type namespaceChoice struct {
	name, label string
}

func (m *Model) openNamespacePicker() tea.Cmd {
	session := m.monitor.Session(m.activeID())
	if session == nil {
		return nil
	}
	m.closeNamespacePicker()
	input := textinput.New()
	m.styleSearch(&input)
	input.Prompt, input.Placeholder, input.CharLimit = "Find  ", "namespace name", 63
	input.SetWidth(max(1, m.width-8))
	ctx, cancel := context.WithCancel(m.ctx)
	p := &namespacePicker{target: m.activeID(), input: input, cancel: cancel, loading: true}
	m.namespacePicker, m.screen = p, namespaces
	load := func() tea.Msg {
		inventory, err := session.Inventory(ctx, resource.Collection{Kind: resource.Namespaces}, resource.Scope{})
		return namespacesLoaded{picker: p, inventory: inventory, err: err}
	}
	return tea.Batch(p.input.Focus(), load)
}

func (m *Model) closeNamespacePicker() {
	if p := m.namespacePicker; p != nil {
		p.cancel()
		m.namespacePicker = nil
	}
}

func (m *Model) applyNamespaces(msg namespacesLoaded) {
	p := m.namespacePicker
	if p == nil || p != msg.picker || p.target != m.activeID() {
		return
	}
	p.cancel()
	p.inventory, p.loading, p.failed = msg.inventory, false, msg.err != nil
	for _, v := range msg.inventory.Objects {
		if len(validation.IsDNS1123Label(v.Name)) == 0 {
			p.names = append(p.names, v.Name)
		}
	}
	slices.Sort(p.names)
	p.names = slices.Compact(p.names)
	if p.input.Value() == "" {
		for i, option := range p.choices() {
			if option.name == m.selectedScope().Namespace {
				p.selected = i
				break
			}
		}
	}
}

func (p *namespacePicker) choices() []namespaceChoice {
	filter := strings.ToLower(strings.TrimSpace(p.input.Value()))
	var choices []namespaceChoice
	if strings.Contains("all namespaces", filter) {
		choices = append(choices, namespaceChoice{label: "All Namespaces"})
	}
	for _, ns := range p.names {
		if strings.Contains(ns, filter) {
			choices = append(choices, namespaceChoice{name: ns, label: ns})
		}
	}
	if len(choices) == 0 && !p.loading && (p.failed || p.inventory.State != kube.Responded || p.inventory.Truncated) &&
		filter != "" && len(validation.IsDNS1123Label(filter)) == 0 {
		choices = append(choices, namespaceChoice{name: filter, label: "Use namespace " + filter})
	}
	return choices
}

func (m *Model) namespaceKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.namespacePicker
	switch msg.String() {
	case "esc":
		m.closeNamespacePicker()
		m.screen = dashboard
	case "up":
		p.selected = max(0, p.selected-1)
	case "down":
		p.selected = min(p.selected+1, max(0, len(p.choices())-1))
	case "enter":
		choices := p.choices()
		if len(choices) == 0 {
			return nil
		}
		ns := choices[min(p.selected, len(choices)-1)].name
		m.namespaceByTarget[m.activeID()] = ns
		m.closeNamespacePicker()
		m.screen = dashboard
		if b := m.browser; b != nil {
			if d, ok := b.collection.Definition(); ok && d.Namespaced {
				node := b.scope.Node
				m.setDefaultScope()
				b.scope.Node = node
				return m.loadResource(false)
			}
		}
		return m.openResource(resource.Collection{Kind: resource.Pods})
	default:
		return m.updateNamespaceInput(msg)
	}
	return nil
}

func (m *Model) updateNamespaceInput(msg tea.Msg) tea.Cmd {
	p := m.namespacePicker
	old := p.input.Value()
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	if p.input.Value() != old {
		p.selected = 0
	}
	return cmd
}

func (m *Model) selectedNamespaceForPods() string {
	collection, key, ok := m.selectedObject()
	if !ok || collection.Kind != resource.Namespaces || m.sidebarFocused() ||
		len(validation.IsDNS1123Label(key.Name)) != 0 {
		return ""
	}
	return key.Name
}

func (m *Model) selectedScope() resource.Scope {
	if ns, ok := m.namespaceByTarget[m.activeID()]; ok {
		return resource.Scope{Namespace: ns}
	}
	if len(m.fleetRows) == 0 {
		return resource.Scope{}
	}
	return resource.Scope{Namespace: m.fleetRows[m.active].Namespace}
}

func (m *Model) namespaceLines() []string {
	p := m.namespacePicker
	selected := m.selectedScope().Namespace
	active := selected
	if active == "" {
		active = "All Namespaces"
	}
	out := []string{m.breadcrumb(), p.input.View(), fmt.Sprintf("%d discovered  ·  Active  %s", len(p.names), safe(active))}
	switch {
	case p.loading:
		out = append(out, "Loading namespaces…")
	case p.failed:
		out = append(out, "Namespace list could not be loaded. Enter a known namespace to try it.")
	case p.inventory.State != kube.Responded:
		out = append(out, "Namespace list · "+string(p.inventory.State), "Enter a known namespace to try it.")
	case p.inventory.Truncated:
		out = append(out, "Partial namespace list · you can enter a known namespace.")
	}
	choices := p.choices()
	if len(choices) == 0 && !p.loading {
		return append(out, "No matching namespaces.")
	}
	start, end := selectedRange(p.selected, len(choices), max(1, m.panelHeight()-len(out)))
	for i := start; i < end; i++ {
		name := safe(choices[i].label)
		if choices[i].name == selected {
			name += "  ✓ active"
		}
		if i == p.selected {
			out = append(out, m.accent(" › "+name))
		} else {
			out = append(out, "   "+name)
		}
	}
	return out
}
