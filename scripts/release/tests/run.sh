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
cp "$TMP/adhoc" "$TMP/sa/darwin-arm64/ok2"; cp "$TMP/signed" "$TMP/sa/darwin-amd64/ok2"
expect_fail "ad-hoc darwin -> refuse"      sh "$REL/import-macos.sh" "$TMP/rel" "$TMP/sa"
[ -e "$TMP/rel/bin/darwin-arm64/ok2" ] && bad "ad-hoc must not be imported" || ok "ad-hoc not imported"
mkdir -p "$TMP/sb/darwin-arm64" "$TMP/sb/darwin-amd64"
cp "$TMP/signed" "$TMP/sb/darwin-arm64/ok2"; cp "$TMP/signed" "$TMP/sb/darwin-amd64/ok2"
if [ "$(uname -s)" = Darwin ]; then
  # On macOS the importer also runs codesign --verify --strict and spctl, which
  # must reject the synthetic (non-Developer-ID) signature: fail-closed. The
  # positive import path is asserted on Linux (CI), where only the structural
  # Mach-O check applies.
  expect_fail "synthetic signature rejected by codesign/spctl" sh "$REL/import-macos.sh" "$TMP/relok" "$TMP/sb"
  [ -e "$TMP/relok/bin/darwin-arm64/ok2" ] && bad "unverified signature imported" || ok "unverified signature not imported"
else
  expect_ok   "both signed -> import ok"     sh "$REL/import-macos.sh" "$TMP/relok" "$TMP/sb"
  [ -e "$TMP/relok/bin/darwin-arm64/ok2" ] && ok "signed imported into tree" || bad "signed not imported"
fi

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
expect_fail "no user identity override left"  grep -qE "OK[F2]_COSIGN_IDENTITY|OK[F2]_COSIGN_OIDC_ISSUER" "$ROOT/install.sh"

echo "== installer no-clobber guard =="
mkdir -p "$TMP/foreignbin"; printf '#!/bin/sh\n' > "$TMP/foreignbin/ok2"; chmod +x "$TMP/foreignbin/ok2"
out=$(PATH="$TMP/foreignbin:$PATH" OK2_VERSION=x OK2_BINDIR="$TMP/mybin" sh "$ROOT/install.sh" 2>&1 || true)
printf '%s' "$out" | grep -q "existing 'ok2'" && ok "refuses to overwrite foreign ok2" || bad "no-clobber guard"

echo "== workflow fail-closed wiring =="
WF="$ROOT/.github/workflows/release.yml"
expect_fail "no legacy source_sha input"      grep -q "inputs.source_sha" "$WF"
grep -q "app_sha must equal the qualified ok2 app baseline" "$WF" && ok "app_sha asserted == baseline" || bad "app_sha assertion"
grep -q "tooling_sha has no release scripts" "$WF" && ok "tooling presence asserted" || bad "tooling assertion"
grep -q "baseline tree dirty after overlay" "$WF" && ok "clean-tree assertion" || bad "clean-tree assertion"
grep -q "authorize_signing == 'true'" "$WF" && ok "signing gated by authorize_signing" || bad "signing gate"
grep -q "CI will not produce a signature over darwin bytes it cannot verify" "$WF" && ok "apple_signed fail-closed in CI" || bad "apple fail-closed"

echo "== ok2 rename boundaries (new baseline, command vs package) =="
# installed command is ok2; package/formula handle is ok-fleet
grep -q 'target="$bindir/ok2"' "$ROOT/install.sh" && ok "installer target is ok2" || bad "installer target"
grep -q '^name: "ok-fleet"' "$ROOT/packaging/nfpm/nfpm.yaml" && ok "nfpm package name ok-fleet" || bad "nfpm name"
grep -q 'dst: "/usr/bin/ok2"' "$ROOT/packaging/nfpm/nfpm.yaml" && ok "nfpm installs /usr/bin/ok2" || bad "nfpm bin path"
grep -q 'bin.install "ok2"' "$ROOT/packaging/homebrew/ok-fleet.rb" && ok "formula installs ok2" || bad "formula bin"
[ ! -e "$ROOT/packaging/homebrew/okf.rb" ] && ok "legacy okf.rb removed" || bad "legacy okf.rb present"
# the active baseline is the qualified Run 10 (v1.2.0) ok2 app baseline, NOT retired bytes
grep -q 'REL_COMMIT_EXPECTED="ddef0c14c41fad519da58652c9e970a7da38b04a"' "$REL/lib.sh" \
  && ok "lib pins ok2 app baseline" || bad "lib baseline pin"
