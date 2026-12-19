# Run 9 — status

| Item | State |
|---|---|
| Scope | OK Fleet v1.1.0: NVIDIA GPU and HAMi visibility (`:gpus`, `:gpu-topology`, GPU details), read-only |
| Branch | `run-9/gpu-visibility` from `5544d2f` (Run 8 frozen `d0620a0` + docs) |
| Offline qualification | automated fixtures for DCGM, HAMi, MIG, time-slicing, passthrough, trust and unavailable metrics; Ubuntu/macOS CI |
| Live acceptance | **pending owner approval** (RBAC manifest `ok-fleet-gpu-readonly-rbac.yaml`); live DCGM acceptance waits for an approved ok-gpu maintenance window (DCGM deployment coordinated by the owner with Codex). **Live GPU metrics (DCGM utilization, VRAM, temperature, power) are unqualified** until separately confirmed. |
| Frozen | v1.0.0 (`77f067a`), v1.0.1 (`8c7b300`, PR #9, `release/v1.0.1`) |
| Not done (owner-gated) | live acceptance, RBAC provisioning, merge, signing, publication |
| Roadmap | Run 10: AI-assisted infrastructure diagnostics; multi-Pod logs deferred |
