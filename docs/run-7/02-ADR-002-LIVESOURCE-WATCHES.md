# ADR 002 — LiveSource: bounded, read-only Kubernetes watches for live topology

**Status:** Proposed — **reconciled after three-way review** (Claude + GPT); ready for
**Arash GO/NO-GO**. Not Accepted. Run 7B · **owner-gated**. Both AI reviewers concur on the
core architecture; GPT gave **conditional approval** and its seven findings are reconciled
below. No implementation, policy change or cluster I/O before Accept and the two separate
owner approvals (Gate A / Gate B, §Gate). Extends
[ADR 001](../discovery/02-ADR-001-ARCHITECTURE.md) (read-only boundary) and the Run 7
[design](00-LIVE-TOPOLOGY-DESIGN.md). Internal review:
[`03-ADR-002-INTERNAL-REVIEW.md`](03-ADR-002-INTERNAL-REVIEW.md). Supersedes nothing.

## Context

Run 7A delivered the topology observation model, the read-only `Source` contract, deterministic
fixtures and the `:topology` view — qualified offline and **frozen at `1f8928f`**. The only
missing piece to drive the view from real fleets is a live data source.

The Run 5/6 read boundary (`internal/kube/policy.go`) is strict: an exact-route allowlist,
origin pinning, GET-only, bounded pagination (`limit ≤ 250`), and **`watch=true` denied**. Live
topology needs watches — a boundary change, hence this ADR. Guarantees that must survive: bounded,
read-only, agentless, standalone, distribution-neutral, multi-cluster, no mutations, no runtime
dependency, observed-evidence-only.

## Decision

Introduce `internal/topology.LiveSource`, implementing the existing read-only `Source` interface
via **per-cluster bounded client-go list+watch**, behind a narrowly scoped read-policy extension.
`Source`/`Snapshot` and the view do not change — only where snapshots come from.

### 1. Read-policy extension (security boundary + watch semantics)

- **Watch allowlist.** Permit `watch=true` **only** on an explicit collection allowlist: Nodes,
  Pods, Deployments, ReplicaSets, Services, EndpointSlices (metrics stays list-only, optional).
  The watch is a plain chunked **GET** — never an Upgrade/SPDY/WebSocket (the existing
  `Upgrade`-header rejection stays, keeping exec/attach/portforward out). No write verbs ever.
- **Bounded params.** Allowed only with `watch=true`, `resourceVersion`, `timeoutSeconds`
  (server-bounded; client sets a jittered ceiling), `allowWatchBookmarks=true`, optional
  `labelSelector`/`fieldSelector`. Anything else, or a watch on any other route, is denied. The
  initial LIST keeps `limit ≤ 250` + `continue`.
- **Watch start RV correctness.** A watch resumes from the **LIST response's
  `metadata.resourceVersion`** (consistent across pagination), never from item RVs; `RV=0` is
  rejected for the initial list.
- **Request-shape pinning (WatchList).** The exact client-go request surface is pinned by the
  mandatory compatibility spike (see Gate). client-go **WatchList** (streaming initial events via
  `sendInitialEvents` + `resourceVersionMatch`) changes the request shape; **Run 7B disables
  WatchList** to keep the classic, enumerable list+watch surface unless the spike shows the
  policy should instead permit those params.
- **Events are a bounded LIST, not a watch** *(GPT G4)*. A count `limit` is not a time window.
  Events are read by **bounded pagination** (`limit ≤ 250`, a bounded max page count), filtered
  **client-side** to the display window by `eventTime`/series (no reliable server-side time filter
  across versions), with **explicit incomplete-result semantics**: if the budget truncates the
  set, the timeline is labelled *incomplete*, never implied complete.
- **Ingest transform.** An informer `TransformFunc` strips `managedFields` and oversized
  annotations at ingest. Metadata-only informers are not usable for Pods (status needed), so full
  objects are ingested but trimmed.
- **Route-scoped, fail-closed.** A new policy test enumerates allowed/denied watch shapes,
  mirroring the existing `policy_test`/`client_test`; it asserts the Events watch is denied while
  the bounded Events list is allowed.

### 2. RBAC

- **Verbs.** `list` + `watch` (+ `get` for discovery) on the allowlisted resources only — never
  Secrets or ConfigMaps. Dedicated read-only **ClusterRole**, separately-authorized credential per
  cluster, never admin context. Example (illustrative, not applied):

  ```yaml
  apiVersion: rbac.authorization.k8s.io/v1
  kind: ClusterRole
  metadata: { name: ok-fleet-topology-readonly }
  rules:
    - { apiGroups: [""],                  resources: [nodes, pods, services],     verbs: [get, list, watch] }
    - { apiGroups: [apps],                resources: [deployments, replicasets],  verbs: [get, list, watch] }
    - { apiGroups: [discovery.k8s.io],    resources: [endpointslices],            verbs: [get, list, watch] }
    - { apiGroups: [events.k8s.io],       resources: [events],                    verbs: [get, list] }  # list-only
  ```

