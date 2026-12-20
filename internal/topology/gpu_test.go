package topology

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

// ----- generic fixtures (no inventory is assumed) -----

func gpuNode(t *testing.T, name string, ext map[string]string, labels, annotations map[string]any) json.RawMessage {
	alloc := map[string]any{"cpu": "16", "memory": "64Gi"}
	for k, v := range ext {
		alloc[k] = v
	}
	if labels == nil {
		labels = map[string]any{}
	}
	if annotations == nil {
		annotations = map[string]any{}
	}
	return jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": name, "labels": labels, "annotations": annotations},
		"status": map[string]any{"capacity": alloc, "allocatable": alloc,
			"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}},
	})
}

func gpuPod(t *testing.T, ns, name, node, phase string, limits map[string]string, annotations map[string]any) json.RawMessage {
	if annotations == nil {
		annotations = map[string]any{}
	}
	return jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": name, "namespace": ns, "uid": "uid-" + name, "annotations": annotations},
		"spec":     map[string]any{"nodeName": node, "containers": []any{map[string]any{"name": "c", "resources": map[string]any{"limits": limits}}}},
		"status":   map[string]any{"phase": phase},
	})
}

func exporterPod(t *testing.T, ns, name, node, app string, port int, owner string) json.RawMessage {
	return jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": name, "namespace": ns, "uid": "uid-" + name,
			"labels":          map[string]any{"app": app},
			"ownerReferences": []any{map[string]any{"kind": owner, "name": app, "uid": "o"}}},
		"spec": map[string]any{"nodeName": node, "containers": []any{map[string]any{"name": "e",
			"ports": []any{map[string]any{"containerPort": port}}}}},
		"status": map[string]any{"phase": "Running"},
	})
}

func gpuEngine(t *testing.T, c liveClient, trusted ...string) *clusterEngine {
	t.Helper()
	e := newGPUEngine(Target{ID: fleet.ID{Source: "g", Context: "g"}, Name: "g"}, c, trusted)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return now }
	return e
}

func hostByName(hs []GPUHost) map[string]GPUHost {
	out := map[string]GPUHost{}
	for _, h := range hs {
		out[h.Node] = h
	}
	return out
}

// ----- Kubernetes inventory and allocation -----

func TestGPUInventoryAllocationAndModes(t *testing.T) {
	e := gpuEngine(t, nil)
	syncAll(e, map[string][]json.RawMessage{
		"nodes": {
			gpuNode(t, "plain", nil, nil, nil),
			gpuNode(t, "exclusive", map[string]string{"nvidia.com/gpu": "2"}, map[string]any{"nvidia.com/gpu.product": "NVIDIA-A10", "nvidia.com/gpu.memory": "23028"}, nil),
			gpuNode(t, "sliced", map[string]string{"nvidia.com/gpu": "8"}, map[string]any{"nvidia.com/gpu.replicas": "4", "nvidia.com/gpu.count": "2"}, nil),
			gpuNode(t, "mig", map[string]string{"nvidia.com/mig-1g.10gb": "7"}, map[string]any{"nvidia.com/mig.strategy": "mixed"}, nil),
		},
		"pods": {
			gpuPod(t, "ai", "llm", "exclusive", "Running", map[string]string{"nvidia.com/gpu": "1"}, nil),
			gpuPod(t, "ai", "batch-done", "exclusive", "Succeeded", map[string]string{"nvidia.com/gpu": "1"}, nil),
			gpuPod(t, "ai", "train", "mig", "Running", map[string]string{"nvidia.com/mig-1g.10gb": "2"}, nil),
			gpuPod(t, "web", "nginx", "plain", "Running", map[string]string{"cpu": "1"}, nil),
		},
	})
	cv := e.view()
	if !cv.GPUObserved || len(cv.GPUHosts) != 3 {
		t.Fatalf("GPU hosts = %+v", cv.GPUHosts)
	}
	hs := hostByName(cv.GPUHosts)
	ex := hs["exclusive"]
	if len(ex.Resources) != 1 || ex.Resources[0] != (GPUResource{Name: "nvidia.com/gpu", Kind: ResGPU, Capacity: 2, Allocatable: 2, Allocated: 1}) {
		t.Fatalf("finished Pods must not count as allocated: %+v", ex.Resources)
	}
	if len(ex.Consumers) != 1 || ex.Consumers[0].Pod != "llm" || ex.Labels["nvidia.com/gpu.product"] != "NVIDIA-A10" {
		t.Fatalf("consumers/labels = %+v %v", ex.Consumers, ex.Labels)
	}
	if len(ex.GPUs) != 0 {
		t.Fatal("an advertised count is not a physical GPU: no GPUs without DCGM or HAMi")
	}
	if m := hs["mig"]; m.Resources[0].Kind != ResMIG || m.Resources[0].Allocated != 2 {
		t.Fatalf("MIG = %+v", m.Resources)
	}
	if s := hs["sliced"]; s.Labels["nvidia.com/gpu.replicas"] != "4" || s.Resources[0].Allocatable != 8 {
		t.Fatalf("time-slicing = %+v", s)
	}
}

