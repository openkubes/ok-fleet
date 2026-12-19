# OK Fleet v1.0.1 — release notes

**One Terminal. Any Cluster. See your fleet in motion.**

OK Fleet v1.0.1 adds agentless, read-only visibility of KubeVirt virtual machines.
Product: OK Fleet · CLI: `ok2` · License: Apache-2.0.

Application baseline: `8c7b300` (accepted Run 8 application `d0620a0`, release
tooling removed). Standalone and agentless: a single binary, no cluster-side
component, no Prometheus required.

## New

- **VM Topology** (`:vm-topology`) — the KubeVirt hosts of every connected
  cluster side by side, with host CPU and memory, the VMs placed on each host
  with their state and guest CPU and memory, live migrations as `⇢ target` (each
  VM shown once), and stopped or unplaced VMs in their own card. Same responsive
  layout and keys as Live Topology.
- **Virtual Machines** (`:vms`, alias `:vm`) — every VM as a table: cluster,
  namespace, name, status, host, vCPUs, memory, guest CPU and memory,
  virt-launcher Pod usage and age; filter (`/`), sort (`s`), column scrolling
  (← →); `v` switches to the topology.
- **VM details** (Enter) — lifecycle, placement (host, migration, launcher Pod,
  UIDs), configuration, guest utilization, launcher usage and host utilization,
  each labelled with its source and freshness.
- **Header** — the global TUI header now reads "OpenKubes OK Fleet" in every
  view; the CLI `ok2`, the product name, the tagline and the signet are unchanged.
- **Automatic discovery** — clusters without KubeVirt show *KubeVirt not
  detected*; unreadable VMs show *VM read restricted*; neither affects the
  cluster's health.

## Metrics

Guest CPU (vCPU time / configured vCPUs) and guest memory (in use / total, from
balloon statistics) come from KubeVirt's own virt-handler metrics through the API
server Pod proxy. Launcher Pod usage (metrics.k8s.io) is always labelled as such
and never shown as guest utilization. Stale values are marked `~`, unavailable
ones `–`; nothing is estimated.

## Access

Read-only: `get, list, watch` on Nodes, Pods, `kubevirt.io` VirtualMachines and
VirtualMachineInstances; `get, list` on `kubevirt.io` KubeVirts and
`metrics.k8s.io` nodes and Pods. Guest metrics additionally need the optional
elevated read `get pods/proxy` in the KubeVirt namespace. Manifest:
[`ok-fleet-vm-readonly-rbac.yaml`](ok-fleet-vm-readonly-rbac.yaml). No VM can be
created, deleted, started, stopped, migrated or opened (console/VNC) by ok2.

## Unchanged

All v1.0.0 functionality — Live Topology, Topology Demo, fleet sidebar, context
explorer, dashboard, resource explorer, metrics, logs, events, describe and port
forwarding — with its regression tests; credential trust model (ADR-001) and the
GET-only request policy, extended by exact routes only.

## Known limitations

- Guest CPU needs two samples (about 15 s) after opening a view; KubeVirt reports
  vCPU time in whole seconds, so short-window CPU is accurate to a few percent.
- Guest memory needs the VM's balloon statistics; without them it is `–`.
- Live acceptance covered one KubeVirt cluster with two hosts; live migration and
  multiple KubeVirt clusters are verified with automated tests, not live.
- macOS binaries are not yet Developer-ID signed or notarized (as for v1.0.0).

## Next

v1.1.0: Stern-inspired multi-Pod live logs.
