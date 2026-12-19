# Run 8 — status

| Item | State |
|---|---|
| Scope | OK Fleet v1.0.1: KubeVirt VM visibility (`:vms`, `:vm-topology`, VM details), read-only |
| Accepted application | `e331bef` on `run-8/kubevirt-vms` — **frozen** (owner acceptance 2026-12-19) |
| Release application baseline | `2c9464e` on `run-8/app-ok2-baseline` (e331bef minus release-tooling overlay paths) |
| Release tooling | `fce0c92` + readiness docs on `release/v1.0.1` (pins tag v1.0.1, baseline, digests) — **merge only after v1.0.0 is signed and published** |
| Qualification | PASS — see `docs/release/RUN-8-RELEASE-READINESS.md` on `release/v1.0.1` |
| Live acceptance | PASS — `02-LIVE-ACCEPTANCE.md`; temporary RBAC removed |
| Integration | draft PR `run-8/kubevirt-vms` → `main` (application and docs only; no release pins) |
| v1.0.0 | frozen and unaffected; signing and publication pending as before |
| Not done (owner-gated) | merge, signing, notarization, tag, GitHub Release, Homebrew, visibility |
