# Agent notes

What earlier agents learned that neither `AGENTS.md` nor the docs state: traps and
techniques, a bullet each. Delete a note the code has since made impossible.

## Builds and workspaces

- A workspace that names `window/` in a `use` line and has no `replace` for the
  untagged root version breaks every build under it, the root's own too
  (`reading .../go.mod at revision vX.Y.Z: unknown revision`): Go still reads the
  `go.mod` of the version `window/go.mod` requires. In `window/`, `-mod=mod`
  rewrites `go.sum`.
- A release is two tags on one commit, `vX.Y.Z` and `window/vX.Y.Z`, and
  `window/go.sum` holds the root's hash at that version: write it last, in a
  change that touches nothing outside `window/`, which is no part of the root's
  zip. A version the public proxy has fetched never changes there, so a root
  edit after that takes the next version, never a moved tag;
  `proxy.golang.org/cached-only/<module>/@v/<version>.info` says what it holds.
- The module proxy lists a v0.40.0 of the root and of `window/`, v0.26.0's code
  under a tag since deleted, and no `retract` says so: name every version fetched. No
  v0.40.1 was ever tagged.
- The root's hash before its tag exists: `zip.CreateFromVCS` of
  `golang.org/x/mod` at the commit, `dirhash.HashZip` of that zip, and
  `dirhash.Hash1` of the one file `go.mod`. The zip, its `.mod` and an `.info`
  under a `file://` `GOPROXY`, with `GONOSUMDB` and an empty `GOMODCACHE`, then
  build `window/` with `GOWORK=off` as the tag will. Any root file changed after
  that changes the hash, a doc as much as code.
- Go takes the `go.work` of any directory above the one it runs in, so a scratch
  module under one is refused (`directory prefix . does not contain modules
  listed in go.work`): `GOWORK=off`, or a `go.work` of its own. Its `go.mod`
  requires no untagged version, which would be fetched and fail, and names the
  root's `go 1.27.4`: `go 1.27` makes an older installed Go select go1.27.0,
  which the root refuses.
- Once `modsync.sh` has moved `window/go.mod`, a workspace of another repository that uses
  `window/` needs the `replace` too, or its next build asks the proxy for the untagged root:
  `GOPROXY=off` on each such command makes that an error.
- `go get` or `go mod tidy` in `termbench/` under a `replace` of the untagged
  root drops the root's lines from `go.sum`: put its two lines back where they
  sorted, from the hash above.
- A benchmark moves with where the linker lays its functions: `BenchmarkTexture` by 10 % for the same
  code, and as much between two builds whose every hot function is the same. Build both sides by
  `go test -c -ldflags=-randlayout=N` for eight of N and compare the medians.
- vif's browser build links `glyph` for `atlas.Hack` as a page's `Face`, a `*glyph.Textures` in an
  interface: a method more on that, a field more in a font, a line more ahead of a function it has, and
  the build is another. What it is not to have is a function at a file's end. Compare two by
  `-ldflags="-s -w -buildid="` and `cmp -l`: a function that copies a key of a map of its own kind
  still moves 55 bytes of the types' order, and no code.
- `go build` of one command leaves the binary in the working directory
  (`example-tui.exe` for `GOOS=windows`): build `./...`, or pass `-o /dev/null`.
  `.gitignore` names those there are, and a command of a new name takes a line in it.

## The browser build

- Without `env -i` the Node run of the js tests fails wherever the environment is
  large (`total length of command line and environment variables exceeds limit`):
  `wasm_exec.js` holds argv and the environment in 8 KB.
- The gate runs `-run Page`: a js test without Page in its name is not run by it.
- `js.ValueOf` ranges over a Go map, so an object made from one holds its fields in
  any order, and a test comparing it as text fails in some runs alone, one in eight
  for two fields: compare fields by name, as `pageWorker` records them, and run a new
  js test with `-count=100`.
- A fake `terminalPage` that calls a missing `event` from inside its own `post`
  hangs the Node test binary for minutes and fails nothing: check that `event` is
  a function first, as `pageWorker` does.
- A browser has no files: `wasm_exec.js`'s `fs` answers ENOSYS. `os.ReadDir` fails
  even over an `fs` answered from Go, since it opens with `O_DIRECTORY`, which
  `syscall` refuses while `fs.constants.O_DIRECTORY` is -1; `os.Open` and
  `f.ReadDir` work (`cmd/example-tui/files_js.go`).
- An untagged file shares its names with every platform's files and tests:
  `pagekeys.go` prefixes its own (`pageKey`, `pageMods`) because
  `keyconsole_test.go` already has a `keyEvent`.
- `node --check a.js b.js` checks `a.js` alone: one call a file.
- A recipe for a program in its own module builds before `go list -m -f
  '{{.Dir}}'`: the `Dir` is empty until something has downloaded the module, which
  an empty `GOMODCACHE` shows. It copies with `install -m 0644`: a toolchain Go
  fetched keeps `wasm_exec.js` 0444, and as root `cp` overwrites it all the same,
  so a second `cp` that passes here fails for a user.
- The page is driven headless with Playwright's Chromium. Wrapping `Worker`
  records the messages both ways; an `EventTarget` in place of
  `window.visualViewport` plays a soft keyboard; a `getContext('webgl')` that
  returns null gives the 2D painter, and a `MAX_TEXTURE_SIZE` of 256 a full mask.
- `cmd/example-tui` pulses its focused pane's border, so two screenshots of it
  differ by the phase: compare drawers on a program that stands still.
- Firefox from Mozilla's tarball is driven by puppeteer-core over WebDriver BiDi
  (`browser: 'firefox'`); on Ubuntu it needs `libgtk-3-0`, `libdbus-glib-1-2`,
  `libasound2t64` and `libxtst6`. Headless it has no WebGL and the page draws in
  2D; with `headless: false` on Xvfb its WebGL is Mesa's.
- A lost context is played by keeping the canvas's WebGL context as an init
  script wraps `getContext`, then `WEBGL_lose_context`'s `loseContext` and
  `restoreContext` from the test.
- `extra.js` takes input with capture listeners on the container and stops what
  it takes, so `page.js`'s listeners on the canvas and the field never see it: a
  test that listens on `window` for such an event listens in the capture phase.
- A pointer event's `detail` is 0, as Pointer Events has it: `extra.js` counts a
  double or triple click by time and cell.
- Firefox sends a page no `contextmenu` for a right press with Shift: it shows
  its own menu, over whatever is under the pointer. Over BiDi it grants no
  clipboard permission, so a test there reads, in a `copy` listener, the field's
  selected text and whether the copy was prevented; Chromium grants
  `clipboard-read` and `clipboard-write` to the page's origin.
- `performance.now()` resolves 0.1 ms on a page that is not cross-origin
  isolated: time a loop of calls, not one.
- The two writers of a frame are set against each other in a browser: one page
  under a wasm program and one under `frame.js`, the same cells in both, give the
  same screenshot, with WebGL, in 2D and after a lost context.
- The page's pixels are set against the raster's by a wasm program with a `PageConfig.Face`, its
  canvas copied by `drawImage` where an init script gives `getContext` a `preserveDrawingBuffer`:
  the same by WebGL, 1 off in 2D. A wide rune is the page's own glyph: black on black hides it.

## The C ABI

- `go build -buildmode=c-shared -o X` writes cgo's own header beside `X`, named
  after it (`lxt.dll` gives `lxt.h`): never build into a directory holding
  `capi/lxt.h`.
- The C side is compiled into the package: a C file in `capi/` outside
  `testdata/` is part of the library. `entry.c` needs a constant of the generated
  block, so a fresh block is seeded with `#define LXT_COLOR_MODE_NONE 3` before
  `-update` runs once, and a constant new to it by `CGO_CFLAGS=-DLXT_X=n` on that run.
- A child forked by a program that loaded the library gets `LXT_EFORK` from
  every call, a test's too: `testdata/pty.c` runs itself again after `forkpty`.
  A test program calls `setsid()` first, so it has no terminal whoever runs it.
- Go's `c-shared` sets no SONAME and no macOS install name; `release.sh` passes
  them to the linker, as `install_name_tool` would void an arm64 signature.
- The glibc 2.28 build is checked as CI makes it: `dockerd &` starts in a cloud
  session, and `docker run` of `quay.io/pypa/manylinux_2_28_x86_64` with the
  host's `GOROOT` and module cache mounted and `GOPROXY=off` runs `release.sh`.
- Windows is checked from Linux: MinGW (`gcc-mingw-w64-x86-64`) builds the DLL,
  the archive and the tests, and Wine runs them (`/usr/lib/wine/wine64`, a
  `WINEPREFIX` of its own made by `wineboot -i`); Rust's `x86_64-pc-windows-gnu`
  target links the archive. Nothing here links MSVC's way.
