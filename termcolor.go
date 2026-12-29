package terminal

import (
	"bytes"
	"sync/atomic"
	"time"

	"github.com/lixenwraith/color"
)

// TermColor is one of a terminal's own colors: 0 to 255 the palette's, as an index names
// them, and from 256 on what OSC 10 to 19 name, in their order. The palette's and the first
// two of those are asked for; 258 to 265 are kept for the rest.
type TermColor uint16

const (
	ColorForeground TermColor = 256 + iota // of a cell under AttrFgDefault
	ColorBackground                        // and AttrBgDefault
	colorsMost      = iota + 256
)

// The questions for a color (OSC 4, up to its index, 10 and 11), and the mode under which a
// terminal says that its colors changed (DEC mode 2031), by a CSI ? 997 ; 1 n or 2 n
var (
	oscColorAsk   = []byte("\x1b]4;")
	oscTextAsk    = []byte("\x1b]10;?\x1b\\")
	oscGroundAsk  = []byte("\x1b]11;?\x1b\\")
	csiSchemesOn  = []byte("\x1b[?2031h")
	csiSchemesOff = []byte("\x1b[?2031l")
	csiSchemes    = []byte("997;") // behind CSI ?
)

// schemesOn is whether a Terminal has the terminal tell of changes, for EmergencyReset to end
var schemesOn atomic.Bool

// termColors are a terminal's own colors, guarded by its mu: as it last answered, RGB under
// ownColor, those the program asked for, those to ask for next, and whether changes are told
type termColors struct {
	are    [colorsMost]uint32
	wanted [colorsMost]bool
	due    [colorsMost]bool
	told   bool
}

// AskColors asks for the colors named, and from then on after each change the terminal
// tells of. A text console, a program shown no color and a name past the last are not asked:
// with nothing to ask the answer comes at once.
func (t *termImpl) AskColors(which ...TermColor) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.initialized || t.finalized {
		return
	}
	asks, mode := false, t.output.colorMode
	if (mode == ColorMode256 || mode == ColorModeTrueColor) && t.input.console == nil {
		for _, n := range which {
			if n < colorsMost {
				t.colors.wanted[n], t.colors.due[n], asks = true, true, true
			}
		}
	}
	if !asks {
		t.input.sendEvent(Event{Type: EventColors})
		return
	}
	t.input.askColors(true)
}

// Color is a color as the terminal last answered
func (t *termImpl) Color(which TermColor) (c color.RGB, known bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if which >= colorsMost {
		return c, false
	}
	is := t.colors.are[which]
	return unpack(is), is != 0
}

// colorQuestions is what asks for the colors due, for the input reader; none once Fini has
// begun, and a suspend in progress is waited out as a request's writing is
func (t *termImpl) colorQuestions() (b []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.awaitResumeLocked()
	if !t.initialized || t.finalized {
		return nil
	}
	if !t.colors.told {
		t.colors.told = true
		b = t.schemesOnLocked(b)
	}
	for n, due := range t.colors.due {
		switch which := TermColor(n); {
		case !due:
		case which == ColorForeground:
			b = append(b, oscTextAsk...)
		case which == ColorBackground:
			b = append(b, oscGroundAsk...)
		default:
			b = append(append(appendInt(append(b, oscColorAsk...), n), ";?"...), st...)
		}
	}
	clear(t.colors.due[:])
	return b
}

// schemesOnLocked appends what has the terminal tell of changes. Caller MUST hold mu.
func (t *termImpl) schemesOnLocked(b []byte) []byte {
	t.guards(modeSchemes)
	schemesOn.Store(true)
	return append(b, csiSchemesOn...)
}

// colorAnswered takes an answer, for the input reader, and reports whether it is one asked
// for and another than the last
func (t *termImpl) colorAnswered(which TermColor, c color.RGB) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	is := ownColor | rgb(c)
	if which >= colorsMost || !t.colors.wanted[which] || t.colors.are[which] == is {
		return false
	}
	t.colors.are[which] = is
	return true
}

// colorsAgain has every color the program asked for asked for again, the terminal having
// told of a change
func (t *termImpl) colorsAgain() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.colors.due = t.colors.wanted
}

