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

`BenchmarkPresent` through the server's copy on Xvfb, the test binaries of v0.28.0
and v0.29.0 in turn nine times, a second copy of v0.28.0 as the control:
milliseconds a frame, by the share of its cells a frame changed, or for one whose
rows moved up by one. The 0 % is of 3000 frames a run, not 60.

```
                     v0.28.0                         v0.29.0
                     0%     14%    100%   scrolled   0%     14%    100%   scrolled
1920x1080 12x24      0.006  2.1    4.9    5.6        0.005  2.0    3.2    1.6
3840x2160 12x24      0.025  10.0   23.8   22.5       0.025  9.9    14.3   6.1
3840x2160 24x48      0.007  8.9    18.7   17.7       0.006  7.9    14.0   6.7
1908x1080 18x36      0.0025 2.1    4.1    4.1        0.0025 2.2    3.4    1.6
3834x2160 18x36      0.011  10.8   20.2   20.4       0.011  8.6    14.8   6.3
```

- The control moved by 11 % at most, and by 22 in 3834x2160's 14 %: a frame with a
  change in every row is copied as before, and gains by the raster alone.
- GL, llvmpipe on two threads, took 8 to 10 ms at 1920x1080 and 31 to 44 at
  3840x2160 for any frame that changed a cell, before and after: its cost is its
  draw.
- Two rows far apart, a line typed near the top and a clock at the foot, were
  copied with all between them: 1.9 ms at 1920x1080 and 0.10 since, 7.8 and 0.26
  at 3840x2160.
- alterm in a 1920x1080 window, a line of a log every 16 ms, three runs of 10 s:
  its window took 19 % of a core and the X server 15, 11 and 6 since.
- On Windows, under Wine 9.0 at 1920x1080 with a profile running, three runs: a
  frame that changed nothing took 0.91 ms and takes 0.20, one that changed every
  cell 4.4 and 2.4, one that scrolled 4.6 and 2.1.

The raster's part, `BenchmarkRasterFlush`, 120x40 cells, pinned, the least of
fifteen runs each in turn: microseconds a frame.

```
                     v0.28.0                         v0.29.0
                     0%     14%    100%   scrolled   0%     14%    100%   scrolled
12x24, the strike's  1.1    294    1986   1990       1.1    172    934    761
18x36                1.1    502    3443   3383       1.1    399    2267   1647
```

- Finding no scroll is 1.2 µs of that, and in 320x90 cells 2.7, or 3.1 where the
  rows differ in their last column alone.
- A cell drawn gains by four pixels stored at a time, and by two colors mixed for
  it, not 65, where it is a whole multiple of the strike.
- v0.30.0 draws the cursor over its cells and not as one of them. Measured so
  against v0.29.0, the least moved by -9 to +5 %, where a second copy of v0.29.0
  moved by -10 to +21. A frame whose cursor alone moved takes 3.0 µs at 12x24 as a
  block, as before, and 2.4 as a line.

Why the server copies where GL draws on the CPU: v0.19.0 through GL against the
release after it through the copy, measured the same way, a second copy of v0.19.0
finding no change.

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
