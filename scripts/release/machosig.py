#!/usr/bin/env python3
"""Fail-closed Mach-O code-signature classifier.

Exit 0 only when the binary carries a NON-ad-hoc code signature (i.e. a real
signing identity such as Developer ID). Exit non-zero for unsigned or ad-hoc
binaries. Prints one of: signed / adhoc / unsigned / notmacho.

This is the cross-platform (Linux CI) gate that stops an ad-hoc or unsigned
darwin binary from being passed off as Developer-ID-signed. Full Developer-ID
chain + notarization validation is done by codesign/spctl in import-macos.sh
when it runs on macOS; this check runs everywhere and cannot be bypassed.
"""
import struct
import sys

LC_CODE_SIGNATURE = 0x1D
CSMAGIC_EMBEDDED_SIGNATURE = 0xFADE0CC0
CSMAGIC_CODEDIRECTORY = 0xFADE0C02
CSSLOT_CODEDIRECTORY = 0
CS_ADHOC = 0x0000002  # CodeDirectory flag: ad-hoc signed (no identity)

# Keyed by the raw first four bytes, which fix both bit-width and endianness
# unambiguously. (endian, header-size). Our darwin binaries are little-endian
# 64-bit: CF FA ED FE.
THIN = {
    b"\xcf\xfa\xed\xfe": ("<", 32),  # LE 64-bit
    b"\xce\xfa\xed\xfe": ("<", 28),  # LE 32-bit
    b"\xfe\xed\xfa\xcf": (">", 32),  # BE 64-bit
    b"\xfe\xed\xfa\xce": (">", 28),  # BE 32-bit
}


def classify(data: bytes) -> str:
    if len(data) < 32:
        return "notmacho"
    if data[:4] not in THIN:
        # Fat/universal (cafebabe) or non-Mach-O: this gate expects thin binaries.
        return "notmacho"
    endian, hdr = THIN[data[:4]]
    # ncmds at offset 16; load commands start at hdr.
    ncmds = struct.unpack(endian + "I", data[16:20])[0]
    off = hdr
    sig_off = sig_size = None
    for _ in range(ncmds):
        if off + 8 > len(data):
            break
        cmd, cmdsize = struct.unpack(endian + "II", data[off:off + 8])
        if cmd == LC_CODE_SIGNATURE:
            sig_off, sig_size = struct.unpack(endian + "II", data[off + 8:off + 16])
            break
        if cmdsize <= 0:
            break
        off += cmdsize
    if sig_off is None:
        return "unsigned"
    blob = data[sig_off:sig_off + sig_size]
    if len(blob) < 12 or struct.unpack(">I", blob[:4])[0] != CSMAGIC_EMBEDDED_SIGNATURE:
        return "unsigned"
    count = struct.unpack(">I", blob[8:12])[0]
    cd_off = None
    for i in range(count):
        t, o = struct.unpack(">II", blob[12 + i * 8:20 + i * 8])
        if t == CSSLOT_CODEDIRECTORY:
            cd_off = o
            break
    if cd_off is None:
        return "unsigned"
    cd = blob[cd_off:]
    if struct.unpack(">I", cd[:4])[0] != CSMAGIC_CODEDIRECTORY:
        return "unsigned"
    flags = struct.unpack(">I", cd[12:16])[0]
    return "adhoc" if (flags & CS_ADHOC) else "signed"


def main() -> int:
    if len(sys.argv) != 2:
        print("usage: machosig.py <macho-binary>", file=sys.stderr)
        return 2
    with open(sys.argv[1], "rb") as fh:
        state = classify(fh.read())
    print(state)
    return 0 if state == "signed" else 1


if __name__ == "__main__":
    sys.exit(main())
