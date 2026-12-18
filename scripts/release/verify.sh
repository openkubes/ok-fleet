#!/bin/sh
# Verify a downloaded OK Fleet release: the keyless cosign signature over the
# manifest, then every artifact's SHA-256 against it. This is what the installer
# does, offered as a standalone check for the owner / power users.
#
# Usage: verify.sh <release-dir>
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init
REL=${1:?usage: verify.sh <release-dir>}
cd "$REL"
need cosign
[ -f SHA256SUMS ] && [ -f SHA256SUMS.sigstore.json ] || die "need SHA256SUMS and its .sigstore.json"

cosign verify-blob --bundle SHA256SUMS.sigstore.json \
    --certificate-identity-regexp "${OKF_COSIGN_IDENTITY:-https://github.com/openkubes/ok-fleet/.github/workflows/release.yml@.*}" \
    --certificate-oidc-issuer "${OKF_COSIGN_OIDC_ISSUER:-https://token.actions.githubusercontent.com}" \
    SHA256SUMS
log "cosign signature OK"

if command -v sha256sum >/dev/null 2>&1; then sha256sum -c SHA256SUMS
else shasum -a 256 -c SHA256SUMS; fi
log "all artifact checksums OK"
