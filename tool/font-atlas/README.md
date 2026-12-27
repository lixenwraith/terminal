# font-atlas

Makes the files package `atlas` embeds, from the TrueTypes of Hack 3.003 and, for what
Hack lacks, of DejaVu Sans Mono 2.37, which it was made from:

- `atlas/hack.bin`: the outlines of `Hack-Regular.ttf`, in the font file
  `glyph/README.md` lays out, and of `DejaVuSansMono.ttf`'s runes it has none of.
- `atlas/hack-bold.bin`, `atlas/hack-italic.bin` and `atlas/hack-bolditalic.bin`:
  the other three faces so, each the runes it has an outline of its own for.
- `atlas/hack.woff2`: the regular's code points as a web font, without layout
  features or hinting, its name table whole.

```bash
python3 tool/font-atlas/font-atlas.py bake                 # fetches the TTFs to ~/.cache/font-atlas
python3 tool/font-atlas/font-atlas.py bake --fonts DIR     # or takes them from a directory
python3 tool/font-atlas/font-atlas.py dump atlas/hack.bin  # every glyph's contours, a line each
python3 tool/font-atlas/test_font_atlas.py                 # the files are this bake's, twice over
```

Needs Python 3 with fontTools and brotli. Each TTF is held to its SHA-256
whether named or fetched, and a cache inside the repository is refused: no TTF is
ever committed.

The code points are those of a font's cmap a cell draws as itself, 1,537 of Hack's and
1,669 more of DejaVu's: signs, dingbats, more Latin and Greek, Arabic and Lao letters.
`terminal.OneColumn` decides and `atlas`'s test holds the file to it. The
tool reads the same from Python's Unicode tables; a code point those tables let
through and the test turns up is left out in the tool by name.

An outline is the TrueType's, in its units, without its instructions: `glyph` lays it on a
cell's pixels as it draws it. A point midway between two that a curve bends to is left out,
as it is implied, a letter with an accent is its two parts, and outlines alike are there once.
A styled face holds the runes whose points are more than a few units off the regular's,
moved or not: no box drawing, no symbol it draws as the regular does, and none of the tool's
own glyphs, so those stay one in every style.

The header has what `glyph` lays a glyph out by: the heights of an x, a capital, a d and
what hangs under a p, the cell's foot and top, and the edges of `│`, `┃`, `║`, `─`, `━` and `═`.
Block elements are moved to the eighths of the cell they stand for.

DejaVu's glyphs have Hack's em, cell and baseline, so none is scaled to match.

262 glyphs are the tool's own, drawn where Hack has none (`DRAWN`): the diamond
suit, U+2666, which a text console's font holds, as a rhombus so a program's
glyph can be one on every screen; the icons a `tui` toast shows by severity,
ℹ ✓ ⚠ ✗, as shapes; U+FFFD, which a cell draws for a rune it cannot draw in one
column, as Hack's question mark cut out of a diamond, one cell wide; and the 256
braille patterns, which are in the file with no outline, as ░▒▓ are, `glyph` drawing
both by rule. They are in `hack.bin` alone: a page with no `PageConfig.Face` takes them
from a font of its own.

The files in `atlas` came from fontTools 4.68.0 and brotli 1.2.1. After a change to the
tool, review the diff of `dump` before and after; `atlas`'s and `glyph`'s tests hold what the
glyphs come to at each size, and the eye the rest.
