# ADR 002 — LiveSource: bounded, read-only Kubernetes watches for live topology

**Status:** Proposed — **in three-way review** (not Accepted) · Run 7B ·
**owner-gated**. Claude internal architecture review complete (findings in
[`03-ADR-002-INTERNAL-REVIEW.md`](03-ADR-002-INTERNAL-REVIEW.md); refinements
folded in below). Awaiting GPT independent review and Arash GO. No implementation,
no policy change and no cluster I/O before this ADR is Accepted and a separate
explicit owner GO for live cluster access. Extends
[ADR 001](../discovery/02-ADR-001-ARCHITECTURE.md) (read-only boundary) and the
Run 7 [design](00-LIVE-TOPOLOGY-DESIGN.md). Supersedes nothing.

## Context

Run 7A delivered the topology observation model, the read-only `Source` contract,
deterministic fixtures and the `:topology` view — all qualified offline and frozen
at `1f8928f`. The only missing piece to drive the view from real fleets is a live
data source.

The Run 5/6 read boundary (`internal/kube/policy.go`) is deliberately strict: an
exact-route allowlist, origin pinning, GET-only, bounded pagination (`limit ≤
250`), and **`watch=true` is denied**. Live topology needs streaming updates, so it
needs watches — a change to that boundary, and therefore an ADR-level decision.
The guarantees that must survive: bounded, read-only, agentless, standalone,
distribution-neutral, multi-cluster, no mutations, no runtime dependency,
observed-evidence-only.

## Decision

Introduce `internal/topology.LiveSource`, implementing the existing read-only
`Source` interface via **per-cluster bounded client-go list+watch**, behind a
narrowly scoped extension to the read policy. `Source`/`Snapshot` and the view do
not change — only where snapshots come from.

### 1. Read-policy extension (security boundary + watch semantics)

- **Watch allowlist.** Permit `watch=true` **only** on an explicit collection
  allowlist: Nodes, Pods, Deployments, ReplicaSets, Services, EndpointSlices
  (metrics stays list-only, optional). The watch is a plain chunked **GET** on the
  collection route — never an Upgrade/SPDY/WebSocket (the existing `Upgrade`-header
  rejection stays, which also keeps exec/attach/portforward out). No write verbs
  ever; POST/PUT/PATCH/DELETE stay rejected.
- **Bounded params.** A watch is allowed only with: `watch=true`,
  `resourceVersion`, `timeoutSeconds` (server-bounded; the client sets a jittered
  ceiling, e.g. 5–9 min, to force periodic re-establishment),
  `allowWatchBookmarks=true` (bookmarks are GA and supported by the target
  client-go 0.37 / k8s 1.37 line), and optional `labelSelector`/`fieldSelector`.
  Any other param, or a watch on any other route, is denied. The **initial LIST**
  keeps `limit ≤ 250` + `continue` pagination.
- **Watch start RV correctness.** A watch resumes from the **LIST response's
  `metadata.resourceVersion`** (consistent across a paginated list), never from an
  individual item RV. The initial list is a consistent read (RV unset); `RV=0`
  (watch-cache, possibly stale) is rejected for the initial list because it breaks
  the list→watch RV contract.
- **Events are NOT watched cluster-wide.** Events are the highest-churn resource;
  an unbounded cluster-wide Events watch is a firehose. Instead, the timeline uses a
  **bounded, short-window Events LIST** (field-selected, `limit ≤ 250`) on the same
  cadence as the poll model, or is scoped to the focused namespace. This keeps the
  Events read bounded and is a deliberate asymmetry from the other resources.
- **Ingest transform.** Objects are passed through a client-go informer
  `TransformFunc` that strips `managedFields` and oversized annotations at ingest
  (memory and noise reduction). Metadata-only informers are **not** usable for Pods
  (topology needs `status`: phase, readiness, nodeName, pod IPs via EndpointSlice),
  so full objects are ingested but trimmed.
- **Route-scoped, fail-closed.** The watch exception is enumerated route-by-route;
  a new policy test asserts the allowed and denied watch shapes, mirroring the
  existing `policy_test` / `client_test` enumerations.

