package topology

import (
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
)

// fixtureEpoch anchors every fixture to a fixed clock so frames, ages and event
// timestamps are byte-for-byte reproducible across runs and machines.
var fixtureEpoch = time.Date(2026, 1, 1, 14, 0, 0, 0, time.UTC)

func at(sec int) time.Time { return fixtureEpoch.Add(time.Duration(sec) * time.Second) }

func cid(context string) fleet.ID {
	return fleet.ID{Source: "fixture://run-7/" + context, Context: context}
}

// Catalog returns every deterministic scenario, in acceptance-matrix order.
func Catalog() []Scenario {
	return []Scenario{
		TwoClusterBaseline(),
		BlueGreen(),
		RollingUpdate(),
		NodeDrain(),
		StaleRestricted(),
		Timeline(),
	}
}

// TwoClusterBaseline: two clusters run a workload of the same name with distinct
// node and pod identities. Asserts no cross-cluster conflation.
func TwoClusterBaseline() Scenario {
	freshMeter := func(u, a float64, unit string) Meter {
		return Meter{Used: u, Allocatable: a, Unit: unit, State: FeedFresh}
	}
	clusterA := ClusterView{
		ID: cid("ok-infra"), Name: "ok-infra", Watch: WatchLive, Metrics: FeedFresh,
		Nodes: []Node{{
			Name: "worker-01", Roles: []string{"worker"}, Ready: true,
			CPU: freshMeter(4.3, 8, "cores"), Mem: freshMeter(13.4, 32, "GiB"),
			Pods: []Pod{
				{UID: "a-checkout-1", Name: "checkout-5c8-aa", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "checkout-5c8", Revision: "r12", Phase: PhaseRunning, Ready: true},
				{UID: "a-checkout-2", Name: "checkout-5c8-ab", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "checkout-5c8", Revision: "r12", Phase: PhaseRunning, Ready: true},
			},
		}},
		Workloads: []Workload{{Namespace: "shop", Name: "checkout", Strategy: "RollingUpdate", Desired: 2, Updated: 2, Available: 2}},
	}
	clusterB := ClusterView{
		ID: cid("ok-ai"), Name: "ok-ai", Watch: WatchLive, Metrics: FeedFresh,
		Nodes: []Node{{
			Name: "gpu-01", Roles: []string{"worker", "gpu"}, Ready: true,
			CPU: freshMeter(5.7, 8, "cores"), Mem: freshMeter(20.2, 32, "GiB"),
			Pods: []Pod{
				{UID: "b-checkout-1", Name: "checkout-6f2-ba", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "checkout-6f2", Revision: "r13", Phase: PhaseRunning, Ready: true},
				{UID: "b-checkout-2", Name: "checkout-6f2-bb", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "checkout-6f2", Revision: "r13", Phase: PhaseRunning, Ready: true},
			},
		}},
		Workloads: []Workload{{Namespace: "shop", Name: "checkout", Strategy: "RollingUpdate", Desired: 2, Updated: 2, Available: 2}},
	}
	return Scenario{Name: "two-cluster-baseline", Frames: []Snapshot{
		{Observed: at(0), Clusters: []ClusterView{clusterA, clusterB}},
	}}
}

