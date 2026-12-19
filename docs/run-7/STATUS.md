# Run 7 — status

## Final (2026-12-19) — accepted, frozen, prepared for release

- **Owner acceptance approved at `9f2bd16`**; final naming refinement `5069750`
  (`:topology` Live Topology, `:demo` Topology Demo) is the frozen application
  commit. Release application baseline `77f067aa` (`run-7/app-ok2-baseline`).
- Gate B closed: temporary RBAC and credentials removed, tokens rejected,
  workloads unchanged. Result and limitations: `06-GATE-B-RESULT.md`.
- **First public release: v1.0.0** (v1.1.0 = Run 8, multi-Pod live logs).
- Release notes: `07-RELEASE-NOTES.md`. Release engineering:
  `../release/RUN-7-RELEASE-READINESS.md`.
- No merge, signing, publication or visibility change without owner authorization.

---

Branch `run-7/live-topology` (worktree off Run 6 baseline `b1b43bb`). Run 6 frozen
and untouched. **CI qualification green** on every push: "OK Fleet fixture
verification" runs `scripts/verify.sh` (gofmt, `go mod verify`, `go vet`,
`go test -race ./...`, build) on ubuntu-24.04 + macos-15 under the pinned go1.27.5.

## Run 7A — FROZEN

Run 7A (fixtures + topology view) is **frozen at commit `1f8928f`** after
conditional visual acceptance and the final renderer fixes (meter wrapping,
blue-green connector alignment to the active revision, timeline column spacing).
No further cosmetic iteration unless a functional issue emerges.

Retained evidence (GitHub Actions, go1.27.5):
- Fixture verification (gofmt, `go mod verify`, `go vet`, `go test -race ./...`,
  build) green on ubuntu-24.04 + macos-15 — run `50382408327`.
- Preview binary `ok2-preview` (darwin/arm64, unsigned) — run `50382408282`,
  SHA256 `2bd26df0165464ab95c4a9a6df26de315835a5dbb830acd41f08f27b00911fdc`.
- Node-drain frames covered by `TestNodeDrainThreeFrames` (running / draining /
  settled; terminating pods, distinct replacement UIDs, visible pending pod,
  empty source once settled).

## Done (implemented and CI-qualified)
- **UX prototypes** — interactive terminal mockups for all six screens, with a
  monochrome toggle and integrity callouts (Claude artifact; link in chat).
- **Design (ADR-first)** — `00-LIVE-TOPOLOGY-DESIGN.md`: scope, integrity
  guarantees, reuse map, observation model, `Source` contract, security posture,
  fixture catalog, acceptance matrix, open questions.
- **Observation model + fixtures** — `internal/topology/{model,source,fixtures}.go`:
  read-only data model, `Source` interface, deterministic `FixtureSource`, six
  scenarios mapped 1:1 to the acceptance matrix. Tests assert the integrity
  guarantees (no conflation, observed endpoint switch, surge-counted-once,
  distinct replacement UIDs on drain, explicit unavailability).
- **Renderers** — `internal/topology/render.go`: fleet topology, event timeline
  and rollout (revision ladder + observed Service endpoint switch, active/previous
  backend, "traffic share not inferred"). Monochrome-safe by construction;
  property tests.
- **Rich renderer** — `internal/tui/topology_render.go`: bordered, adaptive-width
  node/revision cards, side-by-side cluster columns, colour tiles with a mono
  toggle (`c`), light/dark, inline CPU/MEM %, blue-green connector aligned to the
  active revision, animated node-drain with persistent source/destination cards,
  and dedicated restricted/disconnected error cards. Narrow terminals fall back
  to the plain monochrome-safe renderer.
- **TUI screen** — `internal/tui/topology.go` (+ minimal wiring): `:topology`
  command, animated playback, scenario switching, scroll/exit; driven by the
  read-only `Source`. TUI tests cover enter/switch/advance/exit and the palette.
- **CI loop** — `wp01.yml` extended to `run-7/**`; qualification runs on GitHub
  Actions under go1.27.5 (this is the build/qualify path, since the dev sandbox
  cannot provision go≥1.26).
- **Personal-acceptance guide** — `01-PERSONAL-ACCEPTANCE.md`.

## Reached: Run 7 personal acceptance gate
Build `ok2`, run `:topology`, step the six scenarios against the matrix in
`01-PERSONAL-ACCEPTANCE.md`. Per owner directive, autonomous work stops here.

## Run 7B — Gate A (offline implementation) COMPLETE

ADR-002 Accepted (three-way review complete). Gate A (offline implementation)
GO given and complete; Gate B (read-only live qualification) GO given — launch
wiring landed, qualified offline, live run executed by the owner (see below).
All dev-environment work is offline and read-only; no cluster I/O from CI.
CI-qualified on each push.

