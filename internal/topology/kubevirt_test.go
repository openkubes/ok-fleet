package topology

import (
	"context"
	"encoding/json"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

// ----- fixtures (generic KubeVirt objects; no inventory is assumed) -----

func jsonOf(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func vmObj(t *testing.T, ns, name, uid, status string, cores int, mem string) json.RawMessage {
	spec := map[string]any{"runStrategy": "Always", "template": map[string]any{"spec": map[string]any{"domain": map[string]any{
		"cpu": map[string]any{"cores": cores}, "memory": map[string]any{"guest": mem}}}}}
	if status == "Stopped" {
		spec["runStrategy"] = "Halted"
	}
	return jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": name, "namespace": ns, "uid": uid, "creationTimestamp": "2026-12-01T10:00:00Z"},
		"spec":     spec,
		"status":   map[string]any{"printableStatus": status, "ready": status == "Running"},
	})
}

func vmiObj(t *testing.T, ns, name, uid, ownerUID, node string, mig map[string]any) json.RawMessage {
	meta := map[string]any{"name": name, "namespace": ns, "uid": uid, "creationTimestamp": "2026-12-01T10:01:00Z"}
	if ownerUID != "" {
		meta["ownerReferences"] = []any{map[string]any{"kind": "VirtualMachine", "name": name, "uid": ownerUID, "controller": true}}
	}
	status := map[string]any{
		"phase": "Running", "nodeName": node,
		"conditions":         []any{map[string]any{"type": "Ready", "status": "True"}, map[string]any{"type": "AgentConnected", "status": "True"}},
		"currentCPUTopology": map[string]any{"cores": 2, "sockets": 1, "threads": 1},
		"memory":             map[string]any{"guestCurrent": "4Gi"},
	}
	if mig != nil {
		status["migrationState"] = mig
	}
	return jsonOf(t, map[string]any{"metadata": meta, "status": status})
}

func launcherPod(t *testing.T, ns, name, uid, vmiUID, node string) json.RawMessage {
	return jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": name, "namespace": ns, "uid": uid,
			"labels":          map[string]any{"kubevirt.io": "virt-launcher"},
			"ownerReferences": []any{map[string]any{"kind": "VirtualMachineInstance", "name": "x", "uid": vmiUID}}},
		"spec":   map[string]any{"nodeName": node},
		"status": map[string]any{"phase": "Running"},
	})
}

func handlerPod(t *testing.T, name, node string) json.RawMessage {
	return jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": name, "namespace": "kubevirt", "uid": "h-" + name,
			"labels":          map[string]any{"kubevirt.io": "virt-handler"},
			"ownerReferences": []any{map[string]any{"kind": "DaemonSet", "name": "virt-handler", "uid": "ds"}}},
		"spec":   map[string]any{"nodeName": node},
		"status": map[string]any{"phase": "Running"},
	})
}

func vmEngine(t *testing.T) *clusterEngine {
	t.Helper()
	e := newVMEngine(Target{ID: fleet.ID{Source: "kv", Context: "kv"}, Name: "kv"}, nil)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return now }
	return e
}

func syncAll(e *clusterEngine, lists map[string][]json.RawMessage) {
	for _, l := range e.labels {
		e.replace(l, lists[l])
		e.setState(l, resState{synced: true, health: WatchLive})
	}
}

func byName(vms []VM) map[string]VM {
	out := map[string]VM{}
	for _, v := range vms {
		out[v.Namespace+"/"+v.Name] = v
	}
	return out
}

// ----- decoding and correlation -----

