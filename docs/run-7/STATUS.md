# Run 7 — status

Branch `run-7/live-topology` (worktree off Run 6 baseline `b1b43bb`). Run 6 frozen
and untouched. **CI qualification green** on every push: "OK Fleet fixture
verification" runs `scripts/verify.sh` (gofmt, `go mod verify`, `go vet`,
`go test -race ./...`, build) on ubuntu-24.04 + macos-15 under the pinned go1.27.5.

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

## Not in this run (owner-gated / later)
- `LiveSource` (bounded client-go list+watch) — **design only**; needs a
  read-policy extension under ADR-Platform-000 and separate owner approval before
  any cluster I/O. `watch=true` remains denied in the read policy.
- Optional Argo Rollouts / rollout-CRD adapter (follow-up ticket per KISS).
- Folding `:topology` into the product README.
- Jira: not modified — can file the Run 7 story + subtasks under OK-259 on request.

## Gates respected
No merge to main, no signing, no publication, no live cluster access. Branch
pushed for review only. Run 6 release/packaging/signing/`go.mod` verifiably
untouched.