// BlueGreen: r12 (blue) and r13 (green) both ready; the observed Service
// selector + EndpointSlice membership move r12 -> r13. No traffic share is
// claimed anywhere in the model.
func BlueGreen() Scenario {
	pods := func(rev, rs string, n int) []Pod {
		out := make([]Pod, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, Pod{
				UID: rs + "-" + string(rune('a'+i)), Name: "checkout-" + rev, Namespace: "shop",
				OwnerKind: "ReplicaSet", OwnerName: rs, Revision: rev, Phase: PhaseRunning, Ready: true,
			})
		}
		return out
	}
	blue := pods("r12", "checkout-5c8", 4)
	green := pods("r13", "checkout-6f2", 4)
	node := func() Node {
		p := append(append([]Pod{}, blue...), green...)
		return Node{Name: "gpu-01", Ready: true, CPU: Meter{Used: 5, Allocatable: 8, Unit: "cores", State: FeedFresh},
			Mem: Meter{Used: 18, Allocatable: 32, Unit: "GiB", State: FeedFresh}, Pods: p}
	}
	workload := Workload{Namespace: "shop", Name: "checkout", Strategy: "BlueGreen", Desired: 4, Updated: 4, Available: 4,
		Revisions: []Revision{
			{Short: "r13", Hash: "6f2", Image: "checkout:1.3.0", Desired: 4, State: RevRollingOut},
			{Short: "r12", Hash: "5c8", Image: "checkout:1.2.4", Desired: 4, State: RevActive},
		}}

	endpoints := func(src []Pod) []Endpoint {
		e := make([]Endpoint, 0, len(src))
		for _, p := range src {
			e = append(e, Endpoint{PodUID: p.UID, Ready: true})
		}
		return e
	}
	before := ClusterView{
		ID: cid("ok-ai"), Name: "ok-ai", Watch: WatchLive, Metrics: FeedFresh,
		Nodes: []Node{node()}, Workloads: []Workload{workload},
		Services: []Service{{Namespace: "shop", Name: "checkout",
			Selector: map[string]string{"app": "checkout", "rev": "r12"}, Endpoints: endpoints(blue), ActiveRev: "r12"}},
	}
	afterWL := workload
	afterWL.Revisions = []Revision{
		{Short: "r13", Hash: "6f2", Image: "checkout:1.3.0", Desired: 4, State: RevActive},
		{Short: "r12", Hash: "5c8", Image: "checkout:1.2.4", Desired: 4, State: RevSuperseded},
	}
	after := ClusterView{
		ID: cid("ok-ai"), Name: "ok-ai", Watch: WatchLive, Metrics: FeedFresh,
		Nodes: []Node{node()}, Workloads: []Workload{afterWL},
		Services: []Service{{Namespace: "shop", Name: "checkout",
			Selector: map[string]string{"app": "checkout", "rev": "r13"}, Endpoints: endpoints(green),
			ActiveRev: "r13", PrevRev: "r12", ChangedAt: at(11)}},
		Events: []Event{{At: at(11), Kind: EventEndpointChanged, Ref: "svc/checkout", Note: "selector r12 -> r13 (4->0 / 0->4)"}},
	}
	return Scenario{Name: "blue-green", Frames: []Snapshot{
		{Observed: at(8), Clusters: []ClusterView{before}},
		{Observed: at(12), Clusters: []ClusterView{after}},
	}}
}

// RollingUpdate: old RS r20 scales down while new RS r21 scales up; surge pod is
// owned by exactly one revision.
func RollingUpdate() Scenario {
	mk := func(updatedNew int, oldReady, oldTerm, newReady, newProg int) ClusterView {
		var pods []Pod
		for i := 0; i < oldReady; i++ {
			pods = append(pods, Pod{UID: "web-84b-r" + itoa(i), Name: "web-84b", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "web-84b", Revision: "r20", Phase: PhaseRunning, Ready: true})
		}
		for i := 0; i < oldTerm; i++ {
			pods = append(pods, Pod{UID: "web-84b-t" + itoa(i), Name: "web-84b", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "web-84b", Revision: "r20", Phase: PhaseRunning, Terminating: true})
		}
		for i := 0; i < newReady; i++ {
			pods = append(pods, Pod{UID: "web-9d1-r" + itoa(i), Name: "web-9d1", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "web-9d1", Revision: "r21", Phase: PhaseRunning, Ready: true})
		}
		for i := 0; i < newProg; i++ {
			pods = append(pods, Pod{UID: "web-9d1-p" + itoa(i), Name: "web-9d1", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "web-9d1", Revision: "r21", Phase: PhaseRunning, Ready: false})
		}
		return ClusterView{
			ID: cid("ok-ai"), Name: "ok-ai", Watch: WatchLive, Metrics: FeedFresh,
			Nodes: []Node{{Name: "gpu-01", Ready: true, CPU: Meter{Used: 4, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 14, Allocatable: 32, Unit: "GiB", State: FeedFresh}, Pods: pods}},
			Workloads: []Workload{{Namespace: "shop", Name: "web", Strategy: "RollingUpdate", Desired: 6, Updated: updatedNew, Available: 6, Unavailable: 0,
				Revisions: []Revision{
					{Short: "r21", Hash: "9d1", Image: "web:1.9.0", Desired: newReady + newProg, State: RevRollingOut},
					{Short: "r20", Hash: "84b", Image: "web:1.8.3", Desired: oldReady, State: RevSuperseded},
					{Short: "r19", Hash: "77a", Image: "web:1.8.1", Desired: 0, State: RevScaledToZero},
				}}},
		}
	}
	return Scenario{Name: "rolling-update", Frames: []Snapshot{
		{Observed: at(0), Clusters: []ClusterView{mk(2, 4, 0, 2, 0)}},
		{Observed: at(6), Clusters: []ClusterView{mk(4, 2, 2, 3, 1)}},
	}}
}

