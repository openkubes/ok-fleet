# Signing, attestation and notarization

All signing is **owner-gated**. This document prepares the rehearsals and lists
the exact owner actions. Run 6 creates **no** signing identity, key, or
credential, and performs **no** public publication.

Signing order matters: if any signature changes the binary bytes (macOS
Developer ID does), **re-run build → package → checksums → SBOM** and sign the
final bytes. Keep the reproducible unsigned/ad-hoc digests as build inputs.

## A. Build-provenance attestation (keyless, in-CI) — prepared

`.github/workflows/release.yml` (job `attest`) uses
`actions/attest-build-provenance` with `id-token: write` to attest each archive's
provenance. No key to manage; verification:

```sh
gh attestation verify ok2-<ver>-<platform>.tar.gz \
  --repo openkubes/ok-fleet \
  --source-digest <approved_source_sha> \
  --signer-workflow openkubes/ok-fleet/.github/workflows/release.yml
```

Private-repo note: prefer GitHub's private Sigstore instance (keeps attestations
under org access control, no public transparency log) if the plan supports it;
otherwise an org-managed KMS key or private Sigstore. **Owner confirms plan
eligibility.**

## B. cosign signature over `SHA256SUMS` (public keyless) — prepared

After public-disclosure approval, sign the manifest the installer and formula
verify against:

```sh
cosign sign-blob --yes --bundle SHA256SUMS.sigstore.json SHA256SUMS
cosign verify-blob --bundle SHA256SUMS.sigstore.json \
  --certificate-identity "<approved_workflow_identity>" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  SHA256SUMS
```

`install.sh` already enforces this verification and fails closed without it.
Public Rekor records the signing identity — **owner approves exposing that
metadata** before this runs publicly.

## C. DEB / RPM GPG signing — prepared

Packages are produced **unsigned** by `scripts/release/packages.sh`. Sign with
the owner's release GPG key:

```sh
# RPM
rpm --define "_gpg_name <OWNER_KEY_ID>" --addsign ok-fleet-*.rpm
# DEB (repo-level signing of the apt Release file is the common path)
dpkg-sig --sign builder ok-fleet_*_*.deb        # or debsign / reprepro with the key
```

nfpm can also sign inline (`rpm.signature.key_file`, `deb.signature.key_file`) if
the owner prefers passing a key path at package time.

## D. macOS Developer ID + notarization — explicit owner actions

The Go linker leaves an **ad-hoc** signature on the arm64 build and the amd64
build is unsigned. For distribution on clean machines (no Gatekeeper prompt), the
owner must:

1. **Enroll / confirm** an Apple Developer Program account (Organization:
   Clouds Sky GmbH) and create a **Developer ID Application** signing certificate;
   install it in the signing host's keychain.
2. **Create an app-specific password** (or App Store Connect API key) for
   `notarytool` and store it in the keychain:
   `xcrun notarytool store-credentials …`.
3. **Sign** each macOS binary with hardened runtime:
   `codesign --force --options runtime --timestamp --sign "Developer ID Application: Clouds Sky GmbH (<TEAMID>)" ok2`
4. **Re-package and re-checksum** the signed binaries (signing changed the bytes),
   regenerate SBOM subjects and the Homebrew `sha256` values.
5. **Notarize** the archive/zip and **staple**:
   `xcrun notarytool submit ok2-…-darwin-*.tar.gz --keychain-profile <profile> --wait`
   then `xcrun stapler staple` (staple the app/zip form Apple accepts).
6. **Verify on a clean machine**: `spctl -a -vv` / `codesign --verify --deep
   --strict` and confirm no Gatekeeper block on a freshly downloaded artifact.
7. **Provide** the Team ID and the exact certificate identity string so the
   release records and the Homebrew/installer identity can reference them.

Items 1, 2 and 7 require the owner's Apple credentials and **cannot** be done by
the pipeline. Steps 3–6 run on an owner-controlled macOS signing host.

## What Run 6 does NOT do

No key/identity creation, no credential storage, no public Rekor entry, no
notarization submission, no repository/tag/visibility change, no publication.
These are the final approved-release actions after Codex's review.