func TestVMCorrelationByUIDAcrossHostsAndStoppedVMs(t *testing.T) {
	e := vmEngine(t)
	syncAll(e, map[string][]json.RawMessage{
		"virtualmachines": {
			vmObj(t, "a", "web", "vm-web", "Running", 2, "4Gi"),
			vmObj(t, "a", "db", "vm-db", "Running", 4, "8Gi"),
			vmObj(t, "b", "idle", "vm-idle", "Stopped", 1, "1Gi"),
		},
		"virtualmachineinstances": {
			vmiObj(t, "a", "web", "vmi-web", "vm-web", "host-1", nil),
			vmiObj(t, "a", "db", "vmi-db", "vm-db", "host-2", nil),
			vmiObj(t, "c", "loose", "vmi-loose", "", "host-2", nil), // standalone VMI
		},
		"pods": {
			launcherPod(t, "a", "virt-launcher-web-x", "p1", "vmi-web", "host-1"),
			launcherPod(t, "a", "virt-launcher-db-y", "p2", "vmi-db", "host-2"),
		},
	})
	cv := e.view()
	if cv.Watch != WatchLive || cv.KubeVirt != KubeVirtLive {
		t.Fatalf("watch=%v kubevirt=%v", cv.Watch, cv.KubeVirt)
	}
	if len(cv.VMs) != 4 {
		t.Fatalf("want 3 VMs + 1 standalone VMI, got %d", len(cv.VMs))
	}
	vms := byName(cv.VMs)
	web := vms["a/web"]
	if web.Host != "host-1" || web.VMIUID != "vmi-web" || web.Launcher != "virt-launcher-web-x" || !web.GuestAgent || web.VCPUs != 2 || web.MemoryGiB != 4 {
		t.Fatalf("web = %+v", web)
	}
	if db := vms["a/db"]; db.Host != "host-2" || db.VCPUs != 2 { // the running VMI's topology wins over the template
		t.Fatalf("db = %+v", db)
	}
	idle := vms["b/idle"]
	if idle.Host != "" || idle.VMIUID != "" || idle.Status != "Stopped" || idle.RunStrategy != "Halted" || idle.VCPUs != 1 || idle.MemoryGiB != 1 {
		t.Fatalf("stopped VM = %+v", idle)
	}
	if l := vms["c/loose"]; !l.Standalone || l.Host != "host-2" || l.Status != "Running" {
		t.Fatalf("standalone VMI = %+v", l)
	}
}

func TestVMINeverJoinsAVMWithAnotherUID(t *testing.T) {
	e := vmEngine(t)
	// A VM recreated under the same name while the old VMI still terminates.
	old := vmiObj(t, "a", "web", "vmi-old", "vm-old", "host-1", nil)
	syncAll(e, map[string][]json.RawMessage{
		"virtualmachines":         {vmObj(t, "a", "web", "vm-new", "Starting", 2, "4Gi")},
		"virtualmachineinstances": {old},
	})
	cv := e.view()
	if len(cv.VMs) != 2 {
		t.Fatalf("want the new VM and the old standalone VMI separately, got %+v", cv.VMs)
	}
	for _, v := range cv.VMs {
		if !v.Standalone && v.Host != "" {
			t.Fatalf("the new VM must not inherit the old VMI's placement: %+v", v)
		}
	}
}

func TestMigrationShowsTheVMOnceOnItsCurrentHost(t *testing.T) {
	e := vmEngine(t)
	mig := map[string]any{"sourceNode": "host-1", "targetNode": "host-2", "completed": false}
	syncAll(e, map[string][]json.RawMessage{
		"virtualmachines":         {vmObj(t, "a", "web", "vm-web", "Migrating", 2, "4Gi")},
		"virtualmachineinstances": {vmiObj(t, "a", "web", "vmi-web", "vm-web", "host-1", mig)},
		"pods": {
			launcherPod(t, "a", "virt-launcher-web-src", "p1", "vmi-web", "host-1"),
			launcherPod(t, "a", "virt-launcher-web-dst", "p2", "vmi-web", "host-2"),
		},
	})
	// Both virt-handlers report the VMI during the hand-over.
	e.setGuests([]scrapeResult{
		{node: "host-1", at: e.now(), state: kube.Responded, acc: guestAcc(10, 2, 4, 1)},
		{node: "host-2", at: e.now(), state: kube.Responded, acc: guestAcc(1, 2, 4, 3)},
	})
	e.now = func() time.Time { return time.Date(2026, 12, 19, 12, 0, 15, 0, time.UTC) }
	e.setGuests([]scrapeResult{
		{node: "host-1", at: e.now(), state: kube.Responded, acc: guestAcc(13, 2, 4, 1)}, // +3 s over 15 s
		{node: "host-2", at: e.now(), state: kube.Responded, acc: guestAcc(31, 2, 4, 3)},
	})
	cv := e.view()
	if len(cv.VMs) != 1 {
		t.Fatalf("a migrating VM must appear exactly once, got %d", len(cv.VMs))
	}
	vm := cv.VMs[0]
	if vm.Host != "host-1" || vm.MigratingTo != "host-2" || vm.Launcher != "virt-launcher-web-src" {
		t.Fatalf("migration = %+v", vm)
	}
	if math.Abs(vm.CPU.Used-0.2) > 1e-9 || vm.CPU.Allocatable != 2 || vm.CPU.Percent() != 10 {
		t.Fatalf("CPU must come from the current host's report only: %+v", vm.CPU)
	}
	if math.Abs(vm.Mem.Used-3) > 1e-9 || vm.Mem.Allocatable != 4 { // available 4 GiB − usable 1 GiB
		t.Fatalf("guest memory = %+v", vm.Mem)
	}

	// Completed: the VMI now reports the target node; the VM moves, still once.
	done := map[string]any{"sourceNode": "host-1", "targetNode": "host-2", "completed": true}
	e.apply("virtualmachineinstances", "MODIFIED", vmiObj(t, "a", "web", "vmi-web", "vm-web", "host-2", done))
	cv = e.view()
	if len(cv.VMs) != 1 || cv.VMs[0].Host != "host-2" || cv.VMs[0].MigratingTo != "" || cv.VMs[0].Launcher != "virt-launcher-web-dst" {
		t.Fatalf("after migration = %+v", cv.VMs)
	}
}

