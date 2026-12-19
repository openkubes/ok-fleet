package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// The GPU views (:gpu-topology, :gpus) reuse the live membership, engine,
// navigation and card renderer. Items are kept semantically apart:
//   - advertised resources (ns "res"): what a node offers and what is allocated;
//   - physical GPUs (ns "gpu"): devices identified by DCGM or HAMi, with
//     measured utilization.
// An advertised count is never shown as a physical GPU, and an allocation is
// never shown as utilization.

const (
	gpuItem = "gpu"
	resItem = "res"
)

func newGPULiveSet(trusted []string) *liveSet {
	s := newLiveSet()
	s.open = func(t topology.Target) (topology.Source, error) {
		return topology.NewGPULiveSource([]topology.Target{t}, trusted)
	}
	return s
}

// SetGPUMetricsNamespaces sets namespaces the user explicitly trusts for GPU
// exporters (in addition to GPU Operator installations).
func (m *Model) SetGPUMetricsNamespaces(ns []string) { m.gpuTrusted = slices.Clone(ns) }

// launchGPUs opens the GPU table (:gpus) or the GPU topology (:gpu-topology).
func (m *Model) launchGPUs(table bool) tea.Cmd {
	m.enterLiveTopology(newGPULiveSet(m.gpuTrusted))
	m.topo.gpu, m.topo.table = true, table
	m.syncLive()
	return nil
}

type gpuRow struct {
	key     groupKey
	cluster *topology.ClusterView
	host    *topology.GPUHost
	gpu     *topology.PhysicalGPU
	res     *topology.GPUResource
}

// gpuItems lists a cluster's GPU items: per host, physical GPUs, then
// advertised resources.
func gpuItems(c *topology.ClusterView) []gpuRow {
	var out []gpuRow
	for hi := range c.GPUHosts {
		h := &c.GPUHosts[hi]
		for gi := range h.GPUs {
			out = append(out, gpuRow{key: groupKey{cluster: c.ID, node: h.Node, ns: gpuItem, name: h.GPUs[gi].UUID}, cluster: c, host: h, gpu: &h.GPUs[gi]})
		}
		for ri := range h.Resources {
			out = append(out, gpuRow{key: groupKey{cluster: c.ID, node: h.Node, ns: resItem, name: h.Resources[ri].Name}, cluster: c, host: h, res: &h.Resources[ri]})
		}
	}
	return out
}

func gpuGroups(snap topology.Snapshot) []podGroup {
	var out []podGroup
	for i := range snap.Clusters {
		for _, r := range gpuItems(&snap.Clusters[i]) {
			out = append(out, podGroup{key: r.key, kind: r.key.ns})
		}
	}
	return out
}

func (m *Model) findGPU(k groupKey) (gpuRow, bool) {
	for i := range m.topo.snap.Clusters {
		if m.topo.snap.Clusters[i].ID != k.cluster {
			continue
		}
		for _, r := range gpuItems(&m.topo.snap.Clusters[i]) {
			if r.key == k {
				return r, true
			}
		}
	}
	return gpuRow{}, false
}

func (m *Model) gpuSummary() string {
	physical, resources := 0, 0
	for _, c := range m.topo.snap.Clusters {
		for _, h := range c.GPUHosts {
			physical += len(h.GPUs)
			resources += len(h.Resources)
		}
	}
	return fmt.Sprintf("%s · %s", plural(physical, "identified GPU"), plural(resources, "advertised resource"))
}

// ----- values -----

func (r gpuRow) item() string {
	if r.gpu != nil {
		if r.gpu.Index != "" {
			return "GPU " + r.gpu.Index
		}
		return shortUUID(r.gpu.UUID)
	}
	return r.res.Name
}

func shortUUID(u string) string {
	if len(u) > 13 {
		return u[:13] + "…"
	}
	return u
}

func (r gpuRow) kind() string {
	if r.gpu != nil {
		return "physical (" + strings.Join(r.gpu.Sources, "+") + ")"
	}
	return "advertised " + string(r.res.Kind)
}

