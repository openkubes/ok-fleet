package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/query"
	"github.com/openkubes/ok-fleet/internal/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

type resourceView struct {
	collection                         resource.Collection
	scope                              resource.Scope
	inventory                          kube.Inventory
	details                            kube.Details
	selected, scroll, custom           int
	loading, inside, editNamespace     bool
	namespaceInput                     textinput.Model
	message                            string
	table                              []query.Row
	options                            query.Options
	expire                             time.Time
	filter                             textinput.Model
	absolute                           bool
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
		m.browser.scope.Namespace = m.fleetRows[m.active].Namespace
	}
}

func (m *Model) openResource(collection resource.Collection) tea.Cmd {
	if m.loading || len(m.fleetRows) == 0 {
		return nil
	}
	if m.browser == nil {
		input := textinput.New()
		input.Prompt, input.CharLimit = "Namespace  ", 63
		filter := textinput.New()
		filter.Prompt, filter.Placeholder, filter.CharLimit = "Filter  ", "name, namespace, status", 128
		filter.SetWidth(26)
		m.browser = &resourceView{namespaceInput: input, filter: filter, hidden: make(map[query.Column]bool),
			options: query.Options{Sort: query.Name, NearLimit: m.nearLimit}}
		m.setDefaultScope()
	}
	m.detail, m.sidebar = false, false
	if m.browser.collection.Kind != collection.Kind {
		m.browser.options.Sort, m.browser.options.Descending, m.browser.options.Quick = query.Name, false, query.None
		m.browser.hidden = make(map[query.Column]bool)
		m.browser.columnOffset = 0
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
	if b.editNamespace {
		switch k {
		case "esc":
			b.editNamespace = false
			b.namespaceInput.Blur()
		case "enter":
			ns := strings.TrimSpace(b.namespaceInput.Value())
			if ns != "" && len(validation.IsDNS1123Label(ns)) != 0 {
				b.message = "Enter a Kubernetes namespace name or leave it blank for all."
				return nil, true
			}
			b.editNamespace = false
			b.namespaceInput.Blur()
			b.scope.Namespace = ns
			return m.loadResource(false), true
		default:
			return m.updateInput(msg), true
		}
		return nil, true
	}
	switch k {
	case "n":
		d, _ := b.collection.Definition()
		if d.Namespaced {
			b.editNamespace = true
			b.namespaceInput.SetValue(b.scope.Namespace)
			b.namespaceInput.SetWidth(max(1, m.width-32))
			return b.namespaceInput.Focus(), true
		}
		return nil, true
	case "[", "]":
		delta := 1
		if k == "[" {
			delta = -1
		}
		if b.inside && len(b.details.Object.Containers) > 0 {
			b.container = min(max(0, b.container+delta), len(b.details.Object.Containers)-1)
			b.scroll = 0
			return nil, true
		}
		if b.inside && len(b.details.Object.Customs) > 0 {
			b.custom = min(max(0, b.custom+delta), len(b.details.Object.Customs)-1)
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
		} else if b.collection.Kind == resource.Custom {
			return m.openResource(resource.Collection{Kind: resource.Definitions}), true
		} else {
			m.leaveResources()
		}
		return nil, true
	case "r":
		return m.loadResource(true), true
	case "up", "k", "down", "j":
		if m.sidebar && !m.full {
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
		if (m.sidebar && !m.full) || m.monitor.Session(m.activeID()) == nil {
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
	if b.scope.Namespace != "" {
		return "ns " + b.scope.Namespace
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
	out := []string{m.accent(strings.ToUpper(safe(b.collection.Label()))), "Scope  " + safe(m.resourceScopeLabel())}
	if b.editNamespace {
		out = append(out, b.namespaceInput.View(), "Blank selects all namespaces.")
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
	out := []string{m.accent("DETAILS  ·  " + safe(b.table[b.selected].Name)), ""}
	switch {
	case b.loading:
		out = append(out, "Loading resource details…")
	case b.details.State != kube.Responded:
		out = append(out, string(b.details.State))
	default:
		o := b.details.Object
		out = append(out, "Namespace  "+safe(o.Namespace), "Status     "+safe(o.Status))
		if !o.Created.IsZero() {
			out = append(out, "Age        "+age(m.now(), o.Created))
		}
		for _, f := range o.Fields {
			out = append(out, safe(f.Label)+"  "+safe(f.Value))
		}
		out = append(out, m.metricDetails(width)...)
		if len(o.Containers) > 0 {
			out = append(out, "", "CONTAINERS")
		}
		for _, c := range o.Containers {
			out = append(out, fmt.Sprintf("%s · %s · %s · ready %t · restarts %d", safe(c.Name), c.Role, c.State, c.Ready, c.Restarts))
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

func (m *Model) resourceFooter() string {
	b := m.browser
	if b.filter.Focused() {
		return "Enter Apply filter   Esc Clear"
	}
	if b.menu != noMenu {
		return "↑ ↓ Select   Enter Apply   d Direction   Esc Back"
	}
	if b.editNamespace {
		return "Enter Apply scope   Esc Cancel"
	}
	if b.inside {
		if len(b.details.Object.Customs) > 0 {
			return "[ ] Version   v Browse instances   r Retry   Esc Back"
		}
		return "[ ] Container   ↑ ↓ Scroll   r Retry   Esc Back"
	}
	return "Enter Details   / Filter   s Sort   p Quick   m Metrics   w Columns   ← → Scroll"
}
