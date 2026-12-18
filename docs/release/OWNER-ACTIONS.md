# OK Fleet — owner actions for a signed release (short guide)

Everything else is automated. These are the steps that genuinely need **your**
credentials, identity, legal call, or authorization. KISS: keyless signing in CI,
one local macOS step, no signing infrastructure, no package repositories.

## A. One-time setup (do once)

1. **Apple Developer ID** (for macOS, so users get no Gatekeeper block)
   - Enroll/confirm the Apple Developer Program as *Clouds Sky GmbH*.
   - Create a **Developer ID Application** certificate; install it in your Mac keychain.
   - Create notarytool credentials and store them:
     `xcrun notarytool store-credentials okf-notary --apple-id <id> --team-id <TEAMID> --password <app-specific-pw>`
   - Note your identity string: `Developer ID Application: Clouds Sky GmbH (TEAMID)`.

2. **GitHub `release` environment** (protection gate)
   - Repo → Settings → Environments → create **`release`**, add yourself as a
     required reviewer. The release workflow can only run after you approve.

3. **Sigstore/cosign** — nothing to set up. Signing is **keyless** via GitHub
   OIDC (Fulcio cert + Rekor transparency log). You only **approve** that the
   signing identity appears in the public Rekor log (it does; that's expected).

4. **Naming/trademark** — decide `okf` is acceptable or pick an alternative
   (registered EU/US "OKF" marks exist; "OK Fleet" looks clear). Working names
   stay until you decide.

5. *(Optional)* **Linux package GPG key** — only if you later want
   `rpm --checksig` / apt-repo verification. Not needed now: integrity +
   provenance come from the cosign signature over `SHA256SUMS`, which lists the
   DEB/RPM too. Skip unless asked.

## B. Per release

1. **Approve** the manual `release` workflow run (CI builds all targets, SBOMs,
   runs the live vuln scan, builds DEB/RPM, writes `SHA256SUMS`, attests
   provenance, and cosign-signs the manifest — all keyless).
2. **macOS (local, your Mac):** download the candidate, then:
   ```sh
   OKF_SIGN_IDENTITY="Developer ID Application: Clouds Sky GmbH (TEAMID)" \
   OKF_NOTARY_PROFILE=okf-notary \
     scripts/release/macos-sign.sh <release-dir> <version>
   scripts/release/checksums.sh <release-dir>     # final manifest (signed darwin)
   scripts/release/sign.sh       <release-dir>     # final cosign signature
   ```
   (Skip this step entirely if you ship Linux/macOS-ad-hoc only; then the CI
   signature is already final.)
3. **Verify on a clean Mac:** `spctl -a -vv okf` shows accepted/notarized.
4. **Authorize publication** — only when you say so. Upload the archives, DEB/RPM,
   `SHA256SUMS`, `SHA256SUMS.sigstore.json` and SBOMs to a GitHub Release and push
   the Homebrew formula (the pipeline fills its `sha256`/tag from the manifest).

## C. Stays automatic (no action)

Reproducible build, SBOMs, vulnerability scan, checksums, build-provenance
attestation, keyless cosign signature, DEB/RPM packaging, and the installer's
mandatory signature+checksum verification. All driven by `scripts/release/` and
`.github/workflows/release.yml`.

## What I will NOT do without you

Create any signing identity or key, store Apple credentials, expose anything to a
public log, change repo visibility, push a public tag, or publish. Those are the
items above.
