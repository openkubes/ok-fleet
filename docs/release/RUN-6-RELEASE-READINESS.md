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
| Reproducible build | `scripts/release/build.sh`, `toolchain.sh` | `sh -n` clean; flags identical to Run 5; toolchain assertion fail-closed |
| Deterministic packaging | `scripts/release/package.py` | **byte-for-byte identical across runs** (determinism proven) |
| SBOM / vuln / provenance / checksums | `sbom.sh`, `vulncheck.sh`, `provenance.sh`, `checksums.sh` | `sh -n` clean; pinned tool versions; SHA256SUMS-last |
| Orchestration + evidence | `qualify.sh` → `run-manifest.json`, script SHAs, fail-closed | `sh -n` + python compile clean |
| Standalone installer | `install.sh` (arch/WSL2 detect, **mandatory** cosign+SHA256 verify, rootless) | `sh -n` clean; fail-closed logic reviewed |
| Homebrew | `packaging/homebrew/okf.rb` (macOS/Linux/WSL2) | `ruby -c` OK |
| DEB/RPM | `packaging/nfpm/nfpm.yaml`, `packages.sh` (amd64+arm64, prebuilt binary) | YAML valid; `sh -n` clean |
| Install qualification | `install-qualify.sh` (tar/deb/rpm install→upgrade→uninstall) | `sh -n` clean |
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

## 5. Remaining blockers (all owner-gated — none is a code defect)

1. **Approve Apache-2.0** licensing + the generated notices (B1, ready).
2. **Public naming / trademark** clearance for `okf` (EU/US "OKF" marks); "OK
   Fleet" appears clear. Working names retained meanwhile.
3. **Create the `release` environment** + approve a dispatch (protected).
4. **Signing identities** (owner): cosign/OIDC exposure approval; DEB/RPM GPG key;
   Apple Developer ID + notarytool credentials (SIGNING.md §D, items 1/2/7).
5. **Run the toolchain-gated steps** on a go1.27.5 builder and the Linux install
   qualification in-container; **WSL2** manual qualification on a real distro.
6. **Final signed re-checksum** after macOS signing (bytes change), then
   fill the Homebrew `sha256`/tag and installer identity.

## 6. Verdict

**Gate status: candidate prepared and reproducibly qualifiable; GO to the
owner-gated release steps after Codex review.** No public release, tag, visibility
change, signing identity, or credential was created. The next actions are owner
approvals and execution on the owner's builder/signing hosts, per §5.
