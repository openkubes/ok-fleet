package tui

import (
	"context"
	"errors"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type screen uint8

const (
	dashboard screen = iota
	explorer
	review
	issues
	help
	palette
)

type Model struct {
	ctx            context.Context
	app            *app.App
	monitor        *app.Monitor
	now            func() time.Time
	brand          string
	catalog        *app.Catalog
	screen         screen
	back           screen
	filter         textinput.Model
	command        textinput.Model
	rows           []fleet.Entry
	selected       int
	scroll         int
	fleetRows      []fleet.Entry
	active         int
	sidebar        bool
	detail         bool
	full           bool
	reviewed       fleet.Entry
	notes          map[fleet.ID]string
	width          int
	height         int
	dark           bool
	loading        bool
	busy           bool
	failure        string
	cancel         context.CancelFunc
	sequence       uint64
	browser        *resourceView
	resourceSeq    uint64
	resourceCancel context.CancelFunc
	nearLimit      int64
}

func New(ctx context.Context, service *app.App, brand string) *Model {
	filter := textinput.New()
	filter.Prompt = "Filter /  "
	filter.Placeholder = "alias, context, or source"
	filter.CharLimit = 128
	filter.SetWidth(60)
	command := textinput.New()
	command.Prompt = "Command  "
	command.Placeholder = "Search navigation and session actions"
	command.CharLimit = 64
	return &Model{
		ctx: ctx, app: service, monitor: app.NewMonitor(), now: time.Now, brand: brand,
		filter: filter, command: command, dark: true, loading: true, sidebar: true,
		width: 100, height: 28, nearLimit: 90, notes: make(map[fleet.ID]string),
	}
}

type discovered struct {
	sequence uint64
	catalog  *app.Catalog
	err      error
}

type approved struct {
	sequence uint64
	entry    fleet.Entry
	session  *app.Session
	err      error
}

type tick struct{}

func (m *Model) SetNearLimit(value int64) { m.nearLimit = value }

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.discover(), clockTick(), tea.RequestBackgroundColor)
}

func clockTick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tick{} })
}

func (m *Model) discover() tea.Cmd {
	service, ctx, seq := m.app, m.ctx, m.sequence
	return func() tea.Msg {
		catalog, err := service.Discover(ctx)
		return discovered{sequence: seq, catalog: catalog, err: err}
	}
}

func (m *Model) Close() {
	m.stopApproval()
	m.monitor.Close()
	m.leaveResources()
}

func (m *Model) stopApproval() {
	m.sequence++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.busy = false
}

func (m *Model) activeID() fleet.ID {
	if len(m.fleetRows) == 0 {
		return fleet.ID{}
	}
	return m.fleetRows[m.active].ID
}

func (m *Model) selectID(id fleet.ID) {
	for i, entry := range m.fleetRows {
		if entry.ID == id {
			m.active = i
			return
		}
	}
}

