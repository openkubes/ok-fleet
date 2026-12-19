package topology

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
)

// GPU visibility keeps four observed facts apart and never derives one from
// another:
//   - Resources: what a node advertises (extended resources, from the API);
//   - Consumers: what Pods and VMs requested of them (scheduling facts);
//   - Physical GPUs: devices identified by UUID by DCGM or HAMi;
//   - Utilization: measured by DCGM (physical) or the HAMi monitor (virtual).
// A GPU count from a resource is not a physical GPU; an allocation is not
// utilization.

// GPUResourceKind classifies an advertised GPU-related extended resource.
type GPUResourceKind string

const (
	ResGPU         GPUResourceKind = "GPU"
	ResShared      GPUResourceKind = "shared GPU"
	ResMIG         GPUResourceKind = "MIG"
	ResHAMi        GPUResourceKind = "HAMi share"
	ResPassthrough GPUResourceKind = "passthrough"
	ResMediated    GPUResourceKind = "mediated vGPU"
	ResDevice      GPUResourceKind = "NVIDIA device"
)

// GPUResource is one advertised resource on a node and its allocation.
type GPUResource struct {
	Name                             string
	Kind                             GPUResourceKind
	Capacity, Allocatable, Allocated int64
}

// GPUConsumer is a Pod (or the VM behind a virt-launcher Pod) requesting GPU
// resources: an allocation, not a measurement.
type GPUConsumer struct {
	Namespace, Pod string
	VM             string // namespace/name when the Pod is a VM's launcher
	Requests       map[string]int64
	Phase          Phase
	Terminating    bool
}

// VGPUShare is one HAMi allocation of a physical GPU to a Pod container
// (from HAMi's own Pod annotation), with the HAMi monitor's measurements.
type VGPUShare struct {
	Namespace, Pod string
	Container      int    // index in HAMi's annotation
	ContainerName  string // the Pod's container at that index
	MemMiB, Cores  int64
	MemUsed        Meter // GiB of the share's memory limit (HAMi monitor)
	Util           Meter // percent of the GPU (HAMi monitor)
}

// MIGInstance is a MIG GPU instance reported by DCGM.
type MIGInstance struct {
	ID, Profile string
	Util        Meter
}

// PhysicalGPU is a GPU identified by UUID by DCGM and/or HAMi.
type PhysicalGPU struct {
	UUID, Model, Index string
	Sources            []string // "DCGM", "HAMi"
	MemoryMiB          float64  // total frame buffer (DCGM used+free+reserved, or HAMi devmem)
	Util               Meter    // percent (Allocatable 100), DCGM
	Mem                Meter    // GiB used of total, DCGM
	TempC, PowerW      float64
	HasTemp, HasPower  bool
	Measured           FeedState // freshness of the DCGM sample (temperature, power)
	Healthy            string    // HAMi health: "yes", "no", ""
	HAMiSlots          int64     // HAMi split count
	HAMiCores          int64
	Shares             []VGPUShare
	MIG                []MIGInstance
	Observed           []string // namespace/pod reported by DCGM on this GPU
}

// GPUHost is one node with GPU resources, labels or identified GPUs.
type GPUHost struct {
	Node       string
	Ready      bool
	Labels     map[string]string // nvidia.com/* node labels (GPU feature discovery)
	Resources  []GPUResource
	Consumers  []GPUConsumer
	GPUs       []PhysicalGPU
	CPU, Mem   Meter
	Unverified int // HAMi Pod allocations naming a GPU not registered on this node
}

// ----- records -----

// dcgmGPU is one physical GPU from one DCGM scrape.
type dcgmGPU struct {
	index, model                  string
	util, used, free, reserved    float64
	temp, power                   float64
	hasUtil, hasFB, hasTemp, hasP bool
	hasFree                       bool
	mig                           map[string]*MIGInstance
	pods                          map[string]bool
}

type dcgmSample struct {
	at    time.Time
	stale bool
	gpus  map[string]*dcgmGPU // UUID
}

type hamiUsage struct {
	used, limit, util          float64
	hasUsed, hasLimit, hasUtil bool
}