func (r gpuRow) model() string {
	if r.gpu != nil {
		return firstOr(r.gpu.Model, "–")
	}
	if r.res.Kind == topology.ResGPU || r.res.Kind == topology.ResShared {
		return firstOr(r.host.Labels["nvidia.com/gpu.product"], "–")
	}
	return "–"
}

func (r gpuRow) alloc() string {
	if r.gpu != nil {
		if len(r.gpu.Shares) > 0 {
			return plural(len(r.gpu.Shares), "share")
		}
		return "–"
	}
	if r.res.Allocatable == 0 && r.res.Capacity == 0 {
		return fmt.Sprintf("%d/–", r.res.Allocated)
	}
	return fmt.Sprintf("%d/%d", r.res.Allocated, r.res.Allocatable)
}

func (r gpuRow) consumers() []topology.GPUConsumer {
	if r.res == nil {
		return nil
	}
	var out []topology.GPUConsumer
	for _, c := range r.host.Consumers {
		if c.Requests[r.res.Name] > 0 {
			out = append(out, c)
		}
	}
	return out
}

func (r gpuRow) consumerCount() int {
	if r.gpu != nil {
		return max(len(r.gpu.Shares), len(r.gpu.Observed))
	}
	return len(r.consumers())
}

func vramText(mt topology.Meter) string {
	switch mt.State {
	case topology.FeedFresh:
		return fmt.Sprintf("%.1f/%.0fGi", mt.Used, mt.Allocatable)
	case topology.FeedStale:
		return fmt.Sprintf("~%.1f/%.0fGi", mt.Used, mt.Allocatable)
	}
	return "–"
}

// measured renders a DCGM scalar with its sample's freshness: "~" when stale,
// "–" when not measured.
func (r gpuRow) measured(has bool, format string, v float64) string {
	if r.gpu == nil || !has {
		return "–"
	}
	switch r.gpu.Measured {
	case topology.FeedFresh:
		return fmt.Sprintf(format, v)
	case topology.FeedStale:
		return "~" + fmt.Sprintf(format, v)
	}
	return "–"
}

func (r gpuRow) temp() string {
	return r.measured(r.gpu != nil && r.gpu.HasTemp, "%.0f°C", tempOf(r.gpu))
}

func (r gpuRow) power() string {
	return r.measured(r.gpu != nil && r.gpu.HasPower, "%.0fW", powerOf(r.gpu))
}

func tempOf(g *topology.PhysicalGPU) float64 {
	if g == nil {
		return 0
	}
	return g.TempC
}

func powerOf(g *topology.PhysicalGPU) float64 {
	if g == nil {
		return 0
	}
	return g.PowerW
}

func (r gpuRow) util() topology.Meter {
	if r.gpu == nil {
		return topology.Meter{State: topology.FeedAbsent}
	}
	return r.gpu.Util
}

func (r gpuRow) mem() topology.Meter {
	if r.gpu == nil {
		return topology.Meter{State: topology.FeedAbsent}
	}
	return r.gpu.Mem
}

func gpuGlyph(r gpuRow) (string, string) {
	switch {
	case r.gpu != nil && r.gpu.Healthy == "no":
		return "!", "failed"
	case r.gpu != nil && r.gpu.Util.State == topology.FeedFresh:
		return "●", "ready"
	case r.gpu != nil:
		return "◌", "muted"
	case r.res.Allocated > r.res.Allocatable && r.res.Allocatable > 0:
		return "!", "failed"
	case r.res.Allocated > 0:
		return "●", "ready"
	}
	return "○", "dim"
}

// ----- topology -----

