#!/bin/sh
# Import Developer-ID-signed + notarized macOS binaries into the release tree and
# verify them FAIL-CLOSED, BEFORE the final SHA256SUMS and cosign signature are
# produced. If apple_signed is claimed but the signed artifacts are missing,
# unsigned, or ad-hoc, this exits non-zero and nothing is finalized.
#
# Usage: import-macos.sh <release-dir> <signed-darwin-dir>
#   <signed-darwin-dir> holds the signed binaries as <platform>/okf
#   (e.g. darwin-arm64/okf, darwin-amd64/okf).
#
# Checks (every darwin target):
#   1. present          — else fail "claimed but missing".
#   2. non-ad-hoc Mach-O code signature (machosig.py) — runs everywhere, so an
#      ad-hoc/unsigned binary can never pass as Developer-ID signed.
#   3. on macOS only: `codesign --verify --strict` and `spctl -a -t exec`
#      (Gatekeeper / notarization). On non-macOS these can't run; the script
#      refuses to assert notarization and says so (it does not silently skip).
set -eu
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$SCRIPT_DIR/lib.sh"
rel_init

REL=${1:?usage: import-macos.sh <release-dir> <signed-darwin-dir>}
SIGNED=${2:?usage: import-macos.sh <release-dir> <signed-darwin-dir>}
need python3

darwin="darwin-arm64 darwin-amd64"
on_macos=0; [ "$(uname -s)" = Darwin ] && on_macos=1

for platform in $darwin; do
    bin="$SIGNED/$platform/okf"
    [ -f "$bin" ] || die "apple_signed claimed, but signed binary is MISSING: $bin"

    state=$(python3 "$SCRIPT_DIR/machosig.py" "$bin" || true)
    case "$state" in
        signed) : ;;
        adhoc)    die "$platform is AD-HOC signed, not Developer ID — refusing" ;;
        unsigned) die "$platform has NO code signature — refusing" ;;
        *)        die "$platform is not a thin Mach-O binary ($state) — refusing" ;;
    esac

    if [ "$on_macos" = 1 ]; then
        codesign --verify --strict --verbose=2 "$bin" \
            || die "$platform failed codesign --verify --strict"
        spctl -a -t exec -vv "$bin" \
            || die "$platform failed Gatekeeper/notarization check (spctl)"
        log "$platform: codesign + notarization verified"
    else
        log "$platform: non-ad-hoc signature verified (NOTE: run on macOS to \
assert the Developer ID chain + notarization via codesign/spctl)"
    fi

    mkdir -p "$REL/bin/$platform"
    cp "$bin" "$REL/bin/$platform/okf"
    log "$platform: imported signed binary into the release tree"
done

log "macOS signed artifacts imported and verified. Now re-run checksums.sh then \
sign.sh so the final manifest and signature cover these bytes."
