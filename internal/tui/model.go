package tui

import (
	"context"
	"errors"
	"os/exec"
	"sync"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/ai"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/forwarding"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type screen uint8

const (
	dashboard screen = iota
	explorer
	issues
	help
	palette
	namespaces
	configuration
	operationScreen
	topologyScreen
	investigationScreen
)

type Model struct {
	ctx               context.Context
	app               *app.App
	monitor           *app.Monitor
	now               func() time.Time
	brand             string
	catalog           *app.Catalog
	screen            screen
	back              screen
	filter            textinput.Model
	command           textinput.Model
	rows              []fleet.Entry
	selected          int
	scroll            int
	fleetRows         []fleet.Entry
	active            int
	sidebar           bool
	detail            bool
	full              bool
	current           fleet.ID
	startupNote       string
	notes             map[fleet.ID]error
	width             int
	height            int
	dark              bool
	loading           bool
	opening           map[fleet.ID]openingTarget
	failure           string
	openSeq           uint64
	discoverySeq      uint64
	browser           *resourceView
	resourceSeq       uint64
	resourceCancel    context.CancelFunc
	nearLimit         int64
	gpuTrusted        []string // namespaces explicitly trusted for GPU exporters
	aiProvider        ai.Provider
	aiShare           ai.Level
	aiSeq             int // AI request counter for the whole session
	shellConfirm      bool
	shellNote         string
	runShell          func(*exec.Cmd) tea.Cmd // test seam; nil runs tea.ExecProcess
	utilWarning       int64
	utilCritical      int64
	ascii             bool
	noBranding        bool
	namespaceByTarget map[fleet.ID]string
	namespacePicker   *namespacePicker
	operation         *operation
	forwards          forwarding.Manager
	forwardSelected   int
	logWorkers        sync.WaitGroup
	logTail           int
	topo              *topologyState
	diagnostics       investigationClient
	investigation     *investigationView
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
		width: 100, height: 28, nearLimit: 90, logTail: 100, utilWarning: 70, utilCritical: 90,
		notes: make(map[fleet.ID]error), opening: make(map[fleet.ID]openingTarget), namespaceByTarget: make(map[fleet.ID]string),
	}
}

type discovered struct {
	sequence uint64
	catalog  *app.Catalog
	err      error
}

type openingTarget struct {
	sequence uint64
	cancel   context.CancelFunc
}

type opened struct {
	sequence uint64
	entry    fleet.Entry
	session  *app.Session
	err      error
}

type tick int64

func (m *Model) SetLogTail(value int) { m.logTail = value }

func (m *Model) SetNearLimit(value int64) { m.nearLimit = value }

func (m *Model) SetUtilizationThresholds(warning, critical int64) {
	m.utilWarning, m.utilCritical = warning, critical
}

func (m *Model) SetASCII(value bool) { m.ascii = value }

func (m *Model) SetBranding(enabled bool) { m.noBranding = !enabled }

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.discover(), clockTick(), tea.RequestBackgroundColor)
}

func clockTick() tea.Cmd {
	return tea.Tick(time.Second, func(now time.Time) tea.Msg { return tick(now.Unix()) })
}

func (m *Model) discover() tea.Cmd {
	service, ctx, seq := m.app, m.ctx, m.discoverySeq
	return func() tea.Msg {
		catalog, err := service.Discover(ctx)
		return discovered{sequence: seq, catalog: catalog, err: err}
	}
}

func (m *Model) Close() {
	m.closeInvestigation()
	m.discoverySeq++
	m.stopOpening()
	m.closeOperation()
	m.forwards.Close()
	m.monitor.Close()
	m.logWorkers.Wait()
	m.closeNamespacePicker()
	m.leaveResources()
	if m.topo != nil {
		m.exitTopology() // stops the live or fixture source, whichever is active
	}
}

func (m *Model) stopOpening() {
	for _, pending := range m.opening {
		pending.cancel()
	}
	clear(m.opening)
}

