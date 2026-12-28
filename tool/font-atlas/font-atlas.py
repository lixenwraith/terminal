#!/usr/bin/env python3
"""Bake Hack into what package atlas embeds. `bake` packs the outlines of each of its
TrueTypes into a font file package glyph parses, DejaVu Sans Mono's runes that Hack lacks in
the regular's, and subsets that to a woff2 of Hack's own code points; `dump` prints a font
file's outlines, a contour a line, the form a reviewer diffs. Needs fontTools and brotli."""

from __future__ import annotations

import argparse
import hashlib
import io
import os
import struct
import sys
import tarfile
import unicodedata
import urllib.request
from math import cos, hypot, pi
from pathlib import Path
from typing import NamedTuple

from fontTools import subset
from fontTools.ttLib import TTFont

URL = "https://raw.githubusercontent.com/source-foundry/Hack/v3.003/build/ttf/"
DEJAVU = "https://github.com/dejavu-fonts/dejavu-fonts/releases/download/version_2_37/dejavu-fonts-ttf-2.37.tar.bz2"
REPO = Path(__file__).resolve().parents[2]
MAGIC = b"TGF2"
HEADER = struct.Struct("<4s4H18hI")  # glyph/README.md lays it out
LEAST, OWN = 12, 24  # the pixels a line is tall at the smallest cell and at the font's own

# The general categories left out, with the wide and fullwidth runes: what a cell
# draws as a space or U+FFFD. Go's terminal.OneColumn is the
# authority: atlas's test holds the baked file to it
NOT_DRAWN = frozenset(("Mn", "Me", "Mc", "Cc", "Cf", "Zl", "Zp", "Cs", "Cn"))

# And by name what Python's tables let through and OneColumn does not, and U+FFFC, which
# DejaVu draws as nothing
LEFT_OUT = frozenset((0x0EB3, 0x268A, 0x268B, 0xFFFC))

# What joins from cell to cell, one glyph in every style: box drawing, laid on the lines of the
# header, and block elements, on eighths of the cell
LINES = range(0x2500, 0x25A0)
BLOCKS = range(0x2580, 0x25A0)

# What package glyph draws by a rule of its own, in the file with no outline: ░▒▓ and braille
RULED = frozenset((*range(0x2591, 0x2594), *range(0x2800, 0x2900)))


class Point(NamedTuple):
    x: int
    y: int
    on: bool  # on the curve, else what a quadratic one bends to


Contour = list[Point]  # closed, the ink right of the way it goes


class Glyph(NamedTuple):
    contours: list[Contour]
    parts: list[tuple[str, int, int]] = []  # in place of contours, glyphs of the same face moved


class Face(NamedTuple):
    file: str  # what package atlas embeds
    ttf: str  # its name in Hack 3.003, or in the release of DejaVu's named
    sha256: str
    archive: str = ""  # the tar it is published in, where that is not alone


# The regular first
FACES = (
    Face("hack.bin", "Hack-Regular.ttf", "15f55cc0c85a2988d2b4b3a8cdb5d77fdfbaf319e1bb5309d725db9818fb7125"),
    Face("hack-bold.bin", "Hack-Bold.ttf", "5bbf531eff7f8a0c2559c9a0656718e2828a012a9b1f60b5f54006d59a4de8d4"),
    Face("hack-italic.bin", "Hack-Italic.ttf", "096fb67a2b85f3c866e9cb3e965b27c2c10b977315f4d3d7f095674be35091c1"),
    Face("hack-bolditalic.bin", "Hack-BoldItalic.ttf", "64f74a079700b7dfe128551a1e28875d5ba980971e55f5e0f0596e37bdc6a6bc"),
)

# The font Hack was made from, its em, its cell and its baseline Hack's own: what it has and
# Hack lacks goes into the regular's file, in every style one glyph
MORE = Face("hack.bin", "DejaVuSansMono.ttf", "b4a6c3e4faab8773f4ff761d56451646409f29abedd68f05d38c2df667d3c582", DEJAVU)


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


def code_points(font: TTFont) -> list[int]:
    """Every code point of the font's cmap a cell draws as itself, ascending"""
    return sorted(
        c
        for c in font.getBestCmap()
        if unicodedata.category(chr(c)) not in NOT_DRAWN
        and unicodedata.east_asian_width(chr(c)) not in "WF"
        and c not in LEFT_OUT
    )


def contours(font: TTFont, name: str) -> list[Contour]:
    """A glyph's outline, its components laid out, without the points a curve implies"""
    glyf = font["glyf"]
    if glyf[name].numberOfContours == 0:
        return []
    at, ends, flags = glyf[name].getCoordinates(glyf)
    points = [Point(round(x), round(y), bool(on & 1)) for (x, y), on in zip(at, flags)]
    return [spare(points[first:end + 1]) for first, end in zip([0, *(e + 1 for e in ends)], ends)]


