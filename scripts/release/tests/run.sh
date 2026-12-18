#!/bin/sh
# Regression tests for the Run 6 release boundaries, negative cases included.
# Fast, hermetic, no network, no toolchain: generates synthetic Mach-O fixtures
# so the signature gate is tested everywhere.
#
# Covers: reproducibility baseline gate, cosign identity (exact, no bypass),
# macOS import fail-closed, installer no-clobber guard, and the workflow wiring.
set -u
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
REL="$HERE/.."                     # scripts/release
ROOT=$(CDPATH= cd -- "$REL/../.." && pwd)
PASS=0; FAIL=0
ok()   { PASS=$((PASS+1)); printf '  PASS %s\n' "$1"; }
bad()  { FAIL=$((FAIL+1)); printf '  FAIL %s\n' "$1"; }
# expect_fail <label> <cmd...> : the command MUST exit non-zero
expect_fail() { l=$1; shift; if "$@" >/dev/null 2>&1; then bad "$l (expected failure)"; else ok "$l"; fi; }
expect_ok()   { l=$1; shift; if "$@" >/dev/null 2>&1; then ok "$l"; else bad "$l"; fi; }

TMP=$(mktemp -d); trap 'rm -rf "$TMP"' EXIT

# --- synthetic Mach-O fixtures (LE 64-bit, one LC_CODE_SIGNATURE) --------------
python3 - "$TMP" <<'PY'
import struct, sys, os
tmp = sys.argv[1]
def macho(flags=None, signed=True):
    # header (LE 64-bit)
    ncmds = 1 if signed else 0
    sizeofcmds = 16 if signed else 0
    hdr = b"\xcf\xfa\xed\xfe" + struct.pack("<IIIIIII",
        0x0100000c, 0, 2, ncmds, sizeofcmds, 0, 0)
    body = b""
    if signed:
        dataoff = 32 + 16
        # CodeDirectory: magic,length,version,flags
        cd = struct.pack(">IIII", 0xFADE0C02, 16, 0x20400, flags)
        blob = struct.pack(">III", 0xFADE0CC0, 20 + len(cd), 1) + \
               struct.pack(">II", 0, 20) + cd
        lc = struct.pack("<IIII", 0x1D, 16, dataoff, len(blob))
        body = lc + blob
    return hdr + body
open(os.path.join(tmp, "signed"), "wb").write(macho(flags=0x0, signed=True))
open(os.path.join(tmp, "adhoc"),  "wb").write(macho(flags=0x2, signed=True))
open(os.path.join(tmp, "unsigned"),"wb").write(macho(signed=False))
PY

echo "== machosig.py classification =="
expect_ok   "signed binary -> exit 0"      python3 "$REL/machosig.py" "$TMP/signed"
expect_fail "ad-hoc binary -> non-zero"    python3 "$REL/machosig.py" "$TMP/adhoc"
expect_fail "unsigned binary -> non-zero"  python3 "$REL/machosig.py" "$TMP/unsigned"
expect_fail "non-macho -> non-zero"        sh -c "head -c 64 /dev/zero > $TMP/z; python3 '$REL/machosig.py' $TMP/z"
[ "$(python3 "$REL/machosig.py" "$TMP/signed")" = signed ] && ok "signed classified 'signed'" || bad "signed classification"
[ "$(python3 "$REL/machosig.py" "$TMP/adhoc" 2>/dev/null)" = adhoc ] && ok "adhoc classified 'adhoc'" || bad "adhoc classification"