func (m *Model) isOpening(id fleet.ID) bool {
	_, ok := m.opening[id]
	return ok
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
	defer m.checkInvestigation()
	switch msg := msg.(type) {
	case investigationReply:
		m.checkInvestigation()
		m.applyInvestigation(msg)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.filter.SetWidth(max(1, msg.Width-12))
		m.command.SetWidth(max(1, msg.Width-11))
		if p := m.namespacePicker; p != nil {
			p.input.SetWidth(max(1, msg.Width-8))
		}
	case aiAnswerMsg:
		m.applyAIAnswer(msg)
	case shellDoneMsg:
		m.applyShellDone(msg)
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		m.styleSearch(&m.filter)
		m.styleSearch(&m.command)
		if p := m.namespacePicker; p != nil {
			m.styleSearch(&p.input)
		}
		if b := m.browser; b != nil {
			m.styleSearch(&b.filter)
		}
	case discovered:
		if msg.sequence != m.discoverySeq {
			return m, nil
		}
		m.closeInvestigation()
		m.loading = false
		if msg.err != nil {
			m.catalog, m.rows, m.fleetRows = nil, nil, nil
			m.current, m.active, m.selected = fleet.ID{}, 0, 0
			m.startupNote, m.failure = "", msg.err.Error()
			return m, nil
		}
		previous := m.activeID()
		m.catalog = msg.catalog
		m.fleetRows = msg.catalog.Search("")
		m.active = 0
		active, note := msg.catalog.Active()
		m.current, m.startupNote = active.ID, note
		m.selectID(previous)
		var cmds []tea.Cmd
		if m.current != (fleet.ID{}) {
			m.selectID(m.current)
			if m.discoverySeq == 0 && m.screen == dashboard && active.Blocked == "" {
				m.openResource(resource.Collection{Kind: resource.Pods})
			}
			cmds = append(cmds, m.connect(active))
		}
		m.updateRows()
		m.selectContextRow(m.activeID())
		for _, t := range msg.catalog.ConfiguredTargets() {
			if t.AutoConnect && t.Problem == "" {
				cmds = append(cmds, m.connect(t.Entry))
			}
		}
		return m, tea.Batch(cmds...)
	case opened:
		return m, m.applyOpened(msg)
	case namespacesLoaded:
		m.applyNamespaces(msg)
	case resourceReply:
		m.applyResource(msg)
	case objectObservation:
		m.observeObject(msg)
	case eventObservation:
		m.observeEvents(msg)
	case logBatch:
		return m, m.applyLog(msg)
	case forwardOptionsReply:
		m.applyForwardOptions(msg)
	case app.PollResult:
		if m.monitor.Apply(msg, m.now()) && msg.Err != nil {
			m.notes[msg.Target()] = msg.Err
			if m.browser != nil && msg.Target() == m.activeID() {
				m.resetResource()
			}
		}
		return m, m.schedule()
	case tick:
		if b := m.browser; b != nil && !b.inside && !b.expire.IsZero() && !m.now().Before(b.expire) {
			m.rebuildTable()
		}
		var refresh tea.Cmd
		if o := m.operation; o != nil && msg%5 == 0 && (o.kind == clusterEvents || o.kind == describeObject) {
			refresh = o.loadEvents()
		}
		if m.screen == topologyScreen && m.topo != nil {
			if m.topo.isLive {
				m.syncLive() // follow connected-cluster membership
			} else if m.topo.playing {
				m.topo.advance()
			}
		}
		return m, tea.Batch(clockTick(), m.schedule(), refresh)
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
		m.closeInvestigation()
		return tea.Quit
	}
	if m.shellConfirm {
		return m.shellKey(k)
	}
	m.shellNote = ""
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
	if m.screen == investigationScreen {
		switch k {
		case "esc":
			m.closeInvestigation()
		case "q":
			m.closeInvestigation()
			return tea.Quit
		case "up", "k":
			m.scroll = max(0, m.scroll-1)
		case "down", "j":
			m.scroll = min(m.scroll+1, max(0, len(m.panelLines())-m.panelHeight()))
		}
		return nil
	}
	if m.screen == operationScreen {
		return m.operationKey(msg)
	}
	if m.screen == palette {
		return m.paletteKey(msg)
	}
	if m.screen == namespaces {
		return m.namespaceKey(msg)
	}
	if m.screen == topologyScreen && m.topo != nil && m.topo.filtering {
		return m.topologyKey(k) // typing a filter: q is a letter, not Quit
	}
	if k == "!" && !m.filter.Focused() && (m.browser == nil || !m.browser.filter.Focused()) {
		return m.openShellConfirm()
	}
	if k == "q" {
		return tea.Quit
	}
	if m.screen == topologyScreen {
		return m.topologyKey(k)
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
		m.screen, m.scroll = m.back, 0
	case "up", "k":
		m.scroll = max(0, m.scroll-1)
	case "down", "j":
		m.scroll = min(m.scroll+1, max(0, len(m.panelLines())-m.panelHeight()))
	case "r":
		if m.screen == configuration {
			return m.rescan()
		}
	}
	return nil
}

