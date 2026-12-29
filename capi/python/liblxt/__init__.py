"""liblxt is the terminal of github.com/lixenwraith/terminal over liblxt, by cffi in
ABI mode: a frame of 12-byte cells is one call, events come in batches from a
poll or on asyncio, and Ctrl+C is a key. The module's constants are lxt.h's less
their prefix; capi/README.md holds the contract."""

import asyncio
import os
import sys
import weakref

from cffi import FFI

from . import _abi
from ._abi import *  # noqa: F401,F403

ffi = FFI()
ffi.cdef(_abi.CDEF)


def _load():
    name = {"win32": "lxt.dll", "darwin": "liblxt.dylib"}.get(sys.platform, "liblxt.so")
    path = os.environ.get("LXT_LIBRARY")
    if not path:
        path = os.path.join(os.path.dirname(os.path.abspath(__file__)), name)
        if not os.path.exists(path):
            path = name  # wherever the system keeps it
    lib = ffi.dlopen(path)
    major, minor = lib.lxt_abi() >> 16, lib.lxt_abi() & 0xFFFF
    if major != _abi.ABI_MAJOR or minor < _abi.ABI_MINOR:
        raise ImportError(f"lxt: {path} has ABI {major}.{minor}, this package {_abi.ABI_MAJOR}.{_abi.ABI_MINOR}")
    return lib


lib = _load()


class Error(Exception):
    """A call failed, for the library's reason."""


class Forked(Error):
    """A call in a child forked after the library loaded, which has no terminal."""


def _check(rc, handle=None):
    if rc >= 0:
        return rc
    if rc == _abi.EFORK:
        raise Forked("lxt: called in a child forked after the library loaded")
    if rc == _abi.EFAIL:
        reason = ffi.string(lib.lxt_error(handle)).decode("utf-8", "replace") if handle else ""
        raise Error(reason or "lxt: the call failed")
    raise ValueError("lxt: an argument is invalid, or the terminal is closed")


def cell_rune(r):
    """The rune a cell draws for r: r itself, or a space or U+FFFD in its place."""
    return chr(_check(lib.lxt_cell_rune(ord(r))))


def emergency_reset():
    """Restores the controlling terminal from a crash path, where fini cannot run."""
    lib.lxt_emergency_reset()


def cell_dtype():
    """A cell as numpy lays it out, the 12 bytes of lxt_cell."""
    import numpy

    return numpy.dtype([("rune", "<u4"), ("fg", "u1", 3), ("bg", "u1", 3), ("attrs", "<u2")])


def _bytes(s):
    return s if isinstance(s, bytes) else s.encode()


def _text(r, x, y, s, fg, bg, attrs):
    b = _bytes(s)
    if bg is None:
        bg, attrs = 0, attrs | _abi.KEEP_BG
    return _check(lib.lxt_text(r, x, y, b, len(b), fg, bg, attrs))


def _fill(r, bg, fg, attrs):
    if bg is None:
        bg, attrs = 0, attrs | _abi.KEEP_BG
    _check(lib.lxt_fill(r, fg, bg, attrs))


