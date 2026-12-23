# fx

A picture made in light and finished into cells: an unbounded buffer a program
casts into a pixel at a time, draws over by depth, and presents as half blocks.
It is what a game's renderer has behind its walls: the lines, flares, smoke and
spheres over them, the glow, the blur, the dither and the tone. A pixel is a
cell's column wide and half its row high.

Light is `color.Light`: red, green and blue in float32 with no upper bound,
toned to a color by `color.Tone` only as the frame is presented.

```go
var p fx.Picture
p.Fit(cols, rows)                 // W = cols, H = 2*rows; buffers kept unless the size changed
p.Focal, p.Fog = focal, 30        // pixels a unit spans at depth one; where drawn light falls to 1/e

p.Rows(cast)                      // cast(y0, y1) sets p.Light, p.Depth, p.Mark for its rows: a band a processor
grade := fx.Usual                 // the customary strengths
grade.Looks = 1<<fx.Glow | 1<<fx.Dither | 1<<fx.Vignette | 1<<fx.Edge
p.Edges(&grade)                   // before anything is drawn over the walls
p.Line(a, b, 0.05, c, fx.Neon)    // points in the eye's axes: X right, Y down, Z ahead
p.Flare(at, 0.4, c)
p.Present(cells, &grade)          // finishes, tone, half blocks
term.Flush(cells, cols, rows)
```

## A frame

- `Fit` sizes the picture to a screen of cells. `Close` ends its workers.
- `Rows` runs the program's cast over the rows in bands, one a processor, on
  workers kept from frame to frame, and returns when all have. A frame begins
  with it. A band's panic is raised on the caller, so a program's own recover
  sees it. A closure made for each call is an allocation: keep one.
- `Edges` dims the far side of each step in depth, so a shape reads.
- What is drawn adds light where no wall stands before it, thinned by `Fog`:
  - `Line` (`Neon` burns white down its middle, `Plain` in its color alone),
    `Flare` (a point with a streak), `Halo` (a ring);
  - `Shade` and `Smog` hang smoke, a ball and a ragged wisp, that keeps back the
    light behind it, what is drawn behind it later too; `Rift` is a line of it;
  - `Bare` draws as if no smoke hung before it;
  - `Orb` sets a lit sphere: its caller shades each pixel by its normal;
  - `Arc` strays a line into kinks, for lightning; `Stray` is its draw.
- `Present` finishes the frame by a `Grade` and writes cells: `Blur` keeps a
  part of the last picture, `Glow` spreads the brightest light, `Fringe` parts
  red and blue toward the corners, `Vignette` dims them, `Dither` keeps dark
  gradients from banding; `Flash` adds light toward the edge, `Dark` takes the
  picture out, `Calm` holds the finishes back, `Held` draws the last frame
  again. A cell of one color is a blank: its background alone is sent.
- `Screen` is where a point shows. `Fade` is e^(-x) by a table, and `Gleam` a
  neon line's profile, for a program that casts its own walls.

Nothing allocates from frame to frame. A point, a size or a focal length that
is no number draws nothing, and no call hangs on one.

## Against tunnel

The drawing and the finishes are tunnel's, expression for expression: tunnel
drawn through this package shows the cells its own renderer does, frame for
frame. One thing differs by design. Smoke hung before a `Bare` still hangs
after it, where tunnel's is lost to anything that dims within: its black
boss's frames come out darker.

## What a frame costs

`Present` at 191 by 49 cells, in microseconds, the least of six runs on a
shared machine's four cores, beside tunnel's own `Present` of the same frame:

```text
                             one core   four cores   tunnel's own
no finish                       345         137          378
blur, dither and vignette       415         145          408
those, glow and fringe         1106         460         1229
```