func (m *Model) dashboardKey(key string) tea.Cmd {
	switch key {
	case "tab":
		if left, _ := m.cols(); left > 0 {
			m.sidebar = !m.sidebar
		}
	case "up", "k", "down", "j":
		delta := 1
		if key == "up" || key == "k" {
			delta = -1
		}
		if m.detail && !m.sidebarFocused() {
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
		return m.selectTarget(m.fleetRows[m.active])
	case "esc", "o":
		m.leaveResources()
		m.detail, m.scroll = false, 0
	case "f":
		m.full = !m.full
	case "n":
		return m.openNamespacePicker()
	case "e":
		return m.beginOperation(clusterEvents, false)
	case "x":
		if ns := m.selectedNamespaceForPods(); ns != "" {
			m.namespaceByTarget[m.activeID()] = ns
		}
		return m.openResource(resource.Collection{Kind: resource.Pods})
	case "c", "/":
		m.screen = explorer
		m.selectContextRow(m.activeID())
		if key == "/" {
			return m.filter.Focus()
		}
	case "r":
		id := m.activeID()
		if !m.loading && m.notes[id] != nil {
			return m.connect(m.fleetRows[m.active])
		}
		m.monitor.Retry(id, m.now())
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
			return m.selectTarget(m.rows[m.selected])
		}
	case "i":
		if m.catalog != nil {
			m.screen, m.back, m.scroll = issues, explorer, 0
		}
	case "?":
		m.screen, m.back, m.scroll = help, explorer, 0
	case "r":
		return m.rescan()
	}
	return nil
}

func (m *Model) rescan() tea.Cmd {
	if m.loading {
		return nil
	}
	m.Close()
	m.notes = make(map[fleet.ID]error)
	m.loading, m.failure = true, ""
	return m.discover()
}

func (m *Model) selectTarget(e fleet.Entry) tea.Cmd {
	m.leaveResources()
	m.selectID(e.ID)
	m.screen, m.detail, m.sidebar, m.scroll = dashboard, true, false, 0
	return m.connect(e)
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
	case m.screen == namespaces:
		return m.updateNamespaceInput(msg)
	case m.screen == operationScreen:
		return m.updateOperationInput(msg)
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
	m.selectContextRow(selected)
}

func (m *Model) selectContextRow(id fleet.ID) {
	for i, entry := range m.rows {
		if entry.ID == id {
			m.selected = i
			return
		}
	}
}

func (m *Model) connect(e fleet.Entry) tea.Cmd {
	if m.loading || m.isOpening(e.ID) {
		return nil
	}
	if m.monitor.Session(e.ID) != nil || e.Blocked != "" || errors.Is(m.notes[e.ID], fleet.ErrChanged) {
		return nil
	}
	if m.monitor.Count()+len(m.opening) >= app.FleetLimit {
		m.notes[e.ID] = errors.New("Monitoring limit reached. Stop a target from the command palette first.")
		return nil
	}
	delete(m.notes, e.ID)
	ctx, cancel := context.WithCancel(m.ctx)
	m.openSeq++
	catalog, seq := m.catalog, m.openSeq
	m.opening[e.ID] = openingTarget{sequence: seq, cancel: cancel}
	return func() tea.Msg {
		session, err := catalog.OpenSession(ctx, e)
		if session != nil && ctx.Err() != nil {
			session.Close()
			session = nil
		}
		return opened{sequence: seq, entry: e, session: session, err: err}
	}
}

func (m *Model) applyOpened(msg opened) tea.Cmd {
	pending, ok := m.opening[msg.entry.ID]
	if !ok || pending.sequence != msg.sequence {
		if msg.session != nil {
			msg.session.Close()
		}
		return nil
	}
	pending.cancel()
	delete(m.opening, msg.entry.ID)
	if msg.err != nil {
		if !errors.Is(msg.err, context.Canceled) {
			m.notes[msg.entry.ID] = msg.err
		}
		return nil
	}
	if msg.session == nil {
		return nil
	}
	if !m.monitor.Enable(msg.entry, msg.session, m.now()) {
		msg.session.Close()
		return nil
	}
	m.syncLive()
	if m.browser != nil && msg.entry.ID == m.activeID() {
		return tea.Batch(m.loadResource(false), m.schedule())
	}
	return m.schedule()
}
