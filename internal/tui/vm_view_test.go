package tui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/topology"
)

func meter(used, alloc float64, state topology.FeedState) topology.Meter {
	return topology.Meter{Used: used, Allocatable: alloc, State: state}
}

func runningVM(ns, name, host string, cpu, mem topology.Meter) topology.VM {
	return topology.VM{Namespace: ns, Name: name, UID: "uid-" + name, VMIUID: "vmi-" + name, Status: "Running", Ready: true,
		Host: host, VCPUs: 2, MemoryGiB: 4, GuestAgent: true, Launcher: "virt-launcher-" + name + "-x",
		Created: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), CPU: cpu, Mem: mem,
		LauncherCPU: meter(0.12, 0, topology.FeedFresh), LauncherMem: meter(4.3, 0, topology.FeedFresh)}
}

// kvCluster is a generic KubeVirt cluster: two hosts, running VMs on both, one
// live migration, one stopped VM.
func kvCluster(name string) topology.ClusterView {
	fresh := topology.FeedFresh
	host := func(n string) topology.Node {
		return topology.Node{Name: n, Ready: true, CPU: meter(4, 16, fresh), Mem: meter(40, 125, fresh)}
	}
	mig := runningVM("ops", "mover", name+"-h1", meter(0.5, 2, fresh), meter(1, 4, fresh))
	mig.Status, mig.MigratingTo = "Migrating", name+"-h2"
	return topology.ClusterView{
		ID: fleet.ID{Source: name, Context: name}, Name: name, Watch: topology.WatchLive, Sync: topology.SyncSynced,
		Metrics: fresh, KubeVirt: topology.KubeVirtLive, Guest: fresh, Launcher: fresh,
		Nodes: []topology.Node{host(name + "-h1"), host(name + "-h2")},
		VMs: []topology.VM{
			runningVM("a", "web", name+"-h1", meter(0.74, 2, fresh), meter(3, 4, fresh)),
			runningVM("a", "db", name+"-h2", meter(1.5, 2, topology.FeedStale), meter(0, 0, topology.FeedAbsent)),
			mig,
			{Namespace: "b", Name: "idle", UID: "uid-idle", Status: "Stopped", RunStrategy: "Halted", VCPUs: 1, MemoryGiB: 1},
		},
	}
}

func vmModel(t *testing.T, table bool, frames ...topology.Snapshot) (*Model, *topology.FixtureSource) {
	t.Helper()
	m := &Model{width: 200, height: 60, dark: true}
	src := topology.NewFixtureSource(topology.Scenario{Name: "vms", Frames: frames})
	m.enterLiveTopology(src)
	m.topo.vm, m.topo.table = true, table
	m.syncLive()
	return m, src
}

func plain(m *Model, w, h int) string { return ansi.Strip(strings.Join(m.topologyLines(w, h), "\n")) }

func TestVMTopologyShowsHostsVMsMigrationAndStoppedVMs(t *testing.T) {
	absent := topology.ClusterView{ID: fleet.ID{Source: "plain", Context: "plain"}, Name: "plain", Watch: topology.WatchLive,
		KubeVirt: topology.KubeVirtAbsent, KubeVirtNote: "kubevirt.io/v1 is not served",
		Nodes: []topology.Node{{Name: "plain-n1", Ready: true}}}
	denied := topology.ClusterView{ID: fleet.ID{Source: "rbac", Context: "rbac"}, Name: "rbac", Watch: topology.WatchLive,
		KubeVirt: topology.KubeVirtRestricted, KubeVirtNote: "RBAC denies list/watch of virtualmachines (kubevirt.io)",
		Nodes: []topology.Node{{Name: "rbac-n1", Ready: true}}}
	m, _ := vmModel(t, false, topology.Snapshot{Clusters: []topology.ClusterView{kvCluster("kv"), absent, denied}})
	f := plain(m, 200, 200)
	for _, want := range []string{"3 clusters", "4 VMs", "kv-h1", "kv-h2", "web", "db", "mover ⇢kv-h2", "not running · 1", "idle",
		"37%", "75%", "~75%", "VM metrics fresh", "KubeVirt not detected", "VM read restricted", "RBAC denies", "CPU MEM = guest utilization"} {
		if !strings.Contains(f, want) {
			t.Fatalf("VM topology missing %q\n%s", want, f)
		}
	}
	if strings.Count(f, "mover") != 1 {
		t.Fatalf("a migrating VM must be drawn exactly once\n%s", f)
	}
	if strings.Contains(f, "plain-n1") {
		t.Fatalf("a cluster without KubeVirt shows the explanation, not empty hosts\n%s", f)
	}
	// Host card: host utilization, then the VMs placed on it.
	if !strings.Contains(f, "cpu  25%") || !strings.Contains(f, "2 VMs · 4 vCPU · 8Gi configured") || !strings.Contains(f, "1 VM · 2 vCPU") {
		t.Fatalf("host summary missing\n%s", f)
	}
}

