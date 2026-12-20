package tui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// ----- membership -----

// liveCandidate is one connected fleet target. Material is rebuilt lazily, only
// when the target first joins, through the unchanged ADR-001 credential path.
type liveCandidate struct {
	id       fleet.ID
	name     string
	material func() (fleet.Material, error)
}

// liveSet holds one unchanged read-only LiveSource per connected cluster and
// implements topology.Source by merging member snapshots in fleet order. sync
// starts a source for each newly connected cluster and stops the source of each
// cluster that left, so obsolete watches are released immediately.
type liveSet struct {
	order    []fleet.ID
	members  map[fleet.ID]topology.Source
	open     func(topology.Target) (topology.Source, error)
	updates  chan topology.Snapshot
	stopOnce sync.Once
}

func newLiveSet() *liveSet {
	return &liveSet{
		members: make(map[fleet.ID]topology.Source),
		updates: make(chan topology.Snapshot),
		open: func(t topology.Target) (topology.Source, error) {
			return topology.NewLiveSource([]topology.Target{t})
		},
	}
}

func (s *liveSet) sync(candidates []liveCandidate) {
	want := make(map[fleet.ID]bool, len(candidates))
	order := make([]fleet.ID, 0, len(candidates))
	for _, c := range candidates {
		if _, ok := s.members[c.id]; !ok {
			material, err := c.material()
			if err != nil {
				continue
			}
			src, err := s.open(topology.Target{ID: c.id, Name: c.name, Material: material})
			if err != nil {
				continue
			}
			s.members[c.id] = src
		}
		want[c.id] = true
		order = append(order, c.id)
	}
	for id, src := range s.members {
		if !want[id] {
			src.Stop()
			delete(s.members, id)
		}
	}
	s.order = order
}

func (s *liveSet) Snapshot() topology.Snapshot {
	var out topology.Snapshot
	for _, id := range s.order {
		snap := s.members[id].Snapshot()
		if snap.Observed.After(out.Observed) {
			out.Observed = snap.Observed
		}
		out.Clusters = append(out.Clusters, snap.Clusters...)
	}
	return out
}

// Updates is closed by Stop; the TUI polls Snapshot on its clock tick instead.
func (s *liveSet) Updates() <-chan topology.Snapshot { return s.updates }

func (s *liveSet) Stop() {
	for id, src := range s.members {
		src.Stop()
		delete(s.members, id)
	}
	s.order = nil
	s.stopOnce.Do(func() { close(s.updates) })
}

func (m *Model) liveCandidates() []liveCandidate {
	if m.monitor == nil {
		return nil
	}
	var out []liveCandidate
	for _, s := range m.monitor.Monitored() {
		e := s.Entry()
		out = append(out, liveCandidate{id: e.ID, name: m.targetName(e), material: s.Material})
	}
	return out
}

// syncLive follows the connected fleet: it is called on every clock tick and
// whenever a connection opens while live topology is active.
func (m *Model) syncLive() {
	if m.topo == nil || !m.topo.isLive {
		return
	}
	if set, ok := m.topo.live.(*liveSet); ok {
		set.sync(m.liveCandidates())
	}
	if m.topo.live != nil {
		m.topo.snap = m.topo.live.Snapshot()
	}
	if groups := m.liveGroups(); len(groups) > 0 && m.selectedGroup(groups) < 0 && !m.topo.drill {
		if m.topo.vm && m.selectVMByName(groups) {
			return
		}
		if m.topo.extended() && m.topo.table {
			if keys := m.tableKeys(); len(keys) > 0 {
				m.topo.sel, m.topo.follow = keys[0], true
				return
			}
		}
		m.topo.sel, m.topo.follow = groups[0].key, true
	}
}

// ----- workloads -----

type groupKey struct {
	cluster        fleet.ID
	node, ns, name string
}

type podGroup struct {
	key  groupKey
	kind string
	pods []topology.Pod
}

