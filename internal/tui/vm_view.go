package tui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// The VM views (:vm-topology and :vms) run on the same live membership, engine,
// navigation and card renderer as Live Topology. A VM is a navigation group
// keyed by cluster, host, namespace and name; stopped and unplaced VMs use an
// empty host and are drawn in their own card.

func newVMLiveSet() *liveSet {
	s := newLiveSet()
	s.open = func(t topology.Target) (topology.Source, error) {
		return topology.NewVMLiveSource([]topology.Target{t})
	}
	return s
}

// launchVMs opens the VM table (:vms) or the VM topology (:vm-topology).
func (m *Model) launchVMs(table bool) tea.Cmd {
	m.enterLiveTopology(newVMLiveSet())
	m.topo.vm, m.topo.table = true, table
	m.topo.gatedNote = "No connected clusters. Connect a read-only cluster in the fleet: press Tab, select it and press Enter."
	m.syncLive()
	return nil
}

// clock is the model clock, or the wall clock for a bare Model.
func (m *Model) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *Model) vmTitle() string { return m.extTitle() }

// extTitle is the title of a VM or GPU view.
func (m *Model) extTitle() string {
	switch {
	case m.topo.diag:
		return "Diagnostics"
	case m.topo.gpu && m.topo.table:
		return "GPUs"
	case m.topo.gpu:
		return "GPU Topology"
	case m.topo.table:
		return "Virtual Machines"
	}
	return "VM Topology"
}

// tableKeys is the current table's row order as selection keys.
func (m *Model) tableKeys() []groupKey {
	var out []groupKey
	if m.topo.diag {
		for _, f := range m.diagRows() {
			out = append(out, findingKey(f))
		}
		return out
	}
	if m.topo.gpu {
		for _, r := range m.gpuRows() {
			out = append(out, r.key)
		}
		return out
	}
	for _, r := range m.vmRows() {
		out = append(out, vmKey(*r.cluster, r.vm))
	}
	return out
}

// selectedRow is the selection's index in the current table, or -1. VMs match
// by cluster, namespace and name (they move between hosts); GPU items exactly.
func (m *Model) selectedRow() int {
	s := m.topo.sel
	for i, k := range m.tableKeys() {
		if (m.topo.gpu || m.topo.diag) && k == s || !m.topo.gpu && !m.topo.diag && k.cluster == s.cluster && k.ns == s.ns && k.name == s.name {
			return i
		}
	}
	return -1
}

func (m *Model) tableColumnCount() int {
	if m.topo.diag {
		return len(diagColumns())
	}
	if m.topo.gpu {
		return len(gpuColumns())
	}
	return len(vmColumns())
}

// ----- groups -----

type vmRef struct {
	cluster *topology.ClusterView
	vm      topology.VM
}

// hostOrder lists the hosts to draw: every observed node, plus any host a VM
// reports that is not (or not yet) an observed node.
func hostOrder(c topology.ClusterView) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range c.Nodes {
		seen[n.Name] = true
		out = append(out, n.Name)
	}
	var extra []string
	for _, v := range c.VMs {
		if v.Host != "" && !seen[v.Host] {
			seen[v.Host] = true
			extra = append(extra, v.Host)
		}
	}
	slices.Sort(extra)
	return append(out, extra...)
}

func vmsOn(c topology.ClusterView, host string) []topology.VM {
	var out []topology.VM
	for _, v := range c.VMs {
		if v.Host == host {
			out = append(out, v)
		}
	}
	return out
}

func vmKey(c topology.ClusterView, v topology.VM) groupKey {
	return groupKey{cluster: c.ID, node: v.Host, ns: v.Namespace, name: v.Name}
}

// vmGroups is the VM navigation order: clusters in fleet order, hosts in
// observed order, VMs by namespace and name, then the cluster's unplaced VMs.
func vmGroups(snap topology.Snapshot) []podGroup {
	var out []podGroup
	for _, c := range snap.Clusters {
		for _, h := range append(hostOrder(c), "") {
			for _, v := range vmsOn(c, h) {
				out = append(out, podGroup{key: vmKey(c, v), kind: "VM"})
			}
		}
	}
	return out
}

