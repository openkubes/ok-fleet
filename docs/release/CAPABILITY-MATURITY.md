# Capability maturity — OK Fleet v1.2.0

**Qualified** means automated tests plus a read-only live acceptance on real
clusters. **Experimental** means automated tests with simulated inputs only, or a
live check too narrow to rely on. Experimental features are read-only like
everything else, but their output may be incomplete or wrong on environments we
have not seen.

| Capability | Maturity | Basis |
|---|---|---|
| Fleet configuration, context explorer, dashboard and health | Qualified | Runs 1–5 |
| Resource explorer, metrics, sorting, filters, logs, events, describe, port forward | Qualified | Run 5 |
| Live Topology (`:topology`), Topology Demo (`:demo`) | Qualified | Run 7, two live clusters ([result](../run-7/06-GATE-B-RESULT.md)) |
| KubeVirt VMs (`:vms`, `:vm-topology`), guest metrics via virt-handler | Qualified | Run 8, live KubeVirt cluster ([result](../run-8/02-LIVE-ACCEPTANCE.md)) |
| Diagnostics (`:diagnose`), local Ollama explanation, operator shell (`!`) | Qualified | Run 10, live fleet and local Ollama ([result](../run-10/02-LIVE-ACCEPTANCE.md)) |
| GPU views (`:gpus`, `:gpu-topology`): advertised resources and allocation | **Experimental** | one GPU on one cluster, reviewed in a preview; no formal live acceptance |
| GPU telemetry from NVIDIA DCGM; HAMi shares and monitor; MIG; time-slicing; GPU passthrough and mediated vGPU | **Experimental** | simulated fixtures only |
| Anthropic provider for AI explanations | **Experimental** | simulated API only; no live call |
| Cross-cluster correlation of a NotReady node with its host VM | **Experimental** | fixtures only; no live trigger |
| AI explanation quality | Model-dependent | gpt-oss:20b good, qwen3:4b weaker; citations are checked, answers are always "unverified" |
| macOS distribution | Ad-hoc signed (arm64) / unsigned (amd64); not notarized | see [Verifying releases and macOS](VERIFYING-AND-MACOS.md) |
| Linux, WSL2 | Linux qualified (DEB, RPM, archive in containers); WSL2 not exercised | release qualification |
| Native Windows | Unsupported | — |

Details of every open item: [Run 10 qualification gaps](../run-10/03-QUALIFICATION-GAPS.md).
