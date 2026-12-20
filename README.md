<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/hero-light.svg">
    <img alt="OpenKubes Fleet — One Terminal. Any Cluster. See your fleet in motion. Kubernetes, Virtual Machines, GPUs, AI. Observe. Understand. Operate. An open-source project by Kubernauts GmbH." src="docs/assets/hero-light.png" width="100%">
  </picture>
</p>

<p align="center">
  <img alt="Animated demo of ok2: fleet overview, live Kubernetes topology, VM topology, GPU topology, diagnostics, AI consent and interpretation, and the operator shell" src="docs/assets/demo/ok2-demo.gif" width="100%">
</p>
<p align="center"><sub>
  Recorded with the released <code>ok2</code> v1.2.0 binary against <b>simulated</b> fixture clusters on loopback — no real cluster.
  The AI answer comes from a local stub model. GPU views are <b>experimental</b>.
  <a href="docs/assets/demo/ok2-demo.mp4">MP4 version</a> · <a href="scripts/demo/README.md">How the demo is recorded</a>
</sub></p>

## Download & Install

Prebuilt, reproducible `ok2` v1.2.0 binaries — no build from source needed. Every file is listed in a [`SHA256SUMS`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/SHA256SUMS) manifest with a keyless [Sigstore signature](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/SHA256SUMS.sigstore.json). [All v1.2.0 release assets](https://github.com/openkubes/ok-fleet/releases/tag/v1.2.0)

| Platform | Download |
| --- | --- |
| macOS Apple Silicon | [`ok2-v1.2.0-darwin-arm64.tar.gz`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/ok2-v1.2.0-darwin-arm64.tar.gz) |
| macOS Intel | [`ok2-v1.2.0-darwin-amd64.tar.gz`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/ok2-v1.2.0-darwin-amd64.tar.gz) |
| Linux AMD64 | [`ok2-v1.2.0-linux-amd64.tar.gz`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/ok2-v1.2.0-linux-amd64.tar.gz) |
| Linux ARM64 | [`ok2-v1.2.0-linux-arm64.tar.gz`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/ok2-v1.2.0-linux-arm64.tar.gz) |
| Debian, Ubuntu (DEB) | [`ok-fleet_1.2.0_amd64.deb`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/ok-fleet_1.2.0_amd64.deb) · [`ok-fleet_1.2.0_arm64.deb`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/ok-fleet_1.2.0_arm64.deb) |
| Fedora, RHEL (RPM) | [`ok-fleet-1.2.0-1.x86_64.rpm`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/ok-fleet-1.2.0-1.x86_64.rpm) · [`ok-fleet-1.2.0-1.aarch64.rpm`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/ok-fleet-1.2.0-1.aarch64.rpm) |
| Verification | [`SHA256SUMS`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/SHA256SUMS) · [`SHA256SUMS.sigstore.json`](https://github.com/openkubes/ok-fleet/releases/download/v1.2.0/SHA256SUMS.sigstore.json) · CycloneDX SBOMs on the [release page](https://github.com/openkubes/ok-fleet/releases/tag/v1.2.0) |

**Homebrew** (macOS, Linux) — formula `ok-fleet`, command `ok2`:

```sh
brew tap openkubes/tap
brew trust openkubes/tap    # Homebrew 7 and later: allow formulae from this tap
brew install ok-fleet
```

Homebrew 7 refuses formulae from a third-party tap until you trust it ("untrusted tap"); `brew trust openkubes/tap` records that for this tap only (`brew untrust openkubes/tap` reverts it). Older Homebrew versions skip this step.

**Installer** (macOS, Linux, WSL2) — needs [`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/); verifies the signature and checksum, installs rootless into `~/.local/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/openkubes/ok-fleet/v1.2.0/install.sh | OK2_VERSION=v1.2.0 sh
```

**Manual download and verification** (example: Linux AMD64; on macOS use `shasum -a 256` for `sha256sum`):

```sh
base=https://github.com/openkubes/ok-fleet/releases/download/v1.2.0
curl -fsSL -O "$base/ok2-v1.2.0-linux-amd64.tar.gz" -O "$base/SHA256SUMS" -O "$base/SHA256SUMS.sigstore.json"
cosign verify-blob --bundle SHA256SUMS.sigstore.json SHA256SUMS \
  --certificate-identity https://github.com/openkubes/ok-fleet/.github/workflows/release.yml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
grep -qx "$(sha256sum ok2-v1.2.0-linux-amd64.tar.gz | cut -d' ' -f1)  archives/ok2-v1.2.0-linux-amd64.tar.gz" SHA256SUMS \
  && echo "checksum OK" || echo "CHECKSUM MISMATCH - do not install"
tar -xzf ok2-v1.2.0-linux-amd64.tar.gz
mkdir -p ~/.local/bin && install -m 0755 ok2/ok2 ~/.local/bin/ok2
```

For DEB/RPM, check the package the same way (manifest entry `packages/<file>`), then `sudo dpkg -i ok-fleet_1.2.0_amd64.deb` or `sudo rpm -i ok-fleet-1.2.0-1.x86_64.rpm`. With a clone of this repository, `sh scripts/release/verify.sh <download-dir>` checks the signature and every downloaded file at once.

**macOS:** the binaries are not Apple Developer ID signed or notarized yet (Apple silicon: ad-hoc signature; Intel: unsigned). Homebrew, the installer and `curl` downloads run normally; an archive downloaded with a web browser is quarantined by Gatekeeper — verify it, then `xattr -d com.apple.quarantine ok2/ok2`. Details: [Verifying releases and macOS](docs/release/VERIFYING-AND-MACOS.md).

**Quick start:**

```sh
ok2 --help                              # usage
ok2                                     # opens with your current kubeconfig context
ok2 config init                         # optional: a persistent fleet of clusters
ok2 config add --auto-connect prod ~/.kube/prod.yaml
```

**Troubleshooting:** if `ok2` still runs a different build after installing, an earlier `ok2` (for example `~/.local/bin/ok2` from the installer, or a self-built binary) comes first on your `PATH`. `which -a ok2` lists every copy in order; remove the one you no longer want, or put the directory you want first (for Homebrew: `$(brew --prefix)/bin`), then run `hash -r`. `ok2 --help` must come from the copy you expect.

In the terminal: `o` fleet overview · `:topology` · `:vms` · `:gpus` · `:diagnose` · `!` operator shell · `?` help · `q` quit. OpenKubes Fleet only reads your clusters.

# OpenKubes Fleet

One Terminal. Any Cluster. See your fleet in motion.

OpenKubes Fleet (CLI `ok2`, in the terminal "OpenKubes OK Fleet") is a terminal interface for Kubernetes fleets. It opens Pods from the active kubeconfig context, keeps fleet connection and health in a persistent sidebar, shows the live topology of every connected cluster, its KubeVirt virtual machines and GPUs, explains problems with evidence-based diagnostics, and lets you inspect workloads, stream logs, review events and start a Pod or Service port forward. It is a single standalone binary (`ok2`): no agent, no server component, no cluster-side install. It reads your clusters read-only.

v1.2.0 is the first public release (Apache-2.0, published by Kubernauts GmbH). Some capabilities are **experimental** — see [Capability maturity](docs/release/CAPABILITY-MATURITY.md) before relying on them. [Release notes](docs/release/RELEASE-NOTES-v1.2.0.md) · [Product specification](docs/discovery/00-PRODUCT-SPECIFICATION.md) · [Architecture](docs/discovery/02-ADR-001-ARCHITECTURE.md) · [Live topology ADR](docs/run-7/02-ADR-002-LIVESOURCE-WATCHES.md)

## Work in the terminal

After [building](#build-and-verify), run the binary from the shell that holds your Kubernetes context.

```sh
./bin/ok2
# Or choose an existing fleet configuration.
./bin/ok2 --config ./fleet.yaml
```

The header shows the selected target, resource and namespace. The left pane lists cluster health, and the right pane shows the selected resource view. The highlighted indicator shows which pane has focus. The footer lists the keys available in the current view.

| Task | Keys |
| --- | --- |
| Switch between the fleet sidebar and the resource pane | Tab, then the arrow keys to select a cluster or resource |
| Choose a namespace | `n`, type its name, then Enter |
| Open Pods from a Namespace row or its details | `x` |
| Find a view or action by name | `:` opens the command palette |
| Review configured fleet targets | `:config` |
| See the live topology of connected clusters | `:topology` (alias `:topology-live`) |
| Explore a simulated topology without a cluster | `:demo` (alias `:topology-demo`) |
| Give the resource view the full terminal width | `f` in the resource explorer |
| Open contextual help or go back | `?` or Esc |
| Exit | `q` or Ctrl+C |

To follow a workload, select its namespace, highlight the Pod, then press `l` and Enter. In the log view, `f` toggles follow mode, `/` filters the buffered lines and `p` pauses scrolling. Use Left and Right in a resource table to reach columns outside the viewport. The interface adapts when you resize the terminal and supports light, dark and monochrome display.


## Build and verify

Use Go 1.27.5 and Python 3 on macOS or Linux.

```sh
sh scripts/verify.sh
mkdir -p bin
go build -trimpath -o bin/ok2 ./cmd/fleet
```

The test suite generates its own kubeconfigs and loopback TLS servers. The executable name is chosen at build time with `-o`. The presentation name defaults to `OK Fleet` and can be set with the Go linker variable `main.productName`.

For an isolated end-to-end run and terminal PNG captures, use Python 3.12, OpenSSL and a local monospace TrueType font.

```sh
capture=$(mktemp -d /tmp/ok2-ux.XXXXXX)
font=/System/Library/Fonts/Menlo.ttc
python3.12 -m venv "$capture/venv"
"$capture/venv/bin/python" -m pip install -r scripts/ux-requirements.txt
python3 scripts/bounded.py 230 "$capture/venv/bin/python" scripts/capture-ux.py \
  --binary bin/ok2 --output "$capture/terminal" --font "$font"

OK2_CAPTURE_BINARY="$PWD/bin/ok2" OK2_CAPTURE_OUTPUT="$capture/forwarding" \
OK2_CAPTURE_PYTHON="$capture/venv/bin/python" OK2_CAPTURE_FONT="$font" \
  go test -race -count=1 -timeout 55s -run TestCaptureNativeForwarding -v ./internal/forwarding
```

On Linux set `font` to an installed path, such as `/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf`.

## Persistent fleet configuration

OK Fleet reads `~/.config/ok2/config.yaml` on startup, or the file selected by `--config FILE`. A missing default file leaves shell-based discovery available. A missing explicit file or invalid configuration is reported before starting any sessions.

```yaml
version: 1
active: lab
clusters:
  - name: lab
    kubeconfig: /path/to/lab.yaml
    autoConnect: true
  - name: staging
    kubeconfig: ./staging.yaml
    context: staging-reader
    autoConnect: true
```

A fleet entry selects exactly one context from its own file. Omit `context` to use that file's current context. Use an absolute path, a path relative to the fleet file, or a path beginning with `~/`. The fleet file holds names, references and startup choices. The kubeconfig retains its credentials and current context.

An explicit `--kubeconfig` selection, or a nonempty `KUBECONFIG` list when using ambient sources, takes precedence for the foreground. Otherwise the fleet's `active` entry takes precedence. Without `active`, the first usable auto-connect entry supplies the foreground. If the fleet has entries and all are manual, choose a target with Enter. An empty fleet retains standard kubeconfig startup. A fleet's active choice is allowed to connect as the foreground even if its background auto-connect flag is off.

Targets with `autoConnect: true` use independent clients and enter the bounded monitor. The app preserves the 11-target monitor budget and four shared operation slots. The foreground is queued first at startup. Directory-only discoveries remain available for deliberate selection. A terminal session can reload the configuration with `r` in the `:config` view.

```sh
ok2 config init
ok2 config add --active --auto-connect lab "$HOME/.kube/lab.yaml"
ok2 config add --context staging-reader --auto-connect staging "$HOME/.kube/staging.yaml"
ok2 config list
ok2 config validate
ok2 config remove staging
```

Put `--config FILE` before `config` when editing a separate file. Validation resolves each reference and checks whether an isolated client can be prepared locally. It provides credential and TLS setup diagnostics without dialing the API. Remove edits the fleet file and clears its active choice if necessary. It leaves the referenced kubeconfig intact.

## Context explorer

OK Fleet opens Pods in the active context’s configured namespace using `KUBECONFIG` in listed order, or `~/.kube/config` when the variable is unset or empty. Repeatable `--kubeconfig FILE` and `--directory DIR` options replace ambient discovery. A kubeconfig environment export in the same shell applies when you launch the executable. The first configured file that declares a nonempty `current-context` supplies the name, and the first configured file that defines that name supplies the context. Cluster and user records come from that context’s own file.

Directory scans read immediate entries and add selectable contexts. A startup with only directory inputs, a missing current context or a blocked active configuration waits for selection. OK Fleet leaves kubeconfig files and their `current-context` values intact.

Set aliases with repeatable `--alias 'NAME=FILE#CONTEXT'` flags. A target label uses its first sorted alias, then a descriptive cluster name, context name, or kubeconfig filename. Generic names such as `default` fall through, so a file named `ok-infra.yaml` can display `ok-infra` even when its cluster and context are both named `default`. The last fallback is the configured API host. A row’s identity is its canonical source and its exact context name. The explorer marks duplicate names even when a filter displays only one of them.

Press `c` to open the context explorer, `/` to filter and Enter to connect to the highlighted source and open target health. Press `i` to see discovery issues. Press `r` in the explorer to rescan and reconnect to the configured active context. The app checks each connection’s source revision around API reads.

## Fleet dashboard

Use Tab to change focus and the arrow keys to highlight a target. Enter connects the highlighted target and opens its health view. Press `f` for fullscreen, `o` for fleet overview, `:` for the command palette, and `r` to retry the selected target. Previously opened targets stay in the fleet monitor until stopped from the palette, rescanned or closed. The dashboard counts discovered targets, connected targets with a recent successful API probe, and monitored targets with an active session. Target health explains incomplete readiness evidence, observed degradation and connection failures.

Each sidebar row shows two indicators: connection first, then health. Connection is `●` connected, `◌` connecting, `○` not connected or `×` failed. Health is `✓` healthy, `!` degraded, `…` pending or `×` failed, and reads `·` while the target is not connected, so health is never claimed without a connection. The selected target states its connection before its health.

Fleet Health reads cluster-scoped Nodes and Deployments across all namespaces. The explorer namespace applies only to resource browsing. The dashboard displays the `GET /version` probe, observed readiness and coverage separately. Deployment availability comes from the current observed generation. A successful empty Deployment list is complete, and ready Nodes with complete observations can still yield Healthy. Empty Nodes provide complete inventory with unknown operational health. A known not-ready Node or unavailable Deployment can show Degraded even when coverage is partial.

The cluster-wide Deployment list needs cluster-wide RBAC. Scoped explorer views retain their own RBAC outcomes. Target health shows the observation scope and distinguishes empty lists, denied reads, API unavailability, failed reads, page limits and stale evidence. Each health list uses a 250-object page limit and stops after four pages. Health refresh defaults to 30 seconds with per-target jitter, failure retries are capped at 60 seconds, and observations age out after 90 seconds. The scheduler allows four concurrent targets, with space reserved for the selected target.

Static tokens and client certificates with keys are supported. Secret file references must resolve to regular files beneath the source file's directory. HTTPS validation uses the system trust store or the explicitly configured CA. Redirects, proxies, exec-auth, basic authentication, legacy auth providers and impersonation are rejected or blocked. Native Kubernetes RBAC applies to every request, alongside the local read-only request policy.

## Live Topology

Run `:topology` to see every connected cluster at once, beside the persistent fleet sidebar. Clusters sit side by side when the terminal is wide enough and wrap onto further rows otherwise; each node card shows its full name, observed CPU and memory (or `n/a` without metrics-server), and one line per workload with its ready count and any pending, starting, failed or terminating Pods. Workloads are named after their owner, such as `coredns` for a Deployment, `cilium` for a DaemonSet or `kube-apiserver` for a static Pod, instead of revision hashes.

Live Topology follows the fleet: connect a target in the sidebar and it joins the view; stop monitoring it and its watches are released. It observes only what you connected, through the same credentials and read-only request policy as the rest of OK Fleet, using bounded list and watch requests. It never shows simulated data; with no cluster connected it says so and points to `:demo`.

| Task | Keys |
| --- | --- |
| Move between workloads | ↑ ↓ |
| Move between nodes | ← → |
| Page through the topology | PgUp PgDn |
| Jump to the first or last workload | Home End |
| List the Pods of the selected workload across its cluster | Enter, then Esc to return |
| Switch focus to the fleet sidebar, then connect or retry a target | Tab, then ↑ ↓, Enter, `r` |
| Toggle color and monochrome | `c` |
| Use the full terminal width | `f` |
| Return to the fleet overview | Esc |

The topology needs `get`, `list` and `watch` on Nodes, Pods, Services, Deployments, ReplicaSets and EndpointSlices, and `list` on Events; node utilization additionally needs `list` on `metrics.k8s.io` nodes. A facet the identity cannot read is shown as restricted, never as healthy. [Minimal read-only RBAC](docs/run-7/ok-fleet-topology-readonly-rbac.yaml)

## Virtual machines (KubeVirt)

Run `:vm-topology` to see the KubeVirt virtual machines of every connected cluster: each host with its CPU and memory, the VMs running on it with their state and guest CPU and memory, live migrations as `⇢ target` (each VM shown once), and stopped or unplaced VMs in their own card. Run `:vms` for the same VMs as a table with cluster, namespace, name, status, host, vCPUs, memory, guest CPU and memory, virt-launcher Pod usage and age. Press `v` to switch between the two and Enter for a VM's details.

KubeVirt is detected automatically; a cluster without it says *KubeVirt not detected*, and a cluster whose VMs the identity cannot read says *VM read restricted*. Guest CPU and memory come from KubeVirt's own virt-handler metrics through the API server Pod proxy; launcher Pod usage is always labelled as such and never shown as guest utilization. Stale values are marked `~`, unavailable ones `–`.

| Task | Keys |
| --- | --- |
| Move between VMs | ↑ ↓ |
| Move between hosts (topology) | ← → |
| Page, first or last VM | PgUp PgDn, Home End |
| VM details | Enter, then Esc to return |
| Switch table and topology | `v` |
| Filter, sort, scroll columns (table) | `/`, `s` (then `d` for direction), ← → |
| Return to the fleet overview | Esc |

The VM views need `get`, `list` and `watch` on Nodes, Pods, `kubevirt.io` VirtualMachines and VirtualMachineInstances, `list` on `kubevirt.io` KubeVirts, and `list` on `metrics.k8s.io` nodes and Pods. Guest metrics additionally need the optional elevated read `get pods/proxy` in the KubeVirt namespace. [Read-only RBAC](docs/run-8/ok-fleet-vm-readonly-rbac.yaml) · [Design and metric semantics](docs/run-8/00-KUBEVIRT-VM-VISIBILITY.md)

## GPUs (NVIDIA, HAMi) — experimental

> **Experimental.** GPU resources and allocations were reviewed on one cluster only; DCGM and HAMi telemetry, MIG, time-slicing and GPU passthrough are covered by simulated tests, not live clusters. See [Capability maturity](docs/release/CAPABILITY-MATURITY.md).

Run `:gpu-topology` to see the GPU hosts of every connected cluster: each host's advertised GPU resources (`nvidia.com/gpu`, MIG profiles, shared GPUs, HAMi shares, KubeVirt passthrough devices) with how much is allocated and to which Pods or VMs, and the physical GPUs identified by an NVIDIA DCGM exporter or HAMi with their measured utilization, VRAM, temperature and power. Run `:gpus` for the same items as a table; `v` switches, Enter opens details.

Advertised resources, allocations, physical GPUs and utilization are shown separately: an allocation is never shown as utilization, and a resource count is never shown as a physical GPU. Without DCGM or HAMi, OK Fleet shows resources and allocations only. DCGM and HAMi metrics are read only from exporters in a trusted namespace — one named by an NVIDIA GPU Operator `ClusterPolicy`, or one you pass with `--gpu-metrics-namespace NS` — that are owned by a DaemonSet and declare the exporter port; look-alikes elsewhere are ignored.

The GPU views need `get`, `list` and `watch` on Nodes and Pods, and `list` on `nvidia.com` ClusterPolicies; VM attribution uses the KubeVirt reads of the VM views. Exporter metrics additionally need the optional elevated read `get pods/proxy` in the exporter namespace. [Read-only RBAC](docs/run-9/ok-fleet-gpu-readonly-rbac.yaml) · [Design and capabilities](docs/run-9/00-GPU-VISIBILITY.md)

## Diagnostics

Run `:diagnose` for evidence-based findings across the connected fleet: nodes, workloads, Services, KubeVirt VMs and GPUs — including a tenant cluster's node correlated with the VM it runs on in another cluster. Every finding lists its observed evidence and read-only next steps (`kubectl get/describe/logs`) that you can copy with `1`–`9`; OK Fleet never runs them. What could not be observed is listed as a coverage gap, never as healthy.

An AI explanation is optional and off by default: `--ai-provider ollama --ai-model MODEL` (loopback only; reach an in-cluster Ollama through a port-forward) or `--ai-provider anthropic` (**experimental**: tested against a simulated API only; API key from `ANTHROPIC_API_KEY` or `--ai-key-env`). Press `a` on a finding to preview exactly what would be sent — by default with pseudonymized names (`--ai-share findings`); nothing is sent until you press Enter. Answers are marked unverified and checked for their evidence citations. [Design and data boundaries](docs/run-10/01-DIAGNOSTICS.md)

Press `!` (or run `:shell`) to open your local shell in the same terminal after a confirmation; exit it to return to the same view. That shell is a local operator session outside OK Fleet's read-only protection: commands you run there use your own credentials.

## Topology Demo

Run `:demo` to explore OK Fleet's topology without a Kubernetes cluster. Six simulated scenarios cover a healthy two-cluster fleet, a blue-green switch, a rolling update, a node drain, a restricted cluster and an event timeline. The view is labelled **DEMO — Simulation** and never contacts a cluster.

| Task | Keys |
| --- | --- |
| Play or pause | Space |
| Next or previous scenario | `]` `[` |
| Step one frame | → |
| Scroll | ↑ ↓ PgUp PgDn |
| Toggle color and monochrome | `c` |
| Return to the fleet overview | Esc |

## Resource explorer

Press `x` for Pods or open the command palette with `:`. Type `ns` for the namespace selector or press `n` directly. Search the API-returned names and press Enter to select one or **All Namespaces**. If the namespace list is forbidden or incomplete, type a known namespace to try a scoped read. The server checks authorization for that read. The scope follows you through Pods, Services, Deployments and Ingresses and is remembered separately for each context during the session.

| Command | View |
| --- | --- |
| `:ns` | Select a namespace |
| `:po` | Pods |
| `:svc` | Services |
| `:deploy` | Deployments |
| `:no` | Nodes |
| `:ing` | Ingresses |
| `:crd` | CRD definitions |

Use `[` and `]` to cycle resource types. In Node details, press `p` to open Pods scheduled on that node in the selected namespace. Select All Namespaces to see the node's authorized workloads across namespaces. Esc returns from the node-scoped list to Nodes. Tables show compact ages and details show exact UTC creation timestamps. Enter opens structured details. In the Namespaces list or details, press `x` to open Pods in that namespace. Pod details show app, init, sidecar and ephemeral containers and their current state, readiness and restarts. A forbidden list displays the authorization result. Use `r` to refresh, `?` for contextual help and Esc to return.

For an approved custom resource, provide `--allow-crd GROUP/VERSION/RESOURCE@namespaced` or `@cluster`. In a CRD detail, select a served version and press `v` to browse allowed instances. A custom-resource instance exposes only identity and creation time. If definitions are forbidden, configured groups can use their version discovery endpoints for a metadata-only catalog. Kubernetes RBAC must also grant each selected resource and scope.

## Metrics, sorting and filters

Pods and Nodes use the optional Kubernetes Metrics API. Pod CPU uses millicores. Node and fleet CPU use cores, and node and fleet memory use GiB. Service type, addresses and ports appear independently of ready EndpointSlice counts. A missing or denied endpoint list is displayed as unavailable. Pod ratios use the ratio of sums across currently running application containers and restartable init sidecars. One-shot init and ephemeral containers are separate in details. Pod-level budgets and overhead are shown separately from observed-container totals.

Press `m` to toggle the Pod operations and absolute metrics presets, or to switch the Nodes table to workload budgets. The node workload table aggregates declared effective requests and limits for visible, nonterminal assigned Pods, with init containers, sidecars, overhead and Pod-level budgets accounted for by the Kubernetes resource helper. Counts and budgets require a Pod list. Partial reads are marked. Node and extended resources show advertised allocatable and capacity values; GPU utilization requires its own telemetry. Press `s` for the sort column and `d` inside the sort menu to switch direction. Press `/` to filter by name, namespace or status, `p` for quick filters and `w` to toggle columns. Use `--near-limit` to set the threshold, which defaults to 90%. Filters and numeric ordering use normalized, unrounded values, and missing values always sort last. Use `[` and `]` in Pod details to select a container.

The dashboard weights node and fleet utilization by allocatable resources over matching observed nodes. Counts display reading coverage, and asterisks mark partial utilization. Metrics age out at 60 seconds. A tilde marks a displayed last-known value. Stale values are excluded from current numeric filters and fleet aggregation. Use the already scoped read-only session to refresh a resource view with `r`.

Operations columns retain CPU/request, CPU/limit, memory/request and memory/limit. Narrow terminals prioritize the ratios and keep the resource name pinned during horizontal scrolling. The selected sort column shows its direction. Ratio thresholds use exact values and can be set with `--utilization-warn` and `--utilization-critical` (defaults 70% and 90%). The table uses `!` for warning, `!!` for critical, `~` for stale, `N/A` for unavailable and `partial` for incomplete. Those markers remain visible in monochrome. Fleet Overview and Node, Pod and Container details share a responsive bar. It shows the full percentage even when the fill reaches the end. Use `--ascii` for ASCII bars and an ASCII OpenKubes signet. The bar's label identifies the denominator and its thresholds express utilization only.

The OpenKubes Cube appears at the right of the header in larger terminals. Use `--no-branding` to hide the signet.

## Interactive operations

| Action | Workflow |
| --- | --- |
| Pod logs | Select a Pod and press `l` or run `:logs`. Choose a container with `[` and `]`. Enter starts the stream. `v` selects previous logs, `f` toggles follow and `t` selects timestamps before starting. Use `p` to hold the viewport and `/` to filter it. `--log-tail` sets the requested tail, from 1 to 10,000 lines. The viewport retains at most 1,024 lines. |
| Events | `:events` uses the selected namespace. `a` switches to cluster-wide coverage when authorized. From a selected resource, `e` scopes by UID. `w` filters warnings, `s` cycles sort order and `/` filters text. |
| Describe | Press `d` on a resource. The view shows reported conditions, container restart and termination details, and events for the resource UID. For a Pod, `l` opens logs. |
| Port forwarding | On a Pod or Service, open `:forward`. Select a port or resolved Service-to-Pod mapping. Tab edits the local port, where 0 allocates a free port, and the Pod remote port. Enter reviews the target. A second Enter starts it. |
| Port forward manager | Open `:pf`. Use the arrows to select a session and `x` to stop it. Press `X` twice to stop all sessions. Exiting OK Fleet closes all listeners. |

Forwards bind to IPv4 loopback and use the Kubernetes Pod WebSocket streaming endpoint. Each forward requires the API server's authorization and stays tied to the selected context, namespace and Pod identity. The resource transport continues to enforce its GET-only policy. [Transport design and session lifecycle](docs/discovery/04-PORT-FORWARDING-PROPOSAL.md) · [Kubernetes port-forward authorization](https://kubernetes.io/docs/tasks/access-application-cluster/port-forward-access-application-cluster/)

The standalone command delegates to `fleetcli.Run`, which accepts a context and terminal streams and has no OpenKubes Runtime dependency. This is the shared entry point for a future `ok fleet` dispatcher. Reproducible builds, packages, SBOMs, signing and distribution are prepared in [release engineering](docs/release/RUN-7-RELEASE-READINESS.md); publication requires the owner's explicit authorization.
