# OK Fleet v1.0.0 — release notes

**One Terminal. Any Cluster. See your fleet in motion.**

The first public release of OK Fleet. Product: OK Fleet · CLI: `ok2` · License: Apache-2.0.

Application baseline: `77f067aa` (accepted Run 7 application `50697507`, release
tooling removed). Standalone and agentless — a single binary, no cluster-side
component.

## Artifacts

`ok2-v1.0.0-{darwin,linux}-{arm64,amd64}.tar.gz`, `ok-fleet_1.0.0_{amd64,arm64}.deb`,
`ok-fleet-1.0.0-1.{x86_64,aarch64}.rpm`, CycloneDX SBOMs, `SHA256SUMS` with a keyless
cosign signature, and the Homebrew formula `ok-fleet` (version `1.0.0`). Install
commands: README → Install.

## New

- **Live Topology** (`:topology`, alias `:topology-live`) — every connected
  cluster at once, beside the fleet sidebar: nodes with full names and observed
  CPU/memory, workloads named after their owner (Deployment, DaemonSet,
  StatefulSet, static Pod) with ready counts and non-ready states, side by side
  when the terminal is wide enough and wrapping otherwise.
- **Pod drill-down** — Enter on a workload lists its Pods across the cluster with
  phase, readiness, node, revision and reason.
- **Navigation** — arrows between workloads, ← → between nodes, PgUp/PgDn,
  Home/End; Tab switches to the fleet sidebar.
- **Dynamic membership** — connecting a cluster in the sidebar adds it to the live
  view; stopping it releases its watches.
- **Topology Demo** (`:demo`, alias `:topology-demo`) — six simulated scenarios
  with playback controls, clearly labelled **DEMO — Simulation**, for users
  without a cluster. Live Topology never falls back to simulated data.
- **Fleet sidebar** — separate connection (`● ◌ ○ ×`) and health (`✓ ! … ×`, `·`
  when not connected) indicators.

## Unchanged

All Run 5 functionality — context explorer, fleet dashboard and health, resource
explorer, namespaces, metrics, logs, events, describe and port forwarding — with
its regression tests. Credential trust model (ADR-001): static tokens and client
certificates only; no exec-auth, proxies or impersonation; GET-only request
policy. Live Topology adds bounded, allowlisted list/watch reads (ADR-002).

## Access

Live Topology needs `get, list, watch` on nodes, pods, services, deployments,
replicasets, endpointslices and `list` on events; node utilization additionally
`list` on `metrics.k8s.io` nodes. Minimal role:
[`ok-fleet-topology-readonly-rbac.yaml`](ok-fleet-topology-readonly-rbac.yaml).
Pod logs and Pod metrics need `get pods/log` and `get, list metrics.k8s.io/pods`.

## Known limitations

- macOS binaries are not yet Developer-ID signed or notarized; Gatekeeper rejects
  them until the Apple step is completed (see release readiness).
- Live acceptance covered two clusters; layouts with more clusters are verified in
  simulation. Reconnect, RBAC rule-drop and endpoint correlation were not
  exercised live.
- API-server audit records were not available for the live acceptance.
- Windows is not supported natively; WSL2 uses the Linux artifacts (not exercised).
- `ok2 --help` shows the short tagline "One Terminal. Any Cluster."; the binary
  is frozen and carries no embedded version string.

## Next

v1.1.0 (Run 8): Stern-inspired multi-Pod live logs.