func (m *Model) gpuCluster(c topology.ClusterView, t topoTheme, width int) []string {
	header := fit(t.style("accent").Render(safe(clusterDisplayName(c)))+"  "+m.watchBadge(c, t), width)
	header += strings.Repeat(" ", max(0, width-ansi.StringWidth(header)))
	if len(c.Nodes) == 0 && c.Watch != topology.WatchLive {
		return []string{header, m.statusCard(c, t, cardLayout(width))}
	}
	lines := []string{header, t.style("muted").Render(fit(fmt.Sprintf("DCGM %s · HAMi %s", feedText(c.DCGM), feedText(c.HAMi)), width))}
	for _, note := range []string{c.DCGMNote, c.HAMiNote} {
		if note != "" {
			lines = append(lines, t.style("muted").Render(fit(safe(note), width)))
		}
	}
	if len(c.GPUHosts) == 0 {
		msg := "no GPU resources advertised"
		if c.Sync == topology.SyncSyncing || c.Sync == "" && c.Watch != topology.WatchLive {
			msg = "syncing…"
		}
		return append(lines, m.card(t.style("muted").Render(msg), m.borderColor(t), cardLayout(width)))
	}
	perRow := max(1, (width+liveGap)/(vmMinCard+liveGap))
	cardWidth, _ := fitColumns(width, min(perRow, len(c.GPUHosts)), 0)
	L := cardLayout(cardWidth)
	cards := make([]string, 0, len(c.GPUHosts))
	for i := range c.GPUHosts {
		cards = append(cards, m.gpuHostCard(&c, &c.GPUHosts[i], t, L))
	}
	return append(lines, joinColumns(cards, width, liveGap)...)
}

func (m *Model) gpuHostCard(c *topology.ClusterView, h *topology.GPUHost, t topoTheme, L topoLayout) string {
	status, role := "ready", "ready"
	if !h.Ready {
		status, role = "not ready", "failed"
	}
	lines := []string{t.style("accent").Render(fit(safe(h.Node), max(4, L.text-len(status)-2))) + "  " + t.style(role).Render(status)}
	lines = append(lines, m.nodeMeterLines(topology.Node{Name: h.Node, CPU: h.CPU, Mem: h.Mem}, t, L)...)
	if p := h.Labels["nvidia.com/gpu.product"]; p != "" {
		info := "label: " + p
		if mem := h.Labels["nvidia.com/gpu.memory"]; mem != "" {
			info += " · " + mem + " MiB"
		}
		if rep := h.Labels["nvidia.com/gpu.replicas"]; rep != "" && rep != "1" {
			info += " · " + rep + " replicas"
		}
		lines = append(lines, t.style("muted").Render(fit(safe(info), L.text)))
	}
	rows := gpuItems(c)
	section := func(title string, physical bool) {
		first := true
		for _, r := range rows {
			if r.host != h || (r.gpu != nil) != physical {
				continue
			}
			if first {
				lines = append(lines, t.style("muted").Render(title))
				first = false
			}
			lines = append(lines, m.gpuLine(r, t, L.text))
		}
	}
	section("physical GPUs                  UTIL   VRAM", true)
	section("advertised resources                ALLOC", false)
	if len(h.Consumers) > 0 {
		lines = append(lines, t.style("muted").Render("allocated to"))
		for _, con := range h.Consumers {
			who := nsName(con.Namespace, con.Pod)
			if con.VM != "" {
				who = "VM " + con.VM
			}
			var req []string
			for k, v := range con.Requests {
				req = append(req, fmt.Sprintf("%s×%d", strings.TrimPrefix(k, "nvidia.com/"), v))
			}
			slices.Sort(req)
			lines = append(lines, "    "+t.style("muted").Render(fit(safe(who+"  "+strings.Join(req, " ")), L.text-4)))
		}
	}
	if h.Unverified > 0 {
		lines = append(lines, t.style("failed").Render(fit(fmt.Sprintf("%d HAMi allocation(s) name unregistered GPUs: ignored", h.Unverified), L.text)))
	}
	return m.card(strings.Join(lines, "\n"), m.borderColor(t), L)
}

func nsName(ns, name string) string { return ns + "/" + name }

func (m *Model) gpuLine(r gpuRow, t topoTheme, width int) string {
	glyph, role := gpuGlyph(r)
	name := r.item()
	right := r.alloc()
	if r.gpu != nil {
		name += " " + r.model()
		right = fmt.Sprintf("%5s %9s", pctText(r.util()), vramText(r.mem()))
	} else {
		name += " (" + string(r.res.Kind) + ")"
	}
	lead := "  "
	selected := m.topo.sel == r.key && !m.sidebarFocused()
	if selected {
		lead = selMarker + " "
	}
	room := max(4, width-ansi.StringWidth(lead)-2-ansi.StringWidth(right)-1)
	name = fit(safe(name), room)
	pad := strings.Repeat(" ", max(1, room-ansi.StringWidth(name)+1))
	styled := t.style("accent").Render(name)
	if selected {
		styled = lipgloss.NewStyle().Reverse(true).Render(name)
	}
	return lead + t.style(role).Render(glyph) + " " + styled + pad + t.style("muted").Render(right)
}

