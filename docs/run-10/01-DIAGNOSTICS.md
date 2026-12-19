# OK Fleet v1.2.0 — AI-assisted infrastructure diagnostics (Run 10)

Status: implemented on `run-10/ai-diagnostics` (from `042f8c6`), offline
qualification only; not merged, signed or published. Owner decisions
(2026-12-19): official version-pinned Anthropic Go SDK; pseudonymized names by
default; in-cluster Ollama only through a local port-forward; the proposed
deterministic rules; providers and models configurable; no automatic
cross-provider fallback and no additional data disclosure; AI-generated commands
are recommendations only (copyable), future execution only through action
contracts with explicit owner approval.

## `:diagnose` (alias `:diag`)

Findings over the read-only observations of every connected cluster: workloads,
Services, nodes, KubeVirt VMs (guest metrics) and GPUs (DCGM/HAMi) — one combined
mode of the existing bounded engine (`topology.NewDiagnoseLiveSource`), no new
cluster reads, no new RBAC.

- **Table:** severity, cluster, subject, rule, evidence count, summary; coverage
  gaps ("not assessed, not healthy") above it; filter, sort, column scrolling.
- **Details (Enter):** the rule's meaning, every evidence fact (ID, value,
  source, freshness), correlated objects, gaps of that cluster, **read-only next
  steps** (`kubectl --kubeconfig … --context …` get/describe/logs/events) — shown,
  never run; `1`–`9` copies one to the clipboard (OSC 52).
- **AI (optional, `a`):** preview of the exact payload, destination, model,
  share level and size; nothing is sent before Enter; Esc cancels. The answer is
  labelled "unverified · recommendations only"; citations of unknown evidence and
  answers without citations are flagged; pseudonyms are mapped back locally.

### Rules

`node-not-ready` (with cross-cluster correlation: a node whose `providerID` is
`kubevirt://<name>` is joined with the one VM of that name in the fleet — its
status, host and host readiness; two VMs of that name → "ambiguous", never
guessed), `node-cordoned`, `host-pressure` (fresh ≥ 90 %), `pod-failing`
(grouped per workload; crash loop, image pull, container create/config/run
errors, or Failed — not evicted Pods or finished Job Pods), `pod-unschedulable`
(only Pods the scheduler rejected; citing fully allocated GPU resources as
possibly related), `workload-unavailable`, `service-no-endpoints` (info: ok2
cannot tell an outage from a workload scaled to zero; only when fully synced),
`vm-error` (not `Unknown` or `WaitingForReceiver`), `vm-not-running` (run
strategy Always, no instance, complete VM inventory only; Halted VMs are not
findings), `vm-guest-memory-high`, `gpu-fully-allocated` and `gpu-unhealthy` (one
finding per resource or GPU).

Missing telemetry is **coverage**, never health: disconnected/syncing clusters,
restricted or partial reads, absent/stale node metrics, KubeVirt restricted or
unavailable, a partial VM inventory, absent guest metrics, absent DCGM — each listed per cluster; stale
values never raise findings.

### Presentation (final polish)

- **AI answers** are rendered as Markdown — headings, paragraphs, bullet and
  numbered lists with hanging indents, single blank lines between blocks, line
  breaks preserved — within the body width, every line sanitized. Fenced code
  blocks are marked "AI-written — not verified, never run by OK Fleet; use the
  numbered next steps".
- **Prompt:** at most 180 words in three sections — *Observed* (bundle facts
  with evidence IDs), *Likely causes* (hypotheses, worded as such, tied to
  evidence), *Read-only checks* (in words; no kubectl or shell commands, because
  the operator has deterministic commands).
- **Commands** are only the deterministic next steps, generated from the
  observed object with explicit `--kubeconfig`, `--context` and `-n`; for host
  pressure also `get pods -A -o wide --field-selector spec.nodeName=<node>`.
  Nothing is executed; AI text is never turned into a command.
