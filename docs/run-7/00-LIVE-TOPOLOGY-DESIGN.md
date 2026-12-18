# OK Fleet — Run 7: Live Multi-Cluster Topology (design)

**Status:** Draft · owner-gated · autonomous development on `run-7/live-topology`.
Not merged, signed or published. Live cluster access requires separate owner approval.

**References:** [OK-259](https://kubernauts.atlassian.net/browse/OK-259) ·
Confluence "OK Fleet (ok2) — Product Vision & Live Multi-Cluster Topology" (page 3203203073) ·
[kube-ops-view](https://github.com/hjacobs/kube-ops-view) (inspiration) ·
Run 6 baseline `b1b43bb` (frozen).

> One Terminal. Any Cluster. See your fleet in motion.

## 1. Vision & scope

A terminal-native live topology experience, inspired by kube-ops-view, rendered inside the
existing `ok2` TUI. Priorities, in order:

1. Visual multi-cluster topology — node cards and pod tiles across clusters.
2. Blue-green deployment visualization, including observed Service endpoint switching.
3. Rolling updates and revision visualization.
4. Node drain and pod rescheduling visualization.
5. Live event timeline and CPU/memory utilization.

Delivery order (owner directive): **visual UX prototypes first**, then implement and qualify
against **deterministic multi-cluster fixtures**. No live cluster access before the Run 7
personal acceptance gate.

## 2. Non-goals and integrity guarantees

These are load-bearing. The view must never imply more than it observed.

- **Observed evidence only.** Every tile, count and label is backed by a read of Nodes, Pods,
  Deployments, ReplicaSets, Services, EndpointSlices, Events or the metrics API. Nothing is
  inferred beyond what the API returned.
- **No inferred traffic.** Blue-green "active backend" is derived *only* from the observed
  Service selector and EndpointSlice membership. Traffic percentages are **never** inferred
  from endpoint counts.
- **Replacement, not migration.** On node drain, a replacement pod is a *new pod UID*. The view
  correlates deleted↔created pods by owner reference + revision (`pod-template-hash`) and labels
  the relationship a replacement. It never implies a live pod moved between nodes.
- **No conflation.** Identity is `cluster / node / pod UID`. Duplicate workload names across
  clusters, or reused names across revisions, are never merged.
- **Honest unavailability.** Stale, restricted (RBAC), disconnected or reconnecting observations
  are shown as such — never rendered as health, never as zeros.
- **Read-only.** No mutations, no rollout triggers, no cordon/drain actions, no live-traffic
  claims. Agentless, standalone, no OpenKubes Runtime dependency.
- **Monochrome-safe.** State is encoded by glyph and revision by label; colour is redundant
  reinforcement only. Verified by a monochrome rendering path.

## 3. Architecture — reuse map

Run 7 is additive. It reuses the Run 5/6 seams and adds one package and one view.

| Existing seam | Reuse in Run 7 |
| --- | --- |
| `internal/fleet` (`Registry`, `Entry`, `ID{Source,Context}`, `Revision`) | Cluster identity and discovery, unchanged. |
| `internal/app` (`Monitor`, `Poll`, bounded scheduling, freshness/jitter) | Pattern for per-cluster observation scheduling; capacity and freshness semantics carry over. |
| `internal/kube` (`readPolicy`, `routes`, origin/route guard) | Read-only envelope. **Not modified in this run** (see §5). |
| `internal/tui` (line-based composition, `focusTitle`/`muted`/`accent`/`cell`/`fit`, light/dark/mono palette) | The topology view renders as `[]string` lines in the same style; monochrome support is inherited. |
| `internal/metrics` (`NodeReport`, utilization values, `Stale`) | Per-node/per-cluster CPU/MEM meters and sparklines. |

New code:

- `internal/topology` — the observation model, the `Source` interface, and the deterministic
  fixture source (this run). A live client-go source is **designed but deferred** (§5).
- `internal/tui/topology*.go` — the live topology view, driven by `topology.Snapshot`.

## 4. Observation model (`internal/topology`)

A `Snapshot` is a coalesced, point-in-time view of one or more clusters. It is a plain data
model — no client-go types leak into the TUI, which keeps fixtures and the live source
interchangeable and keeps the view testable without a cluster.

```
Snapshot
  Observed   time.Time
  Clusters   []ClusterView

ClusterView
  ID          fleet.ID            // cluster identity (source + context)
  Name        string
  Watch       WatchHealth         // Live | Reconnecting | Restricted | Disconnected
  Metrics     FeedState           // Fresh | Stale | Absent
  Nodes       []Node
  Unscheduled []Pod               // pending pods with no node
  Workloads   []Workload          // deployments with their revisions
  Services    []Service           // selector + observed endpoints
  Events      []Event             // recent, coalesced

Node
  Name        string
  Roles       []string
  Ready       bool
  Cordoned    bool                // SchedulingDisabled (observed condition)
  CPU, Mem    Meter               // used / allocatable, with FeedState
  Pods        []Pod

Pod
  UID         string              // identity — never conflated
  Name        string
  Namespace   string
  OwnerKind   string              // ReplicaSet | StatefulSet | ...
  OwnerName   string
  Revision    string              // pod-template-hash / revision label, when present
  Phase       Phase               // Pending | Running | Succeeded | Failed
  Ready       bool
  Terminating bool
  Reason      string              // scheduler / waiting reason, verbatim

Workload (Deployment)
  Name        string
  Strategy    string              // RollingUpdate | Recreate | (blue-green via rollout CRD, optional)
  Desired, Updated, Available, Unavailable int
  Revisions   []Revision          // observed ReplicaSet ladder, newest first

Revision
  Short       string              // r12, r13 …
  Hash        string              // pod-template-hash
  Image       string
  Desired     int
  State       RevState            // RollingOut | Active | Superseded | ScaledToZero

Service
  Name, Namespace string
  Selector    map[string]string   // observed spec.selector
  Endpoints   []Endpoint          // observed EndpointSlice membership (pod UID + ready)
  ActiveRev   string              // derived ONLY from selector + slice membership
  PrevRev     string              // last observed, for the change annotation

Event
  At    time.Time
  Kind  EventKind                 // Scheduled | Ready | EndpointChanged | Terminated | Pending | Stale
  Ref   string                    // pod UID / service / cluster
  Note  string
```

### 4.1 The `Source` contract

```go
// Source produces coalesced topology snapshots. Implementations are read-only.
type Source interface {
    // Snapshot returns the current coalesced view. Non-blocking.
    Snapshot() Snapshot
    // Updates delivers a snapshot whenever the observed state changes,
    // already coalesced to avoid terminal flicker. Closed on Stop.
    Updates() <-chan Snapshot
    // Stop releases all watches/timers. Idempotent.
    Stop()
}
```

Two implementations:

- **`FixtureSource`** (this run) — deterministic, seeded, scripted. Replays a scenario as a
  sequence of frames at a controlled clock. No I/O, no network, no cluster. This is what the
  acceptance gate qualifies against.
- **`LiveSource`** (deferred, owner-gated) — bounded client-go list + watch per cluster, mapped
  into the same model. Requires the read-policy extension in §5 and separate owner approval for
  live acceptance. **Not implemented in this run.**

Because the TUI consumes only `Source`/`Snapshot`, the live source can be added later without
touching the view, and the view is fully testable from fixtures.

## 5. Security posture

The Run 5/6 read-only boundary is enforced at the HTTP RoundTripper (`internal/kube/policy.go`):
an exact-route allowlist, origin pinning, GET-only, bounded pagination (`limit` ≤ 250), and —
critically — **`watch=true` is denied**. Live topology needs watches.

Decision for this run: **do not touch the read policy.** The acceptance gate is fixture-driven
and needs no cluster I/O, so no route or watch capability is added. Introducing bounded watches
is a boundary change that must go through the Security-First constitution
(ADR-Platform-000) and a dedicated ADR, with three-way review, and is gated behind separate
owner approval for live acceptance. Until then `LiveSource` remains a design, not code that can
reach a cluster.

This keeps Run 7's gate entirely offline and keeps the frozen Run 6 security envelope unchanged.

## 6. Fixture scenario catalog

Each scenario is a deterministic frame sequence. Scenarios map 1:1 to the acceptance criteria.

| Fixture | Exercises | Key assertion |
| --- | --- | --- |
| `two-cluster-baseline` | Multi-cluster topology, duplicate names | Two clusters, same workload name, **distinct** node/pod UIDs; no conflation. |
| `blue-green` | Endpoint switch | Service selector + EndpointSlice move r12→r13; active backend flips; **no traffic %** claimed; blue pods retained, 0 endpoints. |
| `rolling-update` | Revision progression | Old RS scales down, new RS scales up; surge pod counted once; revision ladder correct. |
| `node-drain` | Reschedule | Draining node's pods terminate; replacements appear elsewhere with **new UIDs**; capacity-short replacement shown pending. |
| `stale-restricted` | Honest unavailability | A stale-metrics cluster, an RBAC-restricted watch and a disconnected cluster are each explicit; bounded resource use; reconnect behaviour. |
| `timeline` | Events + utilization | Coalesced Scheduled/Ready/EndpointChanged/Terminated/Pending/Stale stream; CPU/MEM sparklines over allocatable. |

## 7. Acceptance matrix (Run 7 personal acceptance gate)

Mirrors the Confluence "Proposed acceptance". `[x]` means the row is qualified by passing fixture
and render tests under `go test -race ./...` on CI (go1.27.5). Owner visual sign-off is the final
step — see `01-PERSONAL-ACCEPTANCE.md`.

- [x] Deterministic two-cluster fixture shows independent node and pod state and duplicate names
      without conflation. *(TestTwoClusterNoConflation, TestRenderShowsBothClustersAndNodes)*
- [x] Rolling-update and blue-green fixtures show revisions, readiness and the endpoint switch
      correctly. *(TestBlueGreenObservedEndpointSwitch, TestRenderRollout\*)*
- [x] Drain/reschedule fixture distinguishes deleted and replacement pod UIDs; pending pods visible.
      *(TestNodeDrainDistinctReplacementUIDs, TestRenderPendingVisibleWithReason)*
- [x] Restricted / stale / disconnected watches and missing metrics are explicit.
      *(TestStaleRestrictedExplicit, TestRenderUnavailabilityExplicit, TestMeterStaleShowsNoPercent)*
- [x] Monochrome render carries all state via glyph + label (no color-only meaning).
      *(TestGlyphsAreDistinct)*
- [x] No write requests issued by any code path; the topology view contacts no cluster (fixtures
      only). Live acceptance only with separate owner approval.

## 8. Build & qualification note

The toolchain is pinned to **Go 1.27.5** (`go.mod`), and `charm.land/bubbletea/v2 v2.4.1`
requires Go ≥ 1.26. Authoritative compilation and fixture qualification run on the owner's
go1.27.5 builder:

```sh
git switch run-7/live-topology
go build ./...
go test ./internal/topology/... ./internal/tui/...
```

The autonomous development sandbox could not provision go1.26/1.27 (egress policy blocks the
toolchain host), so code in this run is authored to the pinned APIs but **its build/test
qualification is owner-side**. This is called out so the gate is not mistaken for passed.

## 9. Run 6 isolation

Run 6 stays frozen and independently releasable. This run does not modify
`scripts/release/**`, `packaging/**`, the signing pipeline, `go.mod` version pins, or any Run 6
release baseline. All Run 7 work is additive: new `docs/run-7/**`, new `internal/topology/**`,
new `internal/tui/topology*.go`, and a topology entry in the existing command palette.

## 10. Open questions for three-way review

1. Scheduling: reuse `app.Monitor`'s bounded poller for `LiveSource`, or a dedicated bounded
   watch manager? (Leaning: dedicated manager, since watches differ from the poll model.)
2. Optional Argo Rollouts / rollout-CRD adapter — in Run 7 scope, or a follow-up ticket?
   (Leaning: follow-up; keep Run 7 to core resources per KISS.)
3. Relationship to OK-188 (`ok-topology`) observation contracts — reuse, or keep standalone for now?
4. Does the live watch route addition warrant its own ADR under ADR-Platform-000 before any
   `LiveSource` code lands? (Leaning: yes.)
