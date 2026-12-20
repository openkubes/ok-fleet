# Public repository security and privacy review — v1.2.0 (2026-12-20)

Scope: everything that becomes visible when `openkubes/ok-fleet` turns public —
Git history and every branch, the working tree of the integration PR, pull
requests, GitHub Actions run logs and stored artifacts, repository settings.

## Results

| Area | Finding | Action |
|---|---|---|
| Git history | 120 commits on 18 remote branches; no private IP addresses, private keys, API keys or tokens (pattern scan of every commit) | none |
| Commit authors | 3 distinct author addresses (two owner addresses, one `.invalid` placeholder) become public | owner aware |
| Working tree (`integration/v1.2.0`) | no secrets; no real local paths (one fictional `/Users/op/…` in a test); in-repo evidence (`docs/release/evidence/run-6-…`, 6 files) contains digests, manifests and scan output only | none |
| Engineering documentation | names from the private lab: cluster, node, VM and namespace names, the owner's first name in governance notes, references to a parallel AI coding agent (Codex) — no addresses, credentials or tokens | **owner decision:** keep (recommended; transparency, no security impact) or redact in the tree (history keeps them) |
| Pull requests | #1–#9 titles and descriptions become public; #9 to be closed unmerged as superseded | none |
| Actions run logs | 138 runs, 11 MB of logs scanned: no private IPs, no local user paths (only the macOS runner's `/Users/runner`), no e-mail addresses, no token-like strings; secrets appear only as GitHub's `***` mask | none |
| Actions artifacts | 38 `ok2-preview-darwin-arm64` (483 MB, unsigned development builds) and 3 `ok2-release-candidate` (435 MB, superseded v1.0.0 runs) — downloadable by signed-in users once public | **delete before the visibility change** (checklist step 4) |
| Secrets and environments | no repository Actions secrets; environment `release` limited to `main`; default `GITHUB_TOKEN` read-only; PRs cannot be approved by Actions | none |
| Actions policy | all actions allowed; every action in the workflows is pinned to a commit SHA | optional: restrict to the actions in use |
| Branch and tag protection | not available while private (plan limit) | after the visibility change, before signing: protect `main`, protect `v*` tags, require approval for outside contributors' workflow runs (checklist step 6) |
| Forking | disabled | owner decision for the public repository |
| Publisher metadata | Kubernauts GmbH in `LICENSE`, `NOTICE`, DEB/RPM maintainer and vendor; earlier "Clouds Sky GmbH" remains only in historical readiness reviews (Runs 6–7) and Git history | none |

No finding blocks publication.
