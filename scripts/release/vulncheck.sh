#!/bin/sh
# Vulnerability scan with govulncheck across source, package, module and binary
# modes for every target. Pinned scanner. By default scans against the LIVE Go
# vulnerability database so a release re-establishes clearance at release time
# (Run 5's frozen snapshot is point-in-time only). Pass a db dir in OK2_VULNDB
# to pin a snapshot for an air-gapped reproducible scan.
#
# Usage: vulncheck.sh <binaries-dir> <out-dir>
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init
rel_assert_source
rel_assert_toolchain

BIN=${1:?usage: vulncheck.sh <binaries-dir> <out-dir>}
OUT=${2:?usage: vulncheck.sh <binaries-dir> <out-dir>}
mkdir -p "$OUT"

GOVULN_VERSION="v1.11.0"
need go
GOBIN=$(mktemp -d)
GOFLAGS= GOBIN="$GOBIN" go install "golang.org/x/vuln/cmd/govulncheck@${GOVULN_VERSION}"
gv="$GOBIN/govulncheck"

db_args=""
if [ -n "${OK2_VULNDB:-}" ]; then
    db_args="-db file://$OK2_VULNDB"
    log "using pinned vulndb snapshot: $OK2_VULNDB"
else
    log "using live vulnerability database (vuln.go.dev)"
fi

status=0
# Module-level coverage of the command's graph.
# shellcheck disable=SC2086
"$gv" -C cmd/fleet $db_args -scan module -show verbose \
    > "$OUT/govuln-module.txt" 2>&1 || status=$?

for platform in $REL_PLATFORMS; do
    goos=${platform%-*}; goarch=${platform#*-}
    bin="$BIN/$platform/ok2"
    log "vulncheck $platform (source, package, binary)"
    # shellcheck disable=SC2086
    GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
        "$gv" $db_args -show traces ./... \
        > "$OUT/govuln-source-$platform.txt" 2>&1 || status=$?
    # shellcheck disable=SC2086
    GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
        "$gv" $db_args -scan package ./cmd/fleet \
        > "$OUT/govuln-package-$platform.txt" 2>&1 || status=$?
    [ -f "$bin" ] || continue
    # shellcheck disable=SC2086
    "$gv" $db_args -mode binary "$bin" \
        > "$OUT/govuln-binary-$platform.txt" 2>&1 || status=$?
done

rm -rf "$GOBIN"
# govulncheck exits non-zero when vulnerabilities are found; surface that.
if [ "$status" -ne 0 ]; then
    log "govulncheck reported findings or an error (exit $status) — review $OUT"
    exit "$status"
fi
log "vulncheck complete: no findings"
