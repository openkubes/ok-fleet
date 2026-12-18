# Distribution channels (macOS, Linux, WSL2)

**One source of truth.** Every channel ships the *same* qualified binary produced
by `scripts/release/build.sh` and packaged by `scripts/release/package.py`
(tarball) or `scripts/release/packages.sh` (DEB/RPM via nfpm). No channel rebuilds
from source. OK Fleet stays fully standalone — none of these install or require
the OpenKubes Runtime.

| Channel | Targets | Verification | Install mode |
|---|---|---|---|
| Standalone installer (`install.sh`) | macOS, Linux, WSL2 · amd64/arm64 | **mandatory** cosign signature over `SHA256SUMS` **and** per-archive SHA-256 | rootless → `~/.local/bin` |
| Homebrew (`packaging/homebrew/ok-fleet.rb`) | macOS, Linux, WSL2 (Linuxbrew) · amd64/arm64 | Homebrew verifies the formula `sha256` of each archive | `brew` prefix |
| DEB (`packaging/nfpm`) | Debian/Ubuntu + WSL2-Ubuntu · amd64/arm64 | repo/`apt` GPG signature (owner key) | `/usr/bin/ok2` |
| RPM (`packaging/nfpm`) | Fedora/RHEL/openSUSE · amd64/arm64 | RPM GPG signature (owner key) | `/usr/bin/ok2` |

## Installer guarantees (`install.sh`)

Detects OS/arch (and WSL2 via `/proc/version`), downloads the matching archive +
`SHA256SUMS` + `SHA256SUMS.sigstore.json`, then **fails closed** unless *both* the
cosign signature and the archive checksum verify. Installs rootless (no `sudo`,
XDG paths). Signature identity/issuer are fixed — one exact, immutable workflow identity,
not configurable (no env override). It is the owner.s `release.yml` workflow identity
published.

## WSL2

WSL2 reports as Linux and consumes the **Linux** artifacts unchanged — no
WSL-specific build. All three Linux mechanisms (installer, Linuxbrew, DEB on
WSL2-Ubuntu) apply. Because WSL2 is Windows-hosted it cannot be exercised in the
Linux build containers; its install/upgrade/uninstall qualification is a manual
protocol that reuses `scripts/release/install-qualify.sh` on a real WSL2 distro
(steps in `PERSONAL-ACCEPTANCE.md`). This is a documented owner/QA action.

## GoReleaser vs nfpm — evaluation and decision

**Decision: use nfpm (packaging only); do not adopt GoReleaser's build/release
orchestration.**

- **nfpm** packages an *already-built* binary into DEB/RPM. It performs no
  compilation, so the single-source-of-truth and reproducibility guarantees are
  preserved exactly — the byte-identical qualified binary goes into every package.
  It honours `SOURCE_DATE_EPOCH` for deterministic package metadata. This is the
  minimal tool that does what is needed. **Adopted.**
- **GoReleaser** would own the *build* (its own `ldflags`, build matrix and
  release flow), duplicating and potentially diverging from our pinned,
  checksum-DB-verified toolchain and reproducibility inputs, and coupling release
  to its publishing model. That conflicts with "all channels consume the same
  qualified binaries" and "without compromising existing reproducibility and
  security guarantees." A `builds: [{ builder: prebuilt }]` configuration could
  in principle wrap our binaries, but it adds a dependency and surface area for no
  gain over nfpm + our own scripts. **Not adopted** (revisit only if a future
  need — e.g. many more package formats — justifies it).

Signing of DEB/RPM (GPG) and of `SHA256SUMS` (cosign) is owner-gated — see
`SIGNING.md`. Packages and manifests are produced unsigned by the pipeline and
signed in a separate, approved step.
