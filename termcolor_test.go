package terminal

import (
	"cmp"
	"fmt"
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lixenwraith/color"
)

// colorTerm is a linkBackend that is asked for its colors: it answers each question by has,
// one it has none for not at all, a late one's behind its other answers, and with no form of
// the key protocol but where full. Silent it answers nothing.
type colorTerm struct {
	linkBackend
	has          map[TermColor]string // each answer less its head and its end
	late         map[TermColor]time.Duration
	end          string // of an answer, ESC \ where ""
	full, silent bool
	flags        int
	before       string // what was written by the time the process stopped
}

var colorRequest = regexp.MustCompile(`\x1b(?:\](4;(\d+)|10|11);\?\x1b\\|\[(\?u|>(\d*)u|<u|c|5n))`)

func (c *colorTerm) Write(p []byte) error {
	c.fakeBackend.Write(p)
	for _, m := range colorRequest.FindAllStringSubmatch(string(p), -1) {
		at, answer := time.Now().Add(c.trip), ""
		switch m[3] {
		case "":
			which := map[string]TermColor{"10": ColorForeground, "11": ColorBackground}[m[1]]
			if n, err := strconv.Atoi(m[2]); err == nil {
				which = TermColor(n)
			}
			if is, ok := c.has[which]; ok {
				at, answer = at.Add(c.late[which]), "\x1b]"+m[1]+";"+is+cmp.Or(c.end, "\x1b\\")
			}
		case "c":
			answer = "\x1b[?62;22c"
		case "5n":
			answer = "\x1b[0n"
		case "?u":
			if c.full {
				answer = fmt.Sprintf("\x1b[?%du", c.flags)
			}
		case "<u":
			c.flags = 0
		default:
			c.flags, _ = strconv.Atoi(m[4])
		}
		if answer != "" && !c.silent {
			c.send(at, answer)
		}
	}
	return nil
}

func (c *colorTerm) send(at time.Time, data string) {
	c.linkBackend.send(at, data)
	c.mu.Lock()
	slices.SortStableFunc(c.sent, func(a, b arrival) int { return a.at.Compare(b.at) })
	c.mu.Unlock()
}

func (c *colorTerm) suspend() error {
	time.Sleep(time.Second)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.before = c.out.String()
	c.out.Reset()
	return nil
}

// open is c as a Terminal whose Init is answered, in full with its keys so
func (c *colorTerm) open(t *testing.T, mode ColorMode) *termImpl {
	t.Helper()
	c.stirs = make(chan bool, 1)
	term := newTerm(c, mode)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	if c.full {
		term.SetKeyReport(KeyReportReleases, KeySourceProtocol)
		time.Sleep(time.Second)
	}
	came(term)
	return term
}

// came is the events of the reader's since it was last asked
func came(term *termImpl) (events []Event) {
	synctest.Wait()
	for {
		select {
		case ev := <-term.input.eventCh:
			events = append(events, ev)
		default:
			return events
		}
	}
}

