# Term Bench report

The terminal module at v0.13.1 against tcell v3.6.0, Bubble Tea v2.3.0,
notcurses v3.0.18, ncurses 6.4, termbox2 v2.7.0, FTXUI v7.0.3, ratatui v0.30.2
and crossterm v0.29.0: the time and bytes a frame costs, which way of handing
frames over suits which scene, and what each library asks of the terminal.

## How it was run

- go1.27.5 linux/amd64 on a 4-vCPU cloud VM, nothing else running, pinned to
  one core (`taskset -c 1`), GOMAXPROCS=1, 600 frames x 7 runs, the median.
- `go run . encode -native DIR -libs terminal,tcell,tcell-full,notcurses,...`
  after `native/build.sh DIR`; every native row passed `go run . check`, but
  notcurses (a stale background on 0.1 % of `pal256` cells in truecolor).
- The VM restarted during the pass: `text` and `pal256` at 240x66 ran on a
  faster host. Rows compare only within one scene, size and mode, where every
  row ran on one host.
- Times are over the module's row of the same scene; Bubble Tea, which draws
  on its own 120 Hz clock, is over `terminal-paced`.
- Diffed: the app hands over the cells that changed. Whole (`-full`): every
  cell, the diff left to the library, as the module is always used. ratatui and
  Bubble Tea take whole frames only. Each library's faster row is shown.

## Time a frame

The module's frame in microseconds:

```
                idle  sparse  plasma   text  pal256
120x40 tc        4.5    51.6   173.3   25.2    77.3
120x40 256       8.2    58.4   133.6   23.6    84.9
240x66 tc       10.4   187.9   556.0   53.1   204.5
240x66 256      11.2   205.6   425.9   53.0   215.8
```

Each library over the module, the range over both sizes and modes:

```
             idle        sparse      plasma      text        pal256
tcell        12 to 22    9 to 11     14 to 18    29 to 31    10 to 12
notcurses    16 to 43    5 to 8      3 to 18     15 to 17    15 to 18
ncurses      1.0 to 2.0  9 to 25     8 to 26     3.5 to 3.8  11 to 18
termbox2     5.6 to 16   1.8 to 3.7  1.8 to 4.0  2.7 to 2.9  2.9 to 3.9
FTXUI        18 to 38    2.9 to 3.9  2.6 to 2.8  5.0 to 5.4  3.0 to 3.3
ratatui      19 to 48    3.5 to 6.5  2.6 to 5.3  8.7 to 10   3.9 to 4.4
crossterm    0.1 to 0.3  1.0 to 2.6  1.0 to 4.6  1.2         1.4 to 1.6
Bubble Tea   2.3 to 5.1  11 to 19    16 to 24    5.7 to 12   12 to 24
```

- The module leads every scene whose cells change. It allocates nothing, diffs
  cells as 64-bit words, draws a gap of up to 3 cells instead of moving over
  it, and sends one SGR at a change of style.
- crossterm leads `idle`: handed the status bar alone, it has no screen to
  compare, where the module, handed the frame, compares all of it. The app pays
  for knowing what changed.
- crossterm handed whole frames ties the module on 256-color `plasma` (0.97 to
  1.01): every cell changes, both send the same bytes, and its frames came
  reduced to the palette before timing, where the module reduces inside it.
- FTXUI is second on `plasma`: it writes every cell with no diff, which costs
  nothing when every cell changes and 18 to 38 times the module on `idle`.
- ncurses spends 40 % of `sparse` in terminfo's `tiparm`, formatting each
  truecolor color through its capability string.
- The module allocates nothing a frame, nor do termbox2, ncurses and FTXUI;
  crossterm and ratatui allocate up to 390 times, notcurses once a cell drawn,
  tcell 27,000 times and Bubble Tea 57,000 times on `plasma` at 120x40.

## Diffed or whole

A library's whole row over its diffed row, over both sizes and modes:

```
             idle        sparse      plasma      text        pal256
tcell        3.8 to 4.4  1.3         1.0         0.9 to 1.0  1.1 to 1.2
notcurses    2.1 to 2.9  1.2 to 1.4  1.0         1.0         1.0 to 1.1
ncurses      7.1 to 18   1.0         1.0         1.0         1.0
termbox2     1.2 to 1.4  1.0         0.9 to 1.0  1.0         1.0
FTXUI        1.1 to 1.5  1.1 to 1.2  1.0         1.0         1.0 to 1.1
crossterm    34 to 37    1.4 to 1.9  0.9 to 1.0  0.7 to 0.8  0.9 to 1.0
```

- Few cells changing (`idle`, `sparse`): handing over only those is faster, up
  to 37 times for a library that keeps no screen of its own (crossterm). One
  that keeps a screen and diffs it (termbox2, FTXUI) gains little.
- Every cell changing (`plasma`): the two tie, so a whole frame costs nothing.
- Text moving along rows (`text`): crossterm is faster whole, since a diff that
  skips a cell moves the cursor over it.
- The module takes whole frames and still leads every diffed row but
  crossterm's on `idle`: its own diff costs less than the others' diff and
  encoding together.

## Bytes a frame

From each library's faster row; `k` is thousands:

