# Run 7B — Gate B read-only live acceptance plan (ok-ai, ok-iot)

**Status:** owner GO for Gate B received (controlled read-only live
qualification). The launch wiring is landed and CI-qualified offline; execution
on live clusters is yours to run with the preview binary. RBAC provisioning is
**explicitly owner-reviewed and applied by you** before any live run (see the
manifest `ok-fleet-topology-readonly-rbac.yaml`). No workload mutations, no merge,
signing or publication.

## Preconditions

- Gate A green on `run-7/live-topology` (fixture-verification: gofmt, `go mod
  verify`, `go vet`, `go test -race ./...`, build on ubuntu-24.04 + macos-15,
  go1.27.5).
- ADR-002 Accepted; all reconciled decisions preserved (bounded list+watch,
  Events list-only, WatchList denied, relist-Replace, enforceable budgets,
  fail-closed RBAC, no exec-auth expansion, byte caps before decode).
- A separate owner approval for live access (Gate B).

## Step 1 — the Gate B wiring (landed, CI-qualified offline)

`:topology-live` now launches a bounded read-only `LiveSource` over the clusters
you have **connected (monitored)** in the fleet view:

- `Session.Material()` rebuilds each connected cluster's **existing read-only
  material** through the unchanged ADR-001 auth path (no new credential handling,
  no exec-auth expansion); `Monitor.Monitored()` enumerates them;
  `launchLiveTopology` builds a `topology.Target` each and starts the source.
- With **no** cluster connected, the screen shows a connect-first notice and
  contacts nothing.
- Connect **ok-ai** → `:topology-live` shows one cluster live. Connect **ok-iot**
  as well and reopen → both render simultaneously (multi-cluster topology).

This is additive and offline-testable (fake-client tests, no cluster I/O); it is
**not** part of the frozen Gate A baseline conceptually, but is on the same
`run-7/live-topology` branch and CI-qualified.

## Step 2 — review and provision read-only credentials (per test cluster)

**Review `docs/run-7/ok-fleet-topology-readonly-rbac.yaml` first**, then apply it
yourself — ok2 does not apply RBAC. Start with **ok-ai**, then **ok-iot**:

```sh
kubectl --context ok-ai apply -f docs/run-7/ok-fleet-topology-readonly-rbac.yaml
# mint a short-lived read-only token and build a kubeconfig context
kubectl --context ok-ai create token ok-fleet-topology -n kube-system --duration=2h
```

The ClusterRole grants, and only grants: `get,list,watch` on nodes, pods,
services, deployments, replicasets, endpointslices; `get,list` on
`events.k8s.io/v1` events; `get,list` on `metrics.k8s.io` nodes (utilization,
list-only — drop that rule to run without live CPU/memory). **No secrets, no
configmaps, no write verbs.** Add each cluster as a read-only kubeconfig context
(never the admin context, no change to the global current-context).

## Step 3 — run (ok-ai first, then add ok-iot)

Install the preview (SHA below) and point it at the read-only context(s):

```sh
ok2-preview --config fleet.yaml     # fleet lists the read-only ok-ai (then +ok-iot) contexts
# in ok2: connect ok-ai in the fleet, then  :  → "topology-live"  → Enter
```

Single cluster: connect **ok-ai**, open `:topology-live`. Multi-cluster: connect
**ok-iot** as well, reopen `:topology-live` → both clusters render side by side.
`q`/`Esc` closes all watches.

## Step 4 — acceptance checklist

Verify with the clusters' **API-server audit logs** alongside the UI.

- [ ] **Read envelope** — audit shows only GET `list`/`watch` on the allowlisted
      collections and `list` on events; **no writes, no secrets, no watch outside
      the allowlist**, no `sendInitialEvents`/`resourceVersionMatch`.
- [ ] **Topology** — nodes, pods and workloads render per cluster; `ok-ai` and
      `ok-iot` are independent; duplicate names across clusters are not conflated.
- [ ] **Utilization** — node CPU/memory meters show observed usage when
      metrics.k8s.io is present; with the metrics rule omitted (or no
      metrics-server) meters read `n/a` and nothing else regresses. Usage is
      never implied from capacity alone.
- [ ] **Revisions** — a Deployment's revision ladder renders (active vs
      superseded); a rolling update shows the new revision scaling up.
- [ ] **Sync states** — a cluster shows `syncing` until caught up, then `live`;
      the badge is `live` (no `sim·`).
- [ ] **Integrity (G6)** — the blue-green active backend appears only when the
      Service, EndpointSlice and Pod facets are synced and unrestricted; a
      restricted or syncing facet shows no confident conclusion.
- [ ] **RBAC fail-closed** — revoke one resource (e.g. endpointslices) → that
      facet shows `restricted` with the verbatim reason; the cluster is never
      shown healthy on partial data.
- [ ] **Reconnect** — interrupt connectivity → `reconnecting`; on recovery the
      view relists (no ghost pods) and returns to `live`.
- [ ] **Bounds** — a large namespace beyond the object budget is marked
      `partial`, never presented as complete; process memory stays bounded.
- [ ] **No mutations** — audit confirms zero write verbs for the whole session.
- [ ] **Lifecycle** — `q` closes all watches cleanly (no lingering connections).

## Safeguards

Server-side RBAC is authoritative and read-only; the app-level RoundTripper
enforces GET-only + the watch allowlist (metrics.k8s.io/nodes is LIST-only) +
byte caps independently (defence in depth); credentials flow through the
unchanged ADR-001 wrappers (no exec-auth expansion); any trust-material change is
treated as `ErrChanged`, never silently accepted. **No workload mutations and no
disruptive scenarios** are run against live workloads — observation only. No
merge, signing or publication is part of this plan.

## Sign-off

On a clean checklist, Arash records live acceptance. Only then do the
owner-gated release steps (merge, signing, publication) come into scope — each a
separate decision, out of scope here.