echo "== import-macos.sh fail-closed =="
mkdir -p "$TMP/rel"
expect_fail "missing darwin -> refuse"     sh "$REL/import-macos.sh" "$TMP/rel" "$TMP/none"
mkdir -p "$TMP/sa/darwin-arm64" "$TMP/sa/darwin-amd64"
cp "$TMP/adhoc" "$TMP/sa/darwin-arm64/okf"; cp "$TMP/signed" "$TMP/sa/darwin-amd64/okf"
expect_fail "ad-hoc darwin -> refuse"      sh "$REL/import-macos.sh" "$TMP/rel" "$TMP/sa"
[ -e "$TMP/rel/bin/darwin-arm64/okf" ] && bad "ad-hoc must not be imported" || ok "ad-hoc not imported"
mkdir -p "$TMP/sb/darwin-arm64" "$TMP/sb/darwin-amd64"
cp "$TMP/signed" "$TMP/sb/darwin-arm64/okf"; cp "$TMP/signed" "$TMP/sb/darwin-amd64/okf"
expect_ok   "both signed -> import ok"     sh "$REL/import-macos.sh" "$TMP/relok" "$TMP/sb"
[ -e "$TMP/relok/bin/darwin-arm64/okf" ] && ok "signed imported into tree" || bad "signed not imported"

echo "== reproducibility baseline gate =="
. "$REL/lib.sh"
GOOD=$(awk '$2=="linux-amd64"{print $1}' "$REL/baseline-digests.txt")
expect_ok   "matching digest passes"       sh -c ". '$REL/lib.sh'; rel_assert_baseline '$REL/baseline-digests.txt' linux-amd64 '$GOOD'"
expect_fail "wrong digest fails"           sh -c ". '$REL/lib.sh'; rel_assert_baseline '$REL/baseline-digests.txt' linux-amd64 deadbeef"
expect_fail "unknown platform fails"       sh -c ". '$REL/lib.sh'; rel_assert_baseline '$REL/baseline-digests.txt' linux-riscv '$GOOD'"

echo "== cosign identity: exact, single, no bypass =="
ID="https://github.com/openkubes/ok-fleet/.github/workflows/release.yml@refs/heads/main"
for f in "$REL/lib.sh" "$ROOT/install.sh" "$ROOT/.github/workflows/release.yml"; do
  grep -qF "$ID" "$f" && ok "exact identity present in $(basename "$f")" || bad "identity missing in $(basename "$f")"
done
expect_fail "no identity regex in sign.sh"    grep -q "certificate-identity-regexp" "$REL/sign.sh"
expect_fail "no identity regex in verify.sh"  grep -q "certificate-identity-regexp" "$REL/verify.sh"
expect_fail "no identity regex in install.sh" grep -q "certificate-identity-regexp" "$ROOT/install.sh"
expect_fail "no identity regex in workflow"   grep -q "certificate-identity-regexp" "$ROOT/.github/workflows/release.yml"
expect_fail "no user identity override left"  grep -qE "OKF_COSIGN_IDENTITY|OKF_COSIGN_OIDC_ISSUER" "$ROOT/install.sh"

echo "== installer no-clobber guard =="
mkdir -p "$TMP/foreignbin"; printf '#!/bin/sh\n' > "$TMP/foreignbin/okf"; chmod +x "$TMP/foreignbin/okf"
out=$(PATH="$TMP/foreignbin:$PATH" OKF_VERSION=x OKF_BINDIR="$TMP/mybin" sh "$ROOT/install.sh" 2>&1 || true)
printf '%s' "$out" | grep -q "existing 'okf'" && ok "refuses to overwrite foreign okf" || bad "no-clobber guard"

echo "== workflow fail-closed wiring =="
WF="$ROOT/.github/workflows/release.yml"
expect_fail "no legacy source_sha input"      grep -q "inputs.source_sha" "$WF"
grep -q "app_sha must equal the frozen Run 5 baseline" "$WF" && ok "app_sha asserted == baseline" || bad "app_sha assertion"
grep -q "tooling_sha has no release scripts" "$WF" && ok "tooling presence asserted" || bad "tooling assertion"
grep -q "frozen tree dirty after overlay" "$WF" && ok "clean-tree assertion" || bad "clean-tree assertion"
grep -q "authorize_signing == 'true'" "$WF" && ok "signing gated by authorize_signing" || bad "signing gate"
grep -q "CI will not produce a signature over darwin bytes it cannot verify" "$WF" && ok "apple_signed fail-closed in CI" || bad "apple fail-closed"

echo ""
echo "TOTAL: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
