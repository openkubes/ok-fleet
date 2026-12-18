# OK Fleet — Product & Engineering Specification v0.1

**One Terminal. Any Cluster.** | CLI: `okf` | Go | 2026-12-17
Owner-approved product direction; architecture proposals and unresolved evidence gates are explicitly marked. Jira: https://kubernauts.atlassian.net/browse/OK-259. The owner accepted the Run 0 baseline separately and authorized the Run 4 startup and operator refinements described below. Publication and Run 5 require separate approval.

## Product and scope
Independent community-oriented open-source Kubernetes fleet TUI. Local-first, agentless, vendor/distribution-neutral; no OpenKubes, OK AI or Kubernautic dependency, backend, database, mandatory telemetry or account. Use native Kubernetes APIs and the operator’s configured kubeconfigs. KISS, evidence-driven engineering. Familiar operational depth of K9s with context discovery and persistent fleet awareness. MVP WP01–03 plus owner-approved read-only metrics, sorting and filtering. Pods, containers, nodes, deployments, services, namespaces, ingresses and CRD discovery/exploration subject to explicit resource allowlist. Logs/events/describe beyond basic structured details, exec, mutations, cross-fleet resource search, AI, governance and portal integration are deferred to WP04–08; no write-capable actions approved.

## Discovery and decision gates
Compare Kubeswitch, K9s, kubectx, Kubie, k8s-flock, k10s, KDash, Kubetui and Headlamp. Evaluate existing toolchain, adapter, fork and independent build using workflow evidence, maintenance, security, dependencies and license obligations. Preliminary preference: independent Go application using established libraries, not a fork. Verify upstream versions, source/license/NOTICE and transitive dependencies; Apache-2.0 candidate only, MIT UI libraries candidate only. Investigate reported OKFleet and okf naming overlaps with Open Knowledge Format, package namespaces and trademark registers; no clearance claimed. Keep working names until owner decision. No final licensing or publication without explicit GO.

## Architecture (proposed)
Modular monolith, small idiomatic Go interfaces at actual boundaries, no speculative plugin framework. Candidate stack: client-go, Bubble Tea, Lip Gloss, Bubbles; pin versions after review.
- cmd/okf: entry point; internal/app: orchestration; internal/tui: views, components, navigation.
- internal/fleet: discovery, alias and identity registry; internal/kube: isolated clients and API access; internal/resource: typed resource models and allowlisted providers.
- internal/metrics: normalization and aggregation; internal/query: reusable typed sorting/filtering; internal/config: local preferences; configured-source identity in internal/fleet and request policy in internal/kube.
- UI consumes snapshots and commands, never raw Kubernetes clients. New resource views and metric columns should reuse table, query and formatting components; keep dependency graph acyclic. Use context cancellation, bounded worker pools, per-client QPS/burst and timeouts, lazy resource loading and bounded watches; avoid fleet-wide unbounded informers. Independent error states and immutable snapshots; test with fake clients and clocks.

## UI/UX contract
Keyboard-first, information-dense, persistent target breadcrumb (cluster/context, namespace, resource), explicit read-only indicator, fleet sidebar, fullscreen toggle, responsive terminal widths, light/dark/monochrome support. Status uses text/symbols as well as color. Candidate palette: canvas #0d1117, accent #5eead4, healthy #4ade80, warning #fbbf24, critical #f87171, neutral #94a3b8. Preserve selection by resource identity during refresh and sorting. Never hide target identity in fullscreen. Configurable columns and stable numeric sorting; show active filter/sort and sample age. Proposed keys: Tab focus, arrows navigate, / filter, Enter details, Esc back, : command palette, s sort, m metrics, f fullscreen, ? help, q quit. Command palette only exposes approved actions.