func (m *Model) schedule() tea.Cmd {
	ctx := m.ctx
	jobs := m.monitor.Next(m.now(), m.activeID())
	cmds := make([]tea.Cmd, 0, len(jobs))
	for _, job := range jobs {
		cmds = append(cmds, func() tea.Msg { return job.Run(ctx) })
	}
	return tea.Batch(cmds...)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.filter.SetWidth(max(1, msg.Width-12))
		m.command.SetWidth(max(1, msg.Width-11))
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
	case discovered:
		if msg.sequence != m.sequence {
			return m, nil
		}
		m.loading = false
		if msg.err == nil {
			active := m.activeID()
			m.catalog = msg.catalog
			m.fleetRows = msg.catalog.Search("")
			m.active = 0
			m.selectID(active)
			m.updateRows()
		} else {
			m.failure = "Discovery could not complete."
		}
	case approved:
		return m, m.applyApproval(msg)
	case resourceReply:
		m.applyResource(msg)
	case app.PollResult:
		if m.monitor.Apply(msg, m.now()) && msg.Err != nil {
			m.notes[msg.Target()] = msg.Err.Error()
			if m.browser != nil && msg.Target() == m.activeID() {
				m.resetResource()
			}
		}
		return m, m.schedule()
	case tick:
		if b := m.browser; b != nil && !b.inside && !b.expire.IsZero() && !m.now().Before(b.expire) {
			m.rebuildTable()
		}
		return m, tea.Batch(clockTick(), m.schedule())
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.PasteMsg:
		return m, m.updateInput(tea.PasteMsg{Content: safe(msg.Content)})
	default:
		return m, m.updateInput(msg)
	}
	return m, nil
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if k == "ctrl+c" {
		return tea.Quit
	}
	if m.screen == explorer && m.filter.Focused() {
		switch k {
		case "esc":
			m.filter.SetValue("")
			m.filter.Blur()
			m.updateRows()
		case "enter":
			m.filter.Blur()
		default:
			return m.updateInput(msg)
		}
		return nil
	}
	if m.screen == palette {
		return m.paletteKey(msg)
	}
	if k == "q" {
		return tea.Quit
	}
	switch m.screen {
	case dashboard:
		if m.browser != nil {
			if command, matched := m.resourceKey(msg); matched {
				return command
			}
		}
		return m.dashboardKey(k)
	case explorer:
		return m.explore(k)
	}
	switch k {
	case "esc":
		if m.busy {
			m.stopApproval()
		}
		m.screen, m.scroll, m.failure = m.back, 0, ""
	case "up", "k":
		m.scroll = max(0, m.scroll-1)
	case "down", "j":
		m.scroll = min(m.scroll+1, max(0, len(m.panelLines())-m.panelHeight()))
	case "t":
		if m.screen == review {
			return m.approve()
		}
	case "r":
		if m.screen == review {
			m.monitor.Retry(m.reviewed.ID, m.now())
			return m.schedule()
		}
	}
	return nil
}

func (m *Model) dashboardKey(key string) tea.Cmd {
	switch key {
	case "tab":
		if !m.full {
			m.sidebar = !m.sidebar
		}
	case "up", "k", "down", "j":
		delta := 1
		if key == "up" || key == "k" {
			delta = -1
		}
		if m.detail && (!m.sidebar || m.full) {
			_, width := m.cols()
			m.scroll = min(max(0, m.scroll+delta), max(0, len(m.detailBody(width, m.now()))-m.panelHeight()+2))
		} else {
			prior := m.activeID()
			m.active = min(max(0, m.active+delta), max(0, len(m.fleetRows)-1))
			m.scroll = 0
			if m.browser != nil && prior != m.activeID() {
				m.setDefaultScope()
				return tea.Batch(m.loadResource(false), m.schedule())
			}
			return m.schedule()
		}
	case "enter":
		if m.loading || len(m.fleetRows) == 0 {
			return nil
		}
		e := m.fleetRows[m.active]
		if _, trusted := m.monitor.Status(e.ID); !trusted {
			m.openReview(e, dashboard)
		} else {
			m.detail, m.sidebar, m.scroll = true, false, 0
		}
	case "esc", "o":
		m.leaveResources()
		m.detail, m.scroll = false, 0
	case "f":
		m.full = !m.full
	case "x":
		return m.openResource(resource.Collection{Kind: resource.Pods})
	case "c", "/":
		m.screen = explorer
		if key == "/" {
			return m.filter.Focus()
		}
	case "r":
		m.monitor.Retry(m.activeID(), m.now())
		return m.schedule()
	case ":":
		m.screen, m.scroll = palette, 0
		m.command.SetValue("")
		return m.command.Focus()
	case "?":
		m.screen, m.back, m.scroll = help, dashboard, 0
	}
	return nil
}