class Frame:
    """cols by rows cells, cells[y*cols + x], zeroed in memory of its own or laid
    over buffer's: a bytearray, a numpy array of cell_dtype, anything writable.
    text and fill draw in the whole of it as a Region's do in its part, and leave its
    extras as they are."""

    def __init__(self, cols, rows, buffer=None):
        if cols < 0 or rows < 0:
            raise ValueError("lxt: a frame has no negative size")
        self.cols, self.rows = cols, rows
        if buffer is None:
            self.cells = ffi.new("lxt_cell[]", cols * rows)
        else:
            self.cells = ffi.from_buffer("lxt_cell[]", buffer, require_writable=True)
            if len(self.cells) < cols * rows:
                raise ValueError("lxt: the buffer is short of cols by rows cells")
        self._r = ffi.new("lxt_region *", (self.cells, cols, rows, 0, 0, cols, rows))
        self._extras = None

    @property
    def extras(self):
        """What each cell holds past its 12 bytes, extras[y*cols + x]: link, a number
        set_link names or 0, and its underline's color, under by an UNDER_ kind. They
        are made at the first use, and flushed with the frame from then on."""
        if self._extras is None:
            self._extras = ffi.new("lxt_extra[]", self.cols * self.rows)
        return self._extras

    @property
    def buffer(self):
        """The cells' bytes, for memoryview or struct."""
        return ffi.buffer(self.cells, self.cols * self.rows * ffi.sizeof("lxt_cell"))

    def numpy(self):
        """The cells as a numpy array of shape (rows, cols) over the same memory."""
        import numpy

        flat = numpy.frombuffer(self.buffer, dtype=cell_dtype(), count=self.cols * self.rows)
        return flat.reshape(self.rows, self.cols)

    def region(self, x=0, y=0, w=None, h=None):
        """The w by h cells at (x, y), cut to the frame; the rest of it by default."""
        w, h = self.cols - x if w is None else w, self.rows - y if h is None else h
        return Region(self, *_cut(0, 0, self.cols, self.rows, x, y, w, h))

    def text(self, x, y, s, fg, bg=None, attrs=0):
        return _text(self._r, x, y, s, fg, bg, attrs)

    def fill(self, bg=None, fg=0, attrs=0):
        _fill(self._r, bg, fg, attrs)


def _cut(px, py, pw, ph, x, y, w, h):
    if x < 0:
        x, w = 0, w + x
    if y < 0:
        y, h = 0, h + y
    return px + x, py + y, max(min(w, pw - x), 0), max(min(h, ph - y), 0)


class Region:
    """The w by h cells at (x, y) of a frame: text and fill draw in it, in the
    library, cut to it. Colors are 0xRRGGBB, or a palette index under ATTR_FG256
    and ATTR_BG256; a bg of None keeps each cell's background."""

    __slots__ = ("frame", "x", "y", "w", "h", "_r")

    def __init__(self, frame, x, y, w, h):
        self.frame, self.x, self.y, self.w, self.h = frame, x, y, w, h
        self._r = ffi.new("lxt_region *", (frame.cells, frame.cols, frame.rows, x, y, w, h))

    def sub(self, x, y, w, h):
        """A region inside this one, at (x, y) of it, cut to it."""
        return Region(self.frame, *_cut(self.x, self.y, self.w, self.h, x, y, w, h))

    def text(self, x, y, s, fg, bg=None, attrs=0):
        """Draws s from column x of row y, a rune a cell, and returns its runes."""
        return _text(self._r, x, y, s, fg, bg, attrs)

    def fill(self, bg=None, fg=0, attrs=0):
        """Draws a space in every cell."""
        _fill(self._r, bg, fg, attrs)


class Event:
    """An event as lxt_event holds one; text is a paste's, an error's, a guard lost's
    or a key in full's bytes, and a resize's size is x by y."""

    __slots__ = ("type", "mods", "action", "flags", "key", "mouse_button", "mouse_action", "rune", "shifted", "base",
                 "x", "y", "report", "source", "text")

    def __init__(self, e):
        self.type, self.mods, self.action, self.flags, self.key = e.type, e.mods, e.action, e.flags, e.key
        self.mouse_button, self.mouse_action, self.rune, self.x, self.y = e.mouse_button, e.mouse_action, e.rune, e.x, e.y
        self.shifted, self.base, self.report, self.source = e.shifted, e.base, e.report, e.source
        self.text = bytes(ffi.buffer(e.text, e.text_len)) if e.text_len else b""

    def __repr__(self):
        return "Event(" + ", ".join(f"{name}={getattr(self, name)!r}" for name in self.__slots__) + ")"


def _settle(waiter):
    if not waiter.done():
        waiter.set_result(None)


