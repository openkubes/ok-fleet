# MVP contract and acceptance

Based on the [owner-approved specification](00-PRODUCT-SPECIFICATION.md). Labels, defaults and numerical test budgets below are proposals for owner review. The [Run 0 decision](01-WP00-DECISION.md) records the approval gates.

## Operator workflow

1. Open OK Fleet. Inspect detected contexts and explicit conflicts before any network call. Search context name, alias or source path, then choose a row. Its review screen shows source, context, cluster, namespace, account label, server and credential mechanism. Trust a selected target for the session. Show unsupported auth, missing references and insecure TLS as readable states before connection.
2. Keep the fleet sidebar and target breadcrumb as the operator moves between Overview, Nodes, Pods, Deployments, Services, Namespaces and CRDs. Distinguish an offline neighbor from the active target. Use cluster/context, namespace and resource in the active breadcrumb. A cluster-scoped view explicitly shows that scope. Fullscreen retains the breadcrumb and read-only state.
3. Filter and sort a resource table, open basic read-only details, then return to the same selection when it still exists. Keep selection stable by stable object identity, normally context ID plus GVR and UID. A recreated object with the same name receives a new identity. Sort menu exposes both directions, filter and sort stay visible, and table presets and horizontal scrolling handle narrow screens.
4. Open a pod, inspect its containers, readiness, restarts, structured conditions and metrics. Keep all four ratios available in the operations preset, with an absolute usage/request/limit metrics preset and configurable columns. Show age and independent missing-data reasons. The command palette searches current-target navigation and approved actions. Suggested bindings and palette remain as in the specification. Verify light, dark and monochrome with text or symbols for every state.

### Run 1 context and trust sketch

This sketch extends the specification’s context explorer with fictional inputs. The stock fleet, resource and container wireframes remain the reference for their later runs.

```text
okf | Context explorer                                           READ ONLY
Filter /: edge                     2 contexts   Same context name
   ALIAS       CONTEXT  SOURCE                    TRUST     CONNECTION
>  edge-lab    edge     ~/.kube/lab.yaml           Review    Disconnected
   edge-stage  edge     ~/.kube/stage.yaml         Review    Disconnected

Review selected context
  Context edge  |  Cluster edge-lab  |  Namespace ops  |  Account viewer
  Server https://edge-lab.example.invalid  |  Authentication client cert
  Files referenced by this context: CA, client certificate and client key

Enter Review / Trust this session     Esc Back     ? Help
```

Selecting a row opens the review without connecting. The review presents a separate confirm action. Rendering states include loading, empty, forbidden (403), unauthorized (401), offline, stale and partial. Retry operates on the affected target. Display unsupported configuration and TLS rejection with actionable reasons. Sanitize strings before display. The proposed Run 1 test case uses two identical context names. Choosing the first row keeps routing tied to its source and resolved target throughout the session.

### Fleet health and reachability

Show three columns or equivalent detail for connection state, operational health and freshness/coverage. Health is derived from explicit signals, initially node Ready conditions and available replicas for deployment observations within the declared scope. Normalize desired-zero deployments as such. Show degradation for an observed not-ready node or a deployment below desired availability, with the triggering signal. Readiness evidence may be partial, such as a known degraded node with some inventory unreadable. A positive “Healthy” inference requires current complete coverage of the displayed checks and an evaluated signal. Empty, forbidden or incomplete coverage yields Unknown or Partial. Keep Unreachable and Unauthorized as connection outcomes, and show last-known health separately with its age. A timeout is not diagnostic of the underlying cause. Degradation is never inferred solely from metrics being near a limit.

## Metrics decision

