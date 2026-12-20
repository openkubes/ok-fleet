#!/bin/sh
# Install / upgrade / uninstall qualification for the Linux channels, run inside
# the matching platform container with --network none against a release dir.
# Exercises: tarball (rootless), DEB and RPM. Each step smoke-tests `ok2 --help`
# in an isolated HOME with an empty PATH, proving runtime independence.
#
# WSL2: WSL2 reports as Linux and uses these exact Linux artifacts; because WSL2
# is a Windows-hosted environment it cannot be exercised in this container. The
# manual WSL2 protocol is in docs/release/DISTRIBUTION.md and the personal
# acceptance guide; it reuses this script's steps on a real WSL2 distro.
#
# Usage: install-qualify.sh <release-dir> <platform>   e.g. linux-amd64
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init
REL=${1:?usage: install-qualify.sh <release-dir> <platform>}
PLATFORM=${2:?usage: install-qualify.sh <release-dir> <platform>}
arch=${PLATFORM#*-}
case "$arch" in  # RPM names use the kernel architecture, DEB the Debian one
    arm64) rpm_arch=aarch64 ;; amd64) rpm_arch=x86_64 ;; *) rpm_arch=$arch ;;
esac
EV="${OK2_EVIDENCE:-$REL/qualify-$PLATFORM}"
mkdir -p "$EV"

smoke() {  # smoke <ok2-path> <label>
    home=$(mktemp -d)
    if HOME="$home" PATH=/nonexistent "$1" --help 2>"$EV/$2.err" | grep -q "OK Fleet"; then
        echo "PASS $2" | tee -a "$EV/result.txt"
    else
        echo "FAIL $2" | tee -a "$EV/result.txt"; rm -rf "$home"; return 1
    fi
    rm -rf "$home"
}

: > "$EV/result.txt"

# 1) Tarball rootless install. Never skipped: the release directory must hold
# exactly one archive for this platform (named by VERSION when present, as in a
# local qualification; CI candidates carry no VERSION file).
if [ -f "$REL/VERSION" ]; then pattern="ok2-$(cat "$REL/VERSION")-$PLATFORM.tar.gz"
else pattern="ok2-v*-$PLATFORM.tar.gz"; fi
archives=$(find "$REL/archives" -name "$pattern" 2>/dev/null)
if [ -z "$archives" ] || [ "$(printf '%s\n' "$archives" | wc -l)" -ne 1 ]; then
    echo "FAIL tarball-missing (need exactly one archives/$pattern in $REL)" | tee -a "$EV/result.txt"
else
    d=$(mktemp -d); tar -xzf "$archives" -C "$d"
    smoke "$(find "$d" -type f -name ok2 | head -1)" "tarball-install"
    rm -rf "$d"
fi

# 2+3) Native package channel. nfpm builds BOTH a DEB and an RPM, but a given
# qualification host carries exactly one package manager. We test the manager
# that is present and record an explicit result for every applicable step, so a
# package-installation test can never be SILENTLY skipped:
#   * manager present + package present -> install/upgrade/uninstall must pass;
#   * manager present + package missing -> FAIL (the package should have been
#     built by packages.sh before this step);
#   * no manager at all                 -> FAIL (this host cannot verify DEB/RPM
#     installation; run inside a Debian/Ubuntu or Fedora/RHEL container).
# `have` is defined in lib.sh (a non-fatal presence check); the earlier reliance
# on an undefined `have` silently skipped BOTH blocks regardless of the host.
pkg_mgr=0

if have dpkg; then
    pkg_mgr=1
    deb=$(find "$REL/packages" -name "ok-fleet_*_$arch.deb" 2>/dev/null | head -1)
    if [ -z "$deb" ]; then
        echo "FAIL deb-missing (dpkg host but no ok-fleet .deb for $arch in $REL/packages)" | tee -a "$EV/result.txt"
    else
        if dpkg -i "$deb" >/dev/null 2>"$EV/deb-install.err"; then smoke "$(command -v ok2)" "deb-install"
        else echo "FAIL deb-install" | tee -a "$EV/result.txt"; fi
        # upgrade: reinstalling the same version is a no-op upgrade proof
        if dpkg -i "$deb" >/dev/null 2>&1; then echo "PASS deb-upgrade" | tee -a "$EV/result.txt"
        else echo "FAIL deb-upgrade" | tee -a "$EV/result.txt"; fi
        if dpkg -r ok-fleet >/dev/null 2>&1 && ! command -v ok2 >/dev/null 2>&1; then
            echo "PASS deb-uninstall" | tee -a "$EV/result.txt"
        else echo "FAIL deb-uninstall" | tee -a "$EV/result.txt"; fi
    fi
fi

if have rpm; then
    pkg_mgr=1
    rpmf=$(find "$REL/packages" -name "ok-fleet-*.$rpm_arch.rpm" 2>/dev/null | head -1)
    if [ -z "$rpmf" ]; then
        echo "FAIL rpm-missing (rpm host but no ok-fleet .rpm for $rpm_arch in $REL/packages)" | tee -a "$EV/result.txt"
    else
        if rpm -i --nodigest --nosignature "$rpmf" >/dev/null 2>"$EV/rpm-install.err"; then smoke "$(command -v ok2)" "rpm-install"
        else echo "FAIL rpm-install" | tee -a "$EV/result.txt"; fi
        # same-version reapply, like the dpkg -i check above (rpm -U alone refuses it)
        if rpm -U --replacepkgs --nodigest --nosignature "$rpmf" >/dev/null 2>&1; then echo "PASS rpm-upgrade" | tee -a "$EV/result.txt"
        else echo "FAIL rpm-upgrade" | tee -a "$EV/result.txt"; fi
        if rpm -e ok-fleet >/dev/null 2>&1 && ! command -v ok2 >/dev/null 2>&1; then
            echo "PASS rpm-uninstall" | tee -a "$EV/result.txt"
        else echo "FAIL rpm-uninstall" | tee -a "$EV/result.txt"; fi
    fi
fi

if [ "$pkg_mgr" = 0 ]; then
    echo "FAIL no-package-manager (neither dpkg nor rpm on this host; run inside a Debian/Ubuntu or Fedora/RHEL container so DEB/RPM installation is actually verified, not skipped)" | tee -a "$EV/result.txt"
fi

if grep -q '^FAIL' "$EV/result.txt"; then
    log "install qualification FAILED for $PLATFORM"; exit 1
fi
log "install qualification PASS for $PLATFORM ($(wc -l < "$EV/result.txt") checks)"
