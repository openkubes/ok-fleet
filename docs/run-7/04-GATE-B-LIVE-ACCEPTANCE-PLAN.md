# Run 7B — Gate B read-only live acceptance plan (ok-ai, ok-iot)

**Status:** proposed, **owner-gated**. Gate A (offline implementation) is complete
and CI-qualified; this plan is executed **only after a separate explicit owner GO
for live cluster access** (Gate B). Until then `ok2` contacts no cluster via
topology — the `:topology-live` command is gated and shows a notice.

## Preconditions

- Gate A green on `run-7/live-topology` (fixture-verification: gofmt, `go mod
  verify`, `go vet`, `go test -race ./...`, build on ubuntu-24.04 + macos-15,
  go1.27.5).
- ADR-002 Accepted; all reconciled decisions preserved (bounded list+watch,
  Events list-only, WatchList denied, relist-Replace, enforceable budgets,
  fail-closed RBAC, no exec-auth expansion, byte caps before decode).
- A separate owner approval for live access (Gate B).

## Step 1 — the Gate B wiring (small, owner-approved change)

Gate A deliberately leaves the live path unreachable. Gate B adds, as its own
reviewed change:

1. Ungate `:topology-live` (remove the Gate-B notice).
2. Build a `topology.Target` per selected fleet context from the existing
   catalog (`catalog.OpenMaterial`, read-only credentials) and pass it to
   `topology.NewLiveSource`. No new credential handling — reuse the ADR-001 auth
   wrappers unchanged.

This change is additive and offline-testable; it is **not** part of Gate A.

## Step 2 — provision read-only credentials (per test cluster)

On **ok-ai** and **ok-iot**, create a dedicated, least-privilege read-only
identity — never the admin context:

```sh
kubectl create serviceaccount ok-fleet-topology -n kube-system
kubectl apply -f ok-fleet-topology-readonly-clusterrole.yaml   # ADR-002 §2
kubectl create clusterrolebinding ok-fleet-topology \
  --clusterrole=ok-fleet-topology-readonly \
  --serviceaccount=kube-system:ok-fleet-topology
# mint a short-lived read-only token and build a kubeconfig context
kubectl create token ok-fleet-topology -n kube-system --duration=2h
```

The ClusterRole is exactly the ADR-002 §2 role: `get,list,watch` on nodes, pods,
services, deployments, replicasets, endpointslices; `get,list` on
`events.k8s.io/v1`; **no secrets, no configmaps, no write verbs**. Add the two
contexts to a kubeconfig and point `ok2` at it (no change to the global
current-context).

## Step 3 — build and run

```sh
git switch run-7/live-topology            # (+ the Gate B wiring change)
go build -trimpath -o bin/ok2 ./cmd/fleet
ok2 --config fleet.yaml                    # the two read-only contexts
# : then "topology-live", Enter
```

## Step 4 — acceptance checklist

Verify with the clusters' **API-server audit logs** alongside the UI.

- [ ] **Read envelope** — audit shows only GET `list`/`watch` on the allowlisted
      collections and `list` on events; **no writes, no secrets, no watch outside
      the allowlist**, no `sendInitialEvents`/`resourceVersionMatch`.
- [ ] **Topology** — nodes, pods and workloads render per cluster; `ok-ai` and
      `ok-iot` are independent; duplicate names across clusters are not conflated.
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
enforces GET-only + the watch allowlist + byte caps independently (defence in
depth); credentials flow through the unchanged ADR-001 wrappers (no exec-auth
expansion); any trust-material change is treated as `ErrChanged`, never silently
accepted. No merge, signing or publication is part of this plan.

## Sign-off

On a clean checklist, Arash records live acceptance. Only then do the
owner-gated release steps (merge, signing, publication) come into scope — each a
separate decision, out of scope here.