// A program's ask is one question a color and one event: once the terminal has answered all it
// was asked, though it has none of them, or two seconds on where it never does. An answer that
// comes behind that is an event of its own. A color is known once it is answered, in whatever
// digits, and no byte of an answer is a key.
func TestATerminalIsAskedForItsColors(t *testing.T) {
	const trip = 40 * time.Millisecond
	fg, bg, red := color.RGB{R: 0x10, G: 0x10, B: 0x10}, color.RGB{R: 0xff, G: 0xff, B: 0xf0}, color.RGB{R: 0xcd}
	all := map[TermColor]string{1: "rgb:cd/00/0", ColorForeground: "rgb:1010/1010/1010", ColorBackground: "rgba:ffff/FFFF/f0f0/8000"}
	for _, c := range []struct {
		name  string
		term  *colorTerm
		after []time.Duration // when each event comes
		known map[TermColor]color.RGB
	}{
		{"all", &colorTerm{has: all}, []time.Duration{trip}, map[TermColor]color.RGB{1: red, ColorForeground: fg, ColorBackground: bg}},
		{"all, by BEL", &colorTerm{has: all, end: "\a"}, []time.Duration{trip}, map[TermColor]color.RGB{1: red, ColorForeground: fg, ColorBackground: bg}},
		{"all, its keys in full", &colorTerm{has: all, full: true}, []time.Duration{trip}, map[TermColor]color.RGB{1: red, ColorForeground: fg, ColorBackground: bg}},
		{"some", &colorTerm{has: map[TermColor]string{ColorBackground: all[ColorBackground]}}, []time.Duration{trip}, map[TermColor]color.RGB{ColorBackground: bg}},
		{"none", &colorTerm{}, []time.Duration{trip}, nil},
		{"never", &colorTerm{has: all, silent: true}, []time.Duration{protoTimeout}, nil},
		{"one late", &colorTerm{has: all, late: map[TermColor]time.Duration{ColorBackground: time.Second}},
			[]time.Duration{trip, trip + time.Second}, map[TermColor]color.RGB{1: red, ColorForeground: fg, ColorBackground: bg}},
		{"one later than it is waited for", &colorTerm{has: all, late: map[TermColor]time.Duration{1: 3 * time.Second}},
			[]time.Duration{trip, trip + 3*time.Second}, map[TermColor]color.RGB{1: red, ColorForeground: fg, ColorBackground: bg}},
		{"in no form a color has", &colorTerm{has: map[TermColor]string{1: "red", ColorForeground: "rgb:1/2", ColorBackground: "?"}}, []time.Duration{trip}, nil},
	} {
		synctest.Test(t, func(t *testing.T) {
			b := c.term
			b.trip = trip
			term := b.open(t, ColorModeTrueColor)
			defer term.Fini()
			before, start := len(b.written()), time.Now()
			term.AskColors(1, ColorForeground, ColorBackground, 258, 999)
			for i, after := range c.after {
				time.Sleep(time.Until(start.Add(after - time.Millisecond)))
				if early := came(term); len(early) > 0 {
					t.Errorf("%s: %+v came ahead of event %d", c.name, early, i)
				}
				time.Sleep(time.Millisecond)
				if got := came(term); !slices.Equal(got, []Event{{Type: EventColors}}) {
					t.Errorf("%s: after %v came %+v, want an EventColors", c.name, after, got)
				}
			}
			time.Sleep(10 * time.Second)
			if more := came(term); len(more) > 0 {
				t.Errorf("%s: then came %+v", c.name, more)
			}
			if asked, want := b.written()[before:], "\x1b[?2031h\x1b]4;1;?\x1b\\\x1b]10;?\x1b\\\x1b]11;?\x1b\\\x1b[c"; asked != want {
				t.Errorf("%s: asked %q, want %q", c.name, asked, want)
			}
			known := map[TermColor]color.RGB{}
			for which := range TermColor(300) {
				if is, ok := term.Color(which); ok {
					known[which] = is
				}
			}
			if !maps.Equal(known, c.known) {
				t.Errorf("%s: the colors known are %v, want %v", c.name, known, c.known)
			}
		})
	}
}

// Colors are asked of no text console, nor by a program shown none, and with none to ask for:
// the answer is there at once and nothing is sent, as nothing is of a program that never asks
func TestNoColorIsAskedForWhereNoneIsShown(t *testing.T) {
	for _, c := range []struct {
		mode  ColorMode
		which []TermColor
	}{{ColorModeNone, []TermColor{ColorBackground}}, {ColorMode16, []TermColor{ColorBackground}}, {ColorMode256, nil}, {ColorModeTrueColor, []TermColor{258}}} {
		synctest.Test(t, func(t *testing.T) {
			b := &colorTerm{has: map[TermColor]string{ColorBackground: "rgb:0/0/0"}}
			term := b.open(t, c.mode)
			before := b.written()
			term.AskColors(c.which...)
			if got := came(term); !slices.Equal(got, []Event{{Type: EventColors}}) || b.written() != before {
				t.Errorf("mode %v asked for %v: came %+v and sent %q", c.mode, c.which, got, b.written()[len(before):])
			}
			term.Fini()
			if out := b.written(); strings.Contains(out, "2031") {
				t.Errorf("mode %v asked for %v: Fini ended a mode never set: %q", c.mode, c.which, out)
			}
		})
	}
}

