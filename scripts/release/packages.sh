#!/bin/sh
# Build DEB and RPM packages for amd64 and arm64 from the already-built binaries,
# using nfpm. No compilation here — the qualified binary is packaged unchanged,
# so every channel ships identical bytes. Signing is owner-gated (see
# docs/release/DISTRIBUTION.md) and is NOT performed by this script.
#
# Usage: packages.sh <binaries-dir> <packages-out-dir> <version>
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init

BIN=${1:?usage: packages.sh <binaries-dir> <out-dir> <version>}
OUT=${2:?usage: packages.sh <binaries-dir> <out-dir> <version>}
VERSION=${3:?usage: packages.sh <binaries-dir> <out-dir> <version>}
VERSION=${VERSION#v}   # release tag v1.0.0 -> package version 1.0.0 (dpkg/rpm)
mkdir -p "$OUT"
need nfpm
rel_assert_source
export SOURCE_DATE_EPOCH="$REL_EPOCH"

cfg="$REL_ROOT/packaging/nfpm/nfpm.yaml"
cd "$REL_ROOT"   # so relative LICENSE/NOTICE paths resolve

for arch in amd64 arm64; do
    bin="$BIN/linux-$arch/ok2"
    [ -f "$bin" ] || die "missing binary for linux-$arch"
    # Render the nfpm config ourselves. nfpm's own ${VAR} expansion is NOT relied
    # upon: nfpm v2.43.0 does not expand ${OK2_BIN} in contents[].src (it globs
    # the literal string and fails "no matching files"). A sed render is
    # deterministic and version-independent, and we assert no placeholder slips
    # through, so packaging fails closed rather than producing an empty package.
    rendered="$OUT/.nfpm-linux-$arch.yaml"
    sed -e "s|\${OK2_ARCH}|$arch|g" \
        -e "s|\${OK2_BIN}|$bin|g" \
        -e "s|\${OK2_VERSION}|$VERSION|g" \
        "$cfg" > "$rendered"
    ! grep -q '[$]{OK2_' "$rendered" || die "nfpm config has unresolved placeholders after render"
    nfpm package -f "$rendered" -p deb -t "$OUT/"
    nfpm package -f "$rendered" -p rpm -t "$OUT/"
    rm -f "$rendered"
    log "packaged linux-$arch (deb, rpm)"
done

log "packages built: $OUT (UNSIGNED — owner signing step required before publish)"
