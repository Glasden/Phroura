#!/usr/bin/env python3
"""Build the embedded fonts in internal/ui/fonts (docs/DESIGN.md §6.1).

Downloads the pinned releases of Inter and JetBrains Mono, checks their
sha256, subsets the weights glaterm uses to the characters it needs, and
renames their families to "glaterm Sans" and "glaterm Mono", so that a
full Inter or JetBrains Mono installed on the system is not shadowed by
the subset (mygo also aliases a registered font under its own family).

Needs fontTools at the version below:

    python3 -m venv /tmp/fontenv
    /tmp/fontenv/bin/pip install fonttools==4.55.3
    /tmp/fontenv/bin/python scripts/fonts/build.py [--cache DIR]

The output is deterministic: the same inputs give the same bytes.
"""

import argparse
import hashlib
import io
import os
import sys
import tempfile
import urllib.request
import zipfile

import fontTools
from fontTools import subset
from fontTools.ttLib import TTFont

FONTTOOLS_VERSION = "4.55.3"

RELEASES = {
    "inter": {
        "url": "https://github.com/rsms/inter/releases/download/v4.1/Inter-4.1.zip",
        "sha256": "9883fdd4a49d4fb66bd8177ba6625ef9a64aa45899767dde3d36aa425756b11e",
        "license": "LICENSE.txt",
    },
    "jetbrains-mono": {
        "url": "https://github.com/JetBrains/JetBrainsMono/releases/download/v2.304/JetBrainsMono-2.304.zip",
        "sha256": "6f6376c6ed2960ea8a963cd7387ec9d76e3f629125bc33d1fdcd7eb7012f7bbf",
        "license": "OFL.txt",
    },
}


def ranges(*spans):
    out = set()
    for span in spans:
        if isinstance(span, int):
            out.add(span)
        else:
            out.update(range(span[0], span[1] + 1))
    return out


# Latin, Latin-1 Supplement, Latin Extended-A (names and paths in Central
# European languages), the rest of Windows-1252, the letters of the en-XA
# pseudo locale (mygo i18n/pseudo.go), so that its screenshots measure
# Inter and not a fallback (§10 rule 8), and the punctuation interface
# text uses (§6.1).
SANS_UNICODES = ranges(
    (0x0020, 0x007E),
    (0x00A0, 0x00FF),
    (0x0100, 0x017F),
    0x0180, 0x0181, 0x0191, 0x0192, 0x01EA, 0x01EB, 0x0271,  # ƀ Ɓ Ƒ ƒ Ǫ ǫ ɱ
    0x1E40, 0x1E7C, 0x1E7D, 0x1E8A, 0x1E8B,  # Ṁ Ṽ ṽ Ẋ ẋ
    0x02C6, 0x02DA, 0x02DC,
    (0x2010, 0x2027),  # dashes, quotes, bullet, ellipsis
    (0x2030, 0x203A),  # per mille, primes, guillemets
    0x2044, 0x20AC, 0x2122,
    (0x2190, 0x2193),  # arrows
    0x2212, 0x2713, 0x2717,
    0xFFFD,
)

# The terminal also draws what command-line tools print: box drawing and
# blocks, arrows, math, technical symbols, geometric shapes, check marks,
# braille spinners and Powerline separators, where the font has them.
MONO_UNICODES = SANS_UNICODES | ranges(
    (0x0100, 0x017F),  # Latin Extended-A
    (0x2000, 0x206F),  # General Punctuation
    (0x2070, 0x209F),  # super- and subscripts
    (0x20A0, 0x20CF),  # currency
    (0x2100, 0x214F),  # letterlike
    (0x2190, 0x21FF),  # arrows
    (0x2200, 0x22FF),  # math operators
    (0x2300, 0x23FF),  # misc technical
    (0x2460, 0x24FF),  # enclosed alphanumerics
    (0x2500, 0x257F),  # box drawing
    (0x2580, 0x259F),  # block elements
    (0x25A0, 0x25FF),  # geometric shapes
    (0x2600, 0x26FF),  # misc symbols
    (0x2700, 0x27BF),  # dingbats: ✓ ✗ ❯
    (0x27F0, 0x27FF),  # supplemental arrows
    (0x2800, 0x28FF),  # braille
    (0xE0A0, 0xE0D4),  # Powerline
)

# Inter's features the interface uses: tnum for numbers that change
# (§6.3), case and zero for the rare text that asks for them.
SANS_FEATURES = ["kern", "liga", "calt", "ccmp", "locl", "mark", "mkmk", "tnum", "case", "zero"]
# Every feature of JetBrains Mono: its ligatures (calt) are a setting
# (§11.1), off by default.
MONO_FEATURES = ["*"]

