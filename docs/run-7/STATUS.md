# Run 7 — status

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

## Run 7B — Gate A (offline implementation) IN PROGRESS

ADR-002 Accepted (three-way review complete). Gate A (offline implementation)
GO given; Gate B (live cluster access) still pending a separate owner approval.
All work offline and read-only; no cluster I/O. CI-qualified on each push.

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

Remaining in Gate A:
- Step 3 (full) — deployments/replicasets/services/endpointslices mapping
  (workload revisions + observed active-backend correlation) with G6
  conclusion-suppression on partial/restricted/unsynced facets.
- Step 4 — wire LiveSource into the topology TUI as a selectable Source.
- Step 5 — full security/functional/regression/budget/reconnect/lifecycle sweep.
- Step 6 — fresh macOS arm64 ok2-preview with checksum + provenance.
- Then stop at Gate B with evidence + a read-only live acceptance plan for
  `ok-ai` and `ok-iot`.
- Optional Argo Rollouts / rollout-CRD adapter (follow-up ticket per KISS).
- Folding `:topology` into the product README.
- Jira: not modified — can file the Run 7 story + subtasks under OK-259 on request.

## Gates respected
No merge to main, no signing, no publication, no live cluster access. Branch
pushed for review only. Run 6 release/packaging/signing/`go.mod` verifiably
untouched.
