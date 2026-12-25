# glyph

A bitmap font at several cell sizes, its strikes, with a bold and italics or
without, and faces read at run time for what it lacks; the software raster that
draws a cell grid with one; and what a drawer in another runtime (a Java view, a
shader) paints from: a strike as one texture, and frames encoded for it. Every
number below is little-endian.

## The font file

`Parse` reads it where it lies and refuses any other.

```
offset  size             field
0       4                magic "TGF1"
4       2                n, the count of strikes, at least 1
6       2                l, the length of the name in bytes
8       4                g, the count of glyphs
12      l                the name, UTF-8, then zero bytes to the next multiple of 4
..      4*g              the runes, code points strictly ascending
then for each strike, strictly ascending by height:
        2                width in pixels, 1 to 32
        2                height in pixels, at least 1
        g*height*stride  the glyphs in rune order, a glyph's rows top first:
                         stride = ceil(width/8) bytes a row, bit 7 of the first
                         byte the leftmost column, the bits past the width zero
```

Every strike holds every rune; a glyph a strike does not draw is blank there.

A bold, an italic and a bold italic are each a file of its own, which a program
sets as the regular's `Font.Bold`, `Italic` and `BoldItalic`. Its strikes are at
the regular's sizes, and it holds the runes it draws otherwise alone: a cell draws
any other, or one in a face its font has not, as the regular has it.

## A face read at run time

