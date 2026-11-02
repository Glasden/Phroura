#!/usr/bin/env python3
"""Build the embedded Lucide and lobe-icons subsets in internal/ui/icons.

Needs only the Python standard library. From the repository root:

    python3 scripts/icons/build.py [--cache DIR]

Lucide icons are listed in names.txt; monochrome lobe-icons brands are in
brands.txt, with explicit Go identifiers. Downloads pinned releases and the
lobe-icons license, checks their sha256 and caches them in phroura-icons
under the system's temporary directory by default. Normalizes SVG roots,
strips comments and brand titles, and preserves upstream paths. Writes the
SVGs, upstream licenses and Go names/checksums, deleting unlisted SVGs only
after all inputs pass validation.

The output is deterministic: the same list and release give the same
bytes, with no times or local paths in them.
"""

import argparse
import hashlib
import io
from pathlib import Path
import re
import sys
import tarfile
import tempfile
import urllib.request
import xml.etree.ElementTree as ET


# Published 2026-10-17T06:20:43.287Z (npm metadata): the newest release at
# least two weeks old when it was pinned.
VERSION = "1.59.0"
URL = f"https://registry.npmjs.org/lucide-static/-/lucide-static-{VERSION}.tgz"
SHA256 = "39e2f835692c193233ac7bcdf34eb0cc2da0f839fd9f3674c34d2751bccf37f0"
# Published 2026-09-21T06:16:04.461Z (npm metadata): pinned only after
# at least two weeks, to avoid adopting a newly published release.
# The tarball was verified against registry dist.integrity (sha512) before
# pinning its sha256 below.
LOBE_VERSION = "1.95.1"
LOBE_URL = f"https://registry.npmjs.org/@lobehub/icons-static-svg/-/icons-static-svg-{LOBE_VERSION}.tgz"
LOBE_SHA256 = "fc2a063f9c5db18f6b3f27a62670c95a9e767cc45ba7bbe5d949f9f9af090fc3"
# The npm package has no license file; use upstream LICENSE at this
# version's gitHead commit (verified against npm registry metadata).
LOBE_COMMIT = "49a2130df7bfa5eb1b088261bff20a37e2967789"
LOBE_LICENSE_URL = f"https://raw.githubusercontent.com/lobehub/lobe-icons/{LOBE_COMMIT}/LICENSE"
LOBE_LICENSE_SHA256 = "add9d7531d1b21646317a8958e38fc727506fa39d24bdecb44154d943c82753a"
OUT = Path(__file__).resolve().parents[2] / "internal/ui/icons"


def identifier(name):
    return "".join(part[0].upper() + part[1:] for part in name.split("-"))


def read_names(filename, brands=False):
    names = []
    for line in (OUT / filename).read_text(encoding="utf-8").splitlines():
        fields = line.split("#", 1)[0].split()
        if not fields:
            continue
        if len(fields) != (2 if brands else 1):
            raise ValueError(f"invalid entry in {filename}: {line!r}")
        name = fields[0]
        if not re.fullmatch(r"[a-z][a-z0-9]*(?:-[a-z0-9]+)*", name):
            raise ValueError(f"invalid icon name: {name!r}")
        ident = fields[1] if brands else identifier(name)
        if not re.fullmatch(r"[A-Z][A-Za-z0-9]*", ident):
            raise ValueError(f"invalid Go identifier: {ident!r}")
        names.append((name, ident))
    if not 0 < len(names) <= 65535:
        raise ValueError(f"{filename} must contain 1..65535 icons")
    return names


def fetch(cache, filename, url, sha256):
    cache.mkdir(parents=True, exist_ok=True)
    path = cache / filename
    if path.exists():
        data = path.read_bytes()
    else:
        print(f"downloading {url}", file=sys.stderr)
        with urllib.request.urlopen(url, timeout=60) as response:
            data = response.read()
    got = hashlib.sha256(data).hexdigest()
    if got != sha256:
        raise ValueError(f"{path}: sha256 {got}, want {sha256}")
    if not path.exists():
        path.write_bytes(data)
    return data


def normalize(data):
    text = data.decode("utf-8").replace("\r\n", "\n").replace("\r", "\n")
    text = re.sub(r"<!--.*?-->", "", text, flags=re.DOTALL).strip()
    root = re.match(r"<svg\b[^>]*>", text)
    if root is None:
        raise ValueError("expected an SVG root element")
    # Rewrite the opening tag only; paths and other children stay as upstream has them.
    opening = re.sub(r'\s+class="[^"]*"', "", root[0])
    opening, count = re.subn(r'stroke-width="[^"]*"', 'stroke-width="1.5"', opening)
    if count != 1:
        raise ValueError("expected exactly one root stroke-width")
    text = opening + text[root.end():] + "\n"
    svg = ET.fromstring(text)
    if svg.tag != "{http://www.w3.org/2000/svg}svg":
        raise ValueError("unexpected SVG namespace or root")
    for key, want in {
        "viewBox": "0 0 24 24",
        "fill": "none",
        "stroke": "currentColor",
        "stroke-width": "1.5",
        "stroke-linecap": "round",
        "stroke-linejoin": "round",
    }.items():
        if svg.get(key) != want:
            raise ValueError(f"unexpected {key}: {svg.get(key)!r}")
    if any("class" in element.attrib for element in svg.iter()):
        raise ValueError("unexpected child class attribute")
    return text.encode("utf-8")