func (m *Model) gpuLegend(t topoTheme) string {
	return t.style("ready").Render("● measured / allocated") + "  " + t.style("muted").Render("◌ identified, no measurement") + "  " +
		t.style("dim").Render("○ free") + "  " + t.style("failed").Render("! unhealthy") + "  " +
		t.style("muted").Render("UTIL VRAM = physical GPU (DCGM) · ALLOC = scheduled requests, not utilization · ~ stale · – unavailable")
}

// ----- table (:gpus) -----

type gpuColumn struct {
	title string
	value func(r gpuRow) string
	order func(a, b gpuRow) int
}

func gpuColumns() []gpuColumn {
	text := func(f func(gpuRow) string) func(a, b gpuRow) int {
		return func(a, b gpuRow) int { return cmp.Compare(f(a), f(b)) }
	}
	ratio := func(f func(gpuRow) topology.Meter) func(a, b gpuRow) int {
		v := func(r gpuRow) float64 {
			mt := f(r)
			if mt.State != topology.FeedFresh || mt.Allocatable <= 0 {
				return -1
			}
			return mt.Used / mt.Allocatable
		}
		return func(a, b gpuRow) int { return cmp.Compare(v(a), v(b)) }
	}
	return []gpuColumn{
		{"CLUSTER", func(r gpuRow) string { return clusterDisplayName(*r.cluster) }, text(func(r gpuRow) string { return clusterDisplayName(*r.cluster) })},
		{"HOST", func(r gpuRow) string { return r.host.Node }, text(func(r gpuRow) string { return r.host.Node })},
		{"ITEM", gpuRow.item, text(gpuRow.item)},
		{"KIND", gpuRow.kind, text(gpuRow.kind)},
		{"MODEL", gpuRow.model, text(gpuRow.model)},
		{"ALLOC", gpuRow.alloc, text(gpuRow.alloc)},
		{"CONSUMERS", func(r gpuRow) string { return fmt.Sprint(r.consumerCount()) }, func(a, b gpuRow) int { return cmp.Compare(a.consumerCount(), b.consumerCount()) }},
		{"UTIL", func(r gpuRow) string { return pctText(r.util()) }, ratio(gpuRow.util)},
		{"VRAM", func(r gpuRow) string { return vramText(r.mem()) }, ratio(gpuRow.mem)},
		{"TEMP", gpuRow.temp, text(gpuRow.temp)},
		{"POWER", gpuRow.power, text(gpuRow.power)},
	}
}

func (m *Model) gpuRows() []gpuRow {
	var rows []gpuRow
	terms := strings.Fields(strings.ToLower(m.topo.filter))
	for i := range m.topo.snap.Clusters {
		for _, r := range gpuItems(&m.topo.snap.Clusters[i]) {
			hay := strings.ToLower(strings.Join([]string{clusterDisplayName(*r.cluster), r.host.Node, r.item(), r.kind(), r.model(),
				func() string {
					if r.gpu != nil {
						return r.gpu.UUID
					}
					return ""
				}()}, " "))
			if !slices.ContainsFunc(terms, func(term string) bool { return !strings.Contains(hay, term) }) {
				rows = append(rows, r)
			}
		}
	}
	cols := gpuColumns()
	col := cols[min(m.topo.sortCol, len(cols)-1)]
	slices.SortStableFunc(rows, func(a, b gpuRow) int {
		o := col.order(a, b)
		if m.topo.sortDesc {
			o = -o
		}
		return cmp.Or(o, cmp.Compare(clusterDisplayName(*a.cluster), clusterDisplayName(*b.cluster)),
			cmp.Compare(a.host.Node, b.host.Node), cmp.Compare(a.key.ns, b.key.ns), cmp.Compare(a.key.name, b.key.name))
	})
	return rows
}

