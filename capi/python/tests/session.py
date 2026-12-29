"""A session on the terminal capi/testdata/host.py plays: a forked child refused
with nothing to finish, a title, a copy, a bell and a frame drawn, a cluster, an
underline's color and a link in it, then on asyncio
a key, Ctrl+C as a key, a resize, a key in full and a kill as the event to close
by."""

import asyncio
import os
import sys

import liblxt as lxt


def say(line):
    with open(os.environ["LXT_REPORT"], "a") as report:
        report.write(line + "\n")


def want(ok, what):
    if not ok:
        say("fail " + what)
        sys.exit(1)


async def first(t, kind):
    while True:
        for ev in await t.apoll():
            if ev.type == kind:
                return ev


async def session(t):
    want(t.size() == (80, 24), f"size {t.size()}")
    f = t.frame()
    f.fill(bg=0x101418)
    f.text(0, 0, "X", 0xFFB000)
    t.set_title("a t\u00eftle\x1b")
    want(t.copy(lxt.SELECTION_CLIPBOARD, "copied \u00e9") is True, "a copy did not go")
    want(t.copy(lxt.SELECTION_CLIPBOARD, bytes((512 << 10) + 1)) is False, "a copy past 512 KiB went")
    t.bell()
    t.set_cursor_shape(lxt.CURSOR_BAR)
    t.set_cursor_color(0xFF8000)
    t.show_cursor(True)
    f.cells[1].rune = lxt.CLUSTER_FIRST
    f.text(2, 0, "ul", 0xFFFFFF, attrs=lxt.ATTR_UNDERLINE)
    f.extras[2].under, f.extras[2].kind, f.extras[3].link = (1, 2, 3), lxt.UNDER_RGB, 7
    want(t.set_cluster(lxt.CLUSTER_FIRST, "e\u0301") and t.set_link(7, "u:7"), "a name was refused")
    t.flush(f)
    t.ask_colors(1, lxt.COLOR_BACKGROUND)
    await first(t, lxt.EVENT_COLORS)
    want(t.color(lxt.COLOR_BACKGROUND) == 0xFFFFF0 and t.color(1) is None, f"the background is {t.color(lxt.COLOR_BACKGROUND)}")
    say("drawn")
    ev = await first(t, lxt.EVENT_KEY)
    want((ev.key, ev.rune, ev.action) == (lxt.KEY_RUNE, ord("q"), lxt.KEY_PRESS), f"key {ev}")
    say("key")
    ev = await first(t, lxt.EVENT_KEY)
    want(ev.key == lxt.KEY_CTRL_C, f"Ctrl+C came as {ev}")
    say("ctrl-c")
    ev = await first(t, lxt.EVENT_RESIZE)
    want((ev.x, ev.y) == (100, 30) and t.size() == (100, 30), f"resize {ev}")
    t.flush(t.frame())
    t.set_key_report(lxt.KEY_REPORT_FULL, 0)
    ev = await first(t, lxt.EVENT_KEY_REPORT)
    want(ev.report == lxt.KEY_REPORT_FULL, f"key report {ev}")
    say("resized")
    ev = await first(t, lxt.EVENT_KEY)
    want((ev.rune, ev.shifted, ev.mods, ev.report, ev.text) == (ord("r"), ord("R"), lxt.MOD_SHIFT, lxt.KEY_REPORT_FULL, b"R"),
         f"a key in full came as {ev}")
    say("kill")
    await first(t, lxt.EVENT_CLOSED)


def main():
    with lxt.Terminal(lxt.COLOR_MODE_TRUE_COLOR) as t:
        pid = os.fork()
        if pid == 0:
            try:
                t.size()
            except lxt.Forked:
                sys.exit(0)  # through fini and the finalizer, which find nothing to finish
            sys.exit(1)
        want(os.waitpid(pid, 0)[1] == 0, "the forked child did not exit clean")
        asyncio.run(session(t))
    say("done")


if __name__ == "__main__":
    main()
