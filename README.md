# terminal

**Highly Optimized and Extremely Fast terminal control in Go, with bindings to
other languages (C, C++, Rust, Python, JavaScript), and on most platforms (Linux,
Windows, FreeBSD, Android, Browser WASM).**

Direct ANSI terminal control for Go with zero-allocation rendering. A program
fills a grid of cells and hands it to `Flush`, which diffs it against the last
frame and writes only what changed. Built for sustained 60fps full-screen
redraws in cell-based programs: TUIs, dashboards, games.

- No terminfo or termcap: ANSI sequences written directly, for xterm-compatible
  terminals on Linux, macOS and the BSDs and Windows consoles with VT
  processing.
- The same program where there is no terminal, on a host that draws the cells
  itself: a browser page (js/wasm, on a canvas), a desktop window (Wayland or X11 on
  Linux and FreeBSD, Win32 on Windows) or an Android view.
- Imports `github.com/lixenwraith/color` (RGB, palettes, blending),
  `golang.org/x/sys` and `golang.org/x/term`; the desktop window, a module of
  its own, alone adds `github.com/ebitengine/purego`.

## Benchmark

`terminal` draws a frame faster than eight other libraries wherever cells
change in truecolor; crossterm is faster on a still screen and, by 8 %, on two
scenes in 256 colors. The yardstick is the time a library takes to turn one
frame of cells into the bytes it sends, as a multiple of `terminal`'s: 1 is
the same time, 2 twice as long. What a terminal emulator then takes to draw
those bytes is not timed.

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

- `*` marks the fastest in a column.
- The columns are five kinds of frame: a still screen (`idle`), a fifth of the
  cells changing (`sparse`), every cell changing color (`plasma`), scrolling
  `text`, and `plasma` in palette colors (`pal256`).
- Each figure is the average of two screen sizes, 120x40 and 240x66, and each
  reading the middle of three on an idle VM.
- On `idle`, crossterm and ncurses are told which cells changed. `terminal` is
  handed the whole frame and compares it, in 5 to 13 microseconds.
- In 256 colors, crossterm is handed frames already reduced to the palette,
  where `terminal` reduces them inside its frame.
- Zero allocation is not a score here: it says `terminal` allocates its
  buffers once and reuses them, and what allocating costs the others is
  already in their time.

[`termbench`](termbench/) is the benchmark, and
[termbench/REPORT.md](termbench/REPORT.md) its report: the bytes sent, changes
against whole frames, and what each library asks of the terminal emulator.
[doc/termbench.md](doc/termbench.md) has how the rows are kept comparable.

## Quick start

`go get github.com/lixenwraith/terminal`, with Go 1.27.4 or later. The program
fills a slice of cells, hands it to `Flush` and reads events:

```go
package main

import (
    "github.com/lixenwraith/color"
    "github.com/lixenwraith/terminal"
)

func main() {
    term := terminal.New() // color mode auto-detected
    if err := term.Init(); err != nil {
        panic(err)
    }
    defer term.Fini()

    w, h := term.Size()
    cells := make([]terminal.Cell, w*h)
    for {
        for i := range cells {
            cells[i] = terminal.Cell{Rune: ' ', Bg: color.Gunmetal}
        }
        msg := "hello" // ASCII: len is its width in cells
        for i, ch := range msg {
            cells[(h/2)*w+(w-len(msg))/2+i] = terminal.Cell{
                Rune: ch, Fg: color.Amber, Bg: color.Gunmetal,
                Attrs: terminal.AttrBold,
            }
        }
        term.Flush(cells, w, h)

        switch ev := term.PollEvent(); ev.Type {
        case terminal.EventKey:
            if ev.Key == terminal.KeyEscape || ev.Rune == 'q' {
                return
            }
        case terminal.EventResize:
            w, h = ev.Width, ev.Height
            cells = make([]terminal.Cell, w*h)
        case terminal.EventClosed: // a window's close button, a kill, a hangup
            return
        }
    }
}
```

`cmd/` has whole programs: `example-tui` (a file manager on the `tui` widgets),
`example-canvas`, `example-inline` and `example-keys`.

### In a browser

Built for js/wasm, the same program runs in a page, which the `Init` of
`terminal.New()`'s Terminal opens. The page is four files from the module's
`web/` and Go's loader, served over HTTP by any static server (a `file:` page
starts no Worker):

```sh
GOOS=js GOARCH=wasm go build -o site/app.wasm .
web=$(go list -m -f '{{.Dir}}' github.com/lixenwraith/terminal)/web
install -m 0644 "$web"/index.html "$web"/page.css "$web"/page.js \
    "$web"/worker.js "$(go env GOROOT)/lib/wasm/wasm_exec.js" site/
python3 -m http.server -d site
```

