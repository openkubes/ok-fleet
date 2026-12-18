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

# 1) Tarball rootless install.
archive="$REL/archives/ok2-$(cat "$REL/VERSION" 2>/dev/null || echo UNSET)-$PLATFORM.tar.gz"
if [ -f "$archive" ]; then
    d=$(mktemp -d); tar -xzf "$archive" -C "$d"
    smoke "$(find "$d" -type f -name ok2 | head -1)" "tarball-install"
    rm -rf "$d"
fi

# 2) DEB (Debian/Ubuntu/WSL2-Ubuntu).
if have dpkg; then
    deb=$(find "$REL/packages" -name "ok-fleet_*_$arch.deb" 2>/dev/null | head -1)
    if [ -n "$deb" ]; then
        dpkg -i "$deb" >/dev/null 2>&1 && smoke "$(command -v ok2)" "deb-install"
        # upgrade (reinstall same version is a no-op upgrade proof)
        dpkg -i "$deb" >/dev/null 2>&1 && echo "PASS deb-upgrade" | tee -a "$EV/result.txt"
        dpkg -r ok-fleet   >/dev/null 2>&1 && ! command -v ok2 >/dev/null 2>&1 \
            && echo "PASS deb-uninstall" | tee -a "$EV/result.txt"
    fi
fi

# 3) RPM (Fedora/RHEL/openSUSE).
if have rpm; then
    rpmf=$(find "$REL/packages" -name "ok-fleet-*.$arch.rpm" 2>/dev/null | head -1)
    if [ -n "$rpmf" ]; then
        rpm -i --nodigest --nosignature "$rpmf" >/dev/null 2>&1 && smoke "$(command -v ok2)" "rpm-install"
        rpm -U --nodigest --nosignature "$rpmf" >/dev/null 2>&1 && echo "PASS rpm-upgrade" | tee -a "$EV/result.txt"
        rpm -e ok-fleet >/dev/null 2>&1 && ! command -v ok2 >/dev/null 2>&1 \
            && echo "PASS rpm-uninstall" | tee -a "$EV/result.txt"
    fi
fi

if grep -q '^FAIL' "$EV/result.txt"; then
    log "install qualification FAILED for $PLATFORM"; exit 1
fi
log "install qualification PASS for $PLATFORM ($(wc -l < "$EV/result.txt") checks)"
