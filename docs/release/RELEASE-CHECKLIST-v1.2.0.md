# Release checklist — OK Fleet v1.2.0 (first public release)

Every step needs the owner's explicit GO. Stop on any failure. Record each
result in `~/Engineering-Evidence/ok-fleet/v1.2.0-release/`.

Fixed inputs: application baseline `app_sha` =
`ddef0c14c41fad519da58652c9e970a7da38b04a` (frozen Run 10 `7a25d04`); PR #10
head `integration/v1.2.0`; `tooling_sha` = the merge commit of PR #10 on `main`
(known after step 2). Workflow: `ok2 release (gated)`.

| # | Step | Command / action | Pass criterion |
|---|---|---|---|
| 0 | Publisher | Kubernauts GmbH in `LICENSE`, `NOTICE`, DEB/RPM maintainer and vendor (no e-mail); copyright confirmed by the owner | done 2026-12-20 |
| 1 | Pre-public cleanup | 41 superseded Actions artifacts archived offline (`~/Engineering-Evidence/ok-fleet/actions-artifacts-archive-20261220/`, verified) and deleted; lab names and internal tracker links kept (non-sensitive) | done 2026-12-20; 0 artifacts on GitHub |
| 2 | Merge | `gh pr merge 10 -R openkubes/ok-fleet --merge`; `gh pr close 9 -R openkubes/ok-fleet -c "Superseded by v1.2.0 (#10); branch kept."` | `main` = merge commit `M`; PR #9 closed unmerged; no branch deleted |
| 3 | Build-only run | `gh workflow run "ok2 release (gated)" -R openkubes/ok-fleet -r main -f app_sha=ddef0c14c41fad519da58652c9e970a7da38b04a -f tooling_sha=M -f apple_signed=false -f authorize_signing=false` | success; binary digests = `scripts/release/baseline-digests.txt`; archives/packages = local requalification `20261220T003812Z` (RPM BUILDHOST aside) |
| 4 | Visibility | `gh repo edit openkubes/ok-fleet --visibility public --accept-visibility-change-consequences` | public |
| 5 | Settings | forking: `gh api -X PATCH repos/openkubes/ok-fleet -F allow_forking=true`; outside-contributor runs: `gh api -X PUT repos/openkubes/ok-fleet/actions/permissions/fork-pr-contributor-approval -f approval_policy=all_external_contributors`; rulesets (admin bypass): `main` — block deletion and force-push, require a pull request; tags `refs/tags/v*` — restrict creation, update and deletion | settings read back as applied |
| 6 | Sign | `gh workflow run "ok2 release (gated)" -R openkubes/ok-fleet -r main -f app_sha=ddef0c14c41fad519da58652c9e970a7da38b04a -f tooling_sha=M -f apple_signed=false -f authorize_signing=true` | attestation and cosign succeed (public Rekor entry); artifacts `ok2-release-candidate`, `ok2-signed-manifest` |
| 7 | Verify candidate | [Installation verification plan](INSTALL-VERIFICATION-PLAN-v1.2.0.md), stage A | all checks pass |
| 8 | Tag | `git tag -a v1.2.0 M -m "OK Fleet v1.2.0"`; `git push origin v1.2.0` | tag on `M` |
| 9 | Release | `gh release create v1.2.0 -R openkubes/ok-fleet --verify-tag --title "OK Fleet v1.2.0" -F docs/release/RELEASE-NOTES-v1.2.0.md archives/* packages/* sbom/* SHA256SUMS SHA256SUMS.sigstore.json` from the signed candidate (flat asset names = file names; not pre-release); then check every README download link returns the signed bytes | asset digests = signed `SHA256SUMS` |
| 10 | Homebrew | create `openkubes/homebrew-tap` (public); `sh scripts/release/formula.sh <release-dir> v1.2.0` → `Formula/ok-fleet.rb`; push | `brew install ok-fleet` works |
| 11 | Verify release | installation verification plan, stage B | all checks pass |
| 12 | Record | evidence, release URL, Rekor log index, attestation IDs → `~/Engineering-Evidence/ok-fleet/v1.2.0-release/` | archived |

Deferred to later releases: Apple Developer ID signing and notarization; live
qualification of the experimental capabilities. v1.0.0, v1.0.1 and v1.1.0 are
never published; their baselines and evidence stay.