type hamiSample struct {
	at     time.Time
	stale  bool
	shares map[string]*hamiUsage // namespace/pod@uuid
}

var dcgmSeries = map[string]bool{
	"DCGM_FI_DEV_GPU_UTIL": true, "DCGM_FI_DEV_FB_USED": true, "DCGM_FI_DEV_FB_FREE": true,
	"DCGM_FI_DEV_FB_RESERVED": true, "DCGM_FI_DEV_GPU_TEMP": true, "DCGM_FI_DEV_POWER_USAGE": true,
}

var hamiSeries = map[string]bool{
	"vGPU_device_memory_usage_in_bytes": true, "vGPU_device_memory_limit_in_bytes": true,
	"Device_utilization_desc_of_container": true,
}

// addDCGM folds one parsed DCGM line into acc (UUID → GPU). The endpoint
// identity check: a series naming another host (Hostname label neither the
// exporter's node nor its Pod) is rejected.
func addDCGM(acc map[string]*dcgmGPU, name string, l map[string]string, v float64, node, pod string) (mismatch bool) {
	uuid := l["UUID"]
	if uuid == "" || len(acc) >= 1024 && acc[uuid] == nil {
		return false
	}
	if h := l["Hostname"]; h != "" && h != node && h != pod {
		return true
	}
	g := acc[uuid]
	if g == nil {
		g = &dcgmGPU{mig: map[string]*MIGInstance{}, pods: map[string]bool{}}
		acc[uuid] = g
	}
	g.index, g.model = firstNonEmpty(g.index, l["gpu"]), firstNonEmpty(g.model, l["modelName"])
	if ns, p := l["namespace"], l["pod"]; ns != "" && p != "" && len(g.pods) < 64 {
		g.pods[ns+"/"+p] = true
	}
	if id := l["GPU_I_ID"]; id != "" {
		if name == "DCGM_FI_DEV_GPU_UTIL" {
			m := g.mig[id]
			if m == nil {
				m = &MIGInstance{ID: id, Profile: l["GPU_I_PROFILE"]}
				g.mig[id] = m
			}
			m.Util = Meter{Used: v, Allocatable: 100, Unit: "%", State: FeedFresh}
		}
		return false
	}
	switch name {
	case "DCGM_FI_DEV_GPU_UTIL":
		g.util, g.hasUtil = v, true
	case "DCGM_FI_DEV_FB_USED":
		g.used, g.hasFB = v, true
	case "DCGM_FI_DEV_FB_FREE":
		g.free, g.hasFree = v, true
	case "DCGM_FI_DEV_FB_RESERVED":
		g.reserved = v
	case "DCGM_FI_DEV_GPU_TEMP":
		g.temp, g.hasTemp = v, true
	case "DCGM_FI_DEV_POWER_USAGE":
		g.power, g.hasP = v, true
	}
	return false
}

// addHAMi folds one HAMi monitor line into acc (namespace/pod@uuid).
func addHAMi(acc map[string]*hamiUsage, name string, l map[string]string, v float64) {
	ns, pod, ctr, uuid := l["podnamespace"], l["podname"], l["ctrname"], l["deviceuuid"]
	if ns == "" || pod == "" || uuid == "" || len(acc) >= maxObjectsPerResource {
		return
	}
	k := ns + "/" + pod + "/" + ctr + "@" + uuid
	u := acc[k]
	if u == nil {
		u = &hamiUsage{}
		acc[k] = u
	}
	switch name {
	case "vGPU_device_memory_usage_in_bytes":
		u.used, u.hasUsed = u.used+v, true
	case "vGPU_device_memory_limit_in_bytes":
		u.limit, u.hasLimit = u.limit+v, true
	case "Device_utilization_desc_of_container":
		u.util, u.hasUtil = v, true
	}
}

// ----- HAMi annotations -----

type hamiDevice struct {
	uuid, model, health  string
	count, memMiB, cores int64
}