- **Events** via `events.k8s.io/v1`, list-only (§1).
- **Fail-closed, per facet.** 403 → facet/cluster `WatchRestricted` (verbatim reason), never shown
  healthy; partial RBAC degrades only that facet. 401 → `Unauthorized` + credential re-open (§5).
- **No authorization pre-flight** *(GPT concurs)*. SSRR/SSAR are POSTs; permitting them would
  breach GET-only. The design relies on fail-closed 403 handling — **strict GET-only preserved**.

### 3. Reconnect behavior

- **Bookmarks are best-effort, not guaranteed** *(GPT G5)*. A server may not send them; correctness
  never depends on them. The guaranteed recovery is **relist-with-Replace on 410**.
- **Resume vs. relist vs. re-auth vs. throttle.** Normal close / timeout → resume from last RV;
  **410 Gone** → relist-with-**Replace** (deleted objects removed — no ghosts); **401** → re-open
  credentials (§5) then relist; **429** (APF) → honor `Retry-After`, back off, surface rate-limited.
- **Three independent signals, never conflated** *(GPT G5)*: **connection/watch health**
  (Live / Reconnecting / Down), **cache sync** (Syncing / Synced / Partial, from informer
  initial-list completion), and **metrics freshness** (Fresh / Stale / Absent). The badge composes
  them. *(Model addition for Run 7B: a `SyncState` field on `ClusterView`; additive — the Run 7A
  model stays frozen.)*
- **Backoff.** Exponential with jitter, capped, independent per resource and per cluster, with a
  connection-attempt budget. Data is marked stale after a freshness threshold while down.
- **Coalesce** watch events into `Snapshot`s on a tick (same anti-flicker contract as fixtures).

### 4. Resource ceilings + multi-cluster isolation

- **Enforceable budgets** *(GPT G2 — the absolute "never OOM" guarantee is removed)*. Configurable,
  with safe defaults, each **enforced at ingest**:
  - max objects per resource per cluster;
  - max bytes per object (oversized → trimmed or dropped);
  - max total cache bytes per cluster;
  - pagination: page size `≤ 250`, max pages per relist;
  - workqueue depth cap; relist-cache size cap; snapshot size cap.

  On breach of any budget the affected resource/cluster is marked `Partial` and ingestion is **shed
  deterministically**. The design makes **no absolute OOM-safety claim**; it bounds resource use by
  these enforced budgets and sheds load on breach.
- **Total isolation** *(GPT G concurs)*. Per cluster: own `rest.Config`, client, informer factory
  and workqueue. **No shared cache, no shared rate limiter.** One cluster's failure, throttling or
  RBAC gap never blocks another. Per-cluster panic recovery; a failure is isolated, never fatal.
- **Watch budget** = `FleetLimit (≤ 11) × ≤ 6` long-lived connections; Events is a bounded list.
- **Rate limiting.** Modest per-client QPS/Burst for lists; honor APF 429.

### 5. Lifecycle management

- **States** `Starting → Live → Degraded → Stopped` per cluster (via `WatchHealth`).
- **Deterministic Stop.** `Stop()` is idempotent, cancels every per-cluster context, closes all
  watches, drains workqueues and **joins all goroutines** (a `WaitGroup`, mirroring `Model.Close()`)
  before returning. A no-leak goroutine-count test is required.
- **Fleet changes.** On cluster removal, tear down only that cluster. 
- **Credential rotation — trust material never silently accepted** *(GPT G1)*. Rotation re-derives
  **only** credential material (token file, exec token) within an **unchanged, validated kubeconfig
  revision**. Any change to **trust material** — CA, server, TLS server name, client cert/key, or
  exec command/args — changes the `fleet.Revision` and is treated as **`ErrChanged`**: re-validated
  through the existing Registry rules (rescan / owner re-consent), **never silently accepted**.
  ADR-001's auth policy and exec-auth restrictions carry over unchanged.

### 6. Integrity — suppress conclusions on partial observations *(GPT G6)*

Beyond the observed-evidence rules carried from Run 7A: any **derived conclusion is suppressed or
marked indeterminate** when the observations it needs are partial, restricted, stale or not yet
synced. Specifically — the blue-green **active backend** and **endpoint switch** render only when the
Service selector *and* EndpointSlice are synced and unrestricted (else "endpoints unavailable");
**rollout complete** only on a synced ReplicaSet/Pod view; **drain settled** and **replacement
correlation** only when node and pod observations are synced. A restricted or syncing facet never
yields a confident conclusion. No mutations, no rollout triggers, no live-traffic claims.

## Conformance to ADR-Platform-000 (Security First)

- **Least privilege** — enumerated watch allowlist, bounded params, Secrets/ConfigMaps excluded,
  Events list-only, no SSRR.
- **Fail-closed** — 401/403 → explicit Unauthorized/Restricted; budget breach → `Partial`; never a
  healthy-looking view on partial data.
