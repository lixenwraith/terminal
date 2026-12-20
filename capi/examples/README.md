# lxt-play

One small program written four times, in C, C++ and Rust over liblxt and in Go
over the root package as the reference, so the bindings can be played side by
side: a player moves about a field, dots score, drifting blocks reset the score,
and a panel shows what the terminal reports. Flaws that show only in play (input
feel, resizes, restore, latency) are the point.

Each comes into the library another way:

- C ([`c/play.c`](c/play.c)): waits on `lxt_ready` (`poll(2)`, or
  `WaitForSingleObject` on Windows) until the next frame is due, then drains
  `lxt_poll` without waiting.
- C++ ([`cpp/play.cpp`](cpp/play.cpp)): `lxt::Terminal::poll` with a
  `std::chrono` timeout to the next frame.
- Rust ([`play.rs`](../rust/lxt/examples/play.rs), an example of the `lxt`
  crate): a second thread polls with no timeout and sends the events over a
  channel; the main thread draws, and on quit wakes the poller and joins it.
- Go ([`go/main.go`](go/main.go)): `PollEvent` on a goroutine.

## Keys

- Arrows, or `w` `a` `s` `d`: move. While releases are reported a held key moves
  a step a frame and stops on release; otherwise each press and repeat steps once.
- `q` or Esc: quit, the terminal restored and a line of counts printed.
- Ctrl+C: logged as a key; it never ends the program.
- `r`: ask for key releases from the console or the protocol, again for presses.
- `m`: the mouse mode: none, click, click and drag, all motion. A click marks the
  field, and the wheel scrolls the log.
- `v`: paste mode on (a paste is one event) or off (its bytes are keys).
- `f`: focus reports on or off.
- `c`: the terminal's cursor shown, on the player, or hidden.
- `S` (Shift+s, as `s` moves down): sync, the next frame cleared and drawn whole.
- `t`: stress for 3 seconds: every cell changes every frame, with no wait between
  frames.
- `z` or Ctrl+Z: suspend; after `fg` the screen comes back whole.
- `u`: two rows. The runes `cell_rune` draws for ASCII, box drawing, a wide CJK
  rune, an emoji, a combining accent and a control character, each in reverse
  after its code: `A`, `┼`, three `�` and a space. Under them bold, dim, italic,
  underline, blink, reverse, palette color 196 and the terminal's own colors.
- `e`: the crash path: `emergency_reset`, then exit status 3 without `fini`.
- `k`: forks a child that calls `size` and exits with what it returned.

Flags: `--mode=detect|256|true|16|none`, detect honoring `NO_COLOR`, and
`--fps=N`, 1 to 1000, 60 by default.

The panel shows the size and color mode; the key report and its source from the
last key-report event; the mouse, paste and focus modes; frames a second, frames
flushed, and `blocked` with its peak over the last second; resize events and
resize-hook calls; the score; and the last 12 events, a line each with every
field the event carries, a line starting `*` being the program's own.

## Build and run

From the repository's root. [`build.sh`](build.sh) builds C and C++ into
`capi/examples/bin/` against an archive built from this checkout, which takes Go
and a C compiler, or with `LXT_DIR` naming an unpacked release archive
(`lxt-VERSION-TARGET`) against that. Rust builds the library from the checkout
too, or takes the archive's `lib/` as `LXT_LIB_DIR`.

- Linux, FreeBSD and macOS; on Windows the same, Rust aside, in MSYS2 or Git
  Bash with MinGW's `gcc` first on the path:

```sh
sh capi/examples/build.sh
capi/examples/bin/play-c
capi/examples/bin/play-cpp
cargo run --release --manifest-path capi/rust/Cargo.toml --example play
cd capi && go run ./examples/go
```

- Windows with MSVC, in a Developer Command Prompt in the unpacked
  `lxt-VERSION-windows-amd64`, `SRC` being the checkout; Rust there is MSVC's,
  run with `LXT_LIB_DIR` set to the archive's `lib\` and that on `PATH`:

