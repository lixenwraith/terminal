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
	// drags, or every motion as well, with EventMouseLeave where the host tells of it
	SetPointerMode(enabled, motion bool)
	// SetKeyReport is answered with an EventKeyReport on Events, as HostKeys.Ask posts
	SetKeyReport(report KeyReport, allow KeySource) error
}

// CursorShape is a cursor's shape and whether it blinks, as DECSCUSR numbers them, and
// behind those a hollow block, a host's alone: a terminal, which draws its own as its
// window loses the focus, is asked for a block. Any other number is CursorDefault.
type CursorShape uint8

const (
	CursorDefault CursorShape = iota // the terminal's own; over a host, CursorBlock
	CursorBlockBlink
	CursorBlock
	CursorUnderlineBlink
	CursorUnderline
	CursorBarBlink
	CursorBar
	CursorHollowBlink
	CursorHollow
)

// known is s, or CursorDefault for a number no shape has
func (s CursorShape) known() CursorShape {
	if s > CursorHollow {
		return CursorDefault
	}
	return s
}

// nested is s as a terminal has it
func (s CursorShape) nested() CursorShape {
	if s > CursorBar {
		return s - CursorBar
	}
	return s
}

// blinks is whether s does: each shape blinks at an odd number and is steady at the next
func (s CursorShape) blinks() bool { return s&1 != 0 }

// steady is s without its blink, as a host draws it
func (s CursorShape) steady() CursorShape { return max(s+s&1, CursorBlock) }

// Cursor is a Terminal's cursor as a host draws it while Visible, over the cell at X, Y
// in what Colors gives: CursorBlock is the cell in reverse video, as a terminal draws it,
// CursorUnderline a line at its foot, CursorBar one down its left edge and CursorHollow one
// around it. It lies beside a frame's cells: to those a frame changes a host adds the
// cells it drew the cursor over and those it is over now.
type Cursor struct {
	X, Y    int
	Visible bool
	Shape   CursorShape
	Color   color.RGB // its own, where Colored
	Colored bool
}

// color is the cursor's own, RGB under ownColor, and 0 for none
func (c Cursor) color() uint32 {
	if c.Colored {
		return ownColor | rgb(c.Color)
	}
	return 0
}

// recolored reports whether c is was but for its color
func (c Cursor) recolored(was Cursor) bool {
	was.Color, was.Colored = c.Color, c.Colored
	return c == was
}

// Over is the cells of a frame of width by height cells the cursor is drawn over,
// from the first up to the second: its own, a wide rune's both but for a bar, which
// stands on the first, and none while it is hidden or outside the frame
func (c Cursor) Over(cells []Cell, width, height int) (from, to int) {
	if !c.Visible || c.X < 0 || c.Y < 0 || c.X >= width || c.Y >= height {
		return 0, 0
	}
	at := c.Y * width
	from, to = c.X, c.X+1
	if row := cells[at : at+width]; from > 0 && pairs(row, from-1) {
		from--
	} else if pairs(row, from) {
		to++
	}
	if c.Shape.steady() == CursorBar {
		to = from + 1
	}
	return at + from, at + to
}

// Colors is what the cursor is drawn in over cell, first being the first of those Over
// gives: its line, or its block's ground and the letter there. With no color of its own they
// are the cell's two, but where first has those too near each other to tell: there it is white,
// or black over a light ground, as a letter is that its block's color would hide.
func (c Cursor) Colors(first, cell Cell) (ink, letter color.RGB) {
	fg, bg := CellColors(cell)
	return c.Shape.over(c.ink(first), fg, bg)
}

// ownColor marks a color as one that is there, black among them
const ownColor = 1 << 24

// ink is the one color the cursor has over all its cells, the first of them first: RGB under
// ownColor, and 0 where it is in each one's foreground
func (c Cursor) ink(first Cell) uint32 {
	if c.Colored {
		return c.color()
	}
	fg, bg := CellColors(first)
	if ink := apart(fg, bg); ink != fg {
		return ownColor | rgb(ink)
	}
	return 0
}

// over is a cursor of ink as s over a cell of fg on bg: its color, and the letter's there
func (s CursorShape) over(ink uint32, fg, bg color.RGB) (color.RGB, color.RGB) {
	own, letter := fg, fg
	if ink != 0 {
		own = unpack(ink)
	}
	if s.steady() == CursorBlock {
		if letter = bg; ink != 0 {
			letter = apart(bg, own)
		}
	}
	return own, letter
}

// nearMost is the color.RedmeanDistance under which two colors are too near to tell: that
// of black and #404040 is the last such of grays
const nearMost = 9 << 12

// apart is c, or where that is too near ground to tell white, and black on a light ground
func apart(c, ground color.RGB) color.RGB {
	switch {
	case color.RedmeanDistance(c, ground) >= nearMost:
		return c
	case color.Luma(ground) < 128:
		return color.RGB{R: 0xff, G: 0xff, B: 0xff}
	}
	return color.RGB{}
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
	clusters  map[rune]string // as the host was handed them
	pumping   bool
	finalized bool
	cursor    Cursor      // as the program has it
	changed   time.Time   // when it last did, its color aside, which a blink counts from
	blinker   *time.Timer // wakes for a blink's next half
}

