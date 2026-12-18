# ADR 002 — LiveSource: bounded, read-only Kubernetes watches for live topology

**Status:** Draft (proposed) · Run 7B · **owner-gated**. No implementation, no
policy change and no cluster I/O before: this ADR is Accepted via three-way
review (Arash / Claude / GPT), and a separate explicit owner GO for live cluster
access. Extends [ADR 001](../discovery/02-ADR-001-ARCHITECTURE.md) (read-only
boundary) and the Run 7 [design](00-LIVE-TOPOLOGY-DESIGN.md). Supersedes nothing.

## Context

Run 7 delivered the topology observation model, the read-only `Source` contract,
deterministic fixtures and the `:topology` view — all qualified offline. The only
missing piece to drive the view from real fleets is a live data source.

The Run 5/6 read boundary (`internal/kube/policy.go`) is deliberately strict: an
exact-route allowlist, origin pinning, GET-only, bounded pagination, and
**`watch=true` is denied**. Live topology needs streaming updates, so it needs
watches — which is a change to that boundary and therefore an ADR-level decision,
not an implementation detail. The guarantees that must survive: bounded,
read-only, agentless, standalone, multi-cluster, no mutations, no runtime
dependency, observed-evidence-only.

## Decision

Introduce `internal/topology.LiveSource`, implementing the existing read-only
`Source` interface via **per-cluster bounded client-go list+watch**, behind a
narrowly scoped extension to the read policy. `Source`/`Snapshot` and the view do
not change — only where snapshots come from.

### 1. Read-policy extension (security)

- Permit `watch=true` **only** on an explicit resource allowlist: Nodes, Pods,
  Deployments, ReplicaSets, Services, EndpointSlices, Events (metrics stays
  list-only, optional). Still GET, still origin-pinned, still no
  exec/log/portforward/status/secrets/proxy/impersonation/upgrade.
- A watch request is allowed only with bounded query params: `watch=true`,
  `resourceVersion`, `timeoutSeconds` (bounded ceiling, e.g. ≤ 600s),
  `allowWatchBookmarks=true`, and optional `labelSelector`/`fieldSelector`. Any
  other param (or watch on any other route) is denied. The initial list keeps the
  existing `limit ≤ 250` + `continue` pagination.
- The exception is route-scoped and fail-closed: `watch=true` remains denied
  everywhere except these exact collection routes. A new policy test enumerates
  the allowed and denied shapes, mirroring the existing `policy_test` /
  `client_test` enumerations. No write verbs, ever.

### 2. RBAC

- `LiveSource` requires `list` + `watch` on the allowlisted resources (`get` on
  metrics optional). Document and recommend a dedicated **read-only ClusterRole**
  (or namespaced Role) and a **separately-authorized credential per cluster** —
  never the operator's admin context.
- **Fail closed:** a 403 on any resource marks that facet/cluster
  `WatchRestricted` with the verbatim API reason; the cluster stays visible and is
  never rendered as healthy. Partial RBAC (e.g. EndpointSlices forbidden) degrades
  only that facet (blue-green endpoint evidence), not the whole cluster.
- Server-side RBAC is authoritative; no impersonation, no escalation.

### 3. Reconnect behavior

- Resume from `resourceVersion`; use watch **bookmarks** to advance RV cheaply
  without relisting.
- `410 Gone` / expired RV → full relist, then re-watch (standard reflector
  pattern).
- Backoff: exponential with jitter, capped; independent per resource and per
  cluster.
- Bounded: a ceiling on concurrent watches, the `timeoutSeconds` cap above, and a
  cap on in-flight relists.
- **Coalesce** watch events into `Snapshot`s on a tick to avoid terminal flicker
  (same contract the fixture source already honours). Surface
  `WatchReconnecting` while a stream is down, `WatchLive` when caught up.

### 4. Multi-cluster isolation

- Independent client + reflector/informer set per cluster; **no shared cache and
  no shared rate limiter** across clusters. One cluster's failure, throttling or
  RBAC gap never blocks another (mirrors the existing bounded-poll capacity model
  in `app.Monitor`).
- Per-cluster **memory ceiling** (object-count cap); beyond it, drop and mark the
  cluster `Partial` rather than growing unbounded.
- Per-cluster `context`; `Stop` cancels every watch and releases caches
  deterministically.
- Reuse `fleet.Registry` identity (`ID{Source, Context}`) and per-context
  credentials; no change to the global kubeconfig or current-context.

### 5. Guarantees carried over (unchanged)

Read-only; no mutations, no rollout triggers, no cordon/drain, no live-traffic
claims. The observed-evidence-only integrity rules from the Run 7 design still
hold — `LiveSource` only changes the data origin, not the model or the view.

## Consequences

- **+** Live topology on real fleets, with the same view and the same integrity
  rules already qualified against fixtures.
- **+** The watch boundary is explicit, enumerated, tested and fail-closed —
  a far smaller blast radius than a blanket watch allowance.
- **−** New long-lived connections and per-cluster caches: more moving parts,
  memory, and reconnect logic to get right and to bound.
- **−** The policy surface grows; it must be reviewed carefully (this ADR) and
  covered by new policy tests before any live run.

## Alternatives considered

- **Bounded polling only** (reuse `app.Monitor`): rejected — higher latency and
  it misses the transient states the topology exists to show (endpoint flips,
  terminations, reschedules), while costing more API load at useful refresh rates.
- **Shared informer factory across clusters:** rejected — couples cluster failure
  domains and breaks isolation.
- **Broad `watch` allowance:** rejected — violates least-privilege and the
  Security-First posture; the route-scoped allowlist is the minimum that works.

## Gate (no autonomy here)

No `LiveSource` code, no cluster I/O and no policy change merges until: this ADR is
Accepted via three-way review; there is a **separate owner GO** for live cluster
access; and read-only credentials are provisioned per test cluster (proposed
`ok-ai`, `ok-iot`, per OK-259's MVP test environments). Qualification before any
live run adds the new policy tests plus a watch-reconnect test against an
`httptest` fixture (410→relist, backoff, bookmark resume) — no live cluster.

## Open questions for review

1. `client-go` reflector/informer vs. a minimal hand-rolled bounded watch loop —
   reuse `tools/cache` with bounded config, or a custom loop for tighter bounds?
   (Leaning: reflector with bounded configuration.)
2. Metrics API: keep the current list-only poll, or fold it into the same cadence?
3. EndpointSlice vs. legacy Endpoints on older clusters — require
   `discovery.k8s.io/v1`, or fall back and mark the facet degraded?
4. Per-cluster object ceilings and default selectors / namespace scoping for large
   fleets.
5. Does this need a companion platform ADR under ADR-Platform-000, or is the
   ok-fleet boundary self-contained? (Leaning: reference the Security-First
   principles; keep the policy in ok-fleet.)
