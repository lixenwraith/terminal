# glyph

A font of outlines, drawn in a cell of any size with its edges in shades, with a bold and
italics or without, and faces read at run time for what it lacks; the software raster that
draws a cell grid with one; and what a drawer in another runtime (a Java view, a shader, a
page) paints from: the font at a size as one texture, and frames encoded for it. Every
number below is little-endian.

## The font file

`Parse` reads it where it lies and refuses one off this layout. Heights are over the line
letters stand on, in the font's units, as every place in an outline is.

```
offset  size  field
0       4     magic "TGF2"
4       2     l, the length of the name in bytes
6       2     how many pixels tall the smallest cell is, at least 2
8       2     and the font's own, which a host that is asked for no other draws
10      2     how wide a column is, 1 to 16384 units
12      6*2   signed heights, each no lower than the last: the cell's foot, what hangs
              under the line, an x, a capital, the tallest letter and the cell's top
24      6*2   the edges of box drawing's upright lines from the left: a double's, a
              heavy's and a light's, then the light's, the heavy's and the double's
36      6*2   the same of its level lines, from the foot
48      4     g, the count of glyphs
52      l     the name, UTF-8, then zero bytes to the next multiple of 4
..      4*g   the runes, code points strictly ascending
..      4*g   by glyph, the byte of the outlines where its own starts
..            the outlines
```

An outline is numbers of seven bits a byte, the low ones first and a high bit where more
follow, 31 bits at most; a signed one is written as `2n`, or `-2n-1` where it is below 0. The
first is twice the count of contours, or twice the count of parts and 1:

- A contour is the count of its points, and two numbers for each: how far right of the last
  point it lies, signed, that doubled and 1 added where it is on the curve, and how far above
  it, signed; the first is so from 0, 0. Off the curve a point is what a quadratic one bends
  to, and between two of those it passes midway. A contour closes, its ink right of the way it
  goes.
- A part is another glyph's outline of contours, moved: how many bytes back that starts, and
  how far right and how far up it goes, signed. A letter and its accent are two.

A glyph whose outline is off this, or has over 16,384 points or contours, is drawn as nothing.

A bold, an italic and a bold italic are each a file of its own, which a program
sets as the regular's `Font.Bold`, `Italic` and `BoldItalic`. It holds the runes it draws
otherwise alone: a cell draws any other as the regular has it.

## How a glyph is drawn

`Font.Strike(height)` is the font in a cell so many pixels tall and half as wide, an odd
height's last row left between lines, as in a cell of 8 by 17: an `Atlas`. Under 12 an odd one has
the width and the letters of the even one above it, with a row less, as in cells of 6 by 11, 5 by
9 and 4 by 7. It costs nothing to have, and no size is stretched from another. What follows is done
as a cell first asks for a glyph:

- An x is whole pixels tall, rounded up from a quarter of one on, and that scales every height.
  Letters stand under the first `(8*h+5)/10` rows of a cell `h` tall.
- The glyph's strokes are found in its outline: an edge along an axis where ink begins, at
  least a fourteenth of a column long, and the nearest that faces it where it ends, a third of
  a column off at most.
- Each stroke starts on a whole pixel and is one wide at least. What it has past a whole one is
  a column or a row in part beside those, which keeps the weight from one size to the next. The
  outmost are laid first, and one between two others where a whole pixel stays clear beside it.
- A stroke's edge, or the glyph's end, on a height letters share is on that height's row. What
  would pass the cell, an accent over a capital, is fitted into it.
- What lies between moves in proportion. A pixel then has the share of it the outline covers,
  in 16 shades and 0, by whole numbers alone: every machine draws the same.

Three strokes a pixel wide, what is clear between them and what is to the next letter take six
columns. In a cell of five or four, a line under 11 pixels, a stroke is not widened to a pixel:

- It is as thick as it is, three quarters of a pixel at least, in a column or a row of its own as
  above. So a bold letter is still told from a regular one, which it is not where both are a pixel.
- A glyph lies half a pixel further left, in all columns but the last, which is clear to the next
  letter. In five one with no stroke at either side, a T or a v, stays about the middle column where
  its strokes lie in columns no less so.
- One with three strokes across or more, an m, a w, an M or a zero with its dot, takes the whole cell,
  and a stroke with no column or row to itself is where its place in proportion has it, in shades: an
  m's middle one in four columns, the middle one of an e's three in an x of four rows.
- Two strokes of which neither lies over the other, a tilde's, need nothing clear between them.

Four columns are the least that hold two strokes, what is between them and a column to the next
letter, and seven rows an x of four, two over it and one under: so Hack's smallest cell is 4 by 7.