func TestPassthroughGPUIsAttributedToItsVM(t *testing.T) {
	e := gpuEngine(t, nil)
	e.pci = map[string]bool{"nvidia.com/GA102GL_A10": true}
	launcher := jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": "virt-launcher-vm1-x", "namespace": "vms", "uid": "p1",
			"labels":          map[string]any{"kubevirt.io": "virt-launcher"},
			"ownerReferences": []any{map[string]any{"kind": "VirtualMachineInstance", "name": "vm1", "uid": "vmi-1"}}},
		"spec": map[string]any{"nodeName": "h1", "containers": []any{map[string]any{"name": "compute",
			"resources": map[string]any{"limits": map[string]any{"nvidia.com/GA102GL_A10": "1"}}}}},
		"status": map[string]any{"phase": "Running"},
	})
	syncAll(e, map[string][]json.RawMessage{
		"nodes":                   {gpuNode(t, "h1", map[string]string{"nvidia.com/GA102GL_A10": "1"}, nil, nil)},
		"pods":                    {launcher},
		"virtualmachineinstances": {vmiObj(t, "vms", "vm1", "vmi-1", "vm-1", "h1", nil)},
	})
	h := e.view().GPUHosts[0]
	if h.Resources[0].Kind != ResPassthrough || h.Resources[0].Allocated != 1 || len(h.Consumers) != 1 || h.Consumers[0].VM != "vms/vm1" {
		t.Fatalf("passthrough = %+v %+v", h.Resources, h.Consumers)
	}
}

func TestVMSpecDecodesGPUDevices(t *testing.T) {
	raw := jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": "vm1", "namespace": "vms", "uid": "u"},
		"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"domain": map[string]any{"devices": map[string]any{
			"gpus":        []any{map[string]any{"name": "g", "deviceName": "nvidia.com/GRID_T4-1Q"}},
			"hostDevices": []any{map[string]any{"name": "h", "deviceName": "nvidia.com/GA102GL_A10"}},
		}}}}},
	})
	v, ok := decodeVM(raw)
	if !ok || strings.Join(v.gpuDevices, ",") != "nvidia.com/GRID_T4-1Q,nvidia.com/GA102GL_A10" {
		t.Fatalf("gpuDevices = %v", v.gpuDevices)
	}
}

// ----- HAMi -----

