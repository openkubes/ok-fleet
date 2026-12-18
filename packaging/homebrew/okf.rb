# OK Fleet (okf) Homebrew formula — macOS, Linux and Linux-on-WSL2.
#
# The release pipeline (scripts/release/formula.sh, driven by the signed
# SHA256SUMS) rewrites APPROVED_TAG and the four SHA-256 values. The bottle
# archives referenced here are the SAME qualified release archives consumed by
# every other channel (installer, DEB, RPM). WSL2 uses the on_linux blocks via
# Linuxbrew.
#
# Working names only. Public tap name (openkubes/tap/okf) and the `okf` binary
# name are owner-gated pending trademark clearance (registered EU/US "OKF" marks).
class Okf < Formula
  desc "Terminal interface for Kubernetes fleets — One Terminal. Any Cluster."
  homepage "https://github.com/openkubes/ok-fleet"
  version "APPROVED_TAG"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/openkubes/ok-fleet/releases/download/APPROVED_TAG/okf-APPROVED_TAG-darwin-arm64.tar.gz"
      sha256 "REPLACE_WITH_RELEASE_SHA256_darwin_arm64"
    end
    on_intel do
      url "https://github.com/openkubes/ok-fleet/releases/download/APPROVED_TAG/okf-APPROVED_TAG-darwin-amd64.tar.gz"
      sha256 "REPLACE_WITH_RELEASE_SHA256_darwin_amd64"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/openkubes/ok-fleet/releases/download/APPROVED_TAG/okf-APPROVED_TAG-linux-arm64.tar.gz"
      sha256 "REPLACE_WITH_RELEASE_SHA256_linux_arm64"
    end
    on_intel do
      url "https://github.com/openkubes/ok-fleet/releases/download/APPROVED_TAG/okf-APPROVED_TAG-linux-amd64.tar.gz"
      sha256 "REPLACE_WITH_RELEASE_SHA256_linux_amd64"
    end
  end

  def install
    bin.install "okf"
    pkgshare.install "THIRD-PARTY-NOTICES.md" if File.exist?("THIRD-PARTY-NOTICES.md")
  end

  def caveats
    "OK Fleet is standalone and needs no OpenKubes Runtime. It reads your " \
    "existing kubeconfig read-only. Run: okf --help"
  end

  test do
    assert_match "OK Fleet", shell_output("#{bin}/okf --help")
  end
end
