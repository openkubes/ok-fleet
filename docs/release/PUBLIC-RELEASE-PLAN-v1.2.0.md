# Plan — OK Fleet v1.2.0 as the first public open-source release (for approval)

Status: proposal, 2026-12-20. Nothing merged, signed, tagged or published.

## Assessment

Feasible without waiting for Apple, and **without changing the application or
the release tooling's code**:

- The gated workflow already supports `apple_signed=false` +
  `authorize_signing=true`: build-provenance attestation over archives and
  packages and a keyless cosign signature over `SHA256SUMS` (exact identity
  `…/release.yml@refs/heads/main`). Apple signing is a separate, later path.
- The application baseline `ddef0c1` and its qualification (`qualify.sh v1.2.0`
  PASS, 16/16 install, 13/13 vulnerability scans, SBOMs, notices for 74 modules)
  stay valid because only documentation changes — and documentation lives on
  `main`, not in the baseline the workflow builds.
- macOS: `darwin-arm64` carries the Go linker's **ad-hoc** signature (required on
  Apple silicon, present); `darwin-amd64` is unsigned. Installed with the
  installer (`curl … | sh`) or Homebrew, the binary carries no quarantine
  attribute and runs. An archive downloaded with a browser is quarantined and
  Gatekeeper blocks it; after `scripts/release/verify.sh` the user removes the
  attribute (`xattr -d com.apple.quarantine ok2`). This is documented, not
  hidden.

## Skipping public v1.0.0 and v1.0.1

v1.0.0 and v1.0.1 are never tagged or published. Their baselines (`77f067a`,
`8c7b300`), branches (`release/v1.0.1`, `run-7/*`, `run-8/*`, `run-9/*`) and all
engineering evidence are preserved. PR #9 is closed unmerged as superseded
(branch kept). `run-10/ai-diagnostics` contains Runs 8–10 and goes to `main`
through one integration PR; `release/v1.2.0` (based on `release/v1.0.1`) carries
the pins.

## Minimal changes (documentation only, on `main`)

1. README: v1.2.0; install (installer with `OK2_VERSION=v1.2.0`, Homebrew,
   DEB/RPM, archives); verification (`verify.sh`, cosign); **macOS Gatekeeper**
   section; **capability status** table (below).
2. `docs/release/RELEASE-NOTES-v1.2.0.md`: consolidated notes since the
   accepted Run 5 baseline (first public release).
3. SIGNING.md / OWNER-ACTIONS.md: Apple Developer ID and notarization deferred
   to a later release; ad-hoc status stated.

Not proposed: ad-hoc signing `darwin-amd64` (needs codesign/rcodesign in the
pipeline and a new reproducibility proof for little benefit).

## Capability status (to publish)

| Capability | Status |
|---|---|
| Fleet, contexts, dashboard, resources, logs, events, describe, port forward | qualified (Runs 5–7) |
| Live Topology, Topology Demo | live-qualified (Run 7) |
| KubeVirt VMs (`:vms`, `:vm-topology`), guest metrics via virt-handler | live-qualified (Run 8, ok-infra) |
| `:diagnose` findings, local Ollama explanation, operator shell | live-qualified (Run 10) |
| GPU views (`:gpus`, `:gpu-topology`) — resources and allocation | **experimental**: owner preview only, formal live acceptance deferred |
| DCGM and HAMi telemetry, MIG, time-slicing, GPU passthrough | **experimental**: simulated fixtures only |
| Anthropic provider | **experimental**: fake-server tests only |
| Cross-cluster node ↔ host VM correlation | **experimental**: fixtures only (no live trigger) |
| macOS signing | ad-hoc only; no Developer ID, not notarized |
| Native Windows | unsupported (WSL2 uses the Linux build, not exercised) |

## Identity and licensing

- License Apache-2.0 (`LICENSE`), `NOTICE`, `THIRD-PARTY-NOTICES.md` (74
  modules, all Apache-2.0/MIT/BSD) ship in every archive and package.
- **Decision needed:** copyright holder and package maintainer/vendor. Today:
  "Clouds Sky GmbH" with `info@cloudssky.com` (NOTICE, nfpm, formula). The Apple
  plan named Kubernauts GmbH; without Apple only this one choice is needed.
- Publisher: the GitHub organization `openkubes`; the signature identity is the
  release workflow on `main` (no personal key or identity).
- Going public publishes the full history: 120 commits on 18 branches, scanned
  clean for private IPs, key material and tokens (2026-12-20); commit author
  e-mail addresses become public.

## Installation verification

Before publication: build-only dispatch from `main` → binary digests equal the
pins; signing dispatch → `verify.sh` on the downloaded candidate; installer run
against the candidate served locally (`OK2_BASE_URL`) on macOS arm64 and Linux
containers; DEB/RPM install/upgrade/uninstall (already 16/16). After
publication: installer from GitHub on macOS and Linux, `brew install`,
`verify.sh` on downloaded assets, Gatekeeper behaviour of a browser download as
documented.

## Release gates (in order; each needs explicit owner authorization)

1. Publisher identity decision (copyright, maintainer, e-mail).
2. Approve this plan and the documentation PR.
3. Merge the integration PR (`run-10/ai-diagnostics`) and `release/v1.2.0`;
   close PR #9 unmerged.
4. Build-only dispatch from `main`; compare digests with the pins.
5. Make the repository public.
6. Signing dispatch (`authorize_signing=true`; public Rekor entry).
7. Tag `v1.2.0`; GitHub Release with archives, packages, SBOMs, `SHA256SUMS`,
   `SHA256SUMS.sigstore.json`, release notes.
8. Create `openkubes/homebrew-tap` (needed for `brew tap openkubes/tap`; it does
   not exist yet) and push the formula.
9. Post-publication verification; record evidence.

Later release: Apple Developer ID signing and notarization; live qualification
of the experimental capabilities.