// workloadOf derives a readable workload name from observed owner metadata
// only. A ReplicaSet named <name>-<pod-template-hash> belongs to Deployment
// <name> when that Deployment is observed; static Pods drop their node suffix.
func workloadOf(p topology.Pod, node string, deployments map[string]bool) (kind, name string) {
	switch p.OwnerKind {
	case "ReplicaSet":
		if trimmed, ok := strings.CutSuffix(p.OwnerName, "-"+p.Revision); ok && p.Revision != "" {
			if deployments[p.Namespace+"/"+trimmed] {
				return "Deployment", trimmed
			}
			return "ReplicaSet", trimmed
		}
		return "ReplicaSet", p.OwnerName
	case "Node":
		if trimmed, ok := strings.CutSuffix(p.Name, "-"+node); ok && node != "" {
			return "Static Pod", trimmed
		}
		return "Static Pod", p.Name
	case "":
		return "Pod", p.Name
	}
	if p.OwnerName == "" {
		return p.OwnerKind, p.Name
	}
	return p.OwnerKind, p.OwnerName
}

func deploymentSet(c topology.ClusterView) map[string]bool {
	out := make(map[string]bool, len(c.Workloads))
	for _, w := range c.Workloads {
		out[w.Namespace+"/"+w.Name] = true
	}
	return out
}

func nodeGroups(c topology.ClusterView, n topology.Node, deployments map[string]bool) []podGroup {
	index := map[groupKey]int{}
	var out []podGroup
	for _, p := range n.Pods {
		kind, name := workloadOf(p, n.Name, deployments)
		k := groupKey{cluster: c.ID, node: n.Name, ns: p.Namespace, name: name}
		i, ok := index[k]
		if !ok {
			i = len(out)
			index[k] = i
			out = append(out, podGroup{key: k, kind: kind})
		}
		out[i].pods = append(out[i].pods, p)
	}
	slices.SortFunc(out, func(a, b podGroup) int {
		return cmp.Or(cmp.Compare(a.key.name, b.key.name), cmp.Compare(a.key.ns, b.key.ns))
	})
	return out
}

// liveGroups is the navigation order: clusters in fleet order, nodes in
// observed order, workloads by name.
func (m *Model) liveGroups() []podGroup {
	if m.topo == nil {
		return nil
	}
	if m.topo.vm {
		return vmGroups(m.topo.snap)
	}
	if m.topo.gpu {
		return gpuGroups(m.topo.snap)
	}
	if m.topo.diag {
		var out []podGroup
		for _, k := range m.tableKeys() {
			out = append(out, podGroup{key: k, kind: diagItem})
		}
		return out
	}
	var out []podGroup
	for _, c := range m.topo.snap.Clusters {
		deployments := deploymentSet(c)
		for _, n := range c.Nodes {
			out = append(out, nodeGroups(c, n, deployments)...)
		}
	}
	return out
}

func (m *Model) selectedGroup(groups []podGroup) int {
	for i, g := range groups {
		if g.key == m.topo.sel {
			return i
		}
	}
	return -1
}

// moveGroup moves the workload cursor by delta, or to the first workload of the
// next/previous node when byNode is set.
func (m *Model) moveGroup(delta int, byNode bool) {
	m.topo.follow = true
	groups := m.liveGroups()
	if len(groups) == 0 {
		return
	}
	i := m.selectedGroup(groups)
	if i < 0 {
		m.topo.sel = groups[0].key
		return
	}
	if !byNode {
		m.topo.sel = groups[min(max(0, i+delta), len(groups)-1)].key
		return
	}
	node := func(g podGroup) groupKey { return groupKey{cluster: g.key.cluster, node: g.key.node} }
	cur := node(groups[i])
	j := i
	for j >= 0 && j < len(groups) && node(groups[j]) == cur {
		j += delta
	}
	if j < 0 || j >= len(groups) {
		return
	}
	for delta < 0 && j > 0 && node(groups[j-1]) == node(groups[j]) {
		j--
	}
	m.topo.sel = groups[j].key
}

type groupTally struct{ ready, progressing, pending, failed, terminating, done int }