// guestAcc builds one VMI's scrape accumulator: cumulative vCPU seconds over
// vcpus ids, guest memory available/usable (GiB).
func guestAcc(cpuSec float64, vcpus int, availGiB, usableGiB float64) map[string]*guestRaw {
	g := &guestRaw{ids: map[string]bool{}, cpuSec: cpuSec, hasCPU: true,
		avail: availGiB * (1 << 30), usable: usableGiB * (1 << 30), hasAvail: true, hasUsable: true}
	for i := 0; i < vcpus; i++ {
		g.ids[string(rune('0'+i))] = true
	}
	return map[string]*guestRaw{"a/web": g}
}

// ----- lifecycle: created, deleted, relist -----

func TestDeletedAndCreatedVMsFollowTheWatch(t *testing.T) {
	e := vmEngine(t)
	syncAll(e, map[string][]json.RawMessage{
		"virtualmachines":         {vmObj(t, "a", "web", "vm-web", "Running", 2, "4Gi"), vmObj(t, "a", "old", "vm-old", "Stopped", 1, "1Gi")},
		"virtualmachineinstances": {vmiObj(t, "a", "web", "vmi-web", "vm-web", "host-1", nil)},
	})
	if n := len(e.view().VMs); n != 2 {
		t.Fatalf("initial VMs = %d", n)
	}
	e.apply("virtualmachines", "DELETED", vmObj(t, "a", "old", "vm-old", "Stopped", 1, "1Gi"))
	e.apply("virtualmachines", "ADDED", vmObj(t, "a", "new", "vm-new", "Provisioning", 2, "2Gi"))
	vms := byName(e.view().VMs)
	if _, gone := vms["a/old"]; gone || len(vms) != 2 || vms["a/new"].Status != "Provisioning" || vms["a/new"].Host != "" {
		t.Fatalf("watch delete/create = %+v", vms)
	}
	// A VM deleted while disconnected is gone after the relist (Replace).
	e.replace("virtualmachines", []json.RawMessage{vmObj(t, "a", "new", "vm-new", "Running", 2, "2Gi")})
	e.replace("virtualmachineinstances", nil)
	vms = byName(e.view().VMs)
	if len(vms) != 1 || vms["a/new"].Status != "Running" {
		t.Fatalf("relist must drop deleted VMs without ghosts: %+v", vms)
	}
}

// ----- clusters without KubeVirt, restricted, syncing -----

