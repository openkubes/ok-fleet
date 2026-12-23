package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openkubes/ok-fleet/internal/metrics"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/query"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type resourceView struct {
	collection                         resource.Collection
	scope                              resource.Scope
	inventory                          kube.Inventory
	details                            kube.Details
	selected, scroll, custom           int
	loading, inside                    bool
	message                            string
	table                              []query.Row
	options                            query.Options
	expire                             time.Time
	filter                             textinput.Model
	absolute                           bool
	nodeWorkloads                      bool
	hidden                             map[query.Column]bool
	menu                               tableMenu
	menuIndex, container, columnOffset int
}

type resourceReply struct {
	seq       uint64
	target    fleet.ID
	details   *kube.Details
	inventory kube.Inventory
	err       error
}

func (m *Model) leaveResources() {
	m.stopResource()
	m.browser = nil
}

func (m *Model) stopResource() {
	m.resourceSeq++
	if m.resourceCancel != nil {
		m.resourceCancel()
		m.resourceCancel = nil
	}
}

func (m *Model) resetResource() {
	m.stopResource()
	if m.browser != nil {
		m.browser.inventory = kube.Inventory{}
		m.browser.table = nil
		m.browser.expire = time.Time{}
		m.browser.details = kube.Details{}
		m.browser.selected, m.browser.scroll, m.browser.custom = 0, 0, 0
		m.browser.loading, m.browser.inside = false, false
		m.browser.message = ""
	}
}

func (m *Model) setDefaultScope() {
	if m.browser != nil && len(m.fleetRows) != 0 {
		m.browser.scope = m.selectedScope()
	}
}

func (m *Model) openResource(collection resource.Collection) tea.Cmd {
	return m.openResourceScope(collection, "")
}

func (m *Model) openResourceScope(collection resource.Collection, node string) tea.Cmd {
	if m.loading || len(m.fleetRows) == 0 {
		return nil
	}
	if m.browser == nil {
		filter := textinput.New()
		filter.Prompt, filter.Placeholder, filter.CharLimit = "Filter  ", "name, namespace, status", 128
		filter.SetWidth(26)
		m.styleSearch(&filter)
		m.browser = &resourceView{filter: filter, hidden: make(map[query.Column]bool),
			options: query.Options{Sort: query.Name, NearLimit: m.nearLimit}}
	}
	m.setDefaultScope()
	m.browser.scope.Node = node
	m.detail, m.sidebar = false, false
	if m.browser.collection != collection {
		m.browser.filter.SetValue("")
		m.browser.filter.Blur()
		m.browser.options.Text = ""
		m.browser.options.Sort, m.browser.options.Descending, m.browser.options.Quick = query.Name, false, query.None
		m.browser.hidden = make(map[query.Column]bool)
		m.browser.columnOffset = 0
		m.browser.menu = noMenu
	}
	m.browser.collection = collection
	return m.loadResource(false)
}

func (m *Model) loadResource(keep bool) tea.Cmd {
	if m.browser == nil {
		return nil
	}
	if !keep {
		m.resetResource()
	}
	b := m.browser
	id := m.activeID()
	s := m.monitor.Session(id)
	if s == nil {
		m.resetResource()
		return nil
	}
	m.stopResource()
	ctx, cancel := context.WithCancel(m.ctx)
	m.resourceCancel = cancel
	b.loading, b.message = true, ""
	if b.inside && b.table[b.selected].UID == "" {
		b.inside = false
	}
	seq, collection, scope := m.resourceSeq, b.collection, b.scope
	if b.inside {
		key := b.table[b.selected].Key
		return func() tea.Msg {
			d, err := s.ObjectWithMetrics(ctx, collection, key)
			return resourceReply{seq: seq, target: id, details: &d, err: err}
		}
	}
	return func() tea.Msg {
		inventory, err := s.InventoryWithMetrics(ctx, collection, scope)
		return resourceReply{seq: seq, target: id, inventory: inventory, err: err}
	}
}

func (m *Model) applyResource(r resourceReply) {
	if m.browser == nil || r.seq != m.resourceSeq || r.target != m.activeID() {
		return
	}
	b := m.browser
	b.loading = false
	if m.resourceCancel != nil {
		m.resourceCancel()
		m.resourceCancel = nil
	}
	if r.err != nil {
		m.resetResource()
		b.message = r.err.Error()
		return
	}
	if r.details != nil {
		b.details = *r.details
		b.container = min(b.container, max(0, len(b.details.Object.Containers)-1))
		return
	}
	b.inventory = r.inventory
	m.rebuildTable()

}

