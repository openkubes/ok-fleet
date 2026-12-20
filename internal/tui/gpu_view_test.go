package tui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// gpuFixture is a generic simulated GPU cluster: a device-plugin-only host, a
// DCGM-measured host, a HAMi-shared host, a MIG host and a passthrough host.
func gpuFixture(name string) topology.ClusterView {
	fresh := topology.FeedFresh
	host := func(n string) topology.GPUHost {
		return topology.GPUHost{Node: name + "-" + n, Ready: true, CPU: meter(2, 16, fresh), Mem: meter(20, 64, fresh)}
	}
	dp := host("dp")
	dp.Resources = []topology.GPUResource{{Name: "nvidia.com/gpu", Kind: topology.ResGPU, Capacity: 1, Allocatable: 1, Allocated: 1}}
	dp.Consumers = []topology.GPUConsumer{{Namespace: "ai-services", Pod: "ollama-x", Requests: map[string]int64{"nvidia.com/gpu": 1}, Phase: topology.PhaseRunning}}

	dcgm := host("dcgm")
	dcgm.Labels = map[string]string{"nvidia.com/gpu.product": "NVIDIA-A10", "nvidia.com/gpu.memory": "23028"}
	dcgm.Resources = []topology.GPUResource{{Name: "nvidia.com/gpu", Kind: topology.ResGPU, Capacity: 1, Allocatable: 1}}
	dcgm.GPUs = []topology.PhysicalGPU{{UUID: "GPU-aaaa-1111-2222", Model: "NVIDIA A10", Index: "0", Sources: []string{"DCGM"},
		Util: meter(37, 100, fresh), Mem: meter(6, 22, fresh), TempC: 54, HasTemp: true, PowerW: 61.5, HasPower: true, Measured: fresh, Observed: []string{"ai/llm"}}}

	hami := host("hami")
	hami.Resources = []topology.GPUResource{{Name: "nvidia.com/gpu", Kind: topology.ResGPU, Capacity: 10, Allocatable: 10, Allocated: 1},
		{Name: "nvidia.com/gpumem", Kind: topology.ResHAMi, Capacity: 24576, Allocatable: 24576, Allocated: 3000}}
	hami.GPUs = []topology.PhysicalGPU{{UUID: "GPU-bbbb", Model: "NVIDIA-NVIDIA A10", Sources: []string{"HAMi"}, Healthy: "yes", HAMiSlots: 10, HAMiCores: 100,
		Util: topology.Meter{State: topology.FeedAbsent}, Mem: topology.Meter{State: topology.FeedAbsent},
		Shares: []topology.VGPUShare{{Namespace: "ai", Pod: "notebook", MemMiB: 3000, Cores: 30, MemUsed: meter(1, 2.9, fresh), Util: meter(42, 100, fresh)}}}}

	mig := host("mig")
	mig.Resources = []topology.GPUResource{{Name: "nvidia.com/mig-1g.10gb", Kind: topology.ResMIG, Capacity: 7, Allocatable: 7, Allocated: 2}}
	mig.Consumers = []topology.GPUConsumer{{Namespace: "ml", Pod: "train", Requests: map[string]int64{"nvidia.com/mig-1g.10gb": 2}, Phase: topology.PhaseRunning}}

	vfio := host("vfio")
	vfio.Resources = []topology.GPUResource{{Name: "nvidia.com/GA102GL_A10", Kind: topology.ResPassthrough, Capacity: 1, Allocatable: 1, Allocated: 1}}
	vfio.Consumers = []topology.GPUConsumer{{Namespace: "vms", Pod: "virt-launcher-vm1-x", VM: "vms/vm1", Requests: map[string]int64{"nvidia.com/GA102GL_A10": 1}, Phase: topology.PhaseRunning}}

	return topology.ClusterView{ID: fleet.ID{Source: name, Context: name}, Name: name, Watch: topology.WatchLive, Sync: topology.SyncSynced,
		Metrics: fresh, GPUObserved: true, DCGM: fresh, HAMi: topology.FeedAbsent, HAMiNote: "no HAMi monitor in gpu-operator",
		GPUTrusted: []string{"gpu-operator"}, GPUHosts: []topology.GPUHost{dcgm, dp, hami, mig, vfio}}
}

func gpuModel(t *testing.T, table bool, frames ...topology.Snapshot) *Model {
	t.Helper()
	m := &Model{width: 200, height: 60, dark: true}
	m.enterLiveTopology(topology.NewFixtureSource(topology.Scenario{Name: "gpus", Frames: frames}))
	m.topo.gpu, m.topo.table = true, table
	m.syncLive()
	return m
}

