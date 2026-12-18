# OK Fleet — personal acceptance guide (Run 6 candidate)

A short, concrete path to accept the candidate on your own fleet before any
public release. OK Fleet is standalone — no OpenKubes Runtime needed.

## 1. Build the candidate (go1.27.5 builder)

```sh
git switch run-6/release-engineering     # worktree branch off 0da273f
go mod download
scripts/release/qualify.sh v0.1.0-rc1     # or your chosen version
# → out/run-6-<run-id>/release/{bin,archives,sbom,packages}/ + SHA256SUMS
#   out/run-6-<run-id>/run-manifest.json  (overall=PASS expected)
```

Check `run-manifest.json`: `overall=PASS`, every step PASS (SKIP only if a tool
is missing on the builder), `missing_provenance` empty.

## 2. Install rootless and smoke-test

```sh
tar -xzf out/run-6-*/release/archives/ok2-*-$(go env GOOS)-$(go env GOARCH).tar.gz
install -m0755 ok2 ~/.local/bin/ok2
ok2 --help          # prints: OK Fleet · One Terminal. Any Cluster.
```

## 3. Accept against your fleet (loopback-free, real clusters, read-only)

Launch `ok2` against your four-cluster fleet (ok-infra, ok-ai, ok-mgmt,
ok-shared) and confirm the interactive workflows the Run 5 gate left open for
live acceptance:

- fleet sidebar health + target health across all four contexts;
- resource explorer (Pods/Services/Deployments/Nodes/Ingresses/CRDs), namespace
  scoping, metrics/utilization;
- **live Pod logs**, **events**, **Describe**;
- **Pod and Service port forwarding** and the forward manager (`:pf`), then clean
  shutdown (`q`) closes all listeners.

All reads stay GET-only; forwarding is the only explicitly-initiated stream.
Nothing writes to a cluster or to your kubeconfig.

## 4. Linux / WSL2 install qualification (optional, pre-release)

```sh
# Linux, in the matching container with --network none:
scripts/release/install-qualify.sh out/run-6-*/release linux-amd64
# WSL2 (manual, on a real WSL2 Ubuntu): same script; or test the DEB:
sudo dpkg -i out/run-6-*/release/packages/ok-fleet_*_amd64.deb && ok2 --help && sudo dpkg -r ok-fleet
```

## 5. Hand back to release

Once accepted, the remaining steps are the owner-gated ones in
`RUN-6-RELEASE-READINESS.md §5` (license approval, naming, signing identities,
signed re-checksum, publication) — after Codex's review of this implementation.
