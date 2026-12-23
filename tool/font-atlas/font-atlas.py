#!/usr/bin/env python3
"""Bake Hack into what package atlas embeds. `bake` renders each of its TrueTypes
at each strike's cell size into a packed font file package glyph parses, DejaVu Sans
Mono's runes that Hack lacks in the regular's, and subsets that to a woff2 of Hack's own
code points; `dump` prints a font file as rows of `.` and `#`, the form a reviewer
diffs. Needs Pillow, fontTools and brotli."""

from __future__ import annotations

import argparse
import functools
import hashlib
import io
import os
import struct
import sys
import tarfile
import unicodedata
import urllib.request
from pathlib import Path
from typing import NamedTuple

from fontTools import subset
from fontTools.ttLib import TTFont
from PIL import Image, ImageDraw, ImageFont

URL = "https://raw.githubusercontent.com/source-foundry/Hack/v3.003/build/ttf/"
DEJAVU = "https://github.com/dejavu-fonts/dejavu-fonts/releases/download/version_2_37/dejavu-fonts-ttf-2.37.tar.bz2"
REPO = Path(__file__).resolve().parents[2]
MAGIC = b"TGF1"

# The general categories left out, with the wide and fullwidth runes: what a cell
# draws as a space or U+FFFD. Go's terminal.OneColumn is the
# authority: atlas's test holds the baked file to it
NOT_DRAWN = frozenset(("Mn", "Me", "Mc", "Cc", "Cf", "Zl", "Zp", "Cs", "Cn"))

# And by name what Python's tables let through and OneColumn does not, and U+FFFC, which
# DejaVu draws as nothing
LEFT_OUT = frozenset((0x0EB3, 0x268A, 0x268B, 0xFFFC))

# Box drawing and block elements join from cell to cell. The font's hinting moves
# a line by a row from one glyph to the next, so these are drawn without it, and
# box drawing is moved to where a light line falls on whole pixels
LINES = range(0x2500, 0x25A0)
BOX = range(0x2500, 0x2580)


class Draw(NamedTuple):
    size: float  # pixels an em, a whole count of 64ths: FreeType keeps no more
    threshold: int  # the coverage, of 255, from which a pixel is set


Glyphs = dict[int, list[bytes]]  # a code point's rows, a strike each


class Strike(NamedTuple):
    width: int
    height: int
    text: float  # pixels an em, as Draw's size; a face says its threshold
    lines: Draw
    shift: tuple[int, int]  # how far BOX moves right and up, in the font's units


# Smallest first, as the file orders them. Text takes the largest size at which no
# glyph that fits its advance loses a pixel off the cell. LINES take the size,
# threshold and shift at which an arm meets its edge on the same rows in every
# glyph, a corner grows no pixel, a double line keeps its gap and halves and
# quadrants tile.
STRIKES = (
    Strike(6, 12, 10.4375, Draw(10.75, 128), (16, -8)),
    Strike(8, 16, 13.75, Draw(13.75, 138), (28, -34)),
    Strike(12, 24, 20, Draw(20, 96), (26, 12)),
)


class Face(NamedTuple):
    file: str  # what package atlas embeds
    ttf: str  # its name in Hack 3.003, or in the release of DejaVu's named
    sha256: str
    thresholds: tuple[int, int, int]  # text's, by strike
    archive: str = ""  # the tar it is published in, where that is not alone


# The regular first, whose thresholds keep the most strokes and counters. A bold's
# keep them too, and at least a sixth more ink than the regular, or it reads as one
FACES = (
    Face("hack.bin", "Hack-Regular.ttf",
         "15f55cc0c85a2988d2b4b3a8cdb5d77fdfbaf319e1bb5309d725db9818fb7125", (80, 80, 96)),
    Face("hack-bold.bin", "Hack-Bold.ttf",
         "5bbf531eff7f8a0c2559c9a0656718e2828a012a9b1f60b5f54006d59a4de8d4", (104, 120, 96)),
    Face("hack-italic.bin", "Hack-Italic.ttf",
         "096fb67a2b85f3c866e9cb3e965b27c2c10b977315f4d3d7f095674be35091c1", (96, 88, 96)),
    Face("hack-bolditalic.bin", "Hack-BoldItalic.ttf",
         "64f74a079700b7dfe128551a1e28875d5ba980971e55f5e0f0596e37bdc6a6bc", (96, 120, 104)),
)

