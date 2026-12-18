package tui

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type operationKind uint8

const (
	podLogs operationKind = iota
	clusterEvents
	describeObject
	forwardSetup
	forwardManager
)

type operation struct {
	kind                              operationKind
	session                           *app.Session
	ctx                               context.Context
	cancel                            context.CancelFunc
	cluster, namespace, homeNamespace string
	collection                        resource.Collection
	key                               resource.Key
	object                            kube.Details
	events                            kube.Events
	choices                           kube.ForwardOptions
	busy, objectBusy                  bool
	message, eventError, objectError  string
	filter, local, remote             textinput.Model
	index, offset, sort               int
	warnings, confirming              bool
	log                               *logRun
	lines                             []string
	paused                            bool
	logOptions                        kube.LogOptions
}

func (m *Model) selectedObject() (resource.Collection, resource.Key, bool) {
	b := m.browser
	if b == nil || b.loading || len(b.table) == 0 || b.selected >= len(b.table) {
		return resource.Collection{}, resource.Key{}, false
	}
	key := b.table[b.selected].Key
	return b.collection, key, key.UID != ""
}

func (m *Model) beginOperation(kind operationKind, resourceSpecific bool) tea.Cmd {
	collection, key, found := m.selectedObject()
	if resourceSpecific && !found {
		return nil
	}
	if kind == podLogs && collection.Kind != resource.Pods ||
		kind == forwardSetup && collection.Kind != resource.Pods && collection.Kind != resource.Services {
		return nil
	}
	s := m.monitor.Session(m.activeID())
	if s == nil && kind != forwardManager {
		return nil
	}
	m.closeOperation()
	ctx, cancel := context.WithCancel(m.ctx)
	o := &operation{kind: kind, session: s, ctx: ctx, cancel: cancel,
		collection: collection, key: key, homeNamespace: m.selectedScope().Namespace}
	o.namespace = o.homeNamespace
	if len(m.fleetRows) != 0 {
		o.cluster = m.targetName(m.fleetRows[m.active])
	}
	if resourceSpecific {
		o.namespace = key.Namespace
	} else {
		o.key = resource.Key{}
	}
	o.filter = textinput.New()
	o.filter.Prompt, o.filter.CharLimit = "Filter  ", 128
	o.filter.SetWidth(30)
	m.styleSearch(&o.filter)
	m.operation, m.screen = o, operationScreen
	switch kind {
	case podLogs:
		o.logOptions = kube.LogOptions{Tail: m.logTail, Follow: true, Timestamps: true}
		o.index = m.browser.container
		return o.loadObject()
	case clusterEvents:
		return o.loadEvents()
	case describeObject:
		return tea.Batch(o.loadObject(), o.loadEvents())
	case forwardSetup:
		return m.openForwardForm()
	}
	return nil
}

func (m *Model) closeOperation() {
	if o := m.operation; o != nil {
		o.cancel()
		m.operation = nil
	}
	if m.screen == operationScreen {
		m.screen = dashboard
	}
}

type objectObservation struct {
	owner  *operation
	object kube.Details
	err    error
}

func (o *operation) loadObject() tea.Cmd {
	if o.objectBusy {
		return nil
	}
	o.objectBusy, o.objectError = true, ""
	return func() tea.Msg {
		detail, err := o.session.Object(o.ctx, o.collection, o.key)
		return objectObservation{o, detail, err}
	}
}

func (m *Model) observeObject(r objectObservation) {
	o := m.operation
	if o != r.owner {
		return
	}
	o.objectBusy, o.object = false, r.object
	if r.err != nil {
		o.objectError = r.err.Error()
	}
	o.index = min(o.index, max(0, len(o.object.Object.Containers)-1))
}

type eventObservation struct {
	owner  *operation
	events kube.Events
	err    error
}

func (o *operation) loadEvents() tea.Cmd {
	if o.busy {
		return nil
	}
	o.busy = true
	ns, uid := o.namespace, o.key.UID
	return func() tea.Msg {
		events, err := o.session.Events(o.ctx, ns, uid)
		return eventObservation{o, events, err}
	}
}

func (m *Model) observeEvents(r eventObservation) {
	o := m.operation
	if o != r.owner {
		return
	}
	o.busy, o.events, o.eventError = false, r.events, ""
	if r.err != nil {
		o.eventError = r.err.Error()
	}
}

