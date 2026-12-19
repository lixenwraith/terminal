package terminal

import "time"

// pace holds frames back once a terminal is slow to answer for them, so a slow
// link's buffers (the pty's, sshd's, TCP's) hold about a round trip of frames and
// not seconds of them. A frame ends with a status request (DSR 5), answered in
// order once the terminal has taken it, and goes while the bytes unanswered are
// fewer than a round trip's at the rate answers come, plus the last frame's.
type pace struct {
	state   paceState
	out     [paceMost]paceFrame // the requests unanswered, oldest at head
	head, n int
	flight  int           // their bytes
	last    int           // the bytes of the frame sent last
	took    int           // the bytes answered so far
	heard   time.Time     // when the last answer came, or the probe went
	tookAt  time.Time     // when the frame last answered went
	slow    bool          // the last frame's answer came past paceNear of the least delay
	least   time.Duration // the least delay of an answer
	near    time.Time     // when an answer last came within paceNear of it
	drain   bool          // frames wait for every answer, so a probe meets no queue
	rate    [2]float64    // the most bytes a second answered, this period and the last
	period  time.Time     // when this period began
}

// paceFrame is a request out, a frame's or a probe's. What was answered when it
// went is where its sample of the rate begins.
type paceFrame struct {
	at            time.Time // when it went
	bytes         int
	took          int       // the bytes answered when it went
	heard, tookAt time.Time // the last answer then, and when the frame it answered went
	probe         bool
}

type paceState uint8

const (
	paceOff   paceState = iota // frames go as drawn: not asked, or the probe went unanswered
	paceAsked                  // the probe is out
	paceOn                     // the terminal answers
)

const (
	paceMost   = 64                     // the requests unanswered at most
	paceNear   = 150 * time.Millisecond // a queue this long stands without frames waiting
	pacePeriod = 10 * time.Second       // how long a rate seen lasts, and the least delay unmet
	paceDead   = 2 * time.Second        // past a frame's own time, no answer this long stops holding
	paceSettle = 500 * time.Millisecond // how long Fini and Suspend wait for answers out
)

var csiStatus = []byte("\x1b[5n")

// start asks the terminal for its first answer, at Init, ahead of any frame
func (p *pace) start(now time.Time) {
	p.state, p.heard, p.tookAt, p.near, p.period = paceAsked, now, now, now, now
	p.probe(now)
}

// probe is a request with no frame, so its delay is the round trip alone and
// becomes the least: at Init, and after a drain, the queue being empty
func (p *pace) probe(now time.Time) {
	p.drain = false
	p.push(now, len(csiStatus), true)
}

// reprobes reports whether a drain is over: the next frame goes after a probe
func (p *pace) reprobes() bool { return p.drain && p.n == 0 && p.state == paceOn }

// request takes a frame of so many bytes just rendered and reports whether it
// ends with a request: one does while pacing is on and fewer than paceMost are
// out. A probe unanswered for paceDead turns pacing off.
func (p *pace) request(now time.Time, bytes int) bool {
	if p.state == paceAsked && now.Sub(p.heard) > paceDead {
		*p = pace{}
	}
	if p.state == paceOff || p.n == paceMost {
		return false
	}
	bytes += len(csiStatus)
	p.push(now, bytes, false)
	p.last = bytes
	return true
}

func (p *pace) push(now time.Time, bytes int, probe bool) {
	p.flight += bytes
	p.out[(p.head+p.n)%paceMost] = paceFrame{now, bytes, p.took, p.heard, p.tookAt, probe}
	p.n++
}

// answer takes a status report, the answer to the oldest request out. The least
// delay rises only to a probe's: a period with no answer within paceNear of it
// drains the queue for one. A rate sample spans from the last answer the frame
// found, or from when that answer's frame went if longer, as answers come no
// faster than frames went; so it never runs ahead of the link.
func (p *pace) answer(now time.Time) {
	if p.state == paceOff || p.n == 0 {
		return
	}
	f := p.out[p.head]
	p.head, p.n, p.flight, p.took = (p.head+1)%paceMost, p.n-1, p.flight-f.bytes, p.took+f.bytes
	p.state, p.heard, p.tookAt = paceOn, now, f.at
	d := max(now.Sub(f.at), time.Microsecond)
	span := max(now.Sub(f.heard), f.at.Sub(f.tookAt), time.Microsecond)
	if f.probe || p.least == 0 || d < p.least {
		p.least = d
	}
	near := d <= p.least+paceNear
	if near {
		p.near = now
	}
	if !f.probe {
		p.slow = !near
	}
	p.drain = p.drain || now.Sub(p.near) > pacePeriod
	if now.Sub(p.period) > pacePeriod {
		p.rate, p.period = [2]float64{0, p.rate[0]}, now
	}
	p.rate[0] = max(p.rate[0], float64(p.took-f.took)/span.Seconds())
}

// holds reports whether a frame waits for answers: one past the first while the
// probe is out, any in a drain, and any once the bytes out reach a round trip's,
// and paceNear's more while answers come near and none is late, plus the last
// frame's. None waits past the deadline, the terminal having stopped answering.
func (p *pace) holds(now time.Time) bool {
	switch {
	case p.state == paceOff || p.n == 0 || now.After(p.deadline()):
		return false
	case p.state == paceAsked:
		return p.n > 1
	case p.drain:
		return true
	}
	room := p.least
	if !p.slow && now.Sub(p.out[p.head].at) <= p.least+paceNear {
		room += paceNear
	}
	return float64(p.flight) >= max(p.rate[0], p.rate[1])*room.Seconds()+float64(p.last)
}

// deadline is when a terminal that has not answered the oldest request out is
// taken to have stopped answering: paceDead past the later of its going and the
// last answer, and the time its bytes take at the rate seen, up to 4 paceDead
func (p *pace) deadline() time.Time {
	f := &p.out[p.head]
	wait := paceDead
	if r := max(p.rate[0], p.rate[1]); r > 0 {
		wait += min(time.Duration(float64(f.bytes)/r*float64(time.Second)), 4*paceDead)
	}
	if p.heard.After(f.at) {
		return p.heard.Add(wait)
	}
	return f.at.Add(wait)
}

// paceAnswer takes the terminal's answer to its oldest request out, for the input
// reader; a frame held for it goes once the pace allows
func (t *termImpl) paceAnswer() {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.pace.answer(now)
	select {
	case t.answered <- struct{}{}:
	default:
	}
	if t.holding && !t.pace.holds(now) {
		select {
		case t.wake <- struct{}{}:
		default:
		}
	}
}

// paceWakeLocked has the writer look again at the pace's deadline, a frame being
// held for answers that may not come. Caller MUST hold mu.
func (t *termImpl) paceWakeLocked() {
	wait := time.Until(t.pace.deadline())
	if t.paceTimer == nil {
		t.paceTimer = time.AfterFunc(wait, func() {
			select {
			case t.wake <- struct{}{}:
			default:
			}
		})
		return
	}
	t.paceTimer.Reset(wait)
}

// paceSettleLocked waits, mu released meanwhile, until what is queued is written
// and the requests out are answered, so no answer reaches whatever takes the
// terminal next; for paceSettle at most. Caller MUST hold mu.
func (t *termImpl) paceSettleLocked() {
	deadline := time.Now().Add(paceSettle)
	for t.pace.state != paceOff && t.pace.n > 0 {
		left := time.Until(deadline)
		if left <= 0 {
			return
		}
		t.mu.Unlock()
		select {
		case <-t.answered:
		case <-t.drained:
		case <-time.After(left):
		}
		t.mu.Lock()
	}
}
