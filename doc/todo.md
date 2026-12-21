# TODO

Each item states what is owed and the smallest thing that would close it. Delete
an item when it lands; this file is not a changelog.

Priorities: P1 is wanted next, P2 is convenient follow-up, P3 is an idea.

## Run each host on the real thing

- Priority: P1
- Affected files: `web/page.js`, `web/extra.js`, `page_js.go`, `window/`,
  `android/`

Each host that draws was run without its real hardware:

- The page: headless Chromium, and Firefox on Xvfb, its WebGL Mesa's software
  GL, a context lost and restored (`WEBGL_lose_context`); `extra.js` headless in
  both. Not run: Safari, iOS (the 4096 px a canvas holds, which `MASK_MOST`
  rests on, is from memory), a real soft keyboard, a real pinch, an input
  method's composition, a GPU that holds textures under 4096 px or has no
  `highp` in a fragment shader, and the menu `extra.js` opens as a browser shows
  it, on Windows (where it opens at the release) and macOS (with Cmd+C).
- The window on X11: Xvfb with Mesa's software GL, through GLES 2 and through
  desktop OpenGL (glvnd's `libOpenGL.so.0`, a Steam Linux Runtime 4 tree), under
  openbox: `Maximized`, `Fullscreen`, `Scale` 2 and a zoom across the strikes;
  the server's copy under openbox and over `ssh -X` on one machine. Not run: a
  GPU, a vendor's `libOpenGL.so.0`, FreeBSD, `ssh -X` over a real link, a server
  of the other byte order, a visual with red in the low byte.
- The Android view: its tests. A strike swap under a drawer's own thread needs an
  app on a device.

Closes with one run of `cmd/example-tui`'s page in Safari and on a phone, its
`extra.js` menu and copy tried on Windows and macOS, and of a program in the
window on a desktop with a GPU and on FreeBSD, zoomed across the strikes, and
over `ssh -X` from a machine with no GPU; what a run finds becomes its own item.

## liblxt has no key names, and Rust's paste is lossy

- Priority: P3
- Affected files: `capi/lxt.h`, `capi/lxt.hpp`, `capi/rust/lxt/src/lib.rs`

`KeyName` has no call in the C ABI, so lxt-play in C, C++ and Rust each carries
the names `keynames.go` holds; `lxt.hpp` leaves `lxt_emergency_reset` and
`lxt_abi` to `lxt.h`. The `lxt` crate's `Event::Paste` is a `String` made with
`from_utf8_lossy`: 7 bytes pasted, 3 not UTF-8, read as 13. Closes with
`lxt_key_name` (or the names in the generated block), the two calls in
`lxt.hpp`, and the paste's bytes as sent in Rust, at the next minor.

## Python and JavaScript packages

- Priority: P1
- Affected files: `capi/` (calls for text and fill), `web/`, packages beside
  `capi/rust/`

The shared library loads in Python and Node as it is; each runtime owes its own:

- Python: a cffi ABI-mode module, wheels `py3-none-<platform>` from the release
  archives, a frame as a numpy-optional view of the 12-byte cell, asyncio through
  `lxt_ready`; a finalizer that takes a forked child's `LXT_EFORK` as nothing to
  finish, and Ctrl+C a key, not `KeyboardInterrupt`.
- Node: an N-API addon prebuilt per platform under `optionalDependencies`, events
  through `uv_poll` on `lxt_ready`, never a blocking poll on the loop; libuv's and
  V8's signal handlers lack `SA_ONSTACK`, which 30,000 SIGWINCH did not turn into
  a crash under Bun. Bun's `bun:ffi` and Deno's `Deno.dlopen` load it as it is.
- Both: calls that write text and fill a region of the caller's cells
  (`tui.Region`), since a cell written from an interpreter costs more than the
  frame.
- A browser: no liblxt, the drawer being JavaScript already: `web/page.js` as a
  package with a `RuneFrame` encoder in JavaScript, for a page that runs no Go.

Closes with a wheel and an addon for each tier-1 target, each drawing and closing
a session from its event loop, and the page package drawing a frame it encoded.

## liblxt on musl and on freebsd-arm64

- Priority: P3, after Go's
- Affected files: `.github/workflows/capi.yml`, `capi/release.sh`,
  `capi/README.md`

Go's library start (`_rt0_amd64_lib`) takes `argc` and `argv` from its
constructor's arguments, which musl does not pass: on Alpine every call into Go
crashes in `runtime.sysargs`. Go builds no `c-archive` or `c-shared` for
`freebsd/arm64`. Closes with a Go release that does either, and a job for each.

## The Rust crates on crates.io

- Priority: P2
- Affected files: `capi/rust/lxt-sys/build.rs`, `.github/workflows/capi.yml`

`lxt-sys` links `LXT_LIB_DIR` or builds liblxt from the checkout's `capi/`: a
crate from crates.io has no checkout, and an MSVC target needs `LXT_LIB_DIR`
always. Closes with `build.rs` fetching the release archive of its version,
checked against a SHA-256 the crate pins, and the release workflow publishing
both crates with a `CARGO_REGISTRY_TOKEN` secret.

## A console source for a library

- Priority: P3
- Affected files: `keyguard.go`, `capi/`

A library runs no console guard, its binary being the program that loaded it, so
a C program on a Linux VT or FreeBSD's vt(4) takes key releases from the protocol
alone. Closes with a `console-guard` command, the root package and nothing else,
in the release archives, and a call that names its path for the guard.

## liblxt has no termbench row

- Priority: P3
- Affected files: `termbench/native/`, `capi/`

A prototype of the C ABI took a Go `Flush`'s time a frame, within noise, and
40 ns a call from C; termbench has no row for it, since the library writes with
its own system calls, past the `write` the harness interposes. Closes with a call
that opens a Terminal over a descriptor (the harness's sink, a pty, an ssh
channel) and a row over it.

## Run the Windows window on Windows 10 and arm64

- Priority: P3
- Affected files: `window/window_windows.go`, `window/keys_windows.go`

Run under Wine 9.0 on Xvfb and on Windows 11 on amd64: its tests,
`BenchmarkPresent` and a program in it, a border dragged under Windows' own size
loop. Not run: Windows 10, arm64, a DPI change between monitors, an input
method, dead keys and left Ctrl+Alt as Windows delivers them, a touch screen, a
high-refresh display. Closes with `go test -v ./...` in `window\` and a program
zoomed across the strikes on Windows 10 and 11, amd64 and arm64; what a run
finds becomes its own item.

## The Windows window's copy is not measured on Windows

- Priority: P3
- Affected files: `window/window_windows.go` (`draw`, `recell`)

On Windows 11 (`go test -run '^$' -bench Present -benchtime 100x .`) a present
took 16.4 to 18.7 ms at 1920x1080 and 33.6 to 40.9 ms at 3840x2160, the copy
about 15 ms of a 1080p frame, while `StretchDIBits` converted each pixel of an
RGBA frame named by color masks, which under Wine was most of the copy. Closes
with that benchmark on Windows 10 and 11, the frame now in GDI's own order;
should the copy still take most of a frame, a GPU present measured by it:
Direct3D 11, which has WARP where there is no GPU, before WGL, which has only
Microsoft's GL 1.1 there.

## `tui`'s primitives cut with '…' in every theme

- Priority: P3
- Affected files: `tui/render.go` (`TextFit`, `Number`), `tui/border.go`
  (`Divider`), `tui/keyvalue.go`, `tui/text.go`, `tui/sparkline.go`,
  `tui/progress_overlay.go`

A widget cuts with its theme's `Glyphs.Cut`. `TextFit`, `Number`, `Divider`,
`KeyValueColumn` and the `Truncate` functions take a `Style` and no theme, so
they cut with '…'; a sparkline's eighth blocks, and an overlay's spinner and
bar where the app names a set, are Unicode in every theme. An app on a text
console rewrites those cells still. Closes with the cut and the blocks reaching
each of them from a `Glyphs`.

## Only a page's mouse selects text

- Priority: P3
- Affected files: `web/extra.js`, `window/`, `android/`

`extra.js` lets a mouse on a page select the screen's text and copy it. A finger
selects nothing there, and a window or a phone's view has no selection: a
program in a window selects for itself and calls `Copy`, which on X11 refuses a
text past one request of the server's, 16 MB where it takes big ones. Closes,
once a program wants it, with the window selecting as the page does, a copy of
any length sent in pieces (INCR), then a finger's selection.

## A page and a phone's view post no focus event

- Priority: P2
- Affected files: `page_js.go`, `web/page.js`, `android/input.go`

`SetFocusMode` passes on a host's `EventFocus`, and of the hosts only a window
posts one. A page and a view end their holds as focus leaves and say nothing of
it. A page's `blur` also comes when the page moves focus off its own input and
back within one tap, which is no loss, and a view has no call for focus coming
back.

Closes with both posting `EventFocus` where focus leaves the program, and where
it comes back.

## Neovim's terminal confirms key flags it does not act on

- Priority: P3
- Affected files: `keyprotocol.go`

Neovim's terminal (0.11.7, 0.12.6) answers `CSI ? u` with every flag pushed and
acts on `disambiguate` alone, so `protoNeed` is met and a program in it is told
`KeySourceProtocol` with releases where every key taps. Closes with Neovim
answering the flags it implements, reported upstream; failing that, the
protocol declined where `$NVIM` is set, which goes by the environment where the
module goes by answers, and costs a terminal started from Neovim its releases.
The report and that trade are the owner's to make. Whether a newer Neovim still
answers so shows in one run of `cmd/example-keys` in its `:terminal`: releases
from the protocol, and a held key that taps.

## The Windows window's icon is the system's

- Priority: P3
- Affected files: `window/window_windows.go` (`register`), `window/window.go`
  (`Config`)

The class has no icon, so the title bar, the taskbar and Alt+Tab show the
default one whatever icon the executable carries. Closes with the executable's
first icon resource loaded for the class, or a `Config` field.

## The Windows window's mouse and sizing have no test

- Priority: P3
- Affected files: `window/window_windows_test.go`

Its key messages have one (`TestAKeyMessageReportsWhatATerminalReports`), and
its buttons one as focus leaves (`TestAButtonHeldAsFocusLeavesIsLetGo`); its X
buttons, wheel steps and `WM_SIZING` snap were checked by hand under Wine.
Closes with the same kind of test: messages handed to `handle`, the events read
back.

## One frame in flight has no test

- Priority: P3
- Affected files: `page_js.go` (`present`), `page_js_test.go`

A `Page` hands the page one frame and the next only once `drawn` answers it; a
simulated run showed it and no test holds it. Closes with the fake worker of
`page_js_test.go` failing on a second frame before its `drawn`.

## The page's mask upload is not measured

- Priority: P3
- Affected files: `web/page.js` (`Drawer.rasterize`)

A frame that brings a rune the page has not drawn uploads the whole glyph mask
again, up to 4096 px a side. Closes with the upload timed on a frame of new
runes at the largest mask; if it shows, `texSubImage2D` of the rows that gained
slots.

## An unchanged frame is copied whole on Windows

- Priority: P2
- Affected files: `window/window_windows.go` (`relay`, `present`, `draw`)

On X11 a frame takes the rows of cells it changed to the texture, and one that
changed none is not drawn; on Windows every frame posted invalidates the whole
window and `StretchDIBits` copies the whole raster, 0.8 ms at 1080p and 3.2 at
4K under Wine. Closes with `InvalidateRect` given `Raster.Changed`'s rows and
the paint copying its update rectangle alone, measured under Wine and on Windows.

## Frames to a Windows console are not paced

- Priority: P3
- Affected files: `backend_windows.go`, `pace.go`

Frames are paced where the backend names the key protocol's source, a Unix tty;
the Windows backend names none, so a slow ssh link to a Windows host (OpenSSH
over ConPTY) queues seconds of frames as before. Closes with ConPTY's answer to
DSR 5 read off the console's input, the source named, and a run behind a slow link.

## Pacing leaves a full link idle in part on a game's frames

- Priority: P3
- Affected files: `pace.go`

Behind a 2 Mb link, frames of a game, 1 to 30 KB each, kept it 94 % busy paced
where plasma or a full background keeps it full; a slow-state room of 20 to 60
ms more did not move it. Closes with where the idle time falls, and a limit that
keeps such a link full at no cost in latency.

## Benchmark `glyph` on Hack

- Priority: P3
- Affected files: `atlas/atlas_test.go`, `glyph/atlas.go` (`Texture.Slot`)

`BenchmarkRasterFlush` draws a packed fixture of 300 glyphs: a test in package
`glyph` cannot import `atlas`, which imports it. A glyph is found by binary
search, which over Hack's 1,799 runes takes 45 to 75 ns for a rune out of order
where the map it replaced took 7; a whole cell frame on a phone is not
measured. Closes with a benchmark of a whole `Texture.Frame` on `atlas.Hack()`
in `atlas`'s tests, and a map in `Texture` if the search shows there.

## Nerd Fonts icon sets

- Priority: P3, after the owner's review
- Affected files: `tool/font-atlas/font-atlas.py`, `atlas/`, `glyph/atlas.go`
  (`Texture`)

The face is Hack's own glyphs, its seven Powerline ones among them; no Nerd Fonts
icon set is baked. Three things stand in the way: each set comes under a license
of its own, which the owner has not reviewed; the icons read poorly as one-bit
glyphs in a 12x24 cell, and worse below; and a set is thousands of glyphs, where
a strike's texture holds a slot for every glyph of its font, so a bitmap host
would need slots made as frames bring runes, as the page's mask makes them.
Closes with the review, then one set baked as a font file of its own and judged
from `dump`, and slots on demand only if it stays.

## Input waits in poll(2) on macOS

- Priority: P3
- Affected files: `polled_none_unix.go`, `backend_unix.go`

On Linux and FreeBSD the reader waits in Go's poller; on macOS and the other
BSDs it blocks in poll(2), so each key and each answer of a paced terminal costs
the runtime's monitor thread its wakeups there
([pacing.md](pacing.md#reading-the-answers)). Nothing was run on any of them.

Closes with FreeBSD's `openPolled` built and run on macOS, where kqueue is said
to wait poorly on a terminal, and `backend_unix_test.go`'s tests passing there.

## liblxt has no `lxt_waits`

- Priority: P3
- Affected files: `capi/capi.go`, `capi/lxt.h`, `capi/lxt.hpp`,
  `capi/rust/lxt/src/lib.rs`

`Waits` is in the `Terminal` interface from v0.23.0, and the C ABI has
`lxt_blocked_ns` alone: a C, C++ or Rust program cannot draw only the frames
that go at once.

Closes with `lxt_waits` beside `lxt_blocked_ns`, in the headers and the crate.


## A Terminal's calls race where one ends or stops it

- Priority: P1
- Affected files: `terminal.go` (`Suspend`, `Fini`, `keysRaw`), `window/gl.go`
  (`load`), `capi/capi.go` (`lxtgo_init`, `lxtgo_fini`)

`Suspend` has no state of its own: a frame flushed from another goroutine while
it waits is drawn on the main screen, and on a console the reader can switch the
keyboard raw as the process stops, leaving a shell that reads keycodes. A second
`Fini` returns while the first still restores. Two `window.Open` calls at once
read entry points not yet bound. `lxt_init` from two threads closes one channel
twice, and against `lxt_fini` leaves the terminal raw.

Closes with a suspended state that every drawing call and `keysRaw` honor, a
`Fini` that waits on the first, `load` run once, one lock across `lxt_init` and
`lxt_fini`, and a test that makes the calls from three goroutines over a
recording backend: no frame between the alternate screen left and entered.

## A key is reported as a legacy terminal sends it

- Priority: P1
- Affected files: `key.go`, `input.go`, `keyprotocol.go` (`protoKey`),
  `window/window.go` (`keyEvent`), `pagekeys.go`, `android/input.go`

The protocol's decoder and every host fold a key to what a legacy terminal
sends: Shift goes into the rune, Ctrl with a letter is its control key, Ctrl
with a character that has no control byte is dropped, Super and the locks are
never reported, and a keypad key is its main-block twin. Ctrl+Shift+T reads as
Ctrl+T and Ctrl+1 as nothing, so a program has no such chord, and `AppendKey`
sends a child's terminal the folded key: a keypad key as its twin, no Super, and
under the protocol no key beneath a shifted character but a letter's.

Closes with an event that names the key apart from what it types and carries
every modifier, a report level that asks for it, and `AppendKey` sending it.

## A host draws two styles, one range of rows and no scroll

- Priority: P1
- Affected files: `frames.go` (`CellColors`, `CellFrame`), `glyph/raster.go`,
  `window/ximage.go`, `window/window_windows.go`, `web/page.js`, `android/`

Of the six styles a host draws dim and reverse; the frame record a page and a
view read has no attributes. The raster names the rows a frame changed as one
range, copied full width, and a scrolled screen is drawn and copied whole:
through the X server's copy a frame that changes every cell took 6.1 ms at
1920x1080 and 26.8 ms at 3840x2160.

Closes with underlines drawn in code and strikes for bold and italic, an
attribute word in the frame record, the changed rows as a set, and a scroll
that the raster and the server's copy carry out.

## A cell has no wide rune, strikethrough or underline style

- Priority: P1
- Affected files: `terminal.go` (`Attr`), `output.go`, `tui/style.go`

Four `Attr` bits are free in a cell and two more are `tui`'s marks; a cell an
emulator fills needs five: a wide rune, its spacer, strikethrough and two for an
underline's shape. Closes with `tui`'s marks in a field of its own `Style`, the
five bits with their SGR, a wide rune drawn in two columns under its bit, and a
`RuneWidth` over the tables `CellRune` reads; a cluster as an id in `Rune` past
U+10FFFF, and an underline's color and a link in a plane beside the cells, come
after, the cell staying 12 bytes.

## The Windows console backend has run under Wine alone

- Priority: P2
- Affected files: `backend_windows.go`, `winkeys.go`, `detect_windows_test.go`

Its tests and a session ran under Wine 9.0, whose console sends no VT input and
no close event. Not run on Windows: that a console host queues its VT sequences
as key presses, a UTF-16 unit each, and Ctrl+Space as a press with no character
and no scan code; a size record for each resize of the alternate screen; a
console's close as `EventClosed` inside the system's 5 seconds; Alt with the
number pad on a host from before 2023; liblxt's DLL with `lxt_set_signals`.
Closes with `go test .` run in a console and a session typed in conhost on
Windows 10 and 11, Windows Terminal and OpenSSH's.

## Ctrl+Break ends a Windows program with its console as it was

- Priority: P3
- Affected files: `backend_windows.go` (`closeSignals`)

Ctrl+Break raises `os.Interrupt` whatever the console's modes, and Go's default
ends the program on the alternate screen. Closes with the decision whether the
Terminal takes `os.Interrupt` on Windows as it takes a close, which would take
a generated Ctrl+C too, the SIGINT Unix leaves to the program, and a run on
Windows.

## A lone ESC is Escape after 10 ms, or at any wake

- Priority: P2
- Affected files: `input.go` (`escapeWait`, `readLoop`), `keyprotocol.go`
  (`askKeys`)

An ESC with nothing after it is Escape as soon as a read returns empty: 10 ms
on, or at once when `SetKeyReport` wakes the reader. A sequence a slow link
cuts after its ESC then reads as Escape and the keys `[` and `A`. Closes with a
wake told from a wait that passed, a longer wait, and none while the key
protocol is confirmed, which sends no lone ESC for a key.

## A terminal that is gone is drawn to, and polled, for ever

- Priority: P2
- Affected files: `writer.go` (`drain`), `terminal.go` (`PollEvent`),
  `input.go` (`sendEvent`), `capi/capi.go` (`lxtgo_poll`)

A failed write is dropped and frames go on being rendered, with no event. After
`Fini` a `PollEvent` returns `EventClosed` once and then blocks, where over a
host every poll returns it, and `lxt_poll` with no limit blocks the same way; a
full event queue drops `EventError` and `EventClosed` as it drops keys; `Fini`
on a terminal that hung up still waits half a second for its answers. Closes
with one `EventError` at the first failed write and no frame after it,
`EventClosed` from every poll of a finished terminal, and no wait for answers
once the input has ended.

## A shown cursor follows the frame

- Priority: P2
- Affected files: `output.go` (`flush`), `terminal.go` (`MoveCursor`)

With the cursor shown a frame leaves it after the last cell it drew, and the
move that puts it back is written after the frame's synchronized update; over a
host `MoveCursor` holds from frame to frame. Closes with the Terminal keeping
the cursor's cell and each frame ending there, inside its update.

## A program's own panic restores nothing

- Priority: P2
- Affected files: `keyguard.go`

A panic on a goroutine of the program's ends it with the tty raw and every mode
set: on a pty, seven termios flags and eight screen modes left. Closes with the
guard a console's keyboard has, which restores the termios when its program
dies, offered for any terminal.

## liblxt's calls are not all safe from any thread

- Priority: P2
- Affected files: `capi/capi.go`, `capi/lxt.h`, `capi/README.md`

`lxt_error`'s text is freed by the next call that fails, on any thread. No
length crosses the ABI, so cells short of cols by rows are read past, a fault no
recover catches. A SIGWINCH, SIGTERM or SIGHUP handler a host installs after
`lxt_init` replaces Go's and is dropped at `lxt_fini`. Closes with the text kept until `lxt_free`, a
flush that takes the count, `lxt_resized` for a host that keeps the signal, and
a C test calling from three threads, built plain and with `-race`.

## The console guard starts on a variable alone, and nothing watches it

- Priority: P3
- Affected files: `keyguard.go` (`init`, `startGuard`), `console_freebsd.go`

Any program that links the package runs as a guard, and exits 0, where
`LIXENWRAITH_TERMINAL_GUARD=1` is set, and applies the keyboard mode and termios
its descriptors 3 and 4 hand it. A guard that dies while armed leaves the
keyboard raw with none to restore it; on FreeBSD it has its program's name, so a
kill by name ends both. Closes with a guard that checks its own name and what 3
and 4 are, a program that switches back when its guard ends, and a name of the
guard's own on FreeBSD.

## The encoders send two pointer encodings

- Priority: P3
- Affected files: `encode.go`

`AppendMouse` sends SGR's reports (mode 1006) and X10's three bytes. A program
that asks for UTF-8 coordinates (1005), urxvt's (1015) or SGR in pixels (1016)
is sent neither, and `AppendKey` sends no modifyOtherKeys form. Closes with an
encoding for each a program is found to ask for.

## The diff runs a row at a time

- Priority: P3
- Affected files: `output.go` (`flush`)

`flush` calls `ChangedCells` on each row, so the cells of a row past its last 64
miss the vector kernel: at 240x66 with a fifth of the cells changed the rows
took 11.1 µs and one call over the frame 7.9. Closes with one call a frame and
each row's bits read at its offset.

## The X window wakes ten times a second and ends with its server

- Priority: P3
- Affected files: `window/window_x11.go` (`watch`), `window/gl.go` (`load`)

`watch` polls the X connection every 100 ms to notice `Close`, and no error
handler is set, so a server that goes away ends the process inside Xlib with no
`Fini`. Closes with a pipe polled beside the connection, and an exit handler
(`XSetIOErrorExitHandler`) where libX11 has one, posting `EventClosed`.
