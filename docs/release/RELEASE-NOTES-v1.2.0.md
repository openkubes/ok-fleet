# OK Fleet v1.2.0 — release notes

**One Terminal. Any Cluster. See your fleet in motion.**

The first public release of OK Fleet: a standalone, read-only terminal for
Kubernetes fleets, published by Kubernauts GmbH under Apache-2.0. Product: OK
Fleet · CLI: `ok2` · header "OpenKubes OK Fleet". Earlier internal milestones
(v1.0.0, v1.0.1, v1.1.0) were not published; their features are included here.

## Highlights

- **Fleet:** kubeconfig discovery, persistent fleet configuration, context
  explorer, fleet dashboard and health, connection and health indicators.
- **Resources:** Pods, Services, Deployments, Nodes, Ingresses, CRDs, namespaces,
  metrics with sorting and filters, logs, events, describe, Pod and Service port
  forwarding.
- **Live Topology** (`:topology`) of every connected cluster and a **Topology
  Demo** (`:demo`) that needs no cluster.
- **Virtual machines** (`:vms`, `:vm-topology`): KubeVirt VMs, placement, live
  migration, guest CPU and memory from virt-handler (optional `pods/proxy`).
- **GPUs** (`:gpus`, `:gpu-topology`) — *experimental*: advertised resources,
  allocations and consumers; optional DCGM and HAMi metrics from trusted
  exporters only.
- **Diagnostics** (`:diagnose`): evidence-based findings with read-only, copyable
  next steps; optional AI explanation via local Ollama (loopback) or Anthropic
  (*experimental*), with a preview of the exact payload, pseudonymized names by
  default and nothing sent before Enter.
- **Operator shell** (`!` or `:shell`): your local shell in the same terminal,
  clearly outside OK Fleet's read-only boundary; exit returns to the same view.

## Security model

Read-only by design: a GET-only request policy with exact route allowlists,
static-token or client-certificate credentials only (no exec plugins), TLS
verification, bounded reads. No cluster-side component, no telemetry. AI data
leaves the workstation only to the provider you configure, after you confirm
the previewed payload.

## Artifacts and verification

`ok2-v1.2.0-{darwin,linux}-{arm64,amd64}.tar.gz`, `ok-fleet_1.2.0_{amd64,arm64}.deb`,
`ok-fleet-1.2.0-1.{x86_64,aarch64}.rpm`, CycloneDX SBOMs, `SHA256SUMS`,
`SHA256SUMS.sigstore.json` (keyless cosign) and build-provenance attestations;
Homebrew formula `ok-fleet`. Reproducible builds; 13/13 vulnerability scans clean
at qualification. See [Verifying releases and macOS](VERIFYING-AND-MACOS.md).

## Known limitations

- macOS binaries are ad-hoc signed (arm64) or unsigned (amd64) and not
  notarized; browser downloads need verification and removal of the quarantine
  attribute.
- Experimental capabilities are listed in [Capability maturity](CAPABILITY-MATURITY.md).
- Native Windows is unsupported; WSL2 uses the Linux build (not exercised).
- `ok2 --help` shows the short tagline and no version.
