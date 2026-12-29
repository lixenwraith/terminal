#!/usr/bin/env python3
"""host.py COMMAND...: runs a binding's session on a pseudo-terminal of 80 by 24
and plays the terminal. The session appends a line a step to the file LXT_REPORT
names: at "drawn" this types q, at "key" Ctrl+C, at "ctrl-c" it makes the size 100
by 30, at "resized" it types R, at "kill" it sends SIGTERM, and after "done" it
wants status 0, the screen entered, drawn with an X and left, what SENT lists
between them, and the tty as found. See also bench."""

import fcntl
import os
import re
import select
import signal
import struct
import sys
import tempfile
import termios
import time

ENTER, LEAVE, ASK, ANSWER = b"\x1b[?1049h", b"\x1b[?1049l", b"\x1b[5n", b"\x1b[0n"
# What the terminal answers, of its colors the background alone
ANSWERS = {ASK: ANSWER, b"\x1b[c": b"\x1b[?62c", b"\x1b]11;?\x1b\\": b"\x1b]11;rgb:ffff/ffff/f0f0\x1b\\"}
STEPS = [b"drawn", b"key", b"ctrl-c", b"resized", b"kill", b"done"]
# In order, each at least once: a session's title, its copy and bell, its frame's cluster,
# underline's color and link, and the terminal's own title, shape and color back; from the top
# again at None, its cursor's bar and color, which go ahead of a frame over a millisecond
# behind them
SENT = [ENTER, b"\x1b[22;0t\x1b]0;a t\xc3\xaftle\x1b\\", b"\x1b]52;c;Y29waWVkIMOp\x1b\\\a", b"e\xcc\x81", b"\x1b[58:2::1:2:3",
        b"\x1b]8;id=7;u:7\x1b\\", b"\x1b[23;0t", b"\x1b[0 q", b"\x1b]112\x1b\\", LEAVE, None,
        b"\x1b[6 q", b"\x1b]12;#ff8000\x1b\\", b"\x1b[0 q"]


def mode(fds):
    """The tty's modes, read at whichever end still answers; a BSD kernel sets
    PENDIN itself as a tty goes canonical again."""
    for fd in fds:
        try:
            iflag, oflag, cflag, lflag = termios.tcgetattr(fd)[:4]
        except termios.error:
            continue
        return iflag, oflag, cflag, lflag & ~getattr(termios, "PENDIN", 0)
    sys.exit("host.py: neither end of the pseudo-terminal gives its modes")


def bench(master, pid, report):
    """host.py --bench COLSxROWS COMMAND... only reads what a benchmark draws and
    answers it, then prints its report and the bytes it wrote."""
    wrote, tail = 0, b""
    while not os.waitpid(pid, os.WNOHANG)[0]:
        if select.select([master], [], [], 0.05)[0]:
            data = os.read(master, 1 << 20)
            wrote, tail = wrote + len(data), tail + data
            os.write(master, ANSWER * tail.count(ASK))
            tail = b"" if tail.endswith(ASK) else tail[-len(ASK) + 1:]
    print(open(report, "r").read() + f"bytes {wrote}")


def main():
    command, size = sys.argv[1:], None
    if command[:1] == ["--bench"] and len(command) > 2:
        size, command = tuple(map(int, command[1].split("x"))), command[2:]
    if not command:
        sys.exit("usage: host.py [--bench COLSxROWS] COMMAND...")
    cols, rows = size or (80, 24)
    master, slave = os.openpty()
    fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
    found = mode((master, slave))
    report = tempfile.NamedTemporaryFile(prefix="lxt-report-")
    pid = os.fork()
    if pid == 0:
        try:
            os.setsid()
            fcntl.ioctl(slave, termios.TIOCSCTTY, 0)
            for fd in (0, 1, 2):
                os.dup2(slave, fd)
            os.closerange(3, 256)
            os.environ.update(TERM="xterm-256color", LXT_REPORT=report.name)
            os.execvp(command[0], command)
        finally:
            os._exit(127)
    if size:
        return bench(master, pid, report.name)

    screen, tail = bytearray(), b""

    def take(wait):
        """Reads what the session wrote, answering its requests; False once it has hung up."""
        nonlocal tail
        if not select.select([master], [], [], wait)[0]:
            return True
        try:
            data = os.read(master, 65536)
        except OSError:
            return False
        if not data:
            return False
        screen.extend(data)
        tail += data
        read = 0
        for m in re.finditer(b"|".join(map(re.escape, ANSWERS)), tail):
            os.write(master, ANSWERS[m[0]])
            read = m.end()
        tail = tail[read:][-max(map(len, ANSWERS)) + 1:]
        return True

    def fail(why):
        try:
            os.kill(pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        sys.exit(f"host.py: {why}\nreport: {open(report.name, 'rb').read()!r}\nscreen's end: {bytes(screen[-600:])!r}")

    step, deadline = 0, time.monotonic() + 60
    while step < len(STEPS):
        open_ = take(0.05)
        lines = open(report.name, "rb").read()
        if b"fail" in lines:
            fail("the session failed")
        while step < len(STEPS) and STEPS[step] + b"\n" in lines and (step or b"X" in screen):
            if STEPS[step] == b"drawn":
                os.write(master, b"q")
            elif STEPS[step] == b"key":
                os.write(master, b"\x03")
            elif STEPS[step] == b"ctrl-c":
                fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", 30, 100, 0, 0))
            elif STEPS[step] == b"resized":
                os.write(master, b"R")
            elif STEPS[step] == b"kill":
                if LEAVE in screen:
                    fail("the screen was left before the session ended")
                os.kill(pid, signal.SIGTERM)
            step += 1
        if step < len(STEPS) and (not open_ or time.monotonic() > deadline):
            fail(f"stopped before {STEPS[step].decode()}")

    status, end = None, time.monotonic() + 10
    while status is None and time.monotonic() < end:
        take(0.05)
        done, code = os.waitpid(pid, os.WNOHANG)
        if done:
            status = code
    if status != 0:
        fail("the session did not end" if status is None else f"the session's status is {status}")
    for _ in range(20):  # what it wrote last
        if not take(0.05):
            break
    if b"X" not in screen:
        fail("no frame was drawn")
    at = 0
    for sent in SENT:
        at = screen.find(sent, at) if sent else 0
        if at < 0:
            fail(f"{sent!r} was not sent in its place")
    if mode((master, slave)) != found:
        fail(f"the tty was left {mode((master, slave))}, found {found}")
    print("ok")


if __name__ == "__main__":
    main()