// findVM resolves a selection by cluster, namespace and name, so it follows a
// VM across a migration or a start.
func (m *Model) findVM(k groupKey) (vmRef, bool) {
	for i := range m.topo.snap.Clusters {
		c := &m.topo.snap.Clusters[i]
		if c.ID != k.cluster {
			continue
		}
		for _, v := range c.VMs {
			if v.Namespace == k.ns && v.Name == k.name {
				return vmRef{c, v}, true
			}
		}
	}
	return vmRef{}, false
}

// ----- glyphs and values -----

// vmGlyph maps KubeVirt's observed printableStatus to the topology glyphs.
func vmGlyph(v topology.VM) (string, string) {
	switch {
	case v.Terminating || v.Status == "Terminating" || v.Status == "Stopping":
		return "×", "terminating"
	case v.MigratingTo != "" || v.Status == "Migrating":
		return "⇄", "progressing"
	case v.Status == "Running" && v.Ready:
		return "●", "ready"
	case v.Status == "Running", v.Status == "Starting", v.Status == "Provisioning", v.Status == "WaitingForVolumeBinding",
		v.Status == "Scheduling", v.Status == "Scheduled", v.Status == "Pending":
		return "◐", "progressing"
	case v.Status == "Stopped", v.Status == "Succeeded":
		return "○", "dim"
	case v.Status == "Paused":
		return "‖", "pending"
	}
	return "!", "failed"
}

// pctText is a guest meter as "37%", "~37%" when stale, "–" when unavailable.
func pctText(mt topology.Meter) string {
	if mt.Allocatable <= 0 {
		return "–"
	}
	p := int(math.Round(math.Min(1, math.Max(0, mt.Used/mt.Allocatable)) * 100))
	switch mt.State {
	case topology.FeedFresh:
		return fmt.Sprintf("%d%%", p)
	case topology.FeedStale:
		return fmt.Sprintf("~%d%%", p)
	}
	return "–"
}

// absText is a launcher meter in absolute units, "~" when stale.
func absText(mt topology.Meter, unit string) string {
	prefix := ""
	switch mt.State {
	case topology.FeedFresh:
	case topology.FeedStale:
		prefix = "~"
	default:
		return "–"
	}
	if unit == "GiB" {
		return prefix + gibText(mt.Used)
	}
	return prefix + fmt.Sprintf("%.2f", mt.Used)
}

// withUnit appends a unit to a value, but not to the unavailable mark.
func withUnit(v, unit string) string {
	if v == "–" {
		return v
	}
	return v + unit
}

func gibText(g float64) string {
	if g <= 0 {
		return "–"
	}
	if g < 1 {
		return fmt.Sprintf("%.0fMi", g*1024)
	}
	if g == math.Trunc(g) {
		return fmt.Sprintf("%.0fGi", g)
	}
	return fmt.Sprintf("%.1fGi", g)
}

func vcpuText(n int) string {
	if n <= 0 {
		return "–"
	}
	return fmt.Sprint(n)
}

