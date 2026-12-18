# Run 7B — Gate B handover (local macOS Terminal / Claude Code)

**Purpose:** everything needed to run the read-only Gate B live qualification of
OK Fleet live topology against `ok-ai` then `ok-iot`, from a local macOS Terminal
where `kubectl`, WireGuard and cluster credentials are available. No further
implementation is expected unless live qualification reveals a defect.

## 1. Exact code

- **Repo:** `openkubes/ok-fleet` (private)
- **Branch:** `run-7/live-topology`
- **Code-qualified commit:** `b16f5ca` (CI-green: gofmt, `go mod verify`, `go vet`,
  `go test -race ./...`, build on ubuntu-24.04 + macos-15, go1.27.5)
- **Docs tip:** `6ef7318` (adds this handover; no code change)
- **Baselines frozen:** Run 6 and Run 7A (`1f8928f`) — do not touch.

## 2. Preview binary

- **Artifact:** `ok2-preview` (darwin/arm64, unsigned), preview run `50400888976`
  from `b16f5ca`.
- **SHA256:** `993004b2ac30cdfd762a5b120cf0e989cb6b3f342eae388270ca83ac36aec321`
- **Status:** already installed and checksum-verified locally. Installed as
  `ok2-preview` — it does **not** replace the production `ok2`.

## 3. Staged scripts — `~/temp/gate-b/`

| File | Purpose | Touches cluster? |
|---|---|---|
| `01-install-preview.sh` | download + SHA256 verify + install `~/bin/ok2-preview` | no (done) |
| `ok-fleet-topology-readonly-rbac.yaml` | the approved read-only RBAC | n/a (applied by 02) |
| `02-provision.sh <admin-ctx> [label] [expect-server]` | identity-verify → conflict-check → apply RBAC → mint 2h token → isolated kubeconfig → verify effective perms | **yes** |
| `03-launch.sh` | launch `ok2-preview` against only `~/temp/gate-b/gateb.kubeconfig` | yes (read-only) |
| `99-cleanup.sh <admin-ctx…>` | delete only our labelled RBAC + remove local kubeconfig/CA | yes (delete RBAC) |
| `ACCEPTANCE-CHECKLIST.md` | the interactive checklist | — |
| `README.md` | the run order | — |

`02-provision.sh` is fail-closed and, in order: (1) prints API server URL, CA
SHA-256 and server version, then requires you to type the label to confirm the
**target cluster identity** before any change; (2) **conflict pre-check** —
aborts if `serviceaccount/ok-fleet-topology`, `clusterrole/ok-fleet-topology-readonly`
or `clusterrolebinding/ok-fleet-topology` exists **without** our
`app.kubernetes.io/component: live-topology-readonly` label (never overwrites
unrelated RBAC); (3) applies RBAC; (4) mints a **2h** read-only token and writes
`~/temp/gate-b/gateb.kubeconfig` (chmod 600, real cluster CA so TLS verification
stays on, **no** admin creds); (5) verifies effective permissions as the
read-only identity — get/list/watch allowed; `secrets`, create/delete/patch/update,
`pods/exec`, `pods/portforward`, `pods/eviction` all denied (aborts otherwise).

## 4. Run order

```sh
cd ~/temp/gate-b
kubectl config get-contexts                            # find ok-ai / ok-iot admin context names
./02-provision.sh <ok-ai-admin-context>  ok-ai         # confirm identity → apply → token → verify
./03-launch.sh                                          # connect ok-ai, then  :topology-live
# multi-cluster:
./02-provision.sh <ok-iot-admin-context> ok-iot
./03-launch.sh                                          # connect ok-iot too, reopen :topology-live
# cleanup when done:
./99-cleanup.sh <ok-ai-admin-context> <ok-iot-admin-context>
```

TUI keys: connect a cluster in the fleet · `:` palette · `topology-live` · `c`
mono toggle · arrows scroll · `q`/`Esc` exit.

## 5. Approved RBAC scope (read-only)

`ClusterRole ok-fleet-topology-readonly`:

- core `nodes, pods, services` — get, list, watch
- apps `deployments, replicasets` — get, list, watch
- discovery.k8s.io `endpointslices` — get, list, watch
- events.k8s.io `events` — get, list
- metrics.k8s.io `nodes` — get, list (utilization; omit rule to skip live CPU/mem)

No secrets, no configmaps, no write verbs, no exec, no port-forward, no watch
outside this list. Bound to a dedicated `ServiceAccount ok-fleet-topology` in
`kube-system`.

## 6. Safety boundaries

- Read-only end to end: server-side RBAC is authoritative; the app-level
  RoundTripper independently enforces **GET-only + watch allowlist + byte caps**
  (defence in depth). `metrics.k8s.io/nodes` is LIST-only; WatchList
  (`sendInitialEvents`/`resourceVersionMatch`) is denied; Events are LIST-only.
- Credentials flow through the unchanged ADR-001 path — **no exec-auth expansion**.
- Budget-truncated caches are marked `partial`, never presented as complete; the
  active-backend conclusion is G6-suppressed on partial/restricted/unsynced facets.
- **No workload mutations, no disruptive scenarios** on live workloads.
- **No production-binary replacement, no merge, no signing, no publication.**
  Run 6 and Run 7A (`1f8928f`) stay frozen.

## 7. Acceptance checklist (run with API-server audit logs open)

- [ ] **Read envelope** — audit shows only GET list/watch on the allowlisted
      collections, list on events and metrics nodes; no writes, no secrets, no
      `sendInitialEvents`/`resourceVersionMatch`, no watch outside the allowlist.
- [ ] **Topology** — nodes, pods, workloads render for ok-ai.
- [ ] **Utilization** — node CPU/MEM meters show observed usage (metrics-server
      present) or `n/a` (metrics rule omitted); nothing else regresses.
- [ ] **Revisions** — a Deployment's revision ladder renders (active vs superseded).
- [ ] **Endpoint correlation (G6)** — active backend appears only when Service +
      EndpointSlice + Pod facets are synced and unrestricted.
- [ ] **Multi-cluster** — ok-ai + ok-iot render together; same-name objects across
      clusters are not conflated.
- [ ] **Reconnect** — interrupt connectivity → `reconnecting`; on recovery it
      relists (no ghost pods) and returns to `live`.
- [ ] **RBAC fail-closed** — (optional) drop one rule, reapply → that facet shows
      `restricted` with the verbatim reason; never shown healthy on partial data.
- [ ] **No mutations** — audit confirms zero write verbs for the whole session.
- [ ] **Clean shutdown** — `q` closes all watches; no lingering connections.

## 8. Cleanup

```sh
./99-cleanup.sh <ok-ai-admin-context> <ok-iot-admin-context>
```
Deletes only our labelled RBAC on each cluster and removes
`~/temp/gate-b/gateb.kubeconfig` and CA temp files. The 2h tokens also expire on
their own.

## 9. If live qualification reveals a defect

Reproduce, then fix on `run-7/live-topology` with the same CI loop (push → verify
green on ubuntu + macos), keep the Run 7A baseline frozen, and cut a fresh
checksum-verified `ok2-preview`. Record it here. No merge, signing or publication
without a separate owner GO. On a clean checklist instead, record Gate B
sign-off; the Run 7 story under OK-259 can then be filed.