`Font.Fallback` lists the faces that draw what no strike holds, a wide rune or one
the font lacks: a program opens them from files, with
[lixenwraith/font](https://github.com/lixenwraith/font), and a `Face` is the one
call a raster and a texture make of it.

- `Cover(mask, runes, width, height, baseline)` lays out a cell's runes together, a
  base and its marks, and writes how much of each pixel they cover, a byte a pixel,
  255 for all of it, over the last glyph, which `mask` still holds. `runes` is a
  [cluster](../README.md#clusters-links-and-underlines-in-a-color)'s, whole, or of one.
- The faces are asked in order, those of the cell's own style (`Font.Bold`'s
  `Fallback`) before the regular's, until one draws all the runes. Where none does the
  cell shows the strike's ▯ (U+25AF), as a terminal shows a rectangle for a rune its
  font lacks: in its column, or across a pair for a wide rune. A font with no ▯ gives
  its U+FFFD, and a space no font need hold is blank.
- A cluster (`Raster.SetCluster`, `Texture.SetCluster`) is asked for whole where it has
  more than one rune, in one column less U+FE0F, and where no face has it is its first
  rune, as a cell draws that alone: from the strike, or from a face. A first rune of one
  column is so in a pair's left half, the right one blank.
- A face is asked at the strike's size, two columns wide for a pair, whatever the cell
  a raster draws: its bytes are taken in the raster's 64 shades and scaled as a
  strike's pixels are. `baseline` is the rows above the line the strike's letters stand
  on, down to the foot of its H, or four fifths of the cell in a font with none.
- A raster and a texture each ask once for a rune or a cluster, a size and a style, and
  keep what was drawn, a slot of the strike's size a column, or that no face has it. A
  zoom within the strike asks for nothing, and a cluster is kept by its runes, so
  numbers that change names and change back ask for nothing either.
- Each keeps 8 MiB of slots at most, taken as they fill: 116,508 at 6x12, 65,536 at 8x16
  and 29,127 at 12x24, where a screen of 3840x2160 has 115,200 cells, 64,800 and 28,800. A
  raster keeps as much again scaled to a cell that is not the strike's. At its most it gives
  up at once every slot that no cell of the frame it is drawing holds.
- A glyph past the most of a frame that holds as many by itself is ▯ in a texture. A raster
  asks for it at each draw.

## The texture

`NewTexture(strike).Bytes()`, a strike as a cell drawer uploads it:

```
offset     size   field
0          4      w, a cell's width in pixels
4          4      h, its height
8          4      s, the count of slots
12         s*w*h  the mask, a slot below the last: a slot's rows top first, a byte
                  a pixel, 255 where it covers all of it and 0 where none
```

Slots 0 to 6 are [lines](#lines): an underline single, double, curly and dotted, a
strikethrough, and the cursor's underline and bar. Past them each glyph with a set
bit takes the next slot, in rune order, the regular's and then those of each other
face the font has, and last come two for ▯ across a pair, each half with its columns
twice as wide; a blank glyph has none and is painted as background. Each strike so has
slots of its own.

What a `Fallback`'s faces draw comes behind those, in slots `Texture.Frame` makes as a
frame first names them, one for a glyph in a column and two for one in a pair. A pixel of
theirs is one of the raster's 64 shades as a share of 255, `shade*255/64` rounded, and
`byte*64/255` rounded is the shade again. `Texture.Made` is the slots made since its last
call, nil for none:

```
offset  size       field
0       4          the count of slots the texture has now
4       8+n*w*h    for each run of slots made: the first's number, n, how many they
                   are, and their rows as above
```

A drawer takes those into the mask it holds, then the frame, and draws with both or
neither: a slot given up and used again is still the old glyph's in cells which that frame
is about to change. `Texture.Most` is how many slots there will be at most, for a drawer
that makes its mask once.

`SetCluster`, `Frame` and `Made` are called by one goroutine at a time, or under one
lock. A texture knows the clusters it was told: a host keeps their names, and tells the
texture of the strike a zoom comes to every one before its first frame.

## Frames

A `terminal.Frames` encodes for the drawer with one of two encoders. Colors are
`terminal.CellColors`: reverse swapped, dim halved, a palette index resolved.

`Texture.Frame`, the cells changed since the frame the drawer holds:

```
offset  size  field
0       4     cols
4       4     rows
8       4     c, the count of records
12      16*c  a record a cell, four words: its index, row-major; the slot of
              the glyph a terminal's cell draws (`terminal.CellGlyph`),
              0xffffffff for background only; its foreground and its
              background as 0xRRGGBB, the top byte of each its attributes
..      8*u   for each of those cells whose underline has a color of its own,
              in the same order, two words: its index and that color as
              0xRRGGBB; u is what the frame's length leaves
```

`android.View.Take` puts the slots its frame made behind that, where it made any: the
word 0xffffffff, which is no cell's index, and what `Made` gave.

The attributes are `terminal.Attr`'s own bits, its low byte over the foreground
and its high one over the background, so the top byte is no alpha: a drawer that
takes a color as ARGB makes it 0xff. Reverse and dim are in the colors, so their
bits are clear, as every bit not named here is. Two of those a cell's colors take
stand here for the cursor, which `Frames` draws over the record of its cell, or
both of a wide rune's: a line of its own is a bit, a block the two colors swapped:

```
over the foreground        over the background
0x01  bold                 0x04  strikethrough
0x04  italic               0x18  the shape, with an underline: 0x00 single,
0x08  underline                  0x08 double, 0x10 curly, 0x18 dotted
0x10  blink
0x40  the cursor's
      underline
0x80  the cursor's bar
```

A drawer paints the background, then the slot in the foreground, which is the
glyph in its face already, then the lines over it: the slot of the underline's
shape, 0 to 3, in its own color where the frame gives it one, then in the foreground
slot 4 and the cursor's, 5 and 6. A wide rune is two records, a
change to either half sending both, each with a slot of its own half, painted as any
other: `Texture.Frame` clears the two bits, 0x20 and 0x40 over the background, by which
`terminal.CellFrame` marks the halves. A blink is drawn steady here, its bit there for a
drawer that would blink.

`Raster.Frame`, the picture itself, for a drawer that cannot paint cells, the
cursor `Raster.SetCursor` was handed last drawn in it:

```
offset  size             field
0       4                cols
4       4                rows
8       cols*w*rows*h*4  RGBA (BGRA after `SetBGRA`), rows top first, w by h
                         the raster's cell: the strike's, unless `SetCell`
                         named another
```

A cell drawer is checked with `NewProbe(tex, cols)`: `Probe.Frame`, every glyph
of every face, a pair and a rune no strike holds with the color rules and the lines
taken in turn, painted at the strike's size from the texture's `Bytes`, read after
`NewProbe`, is `Probe.Pixels`, the raster's picture of it.

## Lines

An underline, a strikethrough and the cursor's lines are drawn in code, on whole
pixels, and all but the cursor's bar join from cell to cell. An underline of a color of
its own (`Raster.FlushExtras`) keeps it whatever reverse and dim make of the cell's, and
the other lines lie over it in the foreground. In a cell `w` by `h`,
every division whole, a line is `thick = max(1, (h+8)/16)` rows and lies in the
`under = max(2, h/5)` rows at the cell's foot, `thin = max(1, under/3)`:

- single: from row `y = h - under + (under-thick+1)/2`
- double: two of `thin` rows with as many between, from `h - max(under, 3*thin)`
- curly: `thin` rows a column, from `h - under` at the cell's edges to
  `max(1, min(under-thin, w*thin/4))` rows lower in its middle, by two parabolas a
  side
- dotted: `n = max(1, w/(2*thick))` dots `thick` wide and tall on the single's
  rows, dot `i` from column `i*w/n`
- a strikethrough: from row `(h*11/10 - thick)/2`
- the cursor's: an underline of the last `max(1, (h+4)/8)` rows, and a bar of the
  first `max(1, (w+4)/8)` columns

`web/page.js` draws them by the same rule, which a test holds to these pixels.

## Picking a strike

`Font.Cell(density, dp)` is the pixels of a cell `dp` tall on a screen of `density`
pixels a dp, whole ones at the face's aspect, and the strike that draws it: the
largest no taller than the cell, so a glyph is stretched up and never down in a
font whose strikes share one aspect. With no zoom kept, a window draws at the
face's own size, its largest strike's, and an Android view at
`android.DefaultCell`. `Zoom.Scale` steps a zoom within its range and stops at
the smallest strike; the zero `Zoom` keeps the cell. When a zoom crosses a
strike, the host makes that strike's `Texture` or `Raster`, tells it the clusters'
names, and where its drawer runs elsewhere hands its encoder to `Frames.SetEncoder`: the
next frame is whole, in the new slots.

A raster draws a cell at its strike's size; a host with nothing to scale its
picture, as the Windows window, tells it the cell instead (`Raster.SetCell`),
and the byte order of a screen that takes B, G, R, A (`Raster.SetBGRA`), so its
copy converts nothing.
A strike's glyph is scaled once to its coverage of the cell, the share of each pixel
its set pixels lie over, in 64 shades, and a changed cell is its two colors
mixed by it: the strike's own size is its pixels, a whole multiple of it exact
blocks, and a stem keeps one weight wherever it falls. The raster holds one such
mask a glyph drawn, for the one size it draws, a face's within
[its bound](#a-face-read-at-run-time).

`Raster.Changed` is what the last `Flush` changed, as a host's copy of the picture
follows it: the rows of cells that moved, then each run of rows drawn. A frame
that scrolled is found by comparing it with the one before, whatever its distance
up or down, so no program names one: the raster moves those pixels and draws the
rows that came in, and a host does the same with what it shows, or takes the rows
that moved from the raster too.