func (m *Model) resourceKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	b := m.browser
	k := msg.String()
	if command, handled := m.tableKey(msg); handled {
		return command, true
	}
	if !m.sidebarFocused() {
		switch k {
		case "l":
			return m.beginOperation(podLogs, true), true
		case "d":
			return m.beginOperation(describeObject, true), true
		case "e":
			return m.beginOperation(clusterEvents, true), true
		case "F":
			return m.beginOperation(forwardSetup, true), true
		}
	}
	switch k {
	case "[", "]":
		delta := 1
		if k == "[" {
			delta = -1
		}
		if b.inside && len(b.details.Object.Containers) > 0 {
			b.container = min(max(0, b.container+delta), len(b.details.Object.Containers)-1)
			_, width := m.cols()
			for i, line := range m.objectLines(width) {
				if strings.Contains(ansi.Strip(line), "CONTAINER  ·") {
					b.scroll = i
					break
				}
			}
			return nil, true
		}
		if b.inside && len(b.details.Object.Customs) > 0 {
			b.custom = min(max(0, b.custom+delta), len(b.details.Object.Customs)-1)
			return nil, true
		}
		if b.inside {
			return nil, true
		}
		kinds := resource.Builtins()
		i := slices.Index(kinds, b.collection.Kind)
		if i < 0 {
			i = len(kinds) - 1
		}
		return m.openResource(resource.Collection{Kind: kinds[(i+delta+len(kinds))%len(kinds)]}), true
	case "esc":
		if b.inside {
			m.stopResource()
			b.inside, b.loading = false, false
			b.scroll = 0
			m.rebuildTable()
		} else if b.scope.Node != "" {
			return m.openResource(resource.Collection{Kind: resource.Nodes}), true
		} else if b.collection.Kind == resource.Custom {
			return m.openResource(resource.Collection{Kind: resource.Definitions}), true
		} else {
			m.leaveResources()
		}
		return nil, true
	case "r":
		return m.loadResource(true), true
	case "up", "k", "down", "j":
		if m.sidebarFocused() {
			return nil, false
		}
		delta := 1
		if k == "up" || k == "k" {
			delta = -1
		}
		if b.inside {
			_, width := m.cols()
			b.scroll = min(max(0, b.scroll+delta), max(0, len(m.objectLines(width))-m.panelHeight()+2))
		} else {
			b.selected = min(max(0, b.selected+delta), max(0, len(b.table)-1))
		}
		return nil, true
	case "enter":
		if (m.sidebarFocused()) || m.monitor.Session(m.activeID()) == nil {
			return nil, false
		}
		if !b.inside && !b.loading && len(b.table) != 0 {
			row := b.table[b.selected]
			b.inside, b.scroll, b.custom, b.container, b.details = true, 0, 0, 0, kube.Details{}
			if row.UID == "" && len(row.Customs) > 0 {
				b.details = kube.Details{State: kube.Responded, Object: row.Object}
				return nil, true
			}
			return m.loadResource(true), true
		}
		return nil, true
	case "p":
		if b.inside && b.collection.Kind == resource.Nodes && b.details.State == kube.Responded && !b.loading {
			return m.openResourceScope(resource.Collection{Kind: resource.Pods}, b.details.Object.Name), true
		}
	case "v":
		custom := b.details.Object.Customs
		if b.inside && b.custom < len(custom) && custom[b.custom].Allowed {
			return m.openResource(resource.Collection{Kind: resource.Custom, Custom: custom[b.custom]}), true
		}
		return nil, true
	}
	return nil, false
}

func (m *Model) resourceScopeLabel() string {
	b := m.browser
	d, _ := b.collection.Definition()
	if !d.Namespaced {
		return "cluster-wide"
	}
	if b.inside && len(b.table) > 0 {
		return "ns " + b.table[b.selected].Namespace
	}
	return scopeLabel(b.scope)
}

func scopeLabel(scope resource.Scope) string {
	if scope.Namespace != "" {
		return "ns " + scope.Namespace
	}
	return "all namespaces"
}

