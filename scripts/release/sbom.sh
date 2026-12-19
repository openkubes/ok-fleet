#!/bin/sh
# Generate and validate a CycloneDX SBOM per target binary. Pinned generator.
# Binds each SBOM to its binary's SHA-256 subject. Mirrors Run 5.
#
# Usage: sbom.sh <binaries-dir> <sbom-out-dir>
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init
rel_assert_source
rel_assert_toolchain

BIN=${1:?usage: sbom.sh <binaries-dir> <sbom-out-dir>}
OUT=${2:?usage: sbom.sh <binaries-dir> <sbom-out-dir>}
mkdir -p "$OUT"

CDXGOMOD_VERSION="v1.12.0"
need go
need python3
# Install the pinned generator into a scratch GOBIN (no global mutation).
GOBIN=$(mktemp -d)
GOFLAGS= GOBIN="$GOBIN" go install \
    "github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@${CDXGOMOD_VERSION}"

for platform in $REL_PLATFORMS; do
    bin="$BIN/$platform/ok2"
    [ -f "$bin" ] || continue
    sbom="$OUT/ok2-$platform.cdx.json"
    log "sbom $platform"
    # cyclonedx-gomod records GOOS/GOARCH from its environment in every package
    # URL, so run it with the binary's target platform, then verify (fail-closed).
    GOOS=${platform%-*} GOARCH=${platform#*-} "$GOBIN/cyclonedx-gomod" bin -json -std \
        -version "$REL_COMMIT" -notimestamp -noserial -output "$sbom" "$bin"
    python3 "$(dirname -- "$0")/sbom-check.py" "$sbom" "${platform%-*}" "${platform#*-}"
    # Capture the embedded build info for the SBOM subject reconciliation; run in
    # the binary's directory so the recorded path does not depend on the builder.
    (cd "$BIN/$platform" && go version -m ok2) > "$OUT/ok2-$platform.buildinfo.txt"
    printf '%s  %s  subject=%s\n' \
        "$(rel_sha256 "$sbom")" "$(basename "$sbom")" "$(rel_sha256 "$bin")"
done

rm -rf "$GOBIN"
log "sbom complete: $OUT"
