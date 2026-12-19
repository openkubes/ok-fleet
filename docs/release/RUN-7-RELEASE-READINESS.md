# OK Fleet — Run 7 release readiness

Status: **prepared, not released.** Nothing is merged, signed, published or made
public without the owner's explicit authorization.

## 1. Revisions

| Role | Commit | Ref |
|---|---|---|
| Accepted Run 7 application (owner acceptance at `9f2bd16` + final naming) | `50697507657d8dd7129c9996236b112eb8a7dd69` | `run-7/live-topology` |
| **Release application baseline** (`app_sha`) — the accepted commit with only the release-tooling overlay paths removed; application source identical | `77f067aa5038e10f98cae4c89ec156f823bd40cb` | `run-7/app-ok2-baseline` |
| Release tooling pinned to that baseline (`tooling_sha` candidate; on `main` after merge) | `6cec60a9670ff5308c096f3ff3d964362f2b1687` | `run-7/live-topology` |

The Run 6 workflow overlays `scripts/`, `packaging/`, licence/notice files and
`install.sh` onto the frozen application tree and fails closed if that dirties
it. The Run 7 branch inherited the tooling from `main`, so — exactly like the Run 6
pure application baseline `78e71446` — the release baseline omits those paths.

## 2. Application baseline digests

Pinned in `scripts/release/baseline-digests.txt`; `build.sh` fails closed on any
difference. Reproduced byte-identically on macOS (darwin/arm64 host) and in the
digest-pinned `golang@sha256:d4287285…ed8f` linux/arm64 container, from different
source paths, go1.27.5, `-trimpath -buildvcs=true`, `CGO_ENABLED=0`,
`GOAMD64=v1`, `GOARM64=v8.0`.

| Platform | Run 7 (active) `77f067aa` | Run 6 (retired) `78e71446` | Run 5 (retired) `0da273f` |
|---|---|---|---|
| darwin-arm64 | `6749146659ad5e1f9618f5136363758ed64a40df7b2427269faacd6297342b43` | `8973dbc9eb5122e806cb1dcb95f55c74cfd9523b9404d67805112bd9950da75c` | `d7ae74a6f1909ca444d8cccea0d38f30aceb8cd498bf1881238582298fd205c5` |
| darwin-amd64 | `2cad9a26eb267416efe816fe77d9ce97af90b97f44f6450fc3c9e8dc7421d0a4` | `d27218e0807f60c901dbcea22de79f49af638183ea1adb1f732e0cf5b7269834` | `f2d5249303d6e8d601d43f750217fe27d7dd2778f788f989f0cc884b5ddcfc5a` |
| linux-arm64 | `a61190aadcb597baeb16261a0ec3e5c670a23feeb21e7fec14142542699dd4d2` | `55a6cacb681ae1c3030e5fa20254819938e6b09f5b25b317c0fd7d560a6c78fd` | `c8550366c461cc7e17b9fcd7ef7cfa4f3338fb5dfc1c1acbeda2d8b57857417d` |
| linux-amd64 | `f51df11ab91a07c2bf875ab5cda6249a6e1a4355ea6568fe25291119c734a047` | `0885389f586cfb16caa9ac9261d5e6724644ee51c0d1a392bc93bc120e2a0a65` | `6cbde55ead10550de65c1f18688fbbfe3c583cc3c33e5020ff4dc1938e5485ae` |

## 3. Release qualification (`qualify.sh 0.0.0-run7.77f067a`)

Run `20261219T013836Z`, app `77f067aa` + tooling `6cec60a` overlaid (tree clean),
in the pinned linux/arm64 golang container. Evidence:
`~/Engineering-Evidence/ok-fleet/run-7-release/qualify-20261219T013836Z/`.

| Step | Result |
|---|---|
| toolchain (go1.27.5) | PASS |
| build — byte-identical to the pinned digests, 4 platforms | PASS |
| third-party notices — dependencies unchanged since Run 5 (`go.mod`/`go.sum` diff: 0 lines) | PASS |
| archives (tar.gz, LICENSE/NOTICE/notices) | PASS |
| SBOM (CycloneDX, 4 platforms) | PASS |
| govulncheck (live DB; source, package, module, binary × 4) | PASS — **no vulnerabilities found** (13/13) |
| provenance | PASS |
| DEB/RPM (nfpm, amd64 + arm64) | PASS |
| checksums (`SHA256SUMS`, last) | PASS — 20/20 verify |