Use `metrics.k8s.io/v1beta1` through Kubernetes API aggregation. CPU is average use over the reported window, displayed in millicores. Memory is the reported working set, displayed in binary Mi/Gi units. Keep source timestamp and CPU window. Quantities use Kubernetes resource units. Convert exactly enough for unrounded comparisons and weighted sums, then round for display. No Prometheus dependency or historical charts. [Resource metrics pipeline](https://kubernetes.io/docs/tasks/debug/debug-cluster/resource-metrics-pipeline/) · [Pinned Metrics API types](https://github.com/kubernetes/metrics/blob/5f77f521861d3e72567698718cb08ebe7a41f046/pkg/apis/metrics/v1beta1/types.go)

### Scope and joins

| Level | Decision |
| --- | --- |
| Container | Join by selected context, namespace, pod and container name, then verify the metric window can belong to the current object. Use admitted container requests and limits. Compute `100 × usage / request` and `100 × usage / limit` independently for CPU and memory. Keep valid zero usage, preserve ratios above 100 and mark missing/zero denominators as Unset. |
| Pod | Define the expected cohort as currently running regular containers and running restartable init sidecars. Show one-shot init and ephemeral containers and available sanctioned usage separately in details with lifecycle labels. Document that the pod table summarizes the observed workload cohort. A transition with no stable cohort shows unavailable. Pod ratio is the sum of usage divided by the sum of matching admitted container denominators for the same cohort. Every expected sample and every denominator for that ratio must be usable. Partial coverage is labeled. Leave a ratio unset if any covered container lacks the corresponding positive request or limit. Never average container ratios. |
| Pod-level budgets and overhead | Read pod-level resources and overhead from admitted objects where supported and label them separately in details. Pod sums use observed-container denominators. Pod-level shared budgets and scheduling-effective requests reflect different accounting, including init resource maxima and overhead. Keep scheduling-effective metrics outside this MVP and avoid using shared pod budgets as fallback for missing container denominators. |
| Node | Join the node usage sample to the current node inventory. Compute utilization against the node’s reported allocatable CPU or memory, independently. Surface missing allocatable and stale samples. Keep any later node allocation metric separately labeled. |
| Cluster and fleet | For each resource, sum fresh usage and allocatable over matching observed nodes, divide the sums, and show fresh/expected node counts. Exclude nodes whose usage or matching denominator is invalid. Report per-cluster coverage and which clusters contributed to a fleet aggregate. The expected fleet set is enabled targets, with unreachable or inventory-forbidden clusters shown as unknown expected population. Label a partial aggregate instead of claiming known global coverage. Weight by allocatable, never average node or cluster percentages. |

Start with a configurable 60-second stale threshold, based on sample timestamp rather than arrival time. Treat an invalid timestamp/window or future skew beyond a proposed five-second tolerance as unusable, and show uncertainty near resource recreation or container restart. Metrics API names alone cannot prove identity across recreation. A CPU window overlapping pod creation or the currently observed start of a container cannot support that ratio. Separate missing, partial and stale from valid values. Track coverage per resource and the oldest contributing sample in an aggregate. Render stale last-known numbers with their age where available, and exclude them from current-value sorting, filtering and aggregation. Keep Metrics API 404, API or resource 401/403, transient 429/5xx, missing sample and partial coverage distinct.

Kubernetes admits defaults and may supply pod-level resources. The feature state differs by supported server version and configuration. Include stable sidecars, pod-level resources enabled and disabled, init and ephemeral containers, and pod overhead in fixtures. The pinned metrics-server v0.9.1 implementation can omit a pod or return a subset of container samples. Its response is keyed by pod name and namespace and does not carry the Pod UID. Use current Pod metadata and observed container start times to detect ambiguous samples, and capture actual server and Metrics API behavior in Run 5. [Pinned metrics-server storage](https://github.com/kubernetes-sigs/metrics-server/blob/550205bb75d8997b3d61d55f3972c302cede0545/pkg/storage/pod.go) [Kubernetes container resources](https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/) · [Sidecar resource sharing](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/) · [Pod overhead](https://kubernetes.io/docs/concepts/scheduling-eviction/pod-overhead/)

### Sorting and filtering

Numeric comparators use canonical unrounded quantities or ratios. Both directions place undefined and currently unusable values last, then resolve equal values with stable identity. Text filters cover name, namespace and status. Expose quick filters for CPU/MEM over request (`>100%`), near limit (proposed configurable `>=90%`), missing requests/limits, restarts and unhealthy. Absent usage cannot satisfy a numeric threshold. Missing requests/limits can be filtered from admitted specs even without metrics. Treat CPU near limit as a utilization signal and memory near limit as risk. Throttling and OOM determinations require distinct evidence.

| Fixture | Expected result |
| --- | --- |
| 980m / 500m / 1000m CPU | 196% request and 98% limit. Over-request and near-limit filters match. |
| 950Mi / 512Mi / 1024Mi memory | 185.546875% and 92.7734375% internally. 186% and 93% with integer display. |
| Containers with CPU (200m used, 100m requested) and (100m used, 900m requested) | Pod request ratio 30%. A missing limit on either container leaves the pod limit ratio unset. |
| Two expected containers, one sample present | Container with data retains its own values. Pod row shows partial coverage 1/2 and no complete-cohort ratio. |
| Node A uses 0.5 of 2 allocatable cores and B uses 4 of 8 | Aggregate 45% of 10 allocatable cores. With B’s sample absent, show 25% for 1/2 observed nodes. |
| Valid zero sample, missing sample, zero denominator and stale sample | Zero usage sorts as zero. The remaining unusable numeric values always sort last and retain their distinct display reasons. |

## Run acceptance matrix

The Run 0 upstream probes cover dependency behavior only. Every row below is pending product implementation and execution. Record toolchain, fixture seed, elapsed times, resources and redacted request evidence with the result.

| Gate | Scenario | Pass evidence |
| --- | --- | --- |
| Run 1 / discovery and input | At least 100 contexts across synthetic files, duplicate names and endpoints, aliases, a missing stanza, oversized or malformed input, special files, bounded directories and source-relative references. | Every eligible context is discoverable and distinguishable. Errors and limits identify the affected source. Repeated fuzzy query order is deterministic. Input SHA-256 hashes, modes and directory inventories match before and after the test. |
| Run 1 / inert and trusted states | Untrusted files contain exec/proxy/references. Include an expiring or changed trust target, unsupported auth, a bad CA, an approved static token and approved mTLS. | No side effects on discovery. Fixture references are accessed only after the appropriate trust decision. Credential-free evidence shows the blocked reason, with trusted requests using only the selected account. |
| Run 1 / independent clients | Two same-name contexts point at separate loopback TLS endpoints. A third target shares an origin with another context but has distinct credentials. Switch repeatedly with a delayed response. | Every request matches target and account. Late generations are discarded. No current-context or credential writes. Redirection and unsupported TLS/proxy settings are rejected. |
| Run 1 / request and failure budget | Ten reachable mock targets plus one deliberately unreachable or stalled target in a fixture expansion. Provide 401, 403, 429 and 5xx cases. Exercise retries and cancellation under a fixed overall timeout. | Within the 4-slot/1-per-target budget, a healthy target returns within 2 seconds on the documented local fixture and all ten reachable probes complete within 10 seconds. Stalled requests terminate within the 5-second call deadline plus up to one second of fixture tolerance. In-flight count returns to baseline, retry is scoped, and request captures contain only the selected endpoint and approved `GET /version`. |
| Run 1 / dependency and provider gate | Inspect the actual source and import closure. Establish the auth methods expected at live sites without reading credential values. | Pinned and verified Go/module graph, current vulnerability scan and checked license/notice inventory. Record explicit exec/proxy support decisions before planning site qualification. |
| Run 2 / fleet and UX | Screen tests at 120×40, 80×24 and 60×20 plus light, dark and monochrome. Keyboard and fullscreen with one delayed cluster. | Target and read-only indicator remain visible. Distinct outcomes, health evidence, freshness and keyboard focus are legible. Refresh preserves selection. Owner reviews the workflow before each relevant implementation run. |
| Run 3 / explorer and authorization | Core/app resources, namespace-scoped lists, CRD catalog with forbidden metadata and an explicitly allowed custom GVR. Include removed/recreated objects and deny cases, including disallowed methods, resources, subresources, query forms and off-target URLs through the actual guarded client. | Resource picker and detail projections are correct. Terminal payloads are sanitized and denied actions produce zero captured egress. Server grants remain resource/scope specific. Pagination and partial coverage are visible. |
| Run 4 / metrics, sort and filters | Table fixtures above plus mixed units, per-resource missing data, old/new generations, sidecars, pod-level resources, metric 404/403/429/5xx, age boundaries and sort ties. | Values match unrounded expected math. Missing and stale data stay distinct. Sorting and filter semantics match both presets. Fullscreen keeps target and read-only state. |
| Run 5 / qualification | Darwin and Linux CI, race-enabled tests, supported Kubernetes minors and approved read-only ok-ai/ok-iot access. Record version and enabled features. Exercise expected long sessions and failure/recovery. | Actual macOS/Linux builds, qualified server version/interface matrix, API-only read request evidence, unchanged kubeconfig hashes and owner acceptance of live behavior. Any pending platform, auth type or provider is recorded as unqualified. |
| Run 6 / release readiness | Reproducible build check, signed artifacts, SBOM, notices, README/demo and contribution guide. | Owner accepts brand, project license, publication and release. Signed verification, per-target shipping evidence and support claims agree. |

Test the scheduler with fake clocks and synthetic endpoints first. Keep timeout enforcement outside the test process as well as inside it. Account for the entire test-owned process tree and confirm restoration against the recorded baseline. Run 0 used synthetic inputs and loopback TLS. Live-cluster behavior, TUI screenshots and production-scale performance remain qualification items.