def spare(c: Contour) -> Contour:
    """The contour less each point midway between two that curves bend to, which is implied"""
    def implied(i: int) -> bool:
        a, p, b = c[i - 1], c[i], c[(i + 1) % len(c)]
        return p.on and not a.on and not b.on and abs(a.x + b.x - 2 * p.x) <= 1 and abs(a.y + b.y - 2 * p.y) <= 1

    return [p for i, p in enumerate(c) if not implied(i)]


def glyph(font: TTFont, name: str) -> Glyph:
    """A glyph as the file holds it: a letter and its accent as the parts they are, a part
    made of others as those"""
    def leaves(name: str, x: int, y: int) -> list[tuple[str, int, int]]:
        g = font["glyf"][name]
        if not g.isComposite():
            return [(name, x, y)]
        return [leaf for c in g.components for leaf in leaves(c.glyphName, x + c.x, y + c.y)]

    return Glyph([], leaves(name, 0, 0)) if font["glyf"][name].isComposite() else Glyph(contours(font, name))


def eighths(font: TTFont, found: list[Contour]) -> list[Contour]:
    """A block element with each edge on the eighth of the cell it stands for"""
    wide, foot, top = cell(font)
    low, high = -512, 1950  # where Hack has the cell's foot and its top in these alone

    def moved(p: Point) -> Point:
        x, y = round(8 * p.x / wide), round(8 * (p.y - low) / (high - low))
        return Point(round(x * wide / 8), foot + round(y * (top - foot) / 8), p.on)

    return [[moved(p) for p in c] for c in found]


def cell(font: TTFont) -> tuple[int, int, int]:
    """The font's cell in its units: how wide, and its foot and its top over the baseline"""
    return font["hmtx"][font.getBestCmap()[ord("H")]][0], font["hhea"].descent, font["hhea"].ascent


MIDDLE = 709  # of the cell, over the baseline


def turned(c: Contour) -> Contour:
    """The contour the other way round, which cuts it out of what lies about it"""
    return c[::-1]


def polygon(*at: tuple[float, float]) -> Contour:
    """A shape of straight sides, given clockwise with y up"""
    return [Point(round(x), round(y), True) for x, y in at]


def stroke(width: float, *at: tuple[float, float]) -> Contour:
    """A line through the points, its corners sharp"""
    n = len(at)
    side = []
    for i in range(n):
        ways = []
        for a, b in ((i - 1, i), (i, i + 1)):
            if a >= 0 and b < n:
                dx, dy = at[b][0] - at[a][0], at[b][1] - at[a][1]
                ways.append((-dy / hypot(dx, dy), dx / hypot(dx, dy)))
        nx, ny = sum(w[0] for w in ways), sum(w[1] for w in ways)
        by = width / 2 * len(ways) / (nx * nx + ny * ny)
        side.append((nx * by, ny * by))
    left = [(x + dx, y + dy) for (x, y), (dx, dy) in zip(at, side)]
    right = [(x - dx, y - dy) for (x, y), (dx, dy) in zip(at, side)]
    return polygon(*left, *right[::-1])


def disc(x: float, y: float, rx: float, ry: float) -> Contour:
    """An ellipse: the points eight curves bend to, those between them implied"""
    out = 1 / cos(pi / 8)
    return [Point(round(x + rx * out * cos(pi / 4 * i)), round(y - ry * out * cos(pi / 4 * i - pi / 2)), False) for i in range(8)]


def icon(paint) -> list[Contour]:
    """An icon in a box of the cell's width and a quarter more of height about its middle:
    paint is given a place in the box as a unit square, y down, and the box's width"""
    wide = 1233

    def at(x: float, y: float) -> tuple[float, float]:
        return x * wide, MIDDLE + (0.5 - y) * 1.25 * wide

    return paint(at, wide)


def box(at, left: float, top: float, right: float, foot: float) -> Contour:
    return polygon(at(left, top), at(right, top), at(right, foot), at(left, foot))


def info(at, wide: int) -> list[Contour]:
    x, y = at(0.5, 0.5)
    return [disc(x, y, wide / 2, 1.25 * wide / 2), turned(box(at, 0.375, 0.16, 0.625, 0.32)), turned(box(at, 0.375, 0.42, 0.625, 0.84))]


def check(at, wide: int) -> list[Contour]:
    return [stroke(0.2 * wide, at(0.1, 0.55), at(0.38, 0.8), at(0.9, 0.22))]


def ballot(at, wide: int) -> list[Contour]:
    return [stroke(0.2 * wide, at(0.12, 0.2), at(0.88, 0.86)), stroke(0.2 * wide, at(0.12, 0.86), at(0.88, 0.2))]


