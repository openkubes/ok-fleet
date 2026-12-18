#!/bin/sh
# Produce the release SHA256SUMS manifest over the shipping artifacts.
# Rule of record: SHA256SUMS is written LAST, covers every shipping file, and
# never references itself. This same manifest is what gets signed (cosign) and
# what the installer and Homebrew formula verify against.
#
# Usage: checksums.sh <release-dir>   (expects bin/ archives/ sbom/ beneath it)
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init

REL=${1:?usage: checksums.sh <release-dir>}
cd "$REL"

set +e
files=$(find archives bin sbom packages -type f 2>/dev/null | LC_ALL=C sort)
set -e
[ -n "$files" ] || die "no artifacts found under $REL (archives/ bin/ sbom/ packages/)"

: > SHA256SUMS
for f in $files; do
    printf '%s  %s\n' "$(rel_sha256 "$f")" "$f"
done | LC_ALL=C sort -k2 > SHA256SUMS

log "wrote $(wc -l < SHA256SUMS) entries to $REL/SHA256SUMS"
