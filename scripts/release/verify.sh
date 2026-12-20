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
    --certificate-identity "$REL_COSIGN_IDENTITY" \
    --certificate-oidc-issuer "$REL_COSIGN_ISSUER" \
    SHA256SUMS
log "cosign signature OK"

# Verify every listed artifact that is present, either at its manifest path
# (archives/..., a full release directory) or under its file name (a flat
# GitHub Release download). Any mismatch fails; finding none fails.
sha256() {
    if command -v sha256sum >/dev/null 2>&1; then sha256sum < "$1" | awk '{ print $1 }'
    else shasum -a 256 < "$1" | awk '{ print $1 }'; fi
}
verified=0
while read -r want path; do
    f=$path
    [ -f "$f" ] || f=${path##*/}
    [ -f "$f" ] || continue
    [ "$(sha256 "$f")" = "$want" ] || die "CHECKSUM MISMATCH: $f"
    log "OK $f"
    verified=$((verified + 1))
done < SHA256SUMS
[ "$verified" -gt 0 ] || die "no artifact listed in SHA256SUMS found in $REL"
log "$verified artifact checksum(s) OK against the signed manifest"