// AskColors is answered at once: a host draws the terminal's own colors itself
func (t *hostTerm) AskColors(...TermColor) {
	select {
	case t.events <- Event{Type: EventColors}:
	default:
	}
}

// Color is what a host draws a cell in that names the color, as CellColors has it
func (t *hostTerm) Color(which TermColor) (c color.RGB, known bool) {
	switch {
	case which < ColorForeground:
		return color.Xterm256(uint8(which)), true
	case which == ColorForeground:
		return defaultFg, true
	case which == ColorBackground:
		return defaultBg, true
	}
	return c, false
}

// An ask for colors as askColors leaves it for the reader
const (
	colorsQuiet uint32 = 1 << iota // the package's own, told of only where a color changed
	colorsTold                     // the program's, which an EventColors ends
)

// colorReader is what the reader has of the terminal's colors: an ask waiting, whether one was
// ever made, before which no answer is read, whether questions are due and out, and for each
// whether an event ends them; fresh is a color changed that no event has told
type colorReader struct {
	ask       atomic.Uint32
	made      bool
	due, out  bool
	ends      [2]bool // of those due, and of those out
	fresh     bool
	questions func() []byte
	answered  func(which TermColor, c color.RGB) bool
	again     func()

	// How much of buf is an answer cut by the end of a read: the answer's own bytes, past
	// which any held are what a key may have sent, 0 where all of it may be keys
	own int
}

// askColors hands an ask to the reader
func (r *inputReader) askColors(told bool) {
	ask := colorsQuiet
	if told {
		ask = colorsTold
	}
	r.colors.ask.Or(ask)
	r.backend.Wake()
}

// colorsClosed ends the questions out, all answered or given up
func (r *inputReader) colorsClosed() {
	c := &r.colors
	if c.out {
		c.fresh, c.out, c.ends[1] = c.fresh || c.ends[1], false, false
		r.tellColors()
	}
}

// tellColors posts what no event has told, once no question is out
func (r *inputReader) tellColors() {
	if r.colors.fresh && !r.colors.out {
		r.colors.fresh = false
		r.sendEvent(Event{Type: EventColors})
	}
}

// answerMost bounds an answer to a color's question in bytes: the longest a terminal sends is
// 34, a palette's color with its alpha
const answerMost = 64

// colorAnswer reads the answer to a color's question that data, ESC ] and on, may be: its length
// once it is taken or given up, 0 where the rest may be on its way, and -1 where the bytes are
// keys. One cut by the end of a read is known by the first letter of its color, and what then
// comes in a later read and is no more of it is a key's.
func (r *inputReader) colorAnswer(data []byte) int {
	own := r.colors.own
	r.colors.own = 0
	which, at, whole := answerHead(data)
	known := r.source == KeySourceProtocol // no key sends an ESC ] there
	if whole {
		if own == 0 {
			if n, body := answerEnd(data, at); n > 0 {
				r.colorIs(which, body)
				return n
			}
		}
		fits := at + colorFits(data[at:])
		if own > 0 && fits < len(data) {
			if n, body := answerEnd(data[:min(len(data), fits+2)], fits); n > 0 && len(body) == 0 {
				r.colorIs(which, data[at:fits])
				return n
			}
		}
		known, at = known || fits > at, fits
	}
	if at == len(data) || known && at+1 == len(data) && data[at] == 0x1b { // or ESC \, cut in two
		if r.colors.own = own; own == 0 && known {
			r.colors.own = at
		}
		return 0
	}
	switch {
	case own > 0:
		return own
	case known:
		return at
	}
	return -1
}

// colorIs hands on the color of an answer, one that names none being passed over
func (r *inputReader) colorIs(which TermColor, body []byte) {
	if c, ok := parseTermColor(body); ok && r.colors.answered(which, c) {
		r.colors.fresh = true
	}
}

// cut reports whether buf holds what may be an answer whose rest has not come
func (r *inputReader) cut() bool { return len(r.buf) > 1 && r.buf[0] == 0x1b && r.buf[1] == ']' }

// cutLeft is what is left of the wait for the rest of it: as long as after an ESC where a key
// may have sent any of it, and else, holding no key back, as long as for any answer
func (r *inputReader) cutLeft() time.Duration {
	if r.colors.own > 0 && len(r.buf) == r.colors.own {
		return max(protoTimeout-time.Since(r.escAt), 0)
	}
	return r.linkLeft()
}

