# Public repository security and privacy review — v1.2.0 (2026-12-20)

Scope: everything that becomes visible when `openkubes/ok-fleet` turns public —
Git history and every branch, the working tree of the integration PR, pull
requests, GitHub Actions run logs and stored artifacts, repository settings.

## Results

| Area | Finding | Action |
|---|---|---|
| Git history | 120 commits on 18 remote branches; no private IP addresses, private keys, API keys or tokens (pattern scan of every commit) | none |
| Commit metadata | 126 commits: author/committer addresses of the owner (two), a `.invalid` placeholder, GitHub's merge identity, and `Co-Authored-By` trailers with Anthropic's no-reply address become public | presented to the owner for approval |
| Working tree (`integration/v1.2.0`) | no secrets; no real local paths (one fictional `/Users/op/…` in a test); in-repo evidence (`docs/release/evidence/run-6-…`, 6 files) contains digests, manifests and scan output only | none |
| Engineering documentation | names from the private lab (cluster, node, VM, namespace names), the owner's first name in governance notes, references to a parallel AI coding agent, three links to an internal tracker epic (sign-in required) — no addresses, credentials or tokens; no third-party source, foreign copyright headers or binary media in the tree | owner decision 2026-12-20: keep |
| Pull requests | #1–#9 titles and descriptions become public; #9 to be closed unmerged as superseded | none |
| Actions run logs | 138 runs, 11 MB of logs scanned: no private IPs, no local user paths (only the macOS runner's `/Users/runner`), no e-mail addresses, no token-like strings; secrets appear only as GitHub's `***` mask | none |
| Actions artifacts | 38 `ok2-preview-darwin-arm64` and 3 superseded `ok2-release-candidate` — archived offline (968 MB, all zips intact, 38/38 preview checksums verified) and **deleted** 2026-12-20; none remain | done |
| Secrets and environments | no repository Actions secrets; environment `release` limited to `main`; default `GITHUB_TOKEN` read-only; PRs cannot be approved by Actions | none |
| Actions policy | all actions allowed; every action in the workflows is pinned to a commit SHA | optional: restrict to the actions in use |
| Branch and tag protection | not available while private (plan limit) | after the visibility change, before signing: protect `main`, protect `v*` tags, require approval for outside contributors' workflow runs (checklist step 6) |
| Forking | disabled | owner decision 2026-12-20: allow public forking (checklist step 5) |
| Publisher metadata | Kubernauts GmbH in `LICENSE`, `NOTICE`, DEB/RPM maintainer and vendor; earlier "Clouds Sky GmbH" remains only in historical readiness reviews (Runs 6–7) and Git history | none |

No finding blocks publication.