// A change the terminal tells of has what was asked for asked for again, and is an event where a
// color is another; so has the screen's return from a suspend, meanwhile no change being told
// of. What tells of them is ended by Suspend, Fini and EmergencyReset.
func TestAChangeOfTheTerminalsColorsIsToldOf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &colorTerm{has: map[TermColor]string{ColorBackground: "rgb:00/00/00"}}
		b.trip = 5 * time.Millisecond
		term := b.open(t, ColorModeTrueColor)
		b.typed("\x1b[?997;2n") // which nobody asked for
		term.AskColors(ColorBackground)
		time.Sleep(time.Second)
		came(term)
		turns := func(what, to string, tell func(), want ...Event) {
			t.Helper()
			before := strings.Count(b.written(), "\x1b]11;?")
			b.has[ColorBackground] = to
			tell()
			time.Sleep(time.Second)
			if got := came(term); !slices.Equal(got, want) {
				t.Errorf("%s: %+v, want %+v", what, got, want)
			}
			if n := strings.Count(b.written(), "\x1b]11;?") - before; n != 1 && what != "a suspend" {
				t.Errorf("%s: asked %d times, want once", what, n)
			}
		}
		turns("another", "rgb:ff/ff/ff", func() { b.typed("\x1b[?997;2n") }, Event{Type: EventColors})
		turns("the same", "rgb:ff/ff/ff", func() { b.typed("\x1b[?997;1n") })
		turns("told of twice at once", "rgb:80/80/80", func() { b.typed("\x1b[?997;2n\x1b[?997;1n") }, Event{Type: EventColors})
		turns("asked for again", "rgb:80/80/80", func() { term.AskColors(ColorBackground) }, Event{Type: EventColors})
		turns("a suspend", "rgb:00/00/00", func() { _ = term.Suspend() }, Event{Type: EventColors})
		if is, ok := term.Color(ColorBackground); is != (color.RGB{}) || !ok {
			t.Errorf("the background is %v, %v, want black", is, ok)
		}
		var crash strings.Builder
		EmergencyReset(&crash)
		back := b.written()
		term.Fini()
		for by, sent := range map[string]string{"Suspend": b.before, "EmergencyReset": crash.String(), "Fini": b.written()[len(back):]} {
			if !strings.Contains(sent, "\x1b[?2031l") {
				t.Errorf("%s left the terminal telling: %q", by, sent)
			}
		}
		if !strings.Contains(back, "\x1b[?2031h") {
			t.Errorf("the screen came back with nothing telling of a change: %q", back)
		}
	})
}

func (c *colorTerm) typed(in string) { c.send(time.Now(), in) }

// asKeys is s typed, a read a key, as a terminal sends it, in full or as bytes, and the events
// that are those keys; ] is typed with Alt
func asKeys(s string, full bool) (reads []string, events []Event) {
	for _, r := range s {
		ev, in := key(r), string(r)
		if r == ']' {
			ev.Modifiers, in = ModAlt, "\x1b]"
		}
		reads, events = append(reads, in), append(events, ev)
		if full {
			reads[len(reads)-1] = fmt.Sprintf("\x1b[%d;%d;%[1]du\x1b[%[1]d;%[2]d:3u", r, 1+ev.Modifiers)
			ev.Action = KeyRelease
			events = append(events, ev)
		}
	}
	return reads, events
}