Install qualification (`install-qualify.sh`, `--network none`):

| Container | Platform | Tarball | Package install / upgrade / uninstall |
|---|---|---|---|
| debian:bookworm-slim | linux/arm64 | PASS | DEB PASS / PASS / PASS |
| debian:bookworm-slim | linux/amd64 (emulated) | PASS | DEB PASS / PASS / PASS |
| fedora:41 | linux/arm64 | PASS | RPM PASS / PASS / PASS |
| fedora:41 | linux/amd64 (emulated) | PASS | RPM PASS / PASS / PASS |

macOS: darwin-arm64 runs natively and darwin-amd64 under Rosetta (`ok2 --help`).
darwin-arm64 carries only Go's ad-hoc linker signature, darwin-amd64 none;
Gatekeeper rejects both until Developer-ID signing and notarization.

Homebrew: `formula.sh` generates `ok-fleet.rb` from `SHA256SUMS` (4/4 archive
digests match; `ruby -c` OK); URLs resolve only once a release is published.

Release-boundary tests (`scripts/release/tests/run.sh`): **58/58 on Linux** (the CI
runner). On a macOS host 2 Mach-O import cases fail identically before and after
Run 7 changes — a host difference, not a regression.

## 4. Inherited release-tooling defects fixed in Run 7

| Defect (Run 6 tooling) | Effect | Fix |
|---|---|---|
| Package version `run6-<sha>` | dpkg rejects it ("version number does not start with digit"): every workflow-built DEB was uninstallable | `0.0.0-run7.<sha7>`, digit-leading, semver-valid; regression test |
| `install-qualify.sh` searched `*.arm64.rpm`/`*.amd64.rpm` | nfpm names RPMs `aarch64`/`x86_64`; **RPM install was never qualified** | kernel-architecture mapping; regression test |
| Same-version `rpm -U` | refused by rpm | `--replacepkgs`, matching the DEB check |
| `qualify.sh` wrote evidence under `out/` before `build.sh`'s clean-tree gate | orchestrator always failed on a fresh checkout | local git exclude after the clean-source check; regression test |

No change to the signing identity, fail-closed gates or the no-publish design.

## 5. Signing, provenance and installer readiness

- Keyless cosign over the final `SHA256SUMS` and build-provenance attestation are
  wired in `release.yml` and run **only** with `authorize_signing=true` (public
  Rekor entry). Not exercised.
- `install.sh` mandatorily verifies the cosign signature and checksums with the
  exact workflow identity; it cannot be exercised end to end before a signed,
  published release. Syntax and identity-drift tests pass.
- macOS: `macos-sign.sh → import-macos.sh → checksums.sh → sign.sh` on the owner's
  Mac; requires the Apple Developer ID (below).

## 6. Public repository readiness

- Apache-2.0 `LICENSE`, `NOTICE`, `THIRD-PARTY-NOTICES.md` and the regenerable
  license inventory are present and current.
- Scans of the tree and of all git history found no private IPs, credentials or
  private keys. Cluster names `ok-ai`/`ok-iot` appear in Run 7 docs.
- **Entity inconsistency to resolve:** `NOTICE` and the package maintainer name
  *Clouds Sky GmbH*; the Apple Developer ID plan names *Kubernauts GmbH*.

## 7. Owner actions required

1. Review and merge the Run 7 integration PR into `main` (no merge without you).
2. Decide the release version (candidate label `0.0.0-run7.77f067a`) and the
   copyright/signing entity (Clouds Sky GmbH vs Kubernauts GmbH).
3. Dispatch `ok2 release (gated)` from `main` with
   `app_sha=77f067aa5038e10f98cae4c89ec156f823bd40cb`, `tooling_sha=<merge commit>`,
   `apple_signed=false`, `authorize_signing=false` — builds, scans, packages, no
   signing, no publication.
4. Apple: Developer ID Application certificate, `notarytool` credentials; then the
   local macOS signing step (`docs/release/OWNER-ACTIONS.md` §B Phase 2).
5. Authorize signing (`authorize_signing=true`), verify, publish the GitHub
   Release, push the Homebrew formula, change repository visibility — each only
   on your explicit word.