Architecture note: the kube layer is already a hand-rolled, byte-capped,
policy-guarded GET client (no clientset/informer/reflector), so the LiveSource
is a hand-driven bounded list+watch loop — WatchList (`sendInitialEvents`) is
never engaged and is additionally denied at the policy layer. This is consistent
with ADR-002 G3 and the byte-limit-before-decode requirement.

Done (CI-qualified):
- **Step 1-2** — compatibility spike + fail-closed watch policy extension
  (`internal/kube/watch_policy.go`, `watch.go`, `watch_test.go`): bounded
  LIST/WATCH on the exact collection allowlist, Events list-only, WatchList and
  Events-watch denied; byte caps (LIST page, watch connection, per-object);
  fake-apiserver tests (pagination/first-page RV, bookmark RV, 410→Expired,
  oversized drop).
- **Step 3 (core)** — `internal/topology/live.go`, `live_map.go`: per-cluster
  bounded list→watch→relist-**Replace** engine over the WatchClient; reconnect
  states (403→Restricted, 401/offline→Disconnected, else Reconnecting), capped
  jittered backoff, per-resource panic isolation, object budgets →
  `SyncPartial`, deterministic no-leak `Stop`; nodes+pods decode/compose to a
  `ClusterView` (metrics Absent offline); additive `SyncState` on ClusterView.

- **Step 3 (full)** — `live_map.go`: deployments/replicasets/services/
  endpointslices mapping — workload revision ladder + observed active-backend
  correlation (ready endpoint → pod → revision, `""` when mixed/unknown); **G6
  conclusion-suppression** (`derive` gate) when services/endpointslices/pods are
  unsynced, restricted or budget-truncated; observed PrevRev switch tracked.
- **Step 4** — `internal/tui`: source-agnostic topology screen with a live mode
  (green **LIVE** banner vs FIXTURE PLAYBACK, per-cluster sync badges); live
  render path exercised offline.
- **Step 5** — full sweep green on every push (gofmt, `go mod verify`, `go vet`,
  `go test -race ./...`, build) on ubuntu-24.04 + macos-15 under go1.27.5.
- **Step 6** — Gate-A `ok2-preview` (darwin/arm64, unsigned) from `dd37165`,
  SHA256 `4d84711bed0cda79eae80ae3c0537947d06037be7df314d5afac0cd2663c77f1`.

## Run 7B — Gate B (read-only live qualification) IN PROGRESS

Owner GO received for controlled read-only live qualification on `ok-ai`, then
`ok-ai`+`ok-iot`. Launch wiring landed and CI-qualified **offline** (no cluster
I/O from the dev environment); the live qualification run is executed by the
owner with the preview binary.

- **Launch wiring** — `:topology-live` builds a bounded read-only `LiveSource`
  from the clusters connected (monitored) in the fleet: `Session.Material()`
  rebuilds existing read-only material via the unchanged ADR-001 path (no
  exec-auth expansion); `Monitor.Monitored()` enumerates them. No cluster →
  connect-first notice, contacts nothing. Connect `ok-ai`, then also `ok-iot`,
  for simultaneous multi-cluster topology.
- **Utilization** — a list-only `metrics.k8s.io/nodes` poll (no watch; byte caps
  before decode) feeds node CPU/MEM meters; `allocatable` from the Node object.
  Fresh only with both allocatable and an observed sample — never implied from
  capacity. Absent when metrics-server/RBAC absent. Watcher policy allows
  metrics-nodes LIST only; node-metrics WATCH and pod-metrics denied.
- **RBAC** — dedicated read-only `ServiceAccount`/`ClusterRole`/binding in
  [`ok-fleet-topology-readonly-rbac.yaml`](ok-fleet-topology-readonly-rbac.yaml);
  **owner reviews and applies** before any live run (ok2 does not apply RBAC).
- **Qualified at** commit `b16f5ca` (verify green ubuntu+macos). **Gate-B
  preview** `ok2-preview` (darwin/arm64, unsigned): SHA256
  `993004b2ac30cdfd762a5b120cf0e989cb6b3f342eae388270ca83ac36aec321`.
- Run steps + acceptance checklist (topology, utilization, revisions, endpoint
  correlation, reconnect, clean shutdown, zero-mutation audit) in
  [`04-GATE-B-LIVE-ACCEPTANCE-PLAN.md`](04-GATE-B-LIVE-ACCEPTANCE-PLAN.md).

No workload mutations, no disruptive scenarios, no merge, signing or publication.

Not started (owner-gated / later): Argo Rollouts adapter (follow-up ticket);
folding `:topology`/`:topology-live` into the product README; Jira story under
OK-259.

## Gates respected
No merge to main, no signing, no publication, no live cluster access. Branch
pushed for review only. Run 6 release/packaging/signing/`go.mod` verifiably
untouched.