func TestHAMiSharesAreVerifiedAgainstTheNodeRegister(t *testing.T) {
	e := gpuEngine(t, nil)
	reg := `[{"id":"GPU-aaaa","count":10,"devmem":24576,"devcore":100,"type":"NVIDIA-NVIDIA A10","health":true}]`
	syncAll(e, map[string][]json.RawMessage{
		"nodes": {gpuNode(t, "h1", map[string]string{"nvidia.com/gpu": "10", "nvidia.com/gpumem": "24576"}, nil,
			map[string]any{"hami.io/node-nvidia-register": reg})},
		"pods": {
			gpuPod(t, "ai", "a", "h1", "Running", map[string]string{"nvidia.com/gpu": "1", "nvidia.com/gpumem": "3000"},
				map[string]any{"hami.io/vgpu-devices-allocated": "GPU-aaaa,NVIDIA,3000,30:;"}),
			// a forged annotation naming a GPU that HAMi never registered on this node
			gpuPod(t, "tenant", "forged", "h1", "Running", map[string]string{"nvidia.com/gpu": "1"},
				map[string]any{"hami.io/vgpu-devices-allocated": "GPU-ffff,NVIDIA,24000,100:;"}),
			// a forged annotation naming a registered GPU on a Pod with no GPU request
			gpuPod(t, "tenant", "no-request", "h1", "Running", map[string]string{"cpu": "1"},
				map[string]any{"hami.io/vgpu-devices-allocated": "GPU-aaaa,NVIDIA,24000,100:;"}),
		},
	})
	e.hami = map[string]hamiSample{"h1": {at: e.now(), shares: map[string]*hamiUsage{
		"ai/a/c@GPU-aaaa": {used: 1 << 30, limit: 3000 << 20, util: 42, hasUsed: true, hasLimit: true, hasUtil: true}}}}
	h := e.view().GPUHosts[0]
	if len(h.GPUs) != 1 || h.Unverified != 2 {
		t.Fatalf("GPUs=%d unverified=%d", len(h.GPUs), h.Unverified)
	}
	g := h.GPUs[0]
	if g.UUID != "GPU-aaaa" || g.Model != "NVIDIA-NVIDIA A10" || g.HAMiSlots != 10 || g.MemoryMiB != 24576 || g.Healthy != "yes" {
		t.Fatalf("HAMi GPU = %+v", g)
	}
	if len(g.Shares) != 1 || g.Shares[0].Pod != "a" || g.Shares[0].MemMiB != 3000 || g.Shares[0].Cores != 30 {
		t.Fatalf("shares = %+v", g.Shares)
	}
	if sh := g.Shares[0]; sh.Util.Percent() != 42 || sh.MemUsed.State != FeedFresh {
		t.Fatalf("virtual utilization = %+v %+v", sh.Util, sh.MemUsed)
	}
	if g.Util.State != FeedAbsent {
		t.Fatal("HAMi share utilization must never fill physical GPU utilization")
	}
	for _, r := range h.Resources {
		if r.Name == "nvidia.com/gpumem" && r.Kind != ResHAMi {
			t.Fatalf("gpumem kind = %v", r.Kind)
		}
	}
}

func TestHAMiRegisterLegacyFormat(t *testing.T) {
	d := parseHAMiRegister("GPU-1111,10,15360,100,NVIDIA-Tesla T4,0,true:GPU-2222,10,15360,100,NVIDIA-Tesla T4,0,false:")
	if len(d) != 2 || d[0].uuid != "GPU-1111" || d[0].count != 10 || d[0].memMiB != 15360 || d[1].health != "no" {
		t.Fatalf("legacy register = %+v", d)
	}
	if parseHAMiRegister("garbage") != nil || parseHAMiRegister("[not json") != nil {
		t.Fatal("malformed registers yield nothing")
	}
	if a := parseHAMiAlloc("GPU-1,NVIDIA,1000,10:GPU-2,NVIDIA,2000,20:;GPU-3,NVIDIA,500,5:;"); len(a) != 3 || a[2].container != 1 || a[1].memMiB != 2000 {
		t.Fatalf("alloc = %+v", a)
	}
}

// ----- DCGM -----

const dcgmText = `# HELP DCGM_FI_DEV_GPU_UTIL GPU utilization (in %).
DCGM_FI_DEV_GPU_UTIL{gpu="0",UUID="GPU-aaaa",device="nvidia0",modelName="NVIDIA A10",Hostname="h1",namespace="ai",pod="llm"} 37
DCGM_FI_DEV_FB_USED{gpu="0",UUID="GPU-aaaa",modelName="NVIDIA A10",Hostname="h1"} 6144
DCGM_FI_DEV_FB_FREE{gpu="0",UUID="GPU-aaaa",modelName="NVIDIA A10",Hostname="h1"} 16384
DCGM_FI_DEV_FB_RESERVED{gpu="0",UUID="GPU-aaaa",modelName="NVIDIA A10",Hostname="h1"} 0
DCGM_FI_DEV_GPU_TEMP{gpu="0",UUID="GPU-aaaa",modelName="NVIDIA A10",Hostname="h1"} 54
DCGM_FI_DEV_POWER_USAGE{gpu="0",UUID="GPU-aaaa",modelName="NVIDIA A10",Hostname="h1"} 61.5
DCGM_FI_DEV_GPU_UTIL{gpu="1",UUID="GPU-bbbb",modelName="NVIDIA A100",Hostname="h1",GPU_I_ID="1",GPU_I_PROFILE="1g.10gb"} 80
DCGM_FI_DEV_GPU_UTIL{gpu="9",UUID="GPU-zzzz",modelName="spoof",Hostname="another-host"} 99
DCGM_FI_DEV_SM_CLOCK{gpu="0",UUID="GPU-aaaa"} 1500`

