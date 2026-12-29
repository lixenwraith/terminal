# liblxt: the C ABI

The module's `Terminal` as a C library, for C, C++, Rust and any language with a
C FFI: a frame is one call over cells the caller owns, with no copy, and events
arrive in batches. `lxt.h` declares every call, `lxt.hpp` wraps them for C++20,
[`rust/`](rust/) holds the crates, [`python/`](python/) the Python package and
[`js/`](js/) the one for Node, Bun and Deno. [`examples/`](examples/) holds
lxt-play, one program in C, C++, Rust and Go to play the bindings side by side.

## Getting it

A release carries `lxt-VERSION-TARGET.tar.gz` (`.zip` on Windows) and
`SHA256SUMS`: `include/` holds the headers, `lib/` the shared library and the
static archive, `bin/` the [guard's](#the-contract) command on Linux and FreeBSD, and
`LICENSES/` what they carry, Go's runtime among it. The targets, by how far CI takes
each:

- Tier 1, tested on its system with the Rust crates: `linux-amd64`,
  `linux-arm64`, `freebsd-amd64`, `darwin-arm64`, `windows-amd64`.
- Tier 2, the same: `darwin-amd64`, `windows-arm64`.
- Tier 3, tested without the crates: `linux-386`, `windows-386`. Built alone, for
  want of a runner: `linux-arm` (ARMv7, hard float) and `android-arm64` (API 24,
  the shared library alone, as Go builds no C archive for Android; for a program
  in a terminal such as Termux).

For each tier-1 target a release also carries the Python wheel
(`liblxt-VERSION-py3-none-PLATFORM.whl`) and the npm packages
(`lixenwraith-lxt-*.tgz`), the shared library inside.

The Linux libraries need glibc 2.28 or later, 2.17 for `linux-386`. There is no
musl build, since Go's library start reads `argc` and `argv` from its
constructor's arguments, which musl does not pass, and none for `freebsd-arm64`,
where Go builds neither library.

Built from a checkout with Go 1.27.4 and a C compiler, in this directory:

```sh
go build -buildmode=c-shared -o liblxt.so .   # liblxt.dylib on macOS, lxt.dll on Windows
go build -buildmode=c-archive -o liblxt.a .
CGO_ENABLED=0 go build -o lxt-guard ./guard   # Linux and FreeBSD
```

`go build` writes a header of its own beside each library, named after it: keep
the libraries apart from `lxt.h`.

## Linking

- The archive: `cc app.c -Iinclude lib/liblxt.a -lpthread` on Linux and FreeBSD,
  no more on macOS, and `-lwinmm -lntdll -lws2_32` with MinGW on Windows. A shared
  library it is linked into takes `-Wl,-z,nodelete` on Linux and FreeBSD, as
  `liblxt.so` has, or a `dlclose` unmaps it under Go's threads.
- The shared library: `-Llib -llxt` and an rpath to `lib/`. Its name is
  `liblxt.so` on Linux and FreeBSD and `@rpath/liblxt.dylib` on macOS. On Windows
  MSVC links `lxt.dll` through `lxt.lib`, and MinGW links the DLL itself.
- Loaded at run time (`dlopen`, `LoadLibrary`, an FFI): every call `lxt.def`
  lists is exported, and nothing else is documented.

```c
#include "lxt.h"

int main(void) {
	lxt_terminal *t = lxt_new(-1);
	if (lxt_init(t) != LXT_OK) return 1;
	int cols, rows;
	lxt_size(t, &cols, &rows);
	lxt_cell cells[cols * rows];
	for (int i = 0; i < cols * rows; i++)
		cells[i] = (lxt_cell){'.', {255, 176, 0}, {20, 24, 28}, LXT_ATTR_BOLD};
	lxt_flush(t, cells, cols, rows);
	lxt_event ev[16];
	for (;;)
		for (int i = 0, n = lxt_poll(t, ev, 16, -1); i < n; i++)
			if (ev[i].type == LXT_EVENT_CLOSED || // a kill or a hangup
			    (ev[i].type == LXT_EVENT_KEY && ev[i].rune == 'q')) {
				lxt_free(t);
				return 0;
			}
}
```

## The contract

- Calls: every call is safe from any thread, and one thread polls a handle. A call
  returns `LXT_OK` or a count, or `LXT_EFAIL` (`lxt_error` says why),
  `LXT_EINVAL` or `LXT_EFORK`; a panic in the library is a failure, never a
  crash. A handle freed names nothing: its calls return `LXT_EINVAL`.
- Frames: a cell is 12 bytes, as `lxt_cell` lays them out, `cells[y*cols + x]`.
  `lxt_flush` never waits on the terminal and keeps nothing of the cells once it
  returns; a frame of another size than the terminal's is dropped.
- Clusters, links and underlines in a color: they are the Go package's, as the
  [README](../README.md#clusters-links-and-underlines-in-a-color) has them. A cell's
  `rune` from `LXT_CLUSTER_FIRST` on is a number `lxt_set_cluster` names, and
  `lxt_flush_extras` takes 8 bytes beside each cell, `lxt_extra`: a link's number,
  which `lxt_set_link` names, and its underline's color. The two naming calls return 1
  where the number names one now and 0 where not, which the wrappers give as a bool.
- The cursor: `lxt_show_cursor`, `lxt_move_cursor`, `lxt_set_cursor_shape` and
  `lxt_set_cursor_color` hold from frame to frame, and a shown cursor's frame ends at
  it, inside its own update. A program places it ahead of `lxt_flush`. A terminal is
  asked for a block where the shape is hollow. The wrappers take no color, `None` or
  `null`, for the terminal's own, C++ an `on` of false.
- The terminal's own colors: `lxt_ask_colors` asks for them and `lxt_color` gives each as it
  was answered, at an `LXT_EVENT_COLORS`, as the
  [README](../README.md#the-terminals-own-colors) has them; the wrappers give one that is not
  known as `None` or `null`, C++ as an empty `std::optional`.
- Title, clipboard and bell: `lxt_set_title`, `lxt_copy` and `lxt_bell` are the Go
  package's, as the [README](../README.md#title-clipboard-and-bell) has them: a
  title is text alone, cut at 1024 bytes, and `lxt_fini` gives the terminal's own
  back; a copy goes whole, or past 512 KiB not at all, and `lxt_copy` returns 1 where
  it went and 0 where it did not, which the wrappers give as a bool and raise nothing
  for. No call says whether the terminal took it.
- Text and fill: `lxt_text` and `lxt_fill` draw in an `lxt_region` of the
  caller's cells as the Go package's `tui.Region` does, a rune a cell, cut to the
  region; a wide rune draws as a cell draws one alone. They need no terminal and
  are for a caller whose own cell writes cost a call each, an interpreter's:
  `lxt.hpp` and the `lxt` crate wrap neither.
- Events: they wait in a queue of 1024, past which one is dropped, as the Go
  package's own reader drops one. `lxt_poll` takes a batch; a paste's, an
  error's or a key's text lives until the next poll on the handle. `lxt_ready`'s
  descriptor is readable while any wait, for epoll, kqueue or an event loop, and
  `lxt_wake` ends a poll from another thread. An `LXT_EVENT_CLOSED` is the last event:
  every later poll returns one at once, and the descriptor stays readable.
- `LXT_EVENT_MOUSE_LEAVE`, the pointer gone from a window, is Go's: no terminal says
  so, and `lxt_poll` never returns one. So are the calls the window alone has, as
  `Paste`, `AskSelection` and `SetBackdrop`: the library opens none.
- Keys in full: asked for with `LXT_KEY_REPORT_FULL`, a key event names the key
  apart from what it types, `LXT_KEY_REPORT_FULL` in its `report`: `rune` its
  character unshifted, `shifted` and `base` the one Shift types and the base
  layout's in its place, `text` what it types and `mods` every modifier held, as
  the [README](../README.md#keys-in-full) has them.
- Threads: the library runs Go's runtime, which starts a few threads of its own;
  a frame allocates nothing, so its collector stays idle.
- Unloading: those threads run from the load, so on every system the library stays
  until its process ends. Freeing it (`dlclose`, `FreeLibrary`) does nothing and
  resets nothing, a second load is the same library, and on Windows its file stays in
  use.
- Fork: a child forked after the library loaded has none of those threads, and a
  call into Go there would hang: every call in it returns `LXT_EFORK` (`NULL`
  from `lxt_new`) at once. A child that runs another program (`posix_spawn`, or
  `fork` then `exec`) is unaffected.
- Signals: while a terminal is initialized the library takes SIGWINCH, SIGTERM
  and SIGHUP, and SIGCONT during `lxt_suspend`. Go's handler for a signal it takes
  hands nothing on to one installed before, so the program's own handlers for
  them do not run: `lxt_on_resize` hands each size change on, on a thread of the
  library's. From load, Go's runtime handles SIGSEGV, SIGBUS, SIGFPE, SIGPIPE and
  SIGURG, passing a fault outside Go to the handler that was there before; a
  handler the program installs must set `SA_ONSTACK`, which Go's threads need.
- Kill and hangup: SIGTERM and SIGHUP are taken as the Go package takes them: each
  arrives as an `LXT_EVENT_CLOSED` for the program to end by, `lxt_fini` restoring
  the terminal, and one ignored as the library loaded, as under nohup, stays
  ignored. The library has read that event by the time a second comes, so it is
  the third before `lxt_fini` that resets the terminal and ends the program as the
  signal would have. `lxt_set_signals(t, 0)`, before `lxt_init` or after, leaves
  both to a host that handles them itself.
- The tty: in raw mode Ctrl+C is a key (`LXT_KEY_CTRL_C`), never SIGINT. While a
  terminal is initialized the program reads nothing from stdin, and it flushes its
  own stdio before `lxt_init`. A crash path that cannot reach `lxt_fini` calls
  `lxt_emergency_reset`.
- The guard: `lxt_guard(t, path)` has a second process give the terminal back when the
  program dies by any means ([the guard](../README.md#the-guard)). A library's binary is
  the program that loaded it, so its guard is a command, `bin/lxt-guard` of a release
  archive for Linux and FreeBSD, which a program ships and names by its absolute path; the
  wheel and the npm packages hold none. It is a child of the program's: a `wait` for any
  child may find it, and a SIGCHLD comes as it ends. The wrappers' call is `guard`.
- Key releases: a console's keyboard goes raw under a guard alone, so the console source
  is taken once `lxt_guard` named one, and releases come from the terminal's protocol
  until then ([key releases](../doc/key-releases.md)).
- Runtimes: two Go libraries in one process each bring their own, and two Go
  archives do not link into one program.
- Versions: `lxt_abi()` is the library's, and a program refuses a major not its
  own. While the library is in development, with no program outside this
  repository, a release may break it under the same version; from then on
  `LXT_ABI_MAJOR` changes with every break, which v0 allows at any release.

## C++

`lxt.hpp` needs C++20. `lxt::Terminal` frees its handle as it goes and owns its
resize hook, a `std::function` whose replacement waits for a call in flight;
frames are `std::span<const lxt::Cell>`, with a `std::span<const lxt::Extra>` beside
them or none, timeouts `std::chrono`. Nothing throws,
and an exception out of the hook ends the program rather than unwinding into the
library.

## Rust

`lxt-sys` declares the calls; `lxt` is the API: a `Terminal` that is `Send` and
`Sync`, `Cell` and `Extra`, an `Event` enum, `on_resize` with a closure. Its build links
`LXT_LIB_DIR` (a release archive's `lib/`) or, without it, an archive `go build`
makes from this checkout; an MSVC target links the DLL and takes `LXT_LIB_DIR`.

## Python

[`python/`](python/) is the package `liblxt`, over the shared library by cffi in ABI
mode, so one wheel a system serves every Python from 3.9: `wheel.py ARCHIVE` packs
it from a release archive, the library inside, and `LXT_LIBRARY` names another.
Its constants are `lxt.h`'s less their prefix. A FreeBSD wheel carries the
release it was packed on, as pip there takes no other.

- `Frame(cols, rows)` holds the cells: `cells[i].rune` through cffi, `buffer`
  for a `memoryview`, and where numpy is installed `numpy()`, a `(rows, cols)`
  array of `cell_dtype()` over the same memory. `Frame(cols, rows, array)` lays
  one over an array's own.
- `text` and `fill`, on a frame or a `region` of it, are `lxt_text` and
  `lxt_fill`; a `bg` of `None` keeps each cell's background.
- `extras[i]`, `lxt_extra`'s `link`, `under` and `kind`, is made as a frame's is first
  asked for, and goes with the frame's cells from then on.
- `Terminal` is a context manager, initialized on the way in and restored on the
  way out, ahead of a traceback. `poll(timeout)` waits in the library with the
  interpreter's lock released; `await apoll()` waits on asyncio through
  `lxt_ready`, and on Windows, whose loops watch sockets alone, in a thread of
  the loop's executor. A resize is an event; there is no hook.
- Ctrl+C is `KEY_CTRL_C`, never `KeyboardInterrupt`: the tty is raw and sends no
  SIGINT. One sent from outside raises once a call into the library has returned.
  Python installs its signal handlers with `SA_ONSTACK`, at any time.
- A terminal left open is restored as it is collected and as the interpreter
  exits. In a forked child (`os.fork`, `multiprocessing`'s fork) calls raise
  `liblxt.Forked`, and `fini`, `close` and that finalizer find nothing to finish.

## JavaScript

[`js/`](js/) is the package `@lixenwraith/lxt`, one API under Node, Bun and Deno
over each runtime's own way in. The package of a system
(`@lixenwraith/lxt-linux-x64`), an optional dependency, holds the addon and the
shared library; `build.sh ARCHIVE_DIR` builds and packs both from a release
archive, and `LXT_ADDON` and `LXT_LIBRARY` name others.

- Node: `lxt.node`, an N-API addon linked to the shared library beside it.
  `await terminal.poll()` resolves from the loop, by `uv_poll` on `lxt_ready`'s
  descriptor, or on Windows a wait on its event.
- Bun: `bun:ffi` over the shared library. Bun makes no call off its loop, so a
  Worker of each terminal waits in `lxt_poll`.
- Deno: `Deno.dlopen`, the wait `lxt_poll` as a nonblocking symbol; it runs with
  `--allow-ffi`, `--allow-env` and `--allow-read`.
- `Frame` is an `ArrayBuffer` of cells with `set(x, y, rune, fg, bg, attrs)`;
  `text` and `fill` are as Python's, a `bg` of `null` keeping the cell's.
  `setExtra(x, y, link, under, kind)` writes what a cell holds past them, which goes
  with the frame's cells from then on.
- A terminal still initialized as the process exits is restored. A resize is an
  event; there is no hook.
- Signals: none of the three sets `SA_ONSTACK`, and Go gives it to the handlers
  it finds as the library loads, which is at the package's first call, a
  `Terminal` made as a rule. So a program adds its listeners (`process.on`,
  `Deno.addSignalListener`) before that. The first listener of a signal added
  after has a handler without it, which a signal landing on one of Go's threads
  runs on a goroutine's stack: of 30,000 SIGWINCH and SIGUSR2 sent at a program
  drawing frames, 320 to 27,264 ended Node, Bun and Deno in each of eleven runs
  with the listeners added after, and all passed in each of twelve with them
  added before. Bun and Deno install their SIGWINCH handler as `process.stdout`
  is first read, which the package does as it is imported; Node has its own from
  its start.

## Cost

What a call and a frame cost each beside Go's own `Flush`, in nanoseconds: the
medians of seven runs at 120 by 40 in truecolor on a pseudo-terminal
(`testdata/host.py --bench 120x40 COMMAND`, of `testdata/bench.go` and
`bench.c`, `python/bench.py` and `js/bench.mjs`), on 4 cores of a 2.1 GHz Xeon
under Linux, with Python 3.13, Node 22.24, Bun 1.5.0 and Deno 2.9.9.

```
          frame   idle  call  text  fill  cell
Go       224330   3784     2    80  1340     2
C        227690   3531    66   144  1684     1
Python   253733   5139   409   999  1868   353
Node     263932   3621    97   308  1590     6
Bun      238933   4804    61   192  1533    11
Deno     256461   3947    77   298  1518     6
```

- `frame` is a flush that changes every cell, the median of 300 sent 3 ms apart,
  and `idle` one that changes none. A frame is Go's work whoever calls: it took 1
  to 18 % longer than Go's own, 3 to 40 µs, where Go's own ran from 186 to 235 µs
  between runs. At 80 by 24 it took 103 µs in Go and 114 to 139 from the others.
- `call` is `lxt_color_mode`: the crossing into Go costs C about 60 ns, and each
  runtime's own way in adds to that, 350 ns under Python.
- `text` draws 20 runes, `fill` the frame's 4800 cells, and `cell` writes one
  from the caller's side. A cell costs Python 353 ns, so a frame's cells cost it
  1.7 ms, seven frames: `text` and `fill` are for that. From JavaScript a cell
  written with `set` costs about its share of a `text`.

## Changing it

The constants in `lxt.h`, `lxt.def` and the crates' `consts.rs`, and what the
Python and JavaScript packages read of `lxt.h` (`python/liblxt/_abi.py`,
`js/abi.js`), are written from the Go package and the header: `go test -run
TestGeneratedFiles -update` rewrites them, and `go test` fails while they differ.
`go test` also builds both libraries and runs C, C++, a loader and a
pseudo-terminal against them. `release.sh TARGET` runs those tests and packs the
archive the release workflow ships; `packages.sh TARGET` then packs the wheel and
the npm packages from it and runs each package's tests and, on
`testdata/host.py`'s pseudo-terminal, its session.
