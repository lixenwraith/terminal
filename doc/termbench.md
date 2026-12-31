# termbench

How `termbench encode` keeps its rows comparable, what they do not say, where
the other libraries' time goes, how the C, C++ and Rust rows run, and what it
measured.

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
  for its own garbage in its time: the allocation count is no score of its own.
- `tcell` Puts the cells that changed, as a game that tracks its changes would;
  `tcell-full` Puts every cell and leaves the diff to tcell. Either draws a run
  of text in one style as a string (`PutStrStyled`), as text is drawn with tcell.
- Rows a renderer can tell apart: a row of `text` comes again only 91 rows on.
  Bubble Tea's renderer and the module find a scroll by matching rows, and
  scroll the terminal instead of redrawing it.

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

- The scenes every library draws hold one-column runes: wide runes, which the
  module draws under `AttrWide`, and grapheme clusters, which tcell and Bubble Tea
  carry the handling for, are not compared. `colors`, `links`, `marks` and `joined`
  are the module's alone, pages of letters each set against itself without what it is
  named for (`-bare`): what the module's own cost, never how it compares.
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

## C, C++ and Rust

`native/` holds the setups for notcurses v3.0.18, ncurses (the system's),
termbox2 v2.7.0, FTXUI v7.0.3, ratatui v0.30.2 and crossterm v0.29.0. Linux
only, for the libc symbols the harness takes over:

```
native/build.sh /tmp/nb                fetches, builds, writes bench-* into /tmp/nb
go run . check -native /tmp/nb         each library's screen against each scene's
go run . encode -native /tmp/nb -libs terminal,tcell,tcell-full,ncurses,ncurses-full
```

- `harness.h` is encode's loop in C: the frames termbench writes, interned to
  the scene's distinct cells and built in the library's form before timing, 60
  frames of warm-up, `write` and `malloc` counted in the process. The Rust
  binary runs the same loop with a counting allocator.
- A row without `-full` hands over the cells that changed, as `tcell` does; a
  `-full` row hands over every cell and leaves the diff to the library, as the
  module and `tcell-full` are used. ratatui has no diffed row: `draw` gives it a
  cleared buffer each frame, so it is always handed the whole frame, as Bubble
  Tea is.
- In 256 mode ncurses, termbox2, ratatui and crossterm take palette indexes, so
  their frames are reduced before timing as the module reduces them; notcurses
  and FTXUI reduce RGB themselves.
- `check` replays each library's bytes, frame by frame, into the emulator: runes
  always, colors and bold in truecolor and where 256 frames come reduced. All
  draw every scene's screen but notcurses, which leaves a stale background on
  0.3 % of `pal256` cells in truecolor.
- Tuned to each library's best use: ncurses gets its color pairs set up once and
  runs of cells by `mvadd_wchnstr`, crossterm prints runs of one style as one
  string and sets both colors in one SGR, C builds at `-O3` and Rust with fat
  LTO. ncurses still spends 40 % of `sparse` in terminfo's `tiparm`, formatting
  each color through its capability string.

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

v0.13.1 against v0.13.0, one VM of that kind, the two binaries in turn five
times, pinned, medians of `-runs 7`. In 256 colors an RGB color goes to the
palette entry it is drawn as before it is compared with the last one, so two
colors drawn alike send no second SGR. A frame in microseconds, and its bytes:

```
                  before  after   before   after
plasma 120x40        163    128   94,753  26,318
plasma 240x66        543    429  317,000  89,130
sparse 120x40         52     57   13,843  11,385
sparse 240x66        187    204   45,962  37,672
```

`sparse` pays the reduction for each changed cell and saves fewer bytes: 10 %
slower for 18 % fewer bytes. No other row moved, truecolor's included.

v0.13.1 also adds the C, C++ and Rust rows. `termbench/REPORT.md` has every
row as read again at v0.13.2, on an idle VM, three times a row: times, bytes,
which way of handing frames over suits which scene, and what each library asks
of the terminal emulator.

v0.19.0 against v0.18.2, one VM of that kind, the two binaries in turn six
times, pinned, medians of `-runs 7`; benchstat's n=6. A blank cell takes its
background alone. The game's rows are `-capture` dumps of vif with two bots
playing (`vif -nw -bot 2`), 1,800 frames, 59 to 60 of every 60 changing. A frame
in microseconds, and its bytes; a time benchstat found no change in is `~`:

```
                         before  after   before   after
plasma 400x120 tc          1372   1313  1,645,000 1,560,000
plasma 240x66 tc            423      ~    539,700   511,800
plasma 240x66 256           323      ~     89,130    85,660
sparse 240x66 tc            146    137     64,580    63,450
fighter 240x66 tc            38      ~      6,659     6,155
cave 240x66 tc               52      ~     19,330    14,790
cave 400x120 tc             129      ~     41,160    31,920
cave 240x66 256              51     45      8,139     4,338
```

`text`, `pal256` and `idle` did not move in time; `text` and `idle` send no
blank in another foreground, so neither in bytes.

Those 256-color rows map by Redmean. v0.19.0 then maps to the entry nearest in
CIELAB (color v0.2.0), which keeps colors Redmean made gray, so a frame changes
color more often: at 240x66 in 256 colors plasma sends 85,656 → 94,648 bytes,
`pal256` 63,514 → 73,232 and `sparse` 37,012 → 37,561; `text` is the same, and
no time moved. The game's frames come in palette indexes vif chose itself.

v0.21.0 against v0.20.0, one VM of that kind, three builds in turn eight times,
pinned, medians of `-runs 7`; benchstat's n=8: v0.20.0, v0.21.0 as termbench runs
it, REP off since its backend answers no probe, and v0.21.0 built with REP on
(render-eval's `repon.sh`), as on a terminal that answers the probe. The game's
rows are the bot captures above. A frame in microseconds, and its bytes with REP
on; `~` is no change benchstat found:

```
                     v0.20.0  REP off  REP on    v0.20.0     REP on
plasma 400x120 tc       1321       ~       ~   1,560,269          ~
plasma 240x66 tc         407       ~       ~     511,764          ~
plasma 240x66 256        309     312     315      94,648          ~
sparse 240x66 tc         137     141     142      63,447     63,444
pal256 240x66 256        227       ~     234      73,232     72,672
text 240x66 tc            55       ~       ~      16,134          ~
fighter 240x66 tc         38       ~       ~       6,649      6,589
cave 240x66 tc            69       ~      70      36,703     36,687
cave 400x120 tc           93       ~       ~      22,284     22,018
cave 240x66 256           45       ~      46       4,650      4,591
```

Two more runs of the REP-off build found no change on any of these rows; sparse
moved 1.4 to 3.4 % between runs, as identical builds move here. With REP on, a
row that holds no run pays the search, a compare every 16 cells. On the bot
captures of all four scenarios at the three sizes, every frame checked against
an emulator, REP sends 0 to 4.4 % fewer bytes at 80x24 and 240x66 and up to
19.7 % at 400x120 (armada in truecolor); a flash of the whole field's background
(render-eval's `fullbg`) 19,895 → 6,077 bytes. A compare of each cell with the
one before it, inside the loop, found every run (that flash 5,058 bytes) for text
+15 to 20 % and plasma in 256 colors +7 to 12 %.

v0.22.0 against v0.21.0, one VM of that kind, the two builds in turn fifteen times
(400x120 ten), pinned, medians of `-runs 7`; benchstat's n=15. An attribute
change sends what changed where shorter than a reset, the cursor moves by the
shortest of a position, a forward and a carriage return with a line feed, and
rows a frame moved scroll in a margin. A frame in microseconds, and its bytes;
`~` is no change benchstat found:

```
                     v0.21.0  v0.22.0     v0.21.0     v0.22.0
text 120x40 tc          20.2     10.0       5,035         463
text 240x66 tc          74.1     24.9      16,134         792
text 400x120 tc        216.4    107.2      48,527       1,380
sparse 240x66 tc       169.8        ~      63,447      62,979
plasma 240x66 tc       504.7        ~     511,764     511,449
plasma 400x120 tc      1,602        ~   1,560,269   1,559,664
pal256 240x66 256      271.1    265.4      73,232      73,038
```

`idle` read no change over forty rounds. A row with no change in time moved by
up to 2 % from run to run, so `flush` was also counted in instructions under
callgrind, which load does not move: plasma 1.85 % fewer in truecolor and 0.46 %
in 256 colors, the bot captures 0.94 % fewer to 0.39 % more. Over render-eval's
workloads, every frame checked against an emulator: a log scrolling a line a
frame at 240x66 14,149 → 331 bytes, text restyled word by word 111,552 → 78,012,
bold sprites 5,410 → 4,511; the bot captures of all four scenarios at the three
sizes 0.15 to 3.4 % fewer bytes, none scrolling.

v0.26.0 against v0.25.0, one VM of that kind, six builds in turn sixteen times,
pinned, medians of `-runs 7`; benchstat's n=16: v0.25.0, a second copy of it as
a control, and v0.26.0, each plain and with `GOEXPERIMENT=simd`. A cell takes a
wide rune and its spacer, strikethrough and an underline's shape; no scene holds
them, so this is what the rest pays. A frame in microseconds; no row's bytes
moved, and a row not here found no change in either build:

```
                     plain              simd
                     v0.25.0  v0.26.0   v0.25.0  v0.26.0
plasma 120x40 tc       123.0    120.5     121.1    118.8
plasma 240x66 tc       437.3    423.2         ~        ~
sparse 120x40 tc       39.45    38.50         ~        ~
pal256 120x40 256          ~        ~     60.35    61.10
```

The control read plasma 240x66 truecolor 2.2 % faster and `text` 12 % faster in
the plain build, as loud a run as that is. pal256 with simd ran 0.2 % more
instructions in `flush`, and `render-eval/encvar.sh` read the encoder alone 2 to
4 % faster on it, plasma in truecolor too, no row slower in either build. Counted
by `irbench.sh` at 240x66, `flush` runs 0.47 % fewer instructions on plasma in
truecolor, 0.45 % fewer in 256 colors, 0.06 % more on `text`, 0.2 % more on
pal256, and on render-eval's workloads 0.6 % fewer on sparse sprites and 2.8 %
fewer on text restyled word by word.

v0.30.0 against v0.29.0, one VM of that kind, three builds in turn twelve times,
pinned, medians of `-runs 7`; benchstat's n=12: v0.29.0, a second copy of it as a
control, and v0.30.0, whose Terminal keeps the cursor each frame ends at. No row's
bytes moved, no frame allocated, and nineteen of the twenty rows found no change in
either. Plasma at 120x40 in 256 colors read 1.9 % slower, and over thirty rounds of
its own no change: 114.8 µs, 115.7 and the control's 116.4. Counted by `irbench.sh`
at 240x66, `flush` runs 0.1 % fewer instructions on sparse sprites and as many, to
0.1 %, on plasma in both modes, `text` and pal256.

v0.33.1 against v0.33.0, one slower VM of that kind, three builds in turn twenty
times, pinned, medians of `-runs 7`: v0.33.0, a second copy of it as a control,
and v0.33.1, which stores an SGR of colors into room kept for it, with no bounds
check a byte. That VM ran every build at two speeds, half again apart, minutes at
a time, so a row is the least of its twenty medians, which the control met within
4 %. No row's bytes moved and no frame allocated. A frame in microseconds:

```
                     v0.33.0  control  v0.33.1
plasma 120x40 tc       168.7    169.7    136.0
plasma 240x66 tc       575.0    566.0    473.7
plasma 120x40 256      130.2    131.7    120.2
plasma 240x66 256      428.3    418.0    400.4
pal256 120x40 256       85.9     85.7     80.7
pal256 240x66 256      300.2    292.1    282.4
sparse 120x40 tc        52.2     51.1     46.1
sparse 240x66 tc       178.6    182.8    169.1
sparse 240x66 256      188.6    189.2    182.9
```

`idle` and `text` read no change over thirty rounds of their own. Over sixteen
rounds `render-eval/encvar.sh` read the encoder alone 17 % faster on plasma in
truecolor and 5 to 8 % on its 256-color rows, by benchstat on that VM's medians,
and `text` and a flash the same. Counted by `irbench.sh` at 240x66, `flush` runs
20.6 % fewer instructions on plasma in truecolor, 4.4 % fewer in 256 colors, 6.8 %
fewer on pal256, 2.3 % and 1.3 % fewer on sparse sprites, 3.8 % and 0.9 % fewer on
text restyled word by word, and as many on `text`, a flash, a scrolling log and a
frame that changed nothing.

v0.35.0 against v0.34.0, one VM of that kind, three builds in turn twelve times,
pinned, medians of `-runs 7`; benchstat's n=12: v0.34.0, a second copy of it as a
control, and v0.35.0, whose cell takes a cluster by its number and whose frame may
bring a plane of links and underlines' colors. No row's bytes moved, no frame
allocated and no row's time changed, on a VM loud enough to move one of the control's
by half; nor did vif's frames of two scenes with bots playing, over eight rounds, or
the encoder alone (`render-eval/encvar.sh`). Counted by `irbench.sh` at 240x66,
`flush` runs 0.2 to 0.4 % fewer instructions on plasma, pal256 and quadrant blocks, as
many, to 0.2 %, on `text`, a scrolling log, a flash, restyled words, sprites and vif's
frames, and 0.35 % more, five a row, on a frame that changed nothing.

v0.51.0 against v0.50.1, one VM of that kind, three builds in turn eighteen times,
pinned, medians of `-runs 3` at 240x66: v0.50.1, a second copy of it as a control, and
v0.51.0, whose 16 colors go by a path of their own. Without them `reduced` is a load
from a table that Go inlines, where it was two calls a cell. Plasma in 256 colors took
363.6 µs a frame and takes 327.6, the control 362.9; the other seven rows found no
change that five layouts of the linker's (`-randlayout`) did not turn about, and no
row's bytes moved. `flush` runs 12.3 % fewer instructions on that plasma, 11.9 % by
`reduced` alone, 0.9 % fewer on truecolor's, 0.4 and 0.5 % fewer on pal256, as many on
`text` and 0.1 % more, three a changed row, on sparse.

The page scenes, each against itself without what it is named for, the least of ten
medians of `-runs 3` at 240x66: microseconds a frame, its bytes, and what a cell that
holds it costs, 150 of them in `links` and 1,584 in the rest:

```
               without          with             a cell
               µs      bytes    µs      bytes    ns   bytes
colors tc       83.8   23,553   116.8   34,492   21     6.9
colors 256      84.8   21,396   118.7   28,031   21     4.2
links tc        69.1   16,040    71.9   16,295   19     1.7
marks tc        69.5   16,040   110.5   29,584   26     8.6
joined tc      391.6   17,618   296.2   32,428   -60    9.3
```

An emoji joined of several goes faster than the one it starts with, whose width is
looked up in the tables wherever it is drawn, some 400 ns a pair: a cluster's cell says
its own.
