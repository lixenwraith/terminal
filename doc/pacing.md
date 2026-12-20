# Pacing

What a frame waits for on a slow link is in the README's output section; this
is why it waits on bytes and a probe, and what that was measured to save and cost.

## Why bytes, and a probe

- A write returns once the pty, sshd and TCP take the bytes, so a slow link shows
  what they hold seconds late: behind 2 Mb a game's frames showed 8.5 s late.
- A game's frames run from 1 to 30 KB, so a count of frames out says little of
  the queue, and on a slow link a frame's own time reads as queue: a window of
  frames, widened by answers near the least delay, stayed at two out behind 2 Mb,
  the link idle between them. The bytes out are what a round trip at the rate
  answers come carries.
- A rate sample spans from the answer the frame found when it went, or from when
  that answer's frame went if longer: answers bunched by a terminal's reads then
  cannot run it past the link. The bytes out over one frame's delay ran 20 % past.
- A frame's delay holds its own time on the link, so the least delay is a probe's:
  a request with no frame, at `Init`, and after a queue stood ten seconds and was
  drained. A probe's answer leaves the frames' state as it was.
- Frames wait on the round trip alone once answers come later than 150 ms past
  it, and on 150 ms more before. In a model of the writer and the link, a game's
  frames and plasma behind 2 to 100 Mb, a band of 200 ms in place of 150 changed
  the frames shown by -1 to +5 % and added 1 to 38 ms to the median latency.

## Measured

v0.19.0 against v0.18.2's writer, the encoder v0.19.0's in both, on a pty whose
master a reader drains at a link's rate through 2 MB of buffer (4 MB at 100 Mb):
the screen half a round trip past a frame's draining, a request answered a whole
one past it. The program draws 60 frames a second at 240x66, the game's from vif
with two bots playing, for 60 s; the last 30 are read. Frames shown a second, and
milliseconds from the draw to the screen:

```
                                  before                 after
link             frames      shown   p50    p99     shown   p50   p99
2 Mb, 60 ms      fighter tc   28.2   8529   8606     35.5   152   269
2 Mb, 60 ms      cave 256     58.3    641   1282     53.7   130   210
2 Mb, 60 ms      cave tc      20.8   8292   8784     17.2    67   572
10 Mb, 30 ms     cave tc      60.0     34    539     57.3    30   200
10 Mb, 30 ms     plasma tc     2.4   2134   2148      2.4   826   846
100 Mb, 100 ms   plasma tc    24.0    436    446     24.0   202   301
100 Mb, 2 ms     plasma tc    24.0    219    229     24.1   157   224
```

- Where the link keeps up (a game's frames behind 10 Mb or more), the same frames
  showed at the same latency.
- Behind 0.5 Mb a game's frames showed 0.3 to 0.5 s after their draw; before,
  none drawn in the last 30 s had shown by the end.
- Where a game's bursts outrun the link, fewer of its frames show, and none
  late: before, the buffer showed every frame of a burst up to 8 s on. That link
  sat idle 5 % of the time paced, between bursts, where the buffer kept it full.

## Drawing only frames that go

A program that draws no frame while `Waits()` draws only frames the terminal
takes at once, each as new as when it went. One that draws none while the frame
it drew last is held, as the frame counts alone tell, has that frame go when the
hold ends, as old as the hold: about a frame's time on the link. The program
above on v0.21.0, its captures recorded anew (cave's frames five times the bytes
of those above), drawing every tick, none while its last is held, and none while
one would wait; milliseconds from the draw to the screen:

```
                                every tick      last held       would wait
link             frames         p50     p99     p50     p99     p50     p99
2 Mb, 60 ms      fighter tc     148     271     173     336     142     258
2 Mb, 60 ms      cave tc        726     857     846    1307     719     844
2 Mb, 60 ms      plasma tc     4163    4231    6212    6320    4115    4180
10 Mb, 30 ms     cave tc        143     288     166     333     135     285
10 Mb, 30 ms     plasma tc      826     846    1228    1255     811     825
100 Mb, 100 ms   plasma tc      205     299     229     326     188     278
100 Mb, 2 ms     plasma tc      151     225     176     250     145     209
```

- Where the link keeps up (a game's frames behind 10 Mb or more) the three
  showed the same frames at the same latency.
- Where it is full, drawing none while one would wait showed a few frames fewer
  at a lower latency, over three rounds: fighter behind 2 Mb 33.7 → 32.9 a second,
  p50 147 → 141 ms; cave behind 10 Mb 27.5 → 27.1, 146 → 137 ms. Such a program
  draws at its next tick after the terminal can take a frame, where a frame held
  goes at the answer itself.
- `Waits` reads in 13 ns, and while paced a clock read more, 58 ns: 3.5 µs a
  second at 60 frames.

## Reading the answers

Each answer is input, so a paced program's reader wakes once a frame, as it does
for each key. While the reader blocked in poll(2), a wake cost Go's runtime
dozens more, 38 a key and 73 an answer below: its monitor thread polls a thread
that has just entered a system call, every 20 µs and then less often, until it
takes that thread's P away 10 ms on. On Linux and FreeBSD the reader waits in
Go's poller and no thread blocks.

What the poller holds is an epoll of the terminal's input alone. It wakes for a
file that can be written as for one that can be read, and a terminal can be
written each time it has taken output: with the terminal itself in the poller,
plasma's frames below cost 17 % more CPU than under poll(2) and were scheduled
60 % more often, over seven rounds.

v0.23.0 against v0.22.0 in tmux at 240x66, on a shared 4-vCPU VM with the
program on two of its cores, the builds in turn: CPU time in milliseconds and
times a thread was scheduled, over 10 s, the mean of the rounds.

```
                                         v0.22.0            v0.23.0
program                    rounds      CPU    sched       CPU    sched
vif, two bots, 24 frames/s      4     1132   29,098       744   11,619
plasma tc, 60 frames/s          3     1699   83,373      1723   78,856
200 keys, 20 a second           3      144    8,539        31      966
no input, no frames             1        0        0         0        0
```

- vif's frames are small and each is answered: reading the answers was a third
  of its CPU. Its rounds ran 1,044 to 1,192 ms before and 577 to 842 after.
- Plasma, 525 KB a frame, is within its rounds' spread either way: 1,618 to
  1,769 ms before, 1,689 to 1,758 after.
- Every key typed arrived in both. macOS reads as before.

On FreeBSD the poller cannot hold a kqueue, so it holds the input itself and
its wait for writes is deleted from the poller's own kqueue. FreeBSD 15.1 in an
emulated machine, 240x66, the reader in poll(2) against the poller, two rounds:
CPU in milliseconds, which emulation stretches, and the times the program gave
up its thread, over 10 s.

```
                                   poll(2)             poller
program                          CPU   yielded       CPU   yielded
200 keys, 20 a second            752     8,014       343     1,212
40 cells a frame, 24 frames/s   1476    13,897       655     2,488
plasma tc, 60 frames/s          5429    89,103      5256    83,223
```

With the wait for writes left in the kqueue, plasma took 6,857 ms and yielded
106,820 times.

