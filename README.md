# OK Fleet · Run 1

One Terminal. Any Cluster.

This private working build delivers WP01 context discovery and explicitly trusted, read-only API reachability. [Product specification](docs/discovery/00-PRODUCT-SPECIFICATION.md) · [Architecture](docs/discovery/02-ADR-001-ARCHITECTURE.md) · [Acceptance matrix](docs/discovery/03-MVP-CONTRACT.md)

## Build and verify

Use Go 1.27.5 and Python 3 on macOS or Linux.

```sh
sh scripts/verify.sh
mkdir -p bin
go build -trimpath -o bin/okf ./cmd/fleet
```

The test suite generates its own kubeconfigs and loopback TLS servers. The executable name is chosen at build time with `-o`. The presentation name defaults to `OK Fleet` and can be set with the Go linker variable `main.productName`.

For an isolated end-to-end run and terminal PNG captures, use Python 3.12, OpenSSL and a local monospace TrueType font.

```sh
python3.12 -m venv /tmp/okf-ux-env
/tmp/okf-ux-env/bin/python -m pip install -r scripts/ux-requirements.txt
python3 scripts/bounded.py 60 /tmp/okf-ux-env/bin/python scripts/capture-ux.py \
  --binary bin/okf --output /tmp/okf-ux --font /System/Library/Fonts/Menlo.ttc
```

On Linux set `--font` to an installed path, such as `/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf`.

## Context explorer

Run with repeatable `--kubeconfig FILE` and `--directory DIR` options. Directory discovery reads immediate entries only. Explicit inputs replace the default search. With no explicit inputs, the explorer considers files named in `KUBECONFIG` or the default kubeconfig when the variable is unset.

Set aliases with repeatable `--alias 'NAME=FILE#CONTEXT'` flags. A row’s identity is its canonical source and its exact context name. The explorer marks duplicate names even when a filter displays only one of them.

Press `/` to filter, arrows to select, and Enter to inspect. Press `t` from the review to confirm session trust and issue the first probe. Press `r` in review to retry, or in the explorer to rescan and clear session trust. Press `i` to inspect source errors. Approval and retry recheck the reviewed kubeconfig revision. The last displayed result records a past probe until retry or rescan checks the source again.

Run 1 accepts static tokens and client certificates with keys. Secret file references must resolve to regular files beneath the source file’s directory. HTTPS validation uses the system trust store or the explicitly configured CA. The client sends only `GET /version` on the selected HTTPS origin and API prefix. Redirects, proxies, exec-auth, basic authentication, legacy auth providers and impersonation are rejected or blocked. A successful response proves reachability, which may be available anonymously.
