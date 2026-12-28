package terminal

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lixenwraith/color"
)

// fakeHost records what a Terminal asks of its host; its events are unbuffered,
// so a send returns once the Terminal is done with the event before it
type fakeHost struct {
	events          chan Event
	cells           []Cell
	width, height   int
	enabled, motion bool
	closed          int
	cursors         []Cursor
}

func (h *fakeHost) ColorMode() ColorMode                    { return ColorModeTrueColor }
func (h *fakeHost) Sync()                                   {}
func (h *fakeHost) Size() (int, int)                        { return 3, 2 }
func (h *fakeHost) Blocked() time.Duration                  { return 0 }
func (h *fakeHost) Events() <-chan Event                    { return h.events }
func (h *fakeHost) SetKeyReport(KeyReport, KeySource) error { return nil }
func (h *fakeHost) Close()                                  { h.closed++ }

func (h *fakeHost) Flush(cells []Cell, width, height int) {
	h.cells, h.width, h.height = slices.Clone(cells), width, height
}

func (h *fakeHost) SetPointerMode(enabled, motion bool) { h.enabled, h.motion = enabled, motion }

func (h *fakeHost) SetCursor(c Cursor) { h.cursors = append(h.cursors, c) }

// TestTheCursorCallsReachTheHostAsTheWholeCursor: each call that changes the cursor
// hands a host that draws one the whole of it, a move kept within the host's grid
// and the terminal's own shape a block; after Fini nothing reaches the host
func TestTheCursorCallsReachTheHostAsTheWholeCursor(t *testing.T) {
	h := &fakeHost{events: make(chan Event)}
	term := NewWithHost(h)
	term.Init()
	term.MoveCursor(1, 1)
	term.SetCursorVisible(true)
	term.MoveCursor(-4, 9)
	term.SetCursorShape(CursorBar)
	term.SetCursorVisible(false)
	term.SetCursorColor(color.RGB{G: 7}, true)
	term.SetCursorColor(color.RGB{G: 8}, false)
	term.Fini()
	term.MoveCursor(2, 0)
	term.SetCursorVisible(true)
	want := []Cursor{{X: 1, Y: 1}, {X: 1, Y: 1, Visible: true}, {X: 0, Y: 1, Visible: true},
		{X: 0, Y: 1, Visible: true, Shape: CursorBar}, {X: 0, Y: 1, Shape: CursorBar},
		{X: 0, Y: 1, Shape: CursorBar, Color: color.RGB{G: 7}, Colored: true}, {X: 0, Y: 1, Shape: CursorBar}}
	for i := range 3 { // the host's own
		want[i].Shape = CursorBlock
	}
	if !slices.Equal(h.cursors, want) {
		t.Fatalf("the host was handed %+v, want %+v", h.cursors, want)
	}
}

// A cursor is in its cell's own two colors where they can be told apart, as either half of
// a pair is where the first can, and in white or black where not: over any cell it differs
// from the ground, and a block's letter from the block. One with a color is in that
func TestACursorCanBeToldFromItsCell(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	near := func(a, b color.RGB) bool { return color.RedmeanDistance(a, b) < nearMost }
	random := func() color.RGB { return unpack(rng.Uint32()) }
	for range 100000 {
		bg := random()
		fg := color.RGB{R: bg.R + uint8(rng.IntN(60)), G: bg.G - uint8(rng.IntN(60)), B: bg.B}
		if rng.IntN(2) == 0 {
			fg = random()
		}
		cell, spacer := Cell{Fg: fg, Bg: bg}, Cell{Fg: random(), Bg: random()}
		for shape := range CursorHollow + 1 {
			own := Cursor{Shape: shape, Color: fg, Colored: true}
			if ink, letter := own.Colors(spacer, cell); ink != fg || shape.steady() == CursorBlock && near(letter, ink) {
				t.Fatalf("shape %d of %v over %v is in %v, its letter in %v", shape, fg, bg, ink, letter)
			}
			c := Cursor{Shape: shape}
			ink, letter := c.Colors(cell, cell)
			block := shape.steady() == CursorBlock
			if near(ink, bg) || block && near(letter, ink) || !block && letter != fg || block && letter != bg {
				t.Fatalf("shape %d over %v on %v is in %v, its letter in %v", shape, fg, bg, ink, letter)
			}
			other, _ := c.Colors(cell, spacer)
			if !near(fg, bg) && (ink != fg || other != spacer.Fg) || near(fg, bg) && other != ink {
				t.Fatalf("shape %d over %v on %v is in %v, and in %v over the other half, %v", shape, fg, bg, ink, other, spacer.Fg)
			}
		}
	}
}

