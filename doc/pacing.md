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

A program that draws no frame while `Stats.Waits` draws only frames the terminal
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
- `Stats` reads in 28 ns, and while paced a clock read more, 75 ns: 5 µs a
  second at 60 frames.
