# OK Fleet v1.0.0 — final release-readiness review

**OK Fleet · CLI `ok2` · v1.0.0 · Apache-2.0 · One Terminal. Any Cluster. See your
fleet in motion.**

Status: **ready for owner authorization; not released.** Nothing is merged,
signed, published or made public without the owner's explicit authorization.
Run 7 is feature-frozen; v1.1.0 (Run 8, multi-Pod live logs) follows v1.0.0.

## 1. Revisions

| Role | Commit | Ref |
|---|---|---|
| Accepted Run 7 application (owner acceptance at `9f2bd16` + final naming) | `50697507657d8dd7129c9996236b112eb8a7dd69` | `run-7/live-topology` |
| **Release application baseline** (`app_sha`) — the accepted commit with only the release-tooling overlay paths removed; application source identical | `77f067aa5038e10f98cae4c89ec156f823bd40cb` | `run-7/app-ok2-baseline` |
| Release tooling for v1.0.0 (`tooling_sha` = the merge commit on `main` that contains it) | `54ed7fd` and later docs | `run-7/live-topology` (PR #7) |

The workflow overlays `scripts/`, `packaging/`, licence/notice files and
`install.sh` onto the frozen application tree and fails closed if that dirties it,
so — like the Run 6 pure application baseline `78e71446` — the release baseline
omits those paths. The binary embeds no version string: versioning v1.0.0 changes
only release metadata, never the pinned application bytes.

## 2. Application baseline digests

Pinned in `scripts/release/baseline-digests.txt`; `build.sh` fails closed on any
difference. Reproduced byte-identically on macOS (darwin/arm64 host) and in the
digest-pinned `golang@sha256:d4287285…ed8f` linux/arm64 container, from different
source paths, go1.27.5, `-trimpath -buildvcs=true`, `CGO_ENABLED=0`,
`GOAMD64=v1`, `GOARM64=v8.0`.

| Platform | v1.0.0 (active) `77f067aa` | Run 6 (retired) `78e71446` | Run 5 (retired) `0da273f` |
|---|---|---|---|
| darwin-arm64 | `6749146659ad5e1f9618f5136363758ed64a40df7b2427269faacd6297342b43` | `8973dbc9eb5122e806cb1dcb95f55c74cfd9523b9404d67805112bd9950da75c` | `d7ae74a6f1909ca444d8cccea0d38f30aceb8cd498bf1881238582298fd205c5` |
| darwin-amd64 | `2cad9a26eb267416efe816fe77d9ce97af90b97f44f6450fc3c9e8dc7421d0a4` | `d27218e0807f60c901dbcea22de79f49af638183ea1adb1f732e0cf5b7269834` | `f2d5249303d6e8d601d43f750217fe27d7dd2778f788f989f0cc884b5ddcfc5a` |
| linux-arm64 | `a61190aadcb597baeb16261a0ec3e5c670a23feeb21e7fec14142542699dd4d2` | `55a6cacb681ae1c3030e5fa20254819938e6b09f5b25b317c0fd7d560a6c78fd` | `c8550366c461cc7e17b9fcd7ef7cfa4f3338fb5dfc1c1acbeda2d8b57857417d` |
| linux-amd64 | `f51df11ab91a07c2bf875ab5cda6249a6e1a4355ea6568fe25291119c734a047` | `0885389f586cfb16caa9ac9261d5e6724644ee51c0d1a392bc93bc120e2a0a65` | `6cbde55ead10550de65c1f18688fbbfe3c583cc3c33e5020ff4dc1938e5485ae` |

## 3. Release qualification (`qualify.sh v1.0.0`)

Run `20261219T152035Z`: app `77f067aa` + tooling `54ed7fd` overlaid (tree clean),
pinned linux/arm64 golang container. Evidence:
`~/Engineering-Evidence/ok-fleet/run-7-release/qualify-v1.0.0-20261219T152035Z/`.

| Step | Result |
|---|---|
| toolchain (go1.27.5) | PASS |
| build — byte-identical to the pinned digests, 4 platforms | PASS |
| third-party notices — dependencies unchanged since Run 5 | PASS |
| archives | PASS |
| SBOM (CycloneDX, 4 platforms) | PASS |
| govulncheck (live DB; source, package, module, binary × 4) | PASS — **no vulnerabilities found** (13/13) |
| provenance | PASS |
| DEB/RPM (nfpm) | PASS |
| checksums (`SHA256SUMS`, last) | PASS — 20/20 verify |

Install qualification (`install-qualify.sh`, `--network none`): **16/16 PASS**.

| Container | Platform | Tarball | Package install / upgrade / uninstall |
|---|---|---|---|
| debian:bookworm-slim | linux/arm64 | PASS | DEB PASS / PASS / PASS |
| debian:bookworm-slim | linux/amd64 (emulated) | PASS | DEB PASS / PASS / PASS |
| fedora:41 | linux/arm64 | PASS | RPM PASS / PASS / PASS |
| fedora:41 | linux/amd64 (emulated) | PASS | RPM PASS / PASS / PASS |

macOS: darwin-arm64 runs natively, darwin-amd64 under Rosetta. Until
Developer-ID signing and notarization, darwin-arm64 carries only Go's ad-hoc
linker signature, darwin-amd64 none, and Gatekeeper rejects both.

Homebrew: `formula.sh … v1.0.0` renders `version "1.0.0"` with
`releases/download/v1.0.0/ok2-v1.0.0-<platform>.tar.gz` URLs; 4/4 digests match
`SHA256SUMS`; `ruby -c` OK.

Release-boundary tests (`scripts/release/tests/run.sh`): **61/61 on macOS and
61/61 on Linux**.

### Artifact inventory (`SHA256SUMS`)

```
ce32270de5fff6002a05e0d0a0a918dbabebe014defcdce45f0737996941d238  archives/ok2-v1.0.0-darwin-amd64.tar.gz
77bf07e5f659376dfb11f1b27d688b0707ae36a0d2e2b1c1544a65f7d812fd0c  archives/ok2-v1.0.0-darwin-arm64.tar.gz
a0f93fc97ecf08bc66803b4e43056cb60bfa322f0e5149596f096a98394d70b5  archives/ok2-v1.0.0-linux-amd64.tar.gz
ce2df41bc4aca4cce50176d9e6b2c8757afbf55088f87c8dfe7e1ba880c9cdde  archives/ok2-v1.0.0-linux-arm64.tar.gz
2cad9a26eb267416efe816fe77d9ce97af90b97f44f6450fc3c9e8dc7421d0a4  bin/darwin-amd64/ok2
6749146659ad5e1f9618f5136363758ed64a40df7b2427269faacd6297342b43  bin/darwin-arm64/ok2
f51df11ab91a07c2bf875ab5cda6249a6e1a4355ea6568fe25291119c734a047  bin/linux-amd64/ok2
a61190aadcb597baeb16261a0ec3e5c670a23feeb21e7fec14142542699dd4d2  bin/linux-arm64/ok2
68f187769ee9392a0b5f0f7ace3f07275d6b371db0aed0974e7d527be5219178  packages/ok-fleet-1.0.0-1.aarch64.rpm
d0f0ab255293eab776df458dc61f5271bfd29a7c1db5a7a21dfb897f4197b112  packages/ok-fleet-1.0.0-1.x86_64.rpm
2077ef6f5963796eb9e07c3169a20d40de409f6ef9a7e6b61f44ebf484f927c2  packages/ok-fleet_1.0.0_amd64.deb
8a4c6e6cba802e8603e009f8362ab5eb31f7b3e1a19bdf57133de58a51255aa3  packages/ok-fleet_1.0.0_arm64.deb
```

The archives, packages and SBOMs that the release workflow produces will carry
the same binaries; their wrapper digests are recomputed in CI and signed there.

## 4. Release-tooling corrections made for v1.0.0 (all with regression tests)

| Item | Problem | Fix |
|---|---|---|
| Package version | inherited `run6-<sha>` is rejected by dpkg | tag `v1.0.0` in `release.yml`; packages `1.0.0` |
| RPM install check | searched `arm64`/`amd64` names; RPM was never qualified | kernel-architecture mapping |
| Same-version `rpm -U` | refused by rpm | `--replacepkgs`, like the DEB check |
| `qualify.sh` | evidence under `out/` failed `build.sh`'s clean-tree gate | local git exclude after the clean-source check |
| Mach-O import test on macOS | positive case failed: codesign/spctl correctly reject the synthetic signature | asserts the fail-closed rejection on macOS, the positive import on Linux; gate unchanged |
| SBOM platform | `cyclonedx-gomod` stamped every package URL with the *generating host's* GOOS/GOARCH (the accepted CI run labelled the darwin and linux-arm64 SBOMs `linux/amd64`) | generator runs with each target's GOOS/GOARCH; `sbom-check.py` fails closed unless every Go package URL matches the target; build-info recorded path-independently |

No change to the signing identity, fail-closed gates or the no-publish design.

## 5. Gates preserved

- **Signing**: keyless cosign over the final `SHA256SUMS` plus build-provenance
  attestation run **only** with `authorize_signing=true` (public Rekor entry);
  one exact workflow identity, no regex, no override.
- **Notarization**: `apple_signed=true` makes CI refuse; macOS signing and
  notarization run on the owner's Mac (`macos-sign.sh → import-macos.sh →
  checksums.sh → sign.sh`), and the final manifest is signed after.
- **Installer**: mandatory signature and checksum verification; no bypass.
- **Publication**: the workflow has no publish step; the GitHub Release, Homebrew
  tap push and repository visibility are manual owner actions.

## 6. Public repository readiness

- Apache-2.0 `LICENSE`, `NOTICE`, `THIRD-PARTY-NOTICES.md` and the license
  inventory are present and current (dependencies unchanged since Run 5).
- Tree and full git history: no private IPs, credentials or private keys.
- **Open:** `NOTICE` and the package maintainer name *Clouds Sky GmbH*; the Apple
  Developer ID plan names *Kubernauts GmbH*.

## 7. Known limitations

**RPM build-machine metadata (reproducibility limitation, accepted for v1.0.0).**
RPMs built on different machines differ only in the `BUILDHOST` header (the
builder's hostname); their payload digests, file contents and build time are
identical. Binaries, archives and DEBs are byte-identical across builders. Verify
RPM equivalence with `rpm -qp --qf '%{PAYLOADDIGEST}\n'`.

See `docs/run-7/07-RELEASE-NOTES.md` and `docs/run-7/06-GATE-B-RESULT.md`:
unavailable API-server audit evidence; reconnect, RBAC rule-drop and endpoint
correlation not exercised live; more than two clusters only in simulation; Pod
logs/metrics need RBAC beyond the topology role; WSL2 not exercised; macOS not
yet notarized; `ok2 --help` shows the short tagline and no version.

## 8. Owner actions required for v1.0.0

1. Resolve the legal entity (Clouds Sky GmbH vs Kubernauts GmbH) for `NOTICE`,
   packages and signing. Restrict the `release` environment to `main`
   (`docs/release/OWNER-ACTIONS.md` §A.1) and verify it before any signed run.
2. Review and merge PR #7 into `main`.
3. Dispatch `ok2 release (gated)` from `main`:
   `app_sha=77f067aa5038e10f98cae4c89ec156f823bd40cb`, `tooling_sha=<merge commit>`,
   `apple_signed=false`, `authorize_signing=false` — build, scan, package only.
4. Apple: Developer ID Application certificate and `notarytool` credentials; run
   the local macOS signing step, then re-dispatch with `apple_signed=true`.
5. Authorize signing (`authorize_signing=true`) and verify with
   `scripts/release/verify.sh`.
6. Publish: tag `v1.0.0`, GitHub Release with archives, packages, SBOMs,
   `SHA256SUMS` and `SHA256SUMS.sigstore.json`; generate and push the formula
   (`formula.sh <release-dir> v1.0.0`) to `openkubes/tap`; make the repository
   public. Each step only on your explicit word.