// A blinking cursor is hidden and shown in turn, shown again by each change of it,
// and rests shown; a steady one, a hidden one and one at rest leave no timer, so a
// host with any of them, or with none asked for, takes no wakeup
func TestOnlyAShownCursorsBlinkWakesAHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &fakeHost{events: make(chan Event)}
		term := NewWithHost(h).(*hostTerm)
		term.Init()
		defer term.Fini()
		// shown is whether the host has shown the cursor each time it was told since
		told := 0
		shown := func(wait time.Duration) (each []bool) {
			time.Sleep(wait)
			synctest.Wait()
			term.mu.Lock() // as the host is told under it
			defer term.mu.Unlock()
			for _, c := range h.cursors[told:] {
				each = append(each, c.Visible)
			}
			told = len(h.cursors)
			return each
		}
		idle := func(what string) {
			t.Helper()
			shown(0)
			armed := term.blinker != nil && term.blinker.Stop()
			if each := shown(time.Hour); armed || each != nil {
				t.Errorf("%s: a timer waits %v, and the host was told %v in an hour", what, armed, each)
			}
		}
		idle("no cursor asked for")
		term.SetCursorVisible(true)
		idle("the host's own shape")
		term.SetCursorShape(CursorUnderline)
		idle("a steady shape")
		term.SetCursorShape(CursorBarBlink)
		if each := shown(blinkTime * 5 / 2); !slices.Equal(each, []bool{true, false, true}) {
			t.Errorf("a blink showed the cursor %v in its first two turns and a half", each)
		}
		time.Sleep(blinkTime) // hidden now, as a color leaves it
		shown(0)
		term.SetCursorColor(color.RGB{R: 9}, true)
		if each := shown(blinkTime); !slices.Equal(each, []bool{false, true}) {
			t.Errorf("a color in a blink's hidden half showed the cursor %v, want its turn kept", each)
		}
		term.SetCursorColor(color.RGB{}, false)
		shown(0)
		time.Sleep(blinkTime) // hidden now
		term.MoveCursor(1, 0)
		if each := shown(blinkTime / 2); !slices.Equal(each, []bool{false, true}) {
			t.Errorf("a move in a blink's hidden half showed the cursor %v, want it shown at once", each)
		}
		if each := shown(time.Minute); len(each) != blinkMost || !each[len(each)-1] {
			t.Errorf("a cursor left alone was told %d turns, resting %v; want %d, resting shown", len(each), each[len(each)-1], blinkMost)
		}
		idle("a blink at rest")
		term.MoveCursor(2, 0)
		shown(blinkTime * 3 / 2)
		term.SetCursorVisible(false)
		idle("a blinking cursor hidden")
	})
}

// desktopHost is a host with a title, a clipboard and a bell, which notes what it
// is asked
type desktopHost struct {
	fakeHost
	asked []string
}

func (h *desktopHost) SetTitle(title string) { h.asked = append(h.asked, "title "+title) }
func (h *desktopHost) Bell()                 { h.asked = append(h.asked, "bell") }
func (h *desktopHost) Copy(sel Selection, text string) bool {
	h.asked = append(h.asked, fmt.Sprintf("copy %d to %d", len(text), sel))
	return sel == SelectionPrimary
}

// SetTitle, Copy and Bell reach a host that has them until Fini, the title as text
// alone as a terminal's is and the copy whole, its length the host's to bound and
// whether it went the host's to say; one that has none of them is asked nothing
func TestAHostIsAskedForWhatItHas(t *testing.T) {
	h := &desktopHost{fakeHost: fakeHost{events: make(chan Event)}}
	for i, term := range []Terminal{NewWithHost(h), NewWithHost(&fakeHost{events: make(chan Event)})} {
		for round := range 2 {
			term.SetTitle("a\x1b\\b\x07")
			for sel, takes := range []bool{SelectionClipboard: false, SelectionPrimary: true} {
				if went := term.Copy(Selection(sel), strings.Repeat("x", copyMost+1)); went != (takes && i+round == 0) {
					t.Errorf("host %d, round %d: a copy to %d went %v", i, round, sel, went)
				}
			}
			term.Bell()
			term.Fini()
		}
	}
	copied := fmt.Sprintf("copy %d to ", copyMost+1)
	if want := []string{"title a\\b", copied + "0", copied + "1", "bell"}; !slices.Equal(h.asked, want) {
		t.Fatalf("the host was asked %q, want %q", h.asked, want)
	}
}