func TestKubeVirtAbsentOrRestrictedNeverDegradesTheCluster(t *testing.T) {
	for _, c := range []struct {
		st   kube.State
		want KubeVirtState
	}{{kube.Missing, KubeVirtAbsent}, {kube.Forbidden, KubeVirtRestricted}, {kube.Unavailable, KubeVirtUnavailable}} {
		e := vmEngine(t)
		for _, l := range e.core {
			e.setState(l, resState{synced: true, health: WatchLive})
		}
		e.setState("virtualmachines", resState{health: healthFor(c.st), note: noteFor(c.st), state: c.st})
		e.setState("virtualmachineinstances", resState{health: healthFor(c.st), note: noteFor(c.st), state: c.st})
		cv := e.view()
		if cv.Watch != WatchLive || cv.Sync != SyncSynced {
			t.Fatalf("%v: cluster degraded: watch=%v sync=%v", c.st, cv.Watch, cv.Sync)
		}
		if cv.KubeVirt != c.want || cv.KubeVirtNote == "" || len(cv.VMs) != 0 {
			t.Fatalf("%v: kubevirt=%v note=%q vms=%d", c.st, cv.KubeVirt, cv.KubeVirtNote, len(cv.VMs))
		}
	}
	e := vmEngine(t)
	if cv := e.view(); cv.KubeVirt != KubeVirtSyncing || len(cv.VMs) != 0 {
		t.Fatalf("before the first list: %v", cv.KubeVirt)
	}
	// The workload topology engine never observes KubeVirt.
	w := newClusterEngine(Target{}, nil)
	if cv := w.view(); cv.KubeVirt != "" || cv.VMs != nil {
		t.Fatal("workload topology must not carry VM state")
	}
}

// ----- metrics -----

func TestParseSeriesAllowlistAndMalformedInput(t *testing.T) {
	name, labels, v, ok := parseSeries([]byte(`kubevirt_vmi_vcpu_seconds_total{id="1",name="web",namespace="a",node="h",state="running"} 618.09`))
	if !ok || name != "kubevirt_vmi_vcpu_seconds_total" || labels["name"] != "web" || labels["namespace"] != "a" || labels["id"] != "1" || v != 618.09 {
		t.Fatalf("parse = %q %v %v %v", name, labels, v, ok)
	}
	if _, l, v, ok := parseSeries([]byte(`kubevirt_vmi_memory_available_bytes{name="we\"b\\x",namespace="a"} 1.995317248e+09 1700000000000`)); !ok || l["name"] != `we"b\x` || v != 1.995317248e+09 {
		t.Fatalf("escapes/timestamp: %v %v %v", l, v, ok)
	}
	for _, line := range []string{
		"# HELP kubevirt_vmi_vcpu_seconds_total x",
		`kubevirt_vmi_network_receive_bytes_total{name="web",namespace="a"} 5`, // not allowlisted
		`kubevirt_vmi_memory_usable_bytes{name="web",namespace="a"} NaN`,
		`kubevirt_vmi_memory_usable_bytes{name="web",namespace="a"} -1`,
		`kubevirt_vmi_memory_usable_bytes{name="web",namespace="a" 5`,
		`kubevirt_vmi_memory_usable_bytes{name="web} 5`,
		`kubevirt_vmi_memory_usable_bytes{name=web} 5`,
		`kubevirt_vmi_memory_usable_bytes{name="web"}`,
		`kubevirt_vmi_memory_usable_bytes 1 2 3`,
		"",
	} {
		if _, _, _, ok := parseSeries([]byte(line)); ok {
			t.Errorf("must skip %q", line)
		}
	}
}