grep -q 'OK2_APP_BASELINE: "ddef0c14c41fad519da58652c9e970a7da38b04a"' "$ROOT/.github/workflows/release.yml" \
  && ok "workflow pins the same app baseline" || bad "workflow baseline pin"
A=$(awk '$2=="linux-amd64"{print $1}' "$REL/baseline-digests.txt")
[ "$A" = "b4a5a6def9e4939bd57fcb9acd89590f7e871a97cb978b7b9361d93e2f2c1486" ] \
  && ok "active baseline = qualified ok2 digest" || bad "active baseline digest"
[ "$A" != "47e110af8344b84bbccf6552890397e8c7aafdd545843d7c2ecf2fa575f74e74" ] \
  && ok "retired v1.0.1 digest is NOT the active baseline" || bad "v1.0.1 digest still active"
[ "$A" != "fcf09cafe9c66bf6db818c39a1741078057897ecbfc3a843b0488b4f35702be8" ] \
  && ok "pre-branding v1.0.1 candidate digest is NOT the active baseline" || bad "pre-branding digest still active"
[ "$A" != "f51df11ab91a07c2bf875ab5cda6249a6e1a4355ea6568fe25291119c734a047" ] \
  && ok "retired v1.0.0 digest is NOT the active baseline" || bad "v1.0.0 digest still active"
[ "$A" != "0885389f586cfb16caa9ac9261d5e6724644ee51c0d1a392bc93bc120e2a0a65" ] \
  && ok "retired Run 6 digest is NOT the active baseline" || bad "Run6 digest still active"
[ "$A" != "6cbde55ead10550de65c1f18688fbbfe3c583cc3c33e5020ff4dc1938e5485ae" ] \
  && ok "retired Run 5 digest is NOT the active baseline" || bad "Run5 digest still active"
# package versions must be valid for dpkg (start with a digit) and the RPM
# install check must look for the kernel architecture names nfpm produces
W="$ROOT/.github/workflows/release.yml"
grep -qE '^  OK2_RELEASE_TAG: "v[0-9]+\.[0-9]+\.[0-9]+"' "$W" && ok "release tag is vMAJOR.MINOR.PATCH" || bad "release tag format"
[ "$(grep -c '"${OK2_RELEASE_TAG}"' "$W")" = 2 ] && ok "archives and packages use the release tag" || bad "release tag not used consistently"
grep -q '^VERSION=${VERSION#v}' "$REL/packages.sh" && ok "packages strip the v for dpkg/rpm" || bad "package version keeps the v"
mkdir -p "$TMP/fr"; for p in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
  printf '%064d  archives/ok2-v1.0.0-%s.tar.gz\n' 0 "$p"; done > "$TMP/fr/SHA256SUMS"
if sh "$REL/formula.sh" "$TMP/fr" v1.0.0 "$TMP/fr/f.rb" >/dev/null 2>&1 && grep -q 'version "1.0.0"' "$TMP/fr/f.rb" \
   && grep -q 'releases/download/v1.0.0/ok2-v1.0.0-linux-amd64.tar.gz' "$TMP/fr/f.rb" && ! grep -q 'REPLACE_WITH\|APPROVED_TAG' "$TMP/fr/f.rb"; then
  ok "formula: version 1.0.0, tag v1.0.0 URLs, all digests filled"; else bad "formula version/tag rendering"; fi
grep -q 'arm64) rpm_arch=aarch64' "$REL/install-qualify.sh" && grep -q 'amd64) rpm_arch=x86_64' "$REL/install-qualify.sh" \
  && ok "install-qualify maps RPM architectures" || bad "install-qualify RPM arch mapping"
# SBOMs must describe each binary's target platform, not the generating host
S="$REL/sbom.sh"
grep -q 'GOOS=${platform%-\*} GOARCH=${platform#\*-} "$GOBIN/cyclonedx-gomod" bin' "$S" \
  && ok "sbom generator runs with the target GOOS/GOARCH" || bad "sbom generator uses the host platform"
grep -q 'sbom-check.py" "$sbom" "${platform%-\*}" "${platform#\*-}"' "$S" \
  && ok "sbom.sh verifies every SBOM's platform" || bad "sbom.sh does not verify SBOM platform"
sbom() {  # sbom <file> <meta-qualifiers> <component-qualifiers>
  printf '{"metadata":{"component":{"purl":"pkg:golang/x/ok2@v?%s"}},"components":[{"purl":"pkg:golang/a/b@v1?%s&type=module"},{"purl":"pkg:generic/other@1"}]}' "$2" "$3" > "$1"; }
