#!/bin/sh
# Keyless cosign signature over the final SHA256SUMS manifest (GitHub OIDC /
# ambient Sigstore identity). One signature covers every listed artifact —
# archives, binaries, SBOMs and DEB/RPM packages. No keys, no infrastructure.
#
# Run this AFTER the manifest is final (i.e. after macOS Developer-ID signing, if
# used, and the subsequent re-checksum). In CI the sign job does the same thing.
#
# Usage: sign.sh <release-dir>
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init
REL=${1:?usage: sign.sh <release-dir>}
need cosign
[ -f "$REL/SHA256SUMS" ] || die "no SHA256SUMS in $REL (run checksums.sh first)"
cd "$REL"

COSIGN_YES=true cosign sign-blob --bundle SHA256SUMS.sigstore.json SHA256SUMS

# Verify immediately. Identity defaults to the release workflow; override via
# OKF_COSIGN_IDENTITY / OKF_COSIGN_OIDC_ISSUER for a local operator identity.
cosign verify-blob --bundle SHA256SUMS.sigstore.json \
    --certificate-identity-regexp "${OKF_COSIGN_IDENTITY:-https://github.com/openkubes/ok-fleet/.github/workflows/release.yml@.*}" \
    --certificate-oidc-issuer "${OKF_COSIGN_OIDC_ISSUER:-https://token.actions.githubusercontent.com}" \
    SHA256SUMS

log "signed + verified SHA256SUMS -> SHA256SUMS.sigstore.json"
