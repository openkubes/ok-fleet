# Run 10 — remaining qualification gaps (2026-12-19)

| Area | State | Why / what closes it |
|---|---|---|
| Anthropic provider (live) | **not live-qualified** | Owner: no Anthropic live calls in this run. Qualified offline against a fake HTTPS server (request shape, adaptive thinking, effort, no fallback, refusal, HTTP errors, key never shown). Closes with an owner-approved live call using an owner-provided key. |
| DCGM physical GPU telemetry (live) | **not live-qualified** | DCGM canary failed on ok-gpu (driver/NVML mismatch) and was rolled back; deferred to OpenKubes v1.2.0 GA or an approved maintenance window. Fixtures only. |
| HAMi register, shares, monitor (live) | **not live-qualified** | HAMi is not installed. Fixtures only. |
| MIG, time-slicing, GPU passthrough/mdev (live) | **not live-qualified** | Not configured on ok-infra. Fixtures only. |
| Cross-cluster node-not-ready ↔ host VM (live) | **not live-triggered** | No tenant node was NotReady; correlation qualified by fixtures (unique and ambiguous). The live fleet did show the same machine from both sides (ok-ai node and its VM). |
| AI answer quality | **model-dependent** | Live: gpt-oss:20b good; qwen3:4b weaker and invented a citation (flagged). No automatic quality gate beyond citation checks. |
| v1.2.0 release qualification | **pending** | Pre-release vulnerability scans 13/13 clean and SBOMs generated (evidence); the formal qualify.sh run needs a v1.2.0 release baseline and pins, after v1.0.0 and v1.0.1. |
| In-TUI AI configuration | assessed, not implemented | See `01-DIAGNOSTICS.md`. |
| Native Windows | not supported | WSL2 uses the Linux build (not exercised). |
