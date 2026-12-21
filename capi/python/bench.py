"""bench.py, run by capi/testdata/host.py --bench COLSxROWS: what Python pays, in
nanoseconds, a line each in LXT_REPORT: a call, a frame that changes every cell
and one that changes none, a text of 20 runes, a fill of the frame, and a cell
written from this side. testdata/bench.go takes the same of Go's own Flush."""

import os
import time

import liblxt as lxt


def each(n, call):
    """The least of five runs' nanoseconds a call."""
    best = float("inf")
    for _ in range(5):
        start = time.perf_counter_ns()
        for _ in range(n):
            call()
        best = min(best, (time.perf_counter_ns() - start) / n)
    return best


def scene(t, k):
    """Frame k of two that differ in every cell, the same in every language."""
    f = t.frame()
    for i in range(f.cols * f.rows):
        c = f.cells[i]
        c.rune = 0x41 + (i + k) % 26
        c.fg = (i * 7 + k * 91) & 255, i * 13 & 255, i * 29 & 255
        c.bg = i * 3 & 255, (k * 200 + i) & 255, 40
    return f


def main():
    out = []
    with lxt.Terminal(lxt.COLOR_MODE_TRUE_COLOR) as t:
        frames, took, n = [scene(t, 0), scene(t, 1)], [], 300
        for i in range(n + 20):  # paced, so each frame finds the one before written
            start = time.perf_counter_ns()
            t.flush(frames[i & 1])
            if i >= 20:
                took.append(time.perf_counter_ns() - start)
            time.sleep(0.003)
        out.append(f"frame {sorted(took)[n // 2]}")  # the median, as bench.go takes it
        out.append(f"idle {each(300, lambda: t.flush(frames[1])):.0f}")
        out.append(f"call {each(100000, lambda: t.color_mode):.0f}")
        f = frames[0]
        out.append(f"text {each(50000, lambda: f.text(1, 1, 'twenty runes of text', 0xFFB000, 0x101418)):.0f}")
        out.append(f"fill {each(2000, lambda: f.fill(0x101418)):.0f}")

        def write():
            c = f.cells[7]
            c.rune, c.fg, c.bg = 0x41, (255, 176, 0), (16, 20, 24)

        out.append(f"cell {each(100000, write):.0f}")
    with open(os.environ["LXT_REPORT"], "a") as report:
        report.write("\n".join(out) + "\n")


if __name__ == "__main__":
    main()
