#!/usr/bin/env python3
"""Fail-closed check that a CycloneDX SBOM describes its binary's target platform.

Every Go package URL in the SBOM (the main component and all components) must
carry goos/goarch qualifiers equal to the target. cyclonedx-gomod otherwise
records the platform of the host that generated it.

Usage: sbom-check.py <sbom.cdx.json> <goos> <goarch>
"""
import json
import sys
from urllib.parse import parse_qs, urlsplit


def main() -> int:
    if len(sys.argv) != 4:
        print("usage: sbom-check.py <sbom.cdx.json> <goos> <goarch>", file=sys.stderr)
        return 2
    path, goos, goarch = sys.argv[1:]
    with open(path, encoding="utf-8") as f:
        doc = json.load(f)
    comps = [doc.get("metadata", {}).get("component", {})] + doc.get("components", [])
    purls = [c.get("purl", "") for c in comps if c.get("purl", "").startswith("pkg:golang/")]
    if not purls:
        print(f"FAIL {path}: no Go package URLs", file=sys.stderr)
        return 1
    bad = []
    for purl in purls:
        q = parse_qs(urlsplit(purl).query)
        if q.get("goos") != [goos] or q.get("goarch") != [goarch]:
            bad.append(purl)
    if bad:
        print(f"FAIL {path}: {len(bad)}/{len(purls)} package URLs not {goos}/{goarch}, e.g. {bad[0]}",
              file=sys.stderr)
        return 1
    print(f"OK {path}: {len(purls)} package URLs are {goos}/{goarch}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
