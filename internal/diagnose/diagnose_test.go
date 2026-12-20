package diagnose

import (
	"strings"
	"testing"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/topology"
)

func fresh(used, alloc float64) topology.Meter {
	return topology.Meter{Used: used, Allocatable: alloc, State: topology.FeedFresh}
}

func healthy(name string) topology.ClusterView {
	return topology.ClusterView{
		ID: fleet.ID{Source: "/k/" + name + ".yaml", Context: name}, Name: name, Watch: topology.WatchLive, Sync: topology.SyncSynced,
		Metrics: topology.FeedFresh, KubeVirt: topology.KubeVirtAbsent,
		Nodes: []topology.Node{{Name: name + "-n1", Ready: true, CPU: fresh(2, 16), Mem: fresh(8, 64),
			Pods: []topology.Pod{{UID: "p", Name: "web-1", Namespace: "app", OwnerKind: "ReplicaSet", OwnerName: "web-x", Phase: topology.PhaseRunning, Ready: true}}}},
		Workloads: []topology.Workload{{Namespace: "app", Name: "web", Desired: 1, Available: 1}},
		Services:  []topology.Service{{Namespace: "app", Name: "web", Selector: map[string]string{"app": "web"}, Endpoints: []topology.Endpoint{{PodUID: "p", Ready: true}}}},
	}
}

func rules(r Report) map[string]Finding {
	out := map[string]Finding{}
	for _, f := range r.Findings {
		out[f.Rule] = f
	}
	return out
}

func TestHealthyFleetHasNoFindingsAndNoGaps(t *testing.T) {
	r := Analyze(topology.Snapshot{Clusters: []topology.ClusterView{healthy("a"), healthy("b")}})
	if len(r.Findings) != 0 || len(r.Coverage) != 0 {
		t.Fatalf("healthy fleet: %+v", r)
	}
}

func TestEachRuleWithEvidenceAndReadOnlyNextSteps(t *testing.T) {
	c := healthy("a")
	c.Nodes = append(c.Nodes,
		topology.Node{Name: "a-down", Ready: false},
		topology.Node{Name: "a-hot", Ready: true, Cordoned: true, CPU: fresh(15, 16), Mem: fresh(10, 64),
			Pods: []topology.Pod{
				{UID: "c1", Name: "api-1", Namespace: "app", OwnerKind: "ReplicaSet", OwnerName: "api-x", Phase: topology.PhaseRunning, Reason: "CrashLoopBackOff"},
				{UID: "c2", Name: "api-2", Namespace: "app", OwnerKind: "ReplicaSet", OwnerName: "api-x", Phase: topology.PhasePending, Reason: "ImagePullBackOff"},
			}})
	c.Unscheduled = []topology.Pod{{UID: "u", Name: "train-1", Namespace: "ml", OwnerKind: "Job", OwnerName: "train", Phase: topology.PhasePending, Reason: "Unschedulable"}}
	c.Workloads = append(c.Workloads, topology.Workload{Namespace: "app", Name: "api", Desired: 2, Available: 0, Unavailable: 2})
	c.Services = append(c.Services, topology.Service{Namespace: "app", Name: "api", Selector: map[string]string{"app": "api"}})
	c.KubeVirt, c.Guest = topology.KubeVirtLive, topology.FeedFresh
	c.VMs = []topology.VM{
		{Namespace: "v", Name: "broken", Status: "CrashLoopBackOff", RunStrategy: "Always"},
		{Namespace: "v", Name: "down", Status: "Stopped", RunStrategy: "Always"},
		{Namespace: "v", Name: "full", Status: "Running", Host: "a-n1", VMIUID: "i", Mem: fresh(3.8, 4)},
		{Namespace: "v", Name: "off", Status: "Stopped", RunStrategy: "Halted"},
	}
	c.DCGM = topology.FeedFresh
	c.GPUHosts = []topology.GPUHost{{Node: "a-gpu", Unverified: 1,
		Resources: []topology.GPUResource{{Name: "nvidia.com/gpu", Kind: topology.ResGPU, Capacity: 1, Allocatable: 1, Allocated: 1}},
		GPUs:      []topology.PhysicalGPU{{UUID: "GPU-1", Healthy: "no"}}}}
	r := Analyze(topology.Snapshot{Clusters: []topology.ClusterView{c}})
	got := rules(r)
	for _, rule := range []string{"node-not-ready", "node-cordoned", "host-pressure", "pod-failing", "pod-unschedulable", "workload-unavailable",
		"service-no-endpoints", "vm-error", "vm-not-running", "vm-guest-memory-high", "gpu-fully-allocated", "gpu-unhealthy"} {
		f, ok := got[rule]
		if !ok {
			t.Fatalf("missing %s in %+v", rule, r.Findings)
		}
		if Rules[rule] == "" || len(f.Facts) == 0 || len(f.Next) == 0 {
			t.Fatalf("%s needs a description, evidence and next steps: %+v", rule, f)
		}
		for _, cmd := range f.Next {
			if !strings.HasPrefix(cmd, "kubectl --kubeconfig /k/a.yaml --context a ") {
				t.Fatalf("%s next step must target the cluster explicitly: %q", rule, cmd)
			}
			for _, verb := range []string{" delete ", " apply ", " patch ", " edit ", " scale ", " exec ", " cordon", " drain", " label ", " annotate "} {
				if strings.Contains(cmd+" ", verb) {
					t.Fatalf("next steps are read-only: %q", cmd)
				}
			}
		}
	}
	if f := got["pod-failing"]; f.Facts[0].Value != "2" || !strings.Contains(f.Facts[1].Value, "CrashLoopBackOff ×1") {
		t.Fatalf("pods are grouped per workload: %+v", f)
	}
	if f := got["pod-unschedulable"]; len(f.Facts) != 3 {
		t.Fatalf("an exhausted GPU resource is cited as possibly related: %+v", f)
	}
	if r.Findings[0].Severity != Critical || r.Findings[len(r.Findings)-1].Severity != Info {
		t.Fatal("findings are ordered by severity")
	}
	ids := map[string]bool{}
	for _, f := range r.Findings {
		for _, fact := range f.Facts {
			if ids[fact.ID] {
				t.Fatalf("duplicate evidence ID %s", fact.ID)
			}
			ids[fact.ID] = true
		}
	}
	if _, stopped := got["vm-not-running"]; !stopped || strings.Contains(got["vm-not-running"].Summary, "off") {
		t.Fatal("a Halted VM is stopped on purpose, not a finding")
	}
}