FONTS = [
    # (release, member, family, style, weight, output)
    ("inter", "extras/ttf/Inter-Regular.ttf", "glaterm Sans", "Regular", 400, "glaterm-sans-regular.ttf"),
    ("inter", "extras/ttf/Inter-Medium.ttf", "glaterm Sans", "Medium", 500, "glaterm-sans-medium.ttf"),
    ("inter", "extras/ttf/Inter-SemiBold.ttf", "glaterm Sans", "SemiBold", 600, "glaterm-sans-semibold.ttf"),
    ("jetbrains-mono", "fonts/ttf/JetBrainsMono-Regular.ttf", "glaterm Mono", "Regular", 400, "glaterm-mono-regular.ttf"),
    ("jetbrains-mono", "fonts/ttf/JetBrainsMono-Bold.ttf", "glaterm Mono", "Bold", 700, "glaterm-mono-bold.ttf"),
]

# The total size docs/DESIGN.md §6.1 allows.
BUDGET = 600 * 1024


def fetch(name, cache):
    rel = RELEASES[name]
    path = os.path.join(cache, os.path.basename(rel["url"]))
    if not os.path.exists(path):
        print(f"downloading {rel['url']}", file=sys.stderr)
        with urllib.request.urlopen(rel["url"]) as r:
            data = r.read()
        with open(path + ".part", "wb") as f:
            f.write(data)
        os.replace(path + ".part", path)
    with open(path, "rb") as f:
        data = f.read()
    got = hashlib.sha256(data).hexdigest()
    if got != rel["sha256"]:
        sys.exit(f"{path}: sha256 {got}, want {rel['sha256']}")
    return zipfile.ZipFile(io.BytesIO(data))


def rename(font, family, style):
    """Gives the font the family glaterm registers it under."""
    name = font["name"]
    version = name.getDebugName(5) or ""
    ps = family.replace(" ", "") + "-" + style
    ribbi = style in ("Regular", "Bold", "Italic", "Bold Italic")
    # Mac records would keep the old names; Windows reads the others.
    name.removeNames(platformID=1)
    for nid in (1, 2, 3, 4, 6, 16, 17, 21, 22):
        name.removeNames(nameID=nid)
    records = {
        1: family if ribbi else f"{family} {style}",
        2: style if ribbi else "Regular",
        3: f"{version.split(';')[0]};glaterm;{ps}",
        4: f"{family} {style}",
        6: ps,
        16: family,
        17: style,
    }
    for nid, value in records.items():
        name.setName(value, nid, 3, 1, 0x409)


def build(cache, out_dir):
    if fontTools.version != FONTTOOLS_VERSION:
        sys.exit(f"fontTools {fontTools.version}; this script is pinned to {FONTTOOLS_VERSION}")
    zips = {name: fetch(name, cache) for name in RELEASES}
    total = 0
    for release, member, family, style, weight, output in FONTS:
        font = TTFont(io.BytesIO(zips[release].read(member)), recalcTimestamp=False)
        mono = family.endswith("Mono")
        opts = subset.Options()
        opts.layout_features = MONO_FEATURES if mono else SANS_FEATURES
        opts.name_IDs = ["*"]
        opts.name_languages = [0x409]
        opts.notdef_outline = True
        opts.glyph_names = False
        opts.recalc_timestamp = False
        sub = subset.Subsetter(opts)
        sub.populate(unicodes=MONO_UNICODES if mono else SANS_UNICODES)
        sub.subset(font)
        rename(font, family, style)
        if font["OS/2"].usWeightClass != weight:
            sys.exit(f"{member}: weight {font['OS/2'].usWeightClass}, want {weight}")
        buf = io.BytesIO()
        font.save(buf)
        data = buf.getvalue()
        with open(os.path.join(out_dir, output), "wb") as f:
            f.write(data)
        total += len(data)
        print(f"{output}: {len(data)} bytes, {len(font.getGlyphOrder())} glyphs", file=sys.stderr)

    with open(os.path.join(out_dir, "OFL.txt"), "w", encoding="utf-8", newline="\n") as f:
        f.write("The embedded fonts are subsets of Inter and JetBrains Mono, renamed to\n"
                "glaterm Sans and glaterm Mono. Both are licensed under the SIL Open Font\n"
                "License, Version 1.1; their license texts follow.\n")
        for release, title in (("inter", "Inter"), ("jetbrains-mono", "JetBrains Mono")):
            text = zips[release].read(RELEASES[release]["license"]).decode("utf-8").replace("\r\n", "\n")
            f.write(f"\n==== {title} ====\n\n{text.strip()}\n")

    print(f"total: {total} bytes of {BUDGET}", file=sys.stderr)
    if total > BUDGET:
        sys.exit(f"the fonts are {total} bytes, over the budget of {BUDGET} (docs/DESIGN.md §6.1)")


def main():
    root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    p.add_argument("--cache", help="directory for the downloaded releases (default: a temporary one)")
    p.add_argument("--out", default=os.path.join(root, "internal", "ui", "fonts"))
    args = p.parse_args()
    os.makedirs(args.out, exist_ok=True)
    if args.cache:
        os.makedirs(args.cache, exist_ok=True)
        build(args.cache, args.out)
    else:
        with tempfile.TemporaryDirectory() as cache:
            build(cache, args.out)


if __name__ == "__main__":
    main()
