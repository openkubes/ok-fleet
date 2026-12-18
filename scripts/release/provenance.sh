#!/bin/sh
# Capture build provenance for the release: source identity, toolchain, embedded
# build records, and reproducibility inputs. No secrets.
#
# Usage: provenance.sh <binaries-dir> <out-dir>
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init
rel_assert_source
rel_assert_toolchain

BIN=${1:?usage: provenance.sh <binaries-dir> <out-dir>}
OUT=${2:?usage: provenance.sh <binaries-dir> <out-dir>}
mkdir -p "$OUT"

{
    printf 'source_commit %s\n' "$REL_COMMIT"
    printf 'source_epoch %s\n' "$REL_EPOCH"
    printf 'toolchain %s\n' "$(GOTOOLCHAIN="$REL_GO_VERSION" go version | awk '{print $3}')"
    printf 'go_env GOFLAGS=%s CGO_ENABLED=0 GOAMD64=v1 GOARM64=v8.0 -trimpath -buildvcs=true\n' "-mod=readonly"
    printf 'subject %s\n' "$(git -C "$REL_ROOT" rev-parse HEAD)"
} > "$OUT/source.txt"

for platform in $REL_PLATFORMS; do
    bin="$BIN/$platform/ok2"
    [ -f "$bin" ] || continue
    go version -m "$bin" > "$OUT/$platform.go-build.txt"
done

log "provenance captured: $OUT"