func (m *Model) explore(key string) tea.Cmd {
	switch key {
	case "/":
		return m.filter.Focus()
	case "esc":
		m.screen = dashboard
	case "up", "k":
		m.selected = max(0, m.selected-1)
	case "down", "j":
		m.selected = min(m.selected+1, max(0, len(m.rows)-1))
	case "home":
		m.selected = 0
	case "end":
		m.selected = max(0, len(m.rows)-1)
	case "enter":
		if !m.loading && len(m.rows) > 0 {
			m.openReview(m.rows[m.selected], explorer)
		}
	case "i":
		if m.catalog != nil {
			m.screen, m.back, m.scroll = issues, explorer, 0
		}
	case "?":
		m.screen, m.back, m.scroll = help, explorer, 0
	case "r":
		if !m.loading {
			m.Close()
			m.notes = make(map[fleet.ID]string)
			m.loading, m.failure = true, ""
			return m.discover()
		}
	}
	return nil
}

func (m *Model) openReview(e fleet.Entry, from screen) {
	old := m.activeID()
	m.selectID(e.ID)
	if m.browser != nil && old != m.activeID() {
		m.setDefaultScope()
		m.resetResource()
	}
	m.reviewed, m.screen, m.back, m.scroll, m.failure = e, review, from, 0, ""
}

func (m *Model) updateInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch {
	case m.screen == explorer && m.filter.Focused():
		old := m.filter.Value()
		m.filter, cmd = m.filter.Update(msg)
		if m.filter.Value() != old {
			m.updateRows()
		}
	case m.screen == dashboard && m.browser != nil && m.browser.filter.Focused():
		before := m.browser.filter.Value()
		m.browser.filter, cmd = m.browser.filter.Update(msg)
		if m.browser.filter.Value() != before {
			m.browser.options.Text = m.browser.filter.Value()
			m.rebuildTable()
		}
	case m.screen == dashboard && m.browser != nil && m.browser.editNamespace:
		m.browser.namespaceInput, cmd = m.browser.namespaceInput.Update(msg)
	case m.screen == palette:
		old := m.command.Value()
		m.command, cmd = m.command.Update(msg)
		if m.command.Value() != old {
			m.scroll = 0
		}
	}
	return cmd
}

func (m *Model) updateRows() {
	if m.catalog == nil {
		return
	}
	var selected fleet.ID
	if len(m.rows) != 0 {
		selected = m.rows[m.selected].ID
	}
	m.rows = m.catalog.Search(m.filter.Value())
	m.selected = 0
	for i, entry := range m.rows {
		if entry.ID == selected {
			m.selected = i
			break
		}
	}
}

func (m *Model) approve() tea.Cmd {
	e := m.reviewed
	_, trusted := m.monitor.Status(e.ID)
	if m.loading || m.busy || trusted || e.Blocked != "" || m.notes[e.ID] != "" {
		return nil
	}
	if m.monitor.Count() >= app.FleetLimit {
		m.failure = "Monitoring limit reached. Stop a target from the command palette first."
		return nil
	}
	m.stopApproval()
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.busy, m.failure = true, ""
	catalog, seq := m.catalog, m.sequence
	return func() tea.Msg {
		session, err := catalog.Approve(ctx, e)
		if session != nil && ctx.Err() != nil {
			session.Close()
			session = nil
		}
		return approved{sequence: seq, entry: e, session: session, err: err}
	}
}

func (m *Model) applyApproval(msg approved) tea.Cmd {
	if msg.sequence != m.sequence {
		if msg.session != nil {
			msg.session.Close()
		}
		return nil
	}
	m.stopApproval()
	if msg.err != nil {
		if !errors.Is(msg.err, context.Canceled) {
			m.failure = msg.err.Error()
			if errors.Is(msg.err, fleet.ErrChanged) {
				m.notes[msg.entry.ID] = m.failure
			}
		}
		return nil
	}
	if !m.monitor.Enable(msg.entry, msg.session, m.now()) {
		msg.session.Close()
		return nil
	}
	if m.browser != nil && msg.entry.ID == m.activeID() {
		return tea.Batch(m.loadResource(false), m.schedule())
	}
	return m.schedule()
}