// Alt+] is ESC ] as an answer begins. Alone it is a key once the rest of one is late: 10 ms on
// where the terminal is at hand, and behind a link the round trip and 10 ms more, 100 at most;
// before any ask at once, as where the terminal reports its keys in full, whose Alt+] is no
// ESC ]. Letters and digits typed behind it, however fast, are the keys they are, none later
// than it.
func TestAltBracketAndWhatIsTypedBehindItAreKeysAfterAnAsk(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct {
		name       string
		full, asks bool
		trip, wait time.Duration
	}{
		{"at hand", false, true, 0, 10 * ms},
		{"over a link", false, true, 50 * ms, 60 * ms},
		{"over a slow link", false, true, 300 * ms, 100 * ms},
		{"never asked", false, false, 50 * ms, 0},
		{"in full", true, true, 50 * ms, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			b := &colorTerm{full: c.full, has: map[TermColor]string{ColorBackground: "rgb:0/0/0"}}
			term := b.open(t, ColorModeTrueColor)
			defer term.Fini()
			term.mu.Lock()
			term.told = len(term.trips)
			for i := range term.trips {
				term.trips[i] = c.trip
			}
			term.mu.Unlock()
			if c.asks {
				term.AskColors(ColorBackground)
				time.Sleep(time.Second)
				came(term)
			}
			for _, typed := range []string{"]", "]hello", "]abc", "]]", "]1", "]11;", "]11;x", "]4;1;x", "]4;12345", "]10;abc", "x]f"} {
				for _, gap := range []time.Duration{-1, 0, ms} { // all in one read, or a read a key
					reads, want := asKeys(typed, c.full)
					if gap < 0 {
						reads, gap = []string{strings.Join(reads, "")}, 0
					}
					for _, in := range reads {
						b.typed(in)
						time.Sleep(gap)
					}
					if c.wait > 0 && typed == "]" {
						time.Sleep(c.wait - ms - gap)
						if got := came(term); len(got) > 0 {
							t.Errorf("%s: Alt+] alone came before %v", c.name, c.wait)
						}
						time.Sleep(ms)
					} else {
						time.Sleep(c.wait)
					}
					if got := came(term); !slices.Equal(got, want) {
						t.Errorf("%s: %q typed %v apart is %+v after %v, want %+v", c.name, typed, gap, got, c.wait, want)
					}
					time.Sleep(time.Second)
					came(term)
				}
			}
		})
	}
}

// An answer that never ends holds no key: what is typed behind it, in a read of its own or
// where it is no more of one, is the keys it was, at once or as soon as Alt+] alone is one, in
// both forms a terminal sends its keys in. The answer is given up with it, or in two seconds
// by itself, and is no key either; the next answer is read as any.
func TestAnAnswerThatNeverEndsHoldsNoKey(t *testing.T) {
	const whole = "\x1b]11;rgb:ffff/8080/00f0"
	for _, full := range []bool{false, true} {
		for n := len("\x1b]11;r"); n <= len(whole); n++ {
			for _, typed := range []string{"hello", "abc", "f", "0/0", "]a", "beef/beef/beef"} {
				for _, after := range []time.Duration{0, 50 * time.Millisecond, 3 * time.Second} {
					synctest.Test(t, func(t *testing.T) {
						b := &colorTerm{full: full}
						term := b.open(t, ColorModeTrueColor)
						defer term.Fini()
						term.AskColors(ColorBackground)
						b.typed(whole[:n])
						time.Sleep(after)
						reads, want := asKeys(typed, full)
						for _, in := range reads {
							b.typed(in)
						}
						synctest.Wait()
						time.Sleep(escapeWait)
						got := slices.DeleteFunc(came(term), func(ev Event) bool { return ev.Type == EventColors })
						if !slices.Equal(got, want) {
							t.Errorf("full %v: %q, and %v on %q typed, is %+v; want %+v", full, whole[:n], after, typed, got, want)
						}
						b.typed(whole + "\a")
						synctest.Wait()
						if is, _ := term.Color(ColorBackground); is != (color.RGB{R: 0xff, G: 0x80, B: 0x01}) {
							t.Errorf("full %v: the answer behind it is %v", full, is)
						}
						if got := came(term); slices.ContainsFunc(got, func(ev Event) bool { return ev.Type == EventKey }) {
							t.Errorf("full %v: the answer behind it is %+v", full, got)
						}
					})
				}
			}
		}
	}
	r := &inputReader{colors: colorReader{made: true, answered: func(TermColor, color.RGB) bool { return true }}}
	if got, held := parsedBy(r, whole[:12]+"hello"); held != 0 || len(got) != 5 {
		t.Errorf("letters in a read with an answer they end are %+v, %d held back", got, held)
	}
}

