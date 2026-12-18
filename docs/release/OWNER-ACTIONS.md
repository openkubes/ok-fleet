# OK Fleet — owner actions for a signed release (short guide)

Everything else is automated. KISS: keyless signing in CI (GitHub OIDC → Sigstore),
one local macOS step when Apple is active, no signing infrastructure, no package
repositories. Apple is **pending** — Phase 1 below runs without it.

## A. One-time setup

1. **GitHub `release` environment** — *created.* Required reviewers aren't
   available on this plan, so there is **no approval pause** — and the workflow
   does not rely on one.
   - Restrict it to `main`: Settings → Environments → `release` → **Deployment
     branches** → *Selected branches* → add `main`.
   - Authorization is explicit **inside the workflow**: production signing runs
     only when you dispatch with `authorize_signing=true` (step B). A default
     dispatch (`authorize_signing=false`) builds, scans and packages but writes
     nothing to Sigstore/Rekor and publishes nothing.

2. **Make the correction runnable** — merge the `run-6/release-hardening` PR into
   `main`. The corrected `release.yml` (two pinned revisions, fail-closed) then
   becomes dispatchable. Nothing publishes on merge.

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
1. **Build/qualify (safe default):** dispatch `okf release (gated)` with
   `app_sha=0da273f38640d8e5f8cde4b9702ba36ca7209435` (frozen Run 5 app source),
   `tooling_sha=<merged release-hardening commit on main>`, `apple_signed=false`,
   `authorize_signing=false`. CI builds all targets (fail-closed byte-identity to
   the frozen baseline), runs the **live vuln scan**, builds **nfpm DEB/RPM**,
   archives, SBOMs and `SHA256SUMS`. It writes nothing to Sigstore and publishes
   nothing.
2. **Authorize signing (explicit):** re-dispatch with `authorize_signing=true`.
   CI then attests provenance and **keyless cosign-signs** the manifest — the
   public Rekor entry is the step you are authorizing. Still no publication.
3. Verify: `scripts/release/verify.sh <release-dir>` (cosign + sums). Linux and
   WSL2 are installable now (installer / Homebrew / DEB / RPM).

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

Merge to `main`, dispatch with `authorize_signing=true`, create a signing
identity/key, store Apple credentials, expose anything to a public log, push a
public tag, or publish. Those are your explicit actions above.