- **No unqualified autonomy** — no mutations, no pre-flight writes, no inferred conclusions on
  partial data, no live-traffic inference.
- **Discover, don't invent** — model/view reused unchanged; the policy extension is the minimum
  that makes bounded watches work; request shape pinned by spike.

**D5:** ADR-002 stays **ok-fleet-local**, referencing ADR-Platform-000 via this mapping (no
duplicated platform ADR) *(GPT concurs)*.

## Consequences

- **+** Live topology on real fleets, same view and integrity rules, now with explicit
  partial-observation suppression.
- **+** The watch boundary is explicit, enumerable, tested and fail-closed; Events stays bounded;
  budgets are enforceable rather than aspirational.
- **−** New long-lived connections, caches and reconnect logic to bound and test; a compatibility
  spike is required before implementation.

## Alternatives considered

Bounded-polling-only (rejected: latency, misses transients); Events-via-watch (rejected: firehose);
shared informer factory (rejected: couples failure domains); broad watch allowance (rejected: least
privilege); SSRR/SSAR pre-flight (rejected: POST breaches GET-only — GPT concurs); metadata-only
informers for Pods (rejected: status needed); EndpointSlice legacy Endpoints fallback (rejected for
Run 7B — require `discovery.k8s.io/v1`).

## Gate — two separate owner approvals *(GPT G7)*

- **Pre-gate — offline compatibility spike** *(GPT G3)*. A mandatory `Story`+"Spike:" (per
  ways-of-working): on a **fake apiserver**, verify client-go 0.37 request shapes (routes, query
  params, headers) conform to the policy, and pin **WatchList** behaviour (disable, or extend the
  policy). No live cluster.
- **Gate A — offline implementation.** After Accept, a **separate owner approval** to begin
  **offline** work: the policy extension, `LiveSource`, policy tests and fake-apiserver/fixture
  tests — **no cluster I/O** — qualified via the existing GitHub Actions loop.
- **Gate B — live cluster access.** A **separate, explicit** owner approval for live acceptance
  against read-only credentials on the test clusters (`ok-ai`, `ok-iot`).

## Testing (offline; before any live run)

Policy enumeration (allowed/denied watch shapes; Events watch denied, bounded list allowed);
watch-stream fake-apiserver tests (410→relist-Replace ghost removal, best-effort bookmark resume,
normal-close resume, 401→re-auth, 429→backoff with `Retry-After`); Events bounded pagination +
client-side time filter + incomplete-result labelling; budget breach → `Partial`; `TransformFunc`
strips `managedFields`; lifecycle `Stop()` no-leak (goroutine count returns to baseline);
credential-rotation trust-change → `ErrChanged`; partial-observation conclusion suppression.

## Three-way review

"AI may argue; only humans merge." Both AI reviewers concur on the core architecture.

### Reconciliation of GPT findings (conditional approval)

| # | GPT finding | Disposition | Where |
| --- | --- | --- | --- |
| G1 | Preserve credential/exec trust on rotation; no silent accept of changed trust material | Reconciled | §5 |
| G2 | Enforceable memory/ingestion budgets; drop absolute "never OOM" | Reconciled | §4 |
| G3 | Offline client-go compatibility spike incl. WatchList | Reconciled | Gate (pre-gate), §1 |
| G4 | Bounded Events pagination + local time filter + incomplete-result semantics | Reconciled | §1 |
| G5 | Separate connection health / cache sync / metrics freshness; bookmarks not guaranteed | Reconciled | §3 (SyncState) |
| G6 | Suppress rollout/endpoint/drain conclusions on partial/restricted observations | Reconciled | §6 |
| G7 | Separate owner approval for offline implementation vs live access | Reconciled | Gate (A / B) |

### Additional decisions (recorded)

Prefer client-go **reflector/informer**, subject to the spike · keep **Metrics API polling** ·
require **EndpointSlice v1**, no legacy fallback in Run 7B · keep **topology and health-monitor
caches separate** · keep **ADR-002 ok-fleet-local** with the platform conformance reference.

### Review log

| Reviewer | Date | Verdict | Notes |
| --- | --- | --- | --- |
| Claude | 2026-12-18 | Proceed to GPT review | Design sound; 11 findings folded in (`03-ADR-002-INTERNAL-REVIEW`) |
| GPT | 2026-12-18 | **Conditional approval** | Concurs core + Events-list + no-SSRR; 7 findings — reconciled above |
| Claude | 2026-12-18 | Reconciled | GPT G1–G7 folded in; additional decisions recorded; ready for Arash |
| Arash | | | GO/NO-GO (Accept → Gate A offline impl; Gate B live access separate) |

**Exit criteria:** Arash Accepts → Gate A (offline implementation approval) → implementation
qualified offline via CI, guarded by the §1 policy tests and watch-stream fixture tests → Gate B
(separate live-access approval). No cluster I/O before Gate B.

## Remaining implementation-time items (inside Gate A)

WatchList enable/disable per the spike result; exact budget default values; default
selectors/namespace scoping for very large fleets.
