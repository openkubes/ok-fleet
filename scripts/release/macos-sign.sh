#!/bin/sh
# macOS Developer ID signing + notarization, run on the OWNER's Mac. Signs the
# darwin binaries, re-packages the darwin archives, notarizes and staples. The
# caller then re-runs checksums.sh and sign.sh so the signature covers the final
# bytes. Needs the owner's Apple credentials — this script creates no identity.
#
# Required environment (owner-provided):
#   OKF_SIGN_IDENTITY   "Developer ID Application: Kubernauts GmbH (TEAMID)"
#                       (the Apple Developer Program membership is Kubernauts GmbH)
#   OKF_NOTARY_PROFILE  notarytool keychain profile name (from store-credentials)
#
# Usage: macos-sign.sh <release-dir> <version>
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init
REL=${1:?usage: macos-sign.sh <release-dir> <version>}
VERSION=${2:?usage: macos-sign.sh <release-dir> <version>}
: "${OKF_SIGN_IDENTITY:?set OKF_SIGN_IDENTITY to your Developer ID Application identity}"
: "${OKF_NOTARY_PROFILE:?set OKF_NOTARY_PROFILE to your notarytool keychain profile}"
need codesign
need xcrun
[ "$(uname -s)" = Darwin ] || die "run on macOS"

for arch in arm64 amd64; do
    bin="$REL/bin/darwin-$arch/okf"
    [ -f "$bin" ] || die "missing $bin"
    log "codesign darwin-$arch (hardened runtime)"
    codesign --force --options runtime --timestamp --sign "$OKF_SIGN_IDENTITY" "$bin"
    codesign --verify --strict --verbose=2 "$bin"
done

# Re-package darwin archives with the signed binaries (linux archives unchanged).
log "re-package darwin archives"
python3 "$REL_ROOT/scripts/release/package.py" --binaries "$REL/bin" \
    --output "$REL/archives" --version "$VERSION" \
    --commit "$(cat "$REL/.commit" 2>/dev/null || git -C "$REL_ROOT" rev-parse HEAD)" \
    --epoch "$(git -C "$REL_ROOT" show -s --format=%ct HEAD)" \
    --docs "$REL_ROOT/LICENSE" "$REL_ROOT/NOTICE" "$REL_ROOT/THIRD-PARTY-NOTICES.md"

for arch in arm64 amd64; do
    ar="$REL/archives/okf-$VERSION-darwin-$arch.tar.gz"
    log "notarize $ar"
    xcrun notarytool submit "$ar" --keychain-profile "$OKF_NOTARY_PROFILE" --wait
    # Stapling a .tar.gz is not supported; notarization is verified online by
    # Gatekeeper on first run. Staple the app bundle form if one is produced.
done

log "darwin binaries signed + notarized. Now re-run checksums.sh then sign.sh so \
the manifest and cosign signature cover the final bytes."