### Screen map and illustrative wireframes (fictional data)
```text
okf | One Terminal. Any Cluster.                         READ ONLY
FLEET             FLEET OVERVIEW
> dev-local       CLUSTER       CPU/ALLOC MEM/ALLOC  NODES  STATE
  staging         dev-local          17%       50%    1/1   Healthy
  prod-eu         staging            32%       56%    3/3   Healthy
  edge-01         prod-eu            72%       88%    5/5   Degraded
                  edge-01             NA        NA     --   Unreachable
Tab Focus | / Search | Enter Explore | ? Help
```
```text
okf | prod-eu / All namespaces / Pods                     READ ONLY
FLEET          CPU 72% | MEM 88% | READY 23/24
> prod-eu      NAMESPACE NAME       READY STATUS   RST CPU  %C/R %C/L MEM    %M/R %M/L
  staging      ai        worker     1/1   Running    2 980m 196%  98%  950Mi 186%  93%
  edge-01      default   redis      1/1   Running    0  25m  25%   5%  120Mi  47%  23%
RESOURCES      default   nginx      1/1   Running    0  10m  10%   --   64Mi  25%   --
  Overview     Sort: CPU/Request DESC | Metrics age: 12s
  Nodes        / Filter | s Sort | m Metrics | Enter Details | f Fullscreen
> Pods
  Deployments
  Services
  Namespaces
  CRDs
```
```text
Pod details | prod-eu / ai / worker                         READ ONLY
Container worker | Running | Ready 1/1 | Restarts 2
             USAGE      REQUEST     LIMIT      %REQUEST  %LIMIT
CPU          980m       500m        1000m          196%     98%
Memory       950Mi      512Mi       1024Mi         186%     93%
CPU [###################.] 98% limit
MEM [##################..] 93% limit
Conditions | container list | sample age | Esc Back
```
At startup, open real Pods in the active context’s configured namespace. A local fleet file gives a name and startup policy to an exact kubeconfig source and optional context. Explicit shell selection takes foreground precedence. Fleet-configured auto-connect targets may be monitored concurrently, subject to the existing bounds. The `:config` palette command shows the resolved fleet and its local status. CLI configuration commands initialize, add, list, remove and validate references. The normal executable uses the configured Kubernetes API and Metrics API. Synthetic clusters and metrics belong to the separate fixture harness. Use `:ns` or `n` to search Kubernetes namespace results and select a namespace or All Namespaces. The scope is retained per source/context across compatible views. A partial or forbidden namespace catalog permits entry of an exact known name, subject to server RBAC on the scoped resource. The palette supports `:po`, `:svc`, `:deploy`, `:no`, `:ing` and `:crd`. The context explorer searches aliases and source paths, marks the active context and duplicate names, and opens the highlighted source with Enter. Target health exposes context, cluster, source, account, connection state and the cluster-wide observation scope. Command palette: searchable resource/navigation commands, scoped to current target; fleet-wide resource search deferred. Loading, empty, forbidden, unauthorized, offline, stale and partial states must be distinct; show retry without blocking other clusters. Show API connectivity, operational readiness and observation coverage separately. Fleet Health uses cluster-wide Node and Deployment observations independently of the explorer scope. Narrow terminals prioritize target identity and the four utilization ratios, with horizontal scrolling and column presets; fullscreen retains breadcrumb. Metrics view exposes absolute usage/request/limit columns. Operations view defaults to usage and all four ratios plus namespace/name/ready/status/restarts. Sort menu supports ascending/descending; filters by name, namespace, status and quick filters: CPU/MEM over request (>100%), near limit (proposed configurable >=90%), missing requests/limits, restarts and unhealthy. Missing values sort last with stable identity ties. Utilization warning and critical thresholds are configurable and use exact normalized ratios. Highlighting expresses utilization, while workload health comes from Kubernetes evidence.

Fleet labels resolve from an alias, descriptive cluster, context, kubeconfig filename or endpoint host. Keep exact source and context identity for routing. The fleet view separates discovery, successful API reachability and monitoring, and describes the evidence behind readiness states. Tables use resource-specific columns, compact age and exact creation time in details. Node details include bounded Pod workload accounting and a scoped navigation action. Service type is metadata and ready EndpointSlice counts are traffic eligibility evidence.

Shared utilization bars render numeric percentages alongside the denominator in fleet, node, pod and container views. Default warning and critical thresholds are 70% and 90%. Thresholds use unrounded values, retain numbers above 100%, and communicate unavailable, stale, incomplete and unset values through text. Extended allocation and capacity are distinct from sampled utilization.

A complete empty list is valid inventory. Healthy requires fresh complete Node and all-namespaces Deployment observations with at least one ready Node and no observed degradation. Unknown, incomplete, forbidden and stale observations cannot establish Healthy. Known readiness failures can establish Degraded with partial coverage. Display probe results and per-collection evidence separately.

