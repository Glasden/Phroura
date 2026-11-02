#!/usr/bin/env python3
"""Build the Windows icon resource of phroura.exe (docs/DESIGN.md §9.18).

Renders the idle icon in internal/ui/appicon at the sizes Windows uses:
16, 24 and 32 from their own drawings, which put the strokes on whole
pixels, and 48 to 256 from idle.svg. The PNG images go into icon group 1
of cmd/phroura/rsrc_windows_amd64.syso, a COFF object that the Go linker
links into the windows/amd64 build. mygo loads icon resource 1 as the
icon of its window classes (LoadIconW), so the group is the icon of the
exe, the window and the taskbar.

The object holds the icon only. `mygo build` would add a manifest and
version information too, but the exe is built with go build
(scripts/build-windows.sh), and mygo takes version information with its
identifier as the sign of a `mygo build` app.

Needs CairoSVG at the version below, and the cairo library:

    python3 -m venv /tmp/iconenv
    /tmp/iconenv/bin/pip install cairosvg==2.9.1
    /tmp/iconenv/bin/python scripts/appicon/build.py

The resource writer follows cmd/mygo/winres.go of mygo (MIT).
"""

import struct
import sys
from pathlib import Path

import cairosvg

CAIROSVG_VERSION = "2.9.1"
ROOT = Path(__file__).resolve().parents[2]
SRC = ROOT / "internal/ui/appicon"
OUT = ROOT / "cmd/phroura/rsrc_windows_amd64.syso"
SIZES = (16, 24, 32, 48, 64, 128, 256)
OWN_DRAWING = {16: "idle-16.svg", 24: "idle-24.svg", 32: "idle-32.svg"}

RT_ICON = 3
RT_GROUP_ICON = 14
LANG_EN_US = 0x0409  # what mygo build writes; LoadIconW finds it from any language
IMAGE_FILE_MACHINE_AMD64 = 0x8664
IMAGE_REL_AMD64_ADDR32NB = 0x0003
PNG_SIGNATURE = b"\x89PNG\r\n\x1a\n"


def render(name, size):
    png = cairosvg.svg2png(
        bytestring=(SRC / name).read_bytes(), output_width=size, output_height=size
    )
    if png[:8] != PNG_SIGNATURE or struct.unpack(">II", png[16:24]) != (size, size):
        raise ValueError(f"{name}: not a {size}x{size} PNG")
    return png


def icon_group(images):
    """A GRPICONDIR: one entry per image, pointing to its RT_ICON by ID."""
    out = struct.pack("<HHH", 0, 1, len(images))
    for i, (size, png) in enumerate(images):
        dim = 0 if size >= 256 else size  # 0 means 256
        out += struct.pack("<BBBBHHIH", dim, dim, 0, 0, 1, 32, len(png), i + 1)
    return out


def resource_object(res):
    """A COFF object with one .rsrc section holding res, {type: {id: data}}.

    The section is three levels of directories (type, ID, language), the
    data entries, then the data. Directory entries point to subdirectories
    by section offset; data entries hold relative virtual addresses, which
    the linker fills in from the relocations.
    """

    def dir_size(n):
        return 16 + 8 * n

    types = sorted(res)
    size = dir_size(len(types))
    for t in types:
        size += dir_size(len(res[t])) + len(res[t]) * dir_size(1)
    entries_at = size
    data_at = entries_at + 16 * sum(len(res[t]) for t in types)

    raw = bytearray(data_at)
    data = bytearray()
    relocs = []

    def directory(at, n):
        struct.pack_into("<H", raw, at + 14, n)  # NumberOfIdEntries

    directory(0, len(types))
    nxt = dir_size(len(types))
    entry = entries_at
    for i, t in enumerate(types):
        struct.pack_into("<II", raw, 16 + 8 * i, t, nxt | 0x80000000)
        ids = sorted(res[t])
        id_dir = nxt
        directory(id_dir, len(ids))
        nxt += dir_size(len(ids))
        for j, rid in enumerate(ids):
            struct.pack_into("<II", raw, id_dir + 16 + 8 * j, rid, nxt | 0x80000000)
            directory(nxt, 1)
            struct.pack_into("<II", raw, nxt + 16, LANG_EN_US, entry)
            nxt += dir_size(1)

            data.extend(b"\0" * (-len(data) % 8))
            # OffsetToData, Size; CodePage and Reserved stay 0.
            struct.pack_into("<II", raw, entry, data_at + len(data), len(res[t][rid]))
            relocs.append(entry)
            entry += 16
            data.extend(res[t][rid])
    raw += data
    raw.extend(b"\0" * (-len(raw) % 4))

    header_size, section_header_size = 20, 40
    raw_at = header_size + section_header_size
    reloc_at = raw_at + len(raw)
    symbols_at = reloc_at + 10 * len(relocs)
    out = bytearray()
    # Machine, sections, time, symbol table, symbols, optional header, characteristics.
    out += struct.pack("<HHIIIHH", IMAGE_FILE_MACHINE_AMD64, 1, 0, symbols_at, 1, 0, 0)
    # Initialized data, readable.
    out += struct.pack(
        "<8sIIIIIIHHI", b".rsrc", 0, 0, len(raw), raw_at, reloc_at, 0, len(relocs), 0, 0x40000040
    )
    out += raw
    for r in relocs:
        out += struct.pack("<IIH", r, 0, IMAGE_REL_AMD64_ADDR32NB)  # against symbol 0
    # The section symbol (static, no aux symbols), then an empty string table.
    out += b".rsrc\0\0\0" + struct.pack("<IHH", 0, 1, 0) + bytes([3, 0])
    out += struct.pack("<I", 4)
    return bytes(out)


def main():
    if cairosvg.__version__ != CAIROSVG_VERSION:
        sys.exit(f"CairoSVG {cairosvg.__version__}; this script is pinned to {CAIROSVG_VERSION}")
    images = [(size, render(OWN_DRAWING.get(size, "idle.svg"), size)) for size in SIZES]
    res = {
        RT_ICON: {i + 1: png for i, (_, png) in enumerate(images)},
        RT_GROUP_ICON: {1: icon_group(images)},
    }
    OUT.write_bytes(resource_object(res))
    print(f"wrote {OUT.relative_to(ROOT)}: " + ", ".join(f"{s}px {len(p)} B" for s, p in images))


if __name__ == "__main__":
    main()