```bat
cl /nologo /W4 /std:c11 /Iinclude %SRC%\capi\examples\c\play.c lib\lxt.lib /Fe:play-c.exe
cl /nologo /W4 /std:c++20 /EHsc /Iinclude %SRC%\capi\examples\cpp\play.cpp lib\lxt.lib /Fe:play-cpp.exe
copy lib\lxt.dll .
```

- Termux on Android, C alone, in the unpacked `android-arm64` archive, which
  holds the shared library and no archive, `SRC` being the checkout (`pkg install
  clang` first):

```sh
cc -Iinclude -o play-c "$SRC/capi/examples/c/play.c" -Llib -llxt -Wl,-rpath,"$PWD/lib"
./play-c
```

## Playtest

Play each item in each of the four; an expectation not met is a finding, and so
is any difference between them beyond the ones below.

- Terminals: Alacritty, kitty, WezTerm, foot, xterm, a VTE terminal (GNOME
  Terminal), tmux, ssh, macOS Terminal and iTerm2, Windows Terminal, conhost,
  and a Linux VT or FreeBSD vt(4). In each, `r` should answer:
  - Alacritty, kitty, foot, and WezTerm with `enable_kitty_keyboard`: `keys
    releases from protocol`.
  - xterm, VTE, tmux, macOS Terminal, Windows Terminal and conhost: `keys
    presses`, after one round trip; iTerm2 what it answers.
  - Over ssh: what the terminal at the near end answers.
  - A Linux VT or vt(4): `keys presses` in C, C++ and Rust, since a library
    never takes the console and a console has no protocol.
- Feel, with releases and without:
  - Hold an arrow: it moves on continuously with releases, at the keyboard's
    repeat pace without.
  - Let go: it stops at once, with no step after.
  - Hold up and right together: it moves diagonally with releases; without, the
    last key pressed repeats alone.
- Drag the window's size about fast: no garbled frame, `resizes` and `hook calls`
  equal once it settles, and `size` the terminal's own.
- Stress (`t`):
  - `fps` in the thousands, and on a slow terminal (tmux, ssh) `blocked` and its
    peak rising.
  - Once it ends, the paced frame and no stale stress frame, `* stress: N frames
    in 3 s` in the log.
  - Memory flat through a few runs: watch RSS (`ps -o rss= -p PID`). With the
    cursor on (`c`) a slow terminal's climbs: [doc/todo.md](../../doc/todo.md)
    has why.
- Ctrl+Z, then `fg`: the shell's screen while stopped, the game back whole after,
  and `* suspend: back`.
- Ctrl+C: `key ctrl_c --- press` logged, and the program running on.
- A large paste with `v` on: one `paste N "..."` line, N its length in bytes; with
  `v` off, its bytes as keys.
- Focus away and back with `f` on: `focus out`, then `focus in`.
- Each mouse mode (`m`): click logs presses and releases and marks the field,
  drag adds drags with a button held, motion adds moves with none; the wheel
  scrolls the log (`events back N`) in all three. In none the terminal keeps the
  mouse, and may send the wheel as arrows.
- `q`: the terminal restored, the line of counts in the shell, and the prompt as
  it was.
- `e`: the same without `fini`, and exit status 3 (`echo $?`).
- `kill`, or `kill -HUP`, from another shell: as `q`, the terminal restored, the
  line of counts in the shell and exit status 0.
- `kill -9` from another shell: the terminal left as the program had it (the
  alternate screen, its modes, the tty raw unless the shell restores it), which
  `reset`, typed blind, mends.
- `k`: `* fork: child's size returned -3 LXT_EFORK` at once, and nothing hangs.

Where the four differ, by what each binding or the root package has:

- The root package has no resize hook, so Go shows `hook calls n/a`.
- Go forks no child: `k` notes it.
- On a Linux VT or vt(4) Go takes releases from the console, which a library
  never does.
- Rust's `Event::Paste` is a `String`: bytes that are not UTF-8 arrive as U+FFFD,
  three bytes each, and its length counts them.
