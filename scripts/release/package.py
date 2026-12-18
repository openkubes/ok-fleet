#!/usr/bin/env python3
"""Deterministic .tar.gz packaging of a built ok2 binary plus the mandatory
distribution documents. Byte-for-byte reproducible: normalized member metadata,
fixed mtime (SOURCE_DATE_EPOCH = commit time), sorted entries, gzip mtime=0.

The SAME binary produced by build.sh is packaged here and consumed, unchanged,
by every distribution channel (tarball, Homebrew, DEB, RPM, installer).

Usage:
  package.py --binaries OUT/bin --output OUT/archives \
    --version 0.0.0-0da273f --commit <sha> --epoch <unix> \
    --docs LICENSE NOTICE THIRD-PARTY-NOTICES.md
"""
import argparse
import gzip
import io
import os
import tarfile

PLATFORMS = ("darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64")


def norm(ti: tarfile.TarInfo, epoch: int, mode: int) -> tarfile.TarInfo:
    ti.uid = ti.gid = 0
    ti.uname = ti.gname = ""
    ti.mtime = epoch
    ti.mode = mode
    return ti


def add(tar: tarfile.TarFile, arcname: str, data: bytes, epoch: int, mode: int):
    ti = tarfile.TarInfo(arcname)
    ti.size = len(data)
    ti.type = tarfile.REGTYPE
    norm(ti, epoch, mode)
    tar.addfile(ti, io.BytesIO(data))


def build_archive(binary: bytes, docs, epoch: int, prefix: str) -> bytes:
    raw = io.BytesIO()
    # Deterministic tar; compress separately so gzip mtime is fixed.
    with tarfile.open(fileobj=raw, mode="w", format=tarfile.PAX_FORMAT) as tar:
        add(tar, f"{prefix}/ok2", binary, epoch, 0o755)
        for name, data in docs:
            add(tar, f"{prefix}/{name}", data, epoch, 0o644)
    gz = io.BytesIO()
    with gzip.GzipFile(fileobj=gz, mode="wb", compresslevel=9, mtime=0) as g:
        g.write(raw.getvalue())
    return gz.getvalue()


def gen_readme(version: str, commit: str, platform: str) -> bytes:
    text = (
        f"OK Fleet (ok2) {version}\n"
        "One Terminal. Any Cluster.\n\n"
        f"Platform: {platform}\n"
        f"Source commit: {commit}\n\n"
        "Standalone fleet-native Kubernetes terminal. Independent of the\n"
        "OpenKubes Runtime. Run ./ok2 --help for usage.\n\n"
        "Verify this archive against the signed SHA256SUMS manifest before use.\n"
        "License: Apache-2.0 (see LICENSE, NOTICE, THIRD-PARTY-NOTICES.md).\n"
    )
    return text.encode("utf-8")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--binaries", required=True)
    ap.add_argument("--output", required=True)
    ap.add_argument("--version", required=True)
    ap.add_argument("--commit", required=True)
    ap.add_argument("--epoch", type=int, required=True)
    ap.add_argument("--docs", nargs="*", default=[],
                    help="extra document paths to include (LICENSE, NOTICE, ...)")
    ap.add_argument("--prefix", default="ok2")
    args = ap.parse_args()

    os.makedirs(args.output, exist_ok=True)
    extra = []
    for d in sorted(args.docs):
        with open(d, "rb") as fh:
            extra.append((os.path.basename(d), fh.read()))

    for platform in PLATFORMS:
        bpath = os.path.join(args.binaries, platform, "ok2")
        if not os.path.isfile(bpath):
            continue
        with open(bpath, "rb") as fh:
            binary = fh.read()
        docs = [("README.txt",
                 gen_readme(args.version, args.commit, platform))] + extra
        archive = build_archive(binary, docs, args.epoch, args.prefix)
        name = f"ok2-{args.version}-{platform}.tar.gz"
        with open(os.path.join(args.output, name), "wb") as fh:
            fh.write(archive)
        print(name)


if __name__ == "__main__":
    main()