func ageText(created, now time.Time) string {
	if created.IsZero() {
		return "–"
	}
	d := now.Sub(created)
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func feedText(f topology.FeedState) string {
	switch f {
	case topology.FeedFresh:
		return "fresh"
	case topology.FeedStale:
		return "stale"
	case topology.FeedRestricted:
		return "restricted"
	}
	return "n/a"
}

// ----- topology -----

func (m *Model) vmCount() int {
	n := 0
	for _, c := range m.topo.snap.Clusters {
		n += len(c.VMs)
	}
	return n
}

func (m *Model) vmCluster(c topology.ClusterView, t topoTheme, width int) []string {
	header := fit(t.style("accent").Render(safe(clusterDisplayName(c)))+"  "+m.watchBadge(c, t), width)
	header += strings.Repeat(" ", max(0, width-ansi.StringWidth(header)))
	feeds := t.style("muted").Render(fit(fmt.Sprintf("VM metrics %s · launcher %s", feedText(c.Guest), feedText(c.Launcher)), width))
	if len(c.Nodes) == 0 && c.Watch != topology.WatchLive {
		return []string{header, m.statusCard(c, t, cardLayout(width))}
	}
	if c.KubeVirt != topology.KubeVirtLive {
		return []string{header, m.kubeVirtCard(c, t, cardLayout(width))}
	}
	lines := []string{header, feeds}
	if c.GuestNote != "" {
		lines = append(lines, t.style("muted").Render(fit(safe(c.GuestNote), width)))
	}
	hosts := hostOrder(c)
	perRow := max(1, (width+liveGap)/(vmMinCard+liveGap))
	cardWidth, _ := fitColumns(width, min(perRow, max(1, len(hosts))), 0)
	L := cardLayout(cardWidth)
	nodes := map[string]topology.Node{}
	for _, n := range c.Nodes {
		nodes[n.Name] = n
	}
	cards := make([]string, 0, len(hosts)+1)
	for _, h := range hosts {
		cards = append(cards, m.vmHostCard(c, nodes[h], h, t, L))
	}
	if idle := vmsOn(c, ""); len(idle) > 0 {
		cards = append(cards, m.vmIdleCard(c, idle, t, L))
	}
	return append(lines, joinColumns(cards, width, liveGap)...)
}

func kubeVirtLabel(s topology.KubeVirtState) string {
	switch s {
	case topology.KubeVirtAbsent:
		return "KubeVirt not detected"
	case topology.KubeVirtRestricted:
		return "VM read restricted"
	case topology.KubeVirtUnavailable:
		return "VM read unavailable, retrying"
	case topology.KubeVirtLive:
		return "live"
	}
	return "syncing virtual machines…"
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// kubeVirtCard explains why a connected cluster shows no VMs.
func (m *Model) kubeVirtCard(c topology.ClusterView, t topoTheme, L topoLayout) string {
	role, border := "muted", m.borderColor(t)
	switch c.KubeVirt {
	case topology.KubeVirtRestricted:
		role, border = "failed", t.pick("#d66a6a", "#7a2a2a")
	case topology.KubeVirtSyncing:
		role = "progressing"
	case topology.KubeVirtUnavailable:
		role, border = "progressing", t.pick("#d6a44a", "#8a6a2a")
	}
	lines := []string{t.style(role).Render(kubeVirtLabel(c.KubeVirt))}
	for _, w := range wrapTo(safe(c.KubeVirtNote), L.text) {
		lines = append(lines, t.style("muted").Render(w))
	}
	return m.card(strings.Join(lines, "\n"), border, L)
}

func (m *Model) vmHostCard(c topology.ClusterView, n topology.Node, host string, t topoTheme, L topoLayout) string {
	status, role := "ready", "ready"
	switch {
	case n.Name == "":
		status, role = "not observed", "muted"
		n = topology.Node{Name: host, CPU: topology.Meter{State: topology.FeedAbsent}, Mem: topology.Meter{State: topology.FeedAbsent}}
	case !n.Ready:
		status, role = "not ready", "failed"
	case n.Cordoned:
		status, role = "cordoned", "progressing"
	}
	lines := []string{t.style("accent").Render(fit(safe(host), max(4, L.text-len(status)-2))) + "  " + t.style(role).Render(status)}
	lines = append(lines, m.nodeMeterLines(n, t, L)...)
	vms := vmsOn(c, host)
	vcpus, mem := 0, 0.0
	for _, v := range vms {
		vcpus += v.VCPUs
		mem += v.MemoryGiB
	}
	if len(vms) == 0 {
		lines = append(lines, t.style("muted").Render("no VMs"))
	} else {
		lines = append(lines, t.style("muted").Render(fit(fmt.Sprintf("%s · %d vCPU · %s configured", plural(len(vms), "VM"), vcpus, gibText(mem)), L.text)),
			t.style("muted").Render(fit(strings.Repeat(" ", max(0, L.text-8))+" CPU MEM", L.text)))
	}
	for _, v := range vms {
		lines = append(lines, m.vmLine(c, v, t, L.text, true))
	}
	return m.card(strings.Join(lines, "\n"), m.borderColor(t), L)
}

// vmIdleCard lists a cluster's stopped and not-yet-placed VMs.
func (m *Model) vmIdleCard(c topology.ClusterView, vms []topology.VM, t topoTheme, L topoLayout) string {
	lines := []string{t.style("muted").Render(fmt.Sprintf("not running · %d", len(vms)))}
	for _, v := range vms {
		lines = append(lines, m.vmLine(c, v, t, L.text, false))
	}
	return m.card(strings.Join(lines, "\n"), t.pick("#cbd5e1", "#2a3a4c"), L)
}

// vmLine renders "▸ ● name ⇢target   12% 45%" (placed) or "▸ ○ name  Stopped".
func (m *Model) vmLine(c topology.ClusterView, v topology.VM, t topoTheme, width int, placed bool) string {
	glyph, role := vmGlyph(v)
	right := v.Status
	if placed {
		right = fmt.Sprintf("%4s %4s", pctText(v.CPU), pctText(v.Mem))
	}
	name := safe(v.Name)
	if v.MigratingTo != "" {
		name += " ⇢" + safe(v.MigratingTo)
	}
	lead := "  "
	selected := m.topo.sel.cluster == c.ID && m.topo.sel.ns == v.Namespace && m.topo.sel.name == v.Name && !m.sidebarFocused()
	if selected {
		lead = selMarker + " "
	}
	room := max(4, width-ansi.StringWidth(lead)-2-ansi.StringWidth(right)-1)
	name = fit(name, room)
	pad := strings.Repeat(" ", max(1, room-ansi.StringWidth(name)+1))
	styled := t.style("accent").Render(name)
	if selected {
		styled = lipgloss.NewStyle().Reverse(true).Render(name)
	}
	return lead + t.style(role).Render(glyph) + " " + styled + pad + t.style("muted").Render(right)
}

func (m *Model) vmLegend(t topoTheme) string {
	return t.style("ready").Render("● running") + "  " + t.style("progressing").Render("◐ starting  ⇄ migrating") + "  " +
		t.style("dim").Render("○ stopped") + "  " + t.style("failed").Render("! error") + "  " +
		t.style("muted").Render("CPU MEM = guest utilization (KubeVirt) · ~ stale · – unavailable")
}

// ----- table (:vms) -----

type vmColumn struct {
	title string
	value func(m *Model, r vmRef) string
	order func(a, b vmRef) int
}

func vmColumns() []vmColumn {
	text := func(f func(vmRef) string) func(a, b vmRef) int {
		return func(a, b vmRef) int { return cmp.Compare(f(a), f(b)) }
	}
	num := func(f func(vmRef) float64) func(a, b vmRef) int {
		return func(a, b vmRef) int { return cmp.Compare(f(a), f(b)) }
	}
	ratio := func(mt topology.Meter) float64 {
		if mt.State != topology.FeedFresh || mt.Allocatable <= 0 {
			return -1
		}
		return mt.Used / mt.Allocatable
	}
	used := func(mt topology.Meter) float64 {
		if mt.State != topology.FeedFresh {
			return -1
		}
		return mt.Used
	}
	return []vmColumn{
		{"CLUSTER", func(_ *Model, r vmRef) string { return clusterDisplayName(*r.cluster) }, text(func(r vmRef) string { return clusterDisplayName(*r.cluster) })},
		{"NAMESPACE", func(_ *Model, r vmRef) string { return r.vm.Namespace }, text(func(r vmRef) string { return r.vm.Namespace })},
		{"NAME", func(_ *Model, r vmRef) string { return r.vm.Name }, text(func(r vmRef) string { return r.vm.Name })},
		{"STATUS", func(_ *Model, r vmRef) string { return r.vm.Status }, text(func(r vmRef) string { return r.vm.Status })},
		{"HOST", func(_ *Model, r vmRef) string {
			if r.vm.MigratingTo != "" {
				return r.vm.Host + "⇢" + r.vm.MigratingTo
			}
			return firstOr(r.vm.Host, "–")
		}, text(func(r vmRef) string { return r.vm.Host })},
		{"VCPU", func(_ *Model, r vmRef) string { return vcpuText(r.vm.VCPUs) }, num(func(r vmRef) float64 { return float64(r.vm.VCPUs) })},
		{"MEMORY", func(_ *Model, r vmRef) string { return gibText(r.vm.MemoryGiB) }, num(func(r vmRef) float64 { return r.vm.MemoryGiB })},
		{"CPU", func(_ *Model, r vmRef) string { return pctText(r.vm.CPU) }, num(func(r vmRef) float64 { return ratio(r.vm.CPU) })},
		{"MEM", func(_ *Model, r vmRef) string { return pctText(r.vm.Mem) }, num(func(r vmRef) float64 { return ratio(r.vm.Mem) })},
		{"L-CPU", func(_ *Model, r vmRef) string { return absText(r.vm.LauncherCPU, "cores") }, num(func(r vmRef) float64 { return used(r.vm.LauncherCPU) })},
		{"L-MEM", func(_ *Model, r vmRef) string { return absText(r.vm.LauncherMem, "GiB") }, num(func(r vmRef) float64 { return used(r.vm.LauncherMem) })},
		{"AGE", func(m *Model, r vmRef) string { return ageText(r.vm.Created, m.clock()) }, num(func(r vmRef) float64 { return -float64(r.vm.Created.Unix()) })},
	}
}

func firstOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// vmRows is every observed VM matching the filter, in the chosen order (ties by
// cluster, namespace, name).
func (m *Model) vmRows() []vmRef {
	var rows []vmRef
	terms := strings.Fields(strings.ToLower(m.topo.filter))
	cols := vmColumns()
	for i := range m.topo.snap.Clusters {
		c := &m.topo.snap.Clusters[i]
		for _, v := range c.VMs {
			r := vmRef{c, v}
			hay := strings.ToLower(strings.Join([]string{clusterDisplayName(*c), v.Namespace, v.Name, v.Status, v.Host, v.MigratingTo}, " "))
			if !slices.ContainsFunc(terms, func(term string) bool { return !strings.Contains(hay, term) }) {
				rows = append(rows, r)
			}
		}
	}
	sortCol := cols[min(m.topo.sortCol, len(cols)-1)]
	slices.SortStableFunc(rows, func(a, b vmRef) int {
		o := sortCol.order(a, b)
		if m.topo.sortDesc {
			o = -o
		}
		return cmp.Or(o, cmp.Compare(clusterDisplayName(*a.cluster), clusterDisplayName(*b.cluster)),
			cmp.Compare(a.vm.Namespace, b.vm.Namespace), cmp.Compare(a.vm.Name, b.vm.Name))
	})
	return rows
}

func (m *Model) vmTableLines() []string {
	t := m.topoTheme()
	width := m.topoW()
	rows := m.vmRows()
	cols := vmColumns()
	arrow := "↑"
	if m.topo.sortDesc {
		arrow = "↓"
	}
	summary := fmt.Sprintf("  read-only observation  ·  %d of %s  ·  sort %s %s", len(rows), plural(m.vmCount(), "VM"), cols[m.topo.sortCol].title, arrow)
	if m.topo.filter != "" || m.topo.filtering {
		cursor := ""
		if m.topo.filtering {
			cursor = "▌"
		}
		summary += "  ·  filter " + safe(m.topo.filter) + cursor
	}
	tag := lipgloss.NewStyle().Bold(true).Padding(0, 1).Foreground(t.pick("#eafff2", "#06220f")).Background(t.pick("#047857", "#54d08a")).Render("LIVE")
	out := []string{fit(tag+t.style("muted").Render(summary), width)}
	for _, c := range m.topo.snap.Clusters {
		state := kubeVirtLabel(c.KubeVirt)
		if c.KubeVirt == topology.KubeVirtLive {
			state = fmt.Sprintf("%s · VM metrics %s · launcher %s", plural(len(c.VMs), "VM"), feedText(c.Guest), feedText(c.Launcher))
		} else if c.KubeVirtNote != "" {
			state += " · " + c.KubeVirtNote
		}
		if len(c.Nodes) == 0 && c.Watch != topology.WatchLive {
			state = strings.ToLower(string(c.Watch)) + " · " + c.Note
		}
		out = append(out, t.style("muted").Render(fit(safe(clusterDisplayName(c)+": "+state), width)))
	}
	out = append(out, "")
	if m.topo.menu {
		out = append(out, t.style("accent").Render("Sort by")+t.style("muted").Render("   ↑ ↓ choose · Enter apply · d direction · Esc close"))
		for i, c := range cols {
			lead := "   "
			if i == m.topo.menuIndex {
				lead = " › "
			}
			out = append(out, lead+c.title)
		}
		return out
	}
	// Column widths fit the observed values; the view starts at the column offset
	// with NAME kept in front.
	widths := make([]int, len(cols))
	for i, c := range cols {
		widths[i] = len(c.title)
		for _, r := range rows {
			widths[i] = max(widths[i], ansi.StringWidth(safe(c.value(m, r))))
		}
		widths[i] = min(widths[i], 40)
	}
	var visible, others []int
	for i := range cols {
		visible = append(visible, i)
		if i != vmNameCol {
			others = append(others, i)
		}
	}
	if off := m.topo.colOffset; off > 0 { // ← → scroll the columns; NAME stays in front
		visible = append([]int{vmNameCol}, others[min(off, len(others)-1):]...)
	}
	render := func(get func(i int) string) string {
		var parts []string
		for _, i := range visible {
			parts = append(parts, cell(get(i), widths[i]))
		}
		return strings.Join(parts, "  ")
	}
	out = append(out, t.style("muted").Render(fit("    "+render(func(i int) string { return cols[i].title }), width)))
	if len(rows) == 0 {
		msg := "No virtual machines observed."
		if m.topo.filter != "" {
			msg = "No virtual machines match the filter."
		}
		return append(out, t.style("muted").Render(msg))
	}
	for _, r := range rows {
		glyph, role := vmGlyph(r.vm)
		line := render(func(i int) string { return cols[i].value(m, r) })
		lead := "  "
		k := vmKey(*r.cluster, r.vm)
		if m.topo.sel.cluster == k.cluster && m.topo.sel.ns == k.ns && m.topo.sel.name == k.name && !m.sidebarFocused() {
			lead = selMarker + " "
			out = append(out, lead+t.style(role).Render(glyph)+" "+lipgloss.NewStyle().Reverse(true).Render(fit(line, width-4)))
			continue
		}
		out = append(out, lead+t.style(role).Render(glyph)+" "+fit(line, width-4))
	}
	return append(out, "", t.style("muted").Render(fit("CPU MEM = guest utilization (KubeVirt) · L-CPU L-MEM = virt-launcher Pod usage, not guest · ~ stale · – unavailable", width)))
}

// ----- details -----

func (m *Model) vmDetailLines() []string {
	t := m.topoTheme()
	width := m.topoW()
	head := t.style("accent").Render("VIRTUAL MACHINE")
	ref, ok := m.findVM(m.topo.sel)
	if !ok {
		return []string{head, "", t.style("muted").Render("This VM is no longer observed (deleted, or its cluster disconnected). Esc returns.")}
	}
	c, v := ref.cluster, ref.vm
	kind := "VirtualMachine"
	if v.Standalone {
		kind = "VirtualMachineInstance (standalone)"
	}
	glyph, role := vmGlyph(v)
	row := func(label, value string) string {
		return t.style("muted").Render(cell(label, 18)) + fit(safe(value), max(4, width-18))
	}
	yes := func(b bool) string { return map[bool]string{true: "yes", false: "no"}[b] }
	out := []string{
		head + "  " + t.style("accent").Render(fit(safe(fmt.Sprintf("%s  ›  %s/%s", clusterDisplayName(*c), v.Namespace, v.Name)), width-18)), "",
		t.style(role).Render(glyph) + " " + t.style(role).Render(safe(v.Status)) + t.style("muted").Render("   "+kind), "",
		t.style("accent").Render("Lifecycle"),
		row("Ready", yes(v.Ready)),
		row("Run strategy", firstOr(v.RunStrategy, "–")),
		row("Age", ageText(v.Created, m.clock())),
		row("Guest agent", yes(v.GuestAgent)),
	}
	if v.Reason != "" {
		out = append(out, row("Reason", v.Reason))
	}
	host := firstOr(v.Host, "not placed")
	out = append(out, "", t.style("accent").Render("Placement"), row("Host", host))
	if v.MigratingTo != "" {
		out = append(out, row("Live migration", v.Host+" ⇢ "+v.MigratingTo+" (in progress)"))
	}
	out = append(out, row("Launcher Pod", firstOr(v.Launcher, "–")), row("VM UID", v.UID), row("VMI UID", firstOr(v.VMIUID, "– (no instance)")))

	out = append(out, "", t.style("accent").Render("Configured"),
		row("vCPUs", vcpuText(v.VCPUs)), row("Memory", gibText(v.MemoryGiB)))
	if v.Instancetype != "" {
		out = append(out, row("Instancetype", v.Instancetype))
	}

	out = append(out, "", t.style("accent").Render("Guest utilization")+t.style("muted").Render("  KubeVirt virt-handler · "+feedText(c.Guest)))
	if v.CPU.Allocatable > 0 && v.CPU.State != topology.FeedAbsent {
		out = append(out, row("CPU", fmt.Sprintf("%s  (%.2f of %.0f vCPUs)", pctText(v.CPU), v.CPU.Used, v.CPU.Allocatable)))
	} else {
		out = append(out, row("CPU", "– "+m.guestWhy(*c, v)))
	}
	if v.Mem.Allocatable > 0 && v.Mem.State != topology.FeedAbsent {
		out = append(out, row("Memory", fmt.Sprintf("%s  (%s used of %s in the guest)", pctText(v.Mem), gibText(v.Mem.Used), gibText(v.Mem.Allocatable))))
	} else {
		out = append(out, row("Memory", "– "+m.guestWhy(*c, v)))
	}
	if v.ResidentGiB > 0 {
		out = append(out, row("Host memory (RSS)", gibText(v.ResidentGiB)+" held by the VM process on the host"))
	}

	out = append(out, "", t.style("accent").Render("Launcher Pod usage")+t.style("muted").Render("  metrics.k8s.io · "+feedText(c.Launcher)+" · not guest utilization"),
		row("CPU", withUnit(absText(v.LauncherCPU, "cores"), " cores")), row("Memory", absText(v.LauncherMem, "GiB")))

	if v.Host != "" {
		for _, n := range c.Nodes {
			if n.Name == v.Host {
				out = append(out, "", t.style("accent").Render("Host utilization")+t.style("muted").Render("  "+safe(n.Name)),
					inlineMeter("cpu", n.CPU, t, min(width, 48)), inlineMeter("mem", n.Mem, t, min(width, 48)))
			}
		}
	}
	return out
}

// guestWhy explains a missing guest value without inventing one.
func (m *Model) guestWhy(c topology.ClusterView, v topology.VM) string {
	switch {
	case v.Host == "":
		return "(not running)"
	case c.Guest == topology.FeedRestricted:
		return "(restricted: needs get pods/proxy on virt-handler)"
	case c.Guest == topology.FeedAbsent:
		return "(" + firstOr(c.GuestNote, "no virt-handler metrics") + ")"
	case v.CPU.State == topology.FeedAbsent && v.Mem.State == topology.FeedAbsent:
		return "(waiting for a second sample, or not reported)"
	}
	return "(not reported by the guest: needs the balloon driver)"
}

// ----- keys -----

// tableKey2 handles the :vms and :gpus tables; false means the key is not a
// table key.
func (m *Model) tableKey2(k string) bool {
	tp := m.topo
	if tp.filtering {
		switch k {
		case "esc":
			tp.filter, tp.filtering = "", false
		case "enter":
			tp.filtering = false
		case "backspace":
			if r := []rune(tp.filter); len(r) > 0 {
				tp.filter = string(r[:len(r)-1])
			}
		case "space":
			tp.filter += " "
		default:
			if r := []rune(k); len(r) == 1 && len(tp.filter) < 64 {
				tp.filter += k
			}
		}
		return true
	}
	if tp.menu {
		switch k {
		case "esc":
			tp.menu = false
		case "up", "k":
			tp.menuIndex = max(0, tp.menuIndex-1)
		case "down", "j":
			tp.menuIndex = min(m.tableColumnCount()-1, tp.menuIndex+1)
		case "d":
			tp.sortDesc = !tp.sortDesc
		case "enter", "space":
			tp.sortCol, tp.menu = tp.menuIndex, false
		}
		return true
	}
	keys := m.tableKeys()
	index := m.selectedRow()
	pick := func(i int) {
		if len(keys) > 0 {
			i = min(max(0, i), len(keys)-1)
			tp.sel, tp.follow = keys[i], true
		}
	}
	page := max(1, tp.height-4)
	switch k {
	case "/":
		tp.filtering = true
	case "s":
		tp.menu, tp.menuIndex = true, tp.sortCol
	case "up", "k":
		pick(index - 1)
	case "down", "j":
		pick(index + 1)
	case "pgup":
		pick(index - page)
	case "pgdown":
		pick(index + page)
	case "home":
		pick(0)
		m.scroll = 0
	case "end":
		pick(len(keys) - 1)
	case "left":
		tp.colOffset = max(0, tp.colOffset-1)
	case "right":
		tp.colOffset = min(m.tableColumnCount()-2, tp.colOffset+1)
	case "esc":
		if tp.filter != "" {
			tp.filter = ""
			return true
		}
		return false
	default:
		return false
	}
	return true
}

// selectVMByName re-selects a VM whose host changed (migration, start, stop).
func (m *Model) selectVMByName(groups []podGroup) bool {
	for _, g := range groups {
		if g.key.cluster == m.topo.sel.cluster && g.key.ns == m.topo.sel.ns && g.key.name == m.topo.sel.name {
			m.topo.sel = g.key
			return true
		}
	}
	return false
}

const (
	vmNameCol = 2
	vmMinCard = 48 // room for VM names of up to 30 columns beside CPU and MEM
)