- **Evidence snapshot:** an analysis shows when it was made ("analysed at
  HH:MM:SS") and keeps the evidence exactly as sent. When the finding's current
  evidence differs from that snapshot (subject, key, value, freshness) or the
  finding no longer holds, it shows "Evidence changed since analysis — refresh
  recommended."; nothing is re-sent automatically — `a` previews a new analysis.
- **Summary** column uses the remaining width and wraps onto a second line.
- `gpu-exhausted` is renamed **`gpu-fully-allocated`**: allocation is a
  scheduling fact, not utilization or a failure.
- The shell shortcut `!` appears in the help, the palette entry and the
  dashboard and diagnostics footers.

### In-TUI provider and model configuration — assessment (not implemented)

A `:ai` screen could list the configured provider, model and share level and
let the operator switch **among options already allowed at start**: models
offered by the loopback Ollama (`GET /api/tags` through the same restricted
client, which would need its egress policy extended by that one path), the share
level, or `none`. The consent boundary would stay intact if: a provider or
endpoint can never be added from the TUI (Anthropic stays opt-in by start
flags, its key only from the environment); every change resets consent so the
next send shows the preview again with the new destination, model and level;
the share level can be raised to `names` only with an explicit confirmation; and
the active provider is always shown on the preview. Effort about half a session.
Recommendation: defer — flags cover acceptance, and switching models mid-session
is the only real gain.

## AI providers (`--ai-provider`, default `none`)

| Flag | Meaning |
|---|---|
| `--ai-provider none\|ollama\|anthropic` | no automatic fallback between providers or models |
| `--ai-model` | ollama: required; anthropic: default `claude-opus-5-5` |
| `--ai-endpoint` | ollama only, **loopback only** (default `http://127.0.0.1:11434`); an in-cluster Ollama is reached through `ok2`'s port-forward or `kubectl port-forward` to 127.0.0.1 |
| `--ai-key-env` | name of the environment variable with the Anthropic API key (default `ANTHROPIC_API_KEY`); the key is never stored, shown or logged |
| `--ai-share findings\|names` | default `findings`: every cluster, namespace and object name pseudonymized (`cluster-1`, `node-2`, …), mapping kept locally |

Anthropic: official Go SDK `github.com/anthropics/anthropic-sdk-go/v2 v2.18.0`
(the newest release at least two weeks old), Messages API, adaptive thinking,
effort `medium`, `max_tokens` 16000, refusals reported as such; server-side
refusal fallbacks are **not** enabled (owner: no automatic fallback).

### Egress and data boundaries

- One HTTP client per provider: POST only to exactly the configured scheme, host
  and path (`/api/chat` or `/v1/messages`), no proxy environment, no redirects,
  bounded answer size, 3-minute timeout.
- The bundle contains only rule IDs and meanings, severities, pseudonymized (or,
  with `names`, real) object references, evidence keys, values, sources and
  freshness, and coverage areas and states. Never: kubeconfig paths, contexts,
  server URLs, credentials, IPs, labels, annotations, environment, logs, event
  messages, summaries or commands.
- The AI has no tools, no shell, no cluster access; its answer is text, never
  parsed into actions. The cluster request policy (GET-only allowlist),
  credentials (ADR-001) and TLS are unchanged.

## Dependency impact (owner decision 1)

The SDK adds 16 modules to the `ok2` binary (anthropic-sdk-go, tidwall
gjson/sjson/match/pretty, OpenTelemetry otel/metric/trace/auto-sdk, invopop
jsonschema, buger/jsonparser, pb33f/ordered-map, bahlo/generic-list-go,
standard-webhooks, go-logr/stdr, go.yaml.in/yaml/v4); the darwin/arm64
binary grows from about 25 MB to 34 MB. `go.opentelemetry.io/otel` is raised from
v1.33.0 to **v1.47.0** (released 2026-10-02) to clear GO-2026-6975 (present in
v1.33.0, not called). `go.yaml.in/yaml/v4` (pulled in by
`pb33f/ordered-map` via the SDK; MIT/Apache-2.0) is raised from the pre-release
v4.0.0-rc.2 to the stable **v4.0.0** (2026-11-04). Full source and binary
vulnerability qualification: see `02-LIVE-ACCEPTANCE.md`. Release work for v1.2.0 must refresh the third-party notices,
license inventory and SBOM expectations.

## Operator shell (`!` or `:shell`)

`!` (from any view, outside text input) or `:shell` asks for confirmation, then
suspends the TUI with Bubble Tea's `tea.ExecProcess`, runs the operator's own
shell in this terminal (`$SHELL` if it is an absolute path to an executable,
else `/bin/sh`; no arguments; the operator's environment plus
`OK2_OPERATOR_SHELL=1` so a prompt can show it) and restores the same view and
selection on exit, with a "Back in OK Fleet (read-only)" notice.

- The confirmation states that this is a local operator session **outside OK
  Fleet's read-only protection**: commands run there act with the operator's own
  credentials and are not checked by OK Fleet.
- OK Fleet types nothing into the shell, runs nothing in it and adds no
  credentials. The observation engine, the diagnostics and the AI have no path
  to it (no exec there; AI answers are text). Next steps copied with `1`–`9` can
  be pasted by the operator — a deliberate action.
- Not on native Windows (WSL2 works).

## Qualification (offline)

`internal/diagnose/diagnose_test.go` (healthy fleet, every rule with evidence
and read-only next steps, cross-cluster correlation unique/ambiguous, missing
telemetry as coverage, facts without names), `internal/ai/ai_test.go`
(pseudonymization and reveal, names level without local detail, citation check,
provider configuration and loopback-only Ollama, egress policy incl. redirects,
Ollama request, Anthropic request shape via a fake HTTPS server — adaptive
thinking, effort, no fallbacks — refusal and HTTP errors without key leakage),
`internal/tui/diagnose_view_test.go` (table and coverage, details, copy, preview
before send, cancel, exactly the previewed bundle sent, revealed answer,
unknown citations, stale answers ignored, failures shown without fallback,
command, title, branding), `internal/tui/shell_test.go` (confirmation, cancel,
exact command and environment, same view on return, error notice, `!` is text
while filtering, `$SHELL` fallback, palette), `fleetcli/run_test.go` (flag
validation). All earlier
tests unchanged.

## Incident during development (2026-12-19)

A mistyped vulnerability-scan command (`go run <empty> ./...`) started the
development build of `ok2` in the background with the owner's default fleet
configuration for about ten minutes before it was stopped. That build is the
read-only viewer: its request policy admits only GET reads, so any cluster
contact was read-only; it rendered nothing (no terminal) and wrote no files —
`~/.config/ok2/config.yaml` and `~/.local/bin/ok2` were verified unchanged and no
process remained. No infrastructure or workload was affected.

Owner direction: automated runs of `ok2` use only an isolated fleet
configuration with `autoConnect: false` and an isolated (empty) `KUBECONFIG`;
clusters are connected explicitly by the test. The acceptance driver refuses to
start otherwise.