func TestTenantNodeCorrelatesWithItsHostVM(t *testing.T) {
	host := healthy("infra")
	host.Nodes = append(host.Nodes, topology.Node{Name: "gpu-host", Ready: false})
	host.KubeVirt, host.Guest = topology.KubeVirtLive, topology.FeedFresh
	host.VMs = []topology.VM{{Namespace: "tenant", Name: "tenant-cp-1", Status: "Running", Host: "gpu-host", VMIUID: "i"}}
	tenant := healthy("tenant")
	tenant.Nodes = []topology.Node{{Name: "tenant-cp-1", Ready: false, ProviderID: "kubevirt://tenant-cp-1"}}
	r := Analyze(topology.Snapshot{Clusters: []topology.ClusterView{host, tenant}})
	var f Finding
	for _, x := range r.Findings {
		if x.Rule == "node-not-ready" && x.Subject.Cluster == "tenant" {
			f = x
		}
	}
	if len(f.Related) != 2 || f.Related[0].Kind != "VirtualMachine" || f.Related[1].Name != "gpu-host" ||
		!strings.Contains(f.Summary, "runs as VM tenant/tenant-cp-1 on infra") {
		t.Fatalf("correlation = %+v", f)
	}
	var hostReady string
	for _, fact := range f.Facts {
		if fact.Key == "host Ready" {
			hostReady = fact.Value
		}
	}
	if hostReady != "false" || !strings.Contains(strings.Join(f.Next, "\n"), "--context infra -n tenant describe vmi tenant-cp-1") {
		t.Fatalf("host evidence and next step: %+v", f)
	}

	// Two VMs of the same name: never guessed.
	other := healthy("other")
	other.KubeVirt = topology.KubeVirtLive
	other.Guest = topology.FeedFresh
	other.VMs = []topology.VM{{Namespace: "x", Name: "tenant-cp-1", Status: "Running"}}
	r = Analyze(topology.Snapshot{Clusters: []topology.ClusterView{host, other, tenant}})
	for _, x := range r.Findings {
		if x.Rule == "node-not-ready" && x.Subject.Cluster == "tenant" && (len(x.Related) != 0 || x.Facts[len(x.Facts)-1].Value != "ambiguous") {
			t.Fatalf("ambiguous correlation must be reported, not guessed: %+v", x)
		}
	}
}

func TestMissingTelemetryIsCoverageNotHealth(t *testing.T) {
	gone := healthy("gone")
	gone.Watch, gone.Note, gone.Nodes = topology.WatchDisconnected, "connection refused", nil
	blind := healthy("blind")
	blind.Metrics = topology.FeedAbsent
	blind.Nodes[0].CPU, blind.Nodes[0].Mem = topology.Meter{State: topology.FeedAbsent}, topology.Meter{State: topology.FeedAbsent}
	blind.KubeVirt, blind.KubeVirtNote = topology.KubeVirtRestricted, "RBAC denies"
	blind.GPUHosts = []topology.GPUHost{{Node: "g"}}
	blind.DCGM = topology.FeedAbsent
	stale := healthy("stale")
	stale.Nodes[0].Mem = topology.Meter{Used: 63, Allocatable: 64, State: topology.FeedStale}
	stale.Metrics = topology.FeedStale
	r := Analyze(topology.Snapshot{Clusters: []topology.ClusterView{gone, blind, stale}})
	areas := map[string]string{}
	for _, g := range r.Coverage {
		areas[g.Cluster+" "+g.Area] = g.State
	}
	for k, v := range map[string]string{"gone cluster": "disconnected", "blind node utilization": "absent", "blind virtual machines": "restricted",
		"blind GPU utilization (DCGM)": "absent", "stale node utilization": "stale"} {
		if areas[k] != v {
			t.Fatalf("coverage %q = %q, want %q (all: %v)", k, areas[k], v, areas)
		}
	}
	for _, f := range r.Findings {
		if f.Rule == "host-pressure" {
			t.Fatal("stale metrics must not raise a pressure finding")
		}
		if f.Subject.Cluster == "gone" {
			t.Fatal("a disconnected cluster yields coverage, not findings")
		}
	}
}