func (m *Model) gpuTableLines() []string {
	t := m.topoTheme()
	width := m.topoW()
	rows := m.gpuRows()
	cols := gpuColumns()
	arrow := map[bool]string{false: "↑", true: "↓"}[m.topo.sortDesc]
	total := len(gpuGroups(m.topo.snap))
	summary := fmt.Sprintf("  read-only observation  ·  %d of %s  ·  sort %s %s", len(rows), plural(total, "item"), cols[min(m.topo.sortCol, len(cols)-1)].title, arrow)
	if m.topo.filter != "" || m.topo.filtering {
		cursor := map[bool]string{true: "▌"}[m.topo.filtering]
		summary += "  ·  filter " + safe(m.topo.filter) + cursor
	}
	tag := lipgloss.NewStyle().Bold(true).Padding(0, 1).Foreground(t.pick("#eafff2", "#06220f")).Background(t.pick("#047857", "#54d08a")).Render("LIVE")
	out := []string{fit(tag+t.style("muted").Render(summary), width)}
	for _, c := range m.topo.snap.Clusters {
		state := fmt.Sprintf("%s · DCGM %s · HAMi %s", plural(len(c.GPUHosts), "GPU host"), feedText(c.DCGM), feedText(c.HAMi))
		if len(c.Nodes) == 0 && c.Watch != topology.WatchLive {
			state = strings.ToLower(string(c.Watch)) + " · " + c.Note
		}
		out = append(out, t.style("muted").Render(fit(safe(clusterDisplayName(c)+": "+state), width)))
	}
	out = append(out, "")
	if m.topo.menu {
		out = append(out, t.style("accent").Render("Sort by")+t.style("muted").Render("   ↑ ↓ choose · Enter apply · d direction · Esc close"))
		for i, c := range cols {
			lead := map[bool]string{true: " › ", false: "   "}[i == m.topo.menuIndex]
			out = append(out, lead+c.title)
		}
		return out
	}
	widths := make([]int, len(cols))
	for i, c := range cols {
		widths[i] = len(c.title)
		for _, r := range rows {
			widths[i] = max(widths[i], ansi.StringWidth(safe(c.value(r))))
		}
		widths[i] = min(widths[i], 40)
	}
	const itemCol = 2
	var visible, others []int
	for i := range cols {
		visible = append(visible, i)
		if i != itemCol {
			others = append(others, i)
		}
	}
	if off := m.topo.colOffset; off > 0 {
		visible = append([]int{itemCol}, others[min(off, len(others)-1):]...)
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
		msg := "No GPU resources or GPUs observed."
		if m.topo.filter != "" {
			msg = "No GPU items match the filter."
		}
		return append(out, t.style("muted").Render(msg))
	}
	for _, r := range rows {
		glyph, role := gpuGlyph(r)
		line := render(func(i int) string { return cols[i].value(r) })
		if m.topo.sel == r.key && !m.sidebarFocused() {
			out = append(out, selMarker+" "+t.style(role).Render(glyph)+" "+lipgloss.NewStyle().Reverse(true).Render(fit(line, width-4)))
			continue
		}
		out = append(out, "  "+t.style(role).Render(glyph)+" "+fit(line, width-4))
	}
	return append(out, "", t.style("muted").Render(fit("advertised = node resources (ALLOC: scheduled requests / allocatable) · physical = identified by DCGM or HAMi (UTIL VRAM TEMP POWER: measured) · ~ stale · – unavailable", width)))
}

// ----- details -----