func (m *Model) resourceLines(width, height int) []string {
	b := m.browser
	if b.inside {
		lines := m.objectLines(width)
		start := min(b.scroll, max(0, len(lines)-height))
		return lines[start:min(len(lines), start+height)]
	}
	out := []string{m.focusTitle(strings.ToUpper(safe(b.collection.Label())))}
	if b.scope.Node != "" {
		out = append(out, "Scheduled on  "+safe(b.scope.Node))
	}
	if b.message != "" {
		out = append(out, safe(b.message))
	}
	if len(m.fleetRows) == 0 {
		return append(out, "", "No target selected.")
	}
	if m.monitor.Session(m.activeID()) == nil {
		return append(out, "", m.unmonitoredStatus(m.fleetRows[m.active])+" · Enter opens target health.")
	}
	if b.loading {
		out = append(out, "Loading resource list…")
	}
	state := b.inventory.State
	if state != kube.Responded && state != "" {
		out = append(out, string(state))
	}
	if b.inventory.Truncated {
		out = append(out, "Partial list · page limit reached")
	}
	if state == kube.Responded && len(b.inventory.Objects) == 0 && !b.loading {
		return append(out, "", "Empty · no objects in this scope")
	}
	if len(b.inventory.Objects) == 0 {
		return out
	}
	if state != kube.Responded {
		out = append(out, "Partial · previously read objects")
	}
	if b.menu != noMenu {
		return append(out, m.tableMenuLines(max(1, height-len(out)))...)
	}
	out = append(out, m.tableSummary(width)...)
	if len(b.table) == 0 {
		return append(out, "No objects match the active filters.")
	}
	return append(out, m.tableLines(width, max(1, height-len(out)))...)

}

func (m *Model) objectLines(width int) []string {
	b := m.browser
	if len(b.table) == 0 {
		return []string{"No selected object"}
	}
	out := []string{m.focusTitle("DETAILS  ·  " + safe(b.table[b.selected].Name))}
	switch {
	case b.loading:
		out = append(out, "Loading resource details…")
	case b.details.State != kube.Responded:
		out = append(out, string(b.details.State))
	default:
		o := b.details.Object
		out = append(out, m.section("Identity"))
		d, _ := b.collection.Definition()
		if d.Namespaced {
			out = append(out, "Namespace  "+safe(o.Namespace))
		}
		if !o.Created.IsZero() {
			out = append(out, "Created    "+o.Created.UTC().Format(time.RFC3339)+"  ·  "+age(m.now(), o.Created)+" ago")
		}
		if o.Status != "" {
			out = append(out, "Status     "+m.conditionStyle(o.Condition, safe(o.Status)))
		}
		if n := o.NodeInfo; n != nil {
			out = append(out, "Roles      "+safe(fieldValue(n.Roles)), "Kubelet    "+safe(fieldValue(n.Version)))
		}
		out = append(out, m.metricDetails(width)...)
		if o.NodeInfo != nil {
			out = append(out, m.nodeCapacity(o)...)
		}
		if len(o.Checks) > 0 || b.collection.Kind == resource.Services {
			out = append(out, m.section("Health and conditions"))
			for _, c := range o.Checks {
				line := safe(c.Type) + "  " + safe(c.Status)
				if c.Reason != "" {
					line += "  ·  " + safe(c.Reason)
				}
				out = append(out, line)
			}
			if b.collection.Kind == resource.Services {
				line := "Ready endpoints  " + endpointsText(o.Endpoints)
				if o.Endpoints.State != "" && !o.Endpoints.Available {
					line += "  ·  " + safe(o.Endpoints.State)
				}
				out = append(out, line)
			}
		}
		if len(o.Fields) > 0 {
			out = append(out, m.section("Resource information"))
			for _, f := range o.Fields {
				if f.Value != "" {
					out = append(out, safe(f.Label)+"  "+safe(f.Value))
				}
			}
		}
		if len(o.Containers) > 0 {
			out = append(out, m.section("Containers"))
			for _, c := range o.Containers {
				out = append(out, fmt.Sprintf("%s · %s · %s · ready %t · restarts %d", safe(c.Name), safe(c.Role), safe(c.State), c.Ready, c.Restarts))
			}
		}
		for i, custom := range o.Customs {
			access := "blocked by resource allowlist"
			if custom.Allowed {
				access = "metadata only"
			}
			marker := "  "
			if i == b.custom {
				marker = "› "
			}
			out = append(out, marker+safe(custom.Key.String())+"  ·  "+access)
		}
	}
	return strings.Split(ansi.Hardwrap(strings.Join(out, "\n"), max(1, width), true), "\n")
}