func TestGuestMetricsSemanticsRestrictedStaleAndReset(t *testing.T) {
	e := vmEngine(t)
	syncAll(e, map[string][]json.RawMessage{
		"virtualmachines":         {vmObj(t, "a", "web", "vm-web", "Running", 2, "4Gi")},
		"virtualmachineinstances": {vmiObj(t, "a", "web", "vmi-web", "vm-web", "host-1", nil)},
		"pods":                    {handlerPod(t, "virt-handler-1", "host-1")},
	})
	if hs, ok := e.handlers(map[string]bool{"kubevirt": true}); !ok || len(hs) != 1 || hs[0].name != "virt-handler-1" || hs[0].node != "host-1" {
		t.Fatalf("handlers = %+v %v", hs, ok)
	}
	// One observation: configured resources only, no fabricated rate.
	e.setGuests([]scrapeResult{{node: "host-1", at: e.now(), state: kube.Responded, acc: guestAcc(100, 2, 4, 3)}})
	vm := e.view().VMs[0]
	if vm.CPU.State != FeedAbsent || vm.CPU.Percent() != -1 || vm.Mem.State != FeedFresh {
		t.Fatalf("first sample: cpu=%+v mem=%+v", vm.CPU, vm.Mem)
	}
	// Counter reset (VMI restarted): no negative rate, no rate at all.
	t1 := e.now().Add(15 * time.Second)
	e.now = func() time.Time { return t1 }
	e.setGuests([]scrapeResult{{node: "host-1", at: t1, state: kube.Responded, acc: guestAcc(5, 2, 4, 3)}})
	if vm := e.view().VMs[0]; vm.CPU.State != FeedAbsent {
		t.Fatalf("counter reset must not produce a rate: %+v", vm.CPU)
	}
	// Next poll: a real rate (15 s of vCPU time over 15 s on 2 vCPUs = 50 %).
	t2 := t1.Add(15 * time.Second)
	e.now = func() time.Time { return t2 }
	e.setGuests([]scrapeResult{{node: "host-1", at: t2, state: kube.Responded, acc: guestAcc(20, 2, 4, 3)}})
	if vm := e.view().VMs[0]; vm.CPU.State != FeedFresh || vm.CPU.Percent() != 50 {
		t.Fatalf("rate = %+v", vm.CPU)
	}
	// The handler fails: values are kept but stale, never shown as current.
	e.setGuests([]scrapeResult{{node: "host-1", at: t2, state: kube.TimedOut}})
	cv := e.view()
	if cv.Guest != FeedStale || cv.VMs[0].CPU.State != FeedStale || cv.VMs[0].CPU.Percent() != -1 {
		t.Fatalf("stale: feed=%v cpu=%+v", cv.Guest, cv.VMs[0].CPU)
	}
	// Restricted pods/proxy: an explicit, optional state.
	e.setGuests([]scrapeResult{{node: "host-1", at: t2, state: kube.Forbidden}})
	if cv := e.view(); cv.Guest != FeedRestricted || cv.GuestNote == "" {
		t.Fatalf("restricted: %v %q", cv.Guest, cv.GuestNote)
	}
	// No virt-handler Pods: absent, not zero.
	e.setGuests(nil)
	if cv := e.view(); cv.Guest != FeedAbsent || cv.VMs[0].CPU.State != FeedAbsent {
		t.Fatalf("absent: %v %+v", cv.Guest, cv.VMs[0].CPU)
	}
}

func TestGuestSampleAgesOutWhenPollingStops(t *testing.T) {
	e := vmEngine(t)
	syncAll(e, map[string][]json.RawMessage{
		"virtualmachines":         {vmObj(t, "a", "web", "vm-web", "Running", 2, "4Gi")},
		"virtualmachineinstances": {vmiObj(t, "a", "web", "vmi-web", "vm-web", "host-1", nil)},
	})
	e.setGuests([]scrapeResult{{node: "host-1", at: e.now(), state: kube.Responded, acc: guestAcc(10, 2, 4, 3)}})
	later := e.now().Add(guestFreshFor + time.Second)
	e.now = func() time.Time { return later }
	if vm := e.view().VMs[0]; vm.Mem.State != FeedStale {
		t.Fatalf("an old sample must be stale: %+v", vm.Mem)
	}
}

func TestLauncherUsageIsSeparateFromGuestUtilization(t *testing.T) {
	e := vmEngine(t)
	syncAll(e, map[string][]json.RawMessage{
		"virtualmachines":         {vmObj(t, "a", "web", "vm-web", "Running", 2, "4Gi")},
		"virtualmachineinstances": {vmiObj(t, "a", "web", "vmi-web", "vm-web", "host-1", nil)},
		"pods":                    {launcherPod(t, "a", "virt-launcher-web-x", "p1", "vmi-web", "host-1")},
	})
	key, s, ok := decodePodMetric(jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": "virt-launcher-web-x", "namespace": "a"},
		"containers": []any{
			map[string]any{"usage": map[string]any{"cpu": "100m", "memory": "1Gi"}},
			map[string]any{"usage": map[string]any{"cpu": "20m", "memory": "512Mi"}},
		},
	}))
	if !ok || key != "a/virt-launcher-web-x" {
		t.Fatal("decodePodMetric")
	}
	e.launcher, e.launcherFeed = map[string]launcherSample{key: s}, FeedFresh
	vm := e.view().VMs[0]
	if math.Abs(vm.LauncherCPU.Used-0.12) > 1e-9 || math.Abs(vm.LauncherMem.Used-1.5) > 1e-9 || vm.LauncherCPU.State != FeedFresh {
		t.Fatalf("launcher = %+v %+v", vm.LauncherCPU, vm.LauncherMem)
	}
	if vm.CPU.State != FeedAbsent || vm.Mem.State != FeedAbsent {
		t.Fatalf("launcher usage must never fill guest utilization: %+v %+v", vm.CPU, vm.Mem)
	}
	if vm.LauncherCPU.Percent() != -1 {
		t.Fatal("launcher usage has no allocatable: absolute values only")
	}
}

