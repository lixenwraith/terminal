# The guard

A second process gives a terminal back when its program dies where nothing of the
program's own runs: a SIGKILL, the OOM killer, a panic on a goroutine of its own, an
`os.Exit` ahead of `Fini`. The [README](../README.md#the-guard) has how a program asks
for one and what it costs. Linux and FreeBSD have it; elsewhere the ask fails.

## What it is

- The program's binary, or the command it named, run again as `terminal-guard`. The
  name alone makes a run a guard, turned aside in the package's `init` before `main`;
  no flag and no variable does.
- In a process group of its own, so a kill of the program's job leaves it, and in a
  session of its own where the program leads its terminal's. It ignores SIGHUP,
  SIGINT, SIGQUIT, SIGTERM, SIGTSTP, SIGTTIN, SIGTTOU and SIGPIPE, so neither its
  shell nor `stty tostop` stops it.
- It holds eight descriptors: `/dev/null` as the first three, the terminal as the
  program reads it and as the program draws to it, and three lines from the program.
  Its directory is `/`. It sleeps until one of the lines says something.

## How it learns that its program died

- The program hands it a record of what is to be undone ahead of doing it: the termios
  it found and the one it set, the modes, a console's keyboard mode. The kernel closes
  that line with the program.
- On Linux a program's descriptors close with the last of its threads, its memory gone
  by then and its shell told next. So one thread of the program's holds the end of a
  second line in a descriptor table of its own, which closes as that thread dies. That
  table keeps the line and the two descriptors of Go's poller, its epoll and the eventfd
  that wakes it: the scheduler writes to one, and may wait in the other, on any thread
  it runs. They are told once, from `/proc`: 30 µs of a program's first guard, 0.7 ms
  with a thousand descriptors open. Where they cannot be, the line stays in the table
  the threads share.
- The Go runtime prints a crash to it as well (`debug.SetCrashOutput`), so the first
  byte of a panic tells of the death while the rest is still printed. That line never
  blocks: no program waits for its guard, one stopped or dead included.

## What it gives back

1. The termios, only while it is what the program set: one that differs is a shell's by
   then, and stays.
2. A console's keyboard.
3. In one write, what the terminal has yet to read dropped first (a frame cut short,
   answers on their way): the modes off, the title and the cursor's shape and color as they
   were, the main screen, and a crash's text on it. A program that leads its terminal's
   session takes the terminal with it, so there this goes first.

A crash's text is text alone on its way to a terminal, as a title is: a panic's value may
hold bytes another program wrote. Line ends and tabs stay, every other control character
is left out, and 16 KB of it are shown, with a line that says where it was cut. The
runtime's own copy is raw and goes to stderr, so while a guard is there a stderr that is
the terminal goes nowhere; `Fini`, `Suspend` and `EmergencyReset` put it back.

## What it checks

- That a program started it: its first line a Unix socket whose other end this user
  made, the record on it one this version writes, its two terminals terminals, and no
  right its starter had not (set-user-ID). Else it ends with status 2, the terminal
  untouched. A program with another user's rights is refused one.
- What it writes to: the terminal it was handed. It opens one device by name, a kernel
  console the kernel hung up with the program's session, and only as the device it was
  handed.
- A command is an absolute path, never searched for, started under the same name and
  held to the same checks.

## The file it runs from on FreeBSD

A process has its file's name there, so the binary is linked, or copied where it is on
another file system, into a directory made for it under `$TMPDIR`: `terminal-guard` and a
number, mode 0700. Where nothing can be run from there (`noexec`, no room) the guard runs
under the program's name, and a `pkill` of the program ends both.

- It stays as long as the terminal is the program's. The system has no name for a binary
  whose place another file has taken, as in an upgrade, so a guard asked for after one was
  lost runs from the file the first ran from, the version its program is. A first guard
  asked for only then does not start.
- It goes with the program. The guard takes it away, the last thing it does, whatever ended
  its program or as `Fini` lets it go; `Fini` does where the guard was lost and no other is
  there.
- It is left there by a program killed with no guard beside it: one that asked for no other,
  one that died in the same moment as its guard, or in the millisecond before the first ran.
  Nothing reads it again. A link takes no room until the binary is replaced, a copy as much
  as the binary; `ps` shows a guard that runs from one with its path.

Keeping it costs a start nothing: `Init` with a guard took 22 ms before and 21 after from a
link, and 118 and 126 from a copy of 3.6 MB, on an emulated 15.1 where a second build of the
first was as far from it.

## A guard that ends first

One that dies is an `EventGuardLost` with the reason in `Err`, and so is one that is
stopped, which the program then ends. The program goes on without: its stderr is back, and
a console's keyboard, raw under a guard alone, is switched back. `Guard` starts another.
One killed in the same moment as its program leaves the terminal as the program did.

With its program dead a guard ends within a second, also where the terminal takes nothing:
its output stopped, nobody reading it, hung up.

## Where it comes too late

A shell is told of a death a fraction of a millisecond after the guard, and a terminal may
go with its program. Counted over the deaths of a program that redraws 250 times a second:

- Under bash, zsh and fish, three or four at once on four cores (Linux 6.18): they keep
  for their own the termios they find as a program ends by status, and 4 of 960 `os.Exit`
  left one raw, none of 960 panics and none of 780 SIGKILL. A prompt printed ahead of the
  guard, one in a hundred, goes with the alternate screen.
- Over `ssh -t`, the program leading its session, on Linux: the reset reached the far
  terminal after 300 of 300 SIGKILL and SIGQUIT.
- On FreeBSD a program that leads its session has its terminal revoked as it dies, and what
  the far end has yet to read dropped: the reset arrived after 74 of 80 panics and 125 of
  160 other deaths, on an emulated 15.1. A program run from a shell is not affected.
- As PID 1 of a container a program takes every other process with it: its terminal was
  given back after 40 of 40 panics and 66 of 80 other deaths.
- An answer the terminal sends after its program is gone reads as keys: a stray `n` at the
  prompt.
