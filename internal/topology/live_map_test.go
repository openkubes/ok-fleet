package topology

import (
	"testing"

	"github.com/openkubes/ok-fleet/internal/fleet"
)

func TestDecodePod(t *testing.T) {
	raw := `{"metadata":{"uid":"u1","name":"web-1","namespace":"shop","labels":{"pod-template-hash":"r21"},"ownerReferences":[{"kind":"ReplicaSet","name":"web-9d1"}],"deletionTimestamp":"2026-01-01T00:00:00Z"},"spec":{"nodeName":"n1"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}`
	rec, ok := decodePod([]byte(raw))
	if !ok {
		t.Fatal("decode failed")
	}
	if rec.uid != "u1" || rec.name != "web-1" || rec.node != "n1" || rec.revision != "r21" {
		t.Fatalf("bad pod rec: %+v", rec)
	}
	if rec.ownerKind != "ReplicaSet" || rec.ownerName != "web-9d1" {
		t.Fatalf("bad owner: %+v", rec)
	}
	if rec.phase != PhaseRunning || !rec.ready || !rec.terminating {
		t.Fatalf("bad status: %+v", rec)
	}
}

func TestDecodePodPendingReason(t *testing.T) {
	raw := `{"metadata":{"uid":"u2","name":"web-2","namespace":"shop"},"spec":{},"status":{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable"}]}}`
	rec, ok := decodePod([]byte(raw))
	if !ok || rec.phase != PhasePending || rec.node != "" || rec.reason != "Unschedulable" {
		t.Fatalf("pending pod rec = %+v ok=%v", rec, ok)
	}
}

func TestDecodeNode(t *testing.T) {
	raw := `{"metadata":{"name":"n1","labels":{"node-role.kubernetes.io/worker":"","node-role.kubernetes.io/gpu":""}},"spec":{"unschedulable":true},"status":{"conditions":[{"type":"Ready","status":"True"}]}}`
	rec, ok := decodeNode([]byte(raw))
	if !ok || rec.name != "n1" || !rec.ready || !rec.cordoned {
		t.Fatalf("node rec = %+v ok=%v", rec, ok)
	}
	if len(rec.roles) != 2 || rec.roles[0] != "gpu" || rec.roles[1] != "worker" {
		t.Fatalf("roles not sorted/collected: %v", rec.roles)
	}
}

func TestBuildClusterViewGroupsPodsAndUnscheduled(t *testing.T) {
	id := fleet.ID{Source: "s", Context: "ok-ai"}
	nodes := map[string]nodeRec{"n1": {name: "n1", ready: true}}
	pods := map[string]podRec{
		"u1": {uid: "u1", name: "web-1", node: "n1", phase: PhaseRunning, ready: true},
		"u2": {uid: "u2", name: "web-2", node: "", phase: PhasePending, reason: "Insufficient cpu"},
	}
	cv := buildClusterView(id, "ok-ai", WatchLive, SyncSynced, "", nodes, pods)
	if len(cv.Nodes) != 1 || len(cv.Nodes[0].Pods) != 1 || cv.Nodes[0].Pods[0].UID != "u1" {
		t.Fatalf("node/pod grouping wrong: %+v", cv.Nodes)
	}
	if len(cv.Unscheduled) != 1 || cv.Unscheduled[0].UID != "u2" || cv.Unscheduled[0].Reason != "Insufficient cpu" {
		t.Fatalf("unscheduled wrong: %+v", cv.Unscheduled)
	}
	if cv.Metrics != FeedAbsent || cv.Sync != SyncSynced {
		t.Fatalf("expected metrics absent + synced, got metrics=%v sync=%v", cv.Metrics, cv.Sync)
	}
	// Meters have no live feed in Gate A → no percentage.
	if cv.Nodes[0].CPU.Percent() != -1 {
		t.Fatalf("meter without metrics should not yield a percent")
	}
}
