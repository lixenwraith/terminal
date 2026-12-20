package terminal

import (
	"slices"
	"testing"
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

// TestTheCursorCallsReachTheHostAsTheWholeCursor: each call hands a host that
// draws a cursor the whole of it, a move kept within the host's grid; after Fini
// nothing reaches the host
func TestTheCursorCallsReachTheHostAsTheWholeCursor(t *testing.T) {
	h := &fakeHost{events: make(chan Event)}
	term := NewWithHost(h)
	term.Init()
	term.MoveCursor(1, 1)
	term.SetCursorVisible(true)
	term.MoveCursor(-4, 9)
	term.SetCursorVisible(false)
	term.Fini()
	term.MoveCursor(2, 0)
	term.SetCursorVisible(true)
	want := []Cursor{{X: 1, Y: 1}, {X: 1, Y: 1, Visible: true}, {X: 0, Y: 1, Visible: true}, {X: 0, Y: 1}}
	if !slices.Equal(h.cursors, want) {
		t.Fatalf("the host was handed %+v, want %+v", h.cursors, want)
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
