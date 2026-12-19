# OK Fleet v1.2.0 — AI-assisted infrastructure diagnostics (Run 10): proposal

Status: **proposal for owner approval**; nothing implemented. Branch
`run-10/ai-diagnostics` from `042f8c6` (Run 9 frozen at `667e5ec` + docs).
v1.0.0, v1.0.1 and Run 9 stay frozen. No infrastructure change, merge, signing or
publication.

## Discovery (read-only, 2026-12-19)

| Item | Finding | Consequence |
|---|---|---|
| Local LLM | Ollama on the workstation (`127.0.0.1:11434`), models `qwen3:4b`, `qwen2.5:1.5b-instruct`, `llama3.2`, `gpt-oss:20b` | a loopback backend works offline, nothing leaves the machine |
| In-cluster LLM | `ai-services/ollama` on ok-infra (`gpt-oss:20b`, GPU on ok-gpu), exposed by a LoadBalancer on the private network; plain HTTP, no authentication | usable only as an explicitly configured **remote** endpoint (data leaves the workstation unencrypted) |
| External LLM | no provider credentials configured | strictly opt-in |
| Cross-cluster key | every node of ok-ai, ok-mgmt, ok-shared has `spec.providerID: kubevirt://<VM name>`; the VMs run on ok-infra | a tenant node can be correlated with its VM, host and GPU, which an operator can't easily see today |
| Observations already in ok2 | nodes, Pods, workloads, events, endpoints, node and Pod metrics (Run 5–7); VMs, VMIs, guest and launcher metrics (Run 8); GPU resources, allocations, DCGM and HAMi (Run 9) — each with explicit live, stale, restricted and absent states | diagnostics need no new cluster reads |

## Principle: deterministic findings first, AI optional

1. **Correlation (no AI).** One fleet graph keyed by UIDs: cluster → node →
   Pod / VM (VMI, launcher) → GPU resource / physical GPU; plus **tenant node →
   host VM** via `providerID: kubevirt://<name>`, accepted only on a unique match in
   the fleet (ambiguous → "unresolved", never guessed).
2. **Findings (no AI).** A small rule catalogue over the snapshots. Each finding
   has a severity, a one-line statement, **evidence** (object references, observed
   values, source, freshness, observation time), a **coverage** note (what could
   not be checked and why), and **read-only next steps** (ok2 views and
   `kubectl get/describe/logs` commands to inspect, shown, never run). Examples:
   - a tenant node NotReady ← its VM is Stopped/Migrating, or its host is NotReady or under memory pressure;
   - Pods Pending/Unschedulable ← the requested GPU resource is fully allocated on every candidate node;
   - a GPU workload is not Ready while its GPU allocation holds;
   - VM guest memory > 90 % / host memory > 90 %;
   - CrashLoopBackOff or restarts with correlated Warning events;
   - a Service without ready endpoints;
   - telemetry gaps: metrics absent, stale or restricted (reported as **coverage**, never as healthy).
3. **AI (optional).** "Explain" on a finding or the fleet summary sends a
   **bounded, redacted evidence bundle** (the findings, not raw objects) to a
   configured backend. The answer is shown as **"AI interpretation — unverified"**,
   must cite evidence IDs (an answer citing unknown IDs is flagged), and is never
   executed. ok2 works fully without it.

## AI backends (all optional; none by default)

| Backend | Endpoint | Data leaves the workstation | Notes |
|---|---|---|---|
| `none` (default) | — | no | findings only |
| `ollama` | `http://127.0.0.1:11434` by default | no (loopback) | `POST /api/chat`; model configurable |
| `ollama` remote | user URL, e.g. the in-cluster service | **yes** | requires `allowRemote: true`; `http` additionally `allowInsecure: true` |
| `anthropic` | `https://api.anthropic.com/v1/messages` | **yes** | key from an environment variable named in the config (never stored by ok2); default model `claude-opus-5-5`, adaptive thinking, effort set explicitly (`medium`), streaming, refusal stop reason handled; server-side refusal fallbacks enabled by default (`fallbacks: "default"` with beta `server-side-fallback-2026-07-01`) unless declined |

