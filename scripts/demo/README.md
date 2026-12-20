# README demo and hero banner

The animated demo in the README is recorded from the **real, released `ok2`
binary** driven in a pseudo-terminal. Everything it shows is **simulated**:

- three fictional clusters (`prod-eu`, `virt-lab`, `gpu-lab`) from
  [`fixtures.py`](fixtures.py), served read-only on `127.0.0.1` by
  [`fixtureserver`](fixtureserver/main.go) (HTTPS with HTTP/2 like a real API
  server; GET only; watches are held open without events);
- the AI answer comes from [`ollama_stub.py`](ollama_stub.py) on `127.0.0.1`,
  which answers deterministically and cites only the evidence IDs it received.

Optional telemetry (KubeVirt guest metrics, NVIDIA DCGM, HAMi) is deliberately
not simulated; the views show it as unavailable.

## Isolation

[`capture-demo.py`](capture-demo.py) enforces, and refuses to run otherwise:

- the binary's SHA-256 when `--expect-sha256` is given;
- a fresh HOME at `/tmp/ok2-demo` and an environment built from scratch, so no
  kubeconfig, fleet configuration or credential of yours is visible;
- every fleet target points to the loopback fixture;
- afterwards, every recorded request is a GET to a fixture cluster, and exactly
  one AI bundle reached the loopback stub.

## Recreate

```sh
python3.12 -m venv /tmp/demo-venv
/tmp/demo-venv/bin/pip install -r scripts/ux-requirements.txt imageio-ffmpeg==0.6.0 resvg-py==0.2.4
(cd scripts/demo/fixtureserver && go build -o /tmp/fixtureserver .)
/tmp/demo-venv/bin/python scripts/demo/capture-demo.py \
  --binary ok2 --expect-sha256 "$(awk '$2=="darwin-arm64"{print $1}' scripts/release/baseline-digests.txt)" \
  --fixtureserver /tmp/fixtureserver --font /System/Library/Fonts/Menlo.ttc --output docs/assets/demo
/tmp/demo-venv/bin/python scripts/demo/banner.py docs/assets
```

Use the `ok2` binary from a verified release archive. The hero design is the
owner's; the banner script writes it with the headline "OpenKubes Fleet" as
`hero-light.svg` and `hero-dark.svg` and, with `resvg-py`, PNG renderings.
