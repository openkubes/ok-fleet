package topology

import "testing"

// allPods collects every pod across nodes and the unscheduled tray of a snapshot,
// tagged by cluster, for identity checks.
func allPods(s Snapshot) []struct {
	Cluster string
	Pod     Pod
} {
	var out []struct {
		Cluster string
		Pod     Pod
	}
	for _, c := range s.Clusters {
		for _, n := range c.Nodes {
			for _, p := range n.Pods {
				out = append(out, struct {
					Cluster string
					Pod     Pod
				}{c.Name, p})
			}
		}
		for _, p := range c.Unscheduled {
			out = append(out, struct {
				Cluster string
				Pod     Pod
			}{c.Name, p})
		}
	}
	return out
}

func TestCatalogComplete(t *testing.T) {
	want := map[string]bool{
		"two-cluster-baseline": true, "blue-green": true, "rolling-update": true,
		"node-drain": true, "stale-restricted": true, "timeline": true,
	}
	got := map[string]bool{}
	for _, s := range Catalog() {
		if len(s.Frames) == 0 {
			t.Fatalf("scenario %q has no frames", s.Name)
		}
		got[s.Name] = true
	}
	for name := range want {
		if !got[name] {
			t.Errorf("catalog missing scenario %q", name)
		}
	}
	if len(got) != len(want) {
		t.Errorf("catalog has %d scenarios, want %d", len(got), len(want))
	}
}

func TestTwoClusterNoConflation(t *testing.T) {
	s := TwoClusterBaseline().Frames[0]
	if len(s.Clusters) != 2 {
		t.Fatalf("want 2 clusters, got %d", len(s.Clusters))
	}
	// The same workload name exists in both clusters.
	nameInCluster := map[string]int{}
	for _, c := range s.Clusters {
		for _, w := range c.Workloads {
			if w.Name == "checkout" {
				nameInCluster[c.Name]++
			}
		}
	}
	if len(nameInCluster) != 2 {
		t.Fatalf("expected workload 'checkout' in both clusters, got %v", nameInCluster)
	}
	// Pod UIDs are globally distinct — never conflated across clusters.
	seen := map[string]string{}
	for _, pc := range allPods(s) {
		if prev, dup := seen[pc.Pod.UID]; dup {
			t.Fatalf("pod UID %q appears in %q and %q (conflation)", pc.Pod.UID, prev, pc.Cluster)
		}
		seen[pc.Pod.UID] = pc.Cluster
	}
}

func TestBlueGreenObservedEndpointSwitch(t *testing.T) {
	sc := BlueGreen()
	before, after := sc.Frames[0], sc.Frames[1]

	svcOf := func(s Snapshot) Service { return s.Clusters[0].Services[0] }
	b, a := svcOf(before), svcOf(after)

	if b.ActiveRev != "r12" || b.Switched() {
		t.Fatalf("before: want active r12 and no switch, got active=%q switched=%v", b.ActiveRev, b.Switched())
	}
	if a.ActiveRev != "r13" || a.PrevRev != "r12" || !a.Switched() {
		t.Fatalf("after: want r12->r13 switch, got active=%q prev=%q switched=%v", a.ActiveRev, a.PrevRev, a.Switched())
	}
	if a.ReadyEndpoints() != 4 {
		t.Fatalf("after: want 4 ready endpoints, got %d", a.ReadyEndpoints())
	}
	// Endpoints after the switch must reference r13 (green) pods only.
	green := map[string]bool{}
	for _, n := range after.Clusters[0].Nodes {
		for _, p := range n.Pods {
			if p.Revision == "r13" {
				green[p.UID] = true
			}
		}
	}
	for _, e := range a.Endpoints {
		if !green[e.PodUID] {
			t.Fatalf("endpoint %q is not an r13 pod after the switch", e.PodUID)
		}
	}
	// The model carries no traffic-share field — active backend is membership only.
	// (Structural guarantee: Service exposes ActiveRev/PrevRev/Endpoints, not a ratio.)
}

func TestRollingUpdateSurgeCountedOnce(t *testing.T) {
	// In the mid-roll frame, every pod belongs to exactly one revision owner and
	// no UID is duplicated across revisions.
	frame := RollingUpdate().Frames[1]
	seen := map[string]string{} // uid -> owner
	byRev := map[string]int{}
	for _, pc := range allPods(frame) {
		p := pc.Pod
		if prevOwner, dup := seen[p.UID]; dup {
			t.Fatalf("pod UID %q double-counted (owners %q and %q)", p.UID, prevOwner, p.OwnerName)
		}
		seen[p.UID] = p.OwnerName
		byRev[p.Revision]++
	}
	if byRev["r20"] == 0 || byRev["r21"] == 0 {
		t.Fatalf("expected both old (r20) and new (r21) revisions present, got %v", byRev)
	}
}

