# font-atlas

Makes the files package `atlas` embeds, from the TrueTypes of Hack 3.003 and, for what
Hack lacks, of DejaVu Sans Mono 2.37, which it was made from:

- `atlas/hack.bin`: `Hack-Regular.ttf` as bitmaps at 6x12, 8x16 and 12x24, in the
  font file `glyph/README.md` lays out, and `DejaVuSansMono.ttf`'s runes it has none of.
- `atlas/hack-bold.bin`, `atlas/hack-italic.bin` and `atlas/hack-bolditalic.bin`:
  the other three faces so, each the runes it has an outline of its own for.
- `atlas/hack.woff2`: the regular's code points as a web font, without layout
  features or hinting, its name table whole.

```bash
python3 tool/font-atlas/font-atlas.py bake                 # fetches the TTFs to ~/.cache/font-atlas
python3 tool/font-atlas/font-atlas.py bake --fonts DIR     # or takes them from a directory
python3 tool/font-atlas/font-atlas.py dump atlas/hack.bin  # every glyph, its strikes side by side
```

Needs Python 3 with Pillow, fontTools and brotli. Each TTF is held to its SHA-256
whether named or fetched, and a cache inside the repository is refused: no TTF is
ever committed.

The code points are those of a font's cmap a cell draws as itself, 1,537 of Hack's and
1,669 more of DejaVu's: signs, dingbats, more Latin and Greek, Arabic and Lao letters.
`terminal.OneColumn` decides and `atlas`'s test holds the file to it. The
tool reads the same from Python's Unicode tables; a code point those tables let
through and the test turns up is left out in the tool by name.

A strike is Pillow's text at a pixel size, a pixel set from a coverage threshold:
`STRIKES` holds the size for each cell size and `FACES` the threshold for each
face at each. A bold's keeps its counters open and still sets a sixth more pixels
than the regular. Box drawing and block elements have a size and a threshold of
their own and are drawn without the font's hinting, which would put one glyph's
line a row off its neighbor's; box drawing is moved besides, by a fraction of a
pixel, to where its lines fall on whole pixels. No styled face holds them, the
tool's own glyphs or a symbol it draws as the regular does, so those stay one
glyph in every style. After a change to `STRIKES` or `FACES`, review the diff of
`dump` before and after: the test checks six lines and the full block, and the eye
the rest.

DejaVu's glyphs have Hack's em, cell and baseline, so none is scaled to match. One the
cell would cut, an accent beside a Greek capital or a box around an APL sign, is moved,
and drawn smaller where it is larger than the cell. A letter takes the strike's
threshold; a sign, which may be drawn in hairlines, the first from there down that comes
nearest the parts and holes it has when drawn large.

262 glyphs are the tool's own, drawn where Hack has none (`OWN`): the diamond
suit, U+2666, which a text console's font holds, as a rhombus so a program's
glyph can be one on every screen; the icons a `tui` toast shows by severity,
ℹ ✓ ⚠ ✗, as shapes drawn sixteen times over and reduced to the cell; U+FFFD,
which a cell draws for a rune it cannot draw in one column, as Hack's question
mark cut out of a diamond, drawn so too, one cell wide; and the 256 braille
patterns, each dot a square on a grid of two by four whose pitch runs on into
the next cell, so a canvas's dots keep one spacing. They are in `hack.bin`
alone: a page takes them from a font of its own.

The bits are FreeType's, so another Pillow may round a pixel the other way; the
files in `atlas` came from Pillow 12.3.0 (FreeType 2.14.3), fontTools 4.68.0 and
brotli 1.2.1.