def normalize_brand(data):
    text = data.decode("utf-8").replace("\r\n", "\n").replace("\r", "\n")
    text = re.sub(r"<!--.*?-->", "", text, flags=re.DOTALL).strip()
    text = re.sub(r"<title\b[^>]*>.*?</title\s*>", "", text, flags=re.DOTALL)
    root = re.match(r"<svg\b[^>]*>", text)
    if root is None:
        raise ValueError("expected an SVG root element")
    # Rewrite only the opening tag and title; preserve upstream path bytes.
    opening = re.sub(r'''\s+(?:width|height|style|fill)\s*=\s*(?:"[^"]*"|'[^']*')''', "", root[0])
    text = opening[:-1] + ' fill="currentColor">' + text[root.end():] + "\n"
    svg = ET.fromstring(text)
    if svg.tag != "{http://www.w3.org/2000/svg}svg" or svg.get("viewBox") != "0 0 24 24":
        raise ValueError("expected SVG namespace and 24-unit viewBox")
    allowed = {"{http://www.w3.org/2000/svg}" + tag for tag in
               ("g", "path", "circle", "ellipse", "rect", "line", "polyline", "polygon")}
    for element in svg.iter():
        if element is not svg and element.tag not in allowed:
            raise ValueError(f"unsupported brand SVG element: {element.tag}")
        for key, value in element.attrib.items():
            if key in ("fill", "stroke") and value not in ("currentColor", "none"):
                raise ValueError(f"non-monochrome brand {key}: {value!r}")
            if key in ("style", "color", "stop-color"):
                raise ValueError(f"unsupported brand SVG attribute: {key}")
    return text.encode("utf-8")


def generated_go(names, svgs):
    lines = [
        "// Code generated by scripts/icons/build.py; DO NOT EDIT.",
        "", "package icons", "",
        "// Name identifies an embedded icon (Lucide or a monochrome lobe-icons brand); zero is invalid.",
        "type Name uint16", "", "const (",
    ]
    for i, (_, ident) in enumerate(names):
        lines.append("\t" + ident + (" Name = iota + 1" if i == 0 else ""))
    lines += [")", "", "// LucideVersion is the pinned lucide-static npm release.",
              f'const LucideVersion = "{VERSION}"', "",
              "// LobeIconsVersion is the pinned @lobehub/icons-static-svg npm release.",
              f'const LobeIconsVersion = "{LOBE_VERSION}"', "", "var iconNames = [...]string{", '\t"",']
    lines += [f'\t"{name}",' for name, _ in names]
    lines += ["}", "", "var svgSHA256 = [...]string{", '\t"",']
    lines += [f'\t"{hashlib.sha256(svgs[name]).hexdigest()}",' for name, _ in names]
    lines += ["}", ""]
    return "\n".join(lines).encode("utf-8")


def build(cache):
    lucide = read_names("names.txt")
    brands = read_names("brands.txt", brands=True)
    names = lucide + brands
    if len(names) > 65535 or any(len({entry[i] for entry in names}) != len(names) for i in (0, 1)):
        raise ValueError("too many icons or duplicate filenames / Go identifiers across manifests")
    data = fetch(cache, f"lucide-static-{VERSION}.tgz", URL, SHA256)
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive:
        svgs = {name: normalize(archive.extractfile(f"package/icons/{name}.svg").read())
                for name, _ in lucide}
        license_text = archive.extractfile("package/LICENSE").read()
    data = fetch(cache, f"icons-static-svg-{LOBE_VERSION}.tgz", LOBE_URL, LOBE_SHA256)
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive:
        svgs.update({name: normalize_brand(archive.extractfile(f"package/icons/{name}.svg").read())
                     for name, _ in brands})
    lobe_license = fetch(cache, f"lobe-icons-{LOBE_COMMIT}-LICENSE", LOBE_LICENSE_URL, LOBE_LICENSE_SHA256)
    go = generated_go(names, svgs)
    # Overwrite the output only once every icon checked out; nothing else in
    # the archive is extracted.
    svg_dir = OUT / "svg"
    svg_dir.mkdir(parents=True, exist_ok=True)
    for name, data in svgs.items():
        (svg_dir / f"{name}.svg").write_bytes(data)
    for old in sorted(svg_dir.glob("*.svg")):
        if old.stem not in svgs:
            old.unlink()
    (OUT / "LICENSE").write_bytes(license_text)
    (OUT / "LICENSE-lobe-icons").write_bytes(lobe_license)
    (OUT / "icons_gen.go").write_bytes(go)
    print(f"generated {len(lucide)} Lucide {VERSION} icons and {len(brands)} lobe-icons {LOBE_VERSION} brands")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path,
                        default=Path(tempfile.gettempdir()) / "phroura-icons")
    args = parser.parse_args()
    try:
        build(args.cache)
    except (OSError, ValueError, KeyError, tarfile.TarError, ET.ParseError) as error:
        sys.exit(str(error))


if __name__ == "__main__":
    main()
