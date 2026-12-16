# Term Bench report

How the terminal module compares with eight other terminal libraries: how long
a frame takes to draw, how many bytes it sends, and what each library needs
from the terminal emulator it draws on.

## Summary

In truecolor, the module is the fastest of the nine wherever cells change.
crossterm is faster on a still screen and, by 8 %, on two scenes in 256
colors. The yardstick is the time a library takes to turn one frame of cells
into the bytes it sends, with those bytes discarded: what a terminal emulator
then takes to draw them is not timed.

The fastest library on each scene, then the next one and its time as a
multiple of the fastest's:

```
         truecolor                        256 colors
idle     crossterm  terminal at 4.9       crossterm  terminal at 5.1
sparse   terminal   crossterm at 2.2      crossterm  terminal at 1.1
plasma   terminal   FTXUI at 2.5          crossterm  terminal at 1.1
text     terminal   crossterm at 1.2      terminal   crossterm at 1.2
pal256   terminal   crossterm at 1.4      terminal   crossterm at 1.5
```

- Where cells change in truecolor, the others take from 1.2 times the module's
  time (crossterm, scrolling text) to 30 times (tcell, the same scene).
- crossterm is the one close rival. In 256 colors it leads on `sparse` and
  `plasma`, where its frames arrive already reduced to the palette and the
  module reduces them itself.
- On a still screen, crossterm takes a fifth of the module's time and ncurses
  the same time as the module: both are told which cells changed, where the
  module compares the whole frame to find them, in 5 to 13 microseconds.
- Bubble Tea and the module send the fewest bytes, within 1 % of each other.
- Only the module and tcell wrap every frame so that a terminal emulator never
  shows half of one.