func (m *Model) nodeCapacity(o resource.Object) []string {
	n := o.NodeInfo
	w := n.Workloads
	out := []string{m.section("Requests, limits and capacity"),
		"CPU  " + metrics.Quantity(n.Capacity.CPU, metrics.Unset).Cores() + " cores capacity  ·  " +
			metrics.Quantity(o.Allocatable.CPU, metrics.Unset).Cores() + " allocatable",
		"MEM  " + metrics.Quantity(n.Capacity.Memory, metrics.Unset).GiB() + " capacity  ·  " +
			metrics.Quantity(o.Allocatable.Memory, metrics.Unset).GiB() + " allocatable"}
	if w.Available || w.Partial {
		out = append(out, fmt.Sprintf("Scheduled pods  %d / %s allocatable%s", w.Pods, fieldValue(n.AllocatablePods), incompleteMark(w.ReadCoverage)),
			"CPU requests "+workloadCell(w, query.NodeCPUReq)+" cores  ·  limits "+workloadCell(w, query.NodeCPULim)+" cores",
			"MEM requests "+workloadCell(w, query.NodeMemReq)+"  ·  limits "+workloadCell(w, query.NodeMemLim))
	} else {
		out = append(out, "Scheduled pods and budgets  N/A  ·  "+safe(w.State),
			"Allocatable pods  "+fieldValue(n.AllocatablePods))
	}
	if n.PodCapacity != "" {
		out = append(out, "Pod capacity  "+safe(n.PodCapacity))
	}
	if w.Partial {
		out = append(out, "* Incomplete workload inventory")
	}
	if len(n.Extended) != 0 {
		out = append(out, m.section("Extended resources"))
		for _, e := range n.Extended {
			out = append(out, safe(e.Name)+"  "+fieldValue(e.Allocatable)+" allocatable  ·  "+fieldValue(e.Capacity)+" capacity")
		}
	}
	return out
}

func (m *Model) resourceActions() []string {
	b := m.browser
	var actions []string
	if _, _, ok := m.boundInvestigation(); ok {
		actions = append(actions, ":investigate")
	}
	if m.selectedNamespaceForPods() != "" {
		actions = append(actions, "x Pods in namespace")
	}
	if b.inside {
		o := b.details.Object
		switch {
		case b.loading:
		case len(o.Containers) != 0:
			actions = append(actions, "[ ] Container")
		case len(o.Customs) != 0:
			actions = append(actions, "[ ] Version")
			if b.custom < len(o.Customs) && o.Customs[b.custom].Allowed {
				actions = append(actions, "v Browse instances")
			}
		case b.collection.Kind == resource.Nodes && b.details.State == kube.Responded:
			actions = append(actions, "p Pods on node")
		}
		return append(actions, "↑ ↓ Scroll", "r Refresh")
	}
	actions = append(actions, "Enter Details", "/ Filter", "s Sort")
	if len(m.quickChoices()) != 0 {
		actions = append(actions, "p Quick")
	}
	switch b.collection.Kind {
	case resource.Pods:
		actions = append(actions, "m Metrics preset")
	case resource.Nodes:
		actions = append(actions, "m Workload preset")
	}
	return append(actions, "w Columns", "← → Scroll columns", "[ ] Resources")
}

func (m *Model) resourceFooter() string {
	b := m.browser
	if m.monitor.Session(m.activeID()) == nil {
		return "Enter Target   c Contexts   : Go   ? Help   Esc Back"
	}
	if b.filter.Focused() {
		return "Enter Apply filter   Esc Clear"
	}
	switch b.menu {
	case sortMenu:
		return "↑ ↓ Select   Enter Apply   d Direction   Esc Back"
	case quickMenu:
		return "↑ ↓ Select   Enter Apply   Esc Back"
	case columnsMenu:
		return "↑ ↓ Select   Enter Toggle   Esc Back"
	}
	if b.inside {
		return strings.Join(append(m.resourceActions(), "f Full", "? Help", "Esc Back"), "   ")
	}
	return strings.Join(append([]string{"Tab Focus", "n NS", ": Go", "? Help", "f Full"}, m.resourceActions()...), "   ")
}
