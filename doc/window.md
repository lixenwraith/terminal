# The window

How the window shows a frame, and what that was measured to save.

## GL, or the server's copy

- GL shows a frame as a texture, the raster drawn at the strike's cell and
  stretched in the shader. Its renderer is read first, in a context with no
  surface: a GPU's keeps GL. Where it is the CPU's (llvmpipe, softpipe, swrast),
  where EGL or no GL library loads, or where no context starts, the X server
  copies the frame instead. A display whose default visual is not 24- or 32-bit
  TrueColor, a byte a channel, keeps GL's software renderer.
- llvmpipe's cost is its draw: it samples the texture for every pixel of the
  window on the CPU, then hands the server the result whole. The copy draws
  nothing past the raster, at the window's own cell since the server never
  scales, and sends each run of rows a frame drew (`XPutImage`).
- Each frame is waited on (`XSync`), so over `ssh -X` the link holds one, never a
  queue of them.

## Rows that moved

- The raster finds a scroll by comparing the frame with the one before, moves its
  own pixels and draws the rows that came in. The server then moves the window's
  (`XCopyArea`), a request of 28 bytes over `ssh -X` where the rows were sent.
- Pixels another window covers cannot be moved: the server says so
  (`GraphicsExpose`) before `XSync` returns, and the frame is drawn whole before
  the next one could carry the hole along.
- A GL texture is not moved in place, so its moved rows are uploaded as drawn.
- On Windows a frame is an internal paint, with no part of the window named, so
  one that names any is the system's and is drawn whole; `ScrollDC` moves rows and
  names what it left to draw.

## Measured

`BenchmarkPresent` on Xvfb, llvmpipe on two threads, the test binaries of v0.19.0
and of this release in turn nine times, a second copy of v0.19.0 finding no
change: milliseconds a frame, by the share of its cells a frame changed.

```
                     v0.19.0, GL              the server's copy
                     0%     14%    100%       0%      14%    100%
1920x1080 12x24     0.19   14.4    15.5      0.038    3.3     8.5
3840x2160 12x24     0.55   57.2    65.9      0.14    17.8    32.3
3840x2160 24x48     0.49   51.6    50.1      0.11    15.6    26.6
1908x1080 18x36     0.19   17.1    17.1      0.035    3.0     7.9
3834x2160 18x36     0.54   63.2    61.7      0.12    16.0    29.5
```

- GL's time ends at `glFinish`, before the server takes llvmpipe's frame; the
  copy's ends once the server has it, so its gain is the least it is.
- GL's own path did not move in any row.
- vif with two bots in a 1440x960 window under openbox, 20 s, two runs: vif took
  87 % of a core and the X server 22 % by llvmpipe, 20 and 10 % copied. Over
  `ssh -X` on one machine, one run: 89 and 30 against 25 and 13, ssh's own 85 to
  93 % either way, both at 60 frames a second.
- MIT-SHM was measured and not taken. A whole frame put and waited on took 2.1 to
  2.4 ms at 1080p by `XPutImage`, 1.8 to 2.0 by `XShmPutImage` with the raster
  copied into the segment, and 1.0 drawn in it, which `glyph.Raster` cannot do;
  at 4K, 11 to 13, 13 to 15 and 4.4 to 6.1. Over ssh no segment is shared.