## Metrics contract
CPU usage from metrics.k8s.io (rate over reported window, millicores); memory working set from same API (bytes, display Mi/Gi). Requests/limits from admitted Pod/container specs. %CPU/R = usage/request*100; %CPU/L = usage/limit*100; %MEM/R and %MEM/L analogously. Compute using normalized unrounded quantities; round only display. Ratios above 100 allowed. Missing or zero denominator: unset/undefined, not zero; missing metrics: N/A; stale sample explicitly marked. Container-level ratios and pod-level ratio of sums over matching complete container coverage; do not silently treat missing/unlimited containers as zero or sum percentages. Review init/sidecar, pod-level resources, overhead and partial metrics semantics against supported Kubernetes versions; distinguish effective scheduling requests from observed-container totals. Node and fleet usage relative to allocatable, aggregate weighted by summed allocatable over matching observed nodes; report coverage, do not claim complete health on partial data. Node requests/limits allocation may be shown separately with explicit denominator. No Prometheus requirement, no historical charts in MVP. CPU near limit does not prove throttling; memory near limit is risk signal, not OOM evidence. Test absent metrics API, forbidden, stale, zero, partial, multi-container, unit conversion and >100% cases.

## Security model
Configured files supply startup authority. Repeatable `--kubeconfig` paths take priority when explicit inputs are used. With neither file nor directory options, use the OS-separated `KUBECONFIG` list or `~/.kube/config` when empty or unset. The first readable, valid configured file that sets a nonempty `current-context` supplies the name. The first configured file that defines that name supplies the exact source identity. Resolve its cluster and account within that file. Directory-only discoveries are eligible for deliberate in-app selection and do not supply automatic connection targets. Display a missing, blocked or unresolved active context and allow the operator to select a different row. Switching in the app leaves `current-context` untouched.

Use bounded discovery and revision checks, with distinct canonical source/context identities, visible name collisions and independent clients. Use static tokens or client certificates. Block exec-auth, legacy auth providers, basic authentication, impersonation and configured proxies. Require verified HTTPS, reject redirects and confine credential and CA file references to the source directory. Use a transport-enforced read-only allowlist and native RBAC. Deny mutations, exec, attach, port forwarding, proxies and Secret access. Restrict custom resource reads to the configured allowlist. Keep credential material out of persistent app state, logs and evidence. The [architecture decision and threat model](02-ADR-001-ARCHITECTURE.md) describe the boundary.

## Acceptance and roadmap
Run 0: consolidate discovery, evidence-backed competitive/reuse/license/name assessment, architecture/ADR, threat model, UX and metrics review, estimate and GO/NO-GO. Run 1 WP01 discovery/identity/client isolation; Run 2 WP02 fleet dashboard/navigation; Run 3 WP03 resource explorer; Run 4 metrics/sorting/filtering; Run 5 qualification; Run 6 release readiness. Each implementation run requires explicit owner authorization. Proposed tests: 100 local contexts, 10 reachable test clusters, one unreachable cluster cannot block others, duplicate names never misroute, zero mutating requests, unchanged kubeconfig hashes, forbidden actions fail, no dependency on OpenKubes. macOS/Linux first; fixture tests, race tests, integration and visual terminal snapshots at multiple sizes, keyboard workflows and metrics edge cases. The owner initiates personal read-only acceptance against ok-infra. Any wider live qualification needs separate authorization. Owner personally accepts UX before implementation and live behavior before release. Preliminary estimate 9–16 person-weeks (12 midpoint before detailed metrics expansion); revise after discovery. Release candidate: reproducible builds, signed artifacts, SBOM, README/demo, contribution guide; no release without GO.

## Codex handoff
Read this specification and full OK-259. Act as independent Go architect in Run 0. Challenge assumptions, verify sources at exact versions, document unresolved issues, propose minimal architecture and acceptance matrix, reconcile expanded metrics scope with epic, update estimate. Do not invent evidence. Return explicit GO/NO-GO recommendation. No application code, cluster changes, publication, final licensing or subsequent runs without owner approval. Product direction and metrics/sorting requirements are confirmed; package structure, palette, keybindings, thresholds, estimates and technology versions remain proposals. Autonomy is earned, not promised.