// vmClient is a scripted liveClient for the VM engine's goroutines.
type vmClient struct {
	lists   map[string][]json.RawMessage
	states  map[string]kube.State
	scrape  string
	scraped chan string
	closed  bool
}

func (f *vmClient) List(ctx context.Context, d resource.Definition, ns string, mp, mi int, fn func(json.RawMessage) error) (string, bool, kube.State) {
	if st := f.states[d.Plural]; st != "" {
		return "", false, st
	}
	if d.GroupVersion == "metrics.k8s.io/v1beta1" {
		return "1", true, kube.Responded
	}
	if d.Plural == "kubevirts" {
		_ = fn(json.RawMessage(`{"metadata":{"name":"kubevirt","namespace":"kubevirt"}}`))
		return "1", true, kube.Responded
	}
	for _, raw := range f.lists[d.Plural] {
		_ = fn(raw)
	}
	return "1", true, kube.Responded
}

func (f *vmClient) ListLabeled(ctx context.Context, d resource.Definition, sel string, mp, mi int, fn func(json.RawMessage) error) (string, bool, kube.State) {
	if d.Plural != "pods" || sel != kube.LauncherSelector {
		return "", false, kube.Forbidden
	}
	return "1", true, kube.Responded
}

func (f *vmClient) Scrape(ctx context.Context, ns, pod string, fn func([]byte) error) kube.State {
	select {
	case f.scraped <- ns + "/" + pod:
	default:
	}
	for _, l := range strings.Split(f.scrape, "\n") {
		_ = fn([]byte(l))
	}
	return kube.Responded
}

func (f *vmClient) ScrapeExporter(ctx context.Context, e kube.Exporter, ns, pod string, fn func([]byte) error) kube.State {
	return kube.Forbidden
}

func (f *vmClient) Watch(ctx context.Context, d resource.Definition, ns, rv string, ts int, fn func(string, json.RawMessage) error) (string, kube.State) {
	<-ctx.Done()
	return rv, kube.Cancelled
}

func (f *vmClient) Close() { f.closed = true }

