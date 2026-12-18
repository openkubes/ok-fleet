#!/usr/bin/env python3
"""Regenerate the dependency license inventory and THIRD-PARTY-NOTICES from the
Go module cache, deterministically, and verify against a reference inventory.

Usage:
  third-party-notices.py --modcache "$(go env GOMODCACHE)" \
      --gomod ../../go.mod \
      [--reference dependency-license-inventory.tsv] \
      --inventory-out ../../dependency-license-inventory.tsv \
      --notices-out ../../THIRD-PARTY-NOTICES.md

No network. Reads only LICENSE/NOTICE-class files from the module cache. The
module set is taken from the reference inventory when given, else discovered
from the cache for the versions pinned in go.mod/go.sum's build list.
Exit non-zero on any hash mismatch or missing file so a release run fails closed.
"""
import argparse
import hashlib
import os
import sys

LICENSE_NAMES = (
    "LICENSE", "LICENSE.txt", "LICENSE.md", "LICENCE", "COPYING",
    "LICENSE.libyaml", "LICENSE-APACHE", "LICENSE-MIT", "NOTICE", "NOTICE.txt",
)


def escape_module(path: str) -> str:
    # Go module cache escaping: each uppercase letter -> '!' + lowercase.
    out = []
    for ch in path:
        if ch.isupper():
            out.append("!" + ch.lower())
        else:
            out.append(ch)
    return "".join(out)


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def read_reference(path):
    rows = []
    with open(path, encoding="utf-8") as fh:
        header = fh.readline().rstrip("\n").split("\t")
        for line in fh:
            line = line.rstrip("\n")
            if not line:
                continue
            parts = line.split("\t")
            rows.append(dict(zip(header, parts)))
    return rows


def locate(modcache, module, version, filename):
    base = os.path.join(modcache, escape_module(module) + "@" + version)
    cand = os.path.join(base, filename)
    if os.path.isfile(cand):
        return cand
    return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--modcache", required=True)
    ap.add_argument("--reference", default=None,
                    help="reference inventory TSV to verify against")
    ap.add_argument("--inventory-out", required=True)
    ap.add_argument("--notices-out", required=True)
    ap.add_argument("--project", default="OK Fleet (okf)")
    args = ap.parse_args()

    if not args.reference:
        print("ERROR: --reference inventory required for deterministic set",
              file=sys.stderr)
        return 2

    ref = read_reference(args.reference)
    problems = []
    fresh = []     # (module, version, file, sha256)
    notices = []   # (module, version, file, text)

    for row in ref:
        module, version = row["module"], row["version"]
        filename, want = row["file"], row["sha256"]
        path = locate(args.modcache, module, version, filename)
        if path is None:
            problems.append(f"MISSING {module}@{version}/{filename}")
            continue
        data = open(path, "rb").read()
        got = sha256_bytes(data)
        fresh.append((module, version, filename, got))
        if got != want:
            problems.append(
                f"MISMATCH {module}@{version}/{filename} "
                f"want={want} got={got}")
        try:
            notices.append((module, version, filename,
                            data.decode("utf-8")))
        except UnicodeDecodeError:
            notices.append((module, version, filename,
                            data.decode("latin-1")))

    # Deterministic order.
    fresh.sort()
    notices.sort(key=lambda t: (t[0], t[1], t[2]))

    with open(args.inventory_out, "w", encoding="utf-8", newline="\n") as fh:
        fh.write("module\tversion\tfile\tsha256\n")
        for module, version, filename, digest in fresh:
            fh.write(f"{module}\t{version}\t{filename}\t{digest}\n")

    with open(args.notices_out, "w", encoding="utf-8", newline="\n") as fh:
        fh.write(f"# Third-party notices — {args.project}\n\n")
        fh.write(
            "This binary statically links the Go modules listed below. Each "
            "module's license and, where present, NOTICE text is reproduced "
            "verbatim. The inventory and SHA-256 digests are regenerated "
            "deterministically from the Go module cache by "
            "`scripts/release/third-party-notices.py`.\n\n")
        seen = set()
        for module, version, filename, _ in notices:
            if module in seen:
                continue
            seen.add(module)
            fh.write(f"- {module}\n")
        fh.write("\n---\n\n")
        for module, version, filename, text in notices:
            fh.write(f"## {module} {version}\n\n")
            fh.write(f"_{filename}_\n\n")
            fh.write("```\n")
            fh.write(text.rstrip("\n") + "\n")
            fh.write("```\n\n")

    print(f"modules verified: {len(fresh)}  notices: {len(notices)}")
    if problems:
        print("PROBLEMS:", file=sys.stderr)
        for p in problems:
            print("  " + p, file=sys.stderr)
        return 1
    print("OK: all license files present and SHA-256 match the reference")
    return 0


if __name__ == "__main__":
    sys.exit(main())