```
120x40 tc        idle   sparse   plasma     text   pal256
terminal           85    19.4k   161.3k     5.0k    19.3k
tcell              95    34.3k   176.7k     6.1k    31.2k
notcurses          15    20.1k   169.6k     5.6k    53.7k
ncurses            67    39.9k   181.7k      301    46.2k
termbox2           12    36.9k   189.6k     6.0k    45.3k
FTXUI            9.3k    51.7k   173.5k     6.8k    36.9k
ratatui            71    32.0k   163.8k     6.0k    26.8k
crossterm          50    20.9k   161.3k     5.2k    26.5k
Bubble Tea         45    22.7k   161.7k      285    20.6k

120x40 256       idle   sparse   plasma     text   pal256
terminal           70    11.4k    26.3k     5.0k    19.3k
tcell              82    25.1k   118.0k     6.0k    31.2k
notcurses          15    14.1k   105.8k     5.6k    53.7k
ncurses            50    14.5k    29.7k      269    29.7k
termbox2           12    14.0k    32.0k     6.0k    32.0k
FTXUI            8.8k    36.9k   102.8k     6.2k    36.9k
ratatui            56    11.8k    26.8k     6.0k    26.8k
crossterm          35     9.1k    26.5k     5.2k    26.5k
Bubble Tea         30    12.5k    26.4k      253    20.6k

240x66 tc        idle   sparse   plasma     text   pal256
terminal           85    64.6k   539.7k    16.1k    66.3k
tcell              95   115.0k   591.1k    19.8k   109.8k
notcurses          15    67.4k   567.7k    18.3k   181.0k
ncurses            67   134.3k   608.2k      436   163.3k
termbox2           12   123.6k   634.4k    19.8k   159.6k
FTXUI           27.6k   169.6k   580.0k    19.0k   125.9k
ratatui            71   107.2k   547.8k    19.8k    94.4k
crossterm          50    70.4k   542.7k    16.4k    89.5k
Bubble Tea         45    75.2k   541.5k      418    71.3k

240x66 256       idle   sparse   plasma     text   pal256
terminal           70    37.7k    89.1k    16.1k    66.3k
tcell              82    84.3k   394.6k    19.8k   109.7k
notcurses          15    47.3k   354.0k    18.2k   180.9k
ncurses            50    48.9k   104.4k      404   104.4k
termbox2           12    47.3k   112.8k    19.7k   112.8k
FTXUI           26.9k   120.9k   343.8k    18.1k   125.8k
ratatui            56    39.8k    94.4k    19.7k    94.4k
crossterm          35    31.1k    89.5k    16.4k    89.5k
Bubble Tea         30    41.5k    89.3k      387    71.2k
```

- The module's frame carries about 40 bytes no other library here sends: the
  synchronized update around it, the cursor hidden and sent home. That is all
  of `idle`, where notcurses and termbox2 send 12 to 15.
- crossterm sends fewer bytes than the module on 256-color `sparse`, likely
  because the module draws a gap of up to 3 cells where crossterm moves the
  cursor over it.
- FTXUI writes the whole screen every frame, 9 to 28 KB even on `idle`.

## Scrolling

ncurses and Bubble Tea send 2 to 6 % of the module's bytes on `text` because
they find rows that moved and scroll the terminal instead of redrawing them.
The module has no such search. It costs them on every frame:

- Bubble Tea hashes every row every frame to look for a scroll, 47 % of its
  `idle` time, with no option to turn it off.
- ncurses, timed with a terminfo entry stripped of its scroll capabilities
  (`csr`, `ind`, `ri`, `il`, `dl`), 120x40 truecolor, in microseconds:

```
          with scroll   without
idle              6.5       5.4
sparse          909.5     883.4
text             67.3     116.4   (bytes: 299 with, 5,052 without)
```

The search costs ncurses 1 microsecond a frame on `idle` and 3 % on `sparse`,
and saves it 42 % on `text`. Even scrolling, ncurses and Bubble Tea take 3.5 to
12 times the module's time; what they save is bytes, which counts over ssh or a
slow link: 5 KB a frame at 60 frames a second is 300 KB/s.

## Terminals and tmux

Each library's rank, 1 the best:

```
            Idle Sparse Fast Text Bytes Sync
terminal      2     1     1    1    3   yes
crossterm     1     2     3    2    2   no
termbox2      5     3     4    3    6   no
FTXUI         7     4     2    5    9   no
ratatui       9     5     5    7    5   no
notcurses     8     6     6    8    7   no
ncurses       3     9     8    4    4   no
tcell         6     7     7    9    8   yes
Bubble Tea    4     8     9    6    1   ask
```

- Idle, Sparse, Fast and Text: the time a frame of `idle`, `sparse`, `plasma`
  and `text`, each library's faster row; Bubble Tea against the module on its
  own clock.
- Bytes: the fewest over all scenes, what costs most over ssh and inside tmux,
  which parses every byte into its own screen before drawing the outer one.
- Sync: whether a frame comes in a synchronized update (mode 2026), so a
  terminal that has it never shows half a frame. The module and tcell always
  send it; Bubble Tea after the terminal answers its query, which it asks over
  ssh only in a few terminals it knows;
  the C, C++ and Rust libraries, as used here, never.
- ncurses draws truecolor only under a direct-color entry (`xterm-direct`,
  `tmux-direct`), which few setups name, and sends its colors in the colon form
  (`38:2::r:g:b`) some terminals do not read; under `xterm-256color` or
  `tmux-256color` it draws 256 colors.
- FTXUI finds the top of its screen by moving up from the bottom: a line that
  wraps or a window that shrinks moves the frame. Its whole-screen writes are
  the most work for tmux.
- termbox2 resets the style before every cell: read by any terminal, at more
  bytes.

## The 256-color fix

v0.13.1 compares a cell's colors as the palette entry they are drawn as, so
two colors drawn alike send no second SGR. The two binaries in turn five times,
medians of `-runs 7`, a frame in microseconds and its bytes:

```
                  before  after   before   after
plasma 120x40        163    128   94,753  26,318
plasma 240x66        543    429  317,000  89,130
sparse 120x40         52     57   13,843  11,385
sparse 240x66        187    204   45,962  37,672
```

`sparse` pays the reduction for each changed cell and saves fewer bytes: 10 %
slower for 18 % fewer bytes. No other row moved, truecolor's included.