> Data-sensitivity note: Pods expose container images, node assignment and (via
> EndpointSlice) pod IPs; this is read-only topology data, acceptable under the
> boundary, but Secrets/ConfigMaps remain explicitly excluded.

### 2. RBAC

- **Verbs.** `LiveSource` requires `list` + `watch` (and `get` for discovery) on the
  allowlisted resources only — never Secrets or ConfigMaps. A dedicated **read-only
  ClusterRole** and a **separately-authorized credential per cluster**; never the
  operator's admin context. Example (illustrative, not applied):

  ```yaml
  apiVersion: rbac.authorization.k8s.io/v1
  kind: ClusterRole
  metadata:
    name: ok-fleet-topology-readonly
  rules:
    - apiGroups: [""]
      resources: [nodes, pods, services]
      verbs: [get, list, watch]
    - apiGroups: [apps]
      resources: [deployments, replicasets]
      verbs: [get, list, watch]
    - apiGroups: [discovery.k8s.io]
      resources: [endpointslices]
      verbs: [get, list, watch]
    - apiGroups: [events.k8s.io]
      resources: [events]
      verbs: [get, list] # bounded list only; no watch
  ```

- **Events API group.** Use `events.k8s.io/v1` (the modern group), list-only per §1.
- **Fail-closed, per facet.** A **403** on a resource marks that facet/cluster
  `WatchRestricted` with the verbatim reason; the cluster stays visible, never shown
  as healthy. Partial RBAC (e.g. EndpointSlices forbidden) degrades only the
  blue-green endpoint facet. A **401** marks the cluster `Unauthorized`/Disconnected
  and triggers credential re-open (§5), not a permanent failure.
- **No authorization pre-flight (keeps GET-only).** `SelfSubjectRulesReview` /
  `SelfSubjectAccessReview` are **POSTs** to `authorization.k8s.io`; permitting them
  would breach the strict GET-only boundary. The design therefore **does not**
  pre-flight RBAC and instead relies on fail-closed 403 handling. (Alternative — a
  single reviewed SSRR exception — is recorded in Alternatives for GPT.)

### 3. Reconnect behavior

- **Resume vs. relist.** Resume from the last `resourceVersion`; advance it cheaply
  with watch **bookmarks**. Distinguish:
  - normal watch close / `timeoutSeconds` elapse → **resume** from last RV;
  - **410 Gone** ("too old resource version") → **full relist, then re-watch**;
  - **401** → re-open credentials (§5), then relist;
  - **429** (API Priority & Fairness throttling) → honor `Retry-After`, back off,
    surface a rate-limited state.
- **Relist = Replace, not merge.** On relist the per-cluster cache is **replaced**
  (reflector `Replace` semantics): objects absent from the relist are deleted, so no
  ghost pods/nodes survive a reconnect. This is a correctness requirement, not an
  optimization.
- **Backoff.** Exponential with jitter, capped (e.g. 30 s), independent per resource
  and per cluster; a connection-attempt budget avoids hammering a struggling
  apiserver.
- **Freshness.** While a stream is down, data is marked stale after a freshness
  threshold (reuse the existing `Freshness`/`FeedState` concept); the badge shows
  `WatchReconnecting`, and `WatchLive` only once caught up.
- **Coalesce.** Watch events are coalesced into `Snapshot`s on a tick to avoid
  terminal flicker — the same contract the fixture source already honours.

### 4. Resource ceilings + multi-cluster isolation

- **Per-cluster + global object ceilings.** A configurable per-cluster object cap
  (default modest, e.g. a few thousand pods) and a global cap; beyond it, stop
  ingesting and mark the cluster `Partial` rather than growing unbounded (never OOM).
- **Independent everything.** Per cluster: its own `rest.Config`, client-go client,
  informer factory and workqueue. **No shared cache and no shared rate limiter**
  across clusters. One cluster's failure, throttling or RBAC gap never blocks
  another (mirrors the bounded-poll capacity model in `app.Monitor`).
