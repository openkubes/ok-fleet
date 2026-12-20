# Verifying releases, and macOS signing status

## What is signed

Each release publishes `SHA256SUMS` (all archives, packages and binaries),
`SHA256SUMS.sigstore.json` (a **keyless Sigstore/cosign signature** over that
manifest, recorded in the public Rekor transparency log), CycloneDX SBOMs and
GitHub **build-provenance attestations** for the archives and packages. The
signing identity is the release workflow itself — no personal key exists:

- identity: `https://github.com/openkubes/ok-fleet/.github/workflows/release.yml@refs/heads/main`
- issuer: `https://token.actions.githubusercontent.com`

## Verify a download

```sh
cosign verify-blob --bundle SHA256SUMS.sigstore.json \
  --certificate-identity https://github.com/openkubes/ok-fleet/.github/workflows/release.yml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  SHA256SUMS
f=ok2-v1.2.0-linux-amd64.tar.gz    # the file you downloaded (packages: packages/<file>)
grep -qx "$(shasum -a 256 "$f" | cut -d' ' -f1)  archives/$f" SHA256SUMS \
  && echo "checksum OK" || echo "CHECKSUM MISMATCH - do not install"
gh attestation verify "$f" -R openkubes/ok-fleet   # optional
```

`SHA256SUMS` names files by their place in the release (`archives/`,
`packages/`, `sbom/`, `bin/`); release-page downloads are flat.
`scripts/release/verify.sh <download-dir>` checks the signature and every
listed file present in the directory (flat or not), fails on any mismatch and
fails if none is found. The installer does both checks automatically and
refuses to install on any mismatch.

The binaries are reproducible: building tag `v1.2.0`'s application baseline with
Go 1.27.5, `-trimpath -buildvcs=true`, `CGO_ENABLED=0`, `GOAMD64=v1`,
`GOARM64=v8.0` yields the digests pinned in `scripts/release/baseline-digests.txt`.

## macOS: ad-hoc signing and Gatekeeper

v1.2.0 is **not** signed with an Apple Developer ID and **not** notarized; that
follows in a later release.

| Binary | Code signature | `spctl` (Gatekeeper) |
|---|---|---|
| `darwin-arm64` (Apple silicon) | ad-hoc, by the Go linker (`codesign -dv ok2` shows `Signature=adhoc`) — required to run on Apple silicon | rejected |
| `darwin-amd64` (Intel; Rosetta on Apple silicon) | none | rejected |

What this means in practice:

- **Installer and Homebrew:** files downloaded by `curl` or Homebrew are not
  quarantined; `ok2` runs normally. Verification is cosign + SHA-256 (above).
- **Archive downloaded with a web browser:** macOS quarantines it and Gatekeeper
  blocks `ok2` ("cannot be opened because the developer cannot be verified").
  Verify the archive first, then remove the attribute:

  ```sh
  xattr -l ok2                               # shows com.apple.quarantine
  xattr -d com.apple.quarantine ok2
  ```

  Do this only for a file whose checksum you verified against the signed
  `SHA256SUMS`. Do not disable Gatekeeper globally.

The trust anchor for v1.2.0 on macOS is therefore the Sigstore signature and the
reproducible build, not Apple's notarization.