# The font Hack was made from, its cell and its baseline Hack's own: what it has and
# Hack lacks goes into the regular's file, in every style one glyph. Hack's thresholds
# draw it as heavy as Hack; at 6x12 theirs would leave the faintest runes blank
MORE = Face("hack.bin", "DejaVuSansMono.ttf",
            "b4a6c3e4faab8773f4ff761d56451646409f29abedd68f05d38c2df667d3c582", (64, 80, 96), DEJAVU)


def verified(data: bytes, face: Face, where: str) -> bytes:
    """data when it is the TTF the face names; anything else stops the tool"""
    got = hashlib.sha256(data).hexdigest()
    if got != face.sha256:
        sys.exit(f"{where}: SHA-256 {got}, not {face.sha256}")
    return data


def source(face: Face, fonts: str | None, cache: Path) -> bytes:
    """A face's TTF: from the directory named, else the cache, downloaded once"""
    if fonts:
        path = Path(fonts) / face.ttf
        return verified(path.read_bytes(), face, str(path))
    path = cache / face.ttf
    if REPO in path.resolve().parents:
        sys.exit(f"{cache}: a TTF is not kept inside the repository")
    if not path.exists():
        url = face.archive or URL + face.ttf
        with urllib.request.urlopen(url) as response:
            data = response.read()
        if face.archive:
            with tarfile.open(fileobj=io.BytesIO(data)) as tar:
                data = next(tar.extractfile(m).read() for m in tar if m.isfile() and Path(m.name).name == face.ttf)
        data = verified(data, face, url)
        cache.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
    return verified(path.read_bytes(), face, str(path))


def code_points(ttf: bytes) -> list[int]:
    """Every code point of the font's cmap a cell draws as itself, ascending"""
    return sorted(
        c
        for c in TTFont(io.BytesIO(ttf)).getBestCmap()
        if unicodedata.category(chr(c)) not in NOT_DRAWN
        and unicodedata.east_asian_width(chr(c)) not in "WF"
        and c not in LEFT_OUT
    )


def unhinted(ttf: bytes, shift: tuple[int, int]) -> bytes:
    """The TTF with no instructions on the glyphs of LINES, those of BOX moved by shift"""
    font = TTFont(io.BytesIO(ttf), recalcTimestamp=False)
    cmap, glyf, hmtx = font.getBestCmap(), font["glyf"], font["hmtx"]
    for c in LINES:
        if c not in cmap:
            continue
        glyph = glyf[cmap[c]]
        glyph.removeHinting()
        if c in BOX:
            glyph.coordinates.translate(shift)
            # the bearing moves with the outline, or FreeType moves the outline back
            hmtx[cmap[c]] = (hmtx[cmap[c]][0], hmtx[cmap[c]][1] + shift[0])
    out = io.BytesIO()
    font.save(out)
    return out.getvalue()


def face(ttf: bytes, size: float) -> ImageFont.FreeTypeFont:
    # the basic layout: one glyph a code point, whether or not Pillow has raqm
    return ImageFont.truetype(io.BytesIO(ttf), size, layout_engine=ImageFont.Layout.BASIC)


def render(font: ImageFont.FreeTypeFont, ch: str, width: int, height: int, threshold: int) -> bytes:
    """A glyph as the font file holds it: a bit a pixel, a row padded to a byte"""
    img = Image.new("L", (width, height), 0)
    ImageDraw.Draw(img).text((0, 0), ch, font=font, fill=255)
    return img.point(lambda v: 255 * (v >= threshold), "1").tobytes()


def fitted(font, ch: str, strike: Strike, threshold: int) -> Image.Image:
    """A glyph as render draws it, but moved where the cell would cut it, and drawn smaller
    where it is larger than the cell: an accent beside its capital, a box around a sign.
    font is the face at a size"""
    line, room = font(strike.text).getmetrics()[0], strike.height
    size = strike.text
    while True:
        img = Image.new("L", (strike.width + 2 * room, strike.height + 2 * room), 0)
        ImageDraw.Draw(img).text((room, room + line), ch, font=font(size), fill=255, anchor="ls")
        img = img.point(lambda v: 255 * (v >= threshold), "1")
        left, top, right, bottom = img.getbbox() or (room, room, room, room)
        if right - left <= strike.width and bottom - top <= strike.height:
            x = min(max(room, right - strike.width), left)
            y = min(max(room, bottom - strike.height), top)
            return img.crop((x, y, x + strike.width, y + strike.height))
        size -= 0.25