- In a C archive Go takes SIGTERM and SIGHUP only from `signal.Notify` to
  `Stop`: it forwards nothing to the handler it found and puts that one back at
  the `Stop`, so one installed in between is dropped. `signal.Ignored` knows the
  dispositions as the library loaded: a `SIG_IGN` set in `main` is taken over.
- liblxt's pump reads each close as it comes and ends at the first, so a host
  that hangs is reset at the third signal: `ttyleft -sig
  1s:TERM,1500ms:TERM,2s:TERM` on one that polls nothing shows it.
- An archive built with `-race` runs in a C program on Linux amd64 only linked
  `-no-pie`: a PIE one ends at start with `ThreadSanitizer failed to allocate`
  and status 66, and on arm64 even a `-no-pie` one faults in `racecalladdr` as
  Go's runtime starts. C's `main` never reaches Go's race exit, so a race is a
  failure only under `GORACE=halt_on_error=1`.
- `lxt-sys` names `LXT_ABI_MINOR`, the flags and the constants no Go type has by hand:
  its test holds the version to the library's.
- The pty test's parent answers each status request (`ESC [ 5 n`): unanswered,
  a `Fini` or `Suspend` within two seconds of one waits out `settleMost`, half a second.
- macOS sets `PENDIN` in `c_lflag` as a tty goes canonical again, until the next
  read: a termios read after `lxt_fini` differs from the one before `lxt_init` by
  that bit alone. FreeBSD does not.
- zig (`pip install ziglang`, `python3 -m ziglang cc -target aarch64-macos` or
  `x86_64-freebsd`) builds the archive for macOS and FreeBSD and links the tests
  against it; its macOS headers have no `<util.h>`, so the pty test compiles only
  on a Mac.
- What CI met that no local run did: `go build` of a command stamps VCS data
  with git, which refuses a checkout another user owns, as in a container job
  (exit 128): the library's builds pass `-buildvcs=false`. A Windows checkout
  turns LF to CRLF, which `.gitattributes` in `capi/` and `web/` forbids, since
  tests read their files byte for byte; `git clone -c core.autocrlf=true` makes
  such a checkout anywhere. Go on Windows takes a `go.work`'s absolute paths in
  Windows form alone, backslashes and all, or calls the module outside its root.
  macOS's linker takes `liblxt.dylib` over `liblxt.a` in one directory, so the
  Rust build links a copy of the archive alone.
- pkg builds a FreeBSD major's packages on its oldest supported release, and a
  binary that links libc (cargo) needs that release's: on a VM of an older one it
  fails with `version FBSD_1.9 ... not found`.
- Go's `c-archive` and `c-shared` crash on musl as Go starts (`runtime.sysargs`
  reads the `argc` musl never passed), so `release.sh` refuses musl: an Alpine
  run that segfaults in every C test is that, not the library. Go builds neither
  for `freebsd/arm64` (`internal/platform/supported.go`).
- Go makes a C archive with the `-extar` it is linked with, `ar` by default: `AR`
  steers gccgo alone. GNU ar cannot read ARM64 COFF and leaves the archive with no
  index, so `lld-link` finds none of its calls; the workflow puts an `ar.exe` that
  runs `zig ar` first on the path. zig has no `libresolv` for macOS, so a darwin
  `c-shared` links only on a Mac.
- lxt-play is played for real in Alacritty and kitty under Xvfb (`apt install
  alacritty kitty xdotool`, `LIBGL_ALWAYS_SOFTWARE=1`): both answer the key
  protocol, so `xdotool keydown` and `keyup` play releases, and `import -window`
  takes the screen. With no window manager the keyboard follows the pointer: move
  it over the window and `windowfocus` it, or the keys go nowhere. xterm draws box
  drawing as Latin-1 without a UTF-8 locale (`-u8`).
- In tmux, `send-keys -l` types raw SGR mouse and focus reports, `paste-buffer
  -p` a bracketed paste, `resize-window` a SIGWINCH: one script played into the
  four and a diff of `capture-pane` shows where they differ. A pane's own command
  has no shell to continue it, so suspend is played under an interactive bash.
  A slow terminal is a pty whose master is read at a set rate (`os.openpty`,
  `TIOCSWINSZ`, a `setsid` child in Python); RSS is in `/proc/PID/status`.
- rustfmt's defaults lay Rust out long (arguments past 60 columns, an if-else
  past 50 and a struct pattern past 18 go one item a line); a scoped
  `use_small_heuristics = "Max"` shortened the Rust lxt-play by 7 % alone.
- A container here reaches the network only with `--network host`, `HTTPS_PROXY`
  and `/root/.ccr/ca-bundle.crt` mounted as its own CA bundle (for `apk`); Docker
  Hub may answer 429 where quay.io does not. `manylinux2014_i686` runs 386 natively
  with the host's static Go mounted, `release.sh` setting `GOARCH` from the target.
- The names: PyPI's `lxt` and npm's `lxt` are other projects' (2026-12), so the
  wheel is `liblxt` and the npm packages are scoped. cffi keeps nothing alive for
  a pointer stored in a struct: a `Frame` holds its `lxt_region`, a `Region` its
  frame. `python capi/python/bench.py` imports the tree's package, which holds
  no library: `LXT_LIBRARY` names one.
- Node: a callback from `uv_poll` goes through `napi_make_callback`, or a
  promise it resolves runs a loop turn late. Node for Windows ships no headers
  and no import library: `build.sh` takes the headers of nodejs.org's tarball and
  makes the library from a `.def` of the `napi_` calls the addon names, of
  `node.exe`. `bun test.mjs` is `bun test`: `bun ./test.mjs`. Bun's FFI has no
  call off the loop, Deno's `nonblocking` symbol does.
- What `SA_ONSTACK` a runtime's handlers carry shows through a three-line C
  function over `sigaction(sig, NULL, &sa)`, loaded by each runtime's FFI: none
  at start, all after the library loads, none for a first listener added after.
  Bun installs its SIGWINCH handler at the first read of `process.stdout`, over
  Go's if `init` came first, and the library then gets no resize; Deno's chains
  to Go's; Node has its own on a tty from its start and never reinstalls it.
  The flood that shows the crash is a pty parent's `kill` of SIGWINCH and
  SIGUSR2, 8 each half millisecond, at a loop that fills, writes and flushes;
  it ends in `unexpected return pc for runtime.sigpanic`, the signal's number
  among the stack's words.
- The pace holds a frame up to its deadline and lets it go past it: a timer set for the deadline
  itself finds it held, which `synctest`'s clock, standing still meanwhile, makes a loop without end.
- A paced flush's mean moves with a few slow wakes: the benchmarks take the
  median of 300. From C it costs what it costs a runtime, so the boundary and
  the pacing, not an FFI, are what a frame pays over Go's own.
- This session's machine downloads no Playwright browser: the page run by its own
  script is tested under Node against a Proxy canvas.
- Go links `nodelete` on ELF alone. dyld unmaps a Go library at its last `dlclose` and
  nothing dies at once, its threads asleep: `load.c` told it by a terminal the second load
  did not know. An archive in another ELF library stays only where that is linked so.
- A library freed under Go's threads crashes most as the runtime starts, which `lxt_abi`,
  C alone, does not wait for. Under Wine, with no pin, Python's `import liblxt` crashed 20
  starts in 100 eight at once, 3 in 50 one by one, and after a call into Go 1 in 50.
- Under Wine a Windows parent reads status 0 from a child a signal ended, as such a crash
  does: it is counted from Linux, by the status `wine` ends with. Windows' Python runs
  there from python.org's embeddable zip, its `._pth` naming a directory that holds cffi,
  pycparser and `liblxt`, each standard handle a pipe or `/dev/null`: a file ends it with 1.

## The font bake

- `atlas/` is baked byte for byte by Python 3.13 (Unicode 15.1) with the README's fontTools and
  brotli, installed by pip in a venv; `test_font_atlas.py` says so in 4 s. Another Python's
  `unicodedata` can let through a rune `OneColumn` refuses, which `atlas`'s test catches.
- Every face here has its ink right of the way a contour goes, by which `glyph` tells where a
  stroke begins: a face added is checked for it (the signed area of each glyph below 0), or its
  strokes are found in its counters. A glyph of the tool's own is given clockwise.
- An edge's place is its longest piece's, not the mean of its points': a U's right stem has a
  curve's point 6 units off it, which put it a sixteenth of a pixel off at 15 to 17 wide.
