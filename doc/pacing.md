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

## A lone ESC

An ESC with nothing behind it is Escape, or the start of a sequence whose rest is
late. What a link cuts follows up to a round trip behind, held until the part
before it is acknowledged or sent again, so past a round trip of 20 ms the reader
waits as long as it and 10 ms more, up to 100, and otherwise 10. An ask that wakes
the reader ends no wait, and an answer of the terminal's behind the ESC, which
nothing it sent before can be late to, ends it at once.

The pace's least answer cannot carry that wait: a terminal at hand answers as late
as one behind a link while it starts (kitty's first came after 18 to 206 ms, VTE's
after 26 to 29), over a heavy frame, and while it draws the last. So the round trip
is the least of the last eight answers of a terminal that had been quiet for 100 ms,
each to a request with 16 KB at most to take and none ahead of it; until eight have
come an ESC waits 10 ms. The most each measure came to, the pace's once eight answers
had, in four terminals at once, each 1920x1080 drawn by software GL on a shared
4-vCPU VM, in milliseconds:

```
                     the pace's least                    the least of eight
                     small frames   a game's,   every    small frames
                     now and then   60 a second  cell    now and then
xterm 390                 0.5           0.5       5.9         0.5
VTE 0.76 (Xfce)           0.6           1.8      32           0.6
Alacritty 0.13.2          0.6           7.3      16           0.6
kitty 0.32.2              3.8          19        98           3.9
```

A program that draws without a pause never finds the terminal quiet, so its Escape
waits 10 ms as before, behind a link too. 20 ms is past a frame of a 60 Hz display,
by whose clock VTE answers: 17.6 ms at the most.

On a pseudo-terminal that answers a round trip late, a program drawing every 0.4 s:
how long an Escape waited, the median of eleven, and of eight arrows whose rest came
as long as the trip after their ESC, from 12 to 80 ms, those read as Up. Then, of 24
Escapes typed while a program drew 60 frames a second, those that arrived:

```
              v0.29.0                         v0.30.0
round trip    Escape after   Up   arrived     Escape after   Up   arrived
0.5 ms             10.8 ms    0        12          10.6 ms    0        24
4 ms               10.7       0         5          10.5       0        24
17 ms              10.7       0        10          10.7       0        24
40 ms              10.9       0        13          51.7       8        24
80 ms              11.0       0         8          91.6       8        24
250 ms             10.7       0         9         100.9       8        24
```

v0.29.0 took an ESC and an answer behind it as Alt with a key it did not know, and
dropped both, so a program that drew lost the Escapes a frame's answer came within
10 ms of: in xterm, 11 of 24 pressed.

## Handing the terminal back

An answer still on its way as a program ends is typed into its shell. So `Fini` and
`Suspend` wait for each that is out: a frame's, and `Init`'s ahead of it; those about the
keys, which a DA1 reply ends; and the focus, which VTE reports as it is asked to report
changes of it, so a request goes behind an ask made within the half second. They wait the
rest of an answer's way, half a second at most (`settleMost`), and not for one past its
own deadline or once the input has ended.

Programs that had asked for their keys, their shell reading the terminal after each end,
and the ends that left it an answer: alterm's client, refused as it started, under tmux 3.4
in six shells at once; and one that ended 0.1 ms after `Init`, 150 times in each of xterm,
VTE, kitty, Alacritty, st, urxvt and mlterm.

```
                               v0.38.2   v0.38.3
tmux, 7,500 ends                   320         0
seven terminals, 1,050 ends        141         0
```

`Fini`'s time on a pseudo-terminal in ms, the median, the builds in turn with a copy of the
first:

```
                                         v0.38.2   its copy   v0.38.3
every answer in                             0.30       0.29      0.30
one about the keys out, 40 ms away          0.33       0.28      40.0
ended as `Init` returns, 40 ms away         41.0       41.1      41.0
a terminal that never answers                501        501       501
```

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