func tally(pods []topology.Pod) groupTally {
	var t groupTally
	for _, p := range pods {
		switch _, role := glyphRole(p); role {
		case "ready":
			t.ready++
		case "progressing":
			t.progressing++
		case "pending":
			t.pending++
		case "failed":
			t.failed++
		case "terminating":
			t.terminating++
		default:
			t.done++
		}
	}
	return t
}

// worst picks the group glyph: the most severe observed pod state leads.
func (t groupTally) worst() (string, string) {
	switch {
	case t.failed > 0:
		return "!", "failed"
	case t.terminating > 0:
		return "×", "terminating"
	case t.pending > 0:
		return "○", "pending"
	case t.progressing > 0:
		return "◐", "progressing"
	case t.ready > 0:
		return "●", "ready"
	}
	return "·", "dim"
}

func (t groupTally) notes() string {
	var parts []string
	for _, n := range []struct {
		count int
		label string
	}{{t.failed, "failed"}, {t.terminating, "terminating"}, {t.pending, "pending"}, {t.progressing, "starting"}, {t.done, "done"}} {
		if n.count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n.count, n.label))
		}
	}
	return strings.Join(parts, " · ")
}

// selectEnd selects the first (or last) workload and shows the complete top
// (or bottom) of the topology.
func (m *Model) selectEnd(last bool) {
	groups := m.liveGroups()
	m.topo.follow = true
	m.scroll = 0
	if last {
		m.scroll = math.MaxInt / 2 // clamped to the end when rendered
	}
	if len(groups) == 0 {
		return
	}
	m.topo.sel = groups[0].key
	if last {
		m.topo.sel = groups[len(groups)-1].key
	}
}

// selectionLine renders the live view and returns the selected workload's line.
func (m *Model) selectionLine() (int, int) {
	lines := m.renderLiveGrouped()
	for i, l := range lines {
		if strings.Contains(ansi.Strip(l), selMarker) {
			return i, len(lines)
		}
	}
	return -1, len(lines)
}

// pageTopology scrolls one viewport and selects the first workload visible
// there, so Enter and the arrow keys continue from what is on screen.
func (m *Model) pageTopology(dir int) {
	page := max(1, m.topo.height)
	_, total := m.selectionLine()
	m.scroll = min(max(0, m.scroll+dir*page), max(0, total-page))
	m.topo.follow = false
	keep := m.topo.sel
	for _, g := range m.liveGroups() {
		m.topo.sel = g.key
		if i, _ := m.selectionLine(); i >= m.scroll && i < m.scroll+page {
			return
		}
	}
	m.topo.sel = keep
}

// ----- layout -----

const (
	liveMinCard = 34
	liveGap     = 2
	selMarker   = "▸"
)

// cardLayout sizes a card to exactly width columns: lipgloss Width is the outer
// width, so the text area is width minus the border and padding.
func cardLayout(width int) topoLayout {
	width = max(width, 24)
	return topoLayout{box: width, text: width - 4, gap: liveGap}
}

// fitColumns splits width into n equal columns of at least minimum, or reports
// that they do not fit side by side.
func fitColumns(width, n, minimum int) (int, bool) {
	if n <= 0 {
		return width, true
	}
	each := (width - (n-1)*liveGap) / n
	return each, each >= minimum
}