def shape(img: Image.Image) -> tuple[int, int]:
    """The parts a glyph is in, whose pixels may touch at a corner, and the holes in it"""
    w, h = img.width + 2, img.height + 2
    framed = Image.new("1", (w, h))
    framed.paste(img, (1, 1))
    px, left = framed.load(), {(x, y) for x in range(w) for y in range(h)}
    found = [-1, 0]  # regions of ground, less the one around the glyph, and of ink
    while left:
        stack = [left.pop()]
        ink = px[stack[0]] != 0
        found[ink] += 1
        while stack:
            x, y = stack.pop()
            for dx, dy in ((-1, 0), (1, 0), (0, -1), (0, 1), (-1, -1), (-1, 1), (1, -1), (1, 1))[: 8 if ink else 4]:
                at = (x + dx, y + dy)
                if at in left and (px[at] != 0) == ink:
                    left.remove(at)
                    stack.append(at)
    return found[1], found[0]


LARGE = Strike(48, 96, 80, Draw(80, 96), (0, 0))  # where a hairline is pixels wide


def filled(ttf: bytes, runes: list[int], thresholds: tuple[int, int, int]) -> Glyphs:
    """The runes a second face fills in. A letter takes the threshold, so all keep one
    weight; a sign, which may be hairlines, the first from there down that comes nearest
    the parts and holes it has drawn LARGE: a heart's outline is whole, a face in a disc open"""
    font = functools.cache(functools.partial(face, ttf))

    def drawn(ch: str, strike: Strike, threshold: int) -> Image.Image:
        best = fitted(font, ch, strike, threshold)
        if unicodedata.category(ch)[0] in "LN":
            return best
        want = shape(fitted(font, ch, LARGE, LARGE.lines.threshold))
        off = [abs(a - b) for a, b in zip(shape(best), want)]
        for fainter in range(threshold - 8, 32, -8):
            if not any(off):
                break
            img = fitted(font, ch, strike, fainter)
            if sum(now := [abs(a - b) for a, b in zip(shape(img), want)]) < sum(off):
                best, off = img, now
        return best

    return {c: [drawn(chr(c), s, t).tobytes() for s, t in zip(STRIKES, thresholds)] for c in runes}


def diamond(width: int, height: int) -> bytes:
    """The suit as a rhombus about the cell's middle, in render's form"""
    img = Image.new("1", (width, height), 0)
    cx, cy, hw, hh = (width - 1) / 2, (height - 1) / 2, 0.42 * width, 0.3 * height
    for y in range(height):
        for x in range(width):
            img.putpixel((x, y), int(abs(x - cx) / hw + abs(y - cy) / hh <= 1))
    return img.tobytes()


SCALE = 16  # an icon is drawn this many times over, then each pixel set from half cover


def icon(width: int, height: int, paint) -> bytes:
    """An icon in a box of the cell's width and a quarter more of height about its
    middle, in render's form: paint draws on the box as a unit square, y down,
    given a point in it and the box's width for a stroke"""
    img = Image.new("L", (width * SCALE, height * SCALE), 0)
    w, h = width * SCALE, 1.25 * width * SCALE
    top = (height * SCALE - h) / 2

    def at(x: float, y: float) -> tuple[float, float]:
        return x * w, top + y * h

    paint(ImageDraw.Draw(img), at, w)
    return img.resize((width, height), Image.Resampling.BOX).point(lambda v: 255 * (v >= 128), "1").tobytes()


def replacement(ttf: bytes, width: int, height: int) -> bytes:
    """U+FFFD as the font's question mark cut out of a diamond, one cell wide, in
    render's form: drawn SCALE times over and reduced to the cell"""
    w, h = width * SCALE, height * SCALE
    img = Image.new("L", (w, h), 0)
    d = ImageDraw.Draw(img)
    cx, cy, hw, hh = w / 2, h / 2, w / 2, 0.42 * h
    d.polygon([(cx, cy - hh), (cx + hw, cy), (cx, cy + hh), (cx - hw, cy)], fill=255)
    mark = face(ttf, 0.66 * 2 * hh)
    left, top, right, bottom = d.textbbox((0, 0), "?", font=mark)
    d.text((cx - (left + right) / 2, cy - (top + bottom) / 2), "?", font=mark, fill=0)
    return img.resize((width, height), Image.Resampling.BOX).point(lambda v: 255 * (v >= 128), "1").tobytes()


# The braille dots in bit order: dots 1 to 3 down the left column, 4 to 6 down the
# right, then 7 and 8 across the foot
BRAILLE_DOTS = ((0, 0), (0, 1), (0, 2), (1, 0), (1, 1), (1, 2), (0, 3), (1, 3))