// parseHAMiRegister reads hami.io/node-nvidia-register in its JSON form or the
// legacy "id,count,devmem,devcore,type,numa,health:" form.
func parseHAMiRegister(s string) []hamiDevice {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []hamiDevice
	if strings.HasPrefix(s, "[") {
		var js []struct {
			ID      string `json:"id"`
			Count   int64  `json:"count"`
			Devmem  int64  `json:"devmem"`
			Devcore int64  `json:"devcore"`
			Type    string `json:"type"`
			Health  *bool  `json:"health"`
		}
		if json.Unmarshal([]byte(s), &js) != nil {
			return nil
		}
		for _, d := range js {
			if strings.HasPrefix(d.ID, "GPU-") || strings.HasPrefix(d.ID, "MIG-") {
				out = append(out, hamiDevice{uuid: d.ID, count: d.Count, memMiB: d.Devmem, cores: d.Devcore, model: d.Type, health: boolText(d.Health)})
			}
		}
		return out
	}
	for _, dev := range strings.Split(s, ":") {
		f := strings.Split(dev, ",")
		if len(f) < 5 || !strings.HasPrefix(f[0], "GPU-") {
			continue
		}
		d := hamiDevice{uuid: f[0], model: f[4]}
		var e1, e2, e3 error
		d.count, e1 = strconv.ParseInt(f[1], 10, 64)
		d.memMiB, e2 = strconv.ParseInt(f[2], 10, 64)
		d.cores, e3 = strconv.ParseInt(f[3], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		if last := f[len(f)-1]; last == "true" || last == "false" {
			d.health = map[string]string{"true": "yes", "false": "no"}[last]
		}
		out = append(out, d)
	}
	return out
}

func boolText(b *bool) string {
	if b == nil {
		return ""
	}
	return map[bool]string{true: "yes", false: "no"}[*b]
}

type hamiAlloc struct {
	container     int
	uuid          string
	memMiB, cores int64
}

// parseHAMiAlloc reads hami.io/vgpu-devices-allocated:
// "uuid,type,mem,cores:uuid,…;" with one ';'-separated group per container.
func parseHAMiAlloc(s string) []hamiAlloc {
	var out []hamiAlloc
	for ci, group := range strings.Split(s, ";") {
		for _, dev := range strings.Split(group, ":") {
			f := strings.Split(strings.TrimSpace(dev), ",")
			if len(f) < 4 || !strings.HasPrefix(f[0], "GPU-") && !strings.HasPrefix(f[0], "MIG-") {
				continue
			}
			a := hamiAlloc{container: ci, uuid: f[0]}
			var e1, e2 error
			a.memMiB, e1 = strconv.ParseInt(f[2], 10, 64)
			a.cores, e2 = strconv.ParseInt(f[3], 10, 64)
			if e1 != nil || e2 != nil {
				continue
			}
			out = append(out, a)
		}
	}
	return out
}

// ----- composition -----

type gpuCaches struct {
	nodes     map[string]nodeRec
	pods      map[string]podRec
	vmis      map[string]vmiRec
	pci, mdev map[string]bool // KubeVirt permitted host-device resource names
	dcgm      map[string]dcgmSample
	hami      map[string]hamiSample
	metrics   map[string]nodeSample
	feed      FeedState
	now       time.Time
}

func (c gpuCaches) kind(name string) (GPUResourceKind, bool) {
	switch {
	case c.pci[name]:
		return ResPassthrough, true
	case c.mdev[name]:
		return ResMediated, true
	case name == "nvidia.com/gpu":
		return ResGPU, true
	case name == "nvidia.com/gpu.shared":
		return ResShared, true
	case strings.HasPrefix(name, "nvidia.com/mig-"):
		return ResMIG, true
	case name == "nvidia.com/gpumem" || name == "nvidia.com/gpucores" || name == "nvidia.com/gpumem-percentage":
		return ResHAMi, true
	case strings.HasPrefix(name, "nvidia.com/"):
		return ResDevice, true
	}
	return "", false
}

// buildGPU composes the GPU hosts of a cluster, sorted by node name.
func buildGPU(c gpuCaches) []GPUHost {
	vmOfVMI := map[string]string{}
	for _, i := range c.vmis {
		if i.ownerVM != "" {
			vmOfVMI[i.uid] = nsName(i.namespace, i.name)
		}
	}
	hosts := map[string]*GPUHost{}
	host := func(n string) *GPUHost {
		h := hosts[n]
		if h == nil {
			h = &GPUHost{Node: n}
			if rec, ok := c.nodes[n]; ok {
				h.Ready, h.Labels = rec.ready, rec.nvidia
				h.CPU, h.Mem = nodeMeters(rec, c.metrics[n], c.feed)
			}
			hosts[n] = h
		}
		return h
	}
	for _, rec := range c.nodes {
		names := map[string]bool{}
		for k := range rec.extCap {
			names[k] = true
		}
		for k := range rec.extAlloc {
			names[k] = true
		}
		for k := range names {
			if kind, ok := c.kind(k); ok {
				h := host(rec.name)
				h.Resources = append(h.Resources, GPUResource{Name: k, Kind: kind, Capacity: rec.extCap[k], Allocatable: rec.extAlloc[k]})
			}
		}
		if len(rec.nvidia) > 0 || rec.hamiRegister != "" {
			host(rec.name)
		}
	}
	// Consumers: scheduled, non-terminal Pods requesting GPU resources.
	for _, p := range c.pods {
		if p.node == "" || p.phase == PhaseSucceeded || p.phase == PhaseFailed {
			continue
		}
		req := map[string]int64{}
		for k, v := range p.gpu {
			if _, ok := c.kind(k); ok && v > 0 {
				req[k] = v
			}
		}
		if len(req) == 0 {
			continue
		}
		h := host(p.node)
		con := GPUConsumer{Namespace: p.namespace, Pod: p.name, Requests: req, Phase: p.phase, Terminating: p.terminating}
		if p.kubevirt == "virt-launcher" && p.ownerKind == "VirtualMachineInstance" {
			con.VM = vmOfVMI[p.ownerUID]
		}
		h.Consumers = append(h.Consumers, con)
		for k, v := range req {
			found := false
			for i := range h.Resources {
				if h.Resources[i].Name == k {
					h.Resources[i].Allocated += v
					found = true
				}
			}
			if !found { // requested on a node that does not advertise it
				kind, _ := c.kind(k)
				h.Resources = append(h.Resources, GPUResource{Name: k, Kind: kind, Allocated: v})
			}
		}
	}
	// Physical GPUs: HAMi register and DCGM, merged by UUID.
	for name, rec := range c.nodes {
		devs := parseHAMiRegister(rec.hamiRegister)
		_, hasDCGM := c.dcgm[name]
		if len(devs) == 0 && !hasDCGM {
			continue
		}
		h := host(name)
		byUUID := map[string]*PhysicalGPU{}
		order := []string{}
		get := func(uuid string) *PhysicalGPU {
			g := byUUID[uuid]
			if g == nil {
				g = &PhysicalGPU{UUID: uuid, Util: Meter{Unit: "%", State: FeedAbsent}, Mem: Meter{Unit: "GiB", State: FeedAbsent}}
				byUUID[uuid] = g
				order = append(order, uuid)
			}
			return g
		}
		for _, d := range devs {
			g := get(d.uuid)
			g.Sources = append(g.Sources, "HAMi")
			g.Model, g.MemoryMiB, g.Healthy, g.HAMiSlots, g.HAMiCores = d.model, float64(d.memMiB), d.health, d.count, d.cores
		}
		if s, ok := c.dcgm[name]; ok {
			state := FeedFresh
			if s.stale || c.now.Sub(s.at) > guestFreshFor {
				state = FeedStale
			}
			for uuid, d := range s.gpus {
				g := get(uuid)
				g.Sources = append(g.Sources, "DCGM")
				g.Index, g.Model = d.index, firstNonEmpty(d.model, g.Model)
				if d.hasUtil {
					g.Util = Meter{Used: min(100, d.util), Allocatable: 100, Unit: "%", State: state}
				}
				if total := d.used + d.free + d.reserved; d.hasFB && d.hasFree && total > 0 {
					g.MemoryMiB = total
					g.Mem = Meter{Used: d.used / 1024, Allocatable: total / 1024, Unit: "GiB", State: state}
				}
				g.TempC, g.HasTemp, g.PowerW, g.HasPower, g.Measured = d.temp, d.hasTemp, d.power, d.hasP, state
				for _, m := range d.mig {
					mi := *m
					mi.Util.State = state
					g.MIG = append(g.MIG, mi)
				}
				sort.Slice(g.MIG, func(i, j int) bool { return g.MIG[i].ID < g.MIG[j].ID })
				for p := range d.pods {
					g.Observed = append(g.Observed, p)
				}
				sort.Strings(g.Observed)
			}
		}
		// HAMi shares: only allocations naming a GPU registered on the Pod's node.
		hs, hasMon := c.hami[name]
		monState := FeedFresh
		if hasMon && (hs.stale || c.now.Sub(hs.at) > guestFreshFor) {
			monState = FeedStale
		}
		for _, p := range c.pods {
			if p.node != name || p.hamiAlloc == "" || p.phase == PhaseSucceeded || p.phase == PhaseFailed {
				continue
			}
			for _, a := range parseHAMiAlloc(p.hamiAlloc) {
				g, ok := byUUID[a.uuid]
				if !ok || !contains(g.Sources, "HAMi") || !hamiRequest(p.gpu) {
					h.Unverified++
					continue
				}
				sh := VGPUShare{Namespace: p.namespace, Pod: p.name, Container: a.container, MemMiB: a.memMiB, Cores: a.cores,
					MemUsed: Meter{Unit: "GiB", State: FeedAbsent}, Util: Meter{Unit: "%", State: FeedAbsent}}
				ctr := ""
				if a.container < len(p.containers) {
					ctr = p.containers[a.container]
				}
				sh.ContainerName = ctr
				if u, ok := hs.shares[nsName(p.namespace, p.name)+"/"+ctr+"@"+a.uuid]; hasMon && ok && ctr != "" {
					if u.hasUsed && u.hasLimit && u.limit > 0 {
						sh.MemUsed = Meter{Used: u.used / (1 << 30), Allocatable: u.limit / (1 << 30), Unit: "GiB", State: monState}
					}
					if u.hasUtil {
						sh.Util = Meter{Used: min(100, u.util), Allocatable: 100, Unit: "%", State: monState}
					}
				}
				g.Shares = append(g.Shares, sh)
			}
		}
		for _, uuid := range order {
			g := byUUID[uuid]
			sort.Slice(g.Shares, func(i, j int) bool {
				return nsName(g.Shares[i].Namespace, g.Shares[i].Pod) < nsName(g.Shares[j].Namespace, g.Shares[j].Pod)
			})
			h.GPUs = append(h.GPUs, *g)
		}
		sort.Slice(h.GPUs, func(i, j int) bool {
			if h.GPUs[i].Index != h.GPUs[j].Index {
				return h.GPUs[i].Index < h.GPUs[j].Index
			}
			return h.GPUs[i].UUID < h.GPUs[j].UUID
		})
	}
	out := make([]GPUHost, 0, len(hosts))
	for _, h := range hosts {
		sort.Slice(h.Resources, func(i, j int) bool { return h.Resources[i].Name < h.Resources[j].Name })
		sort.Slice(h.Consumers, func(i, j int) bool {
			return nsName(h.Consumers[i].Namespace, h.Consumers[i].Pod) < nsName(h.Consumers[j].Namespace, h.Consumers[j].Pod)
		})
		out = append(out, *h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Node < out[j].Node })
	return out
}

// hamiRequest reports a Pod requesting a resource HAMi schedules. HAMi writes
// its allocation annotation only for such Pods; an annotation on any other Pod
// is not a HAMi allocation (any Pod author can set annotations).
func hamiRequest(req map[string]int64) bool {
	for _, k := range []string{"nvidia.com/gpu", "nvidia.com/gpumem", "nvidia.com/gpucores", "nvidia.com/gpumem-percentage"} {
		if req[k] > 0 {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