sbom "$TMP/sb-ok.json"   "goarch=arm64&goos=darwin" "goarch=arm64&goos=darwin"
sbom "$TMP/sb-host.json" "goarch=arm64&goos=darwin" "goarch=amd64&goos=linux"
sbom "$TMP/sb-meta.json" "goarch=amd64&goos=linux"  "goarch=arm64&goos=darwin"
sbom "$TMP/sb-none.json" "x=1" "x=1"
printf '{"components":[]}' > "$TMP/sb-empty.json"
expect_ok   "sbom-check: target platform passes"        python3 "$REL/sbom-check.py" "$TMP/sb-ok.json" darwin arm64
expect_fail "sbom-check: host-platform component fails" python3 "$REL/sbom-check.py" "$TMP/sb-host.json" darwin arm64
expect_fail "sbom-check: wrong main component fails"    python3 "$REL/sbom-check.py" "$TMP/sb-meta.json" darwin arm64
expect_fail "sbom-check: missing qualifiers fail"       python3 "$REL/sbom-check.py" "$TMP/sb-none.json" darwin arm64
expect_fail "sbom-check: no Go packages fails"          python3 "$REL/sbom-check.py" "$TMP/sb-empty.json" darwin arm64
# the orchestrator's evidence dir must not dirty the tree before build.sh's gate
grep -q '^rel_git_exclude out$' "$REL/qualify.sh" \
  && ok "qualify excludes its evidence dir from buildvcs" || bad "qualify evidence dir dirties the tree"
# NEGATIVE: no stale okf command/path tokens in the shipped functional tooling
expect_fail "no /usr/bin/okf path"       grep -rIn --exclude-dir=tests "/usr/bin/okf" "$ROOT/packaging" "$REL"
expect_fail "no okf bin.install"         grep -rIn 'install "okf"' "$ROOT/packaging"
expect_fail "no 'command -v okf'"        grep -rIn --exclude-dir=tests "command -v okf" "$REL" "$ROOT/install.sh"
expect_fail "no okf build output path"   grep -rIn --exclude-dir=tests 'bin/\$platform/okf' "$REL"

echo "== package-install qualification is fail-closed (no silent skip) =="
# the undefined-`have` bug silently skipped BOTH package blocks; have() is now real
expect_ok   "have() is defined"             sh -c ". '$REL/lib.sh'; command -v have >/dev/null"
expect_ok   "have detects a present tool"   sh -c ". '$REL/lib.sh'; have sh"
expect_fail "have rejects an absent tool"   sh -c ". '$REL/lib.sh'; have definitely_not_a_real_tool_xyz"
# every package path records an explicit result; none can fall through silently
grep -q 'FAIL no-package-manager' "$REL/install-qualify.sh" && ok "no-manager host fails closed" || bad "no-manager guard"
grep -q 'FAIL deb-missing'        "$REL/install-qualify.sh" && ok "missing .deb fails closed"     || bad "deb-missing guard"
grep -q 'FAIL rpm-missing'        "$REL/install-qualify.sh" && ok "missing .rpm fails closed"     || bad "rpm-missing guard"
# every DEB/RPM step records PASS or FAIL (no bare '&&' that swallows a failure)
expect_fail "no silent '&& echo PASS' in install-qualify" \
  grep -qE '>/dev/null 2>&1 && (smoke|echo "PASS)' "$REL/install-qualify.sh"

echo "== nfpm packaging renders its config (no reliance on nfpm env expansion) =="
grep -q 'nfpm package -f "$rendered"' "$REL/packages.sh" && ok "nfpm uses the rendered config" || bad "nfpm config not rendered"
expect_fail "nfpm is NOT handed the raw template" grep -qE 'nfpm package -f "\$cfg"' "$REL/packages.sh"
grep -q 'unresolved placeholders after render' "$REL/packages.sh" && ok "render is fail-closed on leftover placeholders" || bad "render fail-closed guard"
rtmp=$(mktemp)
sed -e 's|${OK2_ARCH}|amd64|g' -e 's|${OK2_BIN}|/x/ok2|g' -e 's|${OK2_VERSION}|v9|g' \
    "$ROOT/packaging/nfpm/nfpm.yaml" > "$rtmp"
grep -q '[$]{OK2_' "$rtmp" && bad "placeholder survives render" || ok "render leaves no OK2_ placeholder"
grep -q 'src: "/x/ok2"' "$rtmp" && ok "render substitutes the binary src" || bad "render src substitution"
rm -f "$rtmp"

# installer end to end on a flat, GitHub-Release-style layout whose signed
# manifest lists archives/<name> (cosign stubbed; the identity is checked above)
case "$(uname -s)-$(uname -m)" in
  Darwin-arm64) ip=darwin-arm64 ;; Darwin-x86_64) ip=darwin-amd64 ;;
  Linux-aarch64|Linux-arm64) ip=linux-arm64 ;; *) ip=linux-amd64 ;; esac
