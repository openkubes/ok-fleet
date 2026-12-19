package topology

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openkubes/ok-fleet/internal/kube"
)

// kubevirt decodes KubeVirt VirtualMachines and VirtualMachineInstances, parses
// the allowlisted virt-handler metrics and composes the VM view. Identities are
// UIDs: a VM joins its VMI only through the VMI's VirtualMachine owner UID, and
// a launcher Pod joins its VMI only through the Pod's owner UID.

var (
	defVMs          = kube.VirtualMachines
	defVMIs         = kube.VirtualMachineInstances
	defPodMetrics   = kube.PodMetrics
	defKubeVirts    = kube.KubeVirts
	vmLabels        = []string{"virtualmachines", "virtualmachineinstances"}
	maxHandlers     = 256
	maxLauncherRows = 5000
)

type vmRec struct {
	uid, namespace, name        string
	status, runStrategy, reason string
	instancetype, memory        string
	gpuDevices                  []string // deviceName of spec gpus and hostDevices
	ready                       bool
	vcpus                       int
	created                     time.Time
}

type vmiRec struct {
	uid, namespace, name, ownerVM string
	phase, node, memory, reason   string
	migSource, migTarget          string
	migrating                     bool
	ready, agent, terminating     bool
	vcpus                         int
	created                       time.Time
}

type cpuJSON struct {
	Cores   int `json:"cores"`
	Sockets int `json:"sockets"`
	Threads int `json:"threads"`
}

// vcpus is cores × sockets × threads, or 0 when no topology is specified.
func (c *cpuJSON) vcpus() int {
	if c == nil || c.Cores == 0 && c.Sockets == 0 && c.Threads == 0 {
		return 0
	}
	return max(1, c.Cores) * max(1, c.Sockets) * max(1, c.Threads)
}

type domainJSON struct {
	Devices struct {
		GPUs []struct {
			DeviceName string `json:"deviceName"`
		} `json:"gpus"`
		HostDevices []struct {
			DeviceName string `json:"deviceName"`
		} `json:"hostDevices"`
	} `json:"devices"`
	CPU    *cpuJSON `json:"cpu"`
	Memory *struct {
		Guest string `json:"guest"`
	} `json:"memory"`
	Resources struct {
		Requests struct {
			Memory string `json:"memory"`
		} `json:"requests"`
	} `json:"resources"`
}

func (d domainJSON) memory() string {
	if d.Memory != nil && d.Memory.Guest != "" {
		return d.Memory.Guest
	}
	return d.Resources.Requests.Memory
}

type conditionJSON struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

func created(m metaJSON) time.Time {
	t, _ := time.Parse(time.RFC3339, m.CreationTimestamp)
	return t
}

