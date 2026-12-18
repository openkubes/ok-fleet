# Homebrew tap — OK Fleet (okf)

macOS, Linux and WSL2 (Linuxbrew). Installs the qualified release archive; the
same bytes as every other channel.

```sh
brew tap openkubes/tap            # once the tap repo is published (owner-gated)
brew install okf
okf --help
```

- `okf.rb` is the template. The release pipeline fills the approved tag and the
  four archive SHA-256 values from the signed `SHA256SUMS`:
  `scripts/release/formula.sh <release-dir> <tag>`.
- Homebrew verifies each archive against the formula `sha256`. For end-to-end
  supply-chain verification, also run `scripts/release/verify.sh` (cosign + sums)
  on the downloaded release.
- Working names (`openkubes/tap/okf`, binary `okf`) pending trademark clearance.
- OK Fleet is standalone; the formula installs no OpenKubes Runtime.
