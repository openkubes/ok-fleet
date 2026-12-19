# ADR-002 — Claude internal architecture review (Run 7B LiveSource)

**Reviewer:** Claude (internal consistency / contracts / correctness).
**Subject:** [`02-ADR-002-LIVESOURCE-WATCHES.md`](02-ADR-002-LIVESOURCE-WATCHES.md).
**Date:** 2026-12-18. **For:** GPT independent architecture + governance review, then Arash GO/NO-GO.
**Verdict:** The proposed design is **sound, lean and implementable**. 11 findings below;
all material ones are **folded into the ADR**. No blocker. Recommend proceeding to GPT review.
No implementation, policy change or cluster I/O — review only.

## Method

Reviewed against the frozen Run 7A boundary (`internal/kube/policy.go`: exact-route
allowlist, origin-pinned, GET-only, `limit ≤ 250`, `watch=true` denied) and the `Source`/model
contracts (frozen `1f8928f`). Checked Kubernetes watch semantics (list→watch RV, bookmarks, 410,
APF), RBAC, reconnect, resource ceilings, multi-cluster isolation and lifecycle. Severity:
**H** blocks a safe/correct implementation, **M** correctness/robustness worth fixing before code,
**L** nice-to-have.

## Findings

**F1 (H) — Watch start resourceVersion must come from the LIST, not item RVs.**
A bounded/paginated LIST yields a single consistent `metadata.resourceVersion`; starting a watch
from an individual item's RV (or from a mid-pagination token) is incorrect and causes missed or
duplicated events. *Fixed:* §1 now mandates watch resume from the LIST response
`metadata.resourceVersion`, and rejects `RV=0` for the initial list.

**F2 (H) — Relist must use Replace semantics (ghost removal).**
On 410→relist, a merge leaves "ghost" pods/nodes that were deleted while disconnected — the
topology would show workloads that no longer exist, violating observed-evidence integrity.
*Fixed:* §3 requires full-cache **Replace** on relist.

**F3 (M→H) — Events as a cluster-wide watch is a firehose.**
Events are the highest-churn resource; a cluster-wide Events watch can dominate memory/CPU and the
API budget, and undermines "bounded." *Fixed:* §1 changes Events to a **bounded, field-selected,
short-window LIST** (`limit ≤ 250`), explicitly *not* watched — a deliberate asymmetry. RBAC (§2)
drops `watch` on events accordingly.

**F4 (M) — RBAC pre-flight (SSRR/SSAR) conflicts with strict GET-only.**
`SelfSubjectRulesReview`/`SelfSubjectAccessReview` are POSTs; allowing them to label facets upfront
would breach the GET-only boundary. *Resolved:* §2 **rejects pre-flight**, relying on fail-closed
403 handling; the SSRR option is recorded in Alternatives for GPT to weigh (UX vs. boundary purity).

**F5 (M) — Distinguish 401 / 403 / 410 / 429, each with a distinct action.**
The draft treated reconnect generically. Correct handling differs: 403 → facet Restricted;
401 → re-open credentials; 410 → relist-Replace; 429 → honor APF `Retry-After`. *Fixed:* §3 and §5
enumerate each path.

**F6 (M) — Credential rotation on long-lived watches.**
Tokens/exec creds can rotate mid-watch (401). Treating 401 as permanent would drop a healthy
cluster. *Fixed:* §5 re-opens credentials via the registry (`OpenMaterial` re-derives from the
current kubeconfig) and reconnects; ties to the existing `fleet.Revision` change path.

**F7 (M) — Unbounded cache growth / memory.**
Full objects retain `managedFields` and large annotations; a big fleet could grow memory without
bound. *Fixed:* §1 adds an informer `TransformFunc` to strip `managedFields`/oversized annotations
at ingest; §4 adds per-cluster + global object **ceilings → `Partial` on overflow** (never OOM).
Noted: metadata-only informers can't be used for Pods (status needed).

**F8 (M) — Lifecycle / goroutine-leak discipline.**
Long-lived watches risk leaks on Stop and on fleet changes. *Fixed:* new §5 defines
`Starting→Live→Degraded→Stopped`, an idempotent `Stop()` that joins all goroutines (WaitGroup,
mirroring `Model.Close()`), per-cluster teardown on removal, and client rebuild on revision change.
A no-leak goroutine-count test is in the Testing section.

**F9 (M) — Multi-cluster isolation must be total (no shared cache / limiter / fate).**
*Fixed:* §4 requires independent `rest.Config`/client/informer/workqueue per cluster, no shared
cache or rate limiter, per-cluster panic recovery, and a bounded watch budget (`FleetLimit × 6`).

**F10 (L) — APF (429) and modest client QPS/Burst.**
Initial lists across many resources can trip per-client limits or server APF. *Fixed:* §3/§4 honor
429 `Retry-After` and set modest QPS/Burst; watches add little per-request load.

**F11 (L) — ADR placement (D5).**
The watch policy is ok-fleet's RoundTripper, so the ADR is ok-fleet-local; duplicating a platform
ADR would drift. *Resolved:* keep ADR-002 local, add a **Conformance to ADR-Platform-000** mapping
(done) as the cross-review hook.

## Decision-point dispositions (D1–D5)

- **D1 (watch allowlist + params):** sound with F1/F3/F7 folded in. Residual for GPT: is the
  Events-as-list asymmetry acceptable governance-wise.
- **D2 (RBAC):** sound; read-only ClusterRole specified, `events.k8s.io/v1` list-only, no secrets.
  Residual for GPT: SSRR pre-flight vs. strict GET-only (F4).
- **D3 (reconnect):** sound with F2/F5 folded in; relist-Replace is the key correctness item.
- **D4 (isolation + ceilings):** sound with F7/F9/F10 folded in.
- **D5 (placement):** recommend ok-fleet-local + conformance mapping (F11).

## Residual open decisions (for GPT / Arash)

1. Events bounded-list asymmetry — accept, or require a bounded Events watch instead? (Claude: accept list.)
2. SSRR pre-flight — keep rejected (GET-only purity), or allow one reviewed exception for upfront
   facet labelling? (Claude: keep rejected.)
3. Reflector/informer vs. hand-rolled loop (open Q1). (Claude: informer with bounded config.)
4. Shared vs. separate cache for health `Monitor` (open Q5). (Claude: separate in 7B.)

## Recommendation

Proceed to **GPT independent review** of the updated ADR. If GPT concurs on findings and the two
residual governance points (Events list, no SSRR), the ADR is ready for Arash's GO/NO-GO. Until
then: no code, no policy change, no cluster access.

## Addendum — GPT review outcome (2026-12-18)

GPT returned **conditional approval**, concurring on the core architecture and both residual
governance decisions (Events bounded-list-only; no SSRR/SSAR — strict GET-only). GPT raised seven
additional findings (G1 credential/exec trust on rotation; G2 enforceable budgets, drop
"never OOM"; G3 offline client-go compatibility spike incl. WatchList; G4 bounded Events
pagination + local time filter + incomplete-result semantics; G5 separate connection/sync/metrics
signals, bookmarks not guaranteed; G6 suppress conclusions on partial/restricted observations;
G7 separate offline-implementation vs live-access approvals). I concur with all seven — none
warranted a counter-argument — and they are **reconciled in the ADR** (see its "Reconciliation of
GPT findings" table and §1–§6/Gate). Additional decisions recorded: informer (pending spike),
keep metrics polling, require EndpointSlice v1, separate caches, ok-fleet-local ADR. The ADR is now
the **final reconciled proposal** for Arash's GO/NO-GO.
