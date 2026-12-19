# Run 10 — live acceptance (2026-12-19)

Read-only, no new RBAC, no infrastructure change, no Anthropic call. Evidence:
`~/Engineering-Evidence/ok-fleet/run-10-live/`.

## Setup (isolation enforced)

- Isolated fleet configuration in the scratch directory listing ok-infra, ok-ai,
  ok-mgmt and ok-shared with **`autoConnect: false`**; `KUBECONFIG` an empty file
  in the scratch directory. The acceptance driver refuses to start otherwise
  (verified: it rejected the owner's real configuration and a non-empty
  kubeconfig). Clusters were connected by keystrokes. ok-infra's kubeconfig also
  holds a `kind-wjax-demo` context; it appeared in the sidebar and, in the first
  pass only, was selected once (offline — not reachable).
- Real `ok2-preview` binary in a pseudo-terminal (pyte), `SHELL=/bin/sh`.
- AI: local Ollama on loopback only (`--ai-provider ollama`), `qwen3:4b`
  (lightweight) and `gpt-oss:20b`.

## Results

| Check | Result |
|---|---|
| Deterministic findings | 0 critical · 15 warning · 2 info on the live fleet: workloads unavailable and failing Pods (ok-ai, ok-mgmt), host pressure (ok-ai and ok-mgmt nodes), VM guest memory 93 % (ok-infra), `nvidia.com/gpu` fully allocated on ok-gpu (rule now `gpu-fully-allocated`), a Service without endpoints (info) |
| Coverage | ok-infra GPU utilization (DCGM) absent; `kind-wjax-demo` disconnected — listed as "not assessed, not healthy" |
| Cross-cluster view | the same machine visible from both sides: ok-ai node `ok-ai-workers-qb4gh-4hr4g` memory 96 % and its VM on ok-infra 93 % guest memory. The `node-not-ready` providerID correlation had no live trigger (no NotReady tenant node) — qualified by fixtures |
| Pseudonymization | payload contained only `cluster-N`/`node-N` references, rule meanings, values, sources, states — no names, contexts, kubeconfig paths, commands |
| Consent | `ollama ps`: the model was **not loaded** before the preview or after Esc; loaded only after Enter (both models) |
| Evidence citations | `gpt-oss:20b` cited E5/E6 only; `qwen3:4b` invented `E7` — flagged "cites evidence that does not exist" |
| Latency (Enter → answer) | `qwen3:4b` 47.1 s (cold) / 32.4 s; `gpt-oss:20b` 15.0 s |
| Quality | `gpt-oss:20b`: correct cause (memory, not CPU), useful read-only checks (Pods on the node, requests/limits, allocatable, eviction events). `qwen3:4b`: correct core reading, weak next steps, invented citation. Recommendation: `gpt-oss:20b` when available |
| Operator shell | `!` → confirmation naming the boundary → `/bin/sh` in the terminal; `OK2_OPERATOR_SHELL=1` observed in the shell; `exit` → the same Diagnostics view with "Back in OK Fleet (read-only)" |
| Owner environment | `~/.local/bin/ok2` and `~/.config/ok2/config.yaml` unchanged |

## Defects found live and fixed

- `2f5a8ba`: the AI payload carried other clusters' coverage gaps → now only the
  selected finding and its own cluster's coverage (pseudonymized either way).
- `2f5a8ba`: the finding details showed the Pod-details footer → diagnostics
  footers take precedence.
- this commit: pseudonyms written by a model with Unicode hyphens
  (`cluster‑1`) were not mapped back → the local reveal accepts them.

## Release qualification (pre-release)

Pinned linux/arm64 golang container, all four platforms built, release
`vulncheck.sh` (govulncheck v1.11.0, live database; source, package, module,
binary): **13/13 no vulnerabilities** on `20c5558` and on `2f5a8ba`. darwin/arm64
preview byte-identical across the macOS CI artifact, the Linux container build
and a local macOS rebuild. The pre-release `go.yaml.in/yaml/v4 v4.0.0-rc.2` was
replaced by the stable v4.0.0.
