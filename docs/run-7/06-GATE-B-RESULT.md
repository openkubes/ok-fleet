# Run 7B — Gate B result and final qualification

**Owner decision (2026-12-19): personal acceptance approved for Run 7 at commit
`9f2bd16`.** Live Topology, the responsive multi-cluster layout, the fleet sidebar,
workload visualization, navigation and Pod drill-down are accepted from a product
perspective. The final UX refinement `5069750` (explicit Live Topology / Topology
Demo naming) followed and is the frozen Run 7 application commit; it is qualified
by CI and regression tests and was not separately viewed live by the owner.

Clusters: `ok-ai` (4 nodes, Talos, no metrics-server) and `ok-iot` (4 nodes, Talos,
metrics-server). Access: a dedicated, short-lived (2 h) read-only ServiceAccount
token per cluster, provisioned and removed by labelled scripts. Evidence:
`~/Engineering-Evidence/ok-fleet/run-7b-gate-b/`.

## 1. Personally verified by the owner (live)

| Scenario | Build | Owner report |
|---|---|---|
| Live topology of ok-ai, all four nodes | `82d7fbf` | visible |
| ok-ai + ok-iot live simultaneously, eight nodes; metrics availability (ok-iot observed CPU/MEM, ok-ai `n/a`) | `82d7fbf` | confirmed |
| Responsive layout, persistent sidebar, workload names, live metrics | `931ae92` | "working nicely" |
| Viewport navigation (found the scroll defect, below) | `931ae92` → `9f2bd16` | fixed and accepted |
| Live topology and Pod drill-down | `9f2bd16` | "look good" |
| Overall personal acceptance | `9f2bd16` | **approved** |

Pod logs and Pod metrics were Forbidden under the topology-only RBAC (expected, §4);
a temporary read-only delta was applied on ok-iot only. No separate owner result for
logs/metrics was reported before the overall approval.

## 2. Automated live verification (bounded PTY runs against ok-ai/ok-iot)

- Read-only identity: get/list/watch allowed; secrets, configmaps, create/delete/
  patch/update and the `exec`, `attach`, `portforward`, `eviction`, `status`,
  `scale` and `token` subresources denied (rechecked with `--subresource`, §5).
- Both clusters auto-connect from the isolated fleet file; only the read-only
  kubeconfig directory is discovered (no shell/admin contexts).
- `:topology-live` reaches `live` for both clusters; readable workload names
  (`coredns`, `cilium`, `kube-apiserver`, `demo-healthy`) render.
- Direct `q` and `Esc`→`q` exit cleanly from live topology (after `82d7fbf`); a
  40×↓ / 40×↑ / PgDn / PgUp / End / Home sequence runs without error (`9f2bd16`).
- No mutations: Deployment/StatefulSet/DaemonSet generations identical to the
  recorded baselines on both clusters at every checkpoint and after closeout.
- Production `ok2` binary and `~/.config/ok2/config.yaml` unchanged throughout.

## 3. Simulated / test-only verification (CI, ubuntu-24.04 + macos-15)

- Membership: connecting a cluster starts its LiveSource; stopping it releases
  every watch; leaving topology or quitting releases all (real LiveSource vs TLS
  test API servers).
- Run 5 fleet navigation inside topology: Tab, arrows, Enter-to-connect, `r`, `f`.
- Responsive layout for **1, 2, 3, 4 and 10 clusters** at 40–300 columns: per-row
  counts, wrapping, fleet order, no line wider than the body. More than two live
  clusters were **not** observed live.
- Viewport navigation: arrows to the end and back restore the top; PgUp/PgDn,
  Home/End; resize; bounded Pod-list scrolling.
- Command routing: `:topology`/`:topology-live` → Live Topology, `:demo`/
  `:topology-demo` → Topology Demo; live never shows simulated data; all six demo
  scenarios and playback controls retained.
- Sanitization of cluster-sourced text; connection vs health indicators.

## 4. Expected restrictions (not defects)

- **Pod logs / Pod metrics** need `get pods/log` and `get,list metrics.k8s.io/pods`,
  which the minimal topology RBAC deliberately omits. Verified server-side as the
  sole cause (the read paths are unchanged since Run 5; the same reads succeed with
  an authorized identity). Users who want logs/metrics grant those verbs.
- **Node metrics** show `n/a` where metrics-server is absent (ok-ai).

## 5. Defects found during Gate B — all fixed and CI-qualified

| Defect | Fix |
|---|---|
| `q` on live topology panicked; LiveSource not stopped | `82d7fbf` |
| Live topology replaced the fleet UI; connection vs health indistinguishable; hash-named workloads | `c31e852` |
| Clusters stacked instead of wrapping into as many columns as fit | `931ae92` |
| Returning to the first workload hid headers; PgUp/PgDn/Home/End missing | `9f2bd16` |
| Acceptance kit: preview shared production fleet config; `can-i pods/exec` form tested the wrong thing | kit fixed (not app code) |

## 6. Untested scenarios and limitations

- **API-server audit evidence unavailable**: both clusters are Talos; audit logs
  sit on the control-plane node and no `talosctl`/talosconfig was available on the
  workstation. "No mutations" rests on server-side RBAC denial plus the
  workload-generation diff, not on audit records.
- Not exercised live: connectivity interruption / reconnect, RBAC rule-drop
  fail-closed, G6 endpoint correlation (no blue-green workload), more than two
  clusters. These are covered by unit/fixture tests only.
- The final naming refinement `5069750` was qualified by CI/tests, not viewed live.
- Preview builds were unsigned acceptance builds; Gatekeeper rejects them.

## 7. Closeout (2026-12-19)

Labelled RBAC removed on both clusters (including the ok-iot logs/metrics delta),
0 labelled objects remaining, former tokens rejected (`Unauthorized`), workload
generations unchanged versus both recorded baselines, local acceptance
configuration and credentials removed, production `ok2` unchanged.