// renderLiveGrouped is the live fleet view: clusters side by side when they fit
// (otherwise stacked), each cluster's node cards in a responsive grid.
func (m *Model) renderLiveGrouped() []string {
	t := m.topoTheme()
	width := m.topoW()
	snap := m.topo.snap
	tag := lipgloss.NewStyle().Bold(true).Padding(0, 1).
		Foreground(t.pick("#eafff2", "#06220f")).
		Background(t.pick("#047857", "#54d08a")).
		Render("LIVE")
	info := t.style("muted").Render(fmt.Sprintf("  read-only observation  ·  %d clusters  ·  observed %s",
		len(snap.Clusters), snap.Observed.Format("15:04:05")))
	if m.topo.vm {
		info = t.style("muted").Render(fmt.Sprintf("  read-only observation  ·  %d clusters  ·  %d VMs  ·  observed %s",
			len(snap.Clusters), m.vmCount(), snap.Observed.Format("15:04:05")))
	}
	if m.topo.gpu {
		info = t.style("muted").Render(fmt.Sprintf("  read-only observation  ·  %d clusters  ·  %s  ·  observed %s",
			len(snap.Clusters), m.gpuSummary(), snap.Observed.Format("15:04:05")))
	}
	out := []string{fit(tag+info, width), ""}

	// As many cluster columns as fit at the minimum card width; joinColumns
	// wraps the rest onto further rows.
	n := len(snap.Clusters)
	minCard := liveMinCard
	if m.topo.extended() {
		minCard = vmMinCard
	}
	perRow := min(n, max(1, (width+liveGap)/(minCard+liveGap)))
	clusterWidth, _ := fitColumns(width, perRow, 0)
	blocks := make([]string, 0, n)
	for _, c := range snap.Clusters {
		if m.topo.vm {
			blocks = append(blocks, strings.Join(m.vmCluster(c, t, clusterWidth), "\n"))
			continue
		}
		if m.topo.gpu {
			blocks = append(blocks, strings.Join(m.gpuCluster(c, t, clusterWidth), "\n"))
			continue
		}
		blocks = append(blocks, strings.Join(m.liveCluster(c, t, clusterWidth), "\n"))
	}
	out = append(out, joinColumns(blocks, width, liveGap)...)
	if m.topo.vm {
		return append(out, "", fit(m.vmLegend(t), width))
	}
	if m.topo.gpu {
		return append(out, "", fit(m.gpuLegend(t), width))
	}
	return append(out, "", fit(m.topoLegend(t), width))
}

func (m *Model) liveCluster(c topology.ClusterView, t topoTheme, width int) []string {
	header := fit(t.style("accent").Render(safe(clusterDisplayName(c)))+"  "+m.watchBadge(c, t), width)
	header += strings.Repeat(" ", max(0, width-ansi.StringWidth(header))) // block is exactly one column wide
	if len(c.Nodes) == 0 {
		return []string{header, m.statusCard(c, t, cardLayout(width))}
	}
	perRow := max(1, (width+liveGap)/(liveMinCard+liveGap))
	cardWidth, _ := fitColumns(width, min(perRow, len(c.Nodes)), 0)
	L := cardLayout(cardWidth)
	deployments := deploymentSet(c)
	cards := make([]string, 0, len(c.Nodes)+1)
	for _, n := range c.Nodes {
		cards = append(cards, m.liveNodeCard(c, n, deployments, t, L))
	}
	if len(c.Unscheduled) > 0 {
		cards = append(cards, m.pendingCard(c.Unscheduled, t, L))
	}
	return append([]string{header}, joinColumns(cards, width, liveGap)...)
}

func (m *Model) liveNodeCard(c topology.ClusterView, n topology.Node, deployments map[string]bool, t topoTheme, L topoLayout) string {
	status, role := "ready", "ready"
	if !n.Ready {
		status, role = "not ready", "failed"
	}
	if n.Cordoned {
		status, role = "cordoned", "progressing"
	}
	var lines []string
	nodeName := safe(n.Name)
	if ansi.StringWidth(nodeName)+2+len(status) <= L.text {
		lines = append(lines, t.style("accent").Render(nodeName)+"  "+t.style(role).Render(status))
	} else { // full node name, wrapped rather than truncated
		for rest := []rune(nodeName); len(rest) > 0; {
			cut := min(len(rest), L.text)
			lines = append(lines, t.style("accent").Render(string(rest[:cut])))
			rest = rest[cut:]
		}
		lines = append(lines, t.style(role).Render(status))
	}
	lines = append(lines, m.nodeMeterLines(n, t, L)...)

	groups := nodeGroups(c, n, deployments)
	if len(groups) == 0 {
		lines = append(lines, t.style("muted").Render("no pods"))
	}
	names := map[string]int{}
	for _, g := range groups {
		names[g.key.name]++
	}
	for _, g := range groups {
		lines = append(lines, m.groupLine(g, names[g.key.name] > 1, t, L.text))
	}
	return m.card(strings.Join(lines, "\n"), m.borderColor(t), L)
}

