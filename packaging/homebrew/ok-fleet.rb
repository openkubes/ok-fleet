# OK Fleet Homebrew formula — macOS, Linux and Linux-on-WSL2.
#
# Package (formula/tap) name: ok-fleet. Installed command: ok2.
#
# The release pipeline (scripts/release/formula.sh, driven by the signed
# SHA256SUMS) rewrites APPROVED_TAG and the four SHA-256 values. The bottle
# archives referenced here are the SAME qualified release archives consumed by
# every other channel (installer, DEB, RPM). WSL2 uses the on_linux blocks via
# Linuxbrew.
#
# Naming (owner-approved): product/repo stay "OK Fleet" / openkubes/ok-fleet;
# the CLI command is "ok2" (resolves the crowded "okf" binary-name collision);
# the distribution/package handle is "ok-fleet" (tap openkubes/tap/ok-fleet).
class OkFleet < Formula
  desc "Terminal interface for Kubernetes fleets — One Terminal. Any Cluster."
  homepage "https://github.com/openkubes/ok-fleet"
  version "APPROVED_TAG"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/openkubes/ok-fleet/releases/download/APPROVED_TAG/ok2-APPROVED_TAG-darwin-arm64.tar.gz"
      sha256 "REPLACE_WITH_RELEASE_SHA256_darwin_arm64"
    end
    on_intel do
      url "https://github.com/openkubes/ok-fleet/releases/download/APPROVED_TAG/ok2-APPROVED_TAG-darwin-amd64.tar.gz"
      sha256 "REPLACE_WITH_RELEASE_SHA256_darwin_amd64"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/openkubes/ok-fleet/releases/download/APPROVED_TAG/ok2-APPROVED_TAG-linux-arm64.tar.gz"
      sha256 "REPLACE_WITH_RELEASE_SHA256_linux_arm64"
    end
    on_intel do
      url "https://github.com/openkubes/ok-fleet/releases/download/APPROVED_TAG/ok2-APPROVED_TAG-linux-amd64.tar.gz"
      sha256 "REPLACE_WITH_RELEASE_SHA256_linux_amd64"
    end
  end

  def install
    bin.install "ok2"
    pkgshare.install "THIRD-PARTY-NOTICES.md" if File.exist?("THIRD-PARTY-NOTICES.md")
  end

  def caveats
    "OK Fleet is standalone and needs no OpenKubes Runtime. It reads your " \
    "existing kubeconfig read-only. Run: ok2 --help"
  end

  test do
    assert_match "OK Fleet", shell_output("#{bin}/ok2 --help")
  end
end
