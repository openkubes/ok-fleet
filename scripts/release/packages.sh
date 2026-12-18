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
mkdir -p "$OUT"
need nfpm
rel_assert_source
export SOURCE_DATE_EPOCH="$REL_EPOCH"

cfg="$REL_ROOT/packaging/nfpm/nfpm.yaml"
cd "$REL_ROOT"   # so relative LICENSE/NOTICE paths resolve

for arch in amd64 arm64; do
    bin="$BIN/linux-$arch/okf"
    [ -f "$bin" ] || die "missing binary for linux-$arch"
    OKF_ARCH="$arch" OKF_BIN="$bin" OKF_VERSION="$VERSION" \
        nfpm package -f "$cfg" -p deb -t "$OUT/"
    OKF_ARCH="$arch" OKF_BIN="$bin" OKF_VERSION="$VERSION" \
        nfpm package -f "$cfg" -p rpm -t "$OUT/"
    log "packaged linux-$arch (deb, rpm)"
done

log "packages built: $OUT (UNSIGNED — owner signing step required before publish)"