// NodeDrain: gpu-03 is cordoned; its pods terminate and replacements appear on
// other nodes with NEW pod UIDs (same owner + revision). One replacement is
// capacity-blocked and shown pending.
func NodeDrain() Scenario {
	pending := Pod{UID: "web-84b-9a", Name: "web-84b-9a", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "web-84b", Revision: "r20", Phase: PhasePending, Reason: "Insufficient cpu"}

	// Frame 0 — steady: three pods run on the (now cordoned) gpu-03.
	running := ClusterView{
		ID: cid("ok-ai"), Name: "ok-ai", Watch: WatchLive, Metrics: FeedFresh,
		Nodes: []Node{
			{Name: "gpu-01", Ready: true, CPU: Meter{Used: 5, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 18, Allocatable: 32, Unit: "GiB", State: FeedFresh}},
			{Name: "gpu-02", Ready: true, CPU: Meter{Used: 4, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 13, Allocatable: 32, Unit: "GiB", State: FeedFresh}},
			{Name: "gpu-03", Ready: true, Cordoned: true, CPU: Meter{Used: 1.4, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 7, Allocatable: 32, Unit: "GiB", State: FeedFresh},
				Pods: []Pod{
					{UID: "checkout-6f2-a1", Name: "checkout-6f2-a1", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "checkout-6f2", Revision: "r13", Phase: PhaseRunning, Ready: true},
					{UID: "infer-9d1-c4", Name: "infer-9d1-c4", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "infer-9d1", Revision: "r7", Phase: PhaseRunning, Ready: true},
					{UID: "web-84b-7b", Name: "web-84b-7b", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "web-84b", Revision: "r20", Phase: PhaseRunning, Ready: true},
				}},
		},
	}

	// Frame 1 — draining: gpu-03 pods terminate; replacements (new UIDs) appear
	// elsewhere; the capacity-blocked one is pending.
	draining := ClusterView{
		ID: cid("ok-ai"), Name: "ok-ai", Watch: WatchLive, Metrics: FeedFresh,
		Nodes: []Node{
			{Name: "gpu-01", Ready: true, CPU: Meter{Used: 6, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 21, Allocatable: 32, Unit: "GiB", State: FeedFresh},
				Pods: []Pod{{UID: "checkout-6f2-e7", Name: "checkout-6f2-e7", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "checkout-6f2", Revision: "r13", Phase: PhaseRunning, Ready: true}}},
			{Name: "gpu-02", Ready: true, CPU: Meter{Used: 5, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 16, Allocatable: 32, Unit: "GiB", State: FeedFresh},
				Pods: []Pod{{UID: "infer-9d1-f2", Name: "infer-9d1-f2", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "infer-9d1", Revision: "r7", Phase: PhaseRunning, Ready: false}}},
			{Name: "gpu-03", Ready: true, Cordoned: true, CPU: Meter{Used: 0.8, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 4, Allocatable: 32, Unit: "GiB", State: FeedFresh},
				Pods: []Pod{
					{UID: "checkout-6f2-a1", Name: "checkout-6f2-a1", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "checkout-6f2", Revision: "r13", Phase: PhaseRunning, Terminating: true},
					{UID: "infer-9d1-c4", Name: "infer-9d1-c4", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "infer-9d1", Revision: "r7", Phase: PhaseRunning, Terminating: true},
					{UID: "web-84b-7b", Name: "web-84b-7b", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "web-84b", Revision: "r20", Phase: PhaseRunning, Terminating: true},
				}},
		},
		Unscheduled: []Pod{pending},
		Events: []Event{
			{At: at(2), Kind: EventTerminated, Ref: "checkout-6f2-a1", Note: "evicted from gpu-03"},
			{At: at(3), Kind: EventScheduled, Ref: "checkout-6f2-e7", Note: "replacement on gpu-01 (owner checkout-6f2 r13)"},
			{At: at(5), Kind: EventPending, Ref: "web-84b-9a", Note: "Insufficient cpu"},
		},
	}

	// Frame 2 — settled: gpu-03 is empty; replacements are ready; the blocked one
	// stays pending.
	settled := ClusterView{
		ID: cid("ok-ai"), Name: "ok-ai", Watch: WatchLive, Metrics: FeedFresh,
		Nodes: []Node{
			{Name: "gpu-01", Ready: true, CPU: Meter{Used: 6, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 21, Allocatable: 32, Unit: "GiB", State: FeedFresh},
				Pods: []Pod{{UID: "checkout-6f2-e7", Name: "checkout-6f2-e7", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "checkout-6f2", Revision: "r13", Phase: PhaseRunning, Ready: true}}},
			{Name: "gpu-02", Ready: true, CPU: Meter{Used: 5, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 17, Allocatable: 32, Unit: "GiB", State: FeedFresh},
				Pods: []Pod{{UID: "infer-9d1-f2", Name: "infer-9d1-f2", Namespace: "shop", OwnerKind: "ReplicaSet", OwnerName: "infer-9d1", Revision: "r7", Phase: PhaseRunning, Ready: true}}},
			{Name: "gpu-03", Ready: true, Cordoned: true, CPU: Meter{Used: 0.2, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 1, Allocatable: 32, Unit: "GiB", State: FeedFresh}},
		},
		Unscheduled: []Pod{pending},
		Events: []Event{
			{At: at(8), Kind: EventReady, Ref: "checkout-6f2-e7", Note: "ready on gpu-01"},
			{At: at(9), Kind: EventReady, Ref: "infer-9d1-f2", Note: "ready on gpu-02"},
		},
	}

	return Scenario{Name: "node-drain", Frames: []Snapshot{
		{Observed: at(0), Clusters: []ClusterView{running}},
		{Observed: at(6), Clusters: []ClusterView{draining}},
		{Observed: at(12), Clusters: []ClusterView{settled}},
	}}
}

