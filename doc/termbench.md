# termbench

How `termbench encode` keeps its rows comparable, what they do not say, and what
it measured.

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
  `tcell-full` Puts every cell and leaves the diff to tcell.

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
  goroutine of its own: compare its process CPU a frame.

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
