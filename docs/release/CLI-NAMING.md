# CLI naming — decision and baseline transition (owner-approved)

**Product name: OK Fleet. Repository: `openkubes/ok-fleet`. These stay unchanged.**

## Decision (owner, 2026-12-18)

| Surface | Value |
|---|---|
| Product / repository | **OK Fleet** / `openkubes/ok-fleet` (unchanged) |
| Installed CLI command / binary | **`ok2`** |
| Config directory | **`~/.config/ok2/`** (temp prefix `.ok2-config-*`) |
| Release archive / tarball | `ok2-<ver>-<platform>.tar.gz` (inner `ok2/ok2`) |
| DEB / RPM / Homebrew package handle | **`ok-fleet`** (installs `/usr/bin/ok2`) |
| Internal pipeline env vars | `OK2_*` |

The command is `ok2`; the thing a user installs is `ok-fleet` (`brew install
openkubes/tap/ok-fleet`, `apt install ok-fleet`), and both resolve to the `ok2`
binary. Package handle ≠ command is deliberate and conventional.

## Why `okf` was retired

- The three-letter command `okf` is crowded: the "Open Knowledge Format" / "OKF
  Agent Memory" ecosystem ships a binary literally named `okf` across crates.io,
  PyPI, pub.dev and Hackage, plus `okf-cli`, `okfctl`, `cargo-okf`; its own man
  page notes several unrelated projects ship an `okf` binary.
- A registered EU word mark "OKF" (EU 011961133) and several USPTO "OKF" records
  cover software.
- `ok2` was checked against Homebrew core, Debian/apt, npm and known PATH tools
  and is collision-free. The bare `ok` command was considered and rejected — it
  is itself taken by several tools (ok-bash and its Rust fork, Go task-runners).

## Baseline transition (NOT a silent modification)

The rename changes user-facing strings and the config path that are **compiled
into the binary**, so the release bytes legitimately differ. Per owner
instruction, a NEW, explicit application baseline was established and qualified
in full — the frozen Run 5 baseline was not silently re-pointed.

| | Retired Run 5 app baseline | New qualified ok2 app baseline |
|---|---|---|
| App source commit | `0da273f38640d8e5f8cde4b9702ba36ca7209435` | `78e71446061e79388deb88e9e6aadcaa23e41530` (branch `run-6/app-ok2-baseline`, pure application, no release tooling) |
| darwin-arm64 | `d7ae74a6f1909ca444d8cccea0d38f30aceb8cd498bf1881238582298fd205c5` | `8973dbc9eb5122e806cb1dcb95f55c74cfd9523b9404d67805112bd9950da75c` |
| darwin-amd64 | `f2d5249303d6e8d601d43f750217fe27d7dd2778f788f989f0cc884b5ddcfc5a` | `d27218e0807f60c901dbcea22de79f49af638183ea1adb1f732e0cf5b7269834` |
| linux-arm64 | `c8550366c461cc7e17b9fcd7ef7cfa4f3338fb5dfc1c1acbeda2d8b57857417d` | `55a6cacb681ae1c3030e5fa20254819938e6b09f5b25b317c0fd7d560a6c78fd` |
| linux-amd64 | `6cbde55ead10550de65c1f18688fbbfe3c583cc3c33e5020ff4dc1938e5485ae` | `0885389f586cfb16caa9ac9261d5e6724644ee51c0d1a392bc93bc120e2a0a65` |

The active digests live in `scripts/release/baseline-digests.txt`; the Run 5
digests above are retired and kept here only for audit.

Qualification of the ok2 baseline: `gofmt`/`go vet` clean; full `go test ./...`
and `go test -race` pass; deterministic across repeated runs; all four targets
reproducibly byte-identical (`vcs.modified=false`, go1.27.5, reproducible flags);
`govulncheck` reports no vulnerabilities; `go.mod`/`go.sum` unchanged.

## What the rename touched

- Application (new baseline): config path + temp prefix (`internal/config`),
  help/usage/TUI command strings (`fleetcli`, `internal/tui`), test path
  assertions, capture env `OKF_* → OK2_*` (test harness only), README.
- Release wiring (this PR): installed/built binary name `ok2`, no-clobber guard
  for a foreign `ok2`, archive/tarball `ok2-*`, nfpm package `ok-fleet` →
  `/usr/bin/ok2`, Homebrew formula `ok-fleet.rb` (installs `ok2`), one exact
  cosign identity (unchanged — repo stays `ok-fleet`), workflow `OK2_APP_BASELINE`
  pinned to the new baseline, docs, regression tests (incl. negative cases).
- Deliberately unchanged: product name `OK Fleet`, Go module path
  `github.com/openkubes/ok-fleet`, and the historical discovery/decision records
  under `docs/discovery/` (they accurately document the `okf` collision).