IR="$TMP/ir"; mkdir -p "$IR/stage/ok2" "$IR/rel/v9.9.9" "$IR/stub" "$IR/home"
printf '#!/bin/sh\nexit 0\n' > "$IR/stage/ok2/ok2"; chmod +x "$IR/stage/ok2/ok2"
printf '#!/bin/sh\nexit 0\n' > "$IR/stub/cosign"; chmod +x "$IR/stub/cosign"
( cd "$IR/stage" && tar -czf "$IR/rel/v9.9.9/ok2-v9.9.9-$ip.tar.gz" ok2 )
h=$( (cd "$IR/rel/v9.9.9" && { sha256sum "ok2-v9.9.9-$ip.tar.gz" 2>/dev/null || shasum -a 256 "ok2-v9.9.9-$ip.tar.gz"; }) | cut -d' ' -f1)
printf '%s  archives/ok2-v9.9.9-%s.tar.gz\n' "$h" "$ip" > "$IR/rel/v9.9.9/SHA256SUMS"; : > "$IR/rel/v9.9.9/SHA256SUMS.sigstore.json"
inst() { env -i HOME="$IR/home" PATH="$IR/stub:/usr/bin:/bin:/usr/sbin:/sbin" OK2_VERSION=v9.9.9 \
  OK2_BASE_URL="file://$IR/rel" OK2_BINDIR="$IR/home/bin" sh "$ROOT/install.sh"; }
if inst >/dev/null 2>&1 && [ -x "$IR/home/bin/ok2" ]; then ok "installer: flat release layout installs ok2"; else bad "installer: flat release layout does not install"; fi
rm -rf "$IR/home"; mkdir -p "$IR/home"; printf 'X' >> "$IR/rel/v9.9.9/ok2-v9.9.9-$ip.tar.gz"
if inst >/dev/null 2>&1 || [ -e "$IR/home/bin/ok2" ]; then bad "installer: tampered archive was installed"; else ok "installer: tampered archive refused"; fi
rm -rf "$IR/home"; mkdir -p "$IR/home"; printf '%064d  archives/other.tar.gz\n' 0 > "$IR/rel/v9.9.9/SHA256SUMS"
if inst >/dev/null 2>&1 || [ -e "$IR/home/bin/ok2" ]; then bad "installer: archive without manifest entry was installed"; else ok "installer: archive without manifest entry refused"; fi

# install-qualify never skips the tarball step (missing VERSION / archive -> FAIL)
grep -q 'FAIL tarball-missing' "$REL/install-qualify.sh" && ! grep -q 'if \[ -f "\$archive" \]; then' "$REL/install-qualify.sh" \
  && ok "install-qualify: missing tarball fails instead of skipping" || bad "install-qualify: tarball step can be skipped"

# verify.sh accepts a flat GitHub Release download and fails closed
VR="$TMP/vr"; mkdir -p "$VR/stub" "$VR/flat"; printf '#!/bin/sh\nexit 0\n' > "$VR/stub/cosign"; chmod +x "$VR/stub/cosign"
printf 'archive' > "$VR/flat/ok2-v9.9.9-linux-amd64.tar.gz"; printf 'pkg' > "$VR/flat/ok-fleet_9.9.9_amd64.deb"
for f in ok2-v9.9.9-linux-amd64.tar.gz ok-fleet_9.9.9_amd64.deb; do
  h=$( { sha256sum "$VR/flat/$f" 2>/dev/null || shasum -a 256 "$VR/flat/$f"; } | cut -d' ' -f1)
  case $f in ok2-*) d=archives ;; *) d=packages ;; esac
  printf '%s  %s/%s\n' "$h" "$d" "$f"; done > "$VR/flat/SHA256SUMS"
printf '%064d  bin/linux-amd64/ok2\n' 0 >> "$VR/flat/SHA256SUMS"; : > "$VR/flat/SHA256SUMS.sigstore.json"
expect_ok   "verify.sh: flat release download verifies"   env PATH="$VR/stub:$PATH" sh "$REL/verify.sh" "$VR/flat"
printf 'X' >> "$VR/flat/ok-fleet_9.9.9_amd64.deb"
expect_fail "verify.sh: tampered flat download fails"     env PATH="$VR/stub:$PATH" sh "$REL/verify.sh" "$VR/flat"
mkdir -p "$VR/empty"; cp "$VR/flat/SHA256SUMS" "$VR/flat/SHA256SUMS.sigstore.json" "$VR/empty/"
expect_fail "verify.sh: no listed artifact present fails" env PATH="$VR/stub:$PATH" sh "$REL/verify.sh" "$VR/empty"

echo ""
echo "TOTAL: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
