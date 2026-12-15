# canvas

Drawing below the size of a cell, on a `tui.Region`. Three canvases, each a
plain struct whose zero value `Fit` sizes in cells:

- `Pixels`: half blocks, two pixels a cell, each a color of its own. A pixel
  is half a cell high, so a picture keeps its shape.
- `Braille`: dots, two by four a cell, a cell's dots one color.
- `Light`: a layer of light on a `Pixels`' grid with no upper bound. Light adds
  up, `Decay` fades it, `Blur` spreads it, and a draw maps it onto what is
  beneath: a hot core burns to white while its edge keeps its color.

```go
var px canvas.Pixels
var dots canvas.Braille
var light canvas.Light

in := root.Pane(tui.PaneOpts{Title: "plot", Theme: th}) // any region
px.Fit(in.W, in.H)                        // keeps its pixels unless the size changed
px.Set(x, y, c)                           // y counts half cells: 0 .. 2*in.H-1
px.Draw(in)                               // from the region's corner, clipped to it

dots.Fit(in.W, in.H)
dots.Clear()
dots.Line(0, 0, dots.W-1, dots.H-1, c)    // in dots: 2*in.W by 4*in.H
dots.Draw(in)                             // over what the region shows

light.Fit(in.W, in.H)
light.Decay(0.2)                          // each frame, so a flash leaves a trail
light.Glow(x, y, 8, color.PaleGold, 1.5)  // also Add, Line, Blur
light.Draw(in, &px)                       // as half blocks over a scene, nil for black
light.Shine(in)                           // or onto the cells drawn already
```

`Pixels.Draw` and `Light.Draw` write whole cells. `Braille.Draw` writes the
cells that hold a dot, which keep their background, and `Light.Shine` keeps
each cell's rune: text drawn first shows through the one and glows under the
other. `Shine` lights RGB colors and leaves a palette index or the terminal's
own color as it is.

`Pixels` has `Set`, `Get`, `Add`, `Mix`, `Clear` and `Fade`, and its `P` is open
for a loop over every pixel. No draw allocates once a canvas is sized, and a
point outside a canvas is dropped.

Colors are 24-bit: a terminal of fewer shows the nearest it has, and one
without color shows a half-block canvas as a block. A window's built-in face
has no braille (`doc/todo.md`).

`cmd/example-canvas` shows all three, each in a pane beside a docked panel.
