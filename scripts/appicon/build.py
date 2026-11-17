#!/usr/bin/env python3
"""Build the Windows resources of phroura.exe (docs/DESIGN.md §9.18).

Renders the icons in internal/ui/appicon at the sizes Windows uses: 16, 24
and 32 from their own drawings, which put the strokes on whole pixels, and
48 to 256 from the main drawing. The PNG images go into
cmd/phroura/rsrc_windows_amd64.syso, a COFF object that the Go linker links
into the windows/amd64 build. The idle icon is icon group 1: mygo loads icon
resource 1 as the icon of its window classes (LoadIconW), so the group is
the icon of the exe, the window and the taskbar. The lit icon is group 2,
which the app loads the same way while a request or an agent waits, and the
badge on the taskbar button then is group 3; the gray badge, for what happened
unseen, is group 4 (cmd/phroura/icon_windows.go, ADR-0070).

The object also holds version information, for the name Windows shows as the
source of the app's notifications. Its version is 0.0.0.0: the object is
checked in, and the real one comes with each build (scripts/build-windows.sh,
scripts/build-release.sh). The strings still say it, as .NET's FileVersionInfo
reads no string of a table without FileVersion. It leaves out mygo's identifier
too, and the manifest `mygo build` would add: go build links the object as well,
and mygo takes the identifier as the sign of a `mygo build` app, which release
builds tell it with their linker flags instead (ADR-0022).

The idle icon at 256 px also goes into internal/ui/appicon/icon.png, the icon
of the installer (the "icon" of mygo.json).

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
INSTALLER_ICON = SRC / "icon.png"
SIZES =(16, 24, 32, 48, 64, 128, 256)
# A badge is a small icon at any scale: 16 at 100%, 32 at 200%.
BADGE_SIZES = (16, 20, 24, 32)
ICON_GROUPS = {1: ("idle", SIZES), 2: ("lit", SIZES), 3: ("badge", BADGE_SIZES), 4: ("updated", BADGE_SIZES)}
VERSION_STRINGS = {
    "FileDescription": "Phroura",
    "FileVersion": "0.0.0.0",
    "InternalName": "phroura.exe",
    "OriginalFilename": "phroura.exe",
    "ProductName": "Phroura",
    "ProductVersion": "0.0.0.0",
}

RT_ICON = 3
RT_GROUP_ICON = 14
RT_VERSION = 16
LANG_EN_US = 0x0409  # what mygo build writes; LoadIconW finds it from any language
IMAGE_FILE_MACHINE_AMD64 = 0x8664
IMAGE_REL_AMD64_ADDR32NB = 0x0003
PNG_SIGNATURE = b"\x89PNG\r\n\x1a\n"


def render(stem, size):
    name = f"{stem}-{size}.svg"
    if not (SRC / name).exists():
        name = f"{stem}.svg"
    png = cairosvg.svg2png(
        bytestring=(SRC / name).read_bytes(), output_width=size, output_height=size
    )
    if png[:8] != PNG_SIGNATURE or struct.unpack(">II", png[16:24]) != (size, size):
        raise ValueError(f"{name}: not a {size}x{size} PNG")
    return png


def icon_group(images, first_id):
    """A GRPICONDIR: one entry per image, pointing to its RT_ICON by ID."""
    out = struct.pack("<HHH", 0, 1, len(images))
    for i, (size, png) in enumerate(images):
        dim = 0 if size >= 256 else size  # 0 means 256
        out += struct.pack("<BBBBHHIH", dim, dim, 0, 0, 1, 32, len(png), first_id + i)
    return out


def version_node(key, value=b"", value_len=0, text=False, children=()):
    """A node of a version resource: a length, the length of its value (in
    characters for text), its type, a UTF-16 key, the value and child nodes,
    each aligned on 32 bits."""
    out = bytearray(6)
    out += (key + "\0").encode("utf-16-le")
    out.extend(b"\0" * (-len(out) % 4))
    out += value
    for child in children:
        out.extend(b"\0" * (-len(out) % 4))
        out += child
    struct.pack_into("<HHH", out, 0, len(out), value_len, int(text))
    return bytes(out)


def version_info():
    """A VS_VERSIONINFO in en-US and Unicode (040904b0), its version numbers 0."""
    fixed = struct.pack(
        "<13I",
        0xFEEF04BD,  # dwSignature
        0x00010000,  # dwStrucVersion
        0, 0, 0, 0,  # file and product versions
        0x3F,  # dwFileFlagsMask
        0,  # dwFileFlags
        0x00040004,  # dwFileOS: VOS_NT_WINDOWS32
        1,  # dwFileType: VFT_APP
        0, 0, 0,  # subtype and date
    )
    strings = [
        version_node(key, (text + "\0").encode("utf-16-le"), len(text) + 1, text=True)
        for key, text in VERSION_STRINGS.items()
    ]
    translation = struct.pack("<HH", LANG_EN_US, 1200)
    return version_node(
        "VS_VERSION_INFO",
        fixed,
        len(fixed),
        children=(
            version_node(
                "StringFileInfo",
                text=True,
                children=(version_node(f"{LANG_EN_US:04x}04b0", text=True, children=strings),),
            ),
            version_node(
                "VarFileInfo",
                text=True,
                children=(version_node("Translation", translation, len(translation)),),
            ),
        ),
    )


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
    res = {RT_ICON: {}, RT_GROUP_ICON: {}, RT_VERSION: {1: version_info()}}
    for group, (stem, sizes) in ICON_GROUPS.items():
        first_id = len(res[RT_ICON]) + 1
        images = [(size, render(stem, size)) for size in sizes]
        res[RT_GROUP_ICON][group] = icon_group(images, first_id)
        res[RT_ICON].update({first_id + i: png for i, (_, png) in enumerate(images)})
        print(f"group {group}, {stem}: " + ", ".join(f"{s}px {len(p)} B" for s, p in images))
        if stem == "idle":
            INSTALLER_ICON.write_bytes(dict(images)[256])
    OUT.write_bytes(resource_object(res))
    print(f"wrote {OUT.relative_to(ROOT)}: {OUT.stat().st_size} B")
    print(f"wrote {INSTALLER_ICON.relative_to(ROOT)}: {INSTALLER_ICON.stat().st_size} B")


if __name__ == "__main__":
    main()
