# Toolchain reproduction (go1.27.5)

The build is pinned to **go1.27.5** (`go.mod`). The pin is never lowered to suit
a builder. Two reproducible ways to obtain exactly that toolchain:

## 1. Managed toolchain (default; networked builders and CI)

Go fetches the pinned toolchain itself and verifies it cryptographically:

```sh
GOTOOLCHAIN=go1.27.5 go version   # downloads golang.org/toolchain@…go1.27.5…
```

The toolchain is distributed as the `golang.org/toolchain` module and its
contents are checked against the Go checksum database (`sum.golang.org`). This is
tamper-evident and reproducible with no hard-coded tarball hash. `scripts/release/toolchain.sh`
asserts the effective version is exactly `go1.27.5` and fails closed otherwise;
CI (`.github/workflows/release.yml`) pins it via `setup-go` with
`go-version-file: go.mod`.

> The independent-review sandbox could not use this path only because egress to
> `storage.googleapis.com` was blocked there. That is an environment restriction,
> not a weakness — the mechanism is the standard, verified Go toolchain fetch.

## 2. Air-gapped / container builders

Build inside an official `golang` image pinned **by digest** (already carrying
go1.27.5), or a pre-seeded `$GOROOT`. The digest (or sumdb) is the trust anchor;
no tarball checksum is embedded in our scripts.

Qualified container digests already used for the Run 5 race suite (reuse for the
build, or pin a `golang:1.27.5` image the same way):

```
# linux/arm64 builder/host
golang@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f
# linux/amd64 (under emulation on an arm64 host, or a native amd64 runner)
golang@sha256:98a349c745bacbe5a9d82c4bdf1547eae9ce476a7e40a950b9b3fde86dc958f4
```

In this mode set `GOPROXY=off` with a module cache seeded by `go mod download`
from the clean checkout, mount the source and cache read-only, and use temporary
`GOCACHE`/home — the same isolation the Run 5 qualification used.

## Reproducibility inputs (unchanged from Run 5)

`CGO_ENABLED=0`, `GOFLAGS=-mod=readonly`, `-trimpath`, `-buildvcs=true`,
`GOAMD64=v1`, `GOARM64=v8.0`, `SOURCE_DATE_EPOCH` = commit time. Independent
fresh-cache builders produced byte-identical binaries and archives under these
inputs; `scripts/release/build.sh` encodes them verbatim.