func TestVMLiveSourceDiscoversHandlersAndStopsCleanly(t *testing.T) {
	c := &vmClient{
		lists: map[string][]json.RawMessage{
			"virtualmachines":         {vmObj(t, "a", "web", "vm-web", "Running", 2, "4Gi")},
			"virtualmachineinstances": {vmiObj(t, "a", "web", "vmi-web", "vm-web", "host-1", nil)},
			"pods":                    {handlerPod(t, "virt-handler-1", "host-1")},
		},
		scrape:  "kubevirt_vmi_memory_available_bytes{name=\"web\",namespace=\"a\"} 4294967296\nkubevirt_vmi_memory_usable_bytes{name=\"web\",namespace=\"a\"} 1073741824",
		scraped: make(chan string, 1),
	}
	before := runtime.NumGoroutine()
	src := startWith([]*clusterEngine{newVMEngine(Target{Name: "kv"}, c)})
	select {
	case got := <-c.scraped:
		if got != "kubevirt/virt-handler-1" {
			t.Fatalf("scraped %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("virt-handler was never scraped")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		cv := src.Snapshot().Clusters[0]
		if len(cv.VMs) == 1 && cv.VMs[0].Mem.State == FeedFresh && cv.Guest == FeedFresh {
			if cv.VMs[0].Mem.Percent() != 75 {
				t.Fatalf("guest memory = %+v", cv.VMs[0].Mem)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no VM metrics: %+v", cv)
		}
		time.Sleep(20 * time.Millisecond)
	}
	src.Stop()
	if !c.closed {
		t.Fatal("client not closed")
	}
	time.Sleep(50 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+1 {
		t.Fatalf("goroutines leaked: %d → %d", before, after)
	}
}

func TestVMLiveSourceOnClusterWithoutKubeVirt(t *testing.T) {
	c := &vmClient{states: map[string]kube.State{"virtualmachines": kube.Missing, "virtualmachineinstances": kube.Missing}, scraped: make(chan string, 1)}
	src := startWith([]*clusterEngine{newVMEngine(Target{Name: "plain"}, c)})
	defer src.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for {
		cv := src.Snapshot().Clusters[0]
		if cv.KubeVirt == KubeVirtAbsent && cv.Sync == SyncSynced {
			if cv.Watch != WatchLive || len(cv.VMs) != 0 || cv.Guest != FeedAbsent {
				t.Fatalf("no KubeVirt: %+v", cv)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("state = %v", cv.KubeVirt)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A look-alike virt-handler outside the KubeVirt installation namespace, or
// owned by another DaemonSet, is never scraped — even when it sorts first.
func TestOnlyGenuineVirtHandlersAreScraped(t *testing.T) {
	e := vmEngine(t)
	spoof := jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": "virt-handler-0-aaaaa", "namespace": "tenant", "uid": "s1",
			"labels":          map[string]any{"kubevirt.io": "virt-handler"},
			"ownerReferences": []any{map[string]any{"kind": "DaemonSet", "name": "virt-handler", "uid": "x"}}},
		"spec": map[string]any{"nodeName": "host-1"}, "status": map[string]any{"phase": "Running"},
	})
	wrongOwner := jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": "virt-handler-0-bbbbb", "namespace": "kubevirt", "uid": "s2",
			"labels":          map[string]any{"kubevirt.io": "virt-handler"},
			"ownerReferences": []any{map[string]any{"kind": "DaemonSet", "name": "virt-handler-0", "uid": "y"}}},
		"spec": map[string]any{"nodeName": "host-1"}, "status": map[string]any{"phase": "Running"},
	})
	syncAll(e, map[string][]json.RawMessage{"pods": {spoof, wrongOwner, handlerPod(t, "virt-handler-zz", "host-1")}})
	hs, ok := e.handlers(map[string]bool{"kubevirt": true})
	if !ok || len(hs) != 1 || hs[0].namespace != "kubevirt" || hs[0].name != "virt-handler-zz" {
		t.Fatalf("handlers = %+v", hs)
	}
	if hs, _ := e.handlers(map[string]bool{}); len(hs) != 0 {
		t.Fatal("without an observed KubeVirt installation nothing is scraped")
	}
}

func TestGuestFeedWhenTheInstallationIsNotReadable(t *testing.T) {
	c := &vmClient{states: map[string]kube.State{"kubevirts": kube.Forbidden}, scraped: make(chan string, 1),
		lists: map[string][]json.RawMessage{"pods": {handlerPod(t, "virt-handler-1", "host-1")}}}
	e := newVMEngine(Target{Name: "kv"}, c)
	syncAll(e, map[string][]json.RawMessage{"pods": {handlerPod(t, "virt-handler-1", "host-1")}})
	e.pollGuests(t.Context())
	cv := e.view()
	if cv.Guest != FeedRestricted || !strings.Contains(cv.GuestNote, "kubevirts") {
		t.Fatalf("feed = %v %q", cv.Guest, cv.GuestNote)
	}
	select {
	case got := <-c.scraped:
		t.Fatalf("scraped %q without a readable installation", got)
	default:
	}
}

// No rate across an outage, and none when the summed vCPU series change.
func TestCPURateNeedsAFreshSampleOverTheSameVCPUs(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	both := &guestRaw{ids: map[string]bool{"0": true, "1": true}, cpuSec: 215, hasCPU: true}
	one := guestSample{node: "h", at: t0, cpuSec: 100, vcpus: 1, ids: "0"}
	if s := nextSample("h", t0.Add(15*time.Second), both, one, true); s.rate {
		t.Fatalf("changed vCPU set must not yield a rate: %+v", s)
	}
	prev := guestSample{node: "h", at: t0, cpuSec: 200, vcpus: 2, ids: "0,1"}
	if s := nextSample("h", t0.Add(15*time.Second), both, prev, true); !s.rate || s.cores != 1 {
		t.Fatalf("same vCPUs: %+v", s)
	}
	stale := prev
	stale.stale = true
	if s := nextSample("h", t0.Add(15*time.Second), both, stale, true); s.rate {
		t.Fatal("a stale previous sample must not yield a rate")
	}
	if s := nextSample("h", t0.Add(10*time.Minute), both, prev, true); s.rate {
		t.Fatal("a rate over an outage must not be shown as current")
	}
}