func TestFactsCarryNoNames(t *testing.T) {
	c := healthy("prod-eu")
	c.Nodes = append(c.Nodes, topology.Node{Name: "secret-node-name", Ready: false})
	c.Workloads = append(c.Workloads, topology.Workload{Namespace: "payments", Name: "ledger", Desired: 1})
	r := Analyze(topology.Snapshot{Clusters: []topology.ClusterView{c}})
	for _, f := range r.Findings {
		for _, fact := range f.Facts {
			for _, name := range []string{"prod-eu", "secret-node-name", "payments", "ledger"} {
				if strings.Contains(fact.Key+fact.Value+fact.Source, name) {
					t.Fatalf("names belong in Refs only: %+v", fact)
				}
			}
		}
	}
}

func TestReviewFixesRuleFalsePositivesAndUniqueness(t *testing.T) {
	c := healthy("a")
	c.Nodes[0].Pods = append(c.Nodes[0].Pods,
		topology.Pod{UID: "e", Name: "old-1", Namespace: "app", OwnerKind: "ReplicaSet", OwnerName: "old-x", Phase: topology.PhaseFailed, Reason: "Evicted"},
		topology.Pod{UID: "j", Name: "job-1", Namespace: "app", OwnerKind: "Job", OwnerName: "nightly", Phase: topology.PhaseFailed},
		topology.Pod{UID: "r", Name: "run-1", Namespace: "app", OwnerKind: "ReplicaSet", OwnerName: "run-x", Phase: topology.PhasePending, Reason: "RunContainerError"})
	c.Unscheduled = []topology.Pod{{UID: "w", Name: "new-1", Namespace: "app", OwnerKind: "ReplicaSet", OwnerName: "new-x", Phase: topology.PhasePending}}
	c.Services = append(c.Services, topology.Service{Namespace: "app", Name: "idle", Selector: map[string]string{"app": "idle"}})
	c.KubeVirt, c.KubeVirtNote, c.Guest = topology.KubeVirtLive, "VM inventory partial (budget)", topology.FeedFresh
	c.VMs = []topology.VM{{Namespace: "v", Name: "maybe", Status: "Stopped", RunStrategy: "Always"}, {Namespace: "v", Name: "fresh", Status: "Unknown", RunStrategy: "Always"}}
	c.GPUHosts = []topology.GPUHost{{Node: "g", Unverified: 1,
		Resources: []topology.GPUResource{{Name: "nvidia.com/gpu", Allocatable: 1, Allocated: 1}, {Name: "nvidia.com/mig-1g.10gb", Allocatable: 2, Allocated: 2}},
		GPUs:      []topology.PhysicalGPU{{UUID: "GPU-1", Healthy: "no"}, {UUID: "GPU-2", Healthy: "no"}}}}
	c.DCGM = topology.FeedFresh
	r := Analyze(topology.Snapshot{Clusters: []topology.ClusterView{c}})
	count := map[string]int{}
	seen := map[string]bool{}
	for _, f := range r.Findings {
		count[f.Rule]++
		k := f.Rule + "|" + f.Subject.String() + "|" + f.Detail
		if seen[k] {
			t.Fatalf("findings must be distinguishable: %s", k)
		}
		seen[k] = true
		if f.Rule == "service-no-endpoints" && f.Severity != Info {
			t.Fatal("a Service without endpoints may be scaled to zero on purpose: info")
		}
	}
	if count["pod-failing"] != 1 || count["pod-unschedulable"] != 0 || count["vm-not-running"] != 0 || count["vm-error"] != 0 ||
		count["gpu-fully-allocated"] != 2 || count["gpu-unhealthy"] != 3 {
		t.Fatalf("counts = %v", count)
	}
	gap := false
	for _, g := range r.Coverage {
		gap = gap || g.Area == "virtual machine inventory" && g.State == "partial"
	}
	if !gap {
		t.Fatal("a partial VM inventory is a coverage gap")
	}
}

func TestHostPressureNextStepsTargetTheNodeExplicitly(t *testing.T) {
	c := healthy("a")
	c.Nodes[0].Mem = fresh(62, 64)
	r := Analyze(topology.Snapshot{Clusters: []topology.ClusterView{c}})
	if len(r.Findings) != 1 || r.Findings[0].Next[1] != "kubectl --kubeconfig /k/a.yaml --context a get pods -A -o wide --field-selector spec.nodeName=a-n1" {
		t.Fatalf("next steps = %+v", r.Findings)
	}
}
