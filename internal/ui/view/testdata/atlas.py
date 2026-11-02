"""Draws atlas.png, the web page the reference screens' preview shows.

It stands for a developer's own site in the web view, so its colors are
its own, not phroura's tokens. Run from the repository root:

    python3 internal/ui/view/testdata/atlas.py

Needs Pillow (10.2 made the committed file). The page is drawn at twice
its size and scaled down, for smooth edges.
"""

from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

W, H, S = 472, 900, 2
HERE = Path(__file__).resolve().parent
FONTS = HERE.parent.parent / "fonts"

BLUE, INK, MUTED, FAINT = "#2456C9", "#1F2328", "#59636E", "#8A939C"
LINE, BORDER, TINT = "#ECEEF1", "#D1D9E0", "#EEF3FD"


def font(weight, size):
    return ImageFont.truetype(str(FONTS / f"phroura-sans-{weight}.ttf"), round(size * S))


img = Image.new("RGB", (W * S, H * S), "#FFFFFF")
d = ImageDraw.Draw(img)


def px(*v):
    return [round(x * S) for x in v]


def text(x, y, s, f, fill):
    """Draws s with its line box's top at y."""
    asc, _ = f.getmetrics()
    d.text((x * S, y * S), s, font=f, fill=fill)
    return d.textlength(s, font=f) / S


def pill(x, y, label, f, on):
    w = d.textlength(label, font=f) / S + 20
    box = px(x, y, x + w, y + 22)
    if on:
        d.rounded_rectangle(box, radius=11 * S, fill=BLUE)
        text(x + 10, y + 4, label, f, "#FFFFFF")
    else:
        d.rounded_rectangle(box, radius=11 * S, outline=BORDER, width=S)
        text(x + 10, y + 4, label, f, MUTED)
    return w


# The navigation bar.
d.rounded_rectangle(px(18, 15, 34, 31), radius=4 * S, fill=BLUE)
text(41, 13, "Atlas", font("semibold", 15), BLUE)
x = 102
for label, on in (("Docs", False), ("Search", True), ("Team", False)):
    f = font("semibold" if on else "regular", 12.5)
    x += text(x, 15, label, f, INK if on else MUTED) + 18
d.line(px(0, 46, W, 46), fill=LINE, width=S)

# The search box and the tags.
d.rounded_rectangle(px(18, 64, W - 18, 100), radius=8 * S, outline=BORDER, width=S)
d.ellipse(px(31, 76, 42, 87), outline=FAINT, width=round(1.5 * S))
d.line(px(40, 85, 44, 89), fill=FAINT, width=round(1.5 * S))
text(52, 73, "design", font("regular", 13), INK)
x = 18
for label, on in (("All", False), ("Design", True), ("Backend", False), ("Deploy", False)):
    x += pill(x, 112, label, font("regular", 12), on) + 8

text(18, 148, "4 results tagged Design", font("regular", 12), FAINT)

# The results.
ITEMS = [
    ("Design review process", "The review steps and checklist every new page goes", "through before launch.", ["design"], "Updated 2 days ago"),
    ("Component naming", "How buttons, forms and overlays are named, and where", "their files live.", ["design", "frontend"], "Updated last week"),
    ("Dark mode checklist", "Color tokens, images and charts in dark mode, and how", "to test them.", ["design"], "Updated Oct 21"),
    ("Icon guidelines", "Stroke width, sizes and how icons line up with text.", "", ["design"], "Updated Oct 9"),
]
y = 172
for i, (title, l1, l2, tags, when) in enumerate(ITEMS):
    y += 11
    text(18, y, title, font("semibold", 14), BLUE)
    y += 22
    text(18, y, l1, font("regular", 12.5), MUTED)
    if l2:
        y += 18
        text(18, y, l2, font("regular", 12.5), MUTED)
    y += 22
    x = 18
    small = font("regular", 11.5)
    for tg in tags:
        w = d.textlength(tg, font=small) / S + 10
        d.rounded_rectangle(px(x, y, x + w, y + 17), radius=4 * S, fill=TINT)
        text(x + 5, y + 1.5, tg, small, BLUE)
        x += w + 8
    text(x, y + 1.5, when, small, FAINT)
    y += 17 + 11
    if i < len(ITEMS) - 1:
        d.line(px(18, y, W - 18, y), fill=LINE, width=S)

img.resize((W, H), Image.LANCZOS).save(HERE / "atlas.png", optimize=True)
