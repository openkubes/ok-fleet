# Run 8 — live acceptance on ok-infra (2026-12-19)

Result: **PASS** — owner personal acceptance approved at `e331bef` (VM inventory,
VM topology, VM details). Evidence:
`~/Engineering-Evidence/ok-fleet/run-8-kubevirt-live/` (README.md there is the
authoritative record).

| Check | Result |
|---|---|
| Inventory before acceptance | KubeVirt v1.8.1; 18 VMs, 16 running on 2 hosts (4/12), 2 stopped; no migrations |
| Identity | temporary SA `kube-system/ok-fleet-vms`, 2 h token, isolated kubeconfig; owner-approved manifest incl. optional `pods/proxy` |
| Forbidden operations | denied server-side (`can-i --subresource`): VM create/delete/patch/update, migrations, console, VNC, start, stop, restart, migrate, pause, addvolume, secrets, exec, `pods/proxy` outside `kubevirt` |
| Placement, stopped VMs, details, table | correct against the live inventory |
| Guest metrics | independently recomputed from raw virt-handler scrapes: memory identical, CPU within a few points |
| Launcher usage | 16/16, labelled "not guest utilization" |
| Without `pods/proxy` | "VM metrics restricted" + reason; no guest values; the rest unaffected |
| No mutations | 34/34 VM+VMI objects unchanged by UID and generation; no concurrent external change observed |
| Cleanup | the five labelled acceptance objects deleted; isolated kubeconfig removed |

## Deviations and resolutions

1. **Kubeconfig isolation.** The first automated capture started the preview with
   the isolated fleet configuration but without `KUBECONFIG`, so ok2 also
   discovered `~/.kube/config`, whose `default` context is the owner's admin
   credential for ok-infra; the cluster appeared twice. The session was read-only
   (GET-only policy, no files written) and its captures were discarded.
   Resolution: every later run and the owner launch script set `KUBECONFIG` to the
   isolated kubeconfig only; all archived screens show only the acceptance
   identity. Lesson: an isolated acceptance needs both `--config` and `KUBECONFIG`.
2. **Token revocation check.** Seconds after the RBAC deletion the old token
   answered `Forbidden` (authenticated, no permissions), not `Unauthorized`; the
   API server's ServiceAccount lookup lagged the deletion, and the cleanup script
   had already removed the kubeconfig, so rejection could not be re-checked.
   Residual risk: none practical — the ServiceAccount is deleted, all permissions
   were gone, the token expired at 20:55:49Z and existed only in the removed
   scratch file. The archived cleanup script now retries until `Unauthorized`
   before removing the kubeconfig.
3. **`can-i` subresource syntax.** `can-i get virtualmachineinstances/console…`
   tests a VMI *named* `console…`; the authoritative `--subresource` checks are all
   denied.

## Acceptance-driven fixes

- `8071ed4` VM cards at least 48 columns: full VM names up to 30 columns.
- `e331bef` no unit after an unavailable launcher value.
- `3693f56` (independent review before acceptance): only genuine virt-handlers
  (KubeVirt installation namespace, DaemonSet `virt-handler`) are scraped; no CPU
  rate across outages or changed vCPU series.