// Answers in any form, among keys, are no keys and are each taken, however reads cut them, and
// a reader holds back no more than an answer's most
func TestAnAnswerCutAnywhereIsRead(t *testing.T) {
	type taken struct {
		which TermColor
		c     color.RGB
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 4000 {
		var colors, wants []taken
		var in strings.Builder
		var keys []Event
		r := &inputReader{report: KeyReport(rng.IntN(2)) * KeyReportFull}
		r.colors.made = true
		r.colors.answered = func(which TermColor, c color.RGB) bool {
			colors = append(colors, taken{which, c})
			return true
		}
		for range 1 + rng.IntN(3) {
			for range rng.IntN(3) {
				k := rune('a' + rng.IntN(26))
				in.WriteRune(k)
				keys = append(keys, key(k))
			}
			which := TermColor(rng.IntN(258))
			head := fmt.Sprintf("4;%d", which)
			if which >= ColorForeground {
				head = strconv.Itoa(10 + int(which-ColorForeground))
			}
			c := color.RGB{R: uint8(rng.Uint32()), G: uint8(rng.Uint32()), B: uint8(rng.Uint32())}
			body := fmt.Sprintf("rgb:%02x/%02x%02x/%02X", c.R, c.G, c.G, c.B)
			if rng.IntN(2) == 0 {
				body = strings.Replace(body, "rgb", "rgba", 1) + "/ffff"
			}
			in.WriteString("\x1b]" + head + ";" + body + []string{"\a", "\x1b\\"}[rng.IntN(2)])
			wants = append(wants, taken{which, c})
		}
		var reads []string
		for rest := in.String(); rest != ""; {
			n := 1 + rng.IntN(len(rest))
			if rng.IntN(4) == 0 {
				n = 1
			}
			reads, rest = append(reads, rest[:n]), rest[n:]
		}
		got, held := parsedBy(r, reads...)
		for i := range got {
			got[i].Text, got[i].Report = "", 0
		}
		if !slices.Equal(got, keys) || !slices.Equal(colors, wants) || held != 0 {
			t.Fatalf("%q: keys %+v and colors %v, %d held back; want %+v and %v", reads, got, colors, held, keys, wants)
		}
	}
}

// A host is asked nothing: it draws a terminal's own colors itself, in those it says
func TestAHostsColorsAreThoseItDraws(t *testing.T) {
	h := &fakeHost{events: make(chan Event)}
	term := NewWithHost(h)
	defer term.Fini()
	term.AskColors(ColorBackground)
	if ev := poll(t, term); ev != (Event{Type: EventColors}) {
		t.Errorf("asked, a host came to %+v", ev)
	}
	for which := range TermColor(260) {
		cell := Cell{Attrs: AttrFg256 | AttrBgDefault}
		cell.Fg.R = uint8(which)
		fg, bg := CellColors(cell)
		if which == ColorForeground {
			cell.Attrs = AttrFgDefault
			fg, _ = CellColors(cell)
		} else if which == ColorBackground {
			fg = bg
		}
		if is, ok := term.Color(which); ok != (which <= ColorBackground) || ok && is != fg {
			t.Errorf("color %d is %v, %v; a cell is drawn in %v", which, is, ok, fg)
		}
	}
}

// Whatever bytes arrive once colors were asked for, however reads split them, the reader holds
// back no more than ESC and the longest sequence, and nothing once four DEL and a paste's end
// follow
func FuzzAnAnswerNeverStallsTheKeys(f *testing.F) {
	for _, s := range []string{"\x1b]11;rgb:ffff/ffff/f0f0\x1b\\x", "\x1b\x1b]4;1;rgba:0/0/0/0\a", "\x1b]10;red\x1b\\", "\x1b]4;2", "\x1b]]11;"} {
		f.Add(s, uint(len(s)/2), false)
	}
	f.Fuzz(func(t *testing.T, in string, cut uint, full bool) {
		cut %= uint(len(in)) + 1
		reader := func() *inputReader {
			r := &inputReader{colors: colorReader{made: true, answered: func(TermColor, color.RGB) bool { return true }, again: func() {}}}
			if full {
				r.source, r.decoding, r.report = KeySourceProtocol, true, KeyReportReleases
			}
			return r
		}
		if _, held := parsedBy(reader(), in[:cut], in[cut:]); held > csiMaxLen+1 {
			t.Fatalf("%q: holds %d bytes", in, held)
		}
		if _, held := parsedBy(reader(), in[:cut], in[cut:], "\x7f\x7f\x7f\x7f\x1b[201~"); held != 0 {
			t.Fatalf("%q: stalled holding %d bytes", in, held)
		}
	})
}
