package terminal

import (
	"bytes"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lixenwraith/color"
)

// paceAt is the time ms milliseconds past a fixed start
func paceAt(ms float64) time.Time {
	return time.Unix(1_000_000, 0).Add(time.Duration(ms * float64(time.Millisecond)))
}

func msOf(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// A frame past the first waits for the probe's answer
func TestFramesPastTheFirstWaitForTheProbesAnswer(t *testing.T) {
	var p pace
	p.start(paceAt(0))
	if p.holds(paceAt(1)) {
		t.Fatal("the first frame waited for the probe")
	}
	if !p.request(paceAt(1), 100) {
		t.Fatal("the first frame went without a request")
	}
	if !p.holds(paceAt(2)) {
		t.Fatal("a second frame went before the probe was answered")
	}
	p.answer(paceAt(50))
	if p.holds(paceAt(51)) {
		t.Fatal("a frame waited once the probe was answered")
	}
}

// A probe unanswered for paceDead turns pacing off: frames stop waiting and asking
func TestAProbeUnansweredForPaceDeadTurnsPacingOff(t *testing.T) {
	var p pace
	p.start(paceAt(0))
	p.request(paceAt(1), 100)
	if !p.holds(paceAt(msOf(paceDead) - 1)) {
		t.Fatal("stopped waiting before paceDead")
	}
	if p.holds(paceAt(msOf(paceDead) + 1)) {
		t.Fatal("waited past paceDead")
	}
	if p.request(paceAt(msOf(paceDead)+2), 100) || p.state != paceOff {
		t.Fatal("asked again once the probe went unanswered")
	}
}

// A frame goes while the bytes out are fewer than a round trip's at the rate seen,
// and paceNear's more while answers come near and none is late, plus the last frame's
func TestTheBytesOutStayUnderARoundTripsAtTheRateSeen(t *testing.T) {
	const least, rate, last = 100 * time.Millisecond, 100_000.0, 1000
	limit := func(room time.Duration) int { return int(math.Ceil(rate*room.Seconds() + last)) }
	for _, c := range []struct {
		name  string
		slow  bool
		age   time.Duration // the oldest request's
		limit int
	}{
		{"answers near", false, least, limit(least + paceNear)},
		{"answers slow", true, least, limit(least)},
		{"the oldest late", false, least + paceNear + time.Millisecond, limit(least)},
	} {
		for _, flight := range []int{c.limit - 1, c.limit} {
			p := pace{state: paceOn, least: least, rate: [2]float64{0, rate}, last: last, slow: c.slow, heard: paceAt(0)}
			p.push(paceAt(0), flight, false)
			if got, want := p.holds(paceAt(msOf(c.age))), flight >= c.limit; got != want {
				t.Errorf("%s, %d bytes out of %d: holds %v", c.name, flight, c.limit, got)
			}
		}
	}
}

// The rate seen never runs ahead of the link, and frames sent as the pace allows
// keep a link they fill busy, so the rate seen comes near it
func TestTheRateSeenNeverRunsAheadOfTheLink(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	for trial := range 40 {
		link := 20e3 + rng.Float64()*20e6 // bytes a second
		rtt := time.Duration(1+rng.IntN(300)) * time.Millisecond
		var (
			p       pace
			answers []time.Time
			end     = paceAt(0) // when the link has carried what it was given
		)
		send := func(at time.Time, n int, asked bool) {
			if at.After(end) {
				end = at
			}
			end = end.Add(time.Duration(float64(n) / link * float64(time.Second)))
			if asked {
				answers = append(answers, end.Add(rtt))
			}
		}
		take := func(until time.Time) {
			for len(answers) > 0 && !answers[0].After(until) {
				p.answer(answers[0])
				answers = answers[1:]
				if r := max(p.rate[0], p.rate[1]); r > link*1.0001 {
					t.Fatalf("trial %d: a rate of %.0f seen on a link of %.0f", trial, r, link)
				}
			}
		}
		p.start(paceAt(0))
		send(paceAt(0), len(csiStatus), true)
		now := paceAt(0)
		for i := range 3000 {
			n := 100 + rng.IntN(int(link/20))
			gap := time.Duration(rng.IntN(20)) * time.Millisecond
			if i/500%2 == 0 { // frames offered at 4 times what the link carries
				gap = time.Duration(float64(n) / link / 4 * float64(time.Second))
			}
			now = now.Add(gap)
			take(now)
			if p.holds(now) {
				continue
			}
			if p.reprobes() {
				p.probe(now)
				send(now, len(csiStatus), true)
			}
			asked := p.request(now, n)
			if asked {
				n += len(csiStatus)
			}
			send(now, n, asked)
		}
		take(end.Add(rtt))
		if r := max(p.rate[0], p.rate[1]); r < link*0.9 {
			t.Fatalf("trial %d: a rate of %.0f seen on a link of %.0f it filled", trial, r, link)
		}
	}
}

// A queue that stands a whole period, no answer coming within paceNear of the
// least delay, drains: frames wait for every answer, and the next goes after a
// probe whose delay becomes the least
func TestAQueueStandingAPeriodDrainsForAProbe(t *testing.T) {
	var p pace
	p.start(paceAt(0))
	p.answer(paceAt(50))
	at := 50.0
	for !p.drain {
		if at > 50+msOf(pacePeriod)+1000 {
			t.Fatal("a queue standing a period did not drain")
		}
		p.request(paceAt(at), 1000)
		at += msOf(paceNear) + 100
		p.answer(paceAt(at))
	}
	if at <= 50+msOf(pacePeriod) {
		t.Fatalf("drained at %.0fms, within a period of the last near answer", at)
	}
	p.request(paceAt(at), 1000)
	if !p.holds(paceAt(at+1)) || p.reprobes() {
		t.Fatal("a frame went in a drain with a frame out")
	}
	p.answer(paceAt(at + 300))
	if !p.reprobes() || p.holds(paceAt(at+301)) {
		t.Fatal("no probe once every frame was answered")
	}
	p.probe(paceAt(at + 301))
	p.answer(paceAt(at + 381))
	if p.least != 80*time.Millisecond {
		t.Fatalf("the least delay is %v after a probe's of 80ms", p.least)
	}
}

// A probe's answer, the round trip alone, says nothing of how frames come back
func TestAProbesAnswerLeavesFramesSlow(t *testing.T) {
	p := pace{state: paceOn, least: 100 * time.Millisecond, slow: true, near: paceAt(0), period: paceAt(0), heard: paceAt(0)}
	p.probe(paceAt(10))
	p.answer(paceAt(110))
	if !p.slow {
		t.Fatal("a probe's answer counted as a frame's")
	}
}

// No frame waits past the deadline: paceDead after the later of the oldest
// request's going and the last answer, and the time its bytes take at the rate
// seen, up to 4 paceDead
func TestNoFrameWaitsPastTheDeadline(t *testing.T) {
	for _, c := range []struct {
		bytes     int
		heard, at float64 // the last answer, and the oldest request's going
		deadline  time.Duration
	}{
		{3000, 0, 10, 10*time.Millisecond + paceDead + 3*time.Second},
		{3000, 500, 10, 500*time.Millisecond + paceDead + 3*time.Second},
		{1_000_000, 0, 10, 10*time.Millisecond + 5*paceDead},
	} {
		p := pace{state: paceOn, least: 100 * time.Millisecond, rate: [2]float64{1000, 0}, slow: true, heard: paceAt(c.heard)}
		p.push(paceAt(c.at), c.bytes, false)
		if !p.holds(paceAt(msOf(c.deadline) - 1)) {
			t.Errorf("%+v: stopped waiting before %v", c, c.deadline)
		}
		if p.holds(paceAt(msOf(c.deadline) + 1)) {
			t.Errorf("%+v: waited past %v", c, c.deadline)
		}
	}
}

// answerBackend is a terminal that can be asked: it answers each status request
// written to it when answer is called
type answerBackend struct {
	fakeBackend
	asked, given int
}

func (a *answerBackend) keySources() KeySource { return KeySourceProtocol }

func (a *answerBackend) Write(p []byte) error {
	a.fakeBackend.Write(p)
	a.mu.Lock()
	a.asked += bytes.Count(p, csiStatus)
	a.mu.Unlock()
	return nil
}

func (a *answerBackend) answer() {
	a.mu.Lock()
	a.chunks, a.given = append(a.chunks, "\x1b[0n"), a.given+1
	a.mu.Unlock()
	a.Wake()
}

func (a *answerBackend) count() (asked, given, unread int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.asked, a.given, len(a.chunks)
}

func (a *answerBackend) asks(n int) func() bool {
	return func() bool { k, _, _ := a.count(); return k == n }
}

// A terminal that answers is probed at Init, and a frame past the first waits for
// that answer, the newest of those held going once it comes
func TestATerminalIsProbedAndItsAnswerAwaited(t *testing.T) {
	a := &answerBackend{}
	term := newTerm(a, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	waitFor(t, "the probe", a.asks(1))
	term.Flush([]Cell{{Rune: 'α'}}, 1, 1)
	waitFor(t, "the first frame, asking", a.asks(2))
	term.Flush([]Cell{{Rune: 'β'}}, 1, 1)
	term.Flush([]Cell{{Rune: 'γ'}}, 1, 1)
	time.Sleep(20 * time.Millisecond)
	if got := a.written(); strings.ContainsAny(got, "βγ") {
		t.Fatalf("wrote %q before the probe was answered", got)
	}
	a.answer()
	waitFor(t, "the held frame", func() bool { return strings.Contains(a.written(), "γ") })
	if got := a.written(); strings.Contains(got, "β") {
		t.Fatalf("wrote %q; want the newest held frame alone", got)
	}
	a.answer()
	a.answer()
}

// The cursor's color, set with no frame to come, waits as a frame would for an answer or
// the deadline of one that never comes, and is then the last one set
func TestTheCursorsColorWaitsAsAFrameWould(t *testing.T) {
	for _, answers := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			a := &answerBackend{}
			term := newTerm(a, ColorMode256)
			if err := term.Init(); err != nil {
				t.Fatal(err)
			}
			defer term.Fini()
			synctest.Wait()
			term.SetCursorVisible(true)
			term.Flush([]Cell{{Rune: 'α'}}, 1, 1)
			for i := range 4 {
				term.SetCursorColor(color.RGB{R: uint8(i)}, true)
				time.Sleep(2 * colorWait)
			}
			if got := a.written(); !term.Waits() || strings.Contains(got, "]12;") {
				t.Fatalf("wrote %q before the probe was answered", got)
			}
			if answers {
				a.answer()
			}
			time.Sleep(map[bool]time.Duration{true: 0, false: paceDead}[answers])
			synctest.Wait()
			if got := a.written(); strings.Count(got, "]12;") != 1 || !strings.Contains(got, "]12;#030000") {
				t.Errorf("answered %v, wrote %q; want the last color set alone", answers, got)
			}
			a.answer()
		})
	}
}