class Terminal:
    """The tty, its screen and its input. As a context manager it is initialized
    on the way in and restored on the way out, before a traceback is printed; left
    open, it is restored as it is collected or the interpreter exits."""

    def __init__(self, color_mode=-1):
        handle = lib.lxt_new(color_mode)
        if handle == ffi.NULL:
            raise ValueError("lxt: no such color mode, or a child forked after the library loaded")
        self._h = handle
        self._events = ffi.new("lxt_event[]", 64)
        self._waiter = None
        # lxt_free does nothing in a forked child, which has nothing to finish
        self._free = weakref.finalize(self, lib.lxt_free, handle)

    def __enter__(self):
        return self.init()

    def __exit__(self, *exc):
        self.fini()

    def init(self):
        """Enters raw mode and the alternate screen and starts reading input."""
        _check(lib.lxt_init(self._h), self._h)
        return self

    def fini(self):
        """Restores the terminal; in a forked child there is nothing to restore."""
        rc = lib.lxt_fini(self._h)
        if rc != _abi.EFORK:
            _check(rc, self._h)

    def close(self):
        """Finishes the terminal if it was not and releases it: its calls then raise ValueError."""
        lib.lxt_wake(self._h)  # a thread waiting in poll returns before its handle goes
        self._free()
        if self._waiter is not None:
            self._waiter.get_loop().call_soon_threadsafe(_settle, self._waiter)

    def size(self):
        size = ffi.new("int[2]")
        _check(lib.lxt_size(self._h, size, size + 1), self._h)
        return size[0], size[1]

    @property
    def color_mode(self):
        return _check(lib.lxt_color_mode(self._h), self._h)

    def frame(self):
        """A frame of the terminal's size."""
        return Frame(*self.size())

    def flush(self, frame):
        """Hands a frame over; it never waits on the terminal, and one of another size than the terminal's is dropped."""
        extras = ffi.NULL if frame._extras is None else frame._extras
        _check(lib.lxt_flush_extras(self._h, frame.cells, extras, frame.cols, frame.rows), self._h)

    def set_cluster(self, n, runes):
        """Has a cell whose rune is n, one of CLUSTER_MOST from CLUSTER_FIRST on, draw
        runes, one grapheme cluster, none for "", and returns whether n names one now.
        The next frame draws anew each cell on the screen that holds n."""
        b = _bytes(runes)
        return _check(lib.lxt_set_cluster(self._h, n, b, len(b)), self._h) == 1

    def set_link(self, n, uri):
        """Has an extra whose link is n, any but 0, lead to uri as set_cluster names a
        cluster: none past 2048 bytes, and the 4096 named last are held."""
        b = _bytes(uri)
        return _check(lib.lxt_set_link(self._h, n, b, len(b)), self._h) == 1

    def sync(self):
        _check(lib.lxt_sync(self._h), self._h)

    def clear(self, rgb):
        _check(lib.lxt_clear(self._h, rgb), self._h)

    def show_cursor(self, visible):
        """Shows or hides the cursor; a shown one's frame ends at it: place it ahead of flush."""
        _check(lib.lxt_show_cursor(self._h, visible), self._h)

    def move_cursor(self, x, y):
        _check(lib.lxt_move_cursor(self._h, x, y), self._h)

    def set_cursor_shape(self, shape):
        """Has the cursor drawn in a CURSOR_ shape; fini gives the terminal its own back."""
        _check(lib.lxt_set_cursor_shape(self._h, shape), self._h)

    def set_cursor_color(self, rgb):
        """Has the cursor in rgb, 0xRRGGBB, or for None in the terminal's own color, which fini
        gives back. At any rate of calls the last goes with the next frame, or on its own up to
        60 times a second."""
        _check(lib.lxt_set_cursor_color(self._h, rgb or 0, rgb is not None), self._h)

    def ask_colors(self, *which):
        """Asks the terminal for colors of its own: 0 to 255 its palette's, COLOR_FOREGROUND and
        COLOR_BACKGROUND. An EVENT_COLORS follows once it has answered for those it has, or two
        seconds on where it never does, and again as it tells of a change and one is another."""
        _check(lib.lxt_ask_colors(self._h, which, len(which)), self._h)

    def color(self, which):
        """One of the terminal's own colors as it last answered, 0xRRGGBB, None where it has not."""
        rgb = ffi.new("uint32_t *")
        return rgb[0] if _check(lib.lxt_color(self._h, which, rgb), self._h) else None

    def set_title(self, title):
        """Names the terminal's window, less control characters and cut at 1024 bytes."""
        b = _bytes(title)
        _check(lib.lxt_set_title(self._h, b, len(b)), self._h)

    def copy(self, selection, text):
        """Hands text to a SELECTION_ by OSC 52 and returns whether it went: none does
        past 512 KiB, before init or after fini. That is no word of its arrival: a
        terminal may be set to refuse it, and none says."""
        b = _bytes(text)
        return _check(lib.lxt_copy(self._h, selection, b, len(b)), self._h) == 1

    def bell(self):
        _check(lib.lxt_bell(self._h), self._h)

    def blocked_ns(self):
        return _check(lib.lxt_blocked_ns(self._h), self._h)

    def poll(self, timeout=None):
        """The events waiting, a list: after up to timeout seconds for the first,
        forever for None; empty on a timeout or after wake. The call holds no
        lock of the interpreter's, and one thread polls a terminal."""
        ns = -1 if timeout is None else max(int(timeout * 1e9), 0)
        n = _check(lib.lxt_poll(self._h, self._events, len(self._events), ns), self._h)
        return [Event(self._events[i]) for i in range(n)]

    async def apoll(self):
        """The events waiting, at least one, awaited on the running loop through
        the ready descriptor; on Windows, whose loops watch sockets alone, a
        thread of the loop's executor polls, and a cancel wakes it."""
        loop = asyncio.get_running_loop()
        while True:
            events = self.poll(0)
            if not events and sys.platform == "win32":
                try:
                    events = await loop.run_in_executor(None, self.poll)
                except asyncio.CancelledError:
                    self.wake()
                    raise
            if events:
                return events
            if sys.platform == "win32":
                continue
            fd, self._waiter = self.fileno(), loop.create_future()
            loop.add_reader(fd, _settle, self._waiter)
            try:
                await self._waiter
            finally:
                loop.remove_reader(fd)
                self._waiter = None

    def wake(self):
        """Has the poll waiting return empty, or the next one if none waits."""
        _check(lib.lxt_wake(self._h), self._h)

    def fileno(self):
        """A descriptor readable while events wait, for select or a loop's own
        watch; on Windows a manual-reset event's handle."""
        return _check(lib.lxt_ready(self._h), self._h)

    def set_mouse(self, mode):
        _check(lib.lxt_set_mouse(self._h, mode), self._h)

    def set_paste(self, on):
        _check(lib.lxt_set_paste(self._h, on), self._h)

    def set_focus(self, on):
        _check(lib.lxt_set_focus(self._h, on), self._h)

    def set_signals(self, on):
        _check(lib.lxt_set_signals(self._h, on), self._h)

    def set_key_report(self, report, allow):
        _check(lib.lxt_set_key_report(self._h, report, allow), self._h)

    def suspend(self):
        """Gives the screen back as Ctrl+Z does, until the shell continues the process."""
        _check(lib.lxt_suspend(self._h), self._h)

    def guard(self, path):
        """Has a second process give the terminal back when the program dies by any means:
        a release archive's bin/lxt-guard, at path, an absolute one. Before init or after,
        on Linux and FreeBSD; one that ends first is an EVENT_GUARD_LOST."""
        _check(lib.lxt_guard(self._h, os.fsencode(path)), self._h)
