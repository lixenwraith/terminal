package terminal

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lixenwraith/color"
)

// Host is a screen with its player's keys and pointer that is open already and
// speaks in cells and Events itself: a window, a page, a phone's view. Its
// Events carry a resize as an EventResize, and Size is the grid it then holds.
type Host interface {
	Surface
	Size() (cols, rows int)
	Blocked() time.Duration // how long it has held a frame it has not drawn
	Events() <-chan Event
	// SetPointerMode selects the pointer events reported: none, buttons and
	// drags, or every motion as well
	SetPointerMode(enabled, motion bool)
	// SetKeyReport is answered with an EventKeyReport on Events, as HostKeys.Ask posts
	SetKeyReport(report KeyReport, allow KeySource) error
}

// Cursor is a Terminal's cursor as a host draws it: the cell at X, Y in reverse
// video while Visible, as a terminal draws its block. A Terminal over a host with
// a SetCursor(Cursor) method hands it the whole cursor at each SetCursorVisible
// and MoveCursor.
type Cursor struct {
	X, Y    int
	Visible bool
}

// Reverse swaps the colors of the cursor's cell in a frame of width by height
// cells where it is visible and within it; a second call puts them back
func (c Cursor) Reverse(cells []Cell, width, height int) {
	if c.Visible && c.X >= 0 && c.Y >= 0 && c.X < width && c.Y < height {
		cells[c.Y*width+c.X].Attrs ^= AttrReverse
	}
}

// hostTerm is a Host as a Terminal: Size, ColorMode, Blocked, Flush, Sync and
// SetKeyReport are the embedded host's
type hostTerm struct {
	Host

	events      chan Event // the host's, its resizes aside
	resizeCh    chan ResizeEvent
	syntheticCh chan Event
	quit        chan struct{}
	pumped      chan struct{} // pump returned

	focus atomic.Bool // SetFocusMode asked for the host's focus events

	mu        sync.Mutex
	pumping   bool
	finalized bool
	cursor    Cursor
}

// NewWithHost creates a Terminal over h, open already: Init opens nothing, Fini
// calls h's Close when it has one, and the cursor calls reach its SetCursor. Its
// paste is one EventPaste whatever the paste mode
func NewWithHost(h Host) Terminal {
	return &hostTerm{
		Host:        h,
		events:      make(chan Event, 256),
		resizeCh:    make(chan ResizeEvent, 1),
		syntheticCh: make(chan Event, 16),
		quit:        make(chan struct{}),
		pumped:      make(chan struct{}),
	}
}

// Init starts taking the host's events
func (t *hostTerm) Init() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.pumping && !t.finalized {
		t.pumping = true
		go t.pump()
	}
	return nil
}

// pump moves the host's events to PollEvent, a resize by way of ResizeChan as a
// tty's goes and a focus event only once SetFocusMode asked. A full queue drops
// an event, as an input reader's does, so a resize never waits behind keys
// nobody polls
func (t *hostTerm) pump() {
	defer close(t.pumped)
	for {
		select {
		case <-t.quit:
			return
		case ev, ok := <-t.Events():
			switch {
			case !ok:
				return
			case ev.Type == EventResize:
				postResize(t.resizeCh, ResizeEvent{Width: ev.Width, Height: ev.Height})
			case ev.Type == EventFocus && !t.focus.Load():
			default:
				select {
				case t.events <- ev:
				default:
				}
			}
		}
	}
}

// Suspend has the host give its screen back, as a window minimizing; a host
// without the means says so
func (t *hostTerm) Suspend() error {
	if s, ok := t.Host.(interface{ Suspend() error }); ok {
		return s.Suspend()
	}
	return errors.New("terminal: no suspend on this host")
}

// Fini stops taking the host's events, then closes a host that can be closed
func (t *hostTerm) Fini() {
	t.mu.Lock()
	if t.finalized {
		t.mu.Unlock()
		return
	}
	t.finalized = true
	pumping := t.pumping
	t.mu.Unlock()

	close(t.quit)
	if pumping {
		<-t.pumped
	}
	if c, ok := t.Host.(interface{ Close() }); ok {
		c.Close()
	}
}

func (t *hostTerm) ResizeChan() <-chan ResizeEvent { return t.resizeCh }

// Waits is false: a host keeps the newest frame alone and draws it at its own pace
func (t *hostTerm) Waits() bool { return false }

// Clear is a frame of blank cells: a host takes frames and nothing else
func (t *hostTerm) Clear(bg color.RGB) {
	cols, rows := t.Size()
	t.Flush(slices.Repeat([]Cell{{Rune: ' ', Bg: bg}}, max(cols*rows, 0)), cols, rows)
}

// SetCursorVisible shows or hides the cursor of a host that draws one
func (t *hostTerm) SetCursorVisible(visible bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cursor.Visible = visible
	t.setCursor()
}

// MoveCursor places the cursor of a host that draws one, within its grid
func (t *hostTerm) MoveCursor(x, y int) {
	cols, rows := t.Size()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cursor.X, t.cursor.Y = max(min(x, cols-1), 0), max(min(y, rows-1), 0)
	t.setCursor()
}

// setCursor hands the cursor to a host that draws one, until Fini; mu held
func (t *hostTerm) setCursor() {
	if c, ok := t.Host.(interface{ SetCursor(Cursor) }); ok && !t.finalized {
		c.SetCursor(t.cursor)
	}
}

// PollEvent blocks until the next event, a synthetic one first; once Fini has
// begun or the host's events have ended it is EventClosed, after those queued
func (t *hostTerm) PollEvent() Event {
	select {
	case ev := <-t.syntheticCh:
		return ev
	default:
	}
	select {
	case ev := <-t.syntheticCh:
		return ev
	case ev := <-t.events:
		return ev
	case re := <-t.resizeCh:
		return Event{Type: EventResize, Width: re.Width, Height: re.Height}
	case <-t.quit:
	case <-t.pumped:
	}
	select {
	case ev := <-t.events:
		return ev
	default:
		return Event{Type: EventClosed}
	}
}

// PostEvent injects a synthetic event, dropped when the queue of them is full
func (t *hostTerm) PostEvent(ev Event) {
	select {
	case t.syntheticCh <- ev:
	default:
	}
}

func (t *hostTerm) SetMouseMode(mode MouseMode) error {
	t.SetPointerMode(mode != MouseModeNone, mode&MouseModeMotion != 0)
	return nil
}

func (t *hostTerm) SetPasteMode(bool) error { return nil }

// SetSignalMode does nothing: a host's own close, a window's button, is its EventClosed
func (t *hostTerm) SetSignalMode(bool) error { return nil }

// SetFocusMode passes on the focus events of a host that posts them
func (t *hostTerm) SetFocusMode(on bool) error {
	t.focus.Store(on)
	return nil
}
