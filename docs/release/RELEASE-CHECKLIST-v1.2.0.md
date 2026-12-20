# Release checklist — OK Fleet v1.2.0 (first public release)

Every step needs the owner's explicit GO. Stop on any failure. Record each
result in `~/Engineering-Evidence/ok-fleet/v1.2.0-release/`.

| # | Step | Command / action | Pass criterion |
|---|---|---|---|
| 0 | Publisher | Kubernauts GmbH in `LICENSE`, `NOTICE`, package maintainer/vendor (no e-mail); copyright confirmed by the owner (2026-12-20) | done |
| 1 | Approve | integration PR `integration/v1.2.0` → `main` (Runs 8–10 application, v1.2.0 release tooling, publisher, public docs) | owner review |
| 2 | Merge | merge the integration PR (merge commit); close PR #9 **unmerged** as superseded; keep all branches | `main` contains `scripts/release/` with the v1.2.0 pins |
| 3 | Build-only run | `gh workflow run "ok2 release (gated)" -r main -f app_sha=ddef0c14c41fad519da58652c9e970a7da38b04a -f tooling_sha=<merge SHA> -f apple_signed=false -f authorize_signing=false` | success; binary digests = `baseline-digests.txt`; archives/packages match local qualification (RPM BUILDHOST aside) |
| 4 | Pre-public cleanup | delete superseded workflow artifacts (38 preview binaries, 3 old release candidates) — see [the public-repository review](PUBLIC-REPOSITORY-REVIEW-v1.2.0.md); decide on lab names in engineering docs | none left except the step-3 candidate |
| 5 | Visibility | make `openkubes/ok-fleet` public | repo public; forking policy as decided |
| 6 | Protect | branch protection / ruleset on `main` (no force-push, no deletion, PR required) and a tag ruleset for `v*` (owner only); fork-PR workflow approval for outside contributors | settings applied |
| 7 | Sign | `gh workflow run "ok2 release (gated)" -r main … -f apple_signed=false -f authorize_signing=true` | attestation + cosign succeed (public Rekor entry); `ok2-signed-manifest` uploaded |
| 8 | Verify candidate | [Installation verification plan](INSTALL-VERIFICATION-PLAN-v1.2.0.md), stage A | all checks pass |
| 9 | Tag | `git tag -a v1.2.0 <merge SHA> -m "OK Fleet v1.2.0"` and push | tag on the step-2 merge commit |
| 10 | Release | GitHub Release `v1.2.0` with archives, packages, SBOMs, `SHA256SUMS`, `SHA256SUMS.sigstore.json`, notes from `RELEASE-NOTES-v1.2.0.md`; **not** marked pre-release | assets' digests = signed manifest |
| 11 | Homebrew | create `openkubes/homebrew-tap`; `scripts/release/formula.sh <release-dir> v1.2.0` → `Formula/ok-fleet.rb`; push | `brew install` works |
| 12 | Verify release | installation verification plan, stage B | all checks pass |
| 13 | Record | evidence, release URL, Rekor log index, attestation IDs | archived |

Deferred to later releases: Apple Developer ID signing and notarization; live
qualification of the experimental capabilities. v1.0.0, v1.0.1 and v1.1.0 are
never published; their baselines and evidence stay.