// groupLine renders "▸ ● coredns            2/2" with non-ready counts after it.
func (m *Model) groupLine(g podGroup, showNS bool, t topoTheme, width int) string {
	tl := tally(g.pods)
	glyph, role := tl.worst()
	count := fmt.Sprintf("%d/%d", tl.ready, len(g.pods))
	if notes := tl.notes(); notes != "" {
		count += " · " + notes
	}
	name := safe(g.key.name)
	if showNS {
		name += " (" + safe(g.key.ns) + ")"
	}
	lead := "  "
	selected := m.topo.sel == g.key && !m.sidebarFocused()
	if selected {
		lead = selMarker + " "
	}
	room := max(4, width-ansi.StringWidth(lead)-2-ansi.StringWidth(count)-1)
	name = fit(name, room)
	pad := strings.Repeat(" ", max(1, room-ansi.StringWidth(name)+1))
	styled := t.style("accent").Render(name)
	if selected {
		styled = lipgloss.NewStyle().Reverse(true).Render(name)
	}
	return lead + t.style(role).Render(glyph) + " " + styled + pad + t.style("muted").Render(count)
}

// ----- drill-down -----

// podDetailLines lists every observed Pod of the selected workload across its
// cluster, straight from the current snapshot (no additional reads).
func (m *Model) podDetailLines() []string {
	t := m.topoTheme()
	width := m.topoW()
	k := m.topo.sel
	var cluster *topology.ClusterView
	for i := range m.topo.snap.Clusters {
		if m.topo.snap.Clusters[i].ID == k.cluster {
			cluster = &m.topo.snap.Clusters[i]
		}
	}
	head := t.style("accent").Render("PODS")
	if cluster == nil {
		return []string{head, "", t.style("muted").Render("This cluster is no longer connected. Esc returns to the topology.")}
	}
	deployments := deploymentSet(*cluster)
	type row struct {
		pod  topology.Pod
		node string
	}
	var rows []row
	kind := ""
	collect := func(node string, pods []topology.Pod) {
		for _, p := range pods {
			if kd, name := workloadOf(p, node, deployments); name == k.name && p.Namespace == k.ns {
				kind = kd
				rows = append(rows, row{p, node})
			}
		}
	}
	for _, n := range cluster.Nodes {
		collect(n.Name, n.Pods)
	}
	collect("", cluster.Unscheduled)
	slices.SortFunc(rows, func(a, b row) int { return cmp.Compare(a.pod.Name, b.pod.Name) })

	title := safe(fmt.Sprintf("%s  ›  %s/%s", clusterDisplayName(*cluster), k.ns, k.name))
	if kind != "" {
		title += "  (" + kind + ")"
	}
	out := []string{head + "  " + t.style("accent").Render(fit(title, width-6)), ""}
	if len(rows) == 0 {
		return append(out, t.style("muted").Render("No Pods of this workload are observed now."))
	}
	pods := make([]topology.Pod, len(rows))
	for i, r := range rows {
		pods[i] = r.pod
	}
	tl := tally(pods)
	out = append(out, t.style("muted").Render(fmt.Sprintf("%d/%d ready  %s", tl.ready, len(rows), tl.notes())), "")
	// Columns fit the observed names (full node names), within the body width.
	nameW, nodeW := len("POD"), len("unscheduled")
	for _, r := range rows {
		nameW = max(nameW, ansi.StringWidth(safe(r.pod.Name)))
		nodeW = max(nodeW, ansi.StringWidth(safe(r.node)))
	}
	nameW, nodeW = min(nameW, max(12, width/3)), min(nodeW, max(10, width/3))
	out = append(out, t.style("muted").Render(fmt.Sprintf("  %-*s  %-10s %-6s %-*s %-12s %s", nameW, "POD", "PHASE", "READY", nodeW, "NODE", "REVISION", "REASON")))
	for _, r := range rows {
		glyph, role := glyphRole(r.pod)
		ready := "no"
		if r.pod.Ready {
			ready = "yes"
		}
		node := r.node
		if node == "" {
			node = "unscheduled"
		}
		phase := string(r.pod.Phase)
		if r.pod.Terminating {
			phase = "Terminating"
		}
		line := fmt.Sprintf("%-*s  %-10s %-6s %-*s %-12s %s", nameW, fit(safe(r.pod.Name), nameW), fit(phase, 10), ready,
			nodeW, fit(safe(node), nodeW), fit(safe(r.pod.Revision), 12), safe(r.pod.Reason))
		out = append(out, t.style(role).Render(glyph)+" "+fit(line, width-2))
	}
	return out
}

