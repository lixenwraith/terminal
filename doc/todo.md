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
  both; its styles and wide runes in Chromium. Not run: Safari and Firefox making a
  bold and an italic of one face, iOS (the 4096 px a canvas holds, which `MASK_MOST`
  rests on, is from memory), a real soft keyboard, a real pinch, an input
  method's composition, a GPU that holds textures under 4096 px or has no
  `highp` in a fragment shader, and the menu `extra.js` opens as a browser shows
  it, on Windows (where it opens at the release) and macOS (with Cmd+C).
- The window on X11: Xvfb with Mesa's software GL, through GLES 2 and through
  desktop OpenGL (glvnd's `libOpenGL.so.0`, a Steam Linux Runtime 4 tree), under
  openbox: `Maximized`, `Fullscreen`, `Scale` 2 and a zoom;
  the server's copy under openbox and over `ssh -X` on one machine; its tests, by
  GL too, on FreeBSD 15.1 in qemu; and on a desktop, a GeForce GTX 1060 by
  NVIDIA's driver under GNOME's XWayland at 1920x1080, through its GLES 2 and
  its desktop OpenGL: the tests that draw, vif zoomed, and alterm's styles and
  cursors, before the font was outlines. Not run: a GPU Mesa drives, an X server with no
  compositor, a 4K display, FreeBSD on a desktop, `ssh -X` over a real link, a
  server of the other byte order, a visual with red in the low byte; `SetCell` and a
  server that goes away on a GPU, and `SetFullscreen` under a manager but openbox.
- The window on Wayland: its tests under sway 1.9 with no screen, pixel for pixel under Hyprland
  0.57.2 in an emulated machine, and on a desktop's Hyprland by its GPU, by hand too. Not run: a
  machine that sleeps, NVIDIA's driver so far as is known, KWin, FreeBSD, two screens of two scales.
- The Android view: its tests, and a Go drawer over its texture. A pinch, each step
  of which is a size of its own, under a drawer's own thread, what it costs there, and the
  styles and a `Take`'s slots as a Java one paints them, need an app on a device.
- The page run by its own script (`program`, `web/frame.js`): under Node against a
  canvas that records its calls, and in headless Chromium by WebGL and in 2D. Not run:
  another browser.

Closes with one run of `cmd/example-tui`'s page in Safari and on a phone, its
`extra.js` menu and copy tried on Windows and macOS, and of a program in the
window on a desktop whose GPU Mesa drives and on FreeBSD, zoomed, and over `ssh -X`
from a machine with no GPU; what a run finds becomes its own item.

## liblxt has no key names, and Rust's paste is lossy

- Priority: P3
- Affected files: `capi/lxt.h`, `capi/lxt.hpp`, `capi/rust/lxt/src/lib.rs`

`KeyName` has no call in the C ABI, so lxt-play in C, C++ and Rust each carries
the names `keynames.go` holds; `lxt.hpp` leaves `lxt_emergency_reset` and
`lxt_abi` to `lxt.h`. The `lxt` crate's `Event::Paste` is a `String` made with
`from_utf8_lossy`: 7 bytes pasted, 3 not UTF-8, read as 13. Closes with
`lxt_key_name` (or the names in the generated block), the two calls in
`lxt.hpp`, and the paste's bytes as sent in Rust, at the next minor.

## The wheels and the npm packages reach no registry

- Priority: P2
- Affected files: `.github/workflows/capi.yml`, `capi/python/wheel.py`,
  `capi/js/package.json`, `web/package.json`

A release drafts them beside the archives and publishes none: `liblxt` for PyPI,
which takes no FreeBSD wheel, and `@lixenwraith/lxt`, its package of each system
and `@lixenwraith/terminal-page` for npm, none of whose names is held yet.
Closes with the names held and the release workflow publishing each.

## A signal listener added late runs on Go's stacks

- Priority: P2
- Affected files: `capi/entry.c`, `capi/js/`, `capi/README.md`

Node, Bun and Deno install signal handlers without `SA_ONSTACK`, which Go gives
only to those it finds as the library loads. The JavaScript packages load it at
their first call, so a listener added before a `Terminal` is made is safe; the
first listener of a signal added after is not: 320 to 27,264 of 30,000 SIGWINCH
and SIGUSR2 at a program drawing frames ended each runtime, in eleven runs of
eleven. A C host that installs a handler late without the flag is as exposed.
Closes with the library keeping such a handler off a goroutine's stack whenever
it was installed (`SA_ONSTACK` given again at `lxt_init` and at a poll, or its
threads' masks), and that flood passed with the listeners added after `lxt_init`.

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
high-refresh display, `SetCell`, `SetFullscreen` and a `Backdrop` as the window
opens but under Wine. Closes with `go test -v ./...` in `window\` and a program
zoomed on Windows 10 and 11, amd64 and arm64; what a run finds becomes its own item.

## The Windows window's copy is not measured on Windows

- Priority: P3
- Affected files: `window/window_windows.go` (`present`, `blit`, `recell`)

On Windows 11 (`go test -run '^$' -bench Present -benchtime 100x .`) a present
took 16.4 to 18.7 ms at 1920x1080 and 33.6 to 40.9 ms at 3840x2160, the copy
about 15 ms of a 1080p frame, while `StretchDIBits` converted each pixel of an
RGBA frame named by color masks, which under Wine was most of the copy. Rows a
frame moved (`ScrollDC`) and its internal paint ran under Wine alone. Closes
with that benchmark and `TestTheWindowShowsTheRastersPixels` on Windows 10 and
11, the rows a frame changed now copied alone and in GDI's own order;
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

## A page and a phone's view post no focus event, nor that a mouse left

- Priority: P2
- Affected files: `page_js.go`, `web/page.js`, `android/input.go`

`SetFocusMode` passes on a host's `EventFocus`, and of the hosts only a window
posts one. A page and a view end their holds as focus leaves and say nothing of
it. A page's `blur` also comes when the page moves focus off its own input and
back within one tap, which is no loss, and a view has no call for focus coming
back.

A mouse that leaves either is reported no more and nothing says so, where a window
posts `EventMouseLeave`.

Closes with both posting `EventFocus` where focus leaves the program, and where
it comes back, and `EventMouseLeave` as a mouse goes (`pointerleave` on the page's
canvas, `ACTION_HOVER_EXIT` in a view).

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

## The rest of Unicode is not in the atlas

- Priority: P2
- Affected files: `atlas/`, `tool/font-atlas/font-atlas.py`, `glyph/atlas.go`

`hack.bin` holds 3,468 runes, 266 KB, some 78 bytes each. Of Unicode 17's that a cell draws
26,651 of one column are missing and 126,725 of two, most of them Han, whose outlines take
several times that. Each shows ▯, but where a face of `Font.Fallback` has it.

Closes with a file and a function of its own for each chunk, the scripts of one column,
kana and Hangul, Han and emoji, from a face whose license lets it be embedded, so that a
binary carries those it calls and a program may call all; and a chunk as a `Face`, whose
`Cover` draws its outlines two columns wide. In a `Fallback` it then takes a texture's slots as
frames bring its runes.

## Nerd Fonts icon sets

- Priority: P3, after the owner's review
- Affected files: `tool/font-atlas/font-atlas.py`, `atlas/`

The face is Hack's own glyphs, its seven Powerline ones among them; no Nerd Fonts
icon set is baked. Each set comes under a license of its own, which the owner has not
reviewed. Closes with the review, then one set baked as a font file of its own and judged by
eye at the sizes a zoom comes to.

## A program's own face from a font file

- Priority: P3
- Affected files: `glyph/atlas.go`, `glyph/outline.go`, `tool/font-atlas/font-atlas.py`

`Font` is what the tool baked: a font file a program names can only be a `Face` of its
`Fallback`, which hands over masks, each its own drawing. As the window's first face its strokes
would lie between pixels and its box lines not meet. Closes with a `Font` made at run time from
outlines the program hands over: a rune's contours, its bold and italics, and the heights and
box lines the tool measures, the tool's own glyphs drawn by Hack's where the file has none; and
with cubic curves made quadratic, for a file that holds those.

## No guard on macOS

- Priority: P3
- Affected files: `guard.go`, `console_none_unix.go`

`Guard` fails on macOS and the other Unix systems but Linux and FreeBSD, none of which it
was run on. Its code is POSIX but for the start: how a process gets a name of its own,
what tells of a death ahead of the shell, and whether a terminal outlives the program that
leads its session. Closes with those three answered on a Mac, and the tests of
`guard_test.go` run there.

## A program cannot tell no guard here from a guard that failed

- Priority: P3
- Affected files: `terminal.go` (`Guard`), `input.go` (`Event`)

`Guard`'s error where a system has none is not exported, so a program that tells its
user of a guard that did not start has to go by `runtime.GOOS`; and `EventClosed`
does not say whether a hang-up, a termination or the input's end came. Closes with
an error to compare with, and the signal in the event.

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

## An input method's candidates are not at the cursor

- Priority: P2
- Affected files: `window/`

No window tells an input method where the program's cursor is, so on X11 ibus
shows its candidates under the window's lower left corner. Closes with the
cursor's cell handed on, from the window's thread, as `SetCursor` moves it and as
a zoom or a resize moves the grid: on X11 the context's `XNSpotLocation`
(`XSetICValues`), which ibus and fcitx5 both followed in the style the window
asks for, and on Windows `ImmSetCandidateWindow`.

## A Wayland window has no title bar of its own

- Priority: P1
- Affected files: `window/window_wayland.go`, `window/window_unix.go` (`hosts`)

GNOME draws none for a Wayland window, so the window is X11's there, stretched at a fractional
scale. Closes with a bar the window draws where the compositor has no `zxdg_decoration_manager_v1`
or leaves it to the window: its title, three buttons, a drag, a double click, the window's menu
and edges to resize it by, on a surface beside the cells'; and `hosts` then refusing no such one.

## A Wayland window reads no input method

- Priority: P1
- Affected files: `window/seat.go`

Dead keys and Compose sequences alone are composed there: who uses ibus or fcitx has the window on
X11 by `TERMINAL_WINDOW`. Closes with `zwp_text_input_v3`: its text posted as typed, what is being
composed drawn at the cursor, and the cursor's cell told to it.

## An active input method takes a game's letters

- Priority: P3
- Affected files: `window/`

A program that reads keys and no text gets none of the letters a Chinese or a
Japanese method composes with, on X11 as on Windows, until its player turns the
method off. Closes with a call or a `Config` field that keeps the window's keys
from the method: `XUnsetICFocus` on X11, `ImmAssociateContext` on Windows.

## An input method started after the X window is not read

- Priority: P3
- Affected files: `window/keys.go` (`openIM`)

The window opens the method `XMODIFIERS` names as it opens itself, and Xlib's own
where that one has no server or its server goes: one started later, or started
again, is read by the next window alone. Closes with the one named tried again as
focus comes in.

## No terminal that tells of its colors' change was run

- Priority: P3
- Affected files: `doc/window.md`, `termcolor.go`

None of the terminals run has mode 2031, by which `AskColors` learns that a light one turned dark: a
test plays one. Closes with Ghostty, and kitty, foot, VTE or tmux of a release that has it, each turned
from one to the other under a program that asked, and their rows in
[window.md](window.md#the-terminals-own-colors).

## Which terminals keep a cursor's color is not known

- Priority: P3
- Affected files: `doc/window.md`, `terminal.go` (`SetCursorColor`)

A terminal that takes OSC 12 and not 112 keeps a program's last color once that ends. Closes with
a color set and given back in Konsole from 24.12 on, foot, WezTerm, iTerm2 and Windows Terminal,
and where one keeps it, a program told how to ask for none.

## `NoRefreshWait` is not measured on a GPU

- Priority: P1
- Affected files: `doc/window.md`, `window/window_x11.go` (`frameGap`)

The 4 ms its frames are kept apart were chosen on Mesa's software GL. Closes with a key at its
median and its 90th, a long file shown, the CPU over it and the frames drawn, on a GPU with the
field set and unset, in `doc/window.md`.

## No face reads a font file, nor draws a glyph in colors

- Priority: P2, after lixenwraith/font has an engine
- Affected files: `glyph/atlas.go` (`Face`), `glyph/raster.go`, `window/gl.go`

A window and a view draw a wide rune, a cluster and an emoji as the faces of
`Font.Fallback` give them, and none reads a file yet: lixenwraith/font's own todo has the
engine, and what x/image refuses or cannot draw. What it gives is a mask. A glyph in
colors, as an emoji's is, is pixels: a second interface, found by assertion on a `Face`,
and no change to `Cover`. Closes with both, each an item of lixenwraith/font's.

## A wide rune's width is searched for at every cell

- Priority: P3
- Affected files: `output.go` (`RuneWidth`, `pairs`)

`CellGlyph` asks for the width of the rune in each half of a pair, which `RuneWidth` finds
in Unicode's tables by a search: some 1,000 of the 1,400 instructions a cell of wide runes
takes in a texture's frame, where a letter's takes 290 in all. Closes with a wide rune found
as `plain` has those of one column, by a bit.

## The Windows console backend has run under Wine alone

- Priority: P2
- Affected files: `backend_windows.go`, `winkeys.go`, `detect_windows_test.go`

Its tests and a session ran under Wine 9.0, whose console sends no VT input and
no close event. Not run on Windows: that a console host queues its VT sequences
as key presses, a UTF-16 unit each, and Ctrl+Space as a press with no character
and no scan code; a size record for each resize of the alternate screen; a
console's close as `EventClosed` inside the system's 5 seconds; Alt with the
number pad on a host from before 2023; liblxt's DLL with `lxt_set_signals`; a
session of the Python or the JavaScript package, whose tests CI runs there with
no console.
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

## A view of the raster's pixels colors no underline of its own

- Priority: P3
- Affected files: `frames.go` (`FrameEncoder`), `glyph/raster.go` (`Frame`)

`Frames` puts the underlines' colors behind a frame of cells and hands an encoder none, so
an `android.View` with `Config.Raster` draws every underline in the text's color. Closes
with the encoder handed them.

## liblxt's calls are not all safe from any thread

- Priority: P2
- Affected files: `capi/capi.go`, `capi/lxt.h`, `capi/README.md`

`lxt_error`'s text is freed by the next call that fails, on any thread. No
length crosses the ABI, so cells short of cols by rows are read past, a fault no
recover catches. A SIGWINCH, SIGTERM or SIGHUP handler a host installs after
`lxt_init` replaces Go's and is dropped at `lxt_fini`. Closes with the text kept
until `lxt_free`, a flush that takes the count, and `lxt_resized` for a host
that keeps the signal, each called from `testdata/pty.c`'s three threads.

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

## An X server that goes may crash a GPU's open window

- Priority: P3
- Affected files: `window/window_x11.go` (`run`, `hint`)

A GL driver takes the connection for requests of its own, and Xlib writes its next one,
the server gone by then, through NULL: a title set after the server's end and before the
window's thread has read of it ends the program (SIGSEGV, libX11 1.8.7). A window that
closes takes the connection back first (`XFlush`). Closes with the same ahead of `heed`
and of the iconify, off a frame's path, and ahead of `hint` behind a draw.

## A 16-bit X display shows frames in the wrong colors

- Priority: P3
- Affected files: `window/gl.go` (`newGPU`)

Where the default visual is 16-bit TrueColor, as `Xvfb -screen 0 800x600x16` has it,
GL draws in the first config `eglChooseConfig` gives, of 8 bits a channel, whose 32-bit
pixels Mesa hands the window as 16-bit ones. Closes with the config whose
`EGL_NATIVE_VISUAL_ID` is the window's visual, or with `Open` refusing such a display.

## A jump of the cell in a 4K window shows part of the last frame

- Priority: P3
- Affected files: `window/gl.go` (`drawer.show`)

`SetCell` from the font's smallest cell to its largest has the last frame
drawn eight times as wide until the program draws the new grid: 30,720 pixels in a
4K window, past the 16,384 many a GPU's viewport ends at, so a quarter of the window
shows no cell for that frame. The raster is handed no cells that lie outside the window
(`rasterize`). Closes with the cells' drawer handed the frame less those too.

## `canvas.Light` tones and blurs by itself

- Priority: P2
- Affected files: `canvas/light.go`, `canvas/canvas.go`

`fx` and `canvas` each hold light in float32 and tone it: `canvas.Light` by
`math.Exp` a channel of each lit pixel, at another exposure, with a blur of one
pixel a pass, and `Pixels.Draw` writes `'▀'` where both halves are one color.
Have `Light` keep `color.Light`, tone by `color.Tone`, and both draws leave a
cell of one color blank, as `fx.Present` does. Its pictures move: a minor
version.

## `fx.Present` wakes its workers for each stage

- Priority: P3
- Affected files: `fx/fx.go`, `fx/finish.go`

A `Present` with a glow hands its bands over four times, each a chain of
wake-ups, and its last stage tests each finish for each pixel. One hand-over a
`Present`, its rows shared out, measured 17 to 49% faster on four cores, and
the last stage with its tests lifted out of the loop 20 to 32% faster on one,
each with every bit the same. Closes with `BenchmarkPresent` before and after.

## `fx` dithers for 24-bit color alone

- Priority: P3
- Affected files: `fx/finish.go`, `color`

`Dither` spreads one step of 255. A terminal of 256 colors then takes each
pixel to its palette, where the cube's first step is 95: dim colors fall to
black or gray, and the dither does nothing. A `Grade` that names the palette,
and a dither as wide as that palette's steps, would hold a dim picture there.

## A cell of `fx` differs by a step where multiply-adds fuse

- Priority: P3
- Affected files: `fx/finish.go`

The tone's input is `light*gain + flash*lit`. Where the compiler fuses one
product into the sum (arm64, `GOAMD64=v3`) it rounds apart from the plain
build: one cell in some 450,000 in a frame with a flash and a vignette. A
picture is then a machine's own by that much. Writing the sum so no target
fuses it closes it, at what the conversions cost.

