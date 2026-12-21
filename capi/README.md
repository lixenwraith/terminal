# liblxt: the C ABI

The module's `Terminal` as a C library, for C, C++, Rust and any language with a
C FFI: a frame is one call over cells the caller owns, with no copy, and events
arrive in batches. `lxt.h` declares every call, `lxt.hpp` wraps them for C++20,
and [`rust/`](rust/) holds the crates. [`examples/`](examples/) holds lxt-play,
one program in C, C++, Rust and Go to play the bindings side by side.

## Getting it

A release carries `lxt-VERSION-TARGET.tar.gz` (`.zip` on Windows) and
`SHA256SUMS`: `include/` holds the headers, `lib/` the shared library and the
static archive, and `LICENSES/` what they carry, Go's runtime among it. The
targets, by how far CI takes each:

- Tier 1, tested on its system with the Rust crates: `linux-amd64`,
  `linux-arm64`, `freebsd-amd64`, `darwin-arm64`, `windows-amd64`.
- Tier 2, the same: `darwin-amd64`, `windows-arm64`.
- Tier 3, tested without the crates: `linux-386`, `windows-386`. Built alone, for
  want of a runner: `linux-arm` (ARMv7, hard float) and `android-arm64` (API 24,
  the shared library alone, as Go builds no C archive for Android; for a program
  in a terminal such as Termux).

The Linux libraries need glibc 2.28 or later, 2.17 for `linux-386`. There is no
musl build, since Go's library start reads `argc` and `argv` from its
constructor's arguments, which musl does not pass, and none for `freebsd-arm64`,
where Go builds neither library.

Built from a checkout with Go 1.27.4 and a C compiler, in this directory:

```sh
go build -buildmode=c-shared -o liblxt.so .   # liblxt.dylib on macOS, lxt.dll on Windows
go build -buildmode=c-archive -o liblxt.a .
```

`go build` writes a header of its own beside each library, named after it: keep
the libraries apart from `lxt.h`.

## Linking

- The archive: `cc app.c -Iinclude lib/liblxt.a -lpthread` on Linux and FreeBSD,
  no more on macOS, and `-lwinmm -lntdll -lws2_32` with MinGW on Windows.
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
- Events: they wait in a queue of 1024, past which one is dropped, as the Go
  package's own reader drops one. `lxt_poll` takes a batch; a paste's, an
  error's or a key's text lives until the next poll on the handle. `lxt_ready`'s
  descriptor is readable while any wait, for epoll, kqueue or an event loop, and
  `lxt_wake` ends a poll from another thread. After `lxt_fini` a poll returns an
  `LXT_EVENT_CLOSED` of its own, whatever closed before.
- Keys in full: asked for with `LXT_KEY_REPORT_FULL`, a key event names the key
  apart from what it types, `LXT_KEY_REPORT_FULL` in its `report`: `rune` its
  character unshifted, `shifted` and `base` the one Shift types and the base
  layout's in its place, `text` what it types and `mods` every modifier held, as
  the [README](../README.md#keys-in-full) has them.
- Threads: the library runs Go's runtime, which starts a few threads of its own;
  a frame allocates nothing, so its collector stays idle.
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
- Key releases: a library runs no console guard, so the console source is never
  taken and releases come from the terminal's protocol
  ([key releases](../doc/key-releases.md)).
- Runtimes: two Go libraries in one process each bring their own, and two Go
  archives do not link into one program.
- Versions: `lxt_abi()` is the library's, and a program refuses a major not its
  own. While the library is in development, with no program outside this
  repository, a release may break it under the same version; from then on
  `LXT_ABI_MAJOR` changes with every break, which v0 allows at any release.

## C++

`lxt.hpp` needs C++20. `lxt::Terminal` frees its handle as it goes and owns its
resize hook, a `std::function` whose replacement waits for a call in flight;
frames are `std::span<const lxt::Cell>`, timeouts `std::chrono`. Nothing throws,
and an exception out of the hook ends the program rather than unwinding into the
library.

## Rust

`lxt-sys` declares the calls; `lxt` is the API: a `Terminal` that is `Send` and
`Sync`, `Cell`, an `Event` enum, `on_resize` with a closure. Its build links
`LXT_LIB_DIR` (a release archive's `lib/`) or, without it, an archive `go build`
makes from this checkout; an MSVC target links the DLL and takes `LXT_LIB_DIR`.

## Changing it

The constants in `lxt.h`, `lxt.def` and the crates' `consts.rs` are written from
the Go package: `go test -run TestGeneratedFiles -update` rewrites them, and `go
test` fails while they differ. `go test` also builds both libraries and runs C,
C++, a loader and a pseudo-terminal against them. `release.sh TARGET` runs those
tests and packs the archive the release workflow ships.