// gpuClient scripts the trust anchors and exporter responses.
type gpuClient struct {
	vmClient
	operatorNS string
	opState    kube.State
	dcgmState  kube.State
	scraped    []string
}

func (f *gpuClient) List(ctx context.Context, d resource.Definition, ns string, mp, mi int, fn func(json.RawMessage) error) (string, bool, kube.State) {
	switch d.Plural {
	case "clusterpolicies":
		if f.opState != "" {
			return "", false, f.opState
		}
		_ = fn(json.RawMessage(`{"metadata":{"name":"cluster-policy"},"status":{"namespace":"` + f.operatorNS + `"}}`))
		return "1", true, kube.Responded
	case "kubevirts":
		return "", false, kube.Missing
	}
	return f.vmClient.List(ctx, d, ns, mp, mi, fn)
}

func (f *gpuClient) ScrapeExporter(ctx context.Context, e kube.Exporter, ns, pod string, fn func([]byte) error) kube.State {
	f.scraped = append(f.scraped, ns+"/"+pod)
	if f.dcgmState != "" {
		return f.dcgmState
	}
	if e != kube.DCGM {
		return kube.Missing
	}
	for _, l := range strings.Split(dcgmText, "\n") {
		_ = fn([]byte(l))
	}
	return kube.Responded
}

func TestTrustedDCGMExporterMetricsAndIdentity(t *testing.T) {
	c := &gpuClient{operatorNS: "gpu-operator"}
	e := gpuEngine(t, c)
	syncAll(e, map[string][]json.RawMessage{
		"nodes": {gpuNode(t, "h1", map[string]string{"nvidia.com/gpu": "1"}, nil, nil)},
		"pods": {
			exporterPod(t, "gpu-operator", "nvidia-dcgm-exporter-zz", "h1", "nvidia-dcgm-exporter", 9400, "DaemonSet"),
			exporterPod(t, "tenant", "nvidia-dcgm-exporter-aa", "h1", "nvidia-dcgm-exporter", 9400, "DaemonSet"),        // untrusted namespace
			exporterPod(t, "gpu-operator", "nvidia-dcgm-exporter-ab", "h1", "nvidia-dcgm-exporter", 9400, "ReplicaSet"), // not a DaemonSet
			exporterPod(t, "gpu-operator", "nvidia-dcgm-exporter-ac", "h1", "nvidia-dcgm-exporter", 8080, "DaemonSet"),  // wrong port
		},
	})
	if !e.pollGPU(t.Context()) {
		t.Fatal("pods are synced")
	}
	if len(c.scraped) != 1 || c.scraped[0] != "gpu-operator/nvidia-dcgm-exporter-zz" {
		t.Fatalf("scraped %v: only the genuine exporter may be read", c.scraped)
	}
	cv := e.view()
	if cv.DCGM != FeedFresh || !strings.Contains(cv.DCGMNote, "outside trusted namespaces ignored") || !strings.Contains(cv.DCGMNote, "another host rejected") {
		t.Fatalf("feed %v %q", cv.DCGM, cv.DCGMNote)
	}
	if strings.Join(cv.GPUTrusted, ",") != "gpu-operator" {
		t.Fatalf("trusted = %v", cv.GPUTrusted)
	}
	h := cv.GPUHosts[0]
	if len(h.GPUs) != 2 {
		t.Fatalf("GPUs = %+v (the spoofed host's series must be rejected)", h.GPUs)
	}
	a := h.GPUs[0]
	if a.UUID != "GPU-aaaa" || a.Model != "NVIDIA A10" || a.Util.Percent() != 37 || math.Abs(a.Mem.Used-6) > 1e-9 || a.Mem.Allocatable != 22 ||
		a.TempC != 54 || a.PowerW != 61.5 || strings.Join(a.Observed, ",") != "ai/llm" {
		t.Fatalf("DCGM GPU = %+v", a)
	}
	if b := h.GPUs[1]; b.Util.State != FeedAbsent || len(b.MIG) != 1 || b.MIG[0].Profile != "1g.10gb" || b.MIG[0].Util.Percent() != 80 {
		t.Fatalf("MIG instance must not become physical utilization: %+v", b)
	}
	// The exporter fails next: values kept but stale.
	c.dcgmState = kube.TimedOut
	e.pollGPU(t.Context())
	cv = e.view()
	if cv.DCGM != FeedStale || cv.GPUHosts[0].GPUs[0].Util.State != FeedStale || cv.GPUHosts[0].GPUs[0].Util.Percent() != -1 {
		t.Fatalf("stale: %v %+v", cv.DCGM, cv.GPUHosts[0].GPUs[0].Util)
	}
	// pods/proxy denied: restricted, explicitly.
	c.dcgmState = kube.Forbidden
	e.pollGPU(t.Context())
	if cv = e.view(); cv.DCGM != FeedRestricted || !strings.Contains(cv.DCGMNote, "pods/proxy") {
		t.Fatalf("restricted: %v %q", cv.DCGM, cv.DCGMNote)
	}
}

