# OK Fleet v1.0.1 — release-readiness review

**OK Fleet · CLI `ok2` · v1.0.1 · Apache-2.0 · KubeVirt VM visibility · header "OpenKubes OK Fleet"**

Status: **ready for owner authorization; not released.** v1.0.0 (`77f067aa`) stays
the frozen, pending first release. This branch must be merged only **after v1.0.0
has been signed and published**: the gated release workflow on `main` builds
exactly one pinned baseline, so merging earlier would retarget it to v1.0.1.

## 1. Revisions

| Role | Commit | Ref |
|---|---|---|
| Accepted Run 8 application: owner acceptance at `e331bef` + owner-requested header branding "OpenKubes OK Fleet" (`d0620a0`; docs `867f242` in between) | `d0620a0` | `run-8/kubevirt-vms` |
| **Release application baseline** (`app_sha`) — `d0620a0` minus the release-tooling overlay paths; application source identical | `8c7b300816a9f6f864a855f404ace99e31939e85` | `run-8/app-ok2-baseline` |
| Pre-branding v1.0.1 candidate (retired, kept for audit; qualified run `20261219T194214Z`) | `2c9464e56de60221335cde0c33548647c0134cac` | `run-8/app-ok2-baseline` (parent of `8c7b300`) |
| Release tooling for v1.0.1 (`tooling_sha` = the merge commit on `main` that contains it) | `d5ad537` and this document | `release/v1.0.1` |

## 2. Application baseline digests

Pinned in `scripts/release/baseline-digests.txt`; `build.sh` fails closed on any
difference. Reproduced byte-identically on the macOS darwin/arm64 host and in the
digest-pinned `golang@sha256:d4287285…ed8f` linux/arm64 container, from different
source paths: go1.27.5, `-trimpath -buildvcs=true`, `CGO_ENABLED=0`, `GOAMD64=v1`,
`GOARM64=v8.0`.

| Platform | v1.0.1 (active) `8c7b300` | v1.0.1 pre-branding (retired) `2c9464e` | v1.0.0 (frozen release) `77f067aa` |
|---|---|---|---|
| darwin-arm64 | `4bac90a7218bd9a1c639c8ed74317b8a7a374404c309e2f317bd3d040010e67a` | `08d5a226d6801b73a9f24fb58fe10a0d34838efc618206af52f8867d062fab26` | `6749146659ad5e1f9618f5136363758ed64a40df7b2427269faacd6297342b43` |
| darwin-amd64 | `7376effe7088a680edc3639ba805d5c4c5f6d085946b5ed63d007b6787a5fb44` | `2267294472a3bba9c657493b0d8612a9223314d3b6dd1e4057dce93b955b27a9` | `2cad9a26eb267416efe816fe77d9ce97af90b97f44f6450fc3c9e8dc7421d0a4` |
| linux-arm64 | `e65bc680bdca4b4c85198787f28bf986cad3895fcd10f2a0d29164a50c07184c` | `248c1dd7df6274feb5fb3d1fd023949a3cb288cb207ad7c7dce7c2d7e25e4b6b` | `a61190aadcb597baeb16261a0ec3e5c670a23feeb21e7fec14142542699dd4d2` |
| linux-amd64 | `47e110af8344b84bbccf6552890397e8c7aafdd545843d7c2ecf2fa575f74e74` | `fcf09cafe9c66bf6db818c39a1741078057897ecbfc3a843b0488b4f35702be8` | `f51df11ab91a07c2bf875ab5cda6249a6e1a4355ea6568fe25291119c734a047` |

Run 6 and Run 5 digests: `docs/release/RUN-7-RELEASE-READINESS.md`.

## 3. Release qualification (`qualify.sh v1.0.1`)

Run `20261219T195818Z`: app `8c7b300` + tooling `d5ad537` overlaid (tree clean), in
the pinned linux/arm64 golang container. Evidence:
`~/Engineering-Evidence/ok-fleet/run-8-release/qualify-v1.0.1-20261219T195818Z/`
(supersedes the pre-branding run `20261219T194214Z`, retained). The branding
change was also checked in the real binary across the overview, Topology Demo,
Live Topology, VM table and VM topology (`branding-header-screens/`): header
"OpenKubes OK Fleet  |  <view>"; `ok2 --help` still reads "OK Fleet · One
Terminal. Any Cluster.".

| Step | Result |
|---|---|
| toolchain (go1.27.5) | PASS |
| build — byte-identical to the pinned digests, 4 platforms | PASS |
| third-party notices — dependencies unchanged since v1.0.0 (55-line inventory identical) | PASS |
| archives | PASS |
| SBOM (CycloneDX, 4 platforms; 52 package URLs each carry the target goos/goarch) | PASS |
| govulncheck (live DB; source, package, module, binary × 4) | PASS — **no vulnerabilities found** (13/13) |
| provenance | PASS |
| DEB/RPM (nfpm) | PASS |
| checksums (`SHA256SUMS`, last) | PASS — 20/20 verify |

