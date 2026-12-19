# OK Fleet v1.1.0 — NVIDIA GPU and HAMi visibility (Run 9)

Status: implemented on `run-9/gpu-visibility` (from `5544d2f`, the finalized
Run 8 application `d0620a0` plus docs); offline qualification only. Live
acceptance and any RBAC provisioning need owner approval. Not merged, signed or
published; v1.0.0 and v1.0.1 stay frozen.

## What it adds

- `:gpu-topology` — per cluster, the hosts with GPU resources side by side:
  host CPU/memory, GPU feature-discovery labels, **physical GPUs** (identified by
  DCGM or HAMi) with measured utilization and VRAM, **advertised resources** with
  their allocation, and the Pods and VMs they are allocated to.
- `:gpus` (alias `:gpu`) — the same items as a table: cluster, host, item, kind,
  model, allocation, consumers, utilization, VRAM, temperature, power; filter,
  sort, column scrolling; `v` switches views; Enter for details.
- GPU details — identity (UUID, model, index, source, health), physical
  utilization (DCGM), MIG instances, DCGM-attributed workloads, HAMi virtual GPU
  shares with their virtual utilization; for a resource: capacity, allocatable,
  allocated, free, node labels and every consumer (VMs via their launcher Pod).

## Four facts, never conflated

| Fact | Source | Shown as |
|---|---|---|
| Advertised resource | node `capacity` / `allocatable` (`nvidia.com/*`, KubeVirt permitted host devices) | "advertised GPU / MIG / shared GPU / HAMi share / passthrough / mediated vGPU / NVIDIA device" |
| Allocation | sum of scheduled, unfinished Pod requests | `ALLOC n/m`, "allocated to" — never utilization |
| Physical GPU | DCGM exporter series or HAMi node register, by UUID | "physical (DCGM / HAMi)" — an advertised count is never a physical GPU |
| Utilization | DCGM (physical: util, VRAM, temp, power; MIG instance util) · HAMi monitor (virtual: per-share util and memory) | `UTIL VRAM TEMP POWER`; HAMi values only on shares |

Missing values are `–` with the reason; stale values (exporter failing, or older
than three polls) are `~`; denied reads are "restricted". Nothing is estimated.

## Architecture (reuse)

- A GPU mode of the bounded LiveSource engine (`topology.NewGPULiveSource`):
  list/watch of nodes and Pods (plus KubeVirt VMIs when present, for VM
  attribution), node metrics, and one 15 s GPU poll. Workload collections are
  not read. No second engine.
- Same TUI membership, sidebar, cards, responsive layout, navigation, table
  (sort/filter/columns, shared with `:vms`) and details pattern.
- Branding unchanged: header "OpenKubes OK Fleet".

## Trusted exporters (owner decision: option A)

An exporter is never trusted by name. A DCGM exporter (or HAMi monitor) Pod is
scraped only if **all** hold:

1. **Namespace** — named by a GPU Operator installation (`ClusterPolicy`
   `status.namespace`, cluster-scoped, admin-created) or explicitly by the user
   (`--gpu-metrics-namespace NS`, repeatable, validated);
2. **Workload ownership** — controlled by a DaemonSet, running, scheduled;
3. **Label and name** — `app=nvidia-dcgm-exporter` or
   `app.kubernetes.io/name=dcgm-exporter` and a name containing `dcgm-exporter`
   (HAMi: `hami-device-plugin`);
4. **Endpoint identity** — the Pod declares the exporter port (9400; HAMi 9394);
   the request goes to that Pod and port through the API server proxy; series
   whose `Hostname` label names another host are rejected and counted.

Look-alike Pods elsewhere are counted ("outside trusted namespaces ignored"),
never read. A HAMi Pod allocation annotation (an ordinary, author-writable
annotation) counts only if the Pod requests a HAMi-scheduled resource and the
annotation names a GPU in the HAMi register of the Pod's own node; others are
reported as unverified. HAMi monitor usage is matched per container. DCGM VRAM
is shown only when both used and free memory are reported; temperature and
power carry the sample's freshness (`~` when stale).

## Security

Read-only, agentless. The watcher policy adds exactly: LIST of
`nvidia.com/v1 clusterpolicies`; GET of
`/api/v1/namespaces/<ns>/pods/http:<pod containing dcgm-exporter>:9400/proxy/metrics`
and `…/http:<pod containing hami-device-plugin>:9394/proxy/metrics` without a
query. Five DCGM series and three HAMi series are parsed; responses are capped
at 8 MiB and 64 KiB per line. No exec (`nvidia-smi`), no GPU or device-plugin
configuration, no installation. RBAC: [`ok-fleet-gpu-readonly-rbac.yaml`](ok-fleet-gpu-readonly-rbac.yaml).

## Capabilities: live-qualified versus simulated

| Capability | ok-infra today (discovery 2026-12-19) | Qualified by |
|---|---|---|
| Advertised `nvidia.com/gpu`, allocation, consumer Pod | 1 GPU on `ok-gpu`, allocated to `ai-services/ollama` | live acceptance (pending approval) + tests |
| Host CPU/memory beside GPUs | yes | live + tests |
| Clusters/hosts without GPUs | ok-ai, ok-mgmt, ok-shared | live + tests |
| DCGM physical utilization, VRAM, temperature, power, UUID, model | not deployed (owner coordinates with Codex) | **simulated** fixtures; live once DCGM is deployed and approved |
| Trusted-exporter discovery and rejection of look-alikes / foreign hosts | — | **simulated** fixtures |
| GPU feature-discovery labels (product, memory, replicas) | not present | **simulated** |
| Time-slicing (`replicas`, `nvidia.com/gpu.shared`) | not configured | **simulated** |
| MIG resources and MIG instance utilization | MIG disabled | **simulated** |
| HAMi register, shares, virtual utilization, forged annotations | not installed | **simulated** |
| KubeVirt GPU passthrough / mediated vGPU, VM attribution | not configured | **simulated** |
| Missing, stale, restricted metrics | — | **simulated** |

## Qualification (offline)

`internal/kube/kubevirt_test.go` (exporter policy matrix),
`internal/topology/gpu_test.go` (inventory, allocation, modes, passthrough,
HAMi verification and legacy format, DCGM parsing, MIG, identity rejection,
trust anchors, stale/restricted, goroutine run without GPUs or KubeVirt),
`internal/tui/gpu_view_test.go` (separation of facts in the topology, 1/2/3/4/10
clusters at 40–300 columns, navigation and details per kind, table sort/filter,
explicit missing/stale/restricted, commands, titles, branding),
`fleetcli/run_test.go` (validated `--gpu-metrics-namespace`). All v1.0.1 tests
unchanged.