What joins the next cell's goes by one grid of the size and by no stroke of its own: box
drawing (U+2500 to U+257F) by the lines of the header, a light one as thick as an underline, a
heavy one twice that and a double's two on either side of where the light one lies, its
corners on whole pixels but in an arc or a diagonal; blocks and the triangles of a status line
(U+2580 to U+259F, U+E0B0 to U+E0B3) by the cell's own edges, an eighth a pixel at least. In four
columns the lines lie about the second, the middle of a letter's three. Two kinds have no outline in
the file: ░▒▓ cover a quarter, a half and three quarters of every pixel, and braille's dots are
squares in a grid of two by four whose pitch runs on into the next cell.

## A face read at run time

`Font.Fallback` lists the faces that draw what the font does not, a wide rune or one
it lacks: a program opens them from files, with
[lixenwraith/font](https://github.com/lixenwraith/font), and a `Face` is the one
call a raster and a texture make of it.

- `Cover(mask, runes, width, height, baseline)` lays out a cell's runes together, a
  base and its marks, and writes how much of each pixel they cover, a byte a pixel,
  255 for all of it, over the last glyph, which `mask` still holds. `runes` is a
  [cluster](../README.md#clusters-links-and-underlines-in-a-color)'s, whole, or of one.
- The faces are asked in order, those of the cell's own style (`Font.Bold`'s
  `Fallback`) before the regular's, until one draws all the runes. Where none does the
  cell shows the font's ▯ (U+25AF), as a terminal shows a rectangle for a rune its
  font lacks: in its column, or across a pair for a wide rune. A font with no ▯ gives
  its U+FFFD, and a space no font need hold is blank.
- A cluster (`Raster.SetCluster`, `Texture.SetCluster`) is asked for whole where it has
  more than one rune, in one column less U+FE0F, and where no face has it is its first
  rune, as a cell draws that alone: from the font, or from a face. A first rune of one
  column is so in a pair's left half, the right one blank.
- A face is asked at the cell's size, two columns wide for a pair, and its glyph is what it
  gave, in 64 shades: none of what is above is done to it. `baseline` is the rows above the
  line the font's letters stand on.
- A raster and a texture ask once for a rune or a cluster and a style, and keep what was
  drawn, or that no face has it. A cluster is kept by its runes, so numbers that change names
  and change back ask for nothing.
- `AskAgain` has what no face had, at any size of a `Textures`, asked for once more: for a face that
  finds its fonts as it is asked. What one drew is kept, and not asked for. A cell that did not
  change is drawn by a whole frame alone, which a drawer's `Sync` makes of the next one, and by the
  drawer's own goroutine: `window.Window.AskAgain` does both, whoever calls it.

## What is kept

- The glyphs of a size, the font's own and its faces', are drawn as frames first name them and
  kept, a slot of the cell's size a column, in 8 MiB at most, taken as they fill: 299,593 slots
  at 4x7, 116,508 at 6x12, 29,127 at 12x24 and 1,820 at 48x96, where a screen of 3840x2160 has
  295,680 cells, 115,200, 28,800 and 1,760. At its most a texture gives up at once every slot that no cell of the frame
  it is drawing holds. A font with no face to ask has room for its own glyphs and no more.
- A glyph past the most of a frame that holds as many by itself is ▯ in a texture. A raster
  draws it at each cell.
- `Textures` keeps the textures of a font by size, so a size come back to draws nothing anew:
  those not in use take 8 MiB more at most, the one longest ago in use given up first, and all
  know the clusters named.

## The texture

`NewTexture(atlas).Bytes()`, a font at a size as a cell drawer uploads it:

```
offset     size   field
0          4      w, a cell's width in pixels
4          4      h, its height
8          4      s, the count of slots
12         s*w*h  the mask, a slot below the last: a slot's rows top first, a byte
                  a pixel, 255 where it covers all of it and 0 where none
```

Slots 0 to 9 are [lines](#lines): an underline single, double, curly and dotted, a
strikethrough, the cursor's underline and bar, and its hollow block, whole and around a pair's
left and right half. Behind them are ▯ and the two halves of it
across a pair, where the font has one or a U+FFFD, and all those stay. `Texture.Frame` makes
the others as a frame first names them, one for a glyph in a column and two for one in a pair,
in the frame's order or where one was given up; a blank glyph has none and is painted as
background.

A pixel is one of 64 shades as a share of 255, `shade*255/64` rounded, and `byte*64/255`
rounded is the shade again. `Texture.Made` is the slots made since its last call, nil for none:

```
offset  size       field
0       4          the count of slots the texture has now
4       8+n*w*h    for each run of slots made: the first's number, n, how many they
                   are, and their rows as above
```

A drawer takes those into the mask it holds, then the frame, and draws with both or
neither: a slot given up and used again is still the old glyph's in cells which that frame
is about to change. `Atlas.Most` is how many slots there will be at most, for a drawer
that makes its mask once.

`SetCluster`, `Frame` and `Made`, and a raster of the texture's (`Texture.Raster`), are called
by one goroutine at a time, or under one lock.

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
              0xRRGGBB
..      8     0xfffffffe and a color, where the cursor over the frame is a
              line in one that is not its cell's foreground, whether or not
              a record holds it
```

Pairs run to the frame's end. No cell's index is as high as 0xf0000000: a drawer passes over a
pair whose first word is and that it does not know, but for 0xffffffff, where the pairs end, as
`android.View.Take` puts that word and what `Made` gave behind a frame that made slots.

The attributes are `terminal.Attr`'s own bits, its low byte over the foreground
and its high one over the background, so the top byte is no alpha: a drawer that
takes a color as ARGB makes it 0xff. Reverse and dim are in the colors, so their
bits are clear, as every bit not named here is. Two of those a cell's colors take
stand here for the cursor, which `Frames` draws over the record of its cell, or
both of a wide rune's: a line of its own is a bit, a block the record's two colors:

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

0x40 and 0x80 together are the cursor's hollow block, and then 0x20 or 0x40 over the background
says that the cell is a pair's left or right half.

A drawer paints the background, then the slot in the foreground, which is the
glyph in its face already, then the lines over it: the slot of the underline's
shape, 0 to 3, in its own color where the frame gives it one, then slot 4 in the foreground,
then the cursor's, 5, 6, or 7 to 9 around a cell or a pair's half, in the color the frame
gives that or in the foreground. A wide rune is two records, a change to either half sending
both, each with a slot of its own half, painted as any other: `Texture.Frame` clears the two
bits, 0x20 and 0x40 over the background, by which `terminal.CellFrame` marks the halves, but
for the hollow block over them. A blink is drawn steady here, its bit there for a drawer that
would blink.

`Raster.Frame`, the picture itself, for a drawer that cannot paint cells, the
cursor `Raster.SetCursor` was handed last drawn in it:

```
offset  size             field
0       4                cols
4       4                rows
8       cols*w*rows*h*4  RGBA (BGRA after `SetBGRA`), rows top first, w by h
                         the raster's cell
```

A cell drawer is checked with `NewProbe(tex, cols)`: `Probe.Frame`, every glyph
of every face, a pair and a rune the font lacks with the color rules and the lines
taken in turn, painted from the texture's `Bytes`, read after `NewProbe`, is
`Probe.Pixels`, the raster's picture of it, at a size whose texture has room for them all: up
to 24x48 for Hack's family. A pixel mixes the two colors as they are sent, by its shade,
`(fg*shade + bg*(64-shade) + 32) / 64` in each channel.

## Lines

An underline, a strikethrough and the cursor's lines are drawn in code, on whole
pixels, and all but the cursor's bar and hollow block join from cell to cell. An underline of a color of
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
  first `max(1, (w+4)/8)` columns; the hollow block is `thick` along each edge of its cell,
  or of its pair

The cursor is in a color of its own or in its cell's two, a block swapping them, but where they
are too near each other to tell, white, or black over a light background
(`terminal.Cursor.Colors`).

`web/page.js` draws them by the same rule, which a test holds to these pixels.

## The size of a cell

`Font.Sizes` is the smallest cell a font reads in and its own. `Font.Cell(density, dp)` is the
font in a cell `dp` tall on a screen of `density` pixels a dp: whole pixels, twice as many high
as wide, and never under the smallest that is, 4 by 8 in Hack. With no zoom kept, a window draws at the font's own size
and an Android view at `android.DefaultCell`. `Zoom.Scale` steps a zoom within its range and
stops at that cell; the zero `Zoom` keeps the cell. When a zoom comes to another size,
the host takes that size's `Texture` from its `Textures`, or a raster of it, and where its
drawer runs elsewhere hands its encoder to `Frames.SetEncoder`: the next frame is whole, in the
new slots.

A raster draws in R, G, B, A, or in the B, G, R, A a screen may take (`Raster.SetBGRA`), so a
copy converts nothing, or in memory that a host shares with who shows it (`Raster.DrawIn`), its
rows as far apart as the host's picture has them, so there is no copy. A changed cell is its two
colors mixed by the glyph's shades, and none but the two where the glyph covers whole pixels alone.

`Raster.Changed` is what the last `Flush` changed, as a host's copy of the picture
follows it: the rows of cells that moved, then each run of rows drawn. A frame
that scrolled is found by comparing it with the one before, whatever its distance
up or down, so no program names one: the raster moves those pixels and draws the
rows that came in, and a host does the same with what it shows, or takes the rows
that moved from the raster too.
