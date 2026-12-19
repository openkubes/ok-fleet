# Run 8 — status

| Item | State |
|---|---|
| Scope | OK Fleet v1.0.1: KubeVirt VM visibility (`:vms`, `:vm-topology`, VM details), read-only |
| Accepted application | `d0620a0` on `run-8/kubevirt-vms` — **frozen**: owner acceptance at `e331bef` (2026-12-19) plus the owner-requested header branding "OpenKubes OK Fleet" |
| Release application baseline | `8c7b300` on `run-8/app-ok2-baseline` (d0620a0 minus release-tooling overlay paths); pre-branding candidate `2c9464e` retired, kept for audit |
| Release tooling | `d5ad537` + readiness docs on `release/v1.0.1` (pins tag v1.0.1, baseline, digests) — **merge only after v1.0.0 is signed and published** |
| Qualification | PASS — see `docs/release/RUN-8-RELEASE-READINESS.md` on `release/v1.0.1` |
| Live acceptance | PASS — `02-LIVE-ACCEPTANCE.md`; temporary RBAC removed; token-revocation evidence gap documented there |
| Integration | draft PR `run-8/kubevirt-vms` → `main` (application and docs only; no release pins) |
| v1.0.0 | frozen and unaffected; signing and publication pending as before |
| Not done (owner-gated) | merge, signing, notarization, tag, GitHub Release, Homebrew, visibility |