Install qualification (`install-qualify.sh`, `--network none`): **16/16 PASS** —
tarball, DEB and RPM install/upgrade/uninstall in debian:bookworm-slim and
fedora:41, linux/arm64 and linux/amd64 (emulated). macOS: darwin-arm64 runs
natively, darwin-amd64 under Rosetta. Homebrew: `formula.sh … v1.0.1` renders
`version "1.0.1"` with `releases/download/v1.0.1/` URLs; 4/4 digests match
`SHA256SUMS`; `ruby -c` OK. Release-boundary tests (`scripts/release/tests/run.sh`):
**70/70** (the v1.0.0 and pre-branding digests are asserted retired).

The application itself: CI (Ubuntu, macOS) green on `e331bef` and `d0620a0`; live acceptance on
ok-infra PASS (`docs/run-8/02-LIVE-ACCEPTANCE.md` on `run-8/kubevirt-vms`).

### Artifact inventory (`SHA256SUMS`)

```
c00cd603d62f0c56ab6a834482786baacd159abeca29a594dda73eca60c9328e  archives/ok2-v1.0.1-darwin-amd64.tar.gz
f351e023a3017a982f6ff35c0cb7469666fd68a701f16177d0142c7d59baa3f4  archives/ok2-v1.0.1-darwin-arm64.tar.gz
97a48fc57fb5217f6b2c63c2a11b2ef2e79caa4c00df328f90cd28e0fa318836  archives/ok2-v1.0.1-linux-amd64.tar.gz
ff4312118e9bc2aff073c8296515b4b6360367165d5d275ddc2a02e79a539926  archives/ok2-v1.0.1-linux-arm64.tar.gz
7376effe7088a680edc3639ba805d5c4c5f6d085946b5ed63d007b6787a5fb44  bin/darwin-amd64/ok2
4bac90a7218bd9a1c639c8ed74317b8a7a374404c309e2f317bd3d040010e67a  bin/darwin-arm64/ok2
47e110af8344b84bbccf6552890397e8c7aafdd545843d7c2ecf2fa575f74e74  bin/linux-amd64/ok2
e65bc680bdca4b4c85198787f28bf986cad3895fcd10f2a0d29164a50c07184c  bin/linux-arm64/ok2
32db1c54494528b49affb94eb01f9543ebd7d55ad9d67cc9e92eb869e0e6f9f7  packages/ok-fleet-1.0.1-1.aarch64.rpm
d57de1168fcbef059ef67310ae4b86a5242836bff2afcc20d0f41500da96406f  packages/ok-fleet-1.0.1-1.x86_64.rpm
5fced5fced2548bbfeecb5919a2159775719b1024e583ee00d8b13c7ee9d8893  packages/ok-fleet_1.0.1_amd64.deb
6f37394e2f69dc8f12175ed44f1e2bff4b4a103e7dd4acad1dcbd57b40f16db1  packages/ok-fleet_1.0.1_arm64.deb
349c01c5731ab469f6928886a8d92dc282d0030711f72a8f7c4dc2b08553af17  sbom/ok2-darwin-amd64.buildinfo.txt
e1ad82751f3bfa40fd31c8bd9a7932a534922a1b13cb79c364ccb3459bc1e4f8  sbom/ok2-darwin-amd64.cdx.json
236d6cc5584cbf8ca5878e94ba0d99809ef1899be08a0f8e250b24fc64254c75  sbom/ok2-darwin-arm64.buildinfo.txt
4c1a82fdc3ab9a67e569ef9a44674d806d03dad04c76db2e789362789be3508e  sbom/ok2-darwin-arm64.cdx.json
d89152e2c4f3a854de757999e0c0883a2b56f0238b7545ee46392b8f086090c8  sbom/ok2-linux-amd64.buildinfo.txt
386fd0e23203099e1e9fc8ddef25ca4fdbc9b2aa810d806d17cd420b6180d59e  sbom/ok2-linux-amd64.cdx.json
7fd12c55b8c5a59b3a48ebe613f350cb90aa8f86275b69ae95813860c3e35402  sbom/ok2-linux-arm64.buildinfo.txt
386a984553fcc77688c860b8b35fe082fc8205dbd0685bbe4520c0f20c57a24a  sbom/ok2-linux-arm64.cdx.json
```

RPMs embed the build host name (BUILDHOST), as documented for v1.0.0; CI-built
RPMs differ only there. Wrapper digests are recomputed and signed in CI.

## 4. Gates preserved

Unchanged from v1.0.0: keyless cosign over the final `SHA256SUMS` and build
provenance only with `authorize_signing=true`; macOS Developer-ID signing and
notarization on the owner's Mac; installer with mandatory signature and checksum
verification; no publish step in the workflow; release environment restricted to
`main`. No change to signing identity, fail-closed gates or the no-publish design.

## 5. Owner actions for v1.0.1 (in order, each only on explicit authorization)

1. Complete v1.0.0: signing, notarization, tag, GitHub Release, Homebrew.
2. Review and merge the Run 8 integration PR (`run-8/kubevirt-vms`).
3. Merge `release/v1.0.1` (this branch).
4. Dispatch `ok2 release (gated)` from `main`: `app_sha=8c7b300816a9f6f864a855f404ace99e31939e85`,
   `tooling_sha=<merge commit>`, `apple_signed=false`, `authorize_signing=false`.
5. macOS signing and notarization; re-dispatch with `apple_signed=true`.
6. Authorize signing and verify with `scripts/release/verify.sh`.
7. Publish: tag `v1.0.1`, GitHub Release, formula (`formula.sh <release-dir> v1.0.1`).