func TestNoTrustAnchorMeansNoScrape(t *testing.T) {
	c := &gpuClient{opState: kube.Missing}
	e := gpuEngine(t, c)
	syncAll(e, map[string][]json.RawMessage{
		"nodes": {gpuNode(t, "h1", map[string]string{"nvidia.com/gpu": "1"}, nil, nil)},
		"pods":  {exporterPod(t, "monitoring", "dcgm-exporter-x", "h1", "dcgm-exporter", 9400, "DaemonSet")},
	})
	e.pollGPU(t.Context())
	cv := e.view()
	if len(c.scraped) != 0 || cv.DCGM != FeedAbsent || !strings.Contains(cv.DCGMNote, "--gpu-metrics-namespace") {
		t.Fatalf("an exporter is never trusted by name: scraped=%v %v %q", c.scraped, cv.DCGM, cv.DCGMNote)
	}
	// Explicitly configured trust admits the same exporter.
	e2 := gpuEngine(t, c, "monitoring")
	syncAll(e2, map[string][]json.RawMessage{
		"nodes": {gpuNode(t, "h1", map[string]string{"nvidia.com/gpu": "1"}, nil, nil)},
		"pods":  {exporterPod(t, "monitoring", "dcgm-exporter-x", "h1", "dcgm-exporter", 9400, "DaemonSet")},
	})
	e2.pollGPU(t.Context())
	if len(c.scraped) != 1 || e2.view().DCGM != FeedFresh {
		t.Fatalf("configured namespace: scraped=%v %v", c.scraped, e2.view().DCGM)
	}
}