An OpenAI-compatible backend is out of scope (KISS); it can be added later.
Ollama's `/api/chat` and the Anthropic Messages API are the only two egress
shapes.

## Security and data-sharing controls

- **Cluster side unchanged:** the GET-only request policy, credentials (ADR-001),
  TLS and the watch allowlist are untouched; diagnostics read only existing
  snapshots. No new RBAC. No exec, no writes, no auto-remediation.
- **Separate, explicit egress client:** one HTTP client per backend, POST only to
  the one configured endpoint path, TLS required except loopback (or explicit
  `allowInsecure`), no redirects, no proxy environment variables, bounded request
  and response size, timeout.
- **Consent per send:** before the first send in a session — and whenever the
  share level or endpoint changes — ok2 shows the exact payload (`p` to preview),
  the destination and whether it is remote; nothing is sent without Enter.
- **Share levels** (config, default `findings`):
  - `findings`: severities, statements, kinds, states, numbers; **names
    pseudonymized** (cluster-1, node-3, pod-7; mapping kept locally to re-label the
    answer);
  - `names`: real object names;
  - `events`: also Warning event reasons and messages (truncated).
- **Never sent:** kubeconfigs, tokens, certificates, server URLs, IP addresses,
  Secrets/ConfigMaps (never read anyway), environment variables, annotations,
  labels (except an allowlist), log lines.
- **Credentials:** API keys only via an environment variable; never written to
  config, logs, the screen or the evidence bundle.
- **Audit trail:** an optional local log of what was sent where (hash plus size by
  default, full payload only when enabled), never the response key.

## Missing telemetry

Every rule declares its inputs. When an input is absent, stale, restricted or the
cluster is disconnected, the finding is suppressed and listed under **coverage**
("cannot assess GPU utilization on ok-infra: DCGM absent"). The AI bundle carries
coverage explicitly, so a model is never told "healthy" when ok2 could not see.

## UI

- `:diagnose` — fleet findings by severity (cluster, subject, statement,
  evidence count, age), filter, sort, Enter for evidence, next steps and
  coverage; `a` asks the AI to explain (only when configured); `v` toggles to a
  **correlation view** of the selected subject (tenant node ↔ VM ↔ host ↔ GPU).
- Same table, details and navigation components as `:vms` and `:gpus`; header
  "OpenKubes OK Fleet".

## Implementation plan

| Phase | Content | Estimate |
|---|---|---|
| P1 | fleet correlation graph incl. providerID join; rule catalogue (about 10 rules); findings with evidence, coverage and next steps; `:diagnose` and the correlation view — no AI | ~3 sessions |
| P2 | AI layer: evidence bundle, pseudonymization, consent preview, Ollama client, Anthropic client, response validation (evidence citations), config and flags | ~2–3 sessions |
| P3 | qualification: rule fixtures (healthy, each failure, missing telemetry), redaction and egress-policy tests (no credentials or IPs in any bundle; only the configured endpoint), fake LLM servers, Ubuntu/macOS CI; then read-only live acceptance with local Ollama and the existing fleet, after approval | ~1–2 sessions |

No OpenKubes CLI dependency; no mandatory AI backend.

## Decisions for the owner

1. **Anthropic client:** the official Go SDK (`github.com/anthropics/anthropic-sdk-go`,
   recommended — typed API, retries, streaming, refusal handling; adds a
   dependency, so the third-party notices, SBOM and vulnerability scans change), or
   a minimal hand-written HTTPS client (no new dependency; we maintain the request
   shapes).
2. **Default share level:** `findings` with pseudonymized names (recommended), or
   `names`.
3. **In-cluster Ollama:** allow it as a remote endpoint (plain HTTP on the private
   network, behind `allowRemote` and `allowInsecure`), or loopback-only, reaching it
   through an `ok2` port-forward to 127.0.0.1 (recommended: nothing unencrypted
   on the network beyond the existing API connection).
4. **Scope of P1 rules:** the list above, or a different priority.