// giveUp takes the answer that has not come whole out of buf and leaves what keys sent
func (r *inputReader) giveUp() {
	own := r.colors.own
	if r.colors.own = 0; own == 0 {
		own = 2
		r.sendKey(0, Event{Type: EventKey, Key: KeyRune, Rune: ']', Modifiers: ModAlt})
	}
	r.buf = append(r.buf[:0], r.buf[own:]...)
}

// answerHead reads the head of an answer, ESC ] 4 ; n ; or ESC ] 10 ; or 11 ;, and returns the
// color it is for and where that begins; short of a whole one, how much of data one may be
func answerHead(data []byte) (which TermColor, at int, whole bool) {
	for which, head := range [...]string{"\x1b]10;", "\x1b]11;", "\x1b]4;"} {
		n := 0
		for n < len(head) && n < len(data) && data[n] == head[n] {
			n++
		}
		if at = max(at, n); n == len(data) {
			return 0, n, false
		}
		if n == len(head) && which < 2 {
			return ColorForeground + TermColor(which), n, true
		}
		if n < len(head) {
			continue
		}
		index := 0
		for n < len(data) && n < len(head)+3 && data[n]-'0' <= 9 {
			index, n = index*10+int(data[n]-'0'), n+1
		}
		if n < len(data) && n > len(head) && data[n] == ';' {
			return TermColor(index), n + 1, true
		}
		return 0, n, false
	}
	return 0, at, false
}

// answerEnd finds BEL or ESC \ behind what is printable from at on, within answerMost bytes of
// data's first: the length they end, and what is ahead of them; 0 where there is no end
func answerEnd(data []byte, at int) (n int, body []byte) {
	for i := at; i < min(len(data), answerMost); i++ {
		switch b := data[i]; {
		case b == '\a':
			return i + 1, data[at:i]
		case b == 0x1b && bytes.HasPrefix(data[i:], st):
			return i + len(st), data[at:i]
		case b < 0x20 || b > 0x7e:
			return 0, nil
		}
	}
	return 0, nil
}

// colorForms are the forms a terminal answers in, each field of one to four hex digits
var colorForms = [...]struct {
	name   string
	fields int
}{{"rgb:", 3}, {"rgba:", 4}}

// colorFits is how much of b a color in one of the forms may begin with
func colorFits(b []byte) (fits int) {
	for _, form := range colorForms {
		n := 0
		for n < len(form.name) && n < len(b) && b[n] == form.name[n] {
			n++
		}
		if fits = max(fits, n); n < len(form.name) {
			continue
		}
		for field := range form.fields {
			if field > 0 {
				if n == len(b) || b[n] != '/' {
					break
				}
				n++
			}
			_, d := hexField(b[n:])
			if n += d; d == 0 {
				break
			}
		}
		return n
	}
	return fits
}

// hexField reads up to four hex digits: their value as a byte's, and how many there are
func hexField(b []byte) (v uint8, n int) {
	x := 0
	for ; n < len(b) && n < 4; n++ {
		c := b[n]
		switch {
		case c-'0' <= 9:
			x = x<<4 | int(c-'0')
		case c|0x20 >= 'a' && c|0x20 <= 'f':
			x = x<<4 | int(c|0x20-'a'+10)
		default:
			return scaled(x, n), n
		}
	}
	return scaled(x, n), n
}

// scaled is x of n hex digits on a byte's scale
func scaled(x, n int) uint8 {
	if n == 0 {
		return 0
	}
	most := 1<<(4*n) - 1
	return uint8((x*0xff + most/2) / most)
}

// parseTermColor reads a color in one of the forms, whole, its alpha read past
func parseTermColor(b []byte) (c color.RGB, ok bool) {
	for _, form := range colorForms {
		rest, named := bytes.CutPrefix(b, []byte(form.name))
		if !named {
			continue
		}
		fields := bytes.Split(rest, []byte("/"))
		if len(fields) != form.fields {
			return c, false
		}
		var v [4]uint8
		for i, field := range fields {
			n := 0
			if v[i], n = hexField(field); n == 0 || n != len(field) {
				return c, false
			}
		}
		return color.RGB{R: v[0], G: v[1], B: v[2]}, true
	}
	return c, false
}