// StaleRestricted: a healthy cluster, a stale-metrics cluster, an RBAC-restricted
// cluster and a disconnected cluster — each explicit, never rendered as health.
func StaleRestricted() Scenario {
	healthy := ClusterView{ID: cid("ok-infra"), Name: "ok-infra", Watch: WatchLive, Metrics: FeedFresh,
		Nodes: []Node{{Name: "worker-01", Ready: true, CPU: Meter{Used: 4, Allocatable: 8, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 12, Allocatable: 32, Unit: "GiB", State: FeedFresh}}}}
	stale := ClusterView{ID: cid("ok-mgmt"), Name: "ok-mgmt", Watch: WatchReconnecting, Metrics: FeedStale,
		Nodes: []Node{{Name: "cp-01", Ready: true, CPU: Meter{State: FeedStale}, Mem: Meter{State: FeedStale}}}}
	restricted := ClusterView{ID: cid("ok-lab"), Name: "ok-lab", Watch: WatchRestricted, Metrics: FeedAbsent,
		Note: "endpointslices.discovery.k8s.io is forbidden: RBAC denied"}
	down := ClusterView{ID: cid("ok-shared"), Name: "ok-shared", Watch: WatchDisconnected, Metrics: FeedAbsent,
		Note: "HTTPS endpoint could not be reached"}
	return Scenario{Name: "stale-restricted", Frames: []Snapshot{
		{Observed: at(0), Clusters: []ClusterView{healthy, stale, restricted, down}},
	}}
}

// Timeline: a coalesced event stream with utilization, for the timeline view.
func Timeline() Scenario {
	cv := ClusterView{
		ID: cid("ok-ai"), Name: "ok-ai", Watch: WatchLive, Metrics: FeedFresh,
		Nodes: []Node{{Name: "gpu-01", Ready: true, CPU: Meter{Used: 14.9, Allocatable: 24, Unit: "cores", State: FeedFresh}, Mem: Meter{Used: 52.8, Allocatable: 96, Unit: "GiB", State: FeedFresh}}},
		Events: []Event{
			{At: at(4), Kind: EventScheduled, Ref: "checkout-6f2-e7", Note: "-> gpu-01"},
			{At: at(6), Kind: EventReady, Ref: "checkout-6f2-e7", Note: "+2.1s"},
			{At: at(8), Kind: EventReady, Ref: "rs/checkout-6f2", Note: "r13 4/4 complete"},
			{At: at(11), Kind: EventEndpointChanged, Ref: "svc/checkout", Note: "r12 -> r13 (4->0 / 0->4)"},
			{At: at(12), Kind: EventTerminated, Ref: "checkout-5c8-a1", Note: "r12 retained, not serving"},
			{At: at(19), Kind: EventPending, Ref: "web-84b-9a", Note: "Insufficient cpu"},
			{At: at(24), Kind: EventStale, Ref: "ok-mgmt", Note: "metrics last sample 97s"},
		},
	}
	return Scenario{Name: "timeline", Frames: []Snapshot{{Observed: at(24), Clusters: []ClusterView{cv}}}}
}

// itoa is a tiny, allocation-light integer formatter for single-digit fixture
// indices (kept local to avoid a strconv import in generated fixture data).
func itoa(i int) string {
	if i >= 0 && i <= 9 {
		return string(rune('0' + i))
	}
	// Fixtures never exceed single digits; fall back defensively.
	return string(rune('0'+(i/10))) + string(rune('0'+(i%10)))
}
