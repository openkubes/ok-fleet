# OK Fleet · Run 4

One Terminal. Any Cluster.

This private working build delivers context discovery, a persistent fleet sidebar, and read-only fleet health starting with the active Kubernetes context. [Product specification](docs/discovery/00-PRODUCT-SPECIFICATION.md) · [Architecture](docs/discovery/02-ADR-001-ARCHITECTURE.md) · [Acceptance matrix](docs/discovery/03-MVP-CONTRACT.md)

## Build and verify

Use Go 1.27.5 and Python 3 on macOS or Linux.

```sh
sh scripts/verify.sh
mkdir -p bin
go build -trimpath -o bin/okf ./cmd/fleet
```

The test suite generates its own kubeconfigs and loopback TLS servers. The executable name is chosen at build time with `-o`. The presentation name defaults to `OK Fleet` and can be set with the Go linker variable `main.productName`.

For an isolated end-to-end run and terminal PNG captures, use Python 3.12, OpenSSL and a local monospace TrueType font.

```sh
python3.12 -m venv /tmp/okf-ux-env
/tmp/okf-ux-env/bin/python -m pip install -r scripts/ux-requirements.txt
python3 scripts/bounded.py 60 /tmp/okf-ux-env/bin/python scripts/capture-ux.py \
  --binary bin/okf --output /tmp/okf-ux --font /System/Library/Fonts/Menlo.ttc
```

On Linux set `--font` to an installed path, such as `/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf`.

## Context explorer

OK Fleet starts on the active context from `KUBECONFIG` in listed order, or `~/.kube/config` when the variable is unset or empty. Repeatable `--kubeconfig FILE` and `--directory DIR` options replace ambient discovery. The first configured file that declares a nonempty `current-context` supplies the name, and the first configured file that defines that name supplies the context. Cluster and user records come from that context’s own file.

Directory scans read immediate entries and add selectable contexts. A startup with only directory inputs, a missing current context or a blocked active configuration waits for selection. OK Fleet leaves kubeconfig files and their `current-context` values intact.

Set aliases with repeatable `--alias 'NAME=FILE#CONTEXT'` flags. A row’s identity is its canonical source and its exact context name. The explorer marks duplicate names even when a filter displays only one of them.

Press `c` to open the context explorer, `/` to filter and Enter to connect to the highlighted source and open target health. Press `i` to see discovery issues. Press `r` in the explorer to rescan and reconnect to the configured active context. The app checks each connection’s source revision around API reads.

## Fleet dashboard

Use Tab to change focus and the arrow keys to highlight a target. Enter connects the highlighted target and opens its health view. Press `f` for fullscreen, `o` for fleet overview, `:` for the command palette, and `r` to retry the selected target. Previously connected targets stay in the fleet monitor until stopped from the palette, rescanned or closed.

For each connected target, the app polls its configured HTTPS origin and API prefix for `GET /version`, a paginated Node list and a paginated Deployment list in the context namespace. Each list uses a 250-object page limit and stops after four pages. API state, health, completeness and age are distinct. Node Ready conditions and Deployment available replicas drive health. Scaled-to-zero deployments count toward coverage and older observed generations are unknown. Refresh defaults to 30 seconds with per-target jitter, failure retries are capped at 60 seconds, and observations age out after 90 seconds. The scheduler allows four concurrent targets, with space reserved for the selected target.

Static tokens and client certificates with keys are supported. Secret file references must resolve to regular files beneath the source file's directory. HTTPS validation uses the system trust store or the explicitly configured CA. Redirects, proxies, exec-auth, basic authentication, legacy auth providers and impersonation are rejected or blocked. Native Kubernetes RBAC applies to every request, alongside the local read-only request policy.

## Resource explorer

Press `x` to browse Pods, or select a resource in the command palette. Use `[` and `]` for Pods, Nodes, Deployments, Services, Namespaces and CRDs. Enter opens structured details. Pod details show app, init, sidecar and ephemeral containers and their current state, readiness and restarts. Press `n` in a namespaced view to enter a namespace. A blank entry requests all namespaces. A forbidden list remains visible as a forbidden result. Use `r` to refresh and Esc to return.

For an approved custom resource, provide `--allow-crd GROUP/VERSION/RESOURCE@namespaced` or `@cluster`. In a CRD detail, select a served version and press `v` to browse allowed instances. A custom-resource instance exposes only identity and creation time. If definitions are forbidden, configured groups can use their version discovery endpoints for a metadata-only catalog. Kubernetes RBAC must also grant each selected resource and scope.

## Metrics, sorting and filters

Pods and Nodes use the optional Kubernetes Metrics API. CPU is displayed in millicores and memory working set in Mi/Gi. Pod ratios use the ratio of sums across currently running application containers and restartable init sidecars. One-shot init and ephemeral containers are separate in details. Pod-level budgets and overhead are shown separately from observed-container totals.

Press `m` to toggle the Pod operations and absolute metrics presets. Press `s` for the sort column and `d` inside the sort menu to switch direction. Press `/` to filter by name, namespace or status, `p` for quick filters and `w` to toggle columns. Use `--near-limit` to set the threshold, which defaults to 90%. Filters and numeric ordering use normalized, unrounded values, and missing values always sort last. Use `[` and `]` in Pod details to select a container.

The dashboard weights node and fleet utilization by allocatable resources over matching observed nodes. Counts display reading coverage, and asterisks mark partial utilization. Metrics age out at 60 seconds. A tilde marks a displayed last-known value. Stale values are excluded from current numeric filters and fleet aggregation. Use the already scoped read-only session to refresh a resource view with `r`.