// topologyFooter shows only the keys that apply: fleet keys when the sidebar
// has focus, live keys (no playback controls) for live, playback for fixtures.
func (m *Model) topologyFooter() string {
	switch {
	case m.sidebarFocused():
		return "↑ ↓ Cluster   Enter Connect   r Retry   Tab Topology   f Fullscreen   Esc Overview   q Quit"
	case m.topo != nil && m.topo.diag && m.topo.drill && m.topo.ai.stage == aiPreview:
		return "Enter Send to AI   Esc Cancel   ↑ ↓ PgUp PgDn Scroll   q Quit"
	case m.topo != nil && m.topo.diag && m.topo.drill:
		return "1–9 Copy command   a AI explain (preview first)   ↑ ↓ Scroll   Esc Findings   Tab Fleet   ! Shell   q Quit"
	case m.topo != nil && m.topo.diag:
		return "↑ ↓ Finding   PgUp PgDn Home End   Enter Evidence   / Filter   s Sort   ← → Columns   Tab Fleet   ! Shell   Esc Overview   q Quit"
	case m.topo != nil && m.topo.drill && m.topo.extended() && !m.topo.diag:
		return "↑ ↓ Scroll   PgUp PgDn Page   Home End   Esc Back   Tab Fleet   q Quit"
	case m.topo != nil && m.topo.drill:
		return "↑ ↓ Scroll   PgUp PgDn Page   Home End   Esc Topology   Tab Fleet   q Quit"
	case m.topo != nil && m.topo.extended() && m.topo.filtering:
		return "Type to filter   Enter Keep   Esc Clear"
	case m.topo != nil && m.topo.vm && m.topo.table:
		return "↑ ↓ VM   PgUp PgDn Home End   Enter Details   / Filter   s Sort   ← → Columns   v Topology   Tab Fleet   Esc Overview   q Quit"
	case m.topo != nil && m.topo.gpu && m.topo.table:
		return "↑ ↓ Item   PgUp PgDn Home End   Enter Details   / Filter   s Sort   ← → Columns   v Topology   Tab Fleet   Esc Overview   q Quit"
	case m.topo != nil && m.topo.gpu:
		return "↑ ↓ Item   ← → Host   PgUp PgDn Page   Home End   Enter Details   v Table   Tab Fleet   c Mono   f Fullscreen   Esc Overview   q Quit"
	case m.topo != nil && m.topo.vm:
		return "↑ ↓ VM   ← → Host   PgUp PgDn Page   Home End   Enter Details   v Table   Tab Fleet   c Mono   f Fullscreen   Esc Overview   q Quit"
	case m.topo != nil && m.topo.isLive:
		return "↑ ↓ Workload   ← → Node   PgUp PgDn Page   Home End   Enter Pods   Tab Fleet   c Mono   f Fullscreen   Esc Overview   q Quit"
	}
	return "Space Play/Pause   ] [ Scenario   → Step   c Color/Mono   ↑ ↓ PgUp PgDn Scroll   Tab Fleet   Esc Back   q Quit"
}
