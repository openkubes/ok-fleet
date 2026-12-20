# OK Fleet v1.0.1 — KubeVirt VM visibility

Status: accepted at `e331bef` and frozen at `d0620a0` (header branding) on
`run-8/kubevirt-vms` (from `main` `9445668`); release baseline `8c7b300`. Not merged, signed or published. v1.0.0
stays frozen. Multi-Pod live logs remain v1.1.0. See `STATUS.md`.

## What it adds

- `:vm-topology` — every connected cluster's KubeVirt hosts side by side, with
  host CPU and memory, the VMs placed on each host, their state and guest
  utilization, and a separate **not running** card for stopped and unplaced VMs.
  Same responsive renderer and keys as Live Topology (↑ ↓ VM, ← → host, PgUp
  PgDn, Home End, Enter details, `v` table).
- `:vms` (alias `:vm`) — the VM table: cluster, namespace, name, status, host,
  vCPUs, memory, guest CPU and memory, launcher CPU and memory, age. `/` filter,
  `s` sort menu (`d` direction), ← → columns, Enter details, `v` topology.
- VM details — lifecycle, placement (host, live migration, launcher Pod, UIDs),
  configuration, guest utilization, launcher usage and host utilization, each
  with its source and freshness.

Nothing is hardcoded: clusters, hosts and VMs come only from what is observed,
and any standard KubeVirt installation works (no OpenKubes, OK VM, Kubernautic
or agent dependency).

## Architecture (reuse, no second engine)

- The existing bounded LiveSource engine gets a VM mode
  (`topology.NewVMLiveSource`): it watches nodes, Pods, `kubevirt.io/v1`
  VirtualMachines and VirtualMachineInstances with the same list → watch →
  relist cycle, budgets and per-resource isolation. Workload collections are not
  read in VM mode; Live Topology is unchanged.
- **Discovery** is the read itself: 404 on `kubevirt.io/v1` → *KubeVirt not
  detected*, 403 → *VM read restricted*; retried with backoff, so a later
  installation or RBAC grant is picked up. KubeVirt never degrades the cluster's
  own health.
- **Identity**: a VM joins its VMI only through the VMI's VirtualMachine owner
  UID; a launcher Pod joins its VMI only through the Pod's owner UID. A VMI whose
  owner is not observed is shown as a standalone VMI, never merged by name.
- **Placement** is `VMI.status.nodeName`. A live migration
  (`status.migrationState` not completed or failed) keeps the VM once on its
  current host with `⇢ target`; the target launcher Pod and the target host's
  metrics are never counted for it.
- **Lifecycle**: deleted VMs leave with the watch `DELETED` event, or with the
  relist after a reconnect; created VMs appear with `ADDED`. Status is KubeVirt's
  own `printableStatus`, verbatim.
- The TUI reuses the live membership (`liveSet`), sidebar, card renderer,
  `joinColumns` wrapping, navigation, paging and selection following.

## Metrics semantics

| Shown as | Source | Meaning |
|---|---|---|
| Host `cpu` / `mem` | metrics.k8s.io nodes | node usage / allocatable |
| Configured vCPUs / memory | VMI status (running), VM template (stopped) | cores × sockets × threads; guest memory |
| Guest `CPU` | virt-handler `kubevirt_vmi_vcpu_seconds_total` | Δ vCPU time / (Δt × vCPUs) between two scrapes |
| Guest `MEM` | virt-handler `memory_available_bytes − memory_usable_bytes` | guest memory in use / guest memory (balloon statistics) |
| Host memory (RSS) | virt-handler `memory_resident_bytes` | VM process memory on the host (details only) |
| `L-CPU` / `L-MEM` | metrics.k8s.io Pods (`kubevirt.io=virt-launcher`) | launcher Pod usage — **not guest utilization** |

Guest metrics are fetched with `GET /api/v1/namespaces/<ns>/pods/https:<virt-handler-pod>:8443/proxy/metrics`
for each observed running virt-handler Pod (one per node) — only Pods in the
namespace of a KubeVirt installation (`kubevirt.io/v1` KubeVirt CR, LIST only),
labelled `kubevirt.io=virt-handler` and owned by the DaemonSet `virt-handler`,
so a look-alike Pod elsewhere is never read — every 15 s, capped at
8 MiB and 64 KiB per line; only five allowlisted series are parsed. No
Prometheus is installed or required.

Never fabricated: one sample gives no CPU rate; a counter reset, a changed set
of vCPU series or a stale or outdated previous sample gives no rate; a
failing virt-handler keeps its last values marked **stale** (`~`), aged out
after three intervals; missing balloon statistics leave memory unavailable
(`–`); a 403 marks the feed **restricted**; launcher usage never fills a guest
value.

## Security

Read-only. The watcher policy gains exactly: list/watch of `virtualmachines`
and `virtualmachineinstances`; LIST of `kubevirts`; LIST of `metrics.k8s.io` Pods only with the exact
selector `kubevirt.io=virt-launcher`; and GET of
`/api/v1/namespaces/<ns>/pods/https:virt-handler-<suffix>:8443/proxy/metrics`
with no query. Everything else stays denied, including migrations, KubeVirt
subresources (console, VNC, start, stop, migrate) and any other proxy path.
Credentials, TLS and the GET-only round-tripper are unchanged.

`pods/proxy` is an **optional elevated read**: RBAC cannot narrow it to one Pod,
port or path. See [`ok-fleet-vm-readonly-rbac.yaml`](ok-fleet-vm-readonly-rbac.yaml).

## Qualification

Automated: policy allow/deny matrix and scrape budgets (`internal/kube/kubevirt_test.go`);
decoding, UID correlation, stopped/standalone VMs, migration without double
counting, create/delete/relist, absent/restricted/syncing KubeVirt, metric
parsing, CPU rate, counter reset, stale/restricted/absent feeds, launcher
separation, goroutine-level discovery and leak-free stop
(`internal/topology/kubevirt_test.go`); rendering for 1, 2, 3, 4 and 10 clusters
at 40–300 columns, navigation, details, table sort/filter/columns, deleted,
created and migrated VMs, commands and titles (`internal/tui/vm_view_test.go`).
All v1.0.0 tests unchanged and green.

Live: read-only acceptance on ok-infra passed — see `02-LIVE-ACCEPTANCE.md`.