func TestNodeDrainDistinctReplacementUIDs(t *testing.T) {
	sc := NodeDrain()
	before, after := sc.Frames[0], sc.Frames[1]

	// Find the pod that was running on gpu-03 before the drain.
	var leaving Pod
	for _, n := range before.Clusters[0].Nodes {
		if n.Name == "gpu-03" {
			for _, p := range n.Pods {
				if p.OwnerName == "checkout-6f2" {
					leaving = p
				}
			}
		}
	}
	if leaving.UID == "" {
		t.Fatal("setup: no checkout pod on gpu-03 before drain")
	}

	// Its replacement must be a DIFFERENT UID, same owner + revision, on another node.
	var replacement Pod
	var replacementNode string
	for _, n := range after.Clusters[0].Nodes {
		if n.Name == "gpu-03" {
			continue
		}
		for _, p := range n.Pods {
			if p.OwnerName == "checkout-6f2" && p.Ready {
				replacement, replacementNode = p, n.Name
			}
		}
	}
	if replacement.UID == "" {
		t.Fatal("no replacement pod scheduled on another node")
	}
	if replacement.UID == leaving.UID {
		t.Fatalf("replacement reused the drained pod's UID %q (implies migration)", leaving.UID)
	}
	if replacement.OwnerName != leaving.OwnerName || replacement.Revision != leaving.Revision {
		t.Fatalf("replacement not correlated by owner+revision: %+v vs %+v", replacement, leaving)
	}
	if replacementNode == "gpu-03" {
		t.Fatal("replacement must not land on the cordoned node")
	}

	// The drained pod itself must now be terminating (not silently gone).
	var terminating bool
	for _, n := range after.Clusters[0].Nodes {
		if n.Name == "gpu-03" {
			for _, p := range n.Pods {
				if p.UID == leaving.UID && p.Terminating {
					terminating = true
				}
			}
		}
	}
	if !terminating {
		t.Fatalf("drained pod %q should be shown terminating", leaving.UID)
	}

	// A capacity-blocked replacement must be visible as pending, not hidden.
	if len(after.Clusters[0].Unscheduled) == 0 {
		t.Fatal("expected a pending/unscheduled replacement to be visible")
	}
	if after.Clusters[0].Unscheduled[0].Reason == "" {
		t.Fatal("pending pod must carry a scheduler reason")
	}
}

func TestNodeDrainThreeFrames(t *testing.T) {
	sc := NodeDrain()
	if len(sc.Frames) != 3 {
		t.Fatalf("want 3 drain frames, got %d", len(sc.Frames))
	}
	cordoned := func(s Snapshot) Node {
		for _, n := range s.Clusters[0].Nodes {
			if n.Cordoned {
				return n
			}
		}
		t.Fatal("no cordoned node in frame")
		return Node{}
	}

	// Frame 0 — running: three pods on the cordoned node, none terminating.
	f0 := cordoned(sc.Frames[0])
	if len(f0.Pods) != 3 {
		t.Fatalf("frame 0: cordoned node should run 3 pods, got %d", len(f0.Pods))
	}
	for _, p := range f0.Pods {
		if p.Terminating {
			t.Errorf("frame 0: pod %s should not be terminating", p.UID)
		}
	}

	// Frame 1 — draining: those pods terminate; replacements have DISTINCT UIDs.
	leaving := map[string]string{} // owner -> leaving UID
	for _, p := range cordoned(sc.Frames[1]).Pods {
		if !p.Terminating {
			t.Errorf("frame 1: cordoned pod %s should be terminating", p.UID)
		}
		leaving[p.OwnerName] = p.UID
	}
	if len(leaving) != 3 {
		t.Fatalf("frame 1: want 3 terminating pods, got %d", len(leaving))
	}
	f1 := sc.Frames[1].Clusters[0]
	repl := map[string]string{} // owner -> replacement UID
	for _, n := range f1.Nodes {
		if n.Cordoned {
			continue
		}
		for _, p := range n.Pods {
			if !p.Terminating {
				repl[p.OwnerName] = p.UID
			}
		}
	}
	for _, p := range f1.Unscheduled {
		repl[p.OwnerName] = p.UID
	}
	for owner, luid := range leaving {
		ruid, ok := repl[owner]
		if !ok {
			t.Errorf("frame 1: owner %s has no replacement", owner)
			continue
		}
		if ruid == luid {
			t.Errorf("frame 1: owner %s replacement reuses UID %s (implies migration)", owner, luid)
		}
	}
	if len(f1.Unscheduled) == 0 || f1.Unscheduled[0].Reason == "" {
		t.Error("frame 1: expected a pending replacement carrying a scheduler reason")
	}

	// Frame 2 — settled: cordoned node empty; replacements ready; pending remains.
	if pods := cordoned(sc.Frames[2]).Pods; len(pods) != 0 {
		t.Errorf("frame 2: cordoned node should be empty, got %d pods", len(pods))
	}
	f2 := sc.Frames[2].Clusters[0]
	readyRepl := 0
	for _, n := range f2.Nodes {
		if n.Cordoned {
			continue
		}
		for _, p := range n.Pods {
			if p.Ready {
				readyRepl++
			}
		}
	}
	if readyRepl < 2 {
		t.Errorf("frame 2: want >=2 ready replacements, got %d", readyRepl)
	}
	if len(f2.Unscheduled) == 0 {
		t.Error("frame 2: the capacity-blocked pod should remain pending")
	}
}