- **Watch budget.** Reuse the existing `FleetLimit` (≤ 11 monitored clusters) ×
  ≤ 6 watched resources ⇒ a bounded number of long-lived connections; Events is a
  bounded list, not a watch.
- **Rate limiting.** Modest per-client QPS/Burst for the initial lists; watches add
  little per-request load. Honor server APF 429 (§3).
- **Panic isolation.** Each cluster's goroutines recover from panics and mark the
  cluster degraded; a failure is isolated, never fatal to the process or other
  clusters.
- **Memory.** The §1 `TransformFunc` (drop `managedFields`/large annotations) cuts
  per-object footprint materially; combined with the caps this bounds total memory.

### 5. Lifecycle management

- **States.** `Starting → Live → Degraded → Stopped` per cluster, surfaced via the
  existing `WatchHealth`.
- **Deterministic Stop.** `LiveSource.Stop()` is idempotent, cancels every
  per-cluster `context`, closes all watches, drains workqueues and **joins all
  goroutines** (a `WaitGroup`, mirroring `Model.Close()` joining `logWorkers`)
  before returning — no goroutine or connection leaks. A no-leak test asserts the
  goroutine count returns to baseline.
- **Fleet changes.** On cluster removal, tear down just that cluster's watches and
  caches. On a kubeconfig **revision change** (`fleet.Revision`), rebuild that
  cluster's client — credentials may have rotated — without disturbing others.
- **Credential rotation.** Watches are long-lived; on a mid-watch **401**, re-open
  credentials from the registry (`OpenMaterial` re-derives from the current
  kubeconfig; exec plugins and token files may have rotated) and reconnect, rather
  than treating it as a permanent failure. No change to the global kubeconfig or
  current-context.

### 6. Guarantees carried over (unchanged)

Read-only; no mutations, no rollout triggers, no cordon/drain, no live-traffic
claims. The observed-evidence-only integrity rules from the Run 7 design still
hold — `LiveSource` only changes the data origin, not the model or the view.

## Conformance to ADR-Platform-000 (Security First)

- **Least privilege** — watch is permitted only on an enumerated collection
  allowlist with bounded params; Secrets/ConfigMaps excluded; list-only Events.
- **Fail-closed** — 401/403 degrade to explicit Unauthorized/Restricted states,
  never to a healthy-looking view; overflow degrades to `Partial`.
- **No unqualified autonomy** — no mutations, no pre-flight writes (no SSRR),
  no live-traffic inference.
- **Discover, don't invent** — the model and view are reused unchanged; the policy
  extension is the minimum that makes bounded watches work.

