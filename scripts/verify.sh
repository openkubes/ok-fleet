#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
go_root=$(go env GOROOT)
PATH="$go_root/bin:$PATH"
export PATH GOWORK=off GOTOOLCHAIN=local
unset KUBECONFIG
go version
go env GOOS GOARCH
printf '\nFormatting\n'
unformatted=$(gofmt -l cmd fleetcli internal)
if [ -n "$unformatted" ]; then
    printf '%s\n' "$unformatted"
    exit 1
fi
printf '\nDependency integrity\n'
python3 scripts/bounded.py 120 go mod verify
printf '\nVetting\n'
python3 scripts/bounded.py 180 go vet ./...
printf '\nFixture tests with the race detector\n'
python3 scripts/bounded.py 300 go test -race -count=1 -timeout 25s -v ./...
printf '\nBuild\n'
python3 scripts/bounded.py 180 go build -trimpath ./...
