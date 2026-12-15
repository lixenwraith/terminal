# termbench

How `termbench encode` keeps its rows comparable, what they do not say, where
the other libraries' time goes, and what it measured.

## What every row is given

- The same frames: each library's bytes, replayed into a terminal emulator, give
  the scene's cells exactly in truecolor. In 256 mode every library is handed RGB
  cells and reduces them its own way; `pal256` is the scene whose cells name
  palette colors.
- Its frames in its own form, built before timing: `[]Cell` for the module, the
  arguments of `Put` for tcell, a view string for Bubble Tea. No row pays to
  build or convert a frame.
- A writer that counts and drops, 60 frames of warm-up and a collection before
  each run. Allocations and collector time are the process's, so a library pays
  for its own garbage.
- `tcell` Puts the cells that changed, as a game that tracks its changes would;
  `tcell-full` Puts every cell and leaves the diff to tcell. Either draws a run
  of text in one style as a string (`PutStrStyled`), as text is drawn with tcell.
- Rows a renderer can tell apart: a row of `text` comes again only 91 rows on.
  Bubble Tea's renderer finds a scroll by matching rows, and scrolls the
  terminal instead of redrawing it.

## Two clocks

- `terminal`, `tcell` and `tcell-full` run back to back, timed by the wall clock.
- Bubble Tea's renderer draws on its own ticker, 120 frames a second at most, so
  it cannot run back to back: its time is the CPU the process used, and every
  frame wakes cold. A `-paced` row puts a library on that ticker and that
  accounting, and `x term` of a paced row is against `terminal-paced`. Against a
  back to back row Bubble Tea reads up to twenty times further off.
- A tick costs CPU with nothing drawn, which the header prints. Every paced row
  holds it, so where it is large, as on a virtual machine, `x term` reads low:
  take it off both rows for the libraries' own work.

## What it does not say

- Scenes hold one-column runes, all the module draws: wide runes and grapheme
  clusters, which tcell and Bubble Tea carry the handling for, are not measured.
- A back to back row of the module lasts tens of milliseconds a run, and a busy
  machine moves it by half: `-libs terminal -runs 15` gives a steadier reference.
- `live` times the frame call, which ends where a library hands the frame to a
  goroutine of its own: compare its process CPU a frame. It draws from `[]Cell`
  with its figures laid over each frame, so tcell's and Bubble Tea's ports
  convert every frame inside the loop, which `encode` leaves out.

## Where the other libraries' time goes

CPU profiles at 120x40 truecolor, tcell v3.6.0 and Bubble Tea v2.3.0, the newest
of each, as shares of the process's samples:

- tcell: 79 to 88 % in its `drawCell`. It resets and formats an SGR at each
  change of style and allocates 4 to 6 times a cell it writes; on `idle` it is
  called for every cell to find the few that changed. What the benchmark adds
  around `Put` and `Show` is under 8 %.
- Bubble Tea: 88 to 95 % in its renderer. It parses the view back into cells (18
  to 34 %), diffs styles as strings (45 % of `plasma`) and hashes every row
  every frame to look for a scroll (47 % of `idle`). The benchmark's side is
  under 5 %.
- Neither has an option that turns one of these off, and Bubble Tea takes a view
  as a string alone. With the collector off tcell runs 9 to 15 % faster and
  Bubble Tea 1 to 2 %; `-procs 4` gains neither anything.

## Measured

v0.12.3 against v0.12.2's harness, which ran tcell v2.13.10, converted the
rivals' frames inside the timing and set Bubble Tea's CPU against the module's
back to back wall time. go1.27.5 linux/amd64 on a 4-vCPU cloud VM, pinned
(`taskset -c 3`), `-runs 5 -frames 300`, 120x40 truecolor; the module's back to
back rows from `-runs 15`. Time a frame over the module's; a tick cost 77 us.

```
         tcell           Bubble Tea
         before  after   before  after  less the tick
idle       22.4   15.5     78.7    2.5            7.3
sparse     16.3   10.8     37.1    9.7           16.7
plasma     21.8   13.7     30.7   15.2           19.8
text       48.2   39.6     44.3    7.7           18.1
pal256     21.9   11.0     31.3   12.3           19.3
```

A frame in microseconds, before and after: tcell 103 to 70, 866 to 565, 3911 to
2370, 1147 to 950, 1710 to 869; Bubble Tea 362 to 247, 1970 to 1689, 5496 to
4791, 1054 to 974, 2446 to 2463. The module allocates nothing a frame; on plasma
tcell allocates 27,000 times and Bubble Tea 57,000.

v0.12.4 against v0.12.3, both on one VM of that kind, a third faster than the
one above, pinned, medians of two passes of `-runs 7` (Bubble Tea `-runs 5
-frames 300`). `text` no longer repeats a row on a screen, which lets Bubble Tea
scroll the terminal, and tcell draws text as strings. A `text` frame in
microseconds, and the bytes Bubble Tea writes:

```
                   tcell          Bubble Tea     its bytes
                   before  after  before  after  before  after
120x40 truecolor      706    543     667    444    6216    283
120x40 256            708    571    1413    454    5694    251
240x66 truecolor     2409   1958    1909   1484   18146    416
240x66 256           2398   1983    4510   1644   17286    385
```

The module writes 5,035 bytes on that frame at 120x40: it redraws what Bubble
Tea scrolls. Over `terminal-paced` Bubble Tea's `text` reads 4.6 to 4.8, from
7.0 to 8.0. tcell's `idle` frame went from 54 to 48 us; no other row moved.