// A host posts its focus events whenever it can tell, as it posts its keys;
// they reach an application that asked with SetFocusMode, and no other
func TestAHostsFocusReachesWhoeverAsked(t *testing.T) {
	h := &fakeHost{events: make(chan Event)}
	term := NewWithHost(h)
	term.Init()
	defer term.Fini()
	gone := Event{Type: EventFocus}
	h.events <- gone
	h.events <- key('a') // gone is dropped now
	term.SetFocusMode(true)
	h.events <- gone
	h.events <- key('b')
	for _, want := range []Event{key('a'), gone, key('b')} {
		if ev := term.PollEvent(); ev != want {
			t.Fatalf("got %+v, want %+v", ev, want)
		}
	}
}

// TestATerminalOverAHostIsItsScreenAndItsEvents: PollEvent hands on what the host
// reports, a synthetic event first; a resize waits in ResizeChan for either reader,
// the newest alone; a mouse mode is the host's pointer mode and Clear a frame of
// blanks at its size; Fini closes the host once, Init or none; after it, or once the
// host's events end, PollEvent is EventClosed, behind what the host had sent
func TestATerminalOverAHostIsItsScreenAndItsEvents(t *testing.T) {
	h := &fakeHost{events: make(chan Event)}
	term := NewWithHost(h)
	if term.Init() != nil || term.Init() != nil {
		t.Fatal("Init failed over a host that is open")
	}
	resize := func(w, h int) Event { return Event{Type: EventResize, Width: w, Height: h} }
	poll := func(n int) (polled []Event) {
		for range n {
			polled = append(polled, term.PollEvent())
		}
		return polled
	}

	h.events <- key('a')
	h.events <- key('b') // a is queued now
	for range 8 {
		term.PostEvent(key('s'))
	}
	if got := poll(10); !slices.Equal(got, append(slices.Repeat([]Event{key('s')}, 8), key('a'), key('b'))) {
		t.Fatalf("polled %+v, want every synthetic s, then the host's a and b", got)
	}
	h.events <- resize(5, 4)
	h.events <- resize(7, 6)
	h.events <- key('c')
	if re := <-term.ResizeChan(); re != (ResizeEvent{Width: 7, Height: 6}) {
		t.Fatalf("ResizeChan held %+v, want the newest resize", re)
	}
	passed := term.PollEvent()
	h.events <- resize(9, 8)
	if polled := term.PollEvent(); passed != key('c') || polled != resize(9, 8) {
		t.Fatalf("polled %+v then %+v, want c then the next resize", passed, polled)
	}

	for _, m := range []MouseMode{MouseModeClick | MouseModeDrag, MouseModeClick | MouseModeMotion, MouseModeNone} {
		term.SetMouseMode(m)
		if h.enabled != (m != MouseModeNone) || h.motion != (m&MouseModeMotion != 0) {
			t.Fatalf("mouse mode %b set the pointer %v, motion %v", m, h.enabled, h.motion)
		}
	}
	bg := color.RGB{R: 1, G: 2, B: 3}
	term.Clear(bg)
	if !slices.Equal(h.cells, slices.Repeat([]Cell{{Rune: ' ', Bg: bg}}, 6)) || h.width != 3 || h.height != 2 {
		t.Fatalf("Clear flushed %dx%d of %+v", h.width, h.height, h.cells)
	}

	for _, c := range "defg" {
		h.events <- key(c)
	}
	term.Fini()
	term.Fini()
	never := &fakeHost{}
	NewWithHost(never).Fini()
	if h.closed != 1 || never.closed != 1 {
		t.Fatalf("Fini closed the host %d times, and one never initialized %d", h.closed, never.closed)
	}
	if got := poll(5); !slices.Equal(got, []Event{key('d'), key('e'), key('f'), key('g'), {Type: EventClosed}}) {
		t.Fatalf("after Fini polled %+v, want what the host had sent, then EventClosed", got)
	}
	ended := &fakeHost{events: make(chan Event)}
	close(ended.events)
	over := NewWithHost(ended)
	over.Init()
	if ev := over.PollEvent(); ev.Type != EventClosed {
		t.Fatalf("polled %+v over a host whose events had ended", ev)
	}
}

// A host keeps the newest frame alone and draws it at its own pace: none
// flushed to it would wait
func TestNoFrameWaitsOverAHost(t *testing.T) {
	if NewWithHost(&fakeHost{}).Waits() {
		t.Fatal("a frame flushed to a host would wait")
	}
}
