# OK Fleet v1.2.0 — release-readiness review

**OK Fleet · CLI `ok2` · v1.2.0 · Apache-2.0 · header "OpenKubes OK Fleet"**

Status: **technical release qualification accepted by the owner (2026-12-20); not
released.** Confirmed sequence: **v1.0.0 → v1.0.1 → v1.2.0**. Documented
qualification gaps stay open: simulated GPU telemetry and Anthropic fake-server
tests are not live qualification. v1.2.0 contains Run 8
(KubeVirt VM visibility), Run 9 (NVIDIA GPU and HAMi visibility) and Run 10
(`:diagnose` with optional AI explanation, operator shell). v1.0.0 (`77f067aa`)
and v1.0.1 (`8c7b300`, PR #9, `release/v1.0.1`) stay frozen and pending. Merge
this branch only **after v1.0.0 and v1.0.1 are signed and published**.

## 1. Revisions

| Role | Commit | Ref |
|---|---|---|
| Accepted, frozen Run 10 application (functional acceptance `1d6532c`, visual `ea8209b`, final indicator) | `7a25d04` | `run-10/ai-diagnostics` |
| **Release application baseline** (`app_sha`) — `7a25d04` minus the release-tooling overlay paths | `ddef0c14c41fad519da58652c9e970a7da38b04a` | `run-10/app-ok2-baseline` |
| Release tooling for v1.2.0 (`tooling_sha` = the merge commit on `main` that contains it) | `ecff962` and this document | `release/v1.2.0` (from `release/v1.0.1`) |

## 2. Application baseline digests

Reproduced byte-identically on the macOS darwin/arm64 host and in the pinned
linux/arm64 golang container (go1.27.5, `-trimpath -buildvcs=true`,
`CGO_ENABLED=0`, `GOAMD64=v1`, `GOARM64=v8.0`).

| Platform | v1.2.0 (active) `ddef0c1` | v1.0.1 (frozen) `8c7b300` | v1.0.0 (frozen) `77f067aa` |
|---|---|---|---|
| darwin-arm64 | `eaac620c165ef3aac6674c0af34180c53ef2e7d7ebd188220ae411e2b82cac00` | `4bac90a7…e67a` | `6749146659ad…2b43` |
| darwin-amd64 | `cf360d2f15af3f3f592fb0f2c22a27613e97062df68dbc3771c45d7dc1b8f2da` | `7376effe…fb44` | `2cad9a26…d0a4` |
| linux-arm64 | `44e5bbb3746bc04b36139d3bff47175e4e1a0d1f3e7e917217bda168706289a5` | `e65bc680…184c` | `a61190aa…d4d2` |
| linux-amd64 | `b4a5a6def9e4939bd57fcb9acd89590f7e871a97cb978b7b9361d93e2f2c1486` | `47e110af…4e74` | `f51df11a…a047` |

## 3. Release qualification (`qualify.sh v1.2.0`)

Run `20261219T232105Z`: app `ddef0c1` + tooling `ecff962` overlaid (tree clean),
pinned container. Evidence:
`~/Engineering-Evidence/ok-fleet/run-10-release/qualify-v1.2.0-20261219T232105Z/`.

| Step | Result |
|---|---|
| toolchain, build (byte-identical to the pins, 4 platforms) | PASS |
| third-party notices — 74 modules (18 new for the Anthropic SDK: Apache-2.0/MIT/BSD; `go-logr/logr` v1.4.4), regenerated deterministically | PASS |
| archives, SBOM (CycloneDX, 4 platforms, target goos/goarch verified) | PASS |
| govulncheck v1.11.0 (source, package, module, binary × 4) | PASS — **no vulnerabilities** (13/13) |
| provenance, DEB/RPM, checksums (20/20) | PASS |

Install qualification (`--network none`): **16/16 PASS** (DEB and RPM install,
upgrade, uninstall and tarball on Debian and Fedora, arm64 and amd64). macOS:
darwin-arm64 native, darwin-amd64 under Rosetta. Homebrew: `formula.sh … v1.2.0`
renders version `1.2.0`, 4/4 digests match `SHA256SUMS`, `ruby -c` OK.
Release-boundary tests: **71/71** (v1.0.0 and v1.0.1 digests asserted retired).

Dependency changes since v1.0.1: `github.com/anthropics/anthropic-sdk-go/v2
v2.18.0` (pinned, the newest release at least two weeks old) and its
dependencies; `go.opentelemetry.io/otel` raised to v1.47.0 (GO-2026-6975) and
`go.yaml.in/yaml/v4` to the stable v4.0.0. Binary about 25 → 34 MB.

### Requalification after the publisher change (2026-12-20)

Publisher Kubernauts GmbH (`LICENSE`, `NOTICE`, DEB/RPM maintainer and vendor).
Run `20261220T003812Z`: app `ddef0c1` (unchanged) + tooling from
`integration/v1.2.0` `1b42337`, pinned container — **all steps PASS**; binaries
byte-identical to the pins; notices 74/74; vulnerability scans 13/13 clean; SBOMs
4/4; checksums 20/20; install qualification **16/16**; formula `1.2.0` valid.
Evidence: `~/Engineering-Evidence/ok-fleet/run-10-release/qualify-v1.2.0-kubernauts-20261220T003812Z/`.
Archives and packages changed (metadata and notices); this run supersedes the
artifact digests above:

```
c09546069ef7a6540342a45afa68c83fa38f0e5174b4874b15eb72eb3e225224  archives/ok2-v1.2.0-darwin-amd64.tar.gz
b4100513f7561728299b1de9846395435705f3ca3a58d849b6e42a31c1389bb5  archives/ok2-v1.2.0-darwin-arm64.tar.gz
281f12532e4f705a0b9b7d3c43c8b2a944c13c30370289f81db224b35bd3537e  archives/ok2-v1.2.0-linux-amd64.tar.gz
78f211cdcf112787ce668bf9a38bd21c1c27876322cf585db2806e7e70d4c274  archives/ok2-v1.2.0-linux-arm64.tar.gz
cf360d2f15af3f3f592fb0f2c22a27613e97062df68dbc3771c45d7dc1b8f2da  bin/darwin-amd64/ok2
eaac620c165ef3aac6674c0af34180c53ef2e7d7ebd188220ae411e2b82cac00  bin/darwin-arm64/ok2
b4a5a6def9e4939bd57fcb9acd89590f7e871a97cb978b7b9361d93e2f2c1486  bin/linux-amd64/ok2
44e5bbb3746bc04b36139d3bff47175e4e1a0d1f3e7e917217bda168706289a5  bin/linux-arm64/ok2
96dc8edeb5ffb0e80631c58e78e9260e408d1f184725b5b3bc3fdbc2579d6633  packages/ok-fleet-1.2.0-1.aarch64.rpm
2f502b30b6b417f7a3cdd2ea6e258fe725d3bd6bf7f1eafc4436d22afb151b92  packages/ok-fleet-1.2.0-1.x86_64.rpm
00aab80c3b5ae1983d526313f6f26de685f905e58bc48341211c563e76f91b69  packages/ok-fleet_1.2.0_amd64.deb
57be6a4df4af0a426bea55e8537735c8357c89d28b1c96056481a1a381f5fe68  packages/ok-fleet_1.2.0_arm64.deb
eed14b2ae3747ac19607101291cc049ba2b542bf3ff711b46fdd7e73ee5bb834  sbom/ok2-darwin-amd64.buildinfo.txt
adc52694949423799fd68cd43274546c3bbb1498e3384d09ea59dafb16044c38  sbom/ok2-darwin-amd64.cdx.json
43498cf9a2bac2a183f360fd4ac430754b6d86778e50645af730cbc67e97f14d  sbom/ok2-darwin-arm64.buildinfo.txt
ef27565897c9b83678344d21e0e014fd563a3a9949097361526b727798514e28  sbom/ok2-darwin-arm64.cdx.json
1810c6c0eb6ee037901f64942d9375571e1e4bf8b1806a752c5ee09d784f015e  sbom/ok2-linux-amd64.buildinfo.txt
d025e367dd2fc552f5fbde2824cf8c65f335982ffcf2e8bc4f9c63c7974739dc  sbom/ok2-linux-amd64.cdx.json
27a9ea516bd33b555f2a2d98a35d7e982bf2f77c814a0e2db57765592ee638d4  sbom/ok2-linux-arm64.buildinfo.txt
090e1f06e00113d2be38732f38e43a7293593ac82ef1c5bf2822e25279ccafbb  sbom/ok2-linux-arm64.cdx.json
```

## 4. Gates preserved

Signing (keyless cosign, `authorize_signing=true` only), macOS Developer-ID
signing and notarization on the owner's Mac, installer signature and checksum
verification, no publish step, release environment restricted to `main` —
unchanged.

## 5. Qualification gaps (accepted, documented)

`docs/run-10/03-QUALIFICATION-GAPS.md` on `run-10/ai-diagnostics`: Anthropic
provider not live-qualified (fake-server tests only); DCGM, HAMi, MIG,
time-slicing and GPU passthrough live telemetry deferred (fixtures only;
DCGM canary rolled back on ok-gpu); the cross-cluster node-not-ready ↔ VM
correlation had no live trigger; AI answer quality is model-dependent
(gpt-oss:20b recommended); native Windows unsupported.

## 6. Owner actions (in order, each only on explicit authorization)

1. Complete v1.0.0, then v1.0.1 (PR #9, `release/v1.0.1`).
2. ~~Decide on v1.1.0~~ — **owner decision 2026-12-20: v1.1.0 (frozen Run 9,
   `667e5ec`) is superseded by v1.2.0 and not published separately**; its branch
   and qualification evidence are preserved.
3. Integration PR for `run-10/ai-diagnostics`; merge `release/v1.2.0`.
4. Dispatch `ok2 release (gated)`: `app_sha=ddef0c14c41fad519da58652c9e970a7da38b04a`,
   `tooling_sha=<merge commit>`, then the macOS signing, `authorize_signing`,
   `verify.sh`, tag `v1.2.0`, GitHub Release, formula.
