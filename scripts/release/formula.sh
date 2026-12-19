#!/bin/sh
# Generate the final Homebrew formula from the signed release manifest. Fills the
# approved tag and the four archive SHA-256 values from SHA256SUMS. Keeps the
# formula simple and maintainable — one template, values injected from the
# single source of truth. macOS/Linux/WSL2 (Linuxbrew).
#
# Usage: formula.sh <release-dir> <tag> [out.rb]
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init
REL=${1:?usage: formula.sh <release-dir> <tag> [out.rb]}
TAG=${2:?usage: formula.sh <release-dir> <tag> [out.rb]}
OUT=${3:-$REL/ok-fleet.rb}
[ -f "$REL/SHA256SUMS" ] || die "no SHA256SUMS in $REL"

sha() {  # sha <platform>
    grep "archives/ok2-$TAG-$1.tar.gz\$" "$REL/SHA256SUMS" | awk '{print $1}'
}
da=$(sha darwin-arm64); di=$(sha darwin-amd64); la=$(sha linux-arm64); li=$(sha linux-amd64)
for v in "$da" "$di" "$la" "$li"; do
    [ -n "$v" ] || die "missing archive digest in SHA256SUMS for tag $TAG"
done

tmpl="$REL_ROOT/packaging/homebrew/ok-fleet.rb"
sed \
  -e "s|version \"APPROVED_TAG\"|version \"${TAG#v}\"|" \
  -e "s|APPROVED_TAG|$TAG|g" \
  -e "s|REPLACE_WITH_RELEASE_SHA256_darwin_arm64|$da|" \
  -e "s|REPLACE_WITH_RELEASE_SHA256_darwin_amd64|$di|" \
  -e "s|REPLACE_WITH_RELEASE_SHA256_linux_arm64|$la|" \
  -e "s|REPLACE_WITH_RELEASE_SHA256_linux_amd64|$li|" \
  "$tmpl" > "$OUT"
log "wrote $OUT (tag $TAG)"