def braille(dots: int, width: int, height: int) -> bytes:
    """A braille pattern in render's form: each dot a square in its place on a grid of
    two by four, at a pitch that runs on into the next cell, so a canvas of them keeps
    one spacing across cells"""
    img = Image.new("1", (width, height), 0)
    px, py = width // 2, height // 4
    dx, dy = max(1, px // 2), max(1, py // 2)
    for bit, (col, row) in enumerate(BRAILLE_DOTS):
        if dots >> bit & 1:
            x, y = col * px + (px - dx) // 2, row * py + (py - dy) // 2
            img.paste(1, (x, y, x + dx, y + dy))
    return img.tobytes()


def check(d: ImageDraw.ImageDraw, at, side: float) -> None:
    d.line([at(0.08, 0.55), at(0.38, 0.85), at(0.92, 0.2)], fill=255, width=round(0.2 * side), joint="curve")


def ballot(d: ImageDraw.ImageDraw, at, side: float) -> None:
    for a, b in (((0.12, 0.2), (0.88, 0.86)), ((0.88, 0.2), (0.12, 0.86))):
        d.line([at(*a), at(*b)], fill=255, width=round(0.2 * side))


def warning(d: ImageDraw.ImageDraw, at, side: float) -> None:
    d.polygon([at(0.5, 0.0), at(1.0, 0.95), at(0.0, 0.95)], fill=255)
    d.line([at(0.5, 0.34), at(0.5, 0.64)], fill=0, width=round(0.16 * side))
    d.rectangle([at(0.42, 0.72), at(0.58, 0.86)], fill=0)


def info(d: ImageDraw.ImageDraw, at, side: float) -> None:
    d.ellipse([at(0.0, 0.0), at(1.0, 1.0)], fill=255)
    d.line([at(0.5, 0.42), at(0.5, 0.82)], fill=0, width=round(0.18 * side))
    d.rectangle([at(0.41, 0.16), at(0.59, 0.32)], fill=0)


# The tool's own glyphs, drawn where Hack has none: the diamond suit, which a text
# console's font holds, so a program's glyph can be one on every screen; the icons
# a tui toast shows by its severity; U+FFFD, which a cell draws for a rune it cannot
# draw in one column; and the braille patterns of a spinner and a canvas
OWN = {
    0x2666: lambda ttf, w, h: diamond(w, h),
    0x2139: lambda ttf, w, h: icon(w, h, info),
    0x2713: lambda ttf, w, h: icon(w, h, check),
    0x26A0: lambda ttf, w, h: icon(w, h, warning),
    0x2717: lambda ttf, w, h: icon(w, h, ballot),
    0xFFFD: replacement,
    **{0x2800 + dots: lambda ttf, w, h, dots=dots: braille(dots, w, h) for dots in range(256)},
}


def regular(ttf: bytes, runes: list[int], thresholds: tuple[int, int, int]) -> Glyphs:
    """Every rune of the regular face, the tool's own among them"""
    glyphs: Glyphs = {c: [] for c in runes}
    for strike, threshold in zip(STRIKES, thresholds):
        text, lines = face(ttf, strike.text), face(unhinted(ttf, strike.shift), strike.lines.size)
        for c in runes:
            if c in OWN:
                rows = OWN[c](ttf, strike.width, strike.height)
            elif c in LINES:
                rows = render(lines, chr(c), strike.width, strike.height, strike.lines.threshold)
            else:
                rows = render(text, chr(c), strike.width, strike.height, threshold)
            glyphs[c].append(rows)
    return glyphs


def styled(ttf: bytes, base: Glyphs, thresholds: tuple[int, int, int]) -> Glyphs:
    """The runes a styled face has an outline of its own for, which by the regular's
    thresholds comes out otherwise than base: a cell draws any other as the regular
    has it, so a box, a braille pattern, an arrow and an icon are one in every style"""
    fonts = [face(ttf, strike.text) for strike in STRIKES]

    def rows(c: int, thresholds: tuple[int, int, int]) -> list[bytes]:
        return [render(f, chr(c), s.width, s.height, t) for f, s, t in zip(fonts, STRIKES, thresholds)]

    runes = [c for c in code_points(ttf) if c in base and c not in LINES and c not in OWN]
    glyphs = {c: rows(c, thresholds) for c in runes if rows(c, FACES[0].thresholds) != base[c]}
    return {c: drawn for c, drawn in glyphs.items() if drawn != base[c]}


def pack(ttf: bytes, glyphs: Glyphs) -> bytes:
    """The font file of glyph's README: the face's name, the runes, then each strike"""
    name, runes = " ".join(filter(None, face(ttf, 20).getname())).encode(), sorted(glyphs)
    out = bytearray(MAGIC + struct.pack("<HHI", len(STRIKES), len(name), len(runes)))
    out += name + bytes(-len(name) % 4)
    out += struct.pack(f"<{len(runes)}I", *runes)
    for i, strike in enumerate(STRIKES):
        out += struct.pack("<HH", strike.width, strike.height)
        out += b"".join(glyphs[c][i] for c in runes)
    return bytes(out)


def web(ttf: bytes, runes: list[int]) -> bytes:
    """The TTF as a woff2 of those code points. A page draws a code point a cell and
    scaled, so it loses its layout features, its hinting and ttfautohint's record
    of it; it keeps every name, the copyright and the license among them"""
    options = subset.Options(flavor="woff2", hinting=False, name_IDs=["*"])
    options.drop_tables += ["GSUB", "TTFA"]
    font = subset.load_font(io.BytesIO(ttf), options)
    subsetter = subset.Subsetter(options)
    subsetter.populate(unicodes=runes)
    subsetter.subset(font)
    out = io.BytesIO()
    subset.save_font(font, out, options)
    return out.getvalue()


def bake(args: argparse.Namespace) -> None:
    out = Path(args.out)

    def write(name: str, data: bytes, glyphs: int) -> None:
        (out / name).write_bytes(data)
        print(f"{out / name}: {glyphs} glyphs, {len(data)} bytes")

    first, *others = FACES
    ttf = source(first, args.fonts, Path(args.cache))
    runes = code_points(ttf)
    base = regular(ttf, sorted({*runes, *OWN}), first.thresholds)
    more = source(MORE, args.fonts, Path(args.cache))
    base |= filled(more, [c for c in code_points(more) if c not in base], MORE.thresholds)
    write(first.file, pack(ttf, base), len(base))
    write("hack.woff2", web(ttf, runes), len(runes))
    for f in others:
        ttf = source(f, args.fonts, Path(args.cache))
        glyphs = styled(ttf, base, f.thresholds)
        write(f.file, pack(ttf, glyphs), len(glyphs))


def dump(args: argparse.Namespace) -> None:
    data = Path(args.file).read_bytes()
    if data[:4] != MAGIC:
        sys.exit(f"{args.file}: no {MAGIC.decode()} header")
    count, named, glyphs = struct.unpack_from("<HHI", data, 4)
    at = 12 + (named + 3 & ~3)
    runes = struct.unpack_from(f"<{glyphs}I", data, at)
    at += 4 * glyphs
    strikes = []
    for _ in range(count):
        width, height = struct.unpack_from("<HH", data, at)
        strikes.append((width, height, at + 4))
        at += 4 + glyphs * height * ((width + 7) // 8)
    sizes = " ".join(f"{w}x{h}" for w, h, _ in strikes)
    print(f"{data[12:12 + named].decode()}: {glyphs} glyphs at {sizes}")
    for i, c in enumerate(runes):
        print(f"\nU+{c:04X} {chr(c)} {unicodedata.name(chr(c), '')}".rstrip())
        cells = [rows(data, start, width, height, i) for width, height, start in strikes]
        for y in range(max(map(len, cells))):
            print("  ".join(cell[y] if y < len(cell) else " " * len(cell[0]) for cell in cells).rstrip())


def rows(data: bytes, start: int, width: int, height: int, i: int) -> list[str]:
    """Glyph i of the strike whose glyphs start at start, a string a row"""
    stride = (width + 7) // 8
    out = []
    for at in range(start + i * height * stride, start + (i + 1) * height * stride, stride):
        bits = int.from_bytes(data[at : at + stride], "big")
        out.append(f"{bits:0{8 * stride}b}"[:width].translate({48: ".", 49: "#"}))
    return out


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__)
    commands = ap.add_subparsers(required=True)
    cache = Path(os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache") / "font-atlas"
    b = commands.add_parser("bake", help="write hack.woff2 and a .bin a face")
    b.add_argument("--fonts", help=f"the directory of Hack 3.003's TTFs; without it, fetched to the cache from {URL}")
    b.add_argument("--cache", default=cache, help="where fetched TTFs are kept (default %(default)s)")
    b.add_argument("--out", default=REPO / "atlas", help="the directory written to (default %(default)s)")
    b.set_defaults(run=bake)
    d = commands.add_parser("dump", help="print a font file, a glyph at each strike side by side")
    d.add_argument("file")
    d.set_defaults(run=dump)
    args = ap.parse_args()
    args.run(args)


if __name__ == "__main__":
    main()