func TestGPUTopologyKeepsResourcesPhysicalGPUsAndUtilizationApart(t *testing.T) {
	plain := topology.ClusterView{ID: fleet.ID{Source: "cpu", Context: "cpu"}, Name: "cpu", Watch: topology.WatchLive, Sync: topology.SyncSynced, GPUObserved: true,
		DCGM: topology.FeedAbsent, DCGMNote: "no DCGM: no trusted namespace (GPU Operator ClusterPolicy or --gpu-metrics-namespace)"}
	m := gpuModel(t, false, topology.Snapshot{Clusters: []topology.ClusterView{gpuFixture("g"), plain}})
	f := ansi.Strip(strings.Join(m.topologyLines(220, 400), "\n"))
	for _, want := range []string{"2 identified GPUs · 6 advertised resources", "g-dp", "g-dcgm", "g-hami", "g-mig", "g-vfio",
		"physical GPUs", "advertised resources", "GPU 0 NVIDIA A10", "37%", "6.0/22Gi", "nvidia.com/gpu (GPU)", "1/1",
		"nvidia.com/mig-1g.10gb (MIG)", "2/7", "nvidia.com/GA102GL_A10 (passthrough)", "VM vms/vm1", "ai-services/ollama-x",
		"label: NVIDIA-A10 · 23028 MiB", "DCGM fresh · HAMi n/a", "no GPU resources advertised", "--gpu-metrics-namespace",
		"ALLOC = scheduled requests, not utilization"} {
		if !strings.Contains(f, want) {
			t.Fatalf("GPU topology missing %q\n%s", want, f)
		}
	}
	// The device-plugin-only host shows an allocation and no utilization.
	for _, l := range strings.Split(f, "\n") {
		if strings.Contains(l, "ollama") && strings.Contains(l, "%") {
			t.Fatalf("an allocation must not show a utilization: %q", l)
		}
	}
}

func TestGPUTopologyLayoutIsResponsiveForAnyNumberOfClusters(t *testing.T) {
	header := regexp.MustCompile(`g(\d\d)  live`)
	for _, n := range []int{1, 2, 3, 4, 10} {
		var snap topology.Snapshot
		for i := range n {
			snap.Clusters = append(snap.Clusters, gpuFixture(fmt.Sprintf("g%02d", i+1)))
		}
		for _, width := range []int{40, 60, 100, 140, 200, 300} {
			m := gpuModel(t, false, snap)
			var order []string
			for _, line := range m.topologyLines(width, 20000) {
				p := ansi.Strip(line)
				if w := ansi.StringWidth(p); w > width {
					t.Fatalf("%d clusters at %d: line is %d wide: %q", n, width, w, p)
				}
				for _, f := range header.FindAllStringSubmatch(p, -1) {
					order = append(order, f[1])
				}
			}
			if len(order) != n {
				t.Fatalf("%d clusters at %d: rendered %v", n, width, order)
			}
		}
	}
}

func TestGPUNavigationAndDetails(t *testing.T) {
	m := gpuModel(t, false, topology.Snapshot{Clusters: []topology.ClusterView{gpuFixture("g")}})
	groups := m.liveGroups()
	if len(groups) != 8 || groups[0].key.ns != gpuItem || groups[0].key.node != "g-dcgm" {
		t.Fatalf("groups = %d, first %+v", len(groups), groups[0].key)
	}
	for i := 1; i < len(groups); i++ {
		m.topologyKey("down")
		if !strings.Contains(frame(m, 80, 20), selMarker) {
			t.Fatalf("selection hidden after %d steps", i)
		}
	}
	m.topologyKey("home")
	m.topologyKey("enter")
	d := plain(m, 140, 60)
	for _, want := range []string{"GPU  g  ›  g-dcgm  ›  GPU 0", "physical (DCGM)", "UUID", "GPU-aaaa-1111-2222", "Physical utilization",
		"GPU utilization", "37%", "VRAM", "6.0/22Gi", "54°C", "62W", "Workloads (DCGM)", "ai/llm"} {
		if !strings.Contains(d, want) {
			t.Fatalf("physical GPU details missing %q\n%s", want, d)
		}
	}
	m.topologyKey("esc")
	m.topologyKey("right") // next host: g-dp (advertised only)
	m.topologyKey("enter")
	d = plain(m, 140, 60)
	for _, want := range []string{"advertised GPU", "Advertised resource", "scheduling facts, not utilization", "Allocatable", "Allocated", "Free", "Pod ai-services/ollama-x"} {
		if !strings.Contains(d, want) {
			t.Fatalf("resource details missing %q\n%s", want, d)
		}
	}
	if strings.Contains(d, "utilization  ") && strings.Contains(d, "%") {
		t.Fatalf("resource details must not show utilization\n%s", d)
	}
	m.topologyKey("esc")
	for m.topo.sel.name != "GPU-bbbb" {
		m.topologyKey("down")
	}
	m.topologyKey("enter")
	d = plain(m, 160, 60)
	for _, want := range []string{"physical (HAMi)", "Healthy (HAMi)", "yes", "Virtual GPU shares", "10 slots · 100% cores", "ai/notebook",
		"allocated 3000 MiB · 30% cores", "virtual util 42%", "no DCGM measurement"} {
		if !strings.Contains(d, want) {
			t.Fatalf("HAMi details missing %q\n%s", want, d)
		}
	}
	m.topologyKey("esc")
	m.topologyKey("v")
	if !m.topo.table || m.extTitle() != "GPUs" {
		t.Fatal("v switches to the GPU table")
	}
}