func decodeVM(raw []byte) (vmRec, bool) {
	var v struct {
		Metadata metaJSON `json:"metadata"`
		Spec     struct {
			Running      *bool  `json:"running"`
			RunStrategy  string `json:"runStrategy"`
			Instancetype *struct {
				Name string `json:"name"`
			} `json:"instancetype"`
			Template struct {
				Spec struct {
					Domain domainJSON `json:"domain"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
		Status struct {
			PrintableStatus string          `json:"printableStatus"`
			Ready           bool            `json:"ready"`
			Conditions      []conditionJSON `json:"conditions"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Metadata.Name == "" || v.Metadata.UID == "" {
		return vmRec{}, false
	}
	r := vmRec{
		uid: v.Metadata.UID, namespace: v.Metadata.Namespace, name: v.Metadata.Name,
		status: v.Status.PrintableStatus, ready: v.Status.Ready, runStrategy: v.Spec.RunStrategy,
		vcpus: v.Spec.Template.Spec.Domain.CPU.vcpus(), memory: v.Spec.Template.Spec.Domain.memory(),
		created: created(v.Metadata),
	}
	if r.runStrategy == "" && v.Spec.Running != nil {
		r.runStrategy = map[bool]string{true: "Always", false: "Halted"}[*v.Spec.Running]
	}
	if v.Spec.Instancetype != nil {
		r.instancetype = v.Spec.Instancetype.Name
	}
	devs := v.Spec.Template.Spec.Domain.Devices
	for _, g := range devs.GPUs {
		r.gpuDevices = append(r.gpuDevices, g.DeviceName)
	}
	for _, h := range devs.HostDevices {
		r.gpuDevices = append(r.gpuDevices, h.DeviceName)
	}
	for _, c := range v.Status.Conditions {
		if c.Type == "Failure" && c.Status == "True" {
			r.reason = firstNonEmpty(c.Message, c.Reason)
		}
	}
	return r, true
}

func decodeVMI(raw []byte) (vmiRec, bool) {
	var v struct {
		Metadata metaJSON `json:"metadata"`
		Spec     struct {
			Domain domainJSON `json:"domain"`
		} `json:"spec"`
		Status struct {
			Phase              string          `json:"phase"`
			NodeName           string          `json:"nodeName"`
			Reason             string          `json:"reason"`
			Conditions         []conditionJSON `json:"conditions"`
			CurrentCPUTopology *cpuJSON        `json:"currentCPUTopology"`
			Memory             *struct {
				GuestCurrent string `json:"guestCurrent"`
			} `json:"memory"`
			MigrationState *struct {
				SourceNode string `json:"sourceNode"`
				TargetNode string `json:"targetNode"`
				Completed  bool   `json:"completed"`
				Failed     bool   `json:"failed"`
			} `json:"migrationState"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Metadata.Name == "" || v.Metadata.UID == "" {
		return vmiRec{}, false
	}
	r := vmiRec{
		uid: v.Metadata.UID, namespace: v.Metadata.Namespace, name: v.Metadata.Name,
		phase: v.Status.Phase, node: v.Status.NodeName, reason: v.Status.Reason,
		terminating: v.Metadata.DeletionTimestamp != nil, created: created(v.Metadata),
		vcpus: v.Status.CurrentCPUTopology.vcpus(), memory: v.Spec.Domain.memory(),
	}
	if r.vcpus == 0 {
		r.vcpus = v.Spec.Domain.CPU.vcpus()
	}
	if v.Status.Memory != nil && v.Status.Memory.GuestCurrent != "" {
		r.memory = v.Status.Memory.GuestCurrent
	}
	for _, o := range v.Metadata.OwnerReferences {
		if o.Kind == "VirtualMachine" {
			r.ownerVM = o.UID
		}
	}
	for _, c := range v.Status.Conditions {
		switch c.Type {
		case "Ready":
			r.ready = c.Status == "True"
		case "AgentConnected":
			r.agent = c.Status == "True"
		}
	}
	if m := v.Status.MigrationState; m != nil && !m.Completed && !m.Failed && m.TargetNode != "" && m.TargetNode != r.node {
		r.migrating, r.migSource, r.migTarget = true, m.SourceNode, m.TargetNode
	}
	return r, true
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// ----- virt-handler metrics -----

// guestRaw accumulates one VMI's allowlisted series from one virt-handler scrape.
type guestRaw struct {
	cpuSec                      float64
	ids                         map[string]bool
	avail, usable, resident     float64
	hasCPU, hasAvail, hasUsable bool
	hasResident                 bool
}

// guestSample is one VMI's latest observation from the virt-handler of node.
type guestSample struct {
	node                        string
	ids                         string // the vCPU ids summed, sorted
	at                          time.Time
	cpuSec, cores               float64
	vcpus                       int
	rate                        bool // cores is a rate over two observations
	avail, usable, resident     float64
	hasAvail, hasUsable, hasRes bool
	stale                       bool
}

var guestSeries = map[string]bool{
	"kubevirt_vmi_vcpu_seconds_total":     true,
	"kubevirt_vmi_vcpu_seconds":           true, // KubeVirt before v1.0
	"kubevirt_vmi_memory_available_bytes": true,
	"kubevirt_vmi_memory_usable_bytes":    true,
	"kubevirt_vmi_memory_resident_bytes":  true,
}

// parseSeries parses one Prometheus text-format sample line of an allowlisted
// series: name{label="value",...} value [timestamp]. Anything else is skipped.
func parseSeries(line []byte) (string, map[string]string, float64, bool) {
	return parseSeriesIn(line, guestSeries)
}

// parseSeriesIn parses one sample line of a series in allow; anything else is skipped.
func parseSeriesIn(line []byte, allow map[string]bool) (string, map[string]string, float64, bool) {
	if len(line) == 0 || line[0] == '#' {
		return "", nil, 0, false
	}
	end := bytes.IndexAny(line, "{ ")
	if end <= 0 || !allow[string(line[:end])] {
		return "", nil, 0, false
	}
	name, rest := string(line[:end]), line[end:]
	labels := map[string]string{}
	if rest[0] == '{' {
		rest = rest[1:]
		for {
			rest = bytes.TrimLeft(rest, " ,")
			if len(rest) == 0 {
				return "", nil, 0, false
			}
			if rest[0] == '}' {
				rest = rest[1:]
				break
			}
			eq := bytes.IndexByte(rest, '=')
			if eq <= 0 || len(rest) < eq+2 || rest[eq+1] != '"' {
				return "", nil, 0, false
			}
			key := string(bytes.TrimSpace(rest[:eq]))
			rest = rest[eq+2:]
			var val []byte
			closed := false
			for i := 0; i < len(rest); i++ {
				switch c := rest[i]; {
				case c == '\\' && i+1 < len(rest):
					i++
					if rest[i] == 'n' {
						val = append(val, '\n')
					} else {
						val = append(val, rest[i])
					}
				case c == '"':
					rest, closed = rest[i+1:], true
				default:
					val = append(val, c)
				}
				if closed {
					break
				}
			}
			if !closed {
				return "", nil, 0, false
			}
			labels[key] = string(val)
		}
	}
	fields := bytes.Fields(rest)
	if len(fields) == 0 || len(fields) > 2 {
		return "", nil, 0, false
	}
	v, err := strconv.ParseFloat(string(fields[0]), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return "", nil, 0, false
	}
	return name, labels, v, true
}

// addSeries folds one parsed line into the per-VMI accumulators (key ns/name).
func addSeries(acc map[string]*guestRaw, name string, labels map[string]string, v float64) {
	ns, vmi := labels["namespace"], labels["name"]
	if ns == "" || vmi == "" || len(acc) >= maxObjectsPerResource && acc[nsName(ns, vmi)] == nil {
		return
	}
	key := nsName(ns, vmi)
	g := acc[key]
	if g == nil {
		g = &guestRaw{ids: map[string]bool{}}
		acc[key] = g
	}
	switch name {
	case "kubevirt_vmi_vcpu_seconds_total", "kubevirt_vmi_vcpu_seconds":
		g.cpuSec += v
		g.hasCPU = true
		g.ids[labels["id"]] = true
	case "kubevirt_vmi_memory_available_bytes":
		g.avail, g.hasAvail = v, true
	case "kubevirt_vmi_memory_usable_bytes":
		g.usable, g.hasUsable = v, true
	case "kubevirt_vmi_memory_resident_bytes":
		g.resident, g.hasResident = v, true
	}
}

// nextSample turns a scrape accumulator into a sample, deriving the CPU rate
// from the previous sample of the same VMI on the same node. A counter reset
// (VMI restarted, or a new VMI of the same name) yields no rate rather than a
// wrong one.
func nextSample(node string, at time.Time, g *guestRaw, prev guestSample, hadPrev bool) guestSample {
	s := guestSample{
		node: node, at: at, cpuSec: g.cpuSec, vcpus: len(g.ids), ids: idSet(g.ids),
		avail: g.avail, usable: g.usable, resident: g.resident,
		hasAvail: g.hasAvail, hasUsable: g.hasUsable, hasRes: g.hasResident,
	}
	if !g.hasCPU {
		s.vcpus = 0
		return s
	}
	// A rate needs a fresh previous sample over the same vCPUs: never across an
	// outage (a long average shown as current) or a changed vCPU series set.
	if hadPrev && !prev.stale && prev.node == node && prev.vcpus > 0 && prev.ids == s.ids && g.cpuSec >= prev.cpuSec {
		if dt := at.Sub(prev.at).Seconds(); dt >= 1 && at.Sub(prev.at) <= guestFreshFor {
			s.cores, s.rate = (g.cpuSec-prev.cpuSec)/dt, true
		}
	}
	return s
}

func idSet(ids map[string]bool) string {
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// guestKey identifies a VMI's sample from one node's virt-handler, so a
// migration's source and target reports never merge or double-count.
func guestKey(ns, name, node string) string { return nsName(ns, name) + "@" + node }

// ----- composition -----

type vmCaches struct {
	vms       map[string]vmRec  // ns/name
	vmis      map[string]vmiRec // ns/name
	pods      map[string]podRec
	guest     map[string]guestSample
	launcher  map[string]launcherSample // launcher Pod ns/name → usage
	launchers FeedState
	now       time.Time
}

const guestFreshFor = 3 * metricsEvery

// buildVMs composes the VM list: each VirtualMachine once, joined by UID with
// its VMI, plus standalone VMIs; sorted by namespace and name.
func buildVMs(c vmCaches) []VM {
	byUID := make(map[string]vmRec, len(c.vms))
	for _, v := range c.vms {
		byUID[v.uid] = v
	}
	vmiOf := make(map[string]vmiRec, len(c.vmis))
	var standalone []vmiRec
	for _, i := range c.vmis {
		if _, owned := byUID[i.ownerVM]; owned && i.ownerVM != "" {
			vmiOf[i.ownerVM] = i
		} else {
			standalone = append(standalone, i)
		}
	}
	launcherOf := map[string]podRec{} // VMI UID → launcher Pod on the VMI's node
	for _, p := range c.pods {
		if p.kubevirt != "virt-launcher" || p.ownerKind != "VirtualMachineInstance" || p.ownerUID == "" || p.terminating {
			continue
		}
		launcherOf[p.ownerUID+"@"+p.node] = p
	}
	out := make([]VM, 0, len(c.vms)+len(standalone))
	for _, v := range c.vms {
		vm := VM{
			Namespace: v.namespace, Name: v.name, UID: v.uid, Status: v.status, Ready: v.ready,
			RunStrategy: v.runStrategy, Created: v.created, VCPUs: v.vcpus, Instancetype: v.instancetype,
			Reason: v.reason,
		}
		vm.MemoryGiB, _ = gib(v.memory)
		if i, ok := vmiOf[v.uid]; ok {
			c.attach(&vm, i, launcherOf)
		}
		if vm.Status == "" {
			vm.Status = "Unknown"
		}
		out = append(out, vm)
	}
	for _, i := range standalone {
		vm := VM{Namespace: i.namespace, Name: i.name, UID: i.uid, Standalone: true, Created: i.created}
		c.attach(&vm, i, launcherOf)
		vm.Status = firstNonEmpty(i.phase, "Unknown")
		out = append(out, vm)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Namespace != out[b].Namespace {
			return out[a].Namespace < out[b].Namespace
		}
		if out[a].Name != out[b].Name {
			return out[a].Name < out[b].Name
		}
		return out[a].UID < out[b].UID
	})
	return out
}

// attach adds the VMI's observed placement, configuration and metrics.
func (c vmCaches) attach(vm *VM, i vmiRec, launcherOf map[string]podRec) {
	vm.VMIUID, vm.Host, vm.GuestAgent, vm.Terminating = i.uid, i.node, i.agent, i.terminating
	if vm.Standalone {
		vm.Ready = i.ready
	}
	if i.migrating {
		vm.MigratingTo = i.migTarget
	}
	if i.vcpus > 0 {
		vm.VCPUs = i.vcpus
	}
	if g, ok := gib(i.memory); ok {
		vm.MemoryGiB = g
	}
	vm.Reason = firstNonEmpty(vm.Reason, i.reason)
	vm.CPU = Meter{Unit: "cores", State: FeedAbsent}
	vm.Mem = Meter{Unit: "GiB", State: FeedAbsent}
	vm.LauncherCPU = Meter{Unit: "cores", State: FeedAbsent}
	vm.LauncherMem = Meter{Unit: "GiB", State: FeedAbsent}
	if vm.Host == "" {
		return
	}
	if p, ok := launcherOf[i.uid+"@"+vm.Host]; ok {
		vm.Launcher = p.name
		if s, ok := c.launcher[nsName(p.namespace, p.name)]; ok && (c.launchers == FeedFresh || c.launchers == FeedStale) {
			state := FeedFresh
			if c.launchers != FeedFresh {
				state = FeedStale
			}
			if s.hasCPU {
				vm.LauncherCPU.Used, vm.LauncherCPU.State = s.cpu, state
			}
			if s.hasMem {
				vm.LauncherMem.Used, vm.LauncherMem.State = s.mem, state
			}
		}
	}
	s, ok := c.guest[guestKey(i.namespace, i.name, vm.Host)]
	if !ok {
		return
	}
	state := FeedFresh
	if s.stale || c.now.Sub(s.at) > guestFreshFor {
		state = FeedStale
	}
	if s.rate {
		vcpus := float64(s.vcpus)
		if vm.VCPUs > 0 {
			vcpus = float64(vm.VCPUs)
		}
		vm.CPU = Meter{Used: s.cores, Allocatable: vcpus, Unit: "cores", State: state}
	}
	if s.hasAvail && s.hasUsable && s.avail > 0 && s.usable <= s.avail {
		vm.Mem = Meter{Used: (s.avail - s.usable) / (1 << 30), Allocatable: s.avail / (1 << 30), Unit: "GiB", State: state}
	}
	if s.hasRes {
		vm.ResidentGiB = s.resident / (1 << 30)
	}
}

// kubeVirtState derives the cluster's KubeVirt state from the VM and VMI reads.
func kubeVirtState(res map[string]*resState) (KubeVirtState, string) {
	for _, l := range vmLabels {
		switch res[l].state {
		case kube.Missing:
			return KubeVirtAbsent, "kubevirt.io/v1 is not served"
		case kube.Forbidden:
			return KubeVirtRestricted, "RBAC denies list/watch of " + l + " (kubevirt.io)"
		}
	}
	note := ""
	for _, l := range vmLabels {
		r := res[l]
		if !r.synced {
			if r.state != "" {
				return KubeVirtUnavailable, r.note
			}
			return KubeVirtSyncing, ""
		}
		if r.health != WatchLive && note == "" {
			note = "VM watch " + strings.ToLower(string(r.health))
		}
		if r.partial && note == "" {
			note = "VM inventory partial (budget)"
		}
	}
	return KubeVirtLive, note
}
