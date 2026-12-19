# Run 9 — status

| Item | State |
|---|---|
| Scope | OK Fleet v1.1.0: NVIDIA GPU and HAMi visibility (`:gpus`, `:gpu-topology`, GPU details), read-only |
| Branch | `run-9/gpu-visibility` from `5544d2f` (Run 8 frozen `d0620a0` + docs) |
| Accepted implementation | **frozen at `667e5ec`** (owner acceptance of implementation and independent review); only docs follow |
| Preview | `~/bin/ok2-preview` = `667e5ec`, SHA-256 `cef83b74d27c8388b429d0d7a3b1ad3255ed0b370ecbc9184d09ecc5fb673d1c` (CI preview run 50535359635, byte-identical local rebuild) |
| DCGM | canary on ok-gpu failed (NVIDIA kernel module / NVML version mismatch), fully rolled back by Codex, Ollama healthy; GPU host maintenance being prepared |
| Offline qualification | automated fixtures for DCGM, HAMi, MIG, time-slicing, passthrough, trust and unavailable metrics; Ubuntu/macOS CI |
| Live acceptance | **pending owner approval** (RBAC manifest `ok-fleet-gpu-readonly-rbac.yaml`); live DCGM acceptance waits for an approved ok-gpu maintenance window (DCGM deployment coordinated by the owner with Codex). **Live GPU metrics (DCGM utilization, VRAM, temperature, power) are unqualified** until separately confirmed. |
| Frozen | v1.0.0 (`77f067a`), v1.0.1 (`8c7b300`, PR #9, `release/v1.0.1`) |
| Not done (owner-gated) | live acceptance, RBAC provisioning, merge, signing, publication |
| Roadmap | Run 10: AI-assisted infrastructure diagnostics; multi-Pod logs deferred |