func TestGPUTableSortsFiltersAndMarksKinds(t *testing.T) {
	m := gpuModel(t, true, topology.Snapshot{Clusters: []topology.ClusterView{gpuFixture("a"), gpuFixture("b")}})
	f := plain(m, 220, 60)
	for _, want := range []string{"16 of 16 items", "CLUSTER", "HOST", "ITEM", "KIND", "MODEL", "ALLOC", "CONSUMERS", "UTIL", "VRAM", "TEMP", "POWER",
		"physical (DCGM)", "physical (HAMi)", "advertised GPU", "advertised MIG", "advertised passthrough", "advertised HAMi share",
		"a: 5 GPU hosts · DCGM fresh · HAMi n/a"} {
		if !strings.Contains(f, want) {
			t.Fatalf("GPU table missing %q\n%s", want, f)
		}
	}
	m.topologyKey("s")
	for range 7 { // → UTIL
		m.topologyKey("down")
	}
	m.topologyKey("d")
	m.topologyKey("enter")
	rows := m.gpuRows()
	if rows[0].gpu == nil || rows[0].gpu.Util.Percent() != 37 || rows[len(rows)-1].gpu != nil && rows[len(rows)-1].gpu.Util.State == topology.FeedFresh {
		t.Fatalf("UTIL sort: first %+v", rows[0].key)
	}
	m.screen = topologyScreen
	m.key(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "b-mig" {
		if r == ' ' {
			m.key(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			continue
		}
		m.key(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if rows = m.gpuRows(); len(rows) != 1 || rows[0].res == nil || rows[0].res.Kind != topology.ResMIG {
		t.Fatalf("filter rows = %d", len(rows))
	}
	m.topologyKey("home")
	m.topologyKey("enter")
	if d := plain(m, 140, 60); !strings.Contains(d, "Pod ml/train") || !strings.Contains(d, "× 2") {
		t.Fatalf("MIG details\n%s", d)
	}
}

func TestGPUViewsExplainMissingRestrictedAndStaleMetrics(t *testing.T) {
	c := gpuFixture("g")
	c.DCGM, c.DCGMNote = topology.FeedRestricted, "DCGM metrics need the optional get pods/proxy in gpu-operator"
	c.GPUHosts[0].GPUs[0].Util.State, c.GPUHosts[0].GPUs[0].Mem.State = topology.FeedStale, topology.FeedStale
	c.GPUHosts[0].GPUs[0].Measured = topology.FeedStale
	m := gpuModel(t, false, topology.Snapshot{Clusters: []topology.ClusterView{c}})
	f := plain(m, 220, 200)
	if !strings.Contains(f, "DCGM restricted") || !strings.Contains(f, "pods/proxy") || !strings.Contains(f, "~37%") || !strings.Contains(f, "~6.0/22Gi") {
		t.Fatalf("restricted/stale must be explicit\n%s", f)
	}
	m.topologyKey("enter")
	if d := plain(m, 140, 60); !strings.Contains(d, "~54°C") || !strings.Contains(d, "~62W") || strings.Contains(d, " 54°C") {
		t.Fatalf("stale temperature and power must be marked\n%s", d)
	}
}

func TestGPUCommandsTitlesAndBranding(t *testing.T) {
	m := New(t.Context(), app.New(fleet.Inputs{}), "OpenKubes OK Fleet")
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	for _, c := range []struct{ cmd, title string }{{":gpu-topology", "GPU Topology"}, {":gpus", "GPUs"}, {":gpu", "GPUs"}} {
		view := runCommand(t, m, c.cmd)
		if m.screen != topologyScreen || m.topo == nil || !m.topo.gpu || !strings.Contains(view, "OpenKubes OK Fleet  |  "+c.title) {
			t.Fatalf("%s: wrong view\n%s", c.cmd, view)
		}
		if !strings.Contains(view, "GPUS") || !strings.Contains(view, "No connected clusters") {
			t.Fatalf("%s without clusters must show the notice\n%s", c.cmd, view)
		}
	}
	m.Update(key(':'))
	if l := ansi.Strip(strings.Join(m.paletteLines(), "\n")); !strings.Contains(l, ":gpu-topology GPU Topology") || !strings.Contains(l, ":gpus") {
		t.Fatalf("palette\n%s", l)
	}
}