- What a change of the fitting does is seen on a sheet of every rune at 4x7, 5x9, 6x12, 8x16 and 9x18 (an
  overlay test that writes a raster's `Pix`, tiled by Pillow twice over), and by `glyph`'s test
  of the points past the cell, which found each case of two strokes with no room for both.
- FreeType's own drawings to set beside it come from `freetype-py`: `FT_LOAD_TARGET_LIGHT` is
  Alacritty's on most desktops, and its full autohinter (`FT_LOAD_FORCE_AUTOHINT`) what the
  fitting is nearest to.
- A package variable initialized with a call (`sync.OnceValue` over an embedded
  file) keeps the file in every binary that links the package, named or not: each
  face is parsed by the call that names it. `grep -c -a "Hack Bold"` of a binary
  tells, a font file starting with its face's name.
- A test font is an art of `.` and `#` packed as boxes on whole pixels of its own size, where the
  fitting leaves every edge as it is; at any other size it is fitted as a face is.

## The window

- The window's tests start an Xvfb of their own and skip without `Xvfb` or
  `libX11.so.6`: the package then reports `ok` with no window opened. Under Xvfb
  GL is llvmpipe, so a window opens with the server's copy; GL is tested on a
  window made for it (`openWith`), and its tests log or skip without
  `libEGL.so.1` and a GL library (`libGLESv2.so.2`, `libOpenGL.so.0`,
  `libGL.so.1`; Debian's `xvfb`, `libegl1`, `libgles2`, `libgl1-mesa-dri`; a
  container may hold GLX alone). The paste test skips without `xclip`. Read `-v`.
- A subtest runs on a goroutine of its own: one that draws with GL calls
  `runtime.LockOSThread` itself, the parent's lock holding nothing there. Else its
  GL calls land on threads where no context is current, frames read back stale or
  black, and Mesa frees its GCs on another thread, a `BadGC` that Xlib's default
  handler answers by exiting, the test's Xvfb left running (`pkill -x Xvfb`).
- What the X server holds of a window is read with `XGetImage`: the server's
  copy at once, GL's once `glFinish` and `XSync` wait out llvmpipe's swap.
  `ssh -X` is played on one machine: an sshd of its own on 127.0.0.1
  (`X11Forwarding yes`, `StrictModes no` for a key under `/tmp`), the forwarded
  cookie passed as `XAUTHORITY` where the program's `HOME` is moved.
- What a window shows for a moment is seen by reading it back after each call it makes:
  the backdrop's test wraps every entry of `xSyms` and the swap by reflection. A server's
  background left black, which GL's first clear hides, is one picture more there.
- Desktop GLSL of a context made with no version has no precision line: without
  `#ifdef GL_ES` around it Mesa does not fail the compile, it crashes in
  `glLinkProgram`.
- That test is its own window manager. Xlib answers a second `XInternAtom` of
  one name from its cache, with no round trip: `XSync` is the round trip. An X
  error ends the process before a failure prints, so a window is kept until
  whatever still sizes it is done. Xvfb killed, not terminated, leaves its socket
  and lock behind.
- A program in the window is driven under `Xvfb` with `LIBGL_ALWAYS_SOFTWARE=1`:
  `xdotool key ctrl+minus` steps the zoom, `import -window root` takes the
  screen.
- The Windows host runs under Wine: `GOOS=windows go test -c -o w.exe .` and
  `wine w.exe -test.v` under an Xvfb, with openbox for a managed window; a
  program is driven with xdotool as on X11. Ubuntu's Wine aborts with `free():
  invalid pointer` unless `/run/user/<uid>` exists. Without `wine32`, `wineboot`
  reports no `syswow64\rundll32.exe`, and a 64-bit test runs all the same.
- Wine 9.0 is not Windows where it matters to this host: `WM_MOUSEHWHEEL`
  carries window coordinates; its size loop adds mouse steps to the rectangle
  `WM_SIZING` returned; its virtual keys follow a US table under another X
  layout; dead keys arrive as input-method text; it has one DPI, so no
  `WM_DPICHANGED` (a test hands the handler one); and its GDI's timings are its
  own.
- Under Wine a button's own release still reaches the window after focus left
  it, as X's grab sends it: a let-go is checked end to end there with xdotool's
  `mousedown`, another window activated, then `mouseup`.
- Under Wine `WM_MOUSELEAVE` comes while a drag is captured, and `TrackMouseEvent`
  asked with the pointer outside posts none, where Windows documents one at once: what
  ends a drag is judged by its release's own place.
- X's `LeaveNotify` is the pointer leaving in mode Normal or Ungrab with no button in
  its state. KWin takes a click on a window without the focus first, a leave in mode
  Grab with the pointer still inside; a drag let go outside sends its own, Ungrab,
  behind the release.
- `SetKeyboardState` sets the keys of the calling OS thread, which Go hands the
  next test that locks one: a test that holds keys lets go of them as it returns,
  or `held()` reads them into that test's events, as one run in three did.
- `XGetImage` reads what lies over a window in its place, and Xvfb puts a new one at 0,0 over the last: two
  windows are compared by reading the first before the second opens.
- What a 1:1 blit must show is checked without a screen: draw the frame with
  `glyph.Raster` at the cell's size, write it as a PNG, and `compare -metric AE`
  it with `import -window <id>` of the window's client area.
- `go vet` refuses `unsafe.Pointer(lParam)`: read a pointer parameter through
  `*(**T)(unsafe.Pointer(&p))` (`at`).
- `StretchDIBits` converts each pixel of a frame in any order but GDI's own: an
  RGBA frame named by `BI_BITFIELDS` masks took 3.7 ms of a 1080p copy under
  Wine, and 26 ms at 4K, where `BI_RGB` of B, G, R took 0.8 and 3.2.
- Under Wine on Xvfb, `BenchmarkPresent` takes 20 to 50 ms a frame more than its
  work unless `-test.cpuprofile` runs, to a path as Windows has it (`Z:\tmp\p`):
  compare two builds both ways, in turn, and read the work from the profiled runs.
- `XCopyArea` brings nothing from where another window covers this one and tells
  of it in a `GraphicsExpose`, which no event mask selects: the default GC asks
  for it. `XSync` has it queued, so it is answered before the next frame; moved
  again first, the hole goes along and its event names where it was. A test maps
  a window of its own over a part and reads around it.
- `RedrawWindow` with `RDW_INTERNALPAINT` is a `WM_PAINT` with no update region,
  sent once however many frames ask: `GetUpdateRect` tells the system's own from
  it. A test puts a paint of the system's with `InvalidateRect` on a part. Unlike
  `InvalidateRect`'s it comes to a minimized window too (`IsIconic`), whose frame
  must wait: vif stops drawing on `Blocked`.
- A change to `glyph` is timed over every load of `BenchmarkPresent`, `wide=new` among them: a scan
  that divided once a pixel made new wide runes take three times as long on a desktop's CPU with
  every other row level, and twice on a VM's. A mask is gone through by rows, eight bytes at once.
- A benchmark of the window finishes what its setup drew before its timer starts: an unchanged
  frame takes some 20 µs, and one wait for a refresh in 60 of them read as 140 more.
- Where a loop over a cell's pixels in the raster is put by the linker moves 8x16 by 5 %: a change
  there is read over a few `-ldflags=-randlayout=N`, at 6x12 and 8x16, where a cell's overhead
  shows, with real letters each in colors of its own (`BenchmarkRasterFlush` draws one glyph).
- What a loop adds to `Raster.Flush` shows first on a frame that changed nothing,
  1.1 µs at 120x40: walking the marks a word a call cost 5 %. What its search for a
  scroll costs is timed on `scroll` alone, since a build without it moves other
  loops by 5 %; its worst is rows alike but for one column, a border that pulses,
  265 µs at 320x90 until the changed cell was compared first, and 3 since.
- Go's Windows syscalls on arm64 load no float register (`asmstdcall`), so a call
  through `windows.LazyProc` takes no float argument there, as GL's
  `glClearColor` would; amd64 copies the first four to XMM0-3 too.
- `BenchmarkRasterFlush` swings by 15 % from run to run on a shared machine:
  compare two builds in turn, pinned (`taskset -c 2`, `-cpu 1`), fifteen runs
  each, and read the minimum.
- It draws glyphs already drawn. What a first draw costs, which a size's first frame pays for
  each glyph in it, is `BenchmarkZoom`'s, in `window/`.
- A frame of it is counted to the instruction by callgrind over the test binary at two
  lengths (`-test.benchtime 8x`, then `40x`), the self cost of `glyph`'s and the root's
  functions summed (`callgrind_annotate --auto=no --threshold=100`), one taken from the
  other. `--toggle-collect` on `Flush` loses its place as Go moves a stack.
- That count takes the start of a run out only over many frames: at 8 and 40 two builds of one
  code lay 20,000 instructions a frame apart, at 8 and 136 two. `-test.cpu 1` names a row
  with no `-4` behind it, and a `-test.bench` that matches none counts the start alone, in
  numbers that look like some.
- A raster's pixels are set against a tag's by one overlay test run in both checkouts,
  which hashes every glyph of the four faces at some ten cells. It reads `atlas/*.bin`
  by path, as a test in `glyph` cannot import `atlas`. A view's frames are set so too, byte
  for byte, from a test in `android`, which holds a texture, `Frames` and zooms at once.
- vif's Canvas drawer is played without a device by its `CellDrawer.OnCanvas.apply` written out
  in Go in an overlay test, a pair's bits stretching half a slot: `NewProbe`'s frame painted
  from the texture's bytes is `Probe.Pixels`, as vif's own instrumented test has it.
- What faces drew is given up as a frame needs more slots than there are, and a fault there
  shows where one asks for exactly as many: a sweep that kept one glyph too many failed 90 seeds
  in 240 of the property in `glyph` and not the one committed. Run it over hundreds, the seed
  from the environment, before a change of it is trusted.
- `glyph`'s own tests lower `most` to a few slots; the window's and the view's have the real
  29,127 at 12x24, filled in ten frames by a face that costs nothing and a grid larger than the
  window, whose cells outside take slots as any.
- A row of the window's benchmarks takes one of two times, a third apart, while anything else runs on the
  machine, on other cores too: five rounds beside a few builds showed +36 % where there was no change.
- A sub-benchmark's name is split at each `/`, and so is `-bench`: `-bench
  'Present/.*/cell=18x36'`, not `'Present/.*18x36'`.
- v0.19.0 against v0.18.2, Xvfb with llvmpipe on two threads, the two builds and
  a second copy of the old one in turn nine times, the copy finding no change: a
  frame that changed nothing (`BenchmarkPresent`'s `changed=0%`) took 12.7 ms at
  1080p and 50.7 at 4K, and takes 0.18 and 0.46. Rows that change cells in every
  row did not move; frames of vif with two bots playing, which change most rows,
  took the same or up to 8.5 % less: llvmpipe's cost is the draw. One order of
  builds with a load on the other cores found +7 to +14 % in rows the change
  cannot reach: rotate the order and keep the control.
- purego hands a Go string to C as a copy of its whole length, a NUL after it:
  a second binding of one symbol (`xChangeBytes`, XChangeProperty again) takes
  a property of bytes where the first takes words.
- An X error is played without a second client: hand `handle` an event that
  names a window of no client's (`0x7ffffff0`), then `XSync`, by whose return
  the error has reached the handler. The handler is the process's, not a
  window's.
- Another program that owns a selection is played on a second connection of the test's own
  process (`owns`), its errors going through the window's `xError` too. A real one is tried as
  well: xclip serves one asker at a time and drops an ask that comes while it hands a text over
  in pieces, from about 1 MB on, which is then silent for its second.
- Wine is installed in a cloud session by `apt-get update` and `apt-get install
  wine64` (9.0), then `wineboot -i` under an Xvfb with a `WINEPREFIX` of its own.
- Two agents on one machine collide on a hard-coded X display number: start
  Xvfb only where `/tmp/.X11-unix/XN` does not exist. `pkill -f name` also kills
  the shell whose command line names it: `pkill -x`.
- `load` binds without a display: a scratch test under `-overlay` calls it from
  goroutines with `-race` wherever `libX11.so.6` is installed, no Xvfb needed.
- `WINDOW_TEST_DISPLAY=:0 go test .` opens the windows of the tests that only draw
  on a desktop, with its GPU and its manager; the rest keep their Xvfb, since a
  layout test would change the desktop's keyboard and a paste test its clipboard.
  There a swap reaches the server when the compositor takes it, so `XGetImage`
  after `glFinish` and `XSync` may read the frame before: `holds` reads for a
  second. A manager sizes a window by whole cells and holds one larger than the
  screen to the screen, so a 4K window on a 1080p display is not 4K.
- `Xvfb :N -screen 0 3840x2160x24` with `WINDOW_TEST_DISPLAY=:N
  LIBGL_ALWAYS_SOFTWARE=1` reads back a 4K window drawn by llvmpipe. On a machine
  with NVIDIA's driver, Xvfb's EGL is Mesa's all the same.
- What a shader computes at less than 32 bits differs by driver, and GLSL ES 1.00
  gives it little: a texel is read at its sampler's precision, lowp unless set,
  which llvmpipe computes in 16-bit floats, where 65536.0 is infinity and times 0
  no number; `gl_FragCoord` is mediump; NVIDIA 580 defines no
  `GL_FRAGMENT_PRECISION_HIGH` and has highp. The cell shader failed for each
  under one driver and passed under the other.
- A binding is a variable: a test counts or fails a GL call by wrapping it
  (`glTexSubImage2D`, `eglSwapBuffers`) and putting it back. A lost context is
  played by `eglMakeCurrent` to none and `eglDestroyContext`: the next swap fails.
- `Open` draws by GL on Xvfb where a test wraps `glGetString` to name a GPU for llvmpipe, so
  the window's own loop is what it times; `load` binds every entry point again and drops a
  wrap made before it. The loop's clock is `now` and `after`: `synctest`'s never moves, a
  thread of the window's being in `poll`. `WINDOW_TEST_NO_REFRESH_WAIT=1` runs the tests that
  name a presenter with `Config.NoRefreshWait`.
- No swap waits for a refresh on Xvfb, at interval 1 either: what the wait costs is read on a
  desktop. A swap left out to time what is around it has llvmpipe draw in the next upload.
- Under GNOME on Wayland (XWayland, NVIDIA 580) a swap at interval 0 still waits
  on the compositor, two swaps a refresh: 8.3 ms a frame at 60 Hz whatever the
  work. `BenchmarkPresent` reports the swaps' part as `swap-ns/op`; the work is
  the rest, and a thread woken from such a wait runs it slower than a loop does.
- The cell shader is proven by mutants of `gl.go` under `go test -overlay` on
  both displays: a rounding term dropped, a pair's half, a line's kind, an
  upload's rows each fail `TestAGPUDrawsACellAsTheRasterDoes` or its neighbors.
- A benchmark row that skips, as one whose window did not open (one in 2,700 on
  Xvfb, `cannot open the X display`), prints `0  NaN ns/op`, and benchstat
  (x/perf of 2026-11) given a NaN sample to compare allocates without end: 21 GB
  in under a minute, which ended a desktop session twice. `grep -c NaN` the
  files first, and run what reads them, and any program not run before, in a
  cgroup of its own: `systemd-run --user --scope -p MemoryMax=1G -p
  MemorySwapMax=0 -p OOMPolicy=kill` ends that command alone, and the user's
  journal says what a unit peaked at.
- GNOME's manager runs with no display, from Ubuntu's `mutter xwayland dbus-x11`:
  `dbus-run-session -- mutter --headless --wayland --virtual-monitor 1920x1080@60 --
  <command>` in an `XDG_RUNTIME_DIR` of its own, and the command has its XWayland as
  `DISPLAY`, for `WINDOW_TEST_DISPLAY` too. A window that takes the id of one just closed is
  lost there, as under openbox it is not: unmapped for good, or destroyed. It shows with a
  window closed 1 ms after its map and the next opened at once, 13 of 600; so `create`
  makes a window's id one the window before had not.
- `gpubench.sh` ends at the first pass an X error ends: its rounds are run by a
  loop that runs such a pass again and keeps what it wrote apart. A memory watchdog beside it logged
  the X server and the compositor steady over 4,000 windows.
- Where `HOME` cannot be written Mesa keeps no shader cache and llvmpipe compiles
  a window's shaders at each open, 3 s of a benchmark row and a message in the
  middle of its line: `MESA_SHADER_CACHE_DIR` names a cache.

- `XLookupString` on a copy of a key event with another state names the key at
  another level: Shift and Lock cleared, Shift added, or no modifier and group 0
  (bits 13 and 14 hold the group). With Control, Xlib's control fallback names a
  key by the first group where the active group's character has no control byte,
  which today's Ctrl chords rest on. `setxkbmap -layout us,de` on a test's Xvfb
  gives a second group of Latin-1 keysyms (ü on the US [); ru's are legacy ones.
- Xlib composes in a press of its own: `XFilterEvent` keeps the key that ends a
  sequence and puts back a KeyPress with keycode 0 and the key's own time, so a
  test hands `handle` the key and then pumps. A method's server sends its text the
  same way with time 0, and ibus sends every character past ASCII so, a plain ф or
  ü among them. As a server dies Xlib frees the method and its contexts itself:
  the destroy callback has to let go of both.
- Xlib's own I/O error handler exits by itself: a display's exit handler
  (`XSetIOErrorExitHandler`) is reached only past a handler of the program's
  (`XSetIOErrorHandler`) that returns. Xlib finds a server gone where it reads
  (`XPending`, a reply) and never where it writes: `_XSend` waits for an
  `xcb_writev` below 0, which returns 0. After it, requests stay in Xlib's 16 KB
  buffer, and one that no longer fits is a NULL written through: the very next, where a GL
  driver has used the connection by XCB meanwhile. `XFlush` takes it back and reads, which
  finds the loss first; `XPending` reads nothing while events are queued.
- `XIfEvent` never returns once its server is gone, where the handlers do: it reads and
  looks again for good, at full CPU. Xlib waits so for an input method's server alone, as a
  method or a context is made or closed, and a panic out of the handler ends it (`waited`):
  Go unwinds one through C, as its own tests have it. `ibus-daemon --xim` shows it, its
  server there once `xprop -root XIM_SERVERS` names it, with `xDestroyIC` wrapped to kill
  the X server first.
- A server is killed under a window by `Process.Kill` on the `Xvfb` that `xvfb`
  returns; killed so, it leaves its socket and lock under `/tmp`.
- Full screen is tried under a real manager with openbox on Xvfb, its `rc.xml` holding
  one key bound to `ToggleFullscreen`, for the state changed behind the program's back;
  `xprop -id` shows `_NET_WM_STATE`. A test plays the manager on a second connection of
  its own thread, whose `XSync` and the window's put the events in order.
- In full screen openbox takes the maximized atoms off a window that goes back to that, and as it
  comes back writes no state at all first; xfwm4, icewm, metacity, fluxbox and KWin keep them.
- What a window manager makes of new size hints is read under each on an Xvfb of its own
  (`apt-get install openbox metacity xfwm4 kwin-x11 mutter icewm fluxbox`; KWin and mutter
  inside `dbus-run-session`): a C client writes the hints and prints its geometry. Its
  corner is dragged by the manager itself on `_NET_WM_MOVERESIZE`, direction 4, sent by a
  client that has just let go of the pointer with `xdotool`'s button still down.
- A window at rest is timed by scratch's `render-eval/idlewin`.
- A small cost under a compositor is timed with the swaps left out, `WINDOW_BENCH_NO_SWAP=1`: with
  them a frame of 1 ms wakes from a wait of 7, on clocks that fell meanwhile, and swings by half.
  The thread's own part is counted by cachegrind with `glDrawArrays`, `glClear` and the swap stubbed.
- A benchmark new in a release runs on the one before from a copy of its test file with the rows
  that name what is new cut by `sed`, which a table of a row a line allows.
- On Xvfb with no manager a window is told that it lost the focus only once it had it: `xdotool
  windowfocus` on it, then on another. VTE's and Konsole's windows open there under
  `dbus-run-session`.
- Xlib reads the locale by `setlocale` as `XOpenIM` runs and never after, and a
  plain C locale's compose table is Latin-1's alone. purego hands Go's `Setenv` on
  to C, so a test's `t.Setenv` steers `LC_ALL`, `XMODIFIERS` and, by `HOME`, the
  user's `~/.XCompose`.
- Xlib's own keysym table is not keysymdef.h's: 83 legacy keysyms read otherwise
  and 41 not at all, found by an overlay test that puts each on a key with
  `XChangeKeyboardMapping`. Plain keys go by the window's table, with a method too.
- A real method server runs under Xvfb with openbox, for its focus, inside
  `dbus-run-session`: `apt-get install ibus ibus-libpinyin dbus-x11`, `ibus-daemon
  --xim --panel disable`, `XMODIFIERS=@im=ibus`, `ibus engine libpinyin`, then
  `xdotool key n i h a o space`; or `fcitx5 --disable=wayland,waylandim` with
  `fcitx5-pinyin` and `@im=fcitx`. With ibus's panel left on, `import -window root`
  shows where its candidates go. A server that dies is `kill -9` of `ibus-x11`,
  which detaches from its daemon; the keys it had then are lost with it.
- A host's fold is checked byte for byte by an overlay test holding HEAD's
  builder (`git show HEAD:window/window.go`) beside the new one through
  `HostKeys`, over every keycode and state on Xvfb for X11. Feed it only what a
  platform sends: a page's `Numpad1` never types `a`, nor Android's Shift key a
  character.
- The Windows window's key test holds keys with `SetKeyboardState`, a lock's low
  bit its toggle, which `keyMods` reads as `GetKeyState` has them.

## The window on Wayland

- Its tests start a sway of their own with no screen (`WLR_BACKENDS=headless WLR_RENDERER=pixman`,
  Ubuntu's `sway`), told by its i3 socket, and skip without one: read `-v`. A second connection
  of the test's reads the screen (`zwlr_screencopy`), plays a keyboard and a pointer
  (`zwp_virtual_keyboard`, `zwlr_virtual_pointer`) and holds the selections (`zwlr_data_control`).
  `grim` resamples at a fractional scale, so its picture says nothing of pixels.
- `WAYLAND_DEBUG=client` on a program prints each request and event, the quickest look at a fault.
- sway sizes a tile as it is mapped and names the scale some ms later, with the surface's `enter`;
  GNOME names it ahead of the first configure; Hyprland names 1, then the screen's.
- sway maximizes nothing, but names a tile maximized to an `xdg_wm_base` of version 1, in full screen
  too, and full screen alone once that tile floats under it.
- sway without a keyboard gives no window the focus: a test makes its virtual one first. It takes a
  selection by a serial once, and silently drops another by the same or an older one.
- A window put back from full screen before its answer to that arrived has sway take the full size
  for the floating one: a test lets each change land.
- sway's screen that is none copies nothing once powered on or enabled again until something on it
  changes, some 100 ms later at the soonest, and lists no window while it is disabled.
- Mesa's CPU renderer takes the first frame's buffer as the context is made current: a
  `wl_egl_window_resize` behind that holds from the second frame on.
- A swap at interval 1 waits for a frame's callback, which a window out of sight never gets: it hung
  under sway for good. So the interval is 0 and the window waits for the callback as for any event.
- wlroots' pixman renderer fades a buffer it stretches to nothing at its edges, and drops the
  viewport's source offset: a pixel stretched is no backdrop there.
- `wl_proxy_add_dispatcher` hands every event of every object to one callback, so the 2,000 that
  purego has are not used up; a second on one proxy is refused with a line on stderr.
- A request longer than 4,096 bytes ends the connection: a title is cut ahead of it.
- Hyprland needs a DRM device, screen or none. It runs in qemu with no KVM on a virtio GPU: a
  Debian sid root (`debootstrap`, `linux-image-amd64 hyprland seatd libgl1-mesa-dri`) as an ext4 of
  `mkfs.ext4 -d`, `-cpu max -smp 4 -device virtio-gpu-pci,xres=1200,yres=900`, a 9p share, `seatd -g
  root`, `LIBSEAT_BACKEND=seatd`, `Hyprland --i-am-really-stupid -c X.lua` (named so, a config is
  Lua). It is up in a minute, and a window's first frame takes seconds. `hyprctl eval "hl.monitor({...})"`
  sets another scale, its answer late. It paints the pointer into its screencopy.
- A program's own window is checked by its text: alterm at 1.25 with a line of 24 against alterm at 1
  with one of 30, the same block of cells cut from both pictures and compared.
- GNOME Shell 46 runs with no screen and takes its own picture: a `dbus-daemon --system`, then under
  `dbus-run-session` `gnome-shell --headless --unsafe-mode --virtual-monitor 1200x900@60`, the scale by
  `org.gnome.Mutter.DisplayConfig`'s `ApplyMonitorsConfig` (the experimental feature
  `scale-monitor-framebuffer` on), its overview closed by the property `OverviewActive`, notices off,
  and `org.gnome.Shell.Screenshot`. `mutter --nested` draws at the logical size and shows no scale.
- That shell is driven too, by `org.gnome.Shell.Eval`: `Clutter`'s default seat makes a virtual pointer
  and keyboard, and `global.get_window_actors()` tells each window's place, size and state. It reads
  desktop entries of folders that were there as it started.
- sway sends no pointer to a floating window's surfaces past the window's geometry, so a bar's edges
  are tested by events made up. Its `rect` has its own border in it, `window_rect` has not.
- GNOME's first word to a window that opens maximized is that size, and then 0 by 0 for whatever it
  was to be: a gesture is run from a window opened in each state. sway's first word is always 0 by 0.
- An input method is played by the test's second connection (`zwp_input_method_v2`), which sway passes on
  once a keyboard gives the window the focus. A real one runs with no screen: `dbus-run-session fcitx5`
  under sway, its `profile` naming the method and `ActiveByDefault` in its `config`; and under GNOME, which
  starts ibus itself, `org.gnome.desktop.input-sources sources "[('ibus','libpinyin')]"`. ibus-hangul begins
  in Latin (`initial-input-mode`), and a test's keys go through the seat's virtual keyboard as `keyval`s.
- A place given for `show_window_menu` is the window's surface's, which begins under the bar.

## termbench

- Where the linker puts a build's functions moves a row by up to 5 %, on every scene at
  once: `go build -ldflags=-randlayout=N` for five values of N, of each build, compared
  as groups, tells that from a cost. A change of two tests a frame read 1.4 % slower in
  one layout and 0.3 % faster over five.
- termbench's backend answers no probe, so its rows encode without REP: a REP
  row is a termbench built with the overlay `render-eval/repon.sh` prints, under
  a `go.work` naming the checkout.
- Bubble Tea's renderer never draws sooner than 1/120 s after its last draw, so
  no flag runs it back to back, and its process CPU holds a cold wake a frame.
  Set against a back to back wall time it read 31 to 79 times the module at
  120x40 truecolor; on one clock it is 2.5 to 15, a bare tick's CPU included.
- A sink's prebuilt frames hold no pointers: tcell frames of `{string, Style}` a
  cell are scanned on every collection tcell's own garbage starts, and at 240x66
  ran up to 12 % slower than converting in the loop, where indexes into the
  scene's distinct cells run 3 to 18 % faster. `GOGC=off` tells the two apart.
- That the libraries draw one screen is checked by teeing each null writer into
  an emulator (`charm.land/cvt`) and comparing its grid with the scene's cells.
  Bubble Tea with no tty input takes its output for a cooked tty and moves down
  with a bare NL: map NL to CR NL first, or its rows land shifted.
- tcell takes a run of changed cells in one style as a string (`PutStrStyled`,
  one lock a run) where the row is ASCII throughout and its string was built
  before timing: `text` runs 19 to 25 % faster. A run with a rune past ASCII
  allocates in tcell, and those rows stay on `Put`.
- A scene that scrolls keeps its rows distinct: ultraviolet finds a scroll by
  matching a row of the old screen to one of the new by hash, and only a row
  whose hash comes once on each. `text` stepped 7 through a 91-rune line (7 x
  13), every row came 3 times on 40 rows, and Bubble Tea redrew the screen:
  6,216 bytes a frame, 283 once the step was 11.
- Looked for in tcell v3.6.0 and Bubble Tea v2.3.0 and not there: a view that is
  not a string, an option on Bubble Tea's renderer (its scroll search hashes
  every row every frame, 47 % of `idle`), a `Put` of many styles under one lock.
  `GOGC=off` is worth 9 to 15 % to tcell and 1 to 2 % to Bubble Tea, `-procs 4`
  nothing.

- A page scene changes each cell in place, by a pattern no row repeats at one distance:
  a row that comes again elsewhere is scrolled and its cells are never drawn. Its frames
  share one plane: 126 KB of its own to each would time the memory they lie in.
- On a shared VM two binaries compare only run in turn: alternate them five
  times, each pinned to one core (`taskset -c 1`), and take the median of the
  medians. One after the other, a 10 % change is noise.
- A cloud VM may run a pinned binary at two speeds, half again apart, minutes at
  a time: twenty rounds' medians then swing by 30 % for one build, and the least
  of them agrees between two copies of it within 4 %.
- ncurses' `setcchar` clears its target before it reads the characters, so a
  `cchar_t` cannot take its own `chars`: set `ext_color` and the pair bits of
  `attr` by hand, as `setpair` in `native/ncurses.c` does.
- ncurses without its scroll search: a terminfo entry with `csr`, `ind`, `ri`,
  `il` and `dl` taken out (`infocmp -x`, edit, `tic -x -o DIR`), run with
  `TERMINFO=DIR`.
- A pass of every row, each library's two and the paced ones, takes 47 minutes
  on a 4-vCPU VM, 26 of them the paced rows. An idle shared VM still slows a
  few rows of a pass by 40 to 70 %, neighbors in the run together and their
  `min` with them: read a row three times and keep the middle one.
- A native harness's `-rec` stream ends each frame with the APC
  `ESC _ TBF ESC \`, which emulators ignore: `check` splits on it to compare
  frame by frame.

## The Windows console

- The console backend is tested under Wine on a pty (Python's `pty.fork`, `wine
  t.exe -test.v` from the package directory, for `testdata`): without a pty a
  Wine program has no console and the console tests skip. `WriteConsoleInputW`
  puts any record in the input, which is how a test types. `wine wineconsole
  /abs/path/prog.exe` under Xvfb is the windowed console.
- Wine 9.0's console is no VT input host: with `ENABLE_VIRTUAL_TERMINAL_INPUT`
  an arrow is still a press with no character. It keeps 80x24 whatever the
  pty's size and sends a size record for `SetConsoleScreenBufferSize` and for
  its window's resize. Byte 0x03 at the pty ends its input. A hangup, and its
  window closed, kill the program with no `CTRL_CLOSE_EVENT`: a close is played
  by `CreateThread` at kernel32's `CtrlRoutine` with the event's number.
- A test typed with `WriteConsoleInputW` uses presses with virtual key 0 and a
  repeat count of 1, which a console host that translates what is written to it
  hands on unchanged.
- A test added for one run without a file in the tree: `go test -overlay` with
  a JSON that maps a path that does not exist to a scratch `_test.go`.

## FreeBSD in a machine here

- FreeBSD runs under `qemu-system-x86_64` with no KVM (`-accel tcg -cpu
  Nehalem`; with `-cpu max` its `sshd -t` segfaults): the release's
  `BASIC-CLOUDINIT-ufs.qcow2`, a `cidata` ISO (`genisoimage -volid cidata`) whose
  `user-data` adds a key and `runcmd` lets root in, `hostfwd` to its port 22.
  It boots in two minutes; tests are cross-built (`GOOS=freebsd go test -c`) and
  copied in with `testdata/`.
- pkg builds its catalog there for a quarter of an hour (`Compressing files`).
  Packages are resolved on the host instead, from `packagesite.pkg` (zstd, a JSON
  line a package with its `deps` and `repopath`) under
  `pkg.freebsd.org/FreeBSD:15:amd64/quarterly`, copied in and put in by `pkg add
  -M`. The window's tests want `xorg-vfbserver`, `setxkbmap` and `xclip`, and for
  GL `mesa-libs`, `mesa-dri` and `llvm19`, `mesa-libs` again once those are in.
- `kill -STOP` keeps an idle guest off the cores the host measures on, where qemu runs under
  `setsid`: a session's own background command that stops is taken for ended, and killed.
- It has no `/dev/ptmx`: `posix_openpt` is a system call. A session leader's
  exit revokes its terminal, so a harness reads the termios through the master.
  A process's own cost is `getrusage`'s context switches; emulation stretches
  CPU time, not counts.

- callgrind counts the parser's instructions where two builds sit a percent
  apart in time: `GODEBUG=asyncpreemptoff=1 GOMAXPROCS=1 valgrind
  --tool=callgrind --toggle-collect='*parseInput*'` over a fixed
  `-test.benchtime`. A paste's count moves with the collector's marking;
  `callgrind_annotate` shows `parseInput`'s own equal.
- Android's Generic.kcm gives each keypad key with Num Lock off a fallback
  (`fallback MOVE_END`), the key the system sends on when a view refuses one.

## Clusters, links and the plane

- The columns a terminal gives a cluster, by a cursor report after each (Alacritty
  0.13.2, kitty 0.32.2, tmux 3.4, VTE 0.76, xterm 390):

  ```
                            Alacritty  kitty  tmux  VTE  xterm
  e, U+0301                 1          1      1     1    1
  U+0915 U+093E             2          1      2     2    2
  a heart, U+FE0F           1          2      2     1    1
  a flag                    2          2      2     2    2
  a thumb, a skin tone      4          2      2     4    4
  three people by joiners   6          6      2     6    6
  a syllable of three jamo  2          4      2     2    2
  ```
- An xterm before 395 (Ubuntu 24.04's is 390) takes an SGR sub-parameter it does not
  know as SGR 30: text under `4:3` or `58:2::R:G:B` turns black until its foreground is
  sent again.
- tmux widens the cell before U+FE0F, and before 3.5a blanks the column past the pair
  for it, not the pair's own: `cluster` erases that one. kitty hides the cell after a
  U+FE0F sent in one column. With auto-wrap off tmux's cursor stays in the last column,
  so a mark drawn there goes to the cell before it, which `mend` draws again.
- The model's three kinds of terminal (`joinsNone`, `joinsMarks`, `joinsAll`) stand for
  those. Most faults came from random seeds and no fuzzer: `f.Add` of some 1,200 in each
  of four processes, uninstrumented, is 290,000 frames in 50 seconds, where the fuzz
  target runs 2,400 seeds in 45.
- `span`'s loop keeps no rune across a call: reading the cell's again after `glyph` spills
  it and costs plasma 0.15 to 2.6 % more instructions. `glyph` answers with a negative
  column where a cluster ended the segment, the one thing the loop tests. `irbench.sh`
  shows such a cost and no clock here does.
- A host that embeds `*terminal.Frames` and has a `Flush` of its own needs a
  `FlushExtras` too: `NewWithHost` finds the embedded one, which passes that `Flush` by.
- Terminals are pictured on an Xvfb each, all at once, with `import -window root`, one
  program's frame with clusters against the same frame with letters: what differs is
  where a cluster lies. xfce4-terminal opens at 88 columns and settles at 90, so the
  program waits before it reads `Size`; tmux's own grid is `capture-pane -p`, since xterm
  under it draws a joined emoji wider than tmux counts it.

## The terminal's own colors

- What a terminal answers is read by a script on its `/dev/tty` that writes a question and DA1 and
  logs each read with its time. VTE runs a program by `Vte.Terminal` from `gir1.2-vte-2.91`, under
  the system's own Python (`/usr/bin/python3.12`), which `python3` may not be. foot needs a Wayland
  seat, which weston has on Xvfb by `--backend=x11` and not by `--backend=headless`.
- Which bytes behind a cut answer are the terminal's is told by the read they came in. What no
  read tells apart, hex digits typed in the read of an answer that ends in some, goes with it.

## Cursor, title and clipboard

- A cursor call sent alone shows only in what a terminal was sent: scratch's
  `render-eval/cursorout.py` nests alterm and counts them. A frame that changed no cell
  is its cursor's move with no update around it, and ends with the pace's status request
  as any frame does; a move with no request behind it is a call's.
- A test never orders a cursor call against its frame's cells: one over `cursorWait` ahead
  goes alone, first. A binding's first calls take that long, 0.8 to 1.9 ms from Python's
  to its `flush` on a fast machine. A slow CI is played by a 2 ms sleep before the flush.
- A test reads what it compares with before its program can change it: `forkpty`'s child
  may run ahead of its parent, and a termios read late was the program's raw one, once in
  some thirteen of CI's runs on FreeBSD. `pty.c`'s shell waits for a line first.
- xterm answers DECRQSS (`ESC P $ q SP q ESC \`) with its cursor's shape, and
  `CSI 21 t` with its title once run with `-xrm 'XTerm*allowWindowOps: true'`. tmux
  3.4 answers neither: `display -p '#{pane_title}'` reads its title.
- OSC 52 under Xvfb: Alacritty takes a copy only while its window has the focus, so
  a manager runs and `xdotool windowfocus` comes first; xterm needs
  `allowWindowOps`, kitty `clipboard_control=write-clipboard`, tmux `set-clipboard
  on`, whose `show-buffer` then holds it. The longest taken: tmux 786,425 bytes,
  xterm between 99,000 and 150,000, Alacritty and kitty 2 MB and more.
- `import` rings the bell three times a picture (`-silent` keeps it): a listener on
  `XkbBellNotify` hears those too.
- What an idle Go process wakes for settles in some fifteen seconds: 60 times in ten
  seconds just started, 10 to 15 later. `voluntary_ctxt_switches` of each thread in
  `/proc/self/task` counts them, read around a raw `nanosleep`, which is no timer of
  Go's.
- A terminal at hand answers a status request as late as a link only while it starts
  or works: software GL at 1920x1080 kept kitty's answers past 98 ms under frames of
  every cell, and one asked little after 100 ms of quiet came in 4. What tells a
  local terminal from a link by time is tried in several at once, under load.
- Playwright's `evaluate` is a user gesture to Chromium: what a page may do before
  one, a sound above all, is tried by the page's own timers.
- A drawer's cell frame and the raster are set against each other under every shape
  in `glyph`'s tests, and a page's WebGL against its 2D in Chromium by screenshots,
  which differ by 1 in 255 with no cursor too.

## The input wait

- Go's poller asks epoll for writes as for reads, edge by edge, of every file
  it holds: a tty in it wakes a thread each time the terminal has taken output,
  which `strace -f -e trace=epoll_pwait` shows as `EPOLLOUT` alone. An epoll fd
  is never writable, and `os.NewFile` puts a non-blocking one in the poller.
- Go's poller on FreeBSD takes no kqueue (it asks every file for writes, which a
  kqueue refuses), so the terminal's input is in it directly and its write wait
  is deleted from the poller's kqueue: `kevent` with `EV_DELETE` succeeds on the
  one descriptor that holds it. `/dev/fd` hands back the same description there;
  `FIODGNAME` names the device to open again.
- `File.Fd` puts a file back in blocking mode and its deadlines stop working:
  `SyscallConn` reaches the descriptor without that. A deadline already passed
  fails a read before it looks at the descriptor.
- What the runtime's monitor thread costs shows per thread in
  `/proc/PID/task/*/schedstat` (CPU ns, wait ns, times scheduled): one thread
  with most of the process's slices and `nanosleep` in its `syscall` file.

## Tests

- A test over a host is deterministic with an unbuffered `Events` channel: a
  send returns once the Terminal is done with the event before it.
- Where termbench's rounds swing past what a change could cost, `Flush` itself is
  counted: callgrind's `--toggle-collect` on a `go:noinline` function around it, over a
  backend that drops, reads a frame to the instruction, with `GOGC=off` or a collection
  is in it. A stack that moves may lose it some frames, 1 to 3 % of a recorded scene's:
  a run is whole where `changedWords`' own count is the most of several.
- A mutant under `go test -overlay` that posts nothing leaves its test waiting on a
  channel for ten minutes: `-timeout 20s`.
- A test of time runs in a `testing/synctest` bubble: a Terminal over a fake backend
  lives whole in one, its reader and writer too, if its `Fini` comes before the
  bubble ends. `linkBackend` answers there a chosen round trip late.
- A test that polls a Terminal's state under its `mu` while other goroutines
  loop on its calls reads it tens of milliseconds late: a backend's own method
  signaling from inside the call (its `Fini`, its `suspend`) is the cue.
- What a terminal repeats is asked from inside it: a rune, `CSI 8 b` and a cursor
  report. xterm 390, kitty 0.32, Alacritty 0.13, VTE 0.76, st 0.9, mlterm 3.9 and
  tmux 3.5a repeat any rune, tmux 3.3a and 3.4 ASCII alone, screen and urxvt none.
- A test that finds a frame by its rune in what was written draws runes no
  sequence holds (`α`, `β`): `Init`'s REP probe writes `b` and `c` to a
  terminal that can be asked.
- A test added to `span`'s per-cell loop costs more than its instructions: the
  calls on its other paths make Go spill the loop's values at every merge. A
  compare with the cell before cost text 15 to 20 % and plasma in 256 colors 7
  to 12 %, with no repeat sent; `nextRun`'s search ahead of the loop is within
  noise. The loop moved into a function of its own cost `sparse` 4.6 %, a call
  for each of its many short segments. Compare a change there with
  `render-eval/encvar.sh` and termbench, twelve rounds or more.
- A value `span`'s non-ASCII path still needs after a call is spilled before the
  ASCII test, a store each ASCII cell: an inlined `utf8.AppendRune` there carries
  a `growslice` that needs the rune, as a read of the cell after `CellRune` needs
  its index. Hand the rune to the call and branch on what it returns. `go tool
  objdump -s 'outputBuffer\)\.span$'` of an eval test binary shows the store
  beside `CMPL R9, $0x5f`, the ASCII test.
- A test on `appendStyle`'s colors-only path, two instructions a call, cost 256
  colors 2 to 4.5 % in time and truecolor nothing, as its registers moved around
  the `reduced` calls: an attribute change goes to `appendAttrs`, off that path.
  Instruction counts missed it; termbench's rows in 256 colors caught it. A loop
  over a table of every style costs each change a pass of its rows, sparse 2 %
  for one more: `appendDelta` walks the bits that changed (`m &= m - 1`).
- `callgrind_annotate --auto=yes <file>.cg output.go` gives each line's count of
  an `irbench.sh` run, which tells a branch's cost from a spill's. A change
  elsewhere can add alignment NOPs to a function that did not change (`CellRune`,
  two a call), and `range` over an array copies it to the stack (`range &table`).
- A row's `rowWide`, set where it may hold a wide rune, only lets `widen` run: kept
  too long it marks nothing in a row with no pair, so a mutant that clears it
  less changes no byte and survives by design.
- A fixture of symmetric glyphs passes a mirrored drawer: draw one that is not.
- `vt`, the screen fuzz's terminal, draws no color brighter under bold, so a
  palette foreground under 8 left as `3N` as bold comes on passes the fuzz: a
  golden stream holds its restatement (`TestAnAttributeChangeSendsWhatChanged`).
  An encoder change is proven by mutants of `output.go` under `go test -overlay`
  run against the fuzz's seeds, which alone reach every line of `scroll`,
  `moveCursorTo` and `appendDelta`.
- An SGR of colors is stored through `room`'s pointer with no bounds check, so a
  longer one (another form of color, a third color) raises `sgrRoom` first.
  `TestAnSGRIsStoredWithinTheBuffer` holds each store to the buffer at every
  capacity left, and `go test -gcflags=all=-d=checkptr` throws at one past the
  buffer's allocation. A number goes as a `[4]byte`, one move where a port has
  unaligned ones and bytes where it has none, which a `uint32` there would fault on.
- An encoder's bytes are set against a tag's by one overlay test run in both
  checkouts, which hashes what `flush` writes over random frames and what
  `appendStyle` writes over random pens, in each mode. It reaches what no test
  here does: `clear` with an RGB color in 16 and in 256 colors, and palette
  indexes 8 and 15 at `appendColor`'s edges, whose mutants pass the package's tests.
- Work an encoder does on every frame is measured on `idle` and `sparse`, not only
  `plasma`: three sampled row compares a frame cost `idle` 9 %, and a move pricing
  every form where a forward along the row always wins cost `sparse` 7 %. termbench
  has no profile flag: an overlay of its `main.go` that starts
  `pprof.StartCPUProfile` around `runEncode` profiles one scene.
- `android.DefaultCell` is 12 dp, so at density 1 a view draws at 6x12: a test that wants
  12x24 cells runs at density 2.
- `Frames.Take` of 160x45 cells all changed took 75 µs, and each thing added to a
  record showed: an append a word where two words go in one, or a look at both
  neighbors a cell where a run's ends do, 20 to 25 % each.
- A `tui` refactor is checked against HEAD's: copy HEAD's `tui` and the working
  one into a scratch module (`git show HEAD:tui/x.go`), draw each widget from
  both on random inputs into two identical buffers and compare them cell by
  cell. A change meant to show is patched into the old copy until nothing else
  differs; a space's foreground, dim and bold do not show, so compare those.
- A `Theme` an app reads a role or a glyph from is `Full()` first: a role left
  unset is the zero `Style`, and `Glyphs.Line` left unset is `LineNone`, which
  draws nothing. A widget takes `Full()` itself.
- `StatusBar` fills its row: what an app draws on that row goes after it.
- What an exit leaves of the terminal is read on a pty: render-eval's `ttyleft`
  runs a program, answers its requests, types keys and sends a signal at set
  times, then prints the termios flags and the screen modes left. A panic on a
  goroutine of the package's own ends the process, so its test runs the test
  binary again (`TERMINAL_TEST_CRASH`) and reads that run's output.
- What an exit leaves its shell to read is counted under the shell: ends by the hundred, a
  `read -rs -t 0.05 -N 256` after each, in a few tmux panes and in each real terminal on an
  Xvfb of its own. How soon the program ends decides it, and the terminal: ended 0.1 ms
  after `Init`, one in two was left an answer in Alacritty, one in forty under tmux. VTE
  answers `CSI ? 1004 h` itself, with `CSI I` or `O`, and foot and others may.
- What a terminal does to its screen on a resize shows only in that terminal:
  run the program in it under Xvfb, shrink it with `xdotool windowsize --sync`
  and take it with `import -window`. Alacritty, xterm and tmux all keep the
  cursor's row as rows go, so a cursor left low scrolls the screen up.

## A Linux console

- What a console shows is seen on one, not in xterm under `TERM=linux`: qemu without KVM boots
  Ubuntu's `linux-image-unsigned-*-generic` in ten seconds with an initramfs of busybox, `setfont`, a
  font and the program on `/dev/tty1`. `-vga std` with `vga=791` is a framebuffer, without it VGA's
  text mode; `sendkey` and `screendump` on the monitor type and take the picture.
- `fbcon=nodefer`, or `quiet` leaves the framebuffer to the first line written and a `setfont` before
  that fails. Debian's `Uni2-Terminus16` has 512 glyphs and no half block; the kernel's own font has
  `▀`, `▄` and code page 437's marks.
- `/dev/vcsa1`, sent out by the serial port, is the screen as the kernel holds it, a character and an
  attribute a cell: what is unseen is counted there, not looked for in a picture. Blue and red are the
  other way about in it, and a font of 512 glyphs takes a bit of the attribute.
- The attribute is `build_attr` of `drivers/tty/vt/vt.c`: italic, underline and dim each put a color
  in the text's place, in that order; then reverse, which leaves the brightness with the text; then
  bold, or a color of 90 to 97, flips it. So dim and reverse is no reverse, and black on red in bold
  is dark gray on red. `internal/sixteen`'s test holds it as `console`.
- A branch for 16 colors inside `reduced` cost 256 colors two calls a cell, as `RGBTo16` keeps it from
  being inlined: 12 % of plasma's instructions. `apart` takes their rows, off the others' path.

## The guard

- How a program's end looks to a shell is measured under the shell itself, bash, zsh and
  fish interactive on a pty, by the `stty -g` a command of theirs prints after each death,
  several shells at once so that they contend. A harness that filters its output hides
  the runs that failed: print a row for every run asked for, and count the rows.
- A lost race is read from the kernel's trace: `sched_waking`, `sched_switch`,
  `sched_process_exit` and the `ioctl` and `write` syscalls' events, `tracing_on` set to 0
  by the harness as it finds a shell raw. FreeBSD's is `ktrace -i -t cs`, `kdump -T`.
- What a Go process does right after a long wait is slow: `exitsyscall` wakes `sysmon`,
  which finds a goroutine on an old tick and preempts it, and one locked to its thread, as
  in an `init`, takes a turn through two other threads, 200 µs. A system call that waits
  for nothing goes by `RawSyscall` there.
- `runtime` writes a crash word by word, 64 writes for a small panic and 50,000 for a
  SIGQUIT over 500 goroutines, each to stderr and then to the crash output: anything that
  may wait at one waits at each.
- FreeBSD ends a record on a `SOCK_SEQPACKET` socket by `MSG_EOR` alone, fails `fstat` on a
  terminal it revoked, and drops with `TIOCFLUSH` what a pty's far end has not read, where
  Linux has handed most of it over. A shell written in Go starts its children with SIGTSTP
  ignored there, unless it takes the signal itself.
- Go's `syscall.ForkExec` hands a FreeBSD process its path for an `argv[0]` longer than
  that, so a run named `terminal-guard` by `/root/a` or `./t.test` is no guard and runs the
  program: the guard's start puts slashes ahead of a short path, and a test binary is run
  there by a whole one.
- `ensure` takes a guard that ended at once for one that is ready, both closing its line: a
  test that wants a guard looks a moment later whether it is still there.
- The keyboard of a real console is tried by hand: `/dev/tty8` in a container whose kernel
  has `CONFIG_VT`, and a `/dev/ttyvN` no `getty` has on FreeBSD, as the program's
  controlling terminal, killed as it leads its session and under a shell.
- A thread with a descriptor table of its own is still one the scheduler runs on. As its
  goroutine parks or ends it hands its P on, which wakes the poller by a write to its
  eventfd, by number (`netpollBreak`), and a collection it starts polls (`netpoll`): with
  either closed there the runtime throws, to a stderr closed there too, so status 2 and not
  a word. `strace -f -e trace=write` shows the write that failed; a loop of `holdEarly`
  with timers due died in one cycle of some 500.
- Go's epoll is told from a program's own by a pipe of `os.Pipe`, which Go puts in it:
  `/proc/self/fdinfo` lists what an epoll watches, a `tfd:` line each. Each descriptor is
  looked at behind an `fstat`, a file of no type being one of few: a `readlink` of each of
  a thousand took 4.6 ms. The holder's goroutine may allocate as it parks, so a
  collection can start on its thread: with the epoll closed there too, that ended it.

## fx

- `fx` is held to tunnel's bits: the same frames give the same cells. To change
  its drawing or its finishes, copy the last release's `fx` beside the new one
  in a scratch module, feed both random pictures, grades and things to draw, and
  compare every float32 by its bits and every cell. Leave out what no program
  draws (a width under zero, a coordinate past a million, light that is no
  number): the two part there by design, since the older drew what is no number
  and the newer draws nothing.
- A skip in a pixel's loop is written `!(q >= least)`, never `q < least`: what
  is no number passes the second and is added to the light.
- A kept picture is settled to none under 1e-30: left to halve it turns
  subnormal, and a `Present` took 24 times as long for some twenty frames.
- Benchmarks of `Present` move by half with what else the machine runs: compare
  two builds turn by turn, least of several.

