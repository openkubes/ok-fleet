# Clean installation verification plan — v1.2.0

Run on the **signed candidate before publication** (stage A) and on the
**published release** (stage B). Record every result with the artifact digests.
Clean means: no earlier `ok2`, a fresh user/HOME, no kubeconfig.

## Stage A — signed candidate, before publication

Inputs: the workflow artifacts `ok2-release-candidate` and `ok2-signed-manifest`
of the signing run, unpacked into `cand/`.

1. **Manifest and signature:** `scripts/release/verify.sh cand/release` → cosign
   OK with the exact identity, 20/20 checksums.
2. **Reproducibility:** binary digests in `SHA256SUMS` equal
   `scripts/release/baseline-digests.txt`.
3. **Installer, macOS arm64:** lay the candidate out exactly as the GitHub
   Release page will (all assets flat in `serve/v1.2.0/`), serve it
   (`python3 -m http.server --directory serve 8000`), then
   `OK2_BASE_URL=http://127.0.0.1:8000 OK2_VERSION=v1.2.0 OK2_BINDIR=$tmp/bin sh install.sh`
   with a fresh `HOME`; expect cosign and checksum OK, `ok2 --help` runs, no
   quarantine attribute.
4. **Installer, Linux:** same in `debian:bookworm-slim` and `fedora:41`
   (arm64 and amd64), cosign installed from its pinned release.
5. **Packages:** `install-qualify.sh` (DEB/RPM install, upgrade, uninstall;
   tarball) on both distributions and architectures — expect 16/16.
6. **Negative checks:** a tampered archive and a manifest signed by another
   identity are both refused by the installer.

## Stage B — published release

1. Installer from GitHub (`curl … | OK2_VERSION=v1.2.0 sh`) on a clean macOS arm64
   account and in clean Linux containers (amd64, arm64).
2. `brew tap openkubes/tap && brew install ok-fleet` on clean macOS (arm64; Intel
   or Rosetta if available) and Linuxbrew; `ok2 --help`; `brew test ok-fleet`.
3. `dpkg -i` / `rpm -i` of the published packages in clean containers.
4. `verify.sh` on assets downloaded from the GitHub Release page.
5. **Gatekeeper, as documented:** browser-download the darwin-arm64 archive →
   `xattr -l` shows quarantine and launching is blocked; after verification,
   `xattr -d com.apple.quarantine ok2` → runs. `codesign -dv` shows ad-hoc
   (arm64) / no signature (amd64); `spctl -a -vv` rejects both (expected).
6. `gh attestation verify` for one archive and one package.