func (m *Model) gpuDetailLines() []string {
	t := m.topoTheme()
	width := m.topoW()
	head := t.style("accent").Render("GPU")
	r, ok := m.findGPU(m.topo.sel)
	if !ok {
		return []string{head, "", t.style("muted").Render("This GPU item is no longer observed (removed, or its cluster disconnected). Esc returns.")}
	}
	row := func(label, value string) string {
		return t.style("muted").Render(cell(label, 20)) + fit(safe(value), max(4, width-20))
	}
	glyph, role := gpuGlyph(r)
	out := []string{
		head + "  " + t.style("accent").Render(fit(safe(fmt.Sprintf("%s  ›  %s  ›  %s", clusterDisplayName(*r.cluster), r.host.Node, r.item())), width-6)), "",
		t.style(role).Render(glyph) + " " + t.style("muted").Render(r.kind()), "",
	}
	if r.res != nil {
		res := r.res
		out = append(out, t.style("accent").Render("Advertised resource")+t.style("muted").Render("  node status · scheduling facts, not utilization"),
			row("Resource", res.Name), row("Kind", string(res.Kind)),
			row("Capacity", fmt.Sprint(res.Capacity)), row("Allocatable", fmt.Sprint(res.Allocatable)),
			row("Allocated", fmt.Sprintf("%d (sum of scheduled, unfinished Pod requests)", res.Allocated)))
		if res.Allocatable > 0 {
			out = append(out, row("Free", fmt.Sprint(max(0, res.Allocatable-res.Allocated))))
		}
		if len(r.host.Labels) > 0 {
			out = append(out, "", t.style("accent").Render("Node GPU labels")+t.style("muted").Render("  GPU feature discovery"))
			keys := make([]string, 0, len(r.host.Labels))
			for k := range r.host.Labels {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				out = append(out, row(strings.TrimPrefix(k, "nvidia.com/"), r.host.Labels[k]))
			}
		}
		out = append(out, "", t.style("accent").Render("Allocated to"))
		cons := r.consumers()
		if len(cons) == 0 {
			out = append(out, t.style("muted").Render("no scheduled Pod requests this resource"))
		}
		for _, c := range cons {
			who := "Pod " + nsName(c.Namespace, c.Pod)
			if c.VM != "" {
				who = "VM " + c.VM + "  (launcher " + c.Pod + ")"
			}
			phase := string(c.Phase)
			if c.Terminating {
				phase = "Terminating"
			}
			out = append(out, row(fmt.Sprintf("× %d", c.Requests[res.Name]), who+"  "+phase))
		}
		return out
	}
	g := r.gpu
	out = append(out, t.style("accent").Render("Identity"),
		row("UUID", g.UUID), row("Model", firstOr(g.Model, "–")), row("Index", firstOr(g.Index, "–")),
		row("Identified by", strings.Join(g.Sources, ", ")))
	if g.MemoryMiB > 0 {
		out = append(out, row("Memory", fmt.Sprintf("%.0f MiB", g.MemoryMiB)))
	}
	if g.Healthy != "" {
		out = append(out, row("Healthy (HAMi)", g.Healthy))
	}
	out = append(out, "", t.style("accent").Render("Physical utilization")+t.style("muted").Render("  DCGM · "+feedText(r.cluster.DCGM)))
	if g.Util.State == topology.FeedAbsent && g.Mem.State == topology.FeedAbsent {
		out = append(out, t.style("muted").Render("– "+firstOr(r.cluster.DCGMNote, "no DCGM measurement for this GPU")))
	} else {
		out = append(out, row("GPU utilization", pctText(g.Util)), row("VRAM", vramText(g.Mem)), row("Temperature", r.temp()), row("Power", r.power()))
	}
	for _, mi := range g.MIG {
		out = append(out, row("MIG "+mi.ID+" "+mi.Profile, pctText(mi.Util)+" (instance utilization)"))
	}
	if len(g.Observed) > 0 {
		out = append(out, row("Workloads (DCGM)", strings.Join(g.Observed, ", ")))
	}
	if contains(g.Sources, "HAMi") {
		out = append(out, "", t.style("accent").Render("Virtual GPU shares")+t.style("muted").Render("  HAMi allocations · monitor "+feedText(r.cluster.HAMi)),
			row("Split / cores", fmt.Sprintf("%d slots · %d%% cores", g.HAMiSlots, g.HAMiCores)))
		if len(g.Shares) == 0 {
			out = append(out, t.style("muted").Render("no HAMi allocations on this GPU"))
		}
		for _, s := range g.Shares {
			out = append(out, row(nsName(s.Namespace, s.Pod)+" "+s.ContainerName, fmt.Sprintf("allocated %d MiB · %d%% cores · used %s · virtual util %s",
				s.MemMiB, s.Cores, vramText(s.MemUsed), pctText(s.Util))))
		}
	}
	return out
}

func contains(list []string, s string) bool { return slices.Contains(list, s) }