// Stats counts the frames drawn, those a newer one replaced while they waited and
// the bytes handed to the terminal, and once it answers, its round trip
func TestStatsCountWhatBecameOfTheFrames(t *testing.T) {
	a := &answerBackend{}
	term := newTerm(a, ColorMode256)
	start := time.Now()
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	if s := term.Stats(); s.Paced || s.Drawn != 0 {
		t.Fatalf("%+v before an answer or a frame", s)
	}
	waitFor(t, "the probe", a.asks(1))
	term.Flush([]Cell{{Rune: 'α'}}, 1, 1)
	waitFor(t, "the first frame, asking", a.asks(2))
	term.Flush([]Cell{{Rune: 'β'}}, 1, 1)
	term.Flush([]Cell{{Rune: 'γ'}}, 1, 1)
	a.answer()
	waitFor(t, "the held frame", func() bool { return strings.Contains(a.written(), "γ") })
	waitFor(t, "the writer to take what it holds", func() bool { return term.Stats().Bytes == uint64(len(a.written())) })
	if s := term.Stats(); s.Drawn != 2 || s.Replaced != 1 || s.Stale != 0 || !s.Paced || s.Trip <= 0 || s.Trip > time.Since(start) {
		t.Fatalf("%+v; want 2 frames drawn, 1 replaced, paced on a round trip under %v", s, time.Since(start))
	}
	a.answer()
	a.answer()
}