- Allocations are not scored. "Zero allocation" says the module allocates its
  buffers once and reuses them; what allocating costs the others is already in
  their time ([Time a frame](#time-a-frame) has the note).

## What was run

The libraries:

```
terminal    v0.13.2   Go     the module
tcell       v3.6.0    Go
Bubble Tea  v2.3.0    Go
notcurses   v3.0.18   C
ncurses     6.4       C
termbox2    v2.7.0    C
FTXUI       v7.0.3    C++
ratatui     v0.30.2   Rust
crossterm   v0.29.0   Rust
```

The scenes, each a loop of 120 frames over a status bar whose counter ticks:

- `idle`: a still screen. Only the counter changes.
- `sparse`: dots moving over a still map, each with a fading trail. 19 % of
  the cells change every frame.
- `plasma`: a moving field of color. Nearly every cell changes every frame.
- `text`: a screen of text scrolling up one line a frame. Every letter
  changes, the colors do not.
- `pal256`: `plasma` drawn in the 256-color palette. 44 % of the cells change.

Each scene ran at two screen sizes, 120x40 and 240x66, in truecolor and in 256
colors.

How to read the figures:

- `terminal` in a table is the module. In the text it is "the module", and
  "the terminal" or "terminal emulator" is the program a library draws in:
  xterm, Alacritty, tmux.
- A time is a multiple of the module's time on the same scene, size and color
  mode: 2 is twice as long, 0.5 half as long. `*` marks the fastest in a
  column.
- A table gives the average of the two screen sizes. They agree closely; a
  note says where they do not.
- An app can hand a library only the cells that changed, or the whole frame
  for the library to compare
  ([Changes or whole frames](#changes-or-whole-frames)). Each library is shown
  the way that is faster for it. The module, ratatui and Bubble Tea take whole
  frames only.

How it was run:

- go1.27.4 linux/amd64 on an idle 4-vCPU cloud VM, pinned to one core
  (`taskset -c 1`), GOMAXPROCS=1, 600 frames x 7 runs, the median run.
- `native/build.sh DIR`, then `go run . encode -native DIR -libs
  terminal,tcell,tcell-full,notcurses,...`, both rows of every library.
- Each row was read three times and the middle reading kept: even idle, a
  shared VM slows a few rows of a pass by around half.
- Bubble Tea draws on its own 120 Hz clock and cannot run back to back, so it
  is set against the module on that clock (`terminal-paced`), read once.
- `go run . check` replays each C, C++ and Rust library's output into a
  terminal emulator. All draw every scene as it is, but notcurses, which leaves
  a stale background on 0.3 % of `pal256` cells in truecolor.

## Time a frame

What the module takes, in microseconds. At 60 frames a second, a frame has
16,667:

```
                    idle  sparse  plasma  text  pal256
120x40 truecolor     5.2      39     126    17      61
120x40 256 colors    5.3      46      96    17      60
240x66 truecolor      13     142     430    56     212
240x66 256 colors     10     161     326    55     208
```

Every library's time as a multiple of the module's, `*` the fastest in a
column:

```
truecolor     idle  sparse  plasma  text  pal256
terminal         1       1*      1*    1*      1*
crossterm      0.2*    2.2     4.1   1.2     1.4
termbox2       7.9     3.2     3.6   2.7     3.5
FTXUI           18     3.7     2.5   4.8       3
ratatui         25     5.8     5.1   9.3       4
notcurses       20     4.8       3    16      15
Bubble Tea     3.5      13      15   7.1      14
tcell           12     9.9      13    30      11
ncurses          1      22      24   3.6      16

256 colors    idle  sparse  plasma  text  pal256
terminal         1       1       1     1*      1*
crossterm      0.2*    0.9*    0.9*  1.2     1.5
termbox2       8.9     1.7     1.9   2.8       3
FTXUI           20     2.8     2.8     5     3.2
ratatui         27     3.3     2.6   9.3     4.2
notcurses       23     7.5      17    16      16
Bubble Tea     3.9      15      19   7.7      20
tcell           13     8.6      17    32      11
ncurses          1     8.5     7.5   3.7      12
```

- In truecolor, the module leads wherever cells change. It reuses its buffers,
  compares cells eight bytes at a time, redraws a gap of up to three unchanged
  cells rather than moving the cursor over it, and sends a color code only
  when the color changes.
- crossterm wins `idle` because the app tells it which cells changed: it draws
  the counter and looks at nothing else. The module is handed the whole frame
  and compares all of it. The work is still done: the app does it.
- crossterm is 8 % faster than the module on 256-color `sparse` and `plasma`.
  Its frames were reduced to the palette before the clock started, where the
  module is handed RGB and reduces it inside the frame. Handed the same palette
  cells (`pal256`), crossterm takes 1.5 times as long as the module.
- ncurses matches the module on `idle` only on average: it is faster at 240x66
  (0.7) and slower at 120x40 (1.3), since its time on a still screen does not
  grow with the screen and the module's compare does. In truecolor, it formats
  every color through a terminfo capability string (`tiparm`), 40 % of its
  `sparse` time, which 256 colors spare it.
- notcurses goes the other way on `plasma`, 3 in truecolor and 17 in 256
  colors, where it is handed RGB, reduces it itself and sends four times the
  module's bytes.
- FTXUI redraws every cell every frame and compares nothing. That is cheap
  when every cell changes (`plasma`, 2.5) and wasteful when none does (`idle`,
  18).
- Two columns lean on the larger screen. On `idle`, a library that visits
  every cell falls further behind there: FTXUI takes 15 times the module's
  time at 120x40 and 23 at 240x66. Bubble Tea does on every scene: on
  `sparse`, 10 times at 120x40 and 18 at 240x66.

Allocations are counted and are not a score:

- "Zero allocation" says where the memory comes from, not how fast a frame
  is: the module allocates its buffers once, at start and on a resize, and
  reuses them every frame. ncurses, termbox2 and FTXUI do the same.
- What allocating costs a library is already in its time above, the Go
  collector's work included. crossterm and ratatui allocate up to 390 times a
  frame, notcurses once for every cell it draws, tcell 27,000 times and Bubble
  Tea 57,000 times on `plasma` at 120x40.
- Where it counts beyond these times is a Go program with a large heap of its
  own, which this benchmark does not have: garbage made every frame brings
  collections more often, and each one scans the program's memory too.

## Changes or whole frames

An app can draw with a library in two ways:

- Changes: the app keeps track of what changed and hands over only those
  cells.
- Whole frame: the app hands over every cell and the library finds what
  changed. The module always works this way.

How many times longer a library takes when it is handed whole frames, averaged
over both sizes and color modes. 1 means it makes no difference:

```
                  idle  sparse  pal256  text  plasma
cells changing     0 %    19 %    44 %  93 %    97 %
crossterm           28     1.6       1   0.7       1
ncurses             11       1       1     1       1
tcell              4.2     1.3     1.1     1       1
notcurses          2.2     1.3       1     1       1
FTXUI              1.5     1.1       1     1       1
termbox2           1.2       1       1     1       1
```

- The fewer cells change, the more it helps to hand over only the changes: the
  library skips the search for them. Once most cells change, both ways take
  the same time.
- How much it helps depends on whether the library keeps its own copy of the
  screen. crossterm keeps none, so a whole frame makes it redraw every cell.
  termbox2 and FTXUI compare against their own copy either way and gain
  little.
- ncurses' 11 is 6 at 120x40 and 15 at 240x66: its whole-frame time grows with
  the screen, its changes-only time does not.
- crossterm draws `text` 30 % faster from whole frames: a list of changes that
  skips a cell makes it move the cursor over the gap.
- The module takes whole frames only and still beats every other library's
  changes-only row, but the three named above: crossterm's on `idle` and in
  256 colors, and ncurses' on `idle` at 240x66.

## Bytes a frame

What each library sends for one frame at 120x40; `k` is thousands. The 240x66
screen has 3.3 times the cells and takes about 3.3 times the bytes, so it is
not shown.

```
truecolor     idle  sparse  plasma  text  pal256
terminal        85   19.4k    161k    5k   19.3k
crossterm       50   20.9k    161k  5.2k   26.5k
termbox2        12   36.9k    190k    6k   45.3k
FTXUI         9.3k   51.7k    174k  6.8k   36.9k
ratatui         71     32k    164k    6k   26.8k
notcurses       15   20.1k    170k  5.6k   53.7k
Bubble Tea      45   22.7k    162k   285   20.6k
tcell           95   34.3k    177k  6.1k   31.2k
ncurses         67   39.9k    182k   301   46.2k

256 colors    idle  sparse  plasma  text  pal256
terminal        70   11.4k   26.3k    5k   19.3k
crossterm       35    9.1k   26.5k  5.2k   26.5k
termbox2        12     14k     32k    6k     32k
FTXUI         8.8k   36.9k    103k  6.2k   36.9k
ratatui         56   11.8k   26.8k    6k   26.8k
notcurses       15   14.1k    106k  5.6k   53.7k
Bubble Tea      30   12.5k   26.4k   253   20.6k
tcell           82   25.1k    118k    6k   31.2k
ncurses         50   14.5k   29.7k   269   29.7k
```

- Every frame of the module carries about 40 bytes no other library here
  sends: the marks of a synchronized update around the frame, and the cursor
  hidden and sent to the top left. That is half of its 85 bytes on `idle`,
  where termbox2 sends 12 and notcurses 15.
- In 256 colors, the module sends a color code only when the palette entry
  changes, which takes `plasma` from 161k to 26k. tcell, notcurses and FTXUI,
  handed the same RGB, send about four times that.
- crossterm sends fewer bytes than the module on 256-color `sparse`, likely
  because it moves the cursor over a short gap of unchanged cells where the
  module redraws the gap.
- FTXUI rewrites the whole screen every frame: 9k bytes even on `idle`.
- ncurses and Bubble Tea send 300 bytes on `text` where the others send 5k to
  7k: they scroll the terminal, as the next section says.
- Over all five scenes, Bubble Tea and the module send the fewest bytes, within
  1 % of each other; FTXUI sends the most, 1.7 times the module's.

## Scrolling

ncurses and Bubble Tea send about 300 bytes for a `text` frame at 120x40,
where the module sends 5,000. They notice that the rows moved up, tell the
terminal emulator to scroll, and draw only the new line. The module has no
such search: it redraws the rows.

The search runs on every frame, scrolling or not:

- Bubble Tea hashes every row of every frame to look for a scroll. That is
  47 % of its `idle` time in a CPU profile, and no option turns it off.
- ncurses was timed with its scroll capabilities taken out of the terminfo
  entry (`csr`, `ind`, `ri`, `il`, `dl`), at 120x40 truecolor, three readings
  of `-runs 15` in turn. A frame in microseconds:

```
          with scroll   without
idle              7.1       6.8
sparse            902       886
text               68       124    (bytes: 301 with, 5,052 without)
```

The search costs ncurses under 5 % where nothing scrolls, and nearly halves
its `text` frame. Even scrolling, ncurses takes 3.6 times the module's time on
`text` and Bubble Tea 7 times. What scrolling saves is bytes, which counts over
ssh or a slow link: 5 KB a frame at 60 frames a second is 300 KB/s.

## What each library asks of the terminal emulator

The terminal here is the program the libraries draw in, not the module:

- A synchronized update (mode 2026) around a frame keeps a terminal emulator
  that has the mode from showing half of it. The module and tcell always send
  one. Bubble Tea does once the emulator answers its query, which over ssh it
  sends only to a few emulators it knows. The C, C++ and Rust libraries, as
  used here, never do.
- Bytes are what costs over ssh, and inside tmux, which reads every byte into
  its own screen before it draws the real one.
- ncurses draws truecolor only under a direct-color terminfo entry
  (`xterm-direct`, `tmux-direct`), which few setups name, and writes its colors
  in the colon form (`38:2::r:g:b`), which some emulators do not read. Under
  `xterm-256color` or `tmux-256color`, it draws 256 colors.
- FTXUI finds the top of its screen by moving the cursor up from the bottom, so
  a line that wraps or a window that shrinks shifts the frame. Its
  whole-screen writes are the most work for tmux.
- termbox2 resets the style before every cell. Every emulator reads that; it
  costs bytes.
