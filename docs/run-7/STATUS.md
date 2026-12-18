# Run 7 — status (autonomous increment)

Branch `run-7/live-topology` (worktree off Run 6 baseline `b1b43bb`). Run 6 frozen and untouched.

## Done
- **UX prototypes** — interactive terminal mockups for all six screens (fleet topology, cluster
  drill-in, blue-green, rolling update, node drain, event timeline), with a monochrome toggle and
  integrity callouts. Delivered as a Claude artifact for review (link in chat).
- **Design (ADR-first)** — `docs/run-7/00-LIVE-TOPOLOGY-DESIGN.md`: scope, integrity guarantees,
  reuse map, observation model, `Source` contract, security posture (no read-policy change this
  run), fixture catalog, acceptance matrix, open questions for three-way review.
- **Observation model + fixtures** — `internal/topology/`:
  - `model.go` — read-only data model (no client-go / Bubble Tea leakage).
  - `source.go` — `Source` interface + deterministic `FixtureSource` (no I/O).
  - `fixtures.go` — six scenarios mapped 1:1 to the acceptance matrix.
  - `fixtures_test.go` — asserts no conflation, observed endpoint switch, surge counted once,
    distinct replacement UIDs on drain, explicit stale/restricted/disconnected.
  - gofmt-clean; **not yet compiled/tested here** (see below).

## Blocked (owner-side)
- This sandbox cannot provision Go ≥ 1.26 (`charm.land/bubbletea/v2` needs it; `go.mod` pins
  1.27.5), because the toolchain host is blocked by egress policy. So `go build` / `go test`
  qualification must run on the go1.27.5 builder:
  ```sh
  git switch run-7/live-topology
  go build ./...
  go test ./internal/topology/...
  ```

## Next (not started)
- Pure line renderer `Render(Snapshot, viewport, mono) []string` + golden tests against fixtures.
- Bubble Tea topology view wired into `internal/tui` (palette, focus, `:topology` command) and a
  footer/keymap entry.
- `LiveSource` (bounded client-go list+watch) — **design only**; requires a read-policy extension
  under ADR-Platform-000 and separate owner approval before any cluster I/O.

## Gates respected
No merge, no push, no signing, no publication, no live cluster access. Jira not modified
(can file the Run 7 story + subtasks under OK-259 on request).
