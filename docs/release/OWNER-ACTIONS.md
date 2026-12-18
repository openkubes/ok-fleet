# OK Fleet — owner actions for a signed release (short guide)

Everything else is automated. KISS: keyless signing in CI (GitHub OIDC → Sigstore),
one local macOS step when Apple is active, no signing infrastructure, no package
repositories. Apple is **pending** — Phase 1 below runs without it.

## A. One-time setup

1. **GitHub `release` environment** (protection gate) — *2 minutes, do this first*
   - GitHub → repo **Settings → Environments → New environment** → name it
     exactly **`release`**.
   - Under **Deployment protection rules**, add **Required reviewers** → add
     yourself. Save.
   - (CLI equivalent, if you prefer: `gh api -X PUT repos/openkubes/ok-fleet/environments/release -f 'reviewers[][type]=User' -f 'reviewers[][id]=<your-user-id>'`.)
   - Effect: the release workflow pauses for your click before any job runs.

2. **Make the workflow runnable** — `workflow_dispatch` needs the workflow on the
   default branch. Merge the `run-6/release-engineering` PR (opened for you) into
   `main`. Nothing publishes on merge; it only makes `release.yml` dispatchable.

3. **cosign / Sigstore** — nothing to set up. Signing is keyless via GitHub OIDC
   (Fulcio cert + Rekor log). You only accept that the signing identity appears in
   the public Rekor log (expected).

4. **Naming / trademark** — decide `okf` is acceptable or pick an alternative
   (registered EU/US "OKF" marks exist; "OK Fleet" looks clear).

5. **Apple Developer ID** (Kubernauts GmbH — *when membership is active*)
   - Create a **Developer ID Application** certificate; install it in your Mac keychain.
   - `xcrun notarytool store-credentials okf-notary --apple-id <id> --team-id <TEAMID> --password <app-specific-pw>`
   - Identity string: `Developer ID Application: Kubernauts GmbH (TEAMID)`.

6. *(Optional, skip for now)* Linux package GPG key — only for `rpm --checksig` /
   apt-repo verification. Not needed: the cosign signature over `SHA256SUMS` covers
   the DEB/RPM too.

## B. Run a release

**Phase 1 — now (Apple pending): Linux/WSL2 + ad-hoc macOS.**
1. Dispatch the `okf release (gated)` workflow with `version`, `source_sha`
   = `0da273f…`, `apple_signed=false`. (I can trigger this for you once A1–A2 are
   done; it will pause at the `release` gate.)
2. **Approve** the paused `release` job in the Actions UI.
3. CI builds all targets, runs the **live vuln scan**, builds **nfpm DEB/RPM**,
   archives, SBOMs, regenerates `SHA256SUMS`, attests provenance, and **keyless
   cosign-signs** the manifest. Nothing is published.
4. Download and verify: `scripts/release/verify.sh <release-dir>` (cosign + sums).
   Linux and WSL2 are installable now (installer / Homebrew / DEB / RPM).

**Phase 2 — when Apple is active: finalize macOS.**
5. On your Mac: `OKF_SIGN_IDENTITY="Developer ID Application: Kubernauts GmbH (TEAMID)"
   OKF_NOTARY_PROFILE=okf-notary scripts/release/macos-sign.sh <release-dir> <version>`.
6. Re-dispatch with `apple_signed=true` (the signed darwin archives in place) — the
   final `SHA256SUMS` is **regenerated and signed after** the macOS signing, so the
   signature always covers the notarized bytes. Verify on a clean Mac: `spctl -a -vv okf`.

**Publish — only on your word.** Upload archives, DEB/RPM, `SHA256SUMS`,
`SHA256SUMS.sigstore.json`, SBOMs to a GitHub Release; generate and push the
formula: `scripts/release/formula.sh <release-dir> <tag>`.

## C. Automatic (no action)

Reproducible build, SBOM, live vuln scan, DEB/RPM packaging, checksums,
build-provenance attestation, keyless cosign signature, formula generation, and the
installer's mandatory signature+checksum verification.

## What I will NOT do without you

Create the `release` environment, merge to `main`, create a signing identity/key,
store Apple credentials, expose anything to a public log, push a public tag, or
publish. Those are the items above.