`index.html` runs `app.wasm` at once. `wasm_exec.js` must come from the Go that
built the binary: copy it at each build. [Browser](#browser) has what a program
can ask of its page, and [`web/`](web/README.md) the script API of a page of one's
own. `web/extra.js`, installed with them and loaded after `page.js`, is opt-in: a
mouse selects the screen's text, and the copy keys and the browser's own menu
copy it ([extra.js](web/README.md#extrajs)).

### In a desktop window

The window is a module of its own, tagged at the root's version with every
release; it requires the root at that version, so one `go get` takes both:

```sh
go get github.com/lixenwraith/terminal/window@latest
```

```go
//go:build linux || freebsd || windows

// imports github.com/lixenwraith/terminal/atlas and .../terminal/window
win, err := window.Open(window.Config{
    Title: "hello", Font: atlas.Hack(), Cols: 80, Rows: 24,
})
if err != nil {
    panic(err)
}
term := terminal.NewWithHost(win) // in place of terminal.New()
```

`atlas.Hack` is the regular face, in which a bold or an italic cell is drawn
regular; `atlas.HackFamily` has the bold and the italics too.

`CGO_ENABLED=0 go build` builds it, for these three systems alone: a program
built for other targets too opens the window in a file under that constraint.

- Linux and FreeBSD: a Wayland window where a compositor is, with a title bar of its own
  where that draws none, and else X11's; a user has either by `TERMINAL_WINDOW=wayland` or
  `x11` ([doc/window.md](doc/window.md#wayland-or-x11)). On Wayland the cells are drawn at the
  screen's own pixels at any scale, a fractional one too, and `Density` is that scale times
  `Config.Scale`; what else differs there is
  [listed](doc/window.md#what-differs-on-wayland).
- Their libraries are loaded at run time: `libwayland-client.so.0`, `libxkbcommon.so.0`
  and `libwayland-egl.so.1`, or `libX11.so.6`; `libEGL.so.1`, and `libGLESv2.so.2` or,
  where GLES 2 is not installed, as in a Steam Linux Runtime, desktop OpenGL from
  `libOpenGL.so.0` or `libGL.so.1`. A GPU draws the cells. Where GL draws on the CPU
  (llvmpipe, softpipe, swrast) or loads not at all, as on a server with no GPU or over
  `ssh -X`, the X server copies the rows a frame changed, on a 24- or 32-bit TrueColor
  display, or they are drawn in memory shared with the compositor. A FreeBSD build adds
  `-gcflags=github.com/ebitengine/purego/internal/fakecgo=-std`.
- Windows 10 1703 and later, amd64 and arm64: a Win32 window on user32, gdi32
  and kernel32 alone, with no purego in the binary; `-ldflags=-H=windowsgui`
  builds a program with no console. A cell is `Config.Scale` times the
  display's scale, and F11 and Alt+Enter toggle a borderless full screen.
- A window at rest wakes for nothing. An X server or a compositor that goes away closes its
  windows as their close button does, by an `EventClosed` the program ends on; with a libX11
  before 1.7 Xlib ends the process there instead.
- On X11 text is typed through the input method `XMODIFIERS` names (ibus, fcitx)
  or else Xlib's own, which reads dead keys and Compose sequences by the locale's
  table. Where none opens, a layout's own characters are typed all the same.
- `Config.Class`, or the program's file name where it is empty, is the window's class on X11
  and its app id on Wayland, by which a manager's rules, a dock and a desktop entry know it
  ([doc/window.md](doc/window.md#whose-window-it-is)).
- `Config.Backdrop` is the window's color where it has no cell: past its whole cells,
  and all over from its opening to its first frame. It is black unless named; a
  program with a background of its own names that, and `SetBackdrop` another while the
  window is open, which the next frame flushed takes.
- `Config.NoRefreshWait` has a GPU's window on X11, and any on Wayland, show a frame without
  waiting for the screen's refresh, so what a key changed is seen up to a whole one sooner.
  On X11 with no compositor a frame may be shown torn, and a program that flushes without
  end has 250 a second drawn ([doc/window.md](doc/window.md#the-screens-refresh)).
- Ctrl with `=`, `-` or the wheel zooms once `Config.Zoom` names a range with a
  step, as `glyph.Zoom{Least: 4, Most: 40, Step: 0.5}` does, and Ctrl with `0`
  goes back to the font's own size. Ctrl-Shift-V and Shift-Insert post the
  clipboard's text as one `EventPaste`. A program that binds its own chords gets
  these as keys: the zoom's with no range named, the paste's with
  `Config.NoPasteChords`, and F11 and Alt+Enter with `Config.NoFullscreenChords`.
- `SetCell` zooms from the program, on any goroutine and whatever `Config.Zoom` is:
  a cell's height in dp, 0 for the font's own, kept from the font's smallest (8 dp in
  Hack at `Config.Scale` 1, or 7 with `Config.OddLines`) to four times its own (96). A cell
  is twice as many pixels high as wide, or with `Config.OddLines` as many high as asked, one
  of 17 being 8 wide and one of 9 being 5, and each glyph is drawn for it. `Cell` reads
  the size that holds, and the grid follows as an `EventResize`. `Density` says how many
  pixels a dp is, `Config.Scale` times the display's own scale on Windows and Wayland, so
  a cell `n` pixels high is one of `n/Density()`. Where a cell is larger than the window
  the grid is one column or one row, the cell cut at the window's edges. The window keeps
  its size, and an edge dragged from then on stops at whole cells
  ([doc/window.md](doc/window.md#the-cell-and-the-window-manager)).
- `SetFullscreen` takes the window to full screen and back, whatever
  `Config.NoFullscreenChords` is: on Windows over its monitor, and else by asking
  the window manager or the compositor. `Fullscreen` reads the state last reported, which a manager's
  own shortcut changes too. With no manager, or one that has no full screen, the call
  does nothing and `Fullscreen` stays false.
- `Maximized` reads whether the window is maximized, as last reported too, and in full screen
  whether it goes back to that: a program that opens its window again opens it so, or at its size.
- The Terminal's `SetTitle`, `Copy` and `Bell` are the window's: `Copy` hands
  text to the clipboard, or on X11 and Wayland to the primary selection, the text last
  selected, which a middle click pastes, unless it is past what one request of an X
  server's carries, 16 MB on most. The window's own `Paste` posts either's text as
  that `EventPaste`. Windows keeps no primary selection and takes no copy to it.
- `AskSelection` hands either's text to a program that asked for it, as one that a terminal
  emulator's child asks by OSC 52, and never as a paste: once, by the channel it returns, an
  empty text at once, and closed with none where that is longer than the ask takes or its
  owner says nothing for a second
  ([doc/window.md](doc/window.md#a-selection-for-who-asked)). A phone's view and a page have
  neither it nor `Paste`: Android gives its clipboard to the app's own code, and a browser
  asks its user before a page reads one. There, and nested, a program answers its own asker
  that nothing is held.

### On Android

`android.NewView` is the Go half of a view: the app binds a Go package of its
own that calls it (gomobile, for one), and paints its frames in Java or Kotlin
from a texture of the font at the cell's size, as [`glyph`](glyph/README.md) lays them out,
to which each frame adds the glyphs it is the first to name. The `android` entry in
[Sub-packages](#sub-packages) has the drawer's calls.

## Features

- True color (24-bit), 256-color, ANSI 16-color and colorless output with
  automatic capability detection, and the terminal's own default colors
- Double-buffered output with cell-level diffing: only changed cells emit
  sequences, and a frame allocates nothing, its buffers made once and reused
- Grapheme clusters, links and underlines in a color of their own, by number or in a
  plane beside the cells: a cell stays 12 bytes, and a frame without them pays nothing
- Raw stdin parsing, without allocation for common input: keys, modifiers, UTF-8
  runes, SGR mouse, resize, bracketed paste, focus, and key releases and keys in
  full where the terminal has them
- Draws on the terminal itself when stdin or stdout is redirected
- RGB → 256-palette mapping to the entry nearest in CIELAB, one load, from `color`
- The terminal given back however the program ends: by `Fini`, by `EmergencyReset` from
  a panic's recovery, and by [a guard](#the-guard) where the program is killed outright
- Unix and Windows backends behind a common interface, and the same Terminal
  over a host that draws the cells itself, with a font for it: Hack as outlines,
  drawn at any size with its strokes on whole pixels, and as a web font

## Architecture

    Terminal (interface)
      ├── termImpl
      │     ├── outputBuffer   diffing, ANSI generation
      │     ├── writeLoop      the one goroutine that writes output
      │     ├── inputReader    escape sequence parser, event channel
      │     └── Backend (interface)
      │           ├── unixBackend     //go:build unix — termios, unix.Poll, SIGWINCH, /dev/tty
      │           └── windowsBackend  //go:build windows — console modes, VT processing, CONIN$/CONOUT$
      └── hostTerm             NewWithHost
            └── Host (interface)   a screen that draws the cells itself, and its input
                  ├── Page           //go:build js && wasm — OpenPage: a browser page, syscall/js
                  ├── android.View   an Android view; the app's drawer takes its frames
                  └── window.Window  its own module — libwayland or Xlib, EGL, GLES 2 or OpenGL; on Windows Win32, GDI

Shared code carries no build tags: cell diffing, ANSI generation, escape parsing.
Platform specifics are isolated in the `Backend` implementations and in the
hosts.

`NewWithBackend(b, mode)` builds a Terminal over a `Backend` of the caller's
own: a pipe, an in-process emulator or a test standing in for the tty. It
behaves as `New`'s Terminal does, the writer goroutine included; `New` is
`NewWithBackend` over the platform's backend and the detected color mode. Its
`Read` waits as long as the reader allows, without limit when nothing is
pending, and `Wake` ends that wait for a stop or a key report ask.

### Hosts

A `Surface` is what a finished frame is handed to (`ColorMode`, `Flush`, `Sync`):
a Terminal, or a host that draws the same cells itself, as a window, a browser
page or a phone's view does.

A `Host` is such a screen with its user's input: it also reports its grid
(`Size`), how long it has held a frame (`Blocked`) and its keys, pointer and
resizes as `Event`s on a channel, and takes a pointer mode and a key report ask.
`NewWithHost(h)` makes one a Terminal, so a program written to the interface runs
on it as it is. `SetMouseMode` becomes the pointer mode and `Clear` a frame of
blanks, a paste is one `EventPaste` whatever the paste mode, and a focus event
of the host's is passed on once `SetFocusMode` asked. What else a host may have
is found on it: `Fini` calls its `Close` and `Suspend` its `Suspend`, which a
window answers by minimizing, and `SetTitle`, `Copy` and `Bell` go to its own. A
window has the three; a page names its document, copies to the browser's
clipboard, which a browser allows soon after a key or a press, and sounds a short
tone; a phone's view has those its app adds to `android.View`. `SetCluster` goes to
a host's as a cluster's runes change, and `FlushExtras` hands it a frame's
[plane](#clusters-links-and-underlines-in-a-color), of which it draws the underlines'
colors. A link in it is a number: what one leads to and how it shows is the program's,
and `SetLink` over a host names none.

The cursor calls hand the whole `Cursor` to the host's `SetCursor` as it
changes, in one of four steady shapes: `CursorBlock`, a host's own,
`CursorUnderline`, `CursorBar` and `CursorHollow`, a block's outline. One that blinks
is handed over shown and hidden in turn, 530 ms each from its last change but of
color on, by a timer's goroutine, and rests shown after some 15 seconds: a host with
no blinking cursor on show takes no wakeups for it. A window, a page and a view draw
the block as the ground of its cell and the others as lines over it, all but the bar
over both cells of a wide rune, in what `Cursor.Colors` gives: the color set, or the
cell's foreground, or white or black where that is too near the background to tell,
as a block's letter is where the block would hide it. The cursor lies beside a
frame's cells and is never one of them: to the cells a frame changes a host adds
those it drew the cursor over and those `Cursor.Over` names now, then draws the
shape over them.

`HostKeys` is the key report every host shares: presses until a program asks for
releases (`Ask`), then each key's press, repeats and release paired by the host's
own code for the key (`Down`, `Up`), a `Tap` for a key with no release to come,
and `Lost` as focus leaves. A host hands it each key in full, which it passes on
as a legacy terminal sends it until a program asks for keys in full. Each ask is
answered with an `EventKeyReport`.

`Frames` is the `Surface` of a host whose drawer runs elsewhere, a view's thread
or a page: `Flush` keeps the newest frame, and `Take` encodes the cells changed
since the frame the drawer holds, the cursor (`SetCursor`) over them in their
records, a block as their colors and a line as a bit: nil when none did,
every cell after a resize, a `Sync` or a `SetEncoder`.
`CellFrame` writes little-endian 32-bit words: columns, rows and a count, then
for each cell its index, an id for its glyph, and its colors from `CellColors`
(reverse, dim and a palette index resolved, the terminal's own as light gray on
black), each under a byte of the attributes left to draw. `CellGlyph` gives those
with the rune, a wide one's in both its cells, each half marked. Behind the counted
records come the index and the color of each underline of its own among them, which a
drawer may leave unread. `RuneFrame`, the default, has the rune as the id, for a drawer
that keeps glyphs of its own, and a cluster's number, whose runes `SetCluster` told
that drawer. An encoder of a program's own (`NewFrames`, `SetEncoder`) is handed the
frame's cells as they are, a cluster's number among them, and the program tells it the
runes. [`glyph`](glyph/README.md) lays out the bits, and has the encoders of a drawer
that paints from a mask of glyphs.

### Rendering pipeline

The application owns a flat `[]Cell` buffer (row-major, `cells[y*width+x]`) and
passes it to `Flush`, which diffs it against the frame flushed before:

- A row's changed cells come as a bitmap from `ChangedCells`: a block of 64
  cells, then of 16, that one memcmp finds unchanged costs that compare alone,
  and a cell compares as three words. The cells between the first and last set
  bits are drawn, a run of more than three unchanged ones moved over.
- The cursor moves only where the write position is not contiguous, by the
  shortest of a cursor position, a cursor forward, and a carriage return, a line
  feed from the row above and a forward after them. SGR state (fg, bg,
  attributes) is carried across cells: a cell in the style of the cell before it
  costs one compare and sends nothing, and an attribute change sends the
  attributes turned off and on and the colors that changed, where that is
  shorter than a reset and both colors; 16 colors restate the style from a
  reset, as a console's bright colors set bold. The foreground goes again behind an
  underline's shape or color, whose sub-parameters an xterm before 395 takes for
  SGR 30, black. A blank (a space or no rune,
  neither underlined, reversed nor struck through) shows its background alone,
  so it takes that alone, the foreground kept for the glyph after it.
- A frame whose rows moved 1 to 3 up or down scrolls them, where at least half
  the rows changed and most of those from the first that moved are the last
  frame's moved: a margin over them (DECSTBM), as many line feeds at its foot or
  reverse indexes at its head, and the margin reset, so only the rows that came
  in are drawn. A log scrolling a line a frame at 240x66 sends 331 bytes where it
  sent 14,149. A frame asks its first three changed rows whether rows moved from
  there, a compare or two each where none did. `EmergencyReset` resets a margin.
- On a terminal that repeats a character (REP, `CSI n b`), a run of cells that
  draw alike, the same cell or blanks on one background whatever their
  foregrounds, goes as its first cell and `CSI n b` where that is shorter than
  the characters: a fill or a flash of the screen sends a fraction of its bytes.
  A run is found where two cells 16 apart are alike, and 4 apart once its row
  has had one, as a flash or a fill draws many: a row with none costs a compare
  every 16 cells. `Init` asks on a Unix tty other than a console, on the
  alternate screen before the first frame and the clear that wipes the question:
  a blank rune past ASCII at the top left (U+2800), `CSI 1 b` and a cursor
  report, which puts the cursor at column 3 where the terminal repeated it, read
  as such only until DA1's answer after it. tmux and mosh, which keep a screen of
  their own, answer for themselves: a tmux before 3.5 repeats ASCII alone, and is
  sent no repeat.
- A frame that writes is sent as one synchronized update (DEC mode 2026, 16
  bytes): a terminal that has the mode (Alacritty 0.13 and later, kitty,
  WezTerm, foot, Ghostty) draws the frame whole, never the rows a read cut it
  at; others ignore it.
- While the cursor is hidden, a frame that writes hides it again as it starts
  and ends and leaves it at the top left (13 to 15 bytes), so a host that shows
  it on its own (a console host repainting, a resize) never shows it where the
  frame's last cell went, and a terminal losing rows cuts the bottom ones rather
  than scrolling the screen up to keep it in view. While it is shown, a frame ends
  at it, in its shape, as the last of its update.
- A frame built at a size the backend no longer has is dropped, against
  resize-race corruption; the next, built at the new size, draws every cell,
  whatever the terminal kept of the old. A size no resize posted, as where no
  SIGWINCH reaches the program, is posted then, once.
- A cell is one glyph in one column, on a terminal that draws ambiguous-width
  runes (box drawing, U+FFFD) narrow: a control or format character in `Rune`
  (a pasted escape, a bidi override, a line separator) is drawn as a space,
  and a rune a terminal draws in no column, in two or in its neighbor's
  cluster (a combining or spacing mark, a wide or emoji rune) as U+FFFD, but
  for a wide rune and its spacer, a pair, and a cluster by its number
  ([below](#cells-and-attributes)).
  `CellRune(r)` is the rune a cell draws for `r`, and `OneColumn(r)` whether
  that is `r` itself, for a host that escapes or replaces the others its own way.

`SetCursorVisible`, `MoveCursor` and `SetCursorShape` are kept from frame to
frame. Made ahead of `Flush` they go in that frame's update, however soon it comes
after the last, so the cursor is never seen anywhere else; one with no frame
within a millisecond goes on its own. A program may place its cursor behind each
frame instead: the first such call waits that millisecond too, and from then on one
right behind a frame goes at once.

`SetCursorColor` gives the cursor a color, on a host as on a terminal that shows 256
colors or more (OSC 12), and takes it back (OSC 112). It may be called at any rate, as
to run a cursor through a palette: the last color set goes with the next frame, or on
its own at most 60 times a second ([doc/window.md](doc/window.md#the-cursors-color)).
A terminal is asked for a block where the shape is hollow: it draws a hollow one of its
own as its window loses the focus.

`Sync()` has the next frame clear the screen and draw over it, the clear
inside that frame's synchronized update, so a terminal with the mode never shows
the screen blank between the two. Call it after any external process writes to
the terminal.

Output is written on a goroutine of its own, so no call waits on the terminal.
A terminal that stops reading (a hidden tab, a multiplexer client that went
away, flow control) holds that goroutine in its write. While it has output to
write, in a write or not yet taken, `Flush` keeps only the newest frame, drawn
once that output is out, so a program that draws faster than the goroutine runs
sends no frame it has replaced; control sequences (mouse, paste, `Clear`) queue
behind it in call order. The frame drawn in its place ends at the cursor as it is
then, so a program that places a shown cursor with each frame queues none, and its
clusters and links are what their numbers name then.
`Blocked()` reports how long the write in flight has waited, so a caller can
stop composing frames nobody will see. `Fini` waits up to two seconds for the
restoring sequences, then restores the termios without them.

Over ssh a write returns once the pty, sshd and TCP take the bytes, megabytes
before the screen shows them. On a Unix tty other than a console, `Init` sends a
status request (DSR 5), a probe whose answer times the round trip, and every
frame ends with one, answered once the terminal took the frame. A frame waits
while the bytes unanswered reach what the rate answers come at carries in the
round trip and 150 ms more, plus the last frame's; once answers come later than
that, in the round trip alone. So a slow link stays busy and holds about a round
trip of frames, not seconds of them. A queue that stands ten seconds is drained
once for a fresh probe. A terminal that never answers is waited on once, two
seconds; one that stops is not waited on past its deadline. `Fini` and `Suspend`
hand the terminal back once every answer it owes is in, those about its keys too, so
none is typed into the shell: the rest of a round trip where one is out, half a
second at most, and no time where none is or the input has ended.
[doc/pacing.md](doc/pacing.md) has why, and what it saves and costs.

`Waits()` says whether a frame flushed now would wait, a write being out or the
pace holding frames: a program that draws none while it does draws only frames
that go at once, each as new as when it went. Over a host it is false.

A Terminal from `New` or `NewWithBackend` has `Stats()`, read by assertion
outside the interface (`t.(interface{ Stats() terminal.Stats })`), for a debug
log: the frames drawn, replaced while they waited and dropped for a stale size,
the bytes handed to the terminal, and while paced, the round trip and the rate
answers come at.

Auto-wrap and, where the terminal follows ECMA-48 mode 8 (VTE), its own bidi
reordering are off during the session: the bottom-right cell is writable
without scroll side effects, and right-to-left text stays in its cells.

### Title, clipboard and bell

`SetTitle`, `Copy` and `Bell` reach what is around the screen: on a terminal as
OSC 0, OSC 52 and BEL, on a host as [its own](#hosts).

- A title goes as text alone: its control characters are left out, so no title,
  another program's among them, ends the sequence that carries it or begins one
  of its own. One past 1024 bytes is cut there, between characters.
- The first title has the terminal keep the one it had (`CSI 22;0t`), and `Fini`,
  `Suspend` and `EmergencyReset` give it back (`CSI 23;0t`), as they give back
  the cursor's shape (`CSI 0 SP q`) and color where the program set them. A terminal that
  keeps no titles is left the last, and xterm reads that shape as a blinking
  block whatever its own is.
- A text to copy goes whole, or past 512 KiB not at all, since a part of it would
  paste as if it were all. A host bounds a copy as its clipboard does. `Copy` says
  which, at once, waiting on neither the writer nor a window's thread.
- True is no word that the text arrived: many terminals take a copy only once set
  to (`set-clipboard on` in tmux, `allowWindowOps` in xterm, which takes some 100 KB
  at most), a browser may refuse one and another program hold the clipboard, and
  none says so. False for the primary selection may be a system that has none:
  worth a word to the user where they asked for the copy, not where they selected.

### Changed cells and SIMD

`ChangedCells(dst, a, b)` is the diff `Flush` runs on each row, exported for a
renderer that draws cells itself (a canvas, a texture, a framebuffer): bit
`i&63` of word `i>>6` is set where `a[i]` and `b[i]` differ, in `dst`'s storage.

Built with `GOEXPERIMENT=simd` (Go 1.27), it compares cells as vectors through
`simd/archsimd`: AVX2 on amd64 where the CPU has it, NEON on arm64, SIMD128 in
wasm, whose module then needs a browser with WebAssembly SIMD (every current
one). Other targets, and builds without the experiment, compare in plain Go;
the bits, and the bytes `Flush` writes, are the same either way.

The experiment is Go's and outside the Go 1 promise: a toolchain that changes
`simd/archsimd` can stop this build until the package follows, and on amd64 it
also moves the runtime's map hashing onto archsimd. Built without it, nothing
in the package changes.

## Cells and attributes

```go
type Cell struct {
    Rune  rune
    Fg    color.RGB
    Bg    color.RGB
    Attrs Attr
}
```

`Attr` is a bitmask: `AttrBold`, `AttrDim`, `AttrItalic`, `AttrUnderline`,
`AttrBlink`, `AttrReverse`, `AttrStrikethrough`. An underline's shape is two
bits beside it, which `AttrUnderlineShape` masks: `AttrUnderlineDouble`,
`AttrUnderlineCurly` and `AttrUnderlineDotted` are `AttrUnderline` with a shape,
sent as SGR 4:2, 4:3 and 4:4. In 16 colors or none, as a text console is
driven, a shape goes as a single underline: a Linux console drops a whole
sequence that holds a sub-parameter.

A wide rune fills two cells: the first holds it under `AttrWide`, the second is
its spacer, under `AttrSpacer` with no rune. The pair goes as the rune once, in
the first cell's style, and the cursor is taken two columns on. Where the two
make no pair (a rune of another width, no spacer after it, the row's end), each
is a cell of one column as any other: a wide rune U+FFFD, a spacer a space. A
change to either half draws the pair whole, and one where a pair was draws what
the terminal erased of it.
`RuneWidth(r)` is the columns a terminal draws `r` in, by the tables `CellRune`
reads: 2 for a wide, fullwidth or emoji rune, the one a cell holds under
`AttrWide`; 0 for a mark, a joining letter, a control or a format character; 1
for the rest, exactly the runes a cell draws as themselves. An emulator fills
its cells by it.

A window, a page and a phone's view draw every style, a blink steady: the lines in
code at the cell's size, bold and italic in the faces of the font handed to them,
which a page's browser makes of a font without. A page draws a wide rune from the
system's fonts, an emoji in shades of the cell's color, and a cluster as those fonts
join it. A window and a view ask the faces their font falls back to
([`glyph`](glyph/README.md#a-face-read-at-run-time)) for a wide rune, a cluster whole and
any rune the font lacks, each once, and draw what those give; a rune no face has is ▯, a
wide one's across its two cells, and a cluster none has whole is its first rune.

`Attr` is 16 bits wide; past the styles, bits say how to read a cell's colors:
- With `AttrFg256` / `AttrBg256` set, `Fg.R` / `Bg.R` holds an xterm-256
  palette index directly and `G`/`B` are ignored. This allows exact palette
  output on true color terminals and skips RGB → palette conversion. Indices
  0-15 are the ANSI 16, which every terminal shows in its own theme's shades,
  and go out as `30-37`/`90-97` and `40-47`/`100-107`, 4 to 5 bytes shorter
  than `38;5;N`; a bold foreground below 8 keeps `38;5;N`, which a terminal
  drawing bold as bright may not brighten as it does `30-37`.
- With `AttrFgDefault` / `AttrBgDefault` set, the color is the terminal's own
  (SGR 39/49), whatever `Fg` / `Bg` hold: an application keeps a light or
  dark terminal's background without knowing which it is.

### Clusters, links and underlines in a color

What a cell may hold past one rune and its style goes by number, or in a plane beside
the cells:

```go
term.SetCluster(terminal.ClusterFirst, "e\u0301") // é as a letter and its mark
cells[0].Rune = terminal.ClusterFirst

term.SetLink(1, "https://example.com/")
extras := [][]terminal.Extra{{ // the first row's, and no other row has any
    {},
    {Link: 1},
    {Under: color.Amber, Kind: terminal.UnderRGB},
}}
term.FlushExtras(cells, extras, w, h)
```

- A cluster is a `Rune` from `ClusterFirst` (0x110000) on, one of `ClusterMost`
  (65,536) numbers the program gives out and `SetCluster` names. Its cell says its
  columns: one, or two under `AttrWide` with a spacer after it, as a wide rune's. It
  goes as one string of at most 32 runes, less controls, line separators, bidi controls
  and a joiner nothing follows, and in one column less U+FE0F, which has kitty and tmux
  take two. A number of no name, and a cluster in one column whose first rune takes two,
  is U+FFFD.
- A terminal may give a cluster other columns than its cell does: many draw an emoji
  joined of three as three. So past each the cursor moves from the row's start, and the
  cells it may have drawn over are drawn with it: the next cell is where the program put
  it. At a row's end what such a terminal shows in the cluster's cell is its own, as a
  rule the last of the runes. Auto-wrap is off, so nothing wraps or scrolls there, in the
  last row either.
- The plane's `extras[y][x]` is what cell `y*width+x` holds past its 12 bytes. A row may
  be nil or end early, and rows may be missing: there is no extra there. What lies past
  the frame is not read. `Flush` is a frame with no plane: after it no underline has a
  color of its own and no cell a link.
- An underline's color goes as SGR 58 with sub-parameters, and 59 for the text's again;
  in 256 colors as the nearest index, in 16 or none not at all.
- A link goes as OSC 8 around its run, its number the id, closed at the row's end and
  opened by that id in the next, so a terminal takes its runs for one link; none goes in
  16 colors, a text console's. `SetLink` refuses a URI past 2,048 bytes, leaves its
  controls out and percent-encodes what is past ASCII, so none ends the sequence that
  carries it. The 4,096 links named last are held, whatever their numbers. A cell whose
  link has no name sends none.
- Naming a number, the first time too, has the next frame draw each cell on the screen
  that holds it, changed or not, so a link's URI may come after its cells. A frame held
  back is drawn by the names there are when it is drawn: a program that shows one of
  several sources, each with numbers of its own, names the shown one's ahead of its
  frame, and that frame is right whatever a held one left on the screen.

At 240x66 in truecolor, over the same frame without
([doc/termbench.md](doc/termbench.md)):

```
a colored underline, in runs of six   21 ns and 7 bytes a cell
a link, five of 30 cells              19 ns and 2 bytes a cell
a letter with a mark                  26 ns and 9 bytes a cell
an emoji joined of several            19 bytes a pair, and less time than one alone
naming a cluster                      0.16 µs, or 4 ns where it is named that already
naming a link                         0.10 µs, or 0.07 where it is named that already
the frame after a name, where the     a look at their rows, 50 µs where a tenth of all
  screen holds numbers of its kind    cells hold one of their own
  screen holds none                   nothing
```

## Color system

### Modes

`ColorModeTrueColor` emits `38;2;R;G;B` sequences; `ColorMode256` emits
`38;5;N` after mapping; `ColorMode16` emits `30-37`/`90-97` and
`40-47`/`100-107`, an RGB or palette color taken to the ANSI index of its hue and
read on what is behind it ([A text console](#a-text-console));
`ColorModeNone` emits attributes only, so a highlight drawn as a background
color alone does not show: `tui.ThemeFor` gives the theme of a mode, and its
theme of this one marks a selection in reverse video or with a glyph.

`DetectColorMode()` reports what the terminal can show from the environment
(`COLORTERM`, `TERM`): 16 colors on a text console (`TERM` of `linux`,
`cons25*`, `vt` and a digit, `ansi` or `*-16color`), whatever `COLORTERM`
says. In 16 colors every color change restates the style from a reset,
since a console's bright colors (90-97) also set bold. `New()`
also honors `NO_COLOR`, choosing `ColorModeNone`; a mode passed to `New`
overrides both, as a `--color=always` or `never` would. `Init` refuses
`TERM=dumb`, which cannot address the cursor.

#### A text console

A console shows a background in eight colors alone, and in VGA's text mode with a
font of 512 glyphs no bright text either. It draws a style as a color: bold the
bright one, dim a dark gray whatever the text's, italic green, underline cyan. In 16
colors a cell goes so that it is read there, and a program does nothing for it:

- A background is one of the eight, and a text not read on it goes in its own hue
  brighter or darker, else in white or black (`color.Legible16`). A text in the color
  behind it stays unseen.
- A palette index below 16 is the program's own choice and stays.
- Dim is never sent. The color goes to its darker one, where that is read.
- Bold, italic and underline go where the color they stand for is read.
- Blocks and braille are a picture: each color keeps its hue, with no contrast asked.
  Both halves of a `▀`, and of a `▄` over a color, are of the eight, so that a flat
  picture has no stripes; over black or the terminal's own a `▄` is a bar's level.

An emulator told to show 16 colors is sent the same.

On Windows the environment is read the same way where it names the terminal
(`TERM` or `COLORTERM` set, as mintty, ssh and Alacritty do). A native console
names none, and draws 24-bit color from Windows 10 1703 (build 15063) on, so
it gets true color; an older build gets 256. A console without VT processing
(conhost's legacy console) is refused at `Init`, which says so.

`Init` and `Sync` clear the screen to the terminal's own background.
`EmergencyReset(os.Stdout)` writes to the controlling terminal when stdout is
redirected, so the reset never lands in the program's output; in a browser it
does nothing. It leaves the screen as `Fini` does, erasing nothing, and on Unix
the tty in the mode `Init` found it in. A goroutine of the package's own that
panics resets the same way before the panic ends the program; a panic on a
goroutine of the program's is the program's to recover, or [a guard's](#the-guard)
to clear up after.

### The terminal's own colors

`AskColors` asks a terminal what it draws `AttrFgDefault`, `AttrBgDefault` and the
palette's entries named in, and an `EventColors` says that it answered: `Color` then has
each, so a program knows a light terminal from a dark one.

```go
term.AskColors(terminal.ColorForeground, terminal.ColorBackground, 1, 2)
// at the EventColors
if bg, known := term.Color(terminal.ColorBackground); known && color.Luma(bg) >= 128 {
	...
}
```

- Nothing is sent until a program asks: a question a color (OSC 10, 11 and 4), and a
  request every terminal answers (DA1) behind them, so an ask takes a round trip whether or
  not the terminal has them. One that never answers has it end after two seconds, with none
  known, and an answer that comes behind that is an `EventColors` of its own. No frame and no
  key waits; a `Fini` or `Suspend` meanwhile may, half a second at most.
- A terminal that tells of a change (mode 2031), as of one light for one dark, has the colors
  asked for again, and an `EventColors` follows where one is another. No other says so: a
  program asks again, as when the focus comes back.
- `tmux` answers for the foreground and the background by the terminal it was attached from.
  What each terminal run answers is in
  [doc/window.md](doc/window.md#the-terminals-own-colors).
- A text console, or a program shown no color, is asked nothing and answers at once with none
  known. A window, a page or a phone's view answers at once with what it draws those cells in.

### RGB → 256 mapping

`color.RGBTo256` maps any `RGB` to the xterm-256 cube or ramp entry nearest it
in CIELAB, through a 6-bit-quantized table (256 KB) built into the binary: each
cell's conversion is a single array load, and a start builds nothing. A browser
build, which draws in truecolor, carries no table, nor one built with
`-tags color_nolut256`: there a conversion searches the palette, microseconds a
call.
Applications targeting 256-color terminals can render in RGB throughout;
degradation is automatic.

Palette helpers: `Cube256(r,g,b)` / `CubeRGB256(idx)` for 6×6×6 cube math,
`Gray256(step)` for the grayscale ramp, plus named constants (`P256Amber`,
`P256SteelBlue`, ...) and named true color values (`Amber`, `Gunmetal`,
`Obsidian`, ...), all in `github.com/lixenwraith/color`.

Compositing on `RGB` (`Blend`, `Add`, `Screen`, `Overlay`, `SoftLight`, `Max`,
`Scale`, `Grayscale`, `Lerp`), branch-free or LUT-backed for per-cell use at
frame rate, is `color`'s too: its README has each.

## Input

`PollEvent()` blocks on a unified channel. `Event.Type` values:

- `EventKey` — `Key` for named keys (`KeyEnter`, `KeyUp`, `KeyCtrlC`, ...),
  `Key == KeyRune` with `Rune` set for printable input, `Modifiers` bitmask
  (`ModShift`, `ModAlt`, `ModCtrl`), `Action` (`KeyPress`, and `KeyRepeat` and
  `KeyRelease` while releases are reported; see below); asked for, each key in
  full, [below](#keys-in-full)
- `EventMouse` — 0-indexed `MouseX/Y`, `MouseBtn` (the three buttons, the
  wheel's four directions, back and forward), `MouseAction`
  (press/release/move/drag; a wheel step is a press with no release),
  modifiers. Enable via `SetMouseMode(MouseModeClick | MouseModeDrag)`; SGR
  protocol only. A modifier pressed or let go while a button is held is a drag
  where the pointer is, so a drop that copies with Ctrl follows the key before
  the pointer moves: in a window, and in a terminal whose key protocol reports
  releases (below); a legacy terminal sends nothing for a lone modifier.
- `EventMouseLeave` — the pointer left the window, and is over none of its cells. A
  window posts it while `MouseModeMotion` is on, once no button is held, as a drag is
  followed past the edge; the pointer's next move back in is reported whatever its cell.
  In a terminal, on a page and in a phone's view nothing says so: the pointer is where
  it was last reported until the next event.
- `EventResize` — new `Width`/`Height`
- `EventPaste` — `Text` holds a whole paste, as sent, control characters
  included. Enable via `SetPasteMode(true)` (bracketed paste); off, a paste
  arrives as keys, its newlines pressing Enter.
- `EventKeyReport` — the outcome of a `SetKeyReport` ask: `Report` and `Source`
- `EventFocus` — `Focused`: the screen gained or lost focus. Enable via
  `SetFocusMode(true)`, whatever the keys report; a terminal without focus
  reports sends none, of the hosts only a window does, and nothing says which
  holds before the first.
- `EventError` — the terminal is gone, `Err` saying why: its input ended or a write to
  it failed. It comes once. No frame is written after it, and every later poll is an
  `EventClosed`.
- `EventClosed` — a window's close button was pressed, the program was sent SIGTERM or
  SIGHUP on Unix, or its console was closed on Windows; and what every poll of a
  finished terminal returns. The program ends by it, `Fini` restoring the
  terminal. A second such signal that finds the event unread, as where a
  program polls nothing, resets the terminal and ends the program as the signal
  would have; one the program was started ignoring stays ignored. A Windows
  console closes once, and the system ends a program still running 5 seconds
  after. `SetSignalMode(false)`, before `Init` or after, leaves the signals to
  a program that takes them itself.
- `EventGuardLost` — [the guard](#the-guard) ended ahead of the program, `Err` saying how
- `EventColors` — [the terminal's own colors](#the-terminals-own-colors) that `AskColors`
  asked for are answered, or one of them is another now

How input is read:

- A standalone ESC press is told from an escape sequence by input pausing after
  it: 10 ms where the terminal answers at once, and behind a slow link the round
  trip and 10 ms more, up to 100 ms, so a sequence the link cut after its ESC still
  reads as its key. The round trip is what a terminal that had been quiet answers
  its last frames in, so a program that draws without a pause keeps the 10 ms
  ([doc/pacing.md](doc/pacing.md#a-lone-esc)). The key protocol sends no lone ESC
  for a key, so under it there is no such wait. ESC ESC is Alt+Escape alone,
  Escape before a paste, a mouse report or an answer of the terminal's, and Alt
  with the key that follows otherwise (rxvt's Alt+arrows).
- Otherwise the reader waits on input with no limit, so an idle terminal takes
  no wakeups, and only a lone ESC, a paste, a key protocol exchange or keys held
  on a console bound the wait. On Linux and FreeBSD the wait is Go's poller's,
  on the terminal's input alone, so no thread blocks in a system call and input
  costs the runtime no wakeups of its own
  ([doc/pacing.md](doc/pacing.md#reading-the-answers)). On other Unix systems
  the read polls the terminal beside a pipe that `Wake` writes to. On Windows
  it waits on the console's input beside an event that `Wake` sets, and takes
  the input as records, a VT sequence's UTF-16 units one each: a key that types
  nothing never holds it, and no code page reads the keys.
- Once a program asked for [the terminal's own colors](#the-terminals-own-colors), an
  `ESC ]` may begin an answer. Alt+] alone, the same two bytes, is then a key after the wait
  of a standalone ESC, 10 ms at hand and 100 behind a slow link at most, and with anything
  behind it that no answer has, at once. The key protocol sends Alt+] otherwise, and there
  it waits for nothing. An answer is 64 bytes at most, and one that does not end is given up:
  what is typed behind it is keys, at once or after that same wait, and in two seconds it is
  dropped by itself.
- Partial UTF-8 and escape sequences at read boundaries are reassembled in a
  persistent buffer.
- With paste mode off, a paste marker is not a paste. A paste whose end marker
  never arrives ends once input pauses for a second, so what follows a paste
  that stalls that long arrives as keys.
- `PostEvent` injects synthetic events, as for the clean shutdown of a blocked
  `PollEvent`.

On Windows the console is read as VT input, so a mouse report arrives only if
the console host passes the request for reports on to the terminal: Windows
Terminal's does, and Windows 10's own ConPTY, which Alacritty uses unless a
`conpty.dll` and `OpenConsole.exe` from Windows Terminal lie beside it, is
reported not to.

A redirected stdin or stdout is replaced by the terminal itself, `/dev/tty`
on Unix and `CONIN$` or `CONOUT$` on Windows, so `app > out.toml` and
`cmd | app` keep both as data while the application draws and reads keys on
the terminal. Windows needs one of stdin, stdout and stderr left on the
console to know it is the one the user sees: with all three redirected
(mintty without ConPTY) the process's console is a hidden one, and `Init`
refuses it. A resize on Windows arrives with the console's size record, which
the reader takes among the keys. `Init` sets the console's output code page to
UTF-8, and `Fini` and `EmergencyReset` put back the modes and the code page
`Init` found. Ctrl+Break is a signal no console mode turns off: it ends a
program that does not take `os.Interrupt`, the console left as it was.

`Suspend` is a program's Ctrl+Z, a raw terminal sending the key rather than
the signal: the screen goes back as `Fini` leaves it, the process stops until
its shell continues it (`fg`), and the screen and its modes come back with the
next frame drawn whole and the size read again. It refuses, saying why, where no
shell could continue the process: stops ignored, the process leading its
session (run with `exec`, or as a terminal's own command), its parent gone or
in another session; and while a console's keyboard is raw.

### Sending input

A program that is a terminal to another, an emulator or a multiplexer with a
child on a pseudo-terminal, sends that child its input as a terminal would:

- `AppendKey` appends a key event's bytes for the modes the child set
  (`KeyModes`): the cursor keys' and the keypad's application modes, and the key
  protocol's flags, zero for a legacy terminal's bytes. It takes a key as a
  legacy terminal sends it, which goes as it always has, or a key in full: under
  the protocol with its code, its shifted and base-layout keys and its text as
  the flags ask, every modifier, the keypad's own codes and, with every key
  coded, a lone modifier; in a legacy terminal's bytes its text, or with Ctrl
  the control byte of its character, else of its base-layout key (Ctrl+С on a
  Cyrillic layout is 0x03), else the character, Alt as ESC, the keypad in SS3 in
  application mode. It sends nothing for what the modes cannot say, a release
  without the protocol's event types among them, and leaves out of a legacy
  terminal's bytes what they cannot carry: Super, Hyper and Meta, a lone
  modifier, F13 and up, a media key.
- `AppendMouse` appends a pointer event as `MouseEncodingSGR` or
  `MouseEncodingX10`; which events the child asked for is the program's to
  decide.
- `AppendPaste` appends a paste, between the paste's marks with every end mark
  in the text taken out, or typed, each line ended as Enter ends it; and
  `AppendFocus` a focus report.

Input parsing reads back what they append as the event sent.

### Key releases

A terminal reports presses: a key held down arrives as more presses at the
keyboard's repeat rate, and nothing says when it comes up. A program that needs
holds, as a game does, asks for releases:

```go
term.SetKeyReport(terminal.KeyReportReleases, terminal.KeySourceConsole|terminal.KeySourceProtocol)
```

The ask returns at once. An `EventKeyReport` follows with what the terminal
reports now (`Report`) and where releases come from (`Source`), so a program
learns the outcome of every ask and can fall back, to taps for one, where there
are none. `SetKeyReport(terminal.KeyReportPresses, 0)` gives the source back.
Until a program asks for releases, nothing is sent to the terminal or switched,
and every key event is a press.

While releases are reported:

- Each key event carries its `Action`: `KeyPress`, `KeyRepeat` while held, and
  `KeyRelease`. A release carries what its press carried, paired by physical
  key, so letting go of Shift first still releases `'A'`, not `'a'`.
- A key event the terminal names no physical key for (text from an input
  method, a key its protocol leaves out) can't be held: its release follows
  at once.
- Every hold ends. Focus leaving, the console switching away, a change of
  source and `Fini` release the keys held with `Lost` set, since their own
  releases won't arrive. A press of a key already held means its release was
  lost (a terminal's own mode can swallow one): the old hold ends, `Lost`,
  before the new press.

Releases come from the first of these sources a program allows that the
terminal has:

- `KeySourceConsole`: the kernel console's own keyboard, switched to raw
  keycodes without root, on a Linux VT or FreeBSD's vt(4), under
  [a guard](#the-guard), which the first ask starts. Never over ssh, and from a C
  shared library or archive only once `Guard` was given a command.
- `KeySourceProtocol`: the terminal's key event protocol, CSI u with event
  types, asked of the terminal and never guessed from `TERM`. Alacritty 0.13
  and later is the reference; it works over ssh, and not through tmux, screen
  or mosh.
- `KeySourceHost`: a window, a page or a view, from its platform's own key
  events.

[doc/key-releases.md](doc/key-releases.md) has what each source types and
leaves out, how a console's keyboard is given back when the program dies, and
`KeyHolds`, the pairing on its own.

### Keys in full

A terminal reports a key as a legacy terminal sends it: Shift goes into the
character, Ctrl with a letter is its control key (Ctrl+Shift+T reads as Ctrl+T),
Ctrl with a character that has no control byte (Ctrl+1) is lost but from the key
protocol, Super and the locks are never reported, and the keypad is its
main-block twin. A program that binds chords, or sends what was pressed on to a
child, asks for each key in full, with releases or without:

```go
term.SetKeyReport(terminal.KeyReportFull|terminal.KeyReportReleases,
	terminal.KeySourceConsole|terminal.KeySourceProtocol|terminal.KeySourceHost)
```

The answer's `Report` has `KeyReportFull`, which is granted whatever the
terminal: a source in `allow` it has fills it with all it knows, taken for keys
in full as for releases, and with none keys come from the terminal's bytes as
far as they say (0x02 is `b` with Ctrl, `A` is `a` with Shift). `Source` names
where keys come from, zero for the terminal's bytes. Each key event in full has
`KeyReportFull` in its `Report`, and:

- `Key`: `KeyRune` for a key that types a character, else the key: also the
  keypad's (`KeyKP0` to `KeyKPBegin`), `KeyF13` to `KeyF35`, the modifier keys
  (`KeyLeftShift` to `KeyRightMeta`, `KeyISOLevel3Shift`, `KeyISOLevel5Shift`),
  the locks, `KeyPrintScreen`, `KeyPause`, `KeyMenu` and the media keys, each
  named for settings (`kp_1`, `f13`, `left_shift`, `media_play`). Never a key as
  a legacy terminal folds it (`KeyBacktab`, `KeyCtrlA` to `KeyCtrlUnderscore`).
- `Rune`: the key's character unshifted, `c` for Ctrl+Shift+C and `1` for `!`;
  0 for text no key types, an input method's.
- `Shifted`: what the key types with Shift, while Shift is held, and `Base` the
  key in the base layout (US) where it is not `Rune`, the `c` beneath a
  Cyrillic `с`; 0 where the source cannot say.
- `Text`: what the key types, "" for none (Enter, Ctrl+C).
- `Modifiers`: every modifier held, `ModSuper`, `ModHyper` and `ModMeta` too,
  and `ModCapsLock` and `ModNumLock` while those are on, which a chord matched
  by its modifiers masks.

A program that reads its keys from settings asks for the folds rather than list them:

- `UnfoldKey(ev)` is a key as a legacy terminal sends it, in full: `KeyCtrlB` is `b`
  with `ModCtrl`, `KeyBacktab` is `KeyTab` with `ModShift`, `B` is `b` with it. A key
  in full is left as it is.
- `KeypadTwin(k)` is a keypad key on the main block: `KeyEnter` for `KeyKPEnter`,
  `KeyRune` and `1` for `KeyKP1`, and `KeyNone` for `KeyKPBegin`, which has no twin.
- `LoneKey(k)` is whether `k` is a modifier or a lock, no chord by itself.

What each source knows of a key differs, as
[doc/key-releases.md](doc/key-releases.md#keys-in-full) has it: a page and a
phone's view have no layout to look beneath Shift, so they name a character
typed with Shift by its base-layout key, a letter by its lower case. At every
level a modifier pressed or let go with a mouse button held is a drag in place
where one is reported, as above, and a page, a view and a window keep their own
chords (zoom, paste, fullscreen), a window but for those its `Config` turns off.

## The guard

A program killed outright, or ended by a panic on a goroutine of its own, runs neither
`Fini` nor a recovery: its shell is left raw with no echo, in the alternate screen, the
pointer's and the keys' reports on. A guard, a second process, gives the terminal back:

```go
term := terminal.New()
if err := terminal.Guard(term); err != nil {
    // none here: on macOS or Windows, or over a backend of the program's own
}
```

- Whatever ends the program, the terminal has the termios `Init` found, every mode the
  package set off, its own title, and the main screen with the cursor shown. A panic's
  text is on it, less its control characters and up to 16 KB.
- `Guard` is asked before `Init` or after, on Linux and FreeBSD. Over a window, a page or
  a view, which go with their program, it does nothing. A program that asks for none
  starts none and pays nothing, but on a console whose keyboard goes raw, which never
  does without one.
- A guard that ends first is an `EventGuardLost`. The program goes on without one, and may
  ask again.
- The start of a program takes 0.4 ms longer, and the guard 1 MB of memory of its own. It
  sleeps but for the calls that set a mode: the pointer's, paste, focus and key reports,
  the first title and link, a cursor's shape and color, `Suspend`. No frame tells it anything, and a
  dying program never waits for it.
- It is the program's own binary, run again and turned aside in this package's `init`. The
  `init` functions of packages initialized ahead of this one, a program's own among them,
  run in the guard too: keep side effects out of them, a file written or a port opened.
  `Guard(term, "/usr/libexec/app-guard")` runs another binary that links the package
  instead, by its absolute path.
- While the terminal is the program's, a stderr that is that terminal goes nowhere, so a
  panic's bytes never reach it raw: what a program logs there is lost, as it was on the
  alternate screen. `Fini`, `Suspend` and `EmergencyReset` put it back, and one redirected
  to a file has a panic's text as ever.
- The guard takes `debug.SetCrashOutput` as it starts, in `Init` or in a `Guard` after it.
  A program that sets its own later has the text of a panic there, and none on the screen.
- FreeBSD names a process after its file, so there the binary runs from a link in a
  directory made for it under `$TMPDIR`, or from a copy where that is another file system.
  It is there as long as the terminal is the program's, for another guard to run from where
  one is lost after an upgrade. A copy takes as much room as the binary meanwhile: of the
  disk, or of memory where that file system is in memory. A link takes none. Where neither
  can be run (`noexec`, no room) the guard has the program's name, and a `pkill -9` by that
  name ends both, the terminal left as it is.

[doc/guard.md](doc/guard.md) has what the guard is and checks, and how often it comes too
late.

## Browser

Built for js/wasm, a program runs in a Worker of a web page, which draws its
cells on a canvas (WebGL, or 2D without it) and reports keys, text, the pointer
and its size as the events a terminal would. The page's scripts are in
[`web/`](web/README.md), with a minimal page any program runs in, how to build
one, and the script API a page of one's own is written against.

WASI (`GOOS=wasip1`) is no target: it has no terminal to drive, and a browser
runs the program as `js/wasm`, its frames handed by the Worker to the page's
script, which draws them, rather than as a module a page calls into.

- `terminal.New()` returns a Terminal whose `Init` opens the page and whose color
  mode is true color whatever was asked; `Init` fails where there is no page, as
  under Node. Until a page opens, it answers as a tty's before `Init`: the page's
  grid, 80x24 with none, and no draw. `WindowSize` reports the page's grid.
- `OpenPage(PageConfig)` is for a program that wants more of its page: a web
  font handed over as bytes (`Font`; `atlas.HackWeb()` is one), the cell it
  opens at and the range a zoom keeps to (`Cell`, `CellLeast`, `CellMost`,
  `CellStep`; each 0 for the page's own: a 16 px cell unless its script names
  another, 4 to 40 in steps of 0.5), and the rows of a bar at the grid's foot
  that a finger still presses with the pointer off (`BarRows`). With `Face`,
  `glyph.NewTextures(atlas.Hack())` for one, the page shows a glyph as a window does,
  drawn by the program at the pixels the page's cell takes, and with its fonts what that
  face has not. The `*Page` is
  a `Host`, for `NewWithHost`; it also reports the rows a soft keyboard hides
  (`Covered`) and the zoom the user left (`Cell`).
- A program's own messages go to its page's script with `PagePost(kind, fields)`
  (`PageBytes` for a byte slice) and come from it through `page.Handle(kind,
  fn)`. `PageHas` asks what that script handles, `PageKept` and `PageKeep` read
  and hand over a document the page keeps between visits, and `PageHidden` reports
  a page nobody sees.

## Sub-packages

- [`tui`](tui/README.md) — immediate-mode widget toolkit (regions, layout,
  widgets, scroll/editor state) built on the cell buffer model.
- [`canvas`](canvas/README.md) — drawing below the size of a cell on a `tui`
  region: half-block pixels, braille dots, and a layer of light that adds up.
- [`fx`](fx/README.md) — a picture made in light: an unbounded buffer cast a
  pixel at a time in bands over the cores, lines, flares, smoke and spheres
  drawn over it by depth, and the finishes (glow, blur, fringe, dither,
  vignette) and the tone that make half blocks of it. A game's renderer.
- [`inline`](inline/README.md) — styled text and in-place progress in the
  scrollback, for a CLI tool that does not own the screen.
- [`glyph`](glyph/README.md) — for a host that draws cells itself: a font of
  outlines, with a bold and italics or without, drawn in a cell of any size with its
  strokes on whole pixels and its edges in shades, the software raster that draws a
  grid with one, and the font at a size as a texture with the frames encoded for it.
  Its README lays out the font file, how a glyph is drawn, the texture, the frames and
  the lines.
- `atlas` — Hack as such a font, regular alone (`Hack`, for a window's `Config.Font`, a
  view's or a page's `Face`, 270 KB) or with its bold, italic and bold
  italic (`HackFamily`, 360 KB more), and as a web font (`HackWeb`, for
  `PageConfig.Font`). What Hack lacks is DejaVu Sans Mono's: 1,669 signs, dingbats and
  letters of one column, as ❤ ☀ ✔ ➜. The application imports it and hands the face to
  its renderer, and no renderer imports it, so a binary embeds only what it names.
  They come under the MIT, Bitstream Vera and Arev licenses:
  [`atlas/LICENSE`](atlas/LICENSE) travels with any binary that embeds the face.
  [`tool/font-atlas`](tool/font-atlas/README.md) regenerates its files.
- `android` — the Go half of an Android view, with no binding of its own. A
  `View` is a `Host`: the view's pixels are its grid, its keys, touches and text
  are `Event`s, and a pinch is a zoom, which refits the grid. The drawer is the
  application's, in Java or Kotlin: on its own thread it takes the texture of the
  cell's size (`Atlas`, then `AtlasChanged` before each `Take`, which hands over the
  next size's once a zoom came to it and the program drew the zoomed grid,
  so the drawer repaints once) and paints the frames from it, both as
  [`glyph/README.md`](glyph/README.md) lays them out. A frame that is the first to name a
  glyph has its slot behind it, for the drawer to take into its texture; any other has
  nothing there. `Resize` comes first, before the program
  reads `Size` or a finger lands.
- `window` — a desktop window as a `Host`, in a nested module,
  `github.com/lixenwraith/terminal/window`, so the root keeps its imports. On
  Linux and FreeBSD a GPU draws the cells in a shader, through EGL and GLES 2
  or desktop OpenGL, pixel for pixel as `glyph.Raster` would, its textures
  taking the rows of cells a frame changed and the glyphs it brought, and a frame
  that changed none not drawn again; where GL draws on the CPU or not at all, the
  raster draws the window's own cell and the X server copies the rows a frame changed and
  moves the ones that scrolled, or it draws in memory a Wayland compositor reads
  ([doc/window.md](doc/window.md)); on
  Windows GDI does, in its own byte order. Each draws at the cell's own size, so a
  display at 125 or 150 % filters nothing on the way.
  [In a desktop window](#in-a-desktop-window) builds it.
- [`capi`](capi/README.md) — liblxt, the Terminal as a C library for C, C++,
  Rust and any language with a C FFI, a frame one call over the caller's cells:
  `lxt.h`, `lxt.hpp` for C++20, the Rust crates, the Python package and the one
  for Node, Bun and Deno, in a nested module built with cgo, so the root keeps
  its imports. A release carries it built for Linux, FreeBSD, macOS, Windows
  and Android.