func TestVMTopologyLayoutIsResponsiveForAnyNumberOfClusters(t *testing.T) {
	header := regexp.MustCompile(`k(\d\d)  live`)
	for _, n := range []int{1, 2, 3, 4, 10} {
		var snap topology.Snapshot
		for i := range n {
			snap.Clusters = append(snap.Clusters, kvCluster(fmt.Sprintf("k%02d", i+1)))
		}
		for _, width := range []int{40, 60, 100, 140, 200, 300} {
			m, _ := vmModel(t, false, snap)
			perRow := min(n, max(1, (width+liveGap)/(vmMinCard+liveGap)))
			var order []string
			for _, line := range m.topologyLines(width, 5000) {
				p := ansi.Strip(line)
				if w := ansi.StringWidth(p); w > width {
					t.Fatalf("%d clusters at %d: line is %d wide: %q", n, width, w, p)
				}
				found := header.FindAllStringSubmatch(p, -1)
				if len(found) > perRow {
					t.Fatalf("%d clusters at %d: %d per row, max %d", n, width, len(found), perRow)
				}
				for _, f := range found {
					order = append(order, f[1])
				}
			}
			if len(order) != n {
				t.Fatalf("%d clusters at %d: rendered %v", n, width, order)
			}
			for i, id := range order {
				if id != fmt.Sprintf("%02d", i+1) {
					t.Fatalf("clusters out of fleet order: %v", order)
				}
			}
		}
	}
}

func TestVMTopologyKeyboardNavigationAndDetails(t *testing.T) {
	var snap topology.Snapshot
	for i := range 3 {
		snap.Clusters = append(snap.Clusters, kvCluster(fmt.Sprintf("k%d", i)))
	}
	m, _ := vmModel(t, false, snap)
	const w, h = 80, 20
	groups := m.liveGroups()
	if len(groups) != 12 || m.selectedGroup(groups) != 0 {
		t.Fatalf("groups = %d, selected %d", len(groups), m.selectedGroup(groups))
	}
	for i := 1; i < len(groups); i++ {
		m.topologyKey("down")
		if !strings.Contains(plain(m, w, h), selMarker) {
			t.Fatalf("selection hidden after %d steps", i)
		}
	}
	if g := m.liveGroups()[m.selectedGroup(m.liveGroups())]; g.key.name != "idle" || g.key.node != "" {
		t.Fatalf("the last VM is the last cluster's stopped VM, got %+v", g.key)
	}
	m.topologyKey("home")
	if m.selectedGroup(m.liveGroups()) != 0 || m.scroll != 0 {
		t.Fatal("Home selects the first VM and shows the top")
	}
	m.topologyKey("right") // next host
	if k := m.topo.sel; k.node != "k0-h2" {
		t.Fatalf("→ should move to the next host, got %+v", k)
	}
	m.topologyKey("end")
	m.topologyKey("pgup")
	if !strings.Contains(plain(m, w, h), selMarker) {
		t.Fatal("PgUp keeps a visible selection")
	}

	m.topologyKey("home")
	m.topologyKey("enter")
	d := plain(m, 120, 60)
	for _, want := range []string{"VIRTUAL MACHINE", "k0  ›  a/web", "Lifecycle", "Placement", "k0-h1", "Configured",
		"Guest utilization", "37%  (0.74 of 2 vCPUs)", "75%  (3Gi used of 4Gi in the guest)", "Launcher Pod usage",
		"not guest utilization", "0.12 cores", "Host utilization"} {
		if !strings.Contains(d, want) {
			t.Fatalf("details missing %q\n%s", want, d)
		}
	}
	m.topologyKey("esc")
	m.topologyKey("right") // db on k0-h2: stale CPU, memory not reported
	m.topologyKey("enter")
	d = plain(m, 120, 60)
	for _, want := range []string{"k0  ›  a/db", "k0-h2", "~75%", "not reported by the guest"} {
		if !strings.Contains(d, want) {
			t.Fatalf("details missing %q\n%s", want, d)
		}
	}
	m.topologyKey("esc")
	if m.topo.drill || m.screen != topologyScreen || !m.topo.vm {
		t.Fatal("Esc returns from the details to the VM topology")
	}
	m.topologyKey("v")
	if !m.topo.table {
		t.Fatal("v switches to the table")
	}
	m.topologyKey("esc")
	if m.screen == topologyScreen {
		t.Fatal("Esc leaves the VM view")
	}
}

