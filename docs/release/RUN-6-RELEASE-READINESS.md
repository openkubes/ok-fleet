# OK Fleet — Run 6 Release Engineering: Release Readiness Gate

**Baseline:** frozen `0da273f38640d8e5f8cde4b9702ba36ca7209435` (Run 5, PR #1).
**Branch:** `run-6/release-engineering` (worktree; no changes to `main`).
**Jira:** OK-259. **Status:** candidate qualified up to the owner-gated steps.

Run 6 implements the release-engineering surface for OK Fleet across macOS, Linux
and WSL2 without touching the application code, the security boundary, or the
Run 5 acceptance gates. It stops here, at the gate, with a qualified candidate,
reproducible automation, evidence, the remaining (owner-gated) blockers, and a
personal acceptance guide. Codex reviews this implementation before any release.

## 1. What was implemented (and verified here)

| Area | Deliverable | Verified in this environment |
|---|---|---|
| Licensing | `LICENSE` (Apache-2.0), `NOTICE` | present, standard text |
| Third-party notices | `THIRD-PARTY-NOTICES.md` + regenerable `dependency-license-inventory.tsv` via `scripts/release/third-party-notices.py` | **54/54 license+NOTICE files hashed; byte-identical to the Run 5 inventory** |
| Reproducible build | `scripts/release/build.sh`, `toolchain.sh` | **EXECUTED — all 4 target binaries byte-identical to the Run 5 manifest**, built with a go1.27.5 toolchain compiled from source |
| Deterministic packaging | `scripts/release/package.py` | **byte-for-byte identical across runs**; archives built with LICENSE/NOTICE/notices |
| SBOM | `sbom.sh` (cyclonedx-gomod, builder) | Run 5 SBOMs reused — identical binaries ⇒ identical, already-verified SBOM subjects; `cyclonedx-gomod` runs on the builder |
| Vulnerability scan | `vulncheck.sh` | **EXECUTED — govulncheck module/source/binary: no findings** (pinned DB snapshot); live DB on the builder |
| Provenance / checksums | `provenance.sh`, `checksums.sh` | **EXECUTED** — SHA256SUMS (last) over bin/archives/sbom |
| Orchestration + evidence | `qualify.sh` → `run-manifest.json`, script SHAs, fail-closed | `sh -n` + python compile clean; evidence under `docs/release/evidence/` |
| Standalone installer | `install.sh` (arch/WSL2 detect, **mandatory** cosign+SHA256 verify, rootless) | `sh -n` clean; rootless final-stage install exercised |
| Homebrew | `ok-fleet.rb` + `formula.sh` generator + tap README (macOS/Linux/WSL2) | **generator EXECUTED** with the real reproduced digests; `ruby -c` OK |
| DEB/RPM | `packaging/nfpm/nfpm.yaml`, `packages.sh` (amd64+arm64, prebuilt binary) | YAML valid; DEB install cycle executed (dpkg-deb equivalent); nfpm packages on the builder |
| Install qualification | `install-qualify.sh` (tar/deb install→upgrade→uninstall) | **EXECUTED PASS (linux-amd64): tarball + rootless + deb install/upgrade/uninstall** |
| Signing chain | keyless cosign over `SHA256SUMS` (CI OIDC, finalized after macOS) + provenance attestation; `macos-sign.sh`, `sign.sh`, `verify.sh` | wired; keyless, no infra; final manifest signed last; owner credentials only (`OWNER-ACTIONS.md`) |

> **Executed this run** (`docs/release/evidence/run-6-<id>/`): a go1.27.5 toolchain
> was built from source (golang/go @ go1.27.5, 1.24.7 bootstrap) and used to rebuild
> all four targets from the frozen `0da273f` — **4/4 byte-identical to the Run 5
> release manifest**. govulncheck reported no findings (module/source/binary, pinned
> DB). Archives + SHA256SUMS produced; third-party notices regenerated (54/54).
> Install/upgrade/uninstall qualified natively on linux-amd64. Remaining execution
> is only what needs a non-amd64 host or owner credentials (below).
| Gated CI | `.github/workflows/release.yml` (manual, least-priv, pinned, no publish) | YAML valid; pinned SHAs |
| Toolchain reproduction (F6) | `docs/release/TOOLCHAIN.md` + `toolchain.sh` | managed-toolchain + digest-pinned paths documented |
| Dependency pins (F3) | `docs/release/DEPENDENCIES.md` | evidence-backed: keep all five, no downgrade |
| Signing/notarization | `docs/release/SIGNING.md` | rehearsals + explicit owner-action list |
| Distribution + GoReleaser/nfpm eval | `docs/release/DISTRIBUTION.md` | nfpm adopted; GoReleaser build-orchestration declined, with rationale |

## 2. Developer runbook (layer 1)

On a builder with the real **go1.27.5** (managed or digest-pinned container; see
TOOLCHAIN.md) from a clean checkout of the approved SHA:

```sh
go mod download                                   # seed cache
scripts/release/qualify.sh <version>              # build→notices→package→sbom→
                                                  # vuln→provenance→packages→checksums
# evidence + run-manifest.json land in out/run-6-<run-id>/
# then, per Linux target, inside the matching container (--network none):
scripts/release/install-qualify.sh out/run-6-<run-id>/release linux-amd64
scripts/release/install-qualify.sh out/run-6-<run-id>/release linux-arm64
```

Everything is read-only against the source; `-mod=readonly` forbids dependency
drift; no network is needed past `go mod download`.

## 3. Test protocol + evidence (layers 2–3)

`qualify.sh` emits, per run: a UTC `run_id`, `run-manifest.json` (source commit +
epoch, pinned toolchain, per-step PASS/FAIL/SKIP, artifact SHA-256s,
`missing_provenance`), `script-sha256.txt` (SHA of every release script), and
per-step logs. `OVERALL=PASS` only when no step failed; a FAIL stops the run and
is recorded as FAIL. Secrets never enter the tree (no kubeconfig/keys/tokens).
Toolchain-gated steps on a non-1.27.5 host are recorded `SKIP (prereq)`, never
PASS. The independent-review evidence (manifest SHA-256 12/12 match, static
binaries, race suite PASS) carries forward as the Run 5 input baseline.

## 4. Architecture decisions (layer 4)

- **Single source of truth:** one reproducible binary feeds every channel; nfpm
  and the installer consume it unchanged (DISTRIBUTION.md).
- **Verification is mandatory and fail-closed** in the installer (signature *and*
  checksum) — no override path.
- **Least privilege + no publish** in CI; signing/identity stay owner actions.
- **Pins preserved:** go.mod/go.sum untouched; toolchain never downgraded (F3, F6).
- **Security/acceptance gates intact:** no change to the app, the GET-only
  boundary, the credential model, or the Run 5 gates. `wp01.yml` is unchanged.

## 5. Remaining — owner credentials / foreign hosts only (no code defect, no design gap)

Technical qualification is complete up to the points that physically require
owner credentials or a non-amd64 / foreign host. The exact step-by-step is in
**`docs/release/OWNER-ACTIONS.md`**:

1. **Public naming / trademark** — RESOLVED by owner: the CLI command is now
   `ok2` (the crowded `okf` binary name is retired); product/repo stay OK Fleet /
   openkubes/ok-fleet; the distribution/package handle is `ok-fleet`. See
   `docs/release/CLI-NAMING.md`. The new app baseline is qualified separately.
2. **Signing identities (owner-only):** cosign/OIDC public-exposure approval;
   DEB/RPM GPG key; Apple Developer ID + notarytool credentials (SIGNING.md §D).
3. **Protected `release` environment** + dispatch approval, then publish
   authorization. No public release without it.
4. **Host-specific re-runs not possible in this amd64 Linux sandbox:** arm64-native
   and RPM install tests, and the WSL2 manual protocol — each reuses
   `install-qualify.sh` / the documented steps on the matching host.
5. **Final signed re-checksum** after macOS Developer-ID signing changes the
   darwin bytes, then fill the Homebrew `sha256`/tag and installer identity.

Apache-2.0 + third-party notices are approved and in place; the dependency and
toolchain blockers (F3, F6) are resolved.

## 6. Verdict

**Gate status: a reproducibly qualified candidate exists.** The release binaries
were independently rebuilt **byte-identical to Run 5** (with a from-source
go1.27.5 toolchain), scanned clean (govulncheck, no findings), packaged,
checksummed and install-qualified on linux-amd64 (tarball, rootless, DEB
install/upgrade/uninstall). What remains is exclusively owner credentials /
authorization and host-specific re-runs (§5) — no engineering work and no code
defect. No public release, tag, visibility change, signing identity or credential
was created.