func TestGPULiveSourceWithoutGPUsOrKubeVirt(t *testing.T) {
	c := &gpuClient{opState: kube.Missing, vmClient: vmClient{
		states:  map[string]kube.State{"virtualmachines": kube.Missing, "virtualmachineinstances": kube.Missing},
		scraped: make(chan string, 1),
		lists:   map[string][]json.RawMessage{"nodes": {gpuNode(t, "n1", nil, nil, nil)}},
	}}
	src := startWith([]*clusterEngine{newGPUEngine(Target{Name: "plain"}, c, nil)})
	defer src.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for {
		cv := src.Snapshot().Clusters[0]
		if cv.Sync == SyncSynced && cv.DCGMNote != "" {
			if cv.Watch != WatchLive || len(cv.GPUHosts) != 0 || cv.DCGM != FeedAbsent || cv.VMs != nil {
				t.Fatalf("no GPUs: %+v", cv)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("not settled: %+v", cv)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// DCGM VRAM needs both used and free; stale temperature/power carry the sample state.
func TestDCGMIncompleteMemoryAndStaleScalars(t *testing.T) {
	e := gpuEngine(t, nil)
	syncAll(e, map[string][]json.RawMessage{"nodes": {gpuNode(t, "h1", map[string]string{"nvidia.com/gpu": "1"}, nil, nil)}})
	acc := map[string]*dcgmGPU{}
	for _, l := range []string{
		`DCGM_FI_DEV_FB_USED{gpu="0",UUID="GPU-a"} 20000`,
		`DCGM_FI_DEV_GPU_TEMP{gpu="0",UUID="GPU-a"} 70`,
	} {
		name, lab, v, _ := parseSeriesIn([]byte(l), dcgmSeries)
		addDCGM(acc, name, lab, v, "h1", "p")
	}
	e.dcgm = map[string]dcgmSample{"h1": {at: e.now(), gpus: acc}}
	g := e.view().GPUHosts[0].GPUs[0]
	if g.Mem.State != FeedAbsent || g.MemoryMiB != 0 {
		t.Fatalf("VRAM without FB_FREE must be unavailable, not 100%%: %+v", g)
	}
	if g.Measured != FeedFresh || !g.HasTemp {
		t.Fatalf("fresh temperature: %+v", g)
	}
	e.dcgm = map[string]dcgmSample{"h1": {at: e.now(), gpus: acc, stale: true}}
	if g := e.view().GPUHosts[0].GPUs[0]; g.Measured != FeedStale {
		t.Fatalf("stale sample: %+v", g.Measured)
	}
}

// HAMi monitor usage belongs to the container it was measured for.
func TestHAMiUsageIsPerContainer(t *testing.T) {
	e := gpuEngine(t, nil)
	reg := `[{"id":"GPU-aaaa","count":10,"devmem":24576,"devcore":100,"type":"A10","health":true}]`
	pod := jsonOf(t, map[string]any{
		"metadata": map[string]any{"name": "two", "namespace": "ai", "uid": "u2",
			"annotations": map[string]any{"hami.io/vgpu-devices-allocated": "GPU-aaaa,NVIDIA,4096,10:;GPU-aaaa,NVIDIA,4096,10:;"}},
		"spec": map[string]any{"nodeName": "h1", "containers": []any{
			map[string]any{"name": "first", "resources": map[string]any{"limits": map[string]any{"nvidia.com/gpu": "1"}}},
			map[string]any{"name": "second", "resources": map[string]any{"limits": map[string]any{"nvidia.com/gpu": "1"}}}}},
		"status": map[string]any{"phase": "Running"},
	})
	syncAll(e, map[string][]json.RawMessage{
		"nodes": {gpuNode(t, "h1", map[string]string{"nvidia.com/gpu": "10"}, nil, map[string]any{"hami.io/node-nvidia-register": reg})},
		"pods":  {pod},
	})
	acc := map[string]*hamiUsage{}
	for _, l := range []string{
		`vGPU_device_memory_usage_in_bytes{podnamespace="ai",podname="two",ctrname="first",deviceuuid="GPU-aaaa"} 1073741824`,
		`vGPU_device_memory_limit_in_bytes{podnamespace="ai",podname="two",ctrname="first",deviceuuid="GPU-aaaa"} 4294967296`,
		`vGPU_device_memory_usage_in_bytes{podnamespace="ai",podname="two",ctrname="second",deviceuuid="GPU-aaaa"} 3221225472`,
		`vGPU_device_memory_limit_in_bytes{podnamespace="ai",podname="two",ctrname="second",deviceuuid="GPU-aaaa"} 4294967296`,
	} {
		name, lab, v, _ := parseSeriesIn([]byte(l), hamiSeries)
		addHAMi(acc, name, lab, v)
	}
	e.hami = map[string]hamiSample{"h1": {at: e.now(), shares: acc}}
	sh := e.view().GPUHosts[0].GPUs[0].Shares
	if len(sh) != 2 || sh[0].MemUsed.Allocatable != 4 || sh[1].MemUsed.Allocatable != 4 {
		t.Fatalf("shares = %+v", sh)
	}
	got := map[string]float64{sh[0].ContainerName: sh[0].MemUsed.Used, sh[1].ContainerName: sh[1].MemUsed.Used}
	if got["first"] != 1 || got["second"] != 3 {
		t.Fatalf("per-container usage = %v", got)
	}
	if parseHAMiAlloc("GPU-1,NVIDIA,lots,10:;") != nil || parseHAMiRegister("GPU-1,x,15360,100,T4,0,true:") != nil {
		t.Fatal("unparseable numbers must skip the entry")
	}
}