func TestStaleRestrictedExplicit(t *testing.T) {
	frame := StaleRestricted().Frames[0]
	byName := map[string]ClusterView{}
	for _, c := range frame.Clusters {
		byName[c.Name] = c
	}
	if byName["ok-mgmt"].Watch != WatchReconnecting || byName["ok-mgmt"].Metrics != FeedStale {
		t.Errorf("ok-mgmt should be reconnecting with stale metrics, got %+v", byName["ok-mgmt"])
	}
	if lab := byName["ok-lab"]; lab.Watch != WatchRestricted || lab.Note == "" {
		t.Errorf("ok-lab should be restricted with a verbatim RBAC note, got %+v", lab)
	}
	if down := byName["ok-shared"]; down.Watch != WatchDisconnected || down.Note == "" {
		t.Errorf("ok-shared should be disconnected with a reason, got %+v", down)
	}
	// A stale meter must not report a percentage.
	for _, n := range byName["ok-mgmt"].Nodes {
		if n.CPU.Percent() != -1 {
			t.Errorf("stale CPU meter should not yield a percent, got %d", n.CPU.Percent())
		}
	}
}

func TestMeterPercent(t *testing.T) {
	cases := []struct {
		m    Meter
		want int
	}{
		{Meter{Used: 4, Allocatable: 8, State: FeedFresh}, 50},
		{Meter{Used: 8, Allocatable: 8, State: FeedFresh}, 100},
		{Meter{Used: 9, Allocatable: 8, State: FeedFresh}, 100}, // clamped
		{Meter{State: FeedStale}, -1},
		{Meter{Used: 1, Allocatable: 0, State: FeedFresh}, -1},
	}
	for i, c := range cases {
		if got := c.m.Percent(); got != c.want {
			t.Errorf("case %d: Percent()=%d, want %d", i, got, c.want)
		}
	}
}

func TestFixtureSourceDeterministicAndCoalesced(t *testing.T) {
	src := NewFixtureSource(BlueGreen())
	if src.Frames() != 2 {
		t.Fatalf("want 2 frames, got %d", src.Frames())
	}
	// Snapshot starts on the first frame.
	if got := src.Snapshot(); got.Clusters[0].Services[0].ActiveRev != "r12" {
		t.Fatalf("initial snapshot should be the pre-switch frame, got active=%q", got.Clusters[0].Services[0].ActiveRev)
	}
	// Advance emits the next frame on Updates.
	if !src.Advance() {
		t.Fatal("Advance should report progress on a 2-frame scenario")
	}
	select {
	case f := <-src.Updates():
		if f.Clusters[0].Services[0].ActiveRev != "r13" {
			t.Fatalf("advanced frame should be post-switch, got active=%q", f.Clusters[0].Services[0].ActiveRev)
		}
	default:
		t.Fatal("Advance did not emit a frame")
	}
	// No further frames.
	if src.Advance() {
		t.Fatal("Advance past the last frame should return false")
	}
	// Stop closes the channel and is idempotent.
	src.Stop()
	src.Stop()
	if _, open := <-src.Updates(); open {
		t.Fatal("Updates channel should be closed after Stop")
	}

	// Determinism: building the scenario twice yields identical timestamps.
	a, b := BlueGreen(), BlueGreen()
	if !a.Frames[1].Observed.Equal(b.Frames[1].Observed) {
		t.Fatal("fixture timestamps are not deterministic")
	}
}