Recommendation (D5): keep ADR-002 **ok-fleet-local** (the policy lives in
ok-fleet's RoundTripper) and *reference* ADR-Platform-000 rather than duplicate a
platform ADR, with this conformance mapping as the cross-review hook.

## Consequences

- **+** Live topology on real fleets, same view, same integrity rules already
  qualified against fixtures.
- **+** The watch boundary is explicit, enumerated, tested and fail-closed — a far
  smaller blast radius than a blanket watch allowance; Events stays bounded.
- **−** New long-lived connections and per-cluster caches: more moving parts,
  memory and reconnect logic to bound and test.
- **−** The policy surface grows; it must be reviewed carefully (this ADR) and
  covered by new policy + reconnect tests before any live run.

## Alternatives considered

- **Bounded polling only** (reuse `app.Monitor`): rejected — higher latency; misses
  the transient states the topology exists to show (endpoint flips, terminations,
  reschedules); heavier API load at useful refresh rates.
- **Events via watch** (not bounded list): rejected — cluster-wide Events watch is a
  firehose; bounded list bounds the cost.
- **Shared informer factory across clusters**: rejected — couples failure domains.
- **Broad `watch` allowance**: rejected — violates least privilege.
- **SSRR/SSAR RBAC pre-flight**: rejected for now — it is a POST and would breach
  strict GET-only; fail-closed 403 handling is preferred. (Flagged for GPT: is a
  single, narrowly-scoped SSRR exception worth the UX of upfront facet labelling?)
- **Metadata-only informers**: rejected for Pods — topology needs `status`.

## Gate (no autonomy here)

No `LiveSource` code, no cluster I/O and no policy change merges until: this ADR is
Accepted via three-way review; a **separate owner GO** for live cluster access; and
read-only credentials are provisioned per test cluster (proposed `ok-ai`, `ok-iot`,
per OK-259's MVP test environments).

## Testing (before any live run; all offline)

- **Policy enumeration** — allowed/denied watch shapes (route × params), mirroring
  the existing policy tests; asserts Events watch is denied while bounded Events
  list is allowed.
- **Watch stream (fake apiserver / httptest)** — 410→relist-with-Replace (ghost
  removal), bookmark resume, normal-close resume, 401→re-auth, 429→backoff with
  `Retry-After`, capped jittered backoff.
- **Ceilings** — overflow → `Partial`, no unbounded growth; `TransformFunc` drops
  `managedFields`.
- **Lifecycle** — `Stop()` idempotent, goroutine count returns to baseline (no
  leaks); per-cluster teardown on fleet change; client rebuild on revision change.

## Three-way review

Submitted for the standard OpenKubes three-way review. "AI may argue; only humans
merge."

Roles:
- **Claude** — internal consistency / contracts / correctness (this pass; see
  `03-ADR-002-INTERNAL-REVIEW.md`).
- **GPT** — governance language, least-privilege framing, fail-closed wording,
  conformance to ADR-Platform-000.
- **Arash** — context, test clusters, GO/NO-GO.

Decision points (confirmed decision-by-decision), with Claude's recommended
position:

1. **D1 — Watch allowlist + bounded params.** Recommend the §1 enumerated
   allowlist; **Events as bounded list, not watch**; watch RV from LIST metadata;
   `TransformFunc` strip. *Open for GPT:* is the Events asymmetry acceptable.
2. **D2 — RBAC.** Recommend the read-only ClusterRole above, `events.k8s.io/v1`
   list-only, **no SSRR pre-flight** (keep GET-only), fail-closed 403/401.
3. **D3 — Reconnect.** Recommend relist-with-Replace, bookmark resume, honor 429
   `Retry-After`, capped jittered backoff; stale-marking tied to `Freshness`.
4. **D4 — Isolation + ceilings.** Recommend per-cluster + global object caps →
   `Partial` on overflow, independent client/informer/workqueue per cluster,
   per-cluster panic recovery, `FleetLimit × 6` watch budget.
5. **D5 — ADR placement.** Recommend ok-fleet-local ADR referencing
   ADR-Platform-000 (conformance mapping above), not a duplicated platform ADR.

Review log (to be completed before Accept):

| Reviewer | Date | Verdict | Notes |
| --- | --- | --- | --- |
| Claude | 2026-12-18 | Proceed to GPT review | Design sound and implementable; refinements folded in; see 03-ADR-002-INTERNAL-REVIEW |
| GPT | | | |
| Arash | | | |

Exit criteria: all five decision points confirmed, the review log complete, and a
separate owner GO for live cluster access. Only then does Status move to Accepted,
and implementation — guarded by the §1 policy tests and the watch-stream fixture
test — may begin.

## Open questions for review

1. `client-go` reflector/informer vs. a minimal hand-rolled bounded watch loop.
   (Claude leans: reflector/informer with bounded config + `TransformFunc`; it gives
   relist-Replace, bookmark handling and backoff for free.)
2. Metrics API: keep the current list-only poll, or fold into the same cadence?
3. EndpointSlice vs. legacy Endpoints on older clusters — require
   `discovery.k8s.io/v1`, or fall back and mark the facet degraded?
4. Per-cluster object ceilings and default selectors / namespace scoping for large
   fleets — exact defaults.
5. Should the topology watch cache also feed the health `Monitor` to avoid duplicate
   reads, or stay separate for isolation? (Claude leans: separate for isolation in
   Run 7B; revisit later.)
