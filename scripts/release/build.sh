#!/bin/sh
# Deterministic, reproducible build of the four release targets from the frozen
# source. Byte-for-byte reproducible: fixed toolchain, trimpath, no cgo, pinned
# microarchitecture, module cache seeded read-only. Mirrors the qualified Run 5
# procedure exactly.
#
# Usage: build.sh <output-dir>
#   GOPROXY=off and a pre-seeded module cache are expected on an isolated builder
#   (run `go mod download` from the clean checkout first).
set -eu
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$SCRIPT_DIR/lib.sh"
rel_init

OUT=${1:?usage: build.sh <output-dir>}
mkdir -p "$OUT/bin"

BASELINE="$SCRIPT_DIR/baseline-digests.txt"
[ -f "$BASELINE" ] || die "missing baseline-digests.txt (frozen Run 5 digests)"

rel_assert_source
rel_assert_toolchain

GOROOT=$(GOTOOLCHAIN="$REL_GO_VERSION" go env GOROOT)
PATH="$GOROOT/bin:$PATH"
export PATH GOTOOLCHAIN=local GOENV=off GOWORK=off
export CGO_ENABLED=0 GOFLAGS=-mod=readonly GOAMD64=v1 GOARM64=v8.0
export SOURCE_DATE_EPOCH="$REL_EPOCH"

log "building commit $REL_COMMIT with $(go version | awk '{print $3}')"
for platform in $REL_PLATFORMS; do
    goos=${platform%-*}
    goarch=${platform#*-}
    mkdir -p "$OUT/bin/$platform"
    log "build $platform"
    GOOS="$goos" GOARCH="$goarch" \
        go build -p=3 -mod=readonly -trimpath -buildvcs=true \
        -o "$OUT/bin/$platform/okf" ./cmd/fleet
    got=$(rel_sha256 "$OUT/bin/$platform/okf")
    rel_assert_baseline "$BASELINE" "$platform" "$got"
    printf '%s  bin/%s/okf  (== frozen baseline)\n' "$got" "$platform"
done

log "build complete and byte-identical to the frozen Run 5 baseline: $OUT/bin"
