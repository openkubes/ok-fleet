#!/bin/sh
# OK Fleet (okf) standalone installer — rootless, verification-mandatory.
#
#   curl -fsSL https://.../install.sh | sh
#
# Guarantees (fail-closed on every one):
#   * detects OS/arch (macOS, Linux, Linux-on-WSL2; amd64/arm64),
#   * downloads the matching qualified release archive and the signed manifest,
#   * verifies the cosign signature over SHA256SUMS against ONE exact, immutable
#     GitHub Actions workflow identity (no regex, no env override, no bypass),
#   * verifies the archive's SHA-256 against that manifest (integrity),
#   * refuses to overwrite an existing, unmanaged `okf` on PATH (naming collision),
#   * installs rootless into ~/.local/bin (no sudo, no system paths),
#   * installs independently of the OpenKubes Runtime.
#
# Nothing is installed unless BOTH the signature and the checksum verify.
#
# Configuration (environment): OKF_VERSION (release tag), OKF_BASE_URL (artifact
# base URL), OKF_BINDIR (install dir). The signing identity is NOT configurable.
set -eu

OWNER_REPO="openkubes/ok-fleet"
: "${OKF_BASE_URL:=https://github.com/${OWNER_REPO}/releases/download}"

# ONE exact, immutable signing identity. Not overridable — a user-settable
# identity would be a verification bypass. Must match scripts/release/sign.sh,
# scripts/release/verify.sh and .github/workflows/release.yml exactly.
COSIGN_IDENTITY="https://github.com/openkubes/ok-fleet/.github/workflows/release.yml@refs/heads/main"
COSIGN_ISSUER="https://token.actions.githubusercontent.com"

say()  { printf '%s\n' "$*" >&2; }
die()  { printf 'install: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

detect_platform() {
    os=$(uname -s) ; arch=$(uname -m)
    case "$os" in
        Linux)  goos=linux ;;
        Darwin) goos=darwin ;;
        *) die "unsupported OS: $os" ;;
    esac
    case "$arch" in
        x86_64|amd64)  goarch=amd64 ;;
        aarch64|arm64) goarch=arm64 ;;
        *) die "unsupported architecture: $arch" ;;
    esac
    PLATFORM="$goos-$goarch"
    if [ "$goos" = linux ] && grep -qiE 'microsoft|wsl' /proc/version 2>/dev/null; then
        say "detected Linux on WSL2 ($PLATFORM)"
    else
        say "detected $PLATFORM"
    fi
}

fetch() {  # fetch <url> <dest>
    if have curl; then curl -fsSL "$1" -o "$2"
    elif have wget; then wget -qO "$2" "$1"
    else die "need curl or wget"; fi
}

sha_verify() {  # sha_verify <manifest> <file-relative-name> in cwd
    if have sha256sum; then
        grep " $2\$" "$1" | sha256sum -c - >/dev/null 2>&1
    elif have shasum; then
        grep " $2\$" "$1" | shasum -a 256 -c - >/dev/null 2>&1
    else die "need sha256sum or shasum"; fi
}

main() {
    detect_platform
    have tar || die "need tar"

    version=${OKF_VERSION:-}
    [ -n "$version" ] || die "set OKF_VERSION to the release tag to install \
(automatic 'latest' resolution is enabled once the owner publishes a release)"

    bindir=${OKF_BINDIR:-${XDG_BIN_HOME:-$HOME/.local/bin}}
    target="$bindir/okf"

    # Naming-collision guard: never overwrite an existing `okf` that this
    # installer does not manage (a different tool named okf may be on PATH).
    existing=$(command -v okf 2>/dev/null || true)
    if [ -n "$existing" ] && [ "$existing" != "$target" ]; then
        die "an existing 'okf' is already on PATH at $existing. Refusing to \
overwrite it. Set OKF_BINDIR to a dedicated directory, or remove/rename the \
existing binary first. (OK Fleet's CLI name is under review — see docs.)"
    fi

    archive="okf-${version}-${PLATFORM}.tar.gz"
    base="${OKF_BASE_URL}/${version}"

    tmp=$(mktemp -d) ; trap 'rm -rf "$tmp"' EXIT INT TERM
    cd "$tmp"

    say "downloading $archive"
    fetch "$base/$archive"                     "$archive"
    fetch "$base/SHA256SUMS"                   "SHA256SUMS"
    fetch "$base/SHA256SUMS.sigstore.json"     "SHA256SUMS.sigstore.json"

    # 1) MANDATORY signature verification over the manifest — EXACT identity.
    have cosign || die "cosign is required to verify the release signature. \
Install it (https://docs.sigstore.dev/cosign/installation/) and re-run. \
Verification is mandatory and cannot be skipped."
    say "verifying cosign signature over SHA256SUMS"
    cosign verify-blob \
        --bundle "SHA256SUMS.sigstore.json" \
        --certificate-identity "$COSIGN_IDENTITY" \
        --certificate-oidc-issuer "$COSIGN_ISSUER" \
        "SHA256SUMS" >/dev/null 2>&1 \
        || die "SIGNATURE VERIFICATION FAILED — aborting. Do not install."

    # 2) MANDATORY checksum verification of the archive against the signed manifest.
    say "verifying archive checksum"
    sha_verify "SHA256SUMS" "archives/$archive" \
        || sha_verify "SHA256SUMS" "$archive" \
        || die "CHECKSUM VERIFICATION FAILED — aborting. Do not install."

    # 3) Rootless install.
    datadir=${XDG_DATA_HOME:-$HOME/.local/share}/okf
    mkdir -p "$bindir" "$datadir"
    tar -xzf "$archive"
    src=$(find . -type f -name okf | head -1)
    [ -n "$src" ] || die "archive did not contain the okf binary"
    install -m 0755 "$src" "$target" 2>/dev/null || {
        cp "$src" "$target" && chmod 0755 "$target"; }
    for d in LICENSE NOTICE THIRD-PARTY-NOTICES.md README.txt; do
        f=$(find . -type f -name "$d" | head -1) && [ -n "$f" ] && cp "$f" "$datadir/" || true
    done

    say "installed okf ${version} to $target (rootless, verified)"
    case ":$PATH:" in
        *":$bindir:"*) : ;;
        *) say "note: $bindir is not on PATH. Add it:  export PATH=\"$bindir:\$PATH\"" ;;
    esac
    "$target" --help >/dev/null 2>&1 && say "self-check: okf --help OK" || true
}

main "$@"
