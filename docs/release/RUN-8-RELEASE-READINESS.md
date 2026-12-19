# OK Fleet v1.0.1 — release-readiness review

**OK Fleet · CLI `ok2` · v1.0.1 · Apache-2.0 · KubeVirt VM visibility**

Status: **ready for owner authorization; not released.** v1.0.0 (`77f067aa`) stays
the frozen, pending first release. This branch must be merged only **after v1.0.0
has been signed and published**: the gated release workflow on `main` builds
exactly one pinned baseline, so merging earlier would retarget it to v1.0.1.

## 1. Revisions

| Role | Commit | Ref |
|---|---|---|
| Accepted Run 8 application (owner acceptance 2026-12-19) | `e331bef7ba386eebd0ffdd2ef94dc3cbfdad2c80` | `run-8/kubevirt-vms` |
| **Release application baseline** (`app_sha`) — accepted commit minus the release-tooling overlay paths; application source identical | `2c9464e56de60221335cde0c33548647c0134cac` | `run-8/app-ok2-baseline` |
| Release tooling for v1.0.1 (`tooling_sha` = the merge commit on `main` that contains it) | `fce0c92` and this document | `release/v1.0.1` |

## 2. Application baseline digests

Pinned in `scripts/release/baseline-digests.txt`; `build.sh` fails closed on any
difference. Reproduced byte-identically on the macOS darwin/arm64 host and in the
digest-pinned `golang@sha256:d4287285…ed8f` linux/arm64 container, from different
source paths: go1.27.5, `-trimpath -buildvcs=true`, `CGO_ENABLED=0`, `GOAMD64=v1`,
`GOARM64=v8.0`.

| Platform | v1.0.1 (active) `2c9464e` | v1.0.0 (retired here; frozen release) `77f067aa` |
|---|---|---|
| darwin-arm64 | `08d5a226d6801b73a9f24fb58fe10a0d34838efc618206af52f8867d062fab26` | `6749146659ad5e1f9618f5136363758ed64a40df7b2427269faacd6297342b43` |
| darwin-amd64 | `2267294472a3bba9c657493b0d8612a9223314d3b6dd1e4057dce93b955b27a9` | `2cad9a26eb267416efe816fe77d9ce97af90b97f44f6450fc3c9e8dc7421d0a4` |
| linux-arm64 | `248c1dd7df6274feb5fb3d1fd023949a3cb288cb207ad7c7dce7c2d7e25e4b6b` | `a61190aadcb597baeb16261a0ec3e5c670a23feeb21e7fec14142542699dd4d2` |
| linux-amd64 | `fcf09cafe9c66bf6db818c39a1741078057897ecbfc3a843b0488b4f35702be8` | `f51df11ab91a07c2bf875ab5cda6249a6e1a4355ea6568fe25291119c734a047` |

Run 6 and Run 5 digests: `docs/release/RUN-7-RELEASE-READINESS.md`.

## 3. Release qualification (`qualify.sh v1.0.1`)

Run `20261219T194214Z`: app `2c9464e` + tooling `fce0c92` overlaid (tree clean), in
the pinned linux/arm64 golang container. Evidence:
`~/Engineering-Evidence/ok-fleet/run-8-release/qualify-v1.0.1-20261219T194214Z/`.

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
**69/69** (the v1.0.0 digest is asserted retired).

The application itself: CI (Ubuntu, macOS) green on `e331bef`; live acceptance on
ok-infra PASS (`docs/run-8/02-LIVE-ACCEPTANCE.md` on `run-8/kubevirt-vms`).

### Artifact inventory (`SHA256SUMS`)

```
1b36e4f1605ada832db8ecbb957bdd0b5b9db322810fda097346a4c0742ad06d  archives/ok2-v1.0.1-darwin-amd64.tar.gz
db3d1b708b33f52c95b11afad0fdcfe5164322b4b09c40e5de1d0fce48c4d957  archives/ok2-v1.0.1-darwin-arm64.tar.gz
e75468695924e0c7a7cc891a371033b0a43e51915042559e3542b9c9d413b058  archives/ok2-v1.0.1-linux-amd64.tar.gz
14abe5bf8c657e0f68565e2b742671c08ab7b3ebdf7f4bd37f685e4f838fb090  archives/ok2-v1.0.1-linux-arm64.tar.gz
2267294472a3bba9c657493b0d8612a9223314d3b6dd1e4057dce93b955b27a9  bin/darwin-amd64/ok2
08d5a226d6801b73a9f24fb58fe10a0d34838efc618206af52f8867d062fab26  bin/darwin-arm64/ok2
fcf09cafe9c66bf6db818c39a1741078057897ecbfc3a843b0488b4f35702be8  bin/linux-amd64/ok2
248c1dd7df6274feb5fb3d1fd023949a3cb288cb207ad7c7dce7c2d7e25e4b6b  bin/linux-arm64/ok2
a63edcd14f86295d295ae0b386b9912351476e9f2e4e1f92efdfd8ca43dfdbca  packages/ok-fleet-1.0.1-1.aarch64.rpm
764dedb63e40ccf0d233bb43e9813ab8b7dd841a6bf92598d04cccc6504bf2e2  packages/ok-fleet-1.0.1-1.x86_64.rpm
75e07aee5ba85f41260f8b0f1f998fa61219b88c05157990a725ccaeb5854d2d  packages/ok-fleet_1.0.1_amd64.deb
96a1a45350adf7b3834fdc125e886e48c0da339d71c2a6a63bf6bdbbcf24036f  packages/ok-fleet_1.0.1_arm64.deb
a31e5ae87464c7bc3eeb0bbf261a3bc53215de8e022dde4dd53745bc7b8e24a7  sbom/ok2-darwin-amd64.buildinfo.txt
f0aef8cef521f4123c14a2ef8c6759be9b2fc14fb4062b9216b8fa017bdebdc9  sbom/ok2-darwin-amd64.cdx.json
14a71cd8dd9e827362e2a9216c9423e062270423f64a1b6ad2e211b350989cda  sbom/ok2-darwin-arm64.buildinfo.txt
8e61085e6eaec6c14143ee0550f200bd074cafee0542ec75a01c2b38ebb8ed02  sbom/ok2-darwin-arm64.cdx.json
7d8e4ca8801e2951f689b5ef3cd6761ade5fe314df52ca036db673c1b0c3e335  sbom/ok2-linux-amd64.buildinfo.txt
c888a78ee0e2ecb31aa150a0fbf858ab98ccfa7079db94ea6a7e35f8e1f9a8eb  sbom/ok2-linux-amd64.cdx.json
067a0c82420caa56710979e0a31628f24b463ad94637d1dddcc19b6be1944df3  sbom/ok2-linux-arm64.buildinfo.txt
0bac7a0257dc09c148f58a026d7687d9d76fc57bc07dcafce3cadd1068e74e40  sbom/ok2-linux-arm64.cdx.json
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
4. Dispatch `ok2 release (gated)` from `main`: `app_sha=2c9464e56de60221335cde0c33548647c0134cac`,
   `tooling_sha=<merge commit>`, `apple_signed=false`, `authorize_signing=false`.
5. macOS signing and notarization; re-dispatch with `apple_signed=true`.
6. Authorize signing and verify with `scripts/release/verify.sh`.
7. Publish: tag `v1.0.1`, GitHub Release, formula (`formula.sh <release-dir> v1.0.1`).
