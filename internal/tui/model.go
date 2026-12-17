package tui

import (
	"context"
	"errors"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
)

type screen uint8

const (
	explorer screen = iota
	review
	issues
	help
)

type Model struct {
	ctx      context.Context
	app      *app.App
	brand    string
	catalog  *app.Catalog
	screen   screen
	filter   textinput.Model
	rows     []fleet.Entry
	selected int
	scroll   int
	checked  map[fleet.ID]kube.Result
	sessions map[fleet.ID]*app.Session
	width    int
	height   int
	dark     bool
	loading  bool
	busy     bool
	failure  string
	cancel   context.CancelFunc
	sequence uint64
}

func New(ctx context.Context, service *app.App, brand string) *Model {
	filter := textinput.New()
	filter.Prompt = "Filter /  "
	filter.Placeholder = "alias, context, or source"
	filter.CharLimit = 128
	filter.SetWidth(60)
	return &Model{
		ctx: ctx, app: service, brand: brand, filter: filter, dark: true, loading: true,
		width: 100, height: 28, checked: make(map[fleet.ID]kube.Result), sessions: make(map[fleet.ID]*app.Session),
	}
}

type discovered struct {
	sequence uint64
	catalog  *app.Catalog
	err      error
}

type probed struct {
	sequence uint64
	id       fleet.ID
	session  *app.Session
	created  bool
	result   kube.Result
	err      error
}

func (m *Model) Init() tea.Cmd { return tea.Batch(m.discover(), tea.RequestBackgroundColor) }

func (m *Model) discover() tea.Cmd {
	service, ctx, seq := m.app, m.ctx, m.sequence
	return func() tea.Msg {
		catalog, err := service.Discover(ctx)
		return discovered{sequence: seq, catalog: catalog, err: err}
	}
}

func (m *Model) Close() {
	m.stopWork()
	for id, session := range m.sessions {
		session.Close()
		delete(m.sessions, id)
	}
}

func (m *Model) stopWork() {
	m.sequence++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.busy = false
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.filter.SetWidth(max(1, msg.Width-12))
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
	case discovered:
		if msg.sequence != m.sequence {
			return m, nil
		}
		m.loading = false
		if msg.err == nil {
			m.catalog = msg.catalog
			m.updateRows()
		} else {
			m.failure = "Discovery could not complete."
		}
	case probed:
		m.applyProbe(msg)
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.PasteMsg:
		if m.screen == explorer && m.filter.Focused() {
			return m, m.updateFilter(tea.PasteMsg{Content: safe(msg.Content)})
		}
	default:
		if m.screen == explorer && m.filter.Focused() {
			return m, m.updateFilter(msg)
		}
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
			return m.updateFilter(msg)
		}
		return nil
	}
	if k == "q" {
		return tea.Quit
	}
	if m.screen == explorer {
		return m.explore(k)
	}
	if k == "esc" {
		m.stopWork()
		m.screen, m.scroll, m.failure = explorer, 0, ""
		return nil
	}
	switch k {
	case "up", "k":
		m.scroll = max(0, m.scroll-1)
	case "down", "j":
		m.scroll = min(m.scroll+1, max(0, len(m.panelLines())-m.panelHeight()))
	case "t":
		if m.screen == review && !m.busy {
			return m.probe(true)
		}
	case "r":
		if m.screen == review && !m.busy {
			return m.probe(false)
		}
	}
	return nil
}

func (m *Model) explore(key string) tea.Cmd {
	switch key {
	case "/":
		return m.filter.Focus()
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
			m.screen, m.scroll, m.failure = review, 0, ""
		}
	case "i":
		if m.catalog != nil {
			m.screen, m.scroll = issues, 0
		}
	case "?":
		m.screen, m.scroll = help, 0
	case "r":
		if !m.loading {
			m.Close()
			m.checked = make(map[fleet.ID]kube.Result)
			m.loading, m.failure = true, ""
			return m.discover()
		}
	}
	return nil
}

func (m *Model) updateFilter(msg tea.Msg) tea.Cmd {
	old := m.filter.Value()
	next, cmd := m.filter.Update(msg)
	m.filter = next
	if next.Value() != old {
		m.updateRows()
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

func (m *Model) probe(confirm bool) tea.Cmd {
	e := m.rows[m.selected]
	if m.loading || e.Blocked != "" {
		return nil
	}
	session := m.sessions[e.ID]
	if session == nil && !confirm {
		return nil
	}
	m.stopWork()
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.busy, m.failure = true, ""
	catalog, seq := m.catalog, m.sequence
	return func() tea.Msg {
		msg := probed{sequence: seq, id: e.ID, session: session}
		if msg.session == nil {
			msg.session, msg.err = catalog.Approve(ctx, e)
			msg.created = msg.session != nil
		}
		if msg.err == nil {
			msg.result, msg.err = msg.session.Probe(ctx)
		}
		if ctx.Err() != nil && msg.created {
			msg.session.Close()
			msg.session = nil
		}
		return msg
	}
}

func (m *Model) applyProbe(msg probed) {
	if msg.sequence != m.sequence {
		if msg.created && msg.session != nil {
			msg.session.Close()
		}
		return
	}
	m.stopWork()
	if msg.err != nil {
		if msg.session != nil {
			msg.session.Close()
		}
		delete(m.sessions, msg.id)
		delete(m.checked, msg.id)
		if !errors.Is(msg.err, context.Canceled) {
			m.failure = msg.err.Error()
		}
		return
	}
	m.sessions[msg.id], m.checked[msg.id] = msg.session, msg.result
}
