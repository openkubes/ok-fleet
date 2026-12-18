# CLI naming — collision and recommendation (owner decision)

**Product name: OK Fleet. Repository: `openkubes/ok-fleet`. These stay.** Only the
installed **CLI command name** is in question.

## The collision

- A registered EU word mark **"OKF"** (EU 011961133, software classes 09/42) and
  several USPTO "OKF" records cover software; the three-letter command `okf`
  sits squarely on that mark.
- `okf` is also short and generic enough to clash with other tools a user may
  already have on `PATH`.

## Interim safety (shipped in this correction)

The installer now **refuses to overwrite** an existing, unmanaged `okf` on `PATH`
(it does not clobber a foreign binary). DEB/RPM still install `/usr/bin/okf`; the
final command name is deferred to the decision below before any publication.

## Minimal recommendation (pick one, owner approval)

1. **`okfleet`** — recommended. Collision-free, mirrors the product name, no
   three-letter-mark conflict. Tap/formula `openkubes/tap/okfleet`, binary
   `okfleet`. One-line change to the build output name and the packaging paths.
2. **`ok fleet` subcommand** — ship as a subcommand of a future `ok` umbrella CLI
   (the standalone binary could still install as `okfleet`). Fits the
   "optional `ok fleet` integration" roadmap; more work now.
3. **Keep `okf`** — only viable with explicit legal clearance of the "OKF" marks;
   not recommended without that.

Default proposal: **`okfleet`** now, keeping `ok fleet` as the later umbrella path.
No code change is required to decide — the binary name is the `-o` output and the
packaging paths; the product, repo and import paths are untouched. Awaiting owner
approval; nothing is published meanwhile.
