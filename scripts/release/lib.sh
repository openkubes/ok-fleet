# shellcheck shell=sh
# Shared helpers for the OK Fleet release pipeline. POSIX sh. No bashisms.
# Sourced, never executed. Fail-closed: callers set `set -eu` via rel_init.

REL_COMMIT_EXPECTED="31acfb83f757b78a6026e26b65c306e5718b48d8"
REL_GO_VERSION="go1.27.5"
REL_PLATFORMS="darwin-arm64 darwin-amd64 linux-arm64 linux-amd64"

# ONE exact, immutable keyless-signing identity. Must match install.sh and
# .github/workflows/release.yml byte-for-byte (asserted by the identity-drift
# regression test). Never a regex; never overridable.
REL_COSIGN_IDENTITY="https://github.com/openkubes/ok-fleet/.github/workflows/release.yml@refs/heads/main"
REL_COSIGN_ISSUER="https://token.actions.githubusercontent.com"

rel_init() {
    set -eu
    umask 077
    LC_ALL=C
    export LC_ALL
    REL_ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
    export REL_ROOT
}

log() { printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*" >&2; }
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

need() {
    command -v "$1" >/dev/null 2>&1 || die "required tool not found: $1"
}

# Non-fatal presence check (used to select which package manager is native to
# the host). Returns success if the tool is on PATH, failure otherwise.
have() {
    command -v "$1" >/dev/null 2>&1
}

# sha256 of a file, bare hex, portable across coreutils and BSD.
rel_sha256() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum -- "$1" | awk '{print $1}'
    else
        shasum -a 256 -- "$1" | awk '{print $1}'
    fi
}

# Add a path to the repo's LOCAL git exclude (.git/info/exclude) if absent, so
# untracked build output does not register as a tree modification for buildvcs.
# Never tracked or committed; a safe no-op outside a git repository.
rel_git_exclude() {
    [ -n "${1:-}" ] || return 0
    _x=$(git -C "$REL_ROOT" rev-parse --git-path info/exclude 2>/dev/null) || return 0
    [ -n "$_x" ] || return 0
    grep -qxF "$1" "$_x" 2>/dev/null || printf '%s\n' "$1" >> "$_x"
}

# Assert the working tree is the exact qualified ok2 app baseline commit and is clean.
rel_assert_source() {
    need git
    commit=$(git -C "$REL_ROOT" rev-parse HEAD)
    [ -z "$(git -C "$REL_ROOT" status --porcelain)" ] ||
        die "working tree is dirty; release builds require a clean checkout"
    if [ "${REL_ALLOW_ANY_COMMIT:-0}" != "1" ]; then
        [ "$commit" = "$REL_COMMIT_EXPECTED" ] ||
            die "HEAD $commit != qualified ok2 app baseline $REL_COMMIT_EXPECTED (set REL_ALLOW_ANY_COMMIT=1 to override for a later approved SHA)"
    fi
    REL_COMMIT=$commit
    REL_EPOCH=$(git -C "$REL_ROOT" show -s --format=%ct HEAD)
    export REL_COMMIT REL_EPOCH
}

# Assert the active Go toolchain is exactly the pinned version. The toolchain
# itself is fetched and cryptographically verified by Go's module checksum
# database (golang.org/toolchain via sum.golang.org); this only asserts the
# effective version so a drifted host toolchain fails closed.
rel_assert_toolchain() {
    need go
    v=$(GOTOOLCHAIN=local go version 2>/dev/null | awk '{print $3}') || v=""
    if [ "$v" != "$REL_GO_VERSION" ]; then
        # Allow the managed toolchain to supply the pinned version.
        v=$(go version 2>/dev/null | awk '{print $3}') || v=""
    fi
    [ "$v" = "$REL_GO_VERSION" ] ||
        die "active Go toolchain is '$v', expected $REL_GO_VERSION (provision it with scripts/release/toolchain.sh)"
}

# Fail-closed reproducibility gate: assert a built binary's digest equals the
# frozen Run 5 baseline. <baseline-file> <platform> <actual-sha256>.
rel_assert_baseline() {
    _want=$(awk -v p="$2" '$2==p {print $1}' "$1")
    [ -n "$_want" ] || die "no baseline digest for $2 in $1"
    [ "$3" = "$_want" ] || die "REPRODUCIBILITY GATE FAILED for $2: built $3 != qualified ok2 app baseline $_want — refusing to ship a binary that is not byte-identical to the qualified ok2 baseline artifact"
}

# Write SHA256SUMS over the given files, relative to $1, deterministically.
# Rule of record: SHA256SUMS is always written LAST and never references itself.
rel_write_sha256sums() {
    _dir=$1
    shift
    ( cd "$_dir" && for f in "$@"; do printf '%s  %s\n' "$(rel_sha256 "$f")" "$f"; done |
        LC_ALL=C sort -k2 ) > "$_dir/SHA256SUMS"
}
