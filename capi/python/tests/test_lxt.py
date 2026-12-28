"""The package without a terminal, as every system can run it: the cell's layout,
text and fill, the failure of init, the queue and a program's end. session.py beside
this file is its session on a pseudo-terminal, which capi/testdata/host.py plays."""

import asyncio
import subprocess
import sys
import unittest
from concurrent.futures import ThreadPoolExecutor

import liblxt as lxt

try:
    import numpy
except ImportError:
    numpy = None


def cell(frame, i):
    c = frame.cells[i]
    return c.rune, tuple(c.fg), tuple(c.bg), c.attrs


class Package(unittest.TestCase):
    def test_a_cell_is_the_c_cell(self):
        f = lxt.Frame(4, 2)
        f.cells[5].rune, f.cells[5].fg, f.cells[5].attrs = ord("x"), (1, 2, 3), lxt.ATTR_BOLD
        self.assertEqual(bytes(f.buffer)[60:72], b"x\0\0\0\1\2\3\0\0\0\1\0")
        self.assertEqual(len(f.buffer), 4 * 2 * 12)
        self.assertEqual((lxt.cell_rune("a"), lxt.cell_rune("\u0301"), lxt.cell_rune("\x1b")), ("a", "\ufffd", " "))

    @unittest.skipUnless(numpy, "numpy is not installed")
    def test_numpy_views_the_cells_and_lends_its_own(self):
        f = lxt.Frame(4, 2)
        a = f.numpy()
        a["rune"][1, 2] = ord("y")
        self.assertEqual((a.shape, a.dtype.itemsize, f.cells[6].rune), ((2, 4), 12, ord("y")))
        own = numpy.zeros((2, 4), lxt.cell_dtype())
        lxt.Frame(4, 2, own).text(0, 0, "hi", 0xFFFFFF)
        self.assertEqual("".join(map(chr, own["rune"][0, :2])), "hi")

    def test_text_and_fill_draw_cut_to_their_region(self):
        f = lxt.Frame(4, 2)
        f.fill(bg=0x102030)
        self.assertEqual(f.region(2, 0).text(1, 1, "h\u00e9llo", 0xFFB000, attrs=lxt.ATTR_BOLD), 5)
        self.assertEqual(cell(f, 7), (ord("h"), (0xFF, 0xB0, 0), (0x10, 0x20, 0x30), lxt.ATTR_BOLD))
        self.assertEqual((f.cells[6].rune, f.cells[3].rune), (ord(" "), ord(" ")))
        f.text(0, 0, "x", 196, bg=0, attrs=lxt.ATTR_FG256)
        self.assertEqual(cell(f, 0), (ord("x"), (196, 0, 0), (0, 0, 0), lxt.ATTR_FG256))
        sub = f.region(1, 0, 2, 2).sub(1, 1, 9, 9)
        self.assertEqual((sub.x, sub.y, sub.w, sub.h), (2, 1, 1, 1))
        with self.assertRaises(ValueError):
            f.fill(attrs=lxt.ATTR_WIDE)

    def test_init_without_a_terminal_fails_with_a_reason(self):
        code = "import liblxt\ntry:\n liblxt.Terminal().init()\nexcept liblxt.Error as e:\n print('reason:', e)\n"
        alone = {"creationflags": subprocess.DETACHED_PROCESS} if sys.platform == "win32" else {"start_new_session": True}
        run = subprocess.run([sys.executable, "-c", code], stdin=subprocess.DEVNULL, capture_output=True, text=True, **alone)
        self.assertRegex(run.stdout, r"reason: \S", run.stderr)

    def test_a_program_that_loaded_the_library_ends_with_status_0(self):
        # The import alone, several at once: Python ends, and frees it, as Go's threads start
        def start(_):
            return subprocess.run([sys.executable, "-c", "import liblxt"]).returncode

        with ThreadPoolExecutor(8) as pool:
            self.assertEqual(list(pool.map(start, range(50))), [0] * 50)

    def test_a_wake_ends_a_poll_and_a_closed_terminal_is_no_argument(self):
        t = lxt.Terminal()
        self.assertEqual(t.poll(0.001), [])
        t.wake()
        self.assertEqual(t.poll(), [])
        t.flush(lxt.Frame(1, 1))  # dropped, as before init
        self.assertIs(t.copy(lxt.SELECTION_PRIMARY, b""), False)
        for refused in (lambda: t.copy(lxt.SELECTION_PRIMARY + 1, ""), lambda: t.set_cursor_shape(lxt.CURSOR_HOLLOW + 1),
                        lambda: t.set_cluster(lxt.CLUSTER_FIRST - 1, "a"), lambda: t.set_link(0, "u:")):
            self.assertRaises(ValueError, refused)
        self.assertEqual([t.set_cluster(lxt.CLUSTER_FIRST, s) for s in ("e\u0301", "")], [True, False])
        self.assertEqual([t.set_link(1, s) for s in ("u:", "")], [True, False])
        f = lxt.Frame(2, 1)
        f.extras[1].link, f.extras[1].under, f.extras[1].kind = 1, (1, 2, 3), lxt.UNDER_RGB
        self.assertEqual(bytes(lxt.ffi.buffer(f.extras))[8:], b"\1\0\0\0\1\2\3\1")
        t.flush(f)
        with self.assertRaisesRegex(lxt.Error, "absolute"):
            t.guard("lxt-guard")
        t.fini()
        self.assertEqual([[e.type for e in t.poll()] for _ in range(2)], [[lxt.EVENT_CLOSED]] * 2)
        t.close()
        with self.assertRaises(ValueError):
            t.size()
        with self.assertRaises(ValueError):
            lxt.Terminal(lxt.COLOR_MODE_NONE + 1)

    def test_a_wait_cancelled_or_closed_leaves_the_loop(self):
        async def run():
            t = lxt.Terminal()
            with self.assertRaises(asyncio.TimeoutError):
                await asyncio.wait_for(t.apoll(), 0.05)
            waiting = asyncio.ensure_future(t.apoll())
            await asyncio.sleep(0.05)
            t.close()
            with self.assertRaises(ValueError):
                await asyncio.wait_for(waiting, 5)

        asyncio.run(run())


if __name__ == "__main__":
    unittest.main()
