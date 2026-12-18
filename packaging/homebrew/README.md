# Homebrew tap — OK Fleet

macOS, Linux and WSL2 (Linuxbrew). Installs the qualified release archive; the
same bytes as every other channel.

Package/formula handle: `ok-fleet`. Installed command: `ok2`.

```sh
brew tap openkubes/tap            # once the tap repo is published (owner-gated)
brew install ok-fleet
ok2 --help
```

- `ok-fleet.rb` is the template. The release pipeline fills the approved tag and
  the four archive SHA-256 values from the signed `SHA256SUMS`:
  `scripts/release/formula.sh <release-dir> <tag>`.
- Homebrew verifies each archive against the formula `sha256`. For end-to-end
  supply-chain verification, also run `scripts/release/verify.sh` (cosign + sums)
  on the downloaded release.
- Naming (owner-approved): product/repo stay OK Fleet / openkubes/ok-fleet; the
  distribution handle is `openkubes/tap/ok-fleet`; the CLI command is `ok2`.
- OK Fleet is standalone; the formula installs no OpenKubes Runtime.