// NewWithHost creates a Terminal over h, open already: Init opens nothing, and a paste is
// one EventPaste whatever the paste mode. What else h may have is found on it: Close, for
// Fini, SetTitle(string), Copy(Selection, string) bool, Bell(), FlushExtras as a Terminal's,
// and, told what changes, SetCluster(rune, string), "" for none, and SetCursor(Cursor), in a
// steady shape, one that blinks shown and hidden in turn from a goroutine of the Terminal's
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
	if t.blinker != nil {
		t.blinker.Stop()
	}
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

// FlushExtras hands a host that draws an underline in a color the plane too, any other the
// cells alone. The links in it are the program's to show, as their numbers.
func (t *hostTerm) FlushExtras(cells []Cell, extras [][]Extra, width, height int) {
	if h, ok := t.Host.(interface {
		FlushExtras(cells []Cell, extras [][]Extra, width, height int)
	}); ok && len(extras) > 0 {
		h.FlushExtras(cells, extras, width, height)
		return
	}
	t.Flush(cells, width, height)
}

// SetCluster hands a host that draws clusters the runes n names, where they change
func (t *hostTerm) SetCluster(n rune, runes string) (named bool) {
	if n < ClusterFirst || n-ClusterFirst >= ClusterMost {
		return false
	}
	runes = clusterText(runes)
	asked(t, func(h interface{ SetCluster(n rune, runes string) }) {
		if named = runes != ""; t.clusters[n] == runes {
			return
		}
		if t.clusters == nil {
			t.clusters = map[rune]string{}
		}
		t.clusters[n] = runes
		h.SetCluster(n, runes)
	})
	return named
}

// SetLink names none: a host shows no link
func (t *hostTerm) SetLink(uint32, string) bool { return false }

// Clear is a frame of blank cells: a host takes frames and nothing else
func (t *hostTerm) Clear(bg color.RGB) {
	cols, rows := t.Size()
	t.Flush(slices.Repeat([]Cell{{Rune: ' ', Bg: bg}}, max(cols*rows, 0)), cols, rows)
}

func (t *hostTerm) SetCursorVisible(visible bool) {
	t.setCursor(func(c *Cursor) { c.Visible = visible })
}

// MoveCursor places the cursor within the host's grid
func (t *hostTerm) MoveCursor(x, y int) {
	cols, rows := t.Size()
	t.setCursor(func(c *Cursor) { c.X, c.Y = max(min(x, cols-1), 0), max(min(y, rows-1), 0) })
}

func (t *hostTerm) SetCursorShape(shape CursorShape) {
	t.setCursor(func(c *Cursor) { c.Shape = shape.known() })
}

func (t *hostTerm) SetCursorColor(rgb color.RGB, on bool) {
	t.setCursor(func(c *Cursor) { c.colored(rgb, on) })
}

// colored gives the cursor a color, or with on false none
func (c *Cursor) colored(rgb color.RGB, on bool) {
	if c.Color, c.Colored = rgb, on; !on {
		c.Color = color.RGB{}
	}
}

// A cursor that blinks is shown and hidden in turn, blinkTime each from its last
// change but of color on, and rests shown once blinkMost have passed, some 15
// seconds, so a screen left alone takes no wakeups
const (
	blinkTime = 530 * time.Millisecond
	blinkMost = 28
)

// setCursor changes the program's cursor and shows the host what changed
func (t *hostTerm) setCursor(set func(c *Cursor)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	was := t.cursor
	if set(&t.cursor); t.cursor == was {
		return
	}
	if !t.cursor.recolored(was) {
		t.changed = time.Now()
	}
	t.showCursor()
}

// showCursor hands a host that draws one the cursor, hidden in every other half of
// a blink, and wakes for the half after this one; until Fini, mu held
func (t *hostTerm) showCursor() {
	h, ok := t.Host.(interface{ SetCursor(Cursor) })
	if !ok || t.finalized {
		return
	}
	c := t.cursor
	c.Shape = c.Shape.steady()
	half := time.Since(t.changed) / blinkTime
	switch blinking := c.Visible && t.cursor.Shape.blinks() && half < blinkMost; {
	case !blinking:
		if t.blinker != nil {
			t.blinker.Stop()
		}
	case t.blinker == nil:
		t.blinker = time.AfterFunc(blinkTime, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.showCursor()
		})
	default:
		c.Visible = half%2 == 0
		t.blinker.Reset(time.Until(t.changed.Add((half + 1) * blinkTime)))
	}
	h.SetCursor(c)
}

// SetTitle names a host that has a title
func (t *hostTerm) SetTitle(title string) {
	asked(t, func(h interface{ SetTitle(string) }) { h.SetTitle(titleText(title)) })
}

// Copy hands text to a host that has a clipboard, whose word it is whether it went
func (t *hostTerm) Copy(sel Selection, text string) (went bool) {
	asked(t, func(h interface{ Copy(Selection, string) bool }) { went = h.Copy(sel, text) })
	return went
}

// Bell rings a host that has a bell
func (t *hostTerm) Bell() { asked(t, func(h interface{ Bell() }) { h.Bell() }) }

// asked has do ask the host, where it has T's method and until Fini
func asked[T any](t *hostTerm, do func(T)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if h, ok := t.Host.(T); ok && !t.finalized {
		do(h)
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
