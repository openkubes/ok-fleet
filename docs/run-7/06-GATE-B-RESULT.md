# Run 7B — Gate B result

**Functional pass; visual acceptance pending UX refinement.** Owner confirmed ok-ai and
ok-iot live simultaneously (8 nodes), with metrics availability represented correctly
(ok-iot observed CPU/MEM; ok-ai `n/a`, no metrics-server).

- **Defect found live:** `q` directly on `:topology-live` panicked in `Model.Close`
  (nil fixture source in live mode; LiveSource not stopped). **Fixed in `82d7fbf`** with a
  regression test against a real LiveSource; CI green on ubuntu-24.04 + macos-15. Preview
  `283ebe3a9b9762a1ff8125a268f5d41c1f463f2ed64ebfb2ec2ffefa21881950` (run 50410355818); retested
  live: direct `q` and `Esc`→`q` both exit cleanly.
- **Read-only boundary held:** dedicated 2h SA tokens; writes/secrets/exec/port-forward denied;
  workload generations unchanged on both clusters; production `ok2` and its config untouched.
- **Preview isolation:** the preview must run with its own `--config` fleet file; the default
  path is shared with production `ok2`.
- **Cleanup done:** labelled RBAC removed on both clusters, old tokens rejected, local credentials
  removed.
- **Not covered:** API-server audit-log review (no Talos access from the workstation), reconnect,
  RBAC rule-drop fail-closed, G6 endpoint correlation, revision ladder.
- **Hash origin:** pod tiles show `pod-template-hash` (ReplicaSet revision); pods without it
  (DaemonSet/StatefulSet/static) render as a bare glyph. Next: UX refinement on the same
  LiveSource, no new observation engine.

Evidence: `~/Engineering-Evidence/ok-fleet/run-7b-gate-b/`.