func TestVMTableSortsFiltersAndOpensDetails(t *testing.T) {
	m, _ := vmModel(t, true, topology.Snapshot{Clusters: []topology.ClusterView{kvCluster("kv"), kvCluster("ok")}})
	f := plain(m, 200, 60)
	for _, want := range []string{"Virtual", "8 of 8 VMs", "sort CLUSTER ↑", "CLUSTER", "NAMESPACE", "NAME", "STATUS", "HOST", "VCPU", "MEMORY",
		"CPU", "MEM", "L-CPU", "L-MEM", "AGE", "kv-h1⇢kv-h2", "Stopped", "kv: 4 VMs · VM metrics fresh · launcher fresh",
		"L-CPU L-MEM = virt-launcher Pod usage, not guest"} {
		if want == "Virtual" {
			continue
		}
		if !strings.Contains(f, want) {
			t.Fatalf("table missing %q\n%s", want, f)
		}
	}
	rows := m.vmRows()
	if len(rows) != 8 || m.topo.sel.name != rows[0].vm.Name {
		t.Fatalf("table starts on its first row: %+v", m.topo.sel)
	}
	// Sort by guest CPU, descending: web (37%) first; stale and absent last.
	m.topologyKey("s")
	for range 7 { // CLUSTER → CPU
		m.topologyKey("down")
	}
	m.topologyKey("d")
	m.topologyKey("enter")
	rows = m.vmRows()
	if rows[0].vm.Name != "web" || rows[1].vm.Name != "web" || rows[len(rows)-1].vm.CPU.State == topology.FeedFresh {
		t.Fatalf("CPU sort: %s %s … %s", rows[0].vm.Name, rows[1].vm.Name, rows[len(rows)-1].vm.Name)
	}
	// Filter, typed through the real key path: q is text, not Quit.
	m.screen = topologyScreen
	m.key(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "ok mover" {
		if r == ' ' {
			m.key(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			continue
		}
		if cmd := m.key(tea.KeyPressMsg{Code: r, Text: string(r)}); cmd != nil {
			t.Fatalf("typing %q in the filter returned a command", r)
		}
	}
	m.key(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if m.topo.filter != "ok moverq" {
		t.Fatalf("filter = %q", m.topo.filter)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if rows = m.vmRows(); len(rows) != 1 || clusterDisplayName(*rows[0].cluster) != "ok" || rows[0].vm.Name != "mover" {
		t.Fatalf("filter rows = %d", len(rows))
	}
	m.topologyKey("home")
	m.topologyKey("enter")
	if d := plain(m, 120, 60); !strings.Contains(d, "Live migration") || !strings.Contains(d, "ok-h1 ⇢ ok-h2 (in progress)") {
		t.Fatalf("details of the migrating VM\n%s", d)
	}
	m.topologyKey("esc")
	m.topologyKey("esc") // clears the filter first
	if m.topo.filter != "" || m.screen != topologyScreen {
		t.Fatal("Esc clears the filter before leaving")
	}
	m.topologyKey("right")
	m.topologyKey("right")
	if f := plain(m, 200, 60); !strings.Contains(f, "  NAME") || strings.Contains(f, "CLUSTER ") && strings.Index(f, "NAME ") > strings.Index(f, "CLUSTER ") {
		t.Fatalf("→ scrolls columns with NAME kept in front\n%s", f)
	}
}

func TestVMViewsFollowDeletedCreatedAndMigratedVMs(t *testing.T) {
	first := kvCluster("kv")
	second := kvCluster("kv")
	second.VMs = second.VMs[1:]                                                                              // web deleted
	second.VMs[1].Host, second.VMs[1].MigratingTo, second.VMs[1].Status = "kv-h2", "", "Running"             // migration done
	second.VMs = append(second.VMs, runningVM("a", "fresh-vm", "kv-h1", topology.Meter{}, topology.Meter{})) // created
	m, src := vmModel(t, false, topology.Snapshot{Clusters: []topology.ClusterView{first}}, topology.Snapshot{Clusters: []topology.ClusterView{second}})

	for m.topo.sel.name != "mover" {
		m.topologyKey("down")
	}
	src.Advance()
	m.syncLive()
	if m.topo.sel.name != "mover" || m.topo.sel.node != "kv-h2" {
		t.Fatalf("the selection follows a migrated VM to its new host: %+v", m.topo.sel)
	}
	f := plain(m, 200, 200)
	if strings.Contains(f, " web ") || !strings.Contains(f, "fresh-vm") || strings.Contains(f, "⇢") {
		t.Fatalf("deleted VMs disappear, new VMs appear, finished migrations clear\n%s", f)
	}

	// Details of a VM that is deleted while open.
	m2, src2 := vmModel(t, false, topology.Snapshot{Clusters: []topology.ClusterView{first}}, topology.Snapshot{Clusters: []topology.ClusterView{second}})
	for m2.topo.sel.name != "web" {
		m2.topologyKey("down")
	}
	m2.topologyKey("enter")
	src2.Advance()
	m2.syncLive()
	if d := plain(m2, 120, 40); !strings.Contains(d, "no longer observed") {
		t.Fatalf("details of a deleted VM\n%s", d)
	}
}

func TestVMDetailsExplainRestrictedAndMissingMetrics(t *testing.T) {
	c := kvCluster("kv")
	c.Guest, c.GuestNote = topology.FeedRestricted, "VM metrics need the optional get pods/proxy read on virt-handler Pods"
	for i := range c.VMs {
		c.VMs[i].CPU, c.VMs[i].Mem = topology.Meter{State: topology.FeedAbsent}, topology.Meter{State: topology.FeedAbsent}
	}
	m, _ := vmModel(t, false, topology.Snapshot{Clusters: []topology.ClusterView{c}})
	f := plain(m, 200, 100)
	if !strings.Contains(f, "VM metrics restricted") || !strings.Contains(f, "get pods/proxy") || strings.Contains(f, "37%") {
		t.Fatalf("restricted guest metrics must be explicit and never filled in\n%s", f)
	}
	m.topologyKey("end") // the stopped VM: nothing to measure, no units on missing values
	m.topologyKey("enter")
	if d := plain(m, 140, 60); strings.Contains(d, "– cores") || !strings.Contains(d, "– (not running)") {
		t.Fatalf("stopped VM details\n%s", d)
	}
	m.topologyKey("esc")
	m.topologyKey("home")
	m.topologyKey("enter")
	d := plain(m, 140, 60)
	if !strings.Contains(d, "restricted: needs get pods/proxy") || !strings.Contains(d, "0.12 cores") || !strings.Contains(d, "not guest utilization") {
		t.Fatalf("details\n%s", d)
	}
}

func TestVMCommandsAndTitles(t *testing.T) {
	m := New(t.Context(), app.New(fleet.Inputs{}), "OpenKubes OK Fleet")
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	for _, c := range []struct{ cmd, title string }{{":vm-topology", "VM Topology"}, {":vms", "Virtual Machines"}, {":vm", "Virtual Machines"}} {
		view := runCommand(t, m, c.cmd)
		if m.screen != topologyScreen || m.topo == nil || !m.topo.vm || !strings.Contains(view, "OpenKubes OK Fleet  |  "+c.title) {
			t.Fatalf("%s: wrong view\n%s", c.cmd, view)
		}
		if !strings.Contains(view, "No connected clusters") {
			t.Fatalf("%s without clusters must show the notice\n%s", c.cmd, view)
		}
	}
	m.topologyKey("v")
	if m.vmTitle() != "VM Topology" || !strings.Contains(m.topologyFooter(), "v Table") {
		t.Fatal("v toggles to the VM topology")
	}
	m.Update(key(':'))
	if l := ansi.Strip(strings.Join(m.paletteLines(), "\n")); !strings.Contains(l, ":vm-topology  VM Topology") || !strings.Contains(l, ":vms") {
		t.Fatalf("palette must list the VM commands with full keys\n%s", l)
	}
}

// VM names up to 30 columns are shown in full on the host cards.
func TestVMCardsShowFullNames(t *testing.T) {
	c := kvCluster("kv")
	c.VMs[0].Name = "ok-ai-workers-qb4gh-4hr4g-abcd" // 30 columns
	for _, width := range []int{50, 120, 172, 300} {
		m, _ := vmModel(t, false, topology.Snapshot{Clusters: []topology.ClusterView{c}})
		if f := plain(m, width, 200); !strings.Contains(f, "ok-ai-workers-qb4gh-4hr4g-abcd") {
			t.Fatalf("width %d: name truncated\n%s", width, f)
		}
	}
}