// Waits says whether a frame flushed now would wait: while a write is out, and
// while the pace holds frames for the probe's answer, and not once either ends
func TestWaitsSaysWhetherAFrameWouldWait(t *testing.T) {
	f := &fakeBackend{gate: make(chan struct{})}
	term := newTerm(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first write to go out", func() bool { return term.Blocked() > 0 })
	if !term.Waits() {
		t.Fatal("a frame flushed while a write is out would go")
	}
	close(f.gate)
	waitFor(t, "the write to end", func() bool { return !term.Waits() })
	term.Fini()

	a := &answerBackend{}
	term = newTerm(a, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	waitFor(t, "the probe", a.asks(1))
	waitFor(t, "the probe's write to end", func() bool { return !term.Waits() })
	term.Flush([]Cell{{Rune: 'α'}}, 1, 1)
	waitFor(t, "the first frame, asking", a.asks(2))
	if !term.Waits() {
		t.Fatal("a frame flushed while the probe's answer is out would go")
	}
	a.answer()
	waitFor(t, "the answer", func() bool { return !term.Waits() })
	term.Flush([]Cell{{Rune: 'β'}}, 1, 1)
	if s := term.Stats(); s.Drawn != 2 || s.Replaced != 0 {
		t.Fatalf("%+v; want a frame flushed while none would wait drawn at once", s)
	}
	a.answer()
}

// A console is not probed, as its answers read as keys while its keyboard is raw:
// neither the pace's request nor REP's is written to it
func TestAConsoleIsNotProbed(t *testing.T) {
	f := &fakeConsole{}
	term := newTerm(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	for _, r := range "ab" {
		term.Flush([]Cell{{Rune: r}}, 1, 1)
		waitFor(t, "a frame", func() bool { return strings.ContainsRune(f.written(), r) })
	}
	if got := f.written(); strings.Contains(got, string(csiStatus)) || strings.Contains(got, string(csiRepProbe)) {
		t.Fatalf("wrote %q to a console", got)
	}
}

// A status report is the pace's: none reaches the program as an event
func TestAnswersNeverReachTheProgram(t *testing.T) {
	a := &answerBackend{}
	term := newTerm(a, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	term.Flush([]Cell{{Rune: 'a'}}, 1, 1)
	waitFor(t, "the first frame, asking", a.asks(2))
	a.answer()
	a.answer()
	waitFor(t, "the answers to be read", func() bool { _, _, unread := a.count(); return unread == 0 })
	select {
	case ev := <-term.input.events():
		t.Fatalf("an answer reached the program as %+v", ev)
	case <-time.After(20 * time.Millisecond):
	}
}

// A terminal that never answers holds a frame past the first until paceDead after
// the probe, and is asked no more: frames then go as drawn
func TestATerminalThatNeverAnswersIsWaitedOnOnce(t *testing.T) {
	t.Parallel()
	a := &answerBackend{}
	term := newTerm(a, ColorMode256)
	start := time.Now()
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	term.Flush([]Cell{{Rune: 'α'}}, 1, 1)
	waitFor(t, "the first frame", func() bool { return strings.Contains(a.written(), "α") })
	term.Flush([]Cell{{Rune: 'β'}}, 1, 1)
	for !strings.Contains(a.written(), "β") {
		if time.Since(start) > paceDead+time.Second {
			t.Fatalf("a frame held %v for a terminal that never answered", time.Since(start))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if d := time.Since(start); d < paceDead {
		t.Fatalf("gave up on the terminal after %v, before paceDead", d)
	}
	term.Flush([]Cell{{Rune: 'γ'}}, 1, 1)
	waitFor(t, "a frame as drawn", func() bool { return strings.Contains(a.written(), "γ") })
	if asked, _, _ := a.count(); asked != 2 {
		t.Fatalf("asked %d times; want the probe and the first frame", asked)
	}
}

// A frame the pace holds goes by the deadline though answers that do not free it
// move the deadline on, and no other frame comes
func TestAHeldFrameGoesByTheDeadlineAnswersMoved(t *testing.T) {
	t.Parallel()
	a := &answerBackend{}
	term := newTerm(a, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	waitFor(t, "the probe", a.asks(1))
	a.answer()
	waitFor(t, "pacing", func() bool { term.mu.Lock(); defer term.mu.Unlock(); return term.pace.state == paceOn })
	term.mu.Lock()
	term.pace.rate = [2]float64{1e9, 1e9}
	term.mu.Unlock()
	for _, r := range "αβ" {
		term.Flush([]Cell{{Rune: r}}, 1, 1)
		waitFor(t, "a frame", func() bool { return strings.ContainsRune(a.written(), r) })
	}
	term.mu.Lock()
	term.pace.drain = true
	term.mu.Unlock()
	term.Flush([]Cell{{Rune: 'γ'}}, 1, 1)
	time.Sleep(paceDead / 2)
	a.answer() // a's: b is still out, so c waits on, its deadline moved
	start := time.Now()
	for !strings.Contains(a.written(), "γ") {
		if time.Since(start) > paceDead+time.Second {
			t.Fatalf("a frame held %v past the last answer", time.Since(start))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if d := time.Since(start); d < paceDead-50*time.Millisecond {
		t.Fatalf("a frame went %v after an answer that moved its deadline paceDead on", d)
	}
}

// Fini and Suspend hand the terminal back as the last answer it owes is in: at once where
// all are, or are too old to come, the rest of the way on for one out, and at settleMost on
// a terminal that never answers
func TestTheTerminalIsHandedBackOnceItHasAnswered(t *testing.T) {
	const trip, gone, never = 60 * time.Millisecond, 20 * time.Millisecond, time.Hour
	frame := func(term *termImpl) { term.Flush([]Cell{{Rune: 'a'}}, 1, 1) }
	keys := func(term *termImpl) { term.SetKeyReport(KeyReportFull, KeySourceProtocol) }
	focus := func(term *termImpl) { term.SetFocusMode(true) }
	all := func(term *termImpl) { keys(term); focus(term); frame(term) }
	for _, c := range []struct {
		name  string
		trip  time.Duration
		at    time.Duration // when it is asked, from Init
		ask   func(term *termImpl)
		since time.Duration // how long before it is handed back
		want  time.Duration
	}{
		{"asked by Init alone", trip, 0, func(*termImpl) {}, 0, trip},
		{"every answer in", trip, time.Second, all, time.Second, 0},
		{"a frame's out", trip, time.Second, frame, gone, trip - gone},
		{"the keys' out", trip, time.Second, keys, gone, trip - gone},
		{"focus reports just on", trip, time.Second, focus, gone, trip},
		{"no answer", never, 0, all, 0, settleMost},
		{"no answer, asked long since", never, 0, all, 2 * paceDead, 0},
	} {
		for what, back := range map[string]func(term *termImpl){"Fini": (*termImpl).Fini, "Suspend": func(term *termImpl) { term.Suspend() }} {
			synctest.Test(t, func(t *testing.T) {
				term := newTerm(&linkBackend{trip: c.trip, stirs: make(chan bool, 1)}, ColorMode256)
				if err := term.Init(); err != nil {
					t.Fatal(err)
				}
				defer term.Fini()
				time.Sleep(c.at)
				c.ask(term)
				synctest.Wait()
				time.Sleep(c.since)
				start := time.Now()
				back(term)
				if took := time.Since(start); took != c.want {
					t.Errorf("%s, %s: took %v, want %v", c.name, what, took, c.want)
				}
			})
		}
	}
}
