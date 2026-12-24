#!/bin/sh
# Diagnostic only. Uses the frozen release build flags and records bytes for comparison.
set -eu
export LC_ALL=C
umask 077
app=$1
tooling=$2
out=$3
cd "$app"
test "$(git rev-parse HEAD)" = baa49a497f802c85b1065bb05da3639013dbbee8
test -z "$(git status --porcelain)"
mkdir -p "$out"
exec > "$out/build.txt" 2>&1
uname -sm
if command -v sw_vers >/dev/null; then sw_vers; fi
if test -f /etc/os-release; then grep -E '^(ID|VERSION_ID)=' /etc/os-release; fi
git --version
git log -1 --format='source=%H tree=%T epoch=%ct'
git rev-parse --is-shallow-repository
git -C "$tooling" log -1 --format='tooling=%H tree=%T'
for input in build.sh lib.sh baseline-digests.txt; do
    shasum -a 256 "$tooling/scripts/release/$input"
done
cp "$tooling/scripts/release/baseline-digests.txt" "$out/expected.txt"
tool_root=$(GOTOOLCHAIN=go1.27.5 go env GOROOT)
PATH="$tool_root/bin:$PATH"
export PATH GOTOOLCHAIN=local GOENV=off GOWORK=off
export CGO_ENABLED=0 GOFLAGS=-mod=readonly GOAMD64=v1 GOARM64=v8.0
export SOURCE_DATE_EPOCH="$(git show -s --format=%ct HEAD)"
go version
test "$(go version | awk '{print $3}')" = go1.27.5
go env -json GOHOSTOS GOHOSTARCH GOOS GOARCH GOVERSION GOROOT GOTOOLDIR GOCACHE GOENV GOWORK GOTOOLCHAIN GOPATH GOMODCACHE CGO_ENABLED GOFLAGS GOAMD64 GOARM64 GOEXPERIMENT GOFIPS140
tool_dir=$(go env GOTOOLDIR)
shasum -a 256 "$(command -v go)" "$tool_dir/compile" "$tool_dir/link"
go tool compile -V=full
go tool link -V=full
go mod download
for target in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
    binary="$out/$target.ok2"
    printf 'GOOS=%s GOARCH=%s go build -p=3 -mod=readonly -trimpath -buildvcs=true -o <output> ./cmd/fleet\n' "${target%-*}" "${target#*-}"
    GOOS=${target%-*} GOARCH=${target#*-} go build -p=3 -mod=readonly -trimpath -buildvcs=true -o "$binary" ./cmd/fleet
    go version -m "$binary" > "$out/$target.metadata.txt"
    go tool buildid "$binary" > "$out/$target.buildid.txt"
    shasum -a 256 "$binary"
    wc -c "$binary"
done
test -z "$(git status --porcelain)"