func (m *Model) operationKey(msg tea.KeyPressMsg) tea.Cmd {
	o := m.operation
	k := msg.String()
	if o.filter.Focused() {
		switch k {
		case "esc":
			o.filter.SetValue("")
			o.filter.Blur()
		case "enter":
			o.filter.Blur()
		default:
			return m.updateOperationInput(msg)
		}
		return nil
	}
	if o.kind == forwardSetup && (o.local.Focused() || o.remote.Focused()) && k != "esc" {
		return m.forwardKey(msg)
	}
	switch k {
	case "esc":
		m.closeOperation()
		return nil
	case "q":
		return tea.Quit
	case "/", "ctrl+f":
		if o.kind == podLogs || o.kind == clusterEvents {
			return o.filter.Focus()
		}
	}
	switch o.kind {
	case podLogs:
		return m.logKey(k)
	case forwardSetup:
		return m.forwardKey(msg)
	case forwardManager:
		m.forwardManagerKey(k)
		return nil
	case describeObject:
		switch k {
		case "r":
			return tea.Batch(o.loadObject(), o.loadEvents())
		case "l":
			if o.collection.Kind == resource.Pods {
				return m.beginOperation(podLogs, true)
			}
		}
	case clusterEvents:
		switch k {
		case "a":
			if o.key.UID == "" && !o.busy {
				if o.namespace == "" {
					o.namespace = o.homeNamespace
				} else {
					o.namespace = ""
				}
				o.events, o.offset = kube.Events{}, 0
				return o.loadEvents()
			}
		case "w":
			o.warnings, o.offset = !o.warnings, 0
		case "s":
			o.sort, o.offset = (o.sort+1)%3, 0
		case "r":
			return o.loadEvents()
		}
	}
	switch k {
	case "up", "k":
		o.offset = max(0, o.offset-1)
	case "down", "j":
		o.offset++
	case "pgup":
		o.offset = max(0, o.offset-m.panelHeight()+3)
	case "pgdown":
		o.offset += max(1, m.panelHeight()-3)
	case "home":
		o.offset = 0
	}
	return nil
}

func (m *Model) updateOperationInput(msg tea.Msg) tea.Cmd {
	o := m.operation
	var cmd tea.Cmd
	switch {
	case o.filter.Focused():
		before := o.filter.Value()
		o.filter, cmd = o.filter.Update(msg)
		if o.filter.Value() != before {
			o.offset = 0
		}
	case o.kind == forwardSetup && o.local.Focused():
		o.local, cmd = o.local.Update(msg)
	case o.kind == forwardSetup && o.remote.Focused():
		o.remote, cmd = o.remote.Update(msg)
	}
	return cmd
}

func (m *Model) operationLines() []string {
	o := m.operation
	var scope string
	if o.kind != forwardManager {
		location := scopeLabel(resource.Scope{Namespace: o.namespace})
		if d, ok := o.collection.Definition(); ok && o.key.UID != "" && !d.Namespaced {
			location = "cluster-wide"
		}
		scope = "Target  " + safe(o.cluster) + " · " + location
		if o.key.UID != "" {
			scope += " · " + safe(o.collection.Label()) + "/" + safe(o.key.Name)
		}
	}
	switch o.kind {
	case podLogs:
		return m.logLines(scope)
	case clusterEvents:
		head := []string{scope}
		if o.key.UID != "" {
			head = append(head, "Resource UID  "+safe(o.key.UID))
		}
		if o.filter.Focused() || o.filter.Value() != "" {
			head = append(head, o.filter.View())
		}
		sort := [...]string{"latest first", "reason A–Z", "count high–low"}
		head = append(head, "Sort  "+sort[o.sort]+fmt.Sprintf("  ·  warnings only %t", o.warnings))
		return m.operationWindow(head, m.eventLines(o), o.offset)
	case describeObject:
		return m.operationWindow([]string{scope}, m.describeLines(o), o.offset)
	case forwardSetup:
		return m.forwardLines(scope)
	default:
		return m.forwardManagerLines()
	}
}

func (m *Model) operationWindow(head, body []string, offset int) []string {
	count := max(1, m.panelHeight()-len(head))
	start := min(offset, max(0, len(body)-count))
	return append(head, body[start:min(len(body), start+count)]...)
}

func (m *Model) operationTitle() string {
	return [...]string{"Pod logs", "Kubernetes events", "Describe resource", "Review port forward", "Port forward manager"}[m.operation.kind]
}

func (m *Model) operationFooter() string {
	return [...]string{
		"[ ] Container  Enter Start  v Previous  f Follow  t Timestamps  p Pause  / Filter  ↑ ↓ Scroll  Esc Back",
		"/ Filter  w Warnings  s Sort  a Scope  r Refresh  ↑ ↓ Scroll  Esc Back",
		"↑ ↓ Scroll  l Pod logs  r Refresh  Esc Back",
		"↑ ↓ Target  Tab Edit ports  Enter Review / Start  Esc Back",
		"↑ ↓ Select  x Stop selected  X Stop all  Esc Back",
	}[m.operation.kind]
}

func matchesText(needle string, fields ...string) bool {
	return strings.Contains(strings.ToLower(strings.Join(fields, " ")), needle)
}