def warning(at, wide: int) -> list[Contour]:
    return [polygon(at(0.5, 0.0), at(1.0, 0.95), at(0.0, 0.95)), turned(box(at, 0.42, 0.34, 0.58, 0.64)), turned(box(at, 0.42, 0.72, 0.58, 0.86))]


def rhombus(across: float, tall: float) -> Contour:
    """A diamond about the cell's middle, as shares of the cell each way from there"""
    x, dx, dy = 1233 / 2, across * 1233, tall * 2384
    return polygon((x, MIDDLE + dy), (x + dx, MIDDLE), (x, MIDDLE - dy), (x - dx, MIDDLE))


def replacement(font: TTFont) -> list[Contour]:
    """U+FFFD: the font's question mark cut out of a diamond, one cell wide"""
    mark, by = contours(font, font.getBestCmap()[ord("?")]), 0.645
    xs, ys = [p.x for c in mark for p in c], [p.y for c in mark for p in c]
    x, y = (min(xs) + max(xs)) / 2, (min(ys) + max(ys)) / 2

    def moved(p: Point) -> Point:
        return Point(round(1233 / 2 + (p.x - x) * by), round(MIDDLE + (p.y - y) * by), p.on)

    return [rhombus(0.5, 0.42), *(turned([moved(p) for p in c]) for c in mark)]


# The tool's own glyphs, drawn where Hack has none: the diamond suit, which a text
# console's font holds, so a program's glyph can be one on every screen; the icons
# a tui toast shows by its severity; and U+FFFD, which a cell draws for a rune it cannot
# draw in one column
DRAWN = {
    0x2666: lambda font: [rhombus(0.42, 0.3)],
    0x2139: lambda font: icon(info),
    0x2713: lambda font: icon(check),
    0x26A0: lambda font: icon(warning),
    0x2717: lambda font: icon(ballot),
    0xFFFD: replacement,
}


def number(n: int) -> bytes:
    """n seven bits a byte, the low ones first, and a high bit where more follow"""
    out = bytearray()
    while n > 127:
        out.append(n & 127 | 128)
        n >>= 7
    return bytes((*out, n))


def signed(n: int) -> int:
    return 2 * n if n >= 0 else -2 * n - 1


class Outlines:
    """The outlines of a file, one below another, those alike once"""

    def __init__(self) -> None:
        self.data = bytearray()
        self.at: dict[bytes, int] = {}

    def add(self, found: list[Contour], parts: list[tuple[int, int, int]] = []) -> int:
        """Where an outline lies, of contours or of the parts at those places"""
        out, x, y = bytearray(number(2 * len(found or parts) + bool(parts))), 0, 0
        for c in found:
            out += number(len(c))
            for p in c:
                out += number(2 * signed(p.x - x) + p.on) + number(signed(p.y - y))
                x, y = p.x, p.y
        if parts:  # each by how far back it lies, which no two glyphs' bytes share
            at = len(self.data)
            for part, dx, dy in parts:
                out += number(at - part) + number(signed(dx)) + number(signed(dy))
            self.data += out
            return at
        if (key := bytes(out)) not in self.at:
            self.at[key] = len(self.data)
            self.data += key
        return self.at[key]


def pack(font: TTFont, glyphs: dict[int, tuple[TTFont, Glyph]]) -> bytes:
    """The font file of glyph's README: the face's name and measures, the runes, where the
    outline of each lies, then those"""
    names, cmap, glyf = font["name"], font.getBestCmap(), font["glyf"]
    name = f"{names.getDebugName(1)} {names.getDebugName(2)}".encode()

    def edges(axis: int) -> list[int]:
        """Where box drawing has the edges of a double line, a heavy one and a light, and back"""
        double, heavy, light = (sorted({p[axis] for c in contours(font, cmap[ord(r)]) for p in c}) for r in ("║┃│", "═━─")[axis])
        return [double[0], heavy[0], light[0], light[1], heavy[1], double[3]]

    wide, foot, top = cell(font)
    heights = [foot, glyf[cmap[ord("p")]].yMin, glyf[cmap[ord("x")]].yMax, glyf[cmap[ord("H")]].yMax, glyf[cmap[ord("d")]].yMax, top]
    outlines, where, runes = Outlines(), [], sorted(glyphs)
    for r in runes:
        of, g = glyphs[r]
        where.append(outlines.add(g.contours, [(outlines.add(contours(of, part)), dx, dy) for part, dx, dy in g.parts]))
    out = HEADER.pack(MAGIC, len(name), LEAST, OWN, wide, *heights, *edges(0), *edges(1), len(runes))
    out += name + bytes(-len(name) % 4)
    return out + struct.pack(f"<{len(runes)}I", *runes) + struct.pack(f"<{len(runes)}I", *where) + bytes(outlines.data)


