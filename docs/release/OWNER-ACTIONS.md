# OK Fleet — owner actions for a signed release (short guide)

Everything else is automated. KISS: keyless signing in CI (GitHub OIDC → Sigstore),
one local macOS step when Apple is active, no signing infrastructure, no package
repositories. Apple is **pending** — Phase 1 below runs without it.

## A. One-time setup

1. **GitHub `release` environment** — *created.* Required reviewers aren't
   available on this plan, so there is **no approval pause** — and the workflow
   does not rely on one.
   - Restrict it to `main` — **required before any signed run**. In the web UI:
     Settings → Environments → `release` → *Deployment branches and tags* →
     **Selected branches and tags** → *Add deployment branch or tag rule* →
     Ref type **Branch**, name pattern `main` → Save. Or with an admin `gh` login:
     ```sh
     gh api -X PUT repos/openkubes/ok-fleet/environments/release \
       -F 'deployment_branch_policy[protected_branches]=false' \
       -F 'deployment_branch_policy[custom_branch_policies]=true'
     gh api -X POST repos/openkubes/ok-fleet/environments/release/deployment-branch-policies \
       -f name=main -f type=branch
     ```
     Verify (must print `custom=true` and exactly one rule, `branch main`):
     ```sh
     gh api repos/openkubes/ok-fleet/environments/release \
       --jq '"custom=\(.deployment_branch_policy.custom_branch_policies) protected=\(.deployment_branch_policy.protected_branches)"'
     gh api repos/openkubes/ok-fleet/environments/release/deployment-branch-policies \
       --jq '.branch_policies[] | "\(.type) \(.name)"'
     ```
   - Authorization is explicit **inside the workflow**: production signing runs
     only when you dispatch with `authorize_signing=true` (step B). A default
     dispatch (`authorize_signing=false`) builds, scans and packages but writes
     nothing to Sigstore/Rekor and publishes nothing.

2. **Make the release runnable** — merge the release PRs into `main`: the
   `run-6/release-hardening` PR first, then the `run-6/cli-rename-ok2` PR (it is
   stacked on hardening and carries the `ok2` rename + the updated `release.yml`).
   The qualified `ok2` application baseline is the separate pinned branch
   `run-7/app-ok2-baseline` (commit `77f067aa5038e10f98cae4c89ec156f823bd40cb` = accepted Run 7 app `5069750` without release tooling; supersedes Run 6 `78e7144`) —
   it needs no merge; the workflow checks it out by SHA. Nothing publishes on merge.

3. **cosign / Sigstore** — nothing to set up. Signing is keyless via GitHub OIDC
   (Fulcio cert + Rekor log). You only accept that the signing identity appears in
   the public Rekor log (expected).

4. **Naming / trademark** — RESOLVED: the CLI command is `ok2`; product/repo stay
   OK Fleet / `openkubes/ok-fleet`; the package handle is `ok-fleet`. See
   `docs/release/CLI-NAMING.md`. No further action needed.

5. **Apple Developer ID** (Kubernauts GmbH — *when membership is active*)
   - Create a **Developer ID Application** certificate; install it in your Mac keychain.
   - `xcrun notarytool store-credentials ok2-notary --apple-id <id> --team-id <TEAMID> --password <app-specific-pw>`
   - Identity string: `Developer ID Application: Kubernauts GmbH (TEAMID)`.

6. *(Optional, skip for now)* Linux package GPG key — only for `rpm --checksig` /
   apt-repo verification. Not needed: the cosign signature over `SHA256SUMS` covers
   the DEB/RPM too.

## B. Run a release

**Phase 1 — now (Apple pending): Linux/WSL2 + ad-hoc macOS.**
1. **Build/qualify (safe default):** dispatch `ok2 release (gated)` with
   `app_sha=77f067aa5038e10f98cae4c89ec156f823bd40cb` (qualified ok2 app
   baseline, branch `run-7/app-ok2-baseline`),
   `tooling_sha=<merged cli-rename-ok2 commit on main>`, `apple_signed=false`,
   `authorize_signing=false`. CI builds all targets (fail-closed byte-identity to
   the qualified ok2 baseline), runs the **live vuln scan**, builds **nfpm DEB/RPM**
   (package `ok-fleet` → `/usr/bin/ok2`), archives, SBOMs and `SHA256SUMS`. It
   writes nothing to Sigstore and publishes nothing.
2. **Authorize signing (explicit):** re-dispatch with `authorize_signing=true`.
   CI then attests provenance and **keyless cosign-signs** the manifest — the
   public Rekor entry is the step you are authorizing. Still no publication.
3. Verify: `scripts/release/verify.sh <release-dir>` (cosign + sums). Linux and
   WSL2 are installable now (installer / Homebrew / DEB / RPM).

**Phase 2 — when Apple is active: finalize macOS.**
5. On your Mac: `OK2_SIGN_IDENTITY="Developer ID Application: Kubernauts GmbH (TEAMID)"
   OK2_NOTARY_PROFILE=ok2-notary scripts/release/macos-sign.sh <release-dir> <version>`.
6. Re-dispatch with `apple_signed=true` (the signed darwin archives in place) — the
   final `SHA256SUMS` is **regenerated and signed after** the macOS signing, so the
   signature always covers the notarized bytes. Verify on a clean Mac: `spctl -a -vv ok2`.

**Publish — only on your word.** Upload archives, DEB/RPM, `SHA256SUMS`,
`SHA256SUMS.sigstore.json`, SBOMs to a GitHub Release; generate and push the
formula: `scripts/release/formula.sh <release-dir> v1.0.0`. The release tag is
`v1.0.0` (`OK2_RELEASE_TAG` in `release.yml`); artifacts are already named for it.

## C. Automatic (no action)

Reproducible build, SBOM, live vuln scan, DEB/RPM packaging, checksums,
build-provenance attestation, keyless cosign signature, formula generation, and the
installer's mandatory signature+checksum verification.

## What I will NOT do without you

Merge to `main`, dispatch with `authorize_signing=true`, create a signing
identity/key, store Apple credentials, expose anything to a public log, push a
public tag, or publish. Those are your explicit actions above.