def regular(font: TTFont, more: TTFont) -> dict[int, tuple[TTFont, Glyph]]:
    """Every rune of the regular face, DejaVu's and the tool's own among them"""
    glyphs, cmap = {}, font.getBestCmap()
    for c in {*code_points(font), *RULED, *DRAWN}:
        if c in RULED:
            found = Glyph([])
        elif c in DRAWN:
            found = Glyph(DRAWN[c](font))
        elif c in BLOCKS:
            found = Glyph(eighths(font, contours(font, cmap[c])))
        else:
            found = glyph(font, cmap[c])
        glyphs[c] = font, found
    cmap = more.getBestCmap()
    return {c: (more, glyph(more, cmap[c])) for c in code_points(more)} | glyphs


def styled(font: TTFont, base: dict[int, tuple[TTFont, Glyph]]) -> dict[int, tuple[TTFont, Glyph]]:
    """The runes a styled face has an outline of its own for: a cell draws any other as the
    regular has it, so a box, a braille pattern, an arrow and an icon are one in every style"""
    cmap, glyphs = font.getBestCmap(), {}
    for c in code_points(font):
        if c in base and c not in LINES and c not in RULED and c not in DRAWN:
            of = base[c][0]
            if not alike(contours(font, cmap[c]), contours(of, of.getBestCmap()[c])):
                glyphs[c] = font, glyph(font, cmap[c])
    return glyphs


def alike(a: list[Contour], b: list[Contour]) -> bool:
    """Whether two outlines are one, moved or not, but for a few units a point"""
    if [len(c) for c in a] != [len(c) for c in b]:
        return False
    pairs = [(p, q) for c, d in zip(a, b) for p, q in zip(c, d)]
    dx, dy = (pairs[0][0].x - pairs[0][1].x, pairs[0][0].y - pairs[0][1].y) if pairs else (0, 0)
    return all(p.on == q.on and max(abs(p.x - q.x - dx), abs(p.y - q.y - dy)) <= 12 for p, q in pairs)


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
    font, more = TTFont(io.BytesIO(ttf)), TTFont(io.BytesIO(source(MORE, args.fonts, Path(args.cache))))
    base, runes = regular(font, more), code_points(font)
    write(first.file, pack(font, base), len(base))
    write("hack.woff2", web(ttf, runes), len(runes))
    for f in others:
        font = TTFont(io.BytesIO(source(f, args.fonts, Path(args.cache))))
        glyphs = styled(font, base)
        write(f.file, pack(font, glyphs), len(glyphs))


def dump(args: argparse.Namespace) -> None:
    data = Path(args.file).read_bytes()
    if data[:4] != MAGIC:
        sys.exit(f"{args.file}: no {MAGIC.decode()} header")
    _, named, least, own, wide, *measures, glyphs = HEADER.unpack_from(data)
    at = HEADER.size + (named + 3 & ~3)
    runes = struct.unpack_from(f"<{glyphs}I", data, at)
    where = struct.unpack_from(f"<{glyphs}I", data, at + 4 * glyphs)
    body = data[at + 8 * glyphs:]
    print(f"{data[HEADER.size:HEADER.size + named].decode()}: {glyphs} glyphs from {least} pixels a line, {own} its own")
    print(f"a column of {wide} units, heights {measures[:6]}, upright lines {measures[6:12]}, level ones {measures[12:]}")
    for c, at in zip(runes, where):
        print(f"\nU+{c:04X} {chr(c)} {unicodedata.name(chr(c), '')}".rstrip())
        for contour in unpacked(body, at):
            print(" ".join(f"{p.x},{p.y}" if p.on else f"({p.x},{p.y})" for p in contour))


def unpacked(body: bytes, at: int) -> list[Contour]:
    """The contours of the outline at a place in the file's, its parts laid out"""
    start = at

    def number() -> int:
        nonlocal at
        n = shift = 0
        while True:
            at += 1
            n |= (body[at - 1] & 127) << shift
            shift += 7
            if body[at - 1] < 128:
                return n

    def signed(n: int) -> int:
        return n >> 1 ^ -(n & 1)

    out: list[Contour] = []
    head, x, y = number(), 0, 0
    for _ in range(head >> 1):
        if head & 1:
            back, dx, dy = number(), signed(number()), signed(number())
            out += [[Point(p.x + dx, p.y + dy, p.on) for p in c] for c in unpacked(body, start - back)]
            continue
        out.append([])
        for _ in range(number()):
            n = number()
            x, y = x + signed(n >> 1), y + signed(number())
            out[-1].append(Point(x, y, bool(n & 1)))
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
    d = commands.add_parser("dump", help="print a font file's outlines")
    d.add_argument("file")
    d.set_defaults(run=dump)
    args = ap.parse_args()
    args.run(args)


if __name__ == "__main__":
    main()
