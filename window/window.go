//go:build linux || freebsd || windows

// Package window is a desktop window as a terminal.Host, drawn as glyph.Raster draws.
// Under Linux and FreeBSD libwayland or Xlib opens it and a GPU draws the cells through EGL
// and GLES 2 or desktop OpenGL, or where GL draws on the CPU or not at all the raster does, in
// memory a compositor shares or for the X server to copy; on Windows GDI copies it. None needs
// cgo. Ctrl with =, - or the wheel zooms in Config.Zoom; Ctrl with 0 undoes it.
package window

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/glyph"
)

// Config is the window as it opens: its title, the font cells are drawn with, the
// grid it is sized for and the window's pixels to a dp, at least 1, which Windows and
// Wayland multiply by the display's scale
type Config struct {
	Title      string
	Font       *glyph.Font
	Cols, Rows int
	Scale      int
	// Cell is the zoom the window opens at, a cell's height in dp of Scale pixels,
	// 0 for the font's own; Zoom is the range its player's zoom keeps to, the zero Zoom
	// none, which leaves the zoom's chords to the program, for keys of its own that may
	// call SetCell
	Cell float64
	Zoom glyph.Zoom
	// OddLines has a cell be as many pixels tall as is asked, one of an odd height as wide as
	// one a pixel less, 8 by 17, or under 12 a pixel more, 5 by 9: a program that takes a cell
	// for half as wide as it is tall leaves it false, and has the even height next to that
	OddLines bool
	// Maximized or Fullscreen is the state the window opens in, asked of X11's window
	// manager or the Wayland compositor; the grid follows the size that gives, as it follows
	// any resize. Windows has no manager to toggle full screen: F11 and Alt+Enter do there.
	Maximized, Fullscreen bool
	// NoPasteChords leaves the program Ctrl-Shift-V and Shift-Insert, for keys of its
	// own that may call Paste, and NoFullscreenChords Windows' F11 and Alt+Enter, for
	// ones that may call SetFullscreen
	NoPasteChords, NoFullscreenChords bool
	// Class is the name the program's windows are known by, both parts of X11's WM_CLASS and
	// Wayland's app id, which a manager's rules, a dock and a desktop entry match: "" for the
	// program's file name. Windows has none.
	Class string
	// Backdrop is the color of the window where it has no cell: the pixels past its whole
	// cells, and all of them from its opening to its first frame; black where none is named,
	// and until SetBackdrop names another
	Backdrop color.RGB
	// NoRefreshWait has GL, and a Wayland window, show a frame with no wait for the screen's
	// refresh, up to a whole one: those of a program that flushes without end come 4 ms apart.
	// On X11 with no compositor one may be shown torn, and a driver may wait all the same.
	// Windows' copy and an X server's wait for no refresh, whatever is asked here.
	NoRefreshWait bool
}

// Window is a terminal.Host over a window of the platform's, its calls any goroutine's: one
// locked OS thread owns the window and what draws in it. Its close button posts
// terminal.EventClosed, as its X server going does, and Close, which the Fini of
// NewWithHost's Terminal calls, closes it. Ctrl-Shift-V and Shift-Insert post the clipboard's
// text as a paste, as Paste does, unless its Config leaves them to the program.
type Window struct {
	host    host
	font    *glyph.Font
	least   float64 // the height of the smallest cell it has, in pixels
	own     float64 // and of its own, in dp
	density float64 // the window's pixels to a dp
	keeps   glyph.Zoom
	odd     bool                             // Config.OddLines
	leaves  struct{ paste, fullscreen bool } // the chords left to the program
	events  chan terminal.Event
	ready   chan struct{} // a frame is waiting to be drawn
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once

	grid    atomic.Uint64 // cols<<32 | rows
	dp      atomic.Uint64 // the zoom, a cell's height in dp as float64 bits, 0 for the font's own
	filled  atomic.Bool   // the window is in full screen, as its thread was last told
	grown   atomic.Bool   // and maximized, which in full screen is what it goes back to
	pointer atomic.Uint32 // pointerOff, pointerButtons or pointerMotion
	asks    chan keyAsk   // the latest SetKeyReport the window has not taken
	iconify chan struct{} // a Suspend the window's thread has not done
	told    chan struct{} // a copy, a paste, a title or a bell is left for the window's thread
	keys    terminal.HostKeys

	mu             sync.Mutex
	frame          []terminal.Cell
	extras         [][]terminal.Extra // the plane beside it
	frameW, frameH int
	posted         time.Time // when the waiting frame was posted, zero once it is taken
	sync           bool      // the next is drawn whole,
	askAgain       bool      // and faces are asked for what none had
	cursor         terminal.Cursor
	named          map[rune]string // the clusters what draws the frames was not told
	edge           color.RGB       // the backdrop, and whether no frame has taken it yet
	edging         bool
	// What the window's thread is told and has not done, the newest of its kind: a
	// copy to and a paste from each Selection, a title, a bell, a cell's size, and
	// full screen or back
	copies [2]*string
	pastes [2]bool
	wanted []*ask // the selections asked for by AskSelection and not answered
	ended  bool   // the thread is done: none is asked for any more
	title  *string
	bell   bool
	sized  bool
	fill   *bool

	// Owned by the window's thread
	native
	back       color.RGB // the backdrop frames are drawn on, and whether none has been yet
	edged      bool
	sizes      *glyph.Textures
	tex        *glyph.Texture // of the zoom's cell, and what draws with it
	raster     *glyph.Raster
	cells      []terminal.Cell
	plane      [][]terminal.Extra
	winW, winH int
	cw, ch     int  // a cell's window pixels, at the density and the zoom
	cut        bool // the raster was handed the frame less its cells outside the window
	lastCell   [2]int
	away       bool // the pointer left the window: its next move is reported in whatever cell
}

// host is the window on its window system, called on the window's thread alone but for takes:
// a Window itself is Windows' and X11's
type host interface {
	run(cfg Config, opened chan<- error) // opens it, reports so, and is its thread until Close
	present()                            // shows the newest frame posted, by what it changed
	draw()                               // shows the frame last shown, in the window as it now is
	recell()                             // takes the cell a zoom or the scale left
	setTitle(title string)
	askFullscreen(on bool)
	ring()
	takes(sel Selection, n int) bool // whether a text of n bytes is copied to sel
	offer(sel Selection, text string)
	request(sel Selection) // posts sel's text as a paste
	begin(a *ask)          // asks sel's owner for its text, which hand answers the ask with
	forget(a *ask)         // lets go of an ask as it ends
}

type keyAsk struct {
	report terminal.KeyReport
	allow  terminal.KeySource
}

const (
	pointerOff = iota
	pointerButtons
	pointerMotion
)

// eventQueue matches the terminal's
const eventQueue = 256

// zoomStep is the factor one press or wheel step zooms the cell by, as on a page
const zoomStep = 1.1

// Open opens the window and starts its thread; it returns once the window is placed on
// screen, so Size is the grid it then holds. Under Linux and FreeBSD that is a Wayland
// window where a compositor is there with all it needs, and else X11's, or what a user has
// TERMINAL_WINDOW name, "wayland" or "x11".
func Open(cfg Config) (*Window, error) {
	if cfg.Font == nil || cfg.Cols < 1 || cfg.Rows < 1 {
		return nil, errors.New("window: a font and a grid of at least one cell are required")
	}
	tries, err := hosts()
	for _, try := range tries {
		w, lacks := try.open(cfg)
		if lacks == nil {
			return w, nil
		}
		if err == nil {
			err = lacks
		} else {
			err = fmt.Errorf("%w; %w", err, lacks)
		}
	}
	return nil, err
}

// hostKind is a window system a window may open on: its libraries, and the host there
type hostKind struct {
	load func() error
	host func(w *Window) host
}

func (k hostKind) open(cfg Config) (*Window, error) {
	if err := k.load(); err != nil {
		return nil, err
	}
	w := newWindow(cfg)
	w.host = k.host(w)
	opened := make(chan error, 1)
	go w.host.run(cfg, opened)
	if err := <-opened; err != nil {
		return nil, err
	}
	return w, nil
}

// newWindow is the window's state before its thread opens it
func newWindow(cfg Config) *Window {
	least, own := cfg.Font.Sizes()
	if !cfg.OddLines {
		least = cfg.Font.Cell(1, 0).Height
	}
	w := &Window{
		font:    cfg.Font,
		sizes:   glyph.NewTextures(cfg.Font),
		least:   float64(least),
		own:     float64(own),
		density: float64(max(cfg.Scale, 1)),
		keeps:   cfg.Zoom,
		odd:     cfg.OddLines,
		edge:    cfg.Backdrop,
		back:    cfg.Backdrop,
		events:  make(chan terminal.Event, eventQueue),
		ready:   make(chan struct{}, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		asks:    make(chan keyAsk, 1),
		iconify: make(chan struct{}, 1),
		told:    make(chan struct{}, 1),
	}
	w.host = w
	w.leaves.paste, w.leaves.fullscreen = cfg.NoPasteChords, cfg.NoFullscreenChords
	w.keys.Post = func(ev terminal.Event) { w.post(ev) }
	w.setCell(cfg.Cell)
	w.setGrid(cfg.Cols, cfg.Rows)
	return w
}

// Close stops the thread and releases the window and what draws in it
func (w *Window) Close() {
	w.once.Do(func() { close(w.stop) })
	<-w.done
}

func (w *Window) Events() <-chan terminal.Event { return w.events }

// Size is the grid of whole cells the window holds
func (w *Window) Size() (cols, rows int) {
	g := w.grid.Load()
	return int(g >> 32), int(uint32(g))
}

// ColorMode is truecolor: the raster resolves every cell to RGB
func (w *Window) ColorMode() terminal.ColorMode { return terminal.ColorModeTrueColor }

// Flush is FlushExtras with no plane
func (w *Window) Flush(cells []terminal.Cell, width, height int) {
	w.FlushExtras(cells, nil, width, height)
}

// FlushExtras posts a frame; the window draws the newest one it holds when it is free, an
// underline in its color of the plane beside the cells. A link in it is the program's.
func (w *Window) FlushExtras(cells []terminal.Cell, extras [][]terminal.Extra, width, height int) {
	if width < 0 || height < 0 || len(cells) < width*height {
		return
	}
	w.mu.Lock()
	w.frame = append(w.frame[:0], cells[:width*height]...)
	w.extras = part(w.extras, extras, 0, 0, width, height)
	w.frameW, w.frameH = width, height
	if w.posted.IsZero() {
		w.posted = time.Now()
	}
	w.mu.Unlock()
	select {
	case w.ready <- struct{}{}:
	default:
	}
}

// part is the width by height cells of a plane from x, y on, copied into dst's storage
func part(dst, plane [][]terminal.Extra, x, y, width, height int) [][]terminal.Extra {
	plane = plane[min(y, len(plane)):min(y+height, len(plane))]
	dst = slices.Grow(dst[:0], len(plane))[:len(plane)]
	for i, row := range plane {
		dst[i] = append(dst[i][:0], row[min(x, len(row)):min(x+width, len(row))]...)
	}
	return dst
}

// SetCluster has n draw the cluster runes from the next frame on, "" for none: whole where
// a face of Config.Font's Fallback has it, else its first rune
func (w *Window) SetCluster(n rune, runes string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.named == nil {
		w.named = map[rune]string{}
	}
	w.named[n] = runes
}

// tellNames tells what draws the frames the clusters named since it was told; mu held
func (w *Window) tellNames(drawer interface{ SetCluster(rune, string) }) {
	for n, runes := range w.named {
		drawer.SetCluster(n, runes)
	}
	clear(w.named)
}

// SetCursor draws c in each frame from the next, the newest again for it
func (w *Window) SetCursor(c terminal.Cursor) {
	w.mu.Lock()
	moved := c != w.cursor
	w.cursor = c
	w.mu.Unlock()
	if moved {
		select {
		case w.ready <- struct{}{}:
		default:
		}
	}
}

// edgeWait is how long a backdrop waits for the frame it was set ahead of, a refresh at 60 Hz
const edgeWait = 16 * time.Millisecond

// SetBackdrop has the window in c where it has no cell, as Config.Backdrop had it. The next
// frame flushed takes it, so cells and edge change at once; with none in 16 ms the edge is
// drawn by itself, and nothing is where the window shows none or is in c already.
func (w *Window) SetBackdrop(c color.RGB) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.edge == c {
		return
	}
	if w.edge = c; w.edging {
		return
	}
	w.edging = true
	time.AfterFunc(edgeWait, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.edging {
			select {
			case w.ready <- struct{}{}:
			default:
			}
		}
	})
}

// takeSync reports whether the frame being taken is drawn whole, its faces asked again where they are
// to be; mu held
func (w *Window) takeSync() (sync bool) {
	if sync, w.sync = w.sync, false; sync && w.askAgain {
		w.askAgain = false
		glyph.AskAgain(w.sizes)
	}
	return sync
}

// takeEdge has the frame being taken drawn on the backdrop set by now; mu held
func (w *Window) takeEdge() {
	if w.edging = false; w.edge != w.back {
		w.back, w.edged = w.edge, true
	}
}

// Sync draws the next frame whole
func (w *Window) Sync() {
	w.mu.Lock()
	w.sync = true
	w.mu.Unlock()
}

// AskAgain has the faces of Config.Font's Fallback asked again for what none of them had, and the
// newest frame drawn with that: for a face that has more than it had. Any goroutine may call it, and
// calls with no frame between them are one.
func (w *Window) AskAgain() {
	w.mu.Lock()
	w.sync, w.askAgain = true, true
	w.mu.Unlock()
	select {
	case w.ready <- struct{}{}:
	default:
	}
}

// Blocked is how long the window has held a frame it has not drawn
func (w *Window) Blocked() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.posted.IsZero() {
		return 0
	}
	return time.Since(w.posted)
}

// SetPointerMode selects the pointer events posted: none, buttons and drags, or
// every motion as well, and with it EventMouseLeave
func (w *Window) SetPointerMode(enabled, motion bool) {
	mode := uint32(pointerOff)
	if enabled {
		mode = pointerButtons
		if motion {
			mode = pointerMotion
		}
	}
	w.pointer.Store(mode)
}

// SetKeyReport asks for each key's release and for keys in full, which the window
// answers with an EventKeyReport: presses alone on an X server that repeats a held
// key as releases and presses, since those can't be told from the player's own
func (w *Window) SetKeyReport(report terminal.KeyReport, allow terminal.KeySource) error {
	for a := (keyAsk{report, allow}); ; {
		select {
		case w.asks <- a:
			return nil
		default:
		}
		select { // an ask the window has not taken gives way to this one
		case <-w.asks:
		default:
		}
	}
}

func (w *Window) setGrid(cols, rows int) { w.grid.Store(uint64(cols)<<32 | uint64(uint32(rows))) }

// Cell is the zoom the player or SetCell left the window at, a cell's height in dp,
// 0 for the font's own, which a program keeps for the next run
func (w *Window) Cell() float64 { return math.Float64frombits(w.dp.Load()) }

// Density is the window's pixels to a dp: Config.Scale, on Windows and Wayland times its
// display's scale, which changes as the window moves to another. A cell n pixels high is one of
// n/Density() dp, so a zoom of the program's own steps by the display's pixels.
func (w *Window) Density() float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.density
}

// cellMost is how many times its font's own SetCell takes a cell to
const cellMost = 4

// SetCell zooms the window to a cell dp high, 0 for the font's own, kept from its
// smallest to four times its own whatever Config.Zoom is, in whole pixels, twice as high
// as wide but for Config.OddLines. It returns at once, and Cell reads
// what holds. The grid follows, posted as a resize as a zoom's is: one column and row
// at least, the cell cut at the edges of a window smaller than it.
func (w *Window) SetCell(dp float64) {
	w.tell(func() {
		if dp != 0 {
			dp = min(max(dp, w.least/w.density), cellMost*w.own)
		}
		if math.IsNaN(dp) {
			dp = 0
		}
		w.dp.Store(math.Float64bits(dp))
		w.sized = true
	})
}

// setCell sizes a cell by the density and the zoom dp, 0 for the font's own, and takes the
// glyphs drawn at that size before, and a raster for them; false where it is the cell it was
func (w *Window) setCell(dp float64) bool {
	w.dp.Store(math.Float64bits(dp))
	dp = cmp.Or(dp, w.own)
	a := w.font.Cell(w.density, dp)
	if w.odd {
		a = w.font.Strike(int(math.Round(w.density * dp)))
	}
	if a.Width == w.cw && a.Height == w.ch {
		return false
	}
	w.cw, w.ch, w.tex = a.Width, a.Height, w.sizes.At(a)
	w.raster = w.tex.Raster()
	return true
}

// cell is a cell's size in window pixels
func (w *Window) cell() (int, int) { return w.cw, w.ch }

// rasterize takes the newest frame posted and draws its changed cells in the raster,
// and the cursor over them
func (w *Window) rasterize() {
	width, height, cursor, sync := w.take(w.raster)
	if sync {
		w.raster.Sync()
	}
	w.raster.SetCursor(cursor)
	w.raster.FlushExtras(w.cells, w.plane, width, height)
}

// take takes the newest frame posted into cells and plane, for what draws it, which is told the
// clusters named. The cells a frame has outside the window, as many as a cell grown many times
// leaves the last one, are left out, the rest lying as before.
func (w *Window) take(drawer interface{ SetCluster(rune, string) }) (width, height int, cursor terminal.Cursor, sync bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	width, height, sync, cursor = w.frameW, w.frameH, w.takeSync(), w.cursor
	x, y := outside(width, w.cw, w.winW), outside(height, w.ch, w.winH)
	for row := y; x > 0 && row < height-y; row++ {
		if line := w.frame[row*width:][:width]; line[x].Attrs&terminal.AttrSpacer != 0 || line[width-x-1].Attrs&terminal.AttrWide != 0 {
			x-- // half a pair is in the window, which the other half has the raster draw
			break
		}
	}
	if w.cut = x+y > 0; !w.cut {
		w.cells = append(w.cells[:0], w.frame...)
	} else {
		w.cells = w.cells[:0]
		for row := y; row < height-y; row++ {
			w.cells = append(w.cells, w.frame[row*width+x:(row+1)*width-x]...)
		}
		width, height, cursor.X, cursor.Y = width-2*x, height-2*y, cursor.X-x, cursor.Y-y
	}
	w.plane = part(w.plane, w.extras, x, y, width, height)
	w.tellNames(drawer)
	w.takeEdge()
	w.posted = time.Time{}
	return width, height, cursor, sync
}

// outside is how many of n cells, size pixels each and centered in room pixels, lie
// wholly past it at either end, none in a window not open yet, of no pixels
func outside(n, size, room int) int {
	if room == 0 {
		return 0
	}
	return max((n*size-room)/2/size, 0)
}

// zooms reports whether the window has a range to zoom in, whose chords it keeps
func (w *Window) zooms() bool { return w.keeps.Step > 0 }

// zoom takes a zoom step
func (w *Window) zoom(by float64) bool { return !w.rescale(by) || w.refit() }

// refit has the window follow the cell setCell left: the grid its pixels hold is
// posted as a resize, as a resized window's is
func (w *Window) refit() bool {
	w.host.recell()
	w.host.present() // the newest frame again, drawn at the size
	return !w.regrid() || w.postGrid()
}

// rescale sets the cell a zoom step leaves, by scaling it within the range the
// window keeps to and 0 putting back the font's own; false where it stays as it is
func (w *Window) rescale(by float64) bool {
	kept, dp := w.Cell(), 0.0
	if was := cmp.Or(kept, w.own); by != 0 {
		if dp = w.keeps.Scale(w.font, w.density, was, by); dp == was {
			return false
		}
	}
	if dp == kept {
		return false
	}
	w.setCell(dp)
	return true
}

// fit records the window's pixel size and reports whether its grid changed
func (w *Window) fit(width, height int) bool {
	if width == w.winW && height == w.winH {
		return false
	}
	w.winW, w.winH = width, height
	if w.cut { // cells left out may be in the window now
		w.host.present()
	} else {
		w.host.draw()
	}
	return w.regrid()
}

// regrid sizes the grid to the whole cells the window's pixels hold and reports
// whether it changed
func (w *Window) regrid() bool {
	cols, rows := max(w.winW/w.cw, 1), max(w.winH/w.ch, 1)
	if c, r := w.Size(); c == cols && r == rows {
		return false
	}
	w.setGrid(cols, rows)
	return true
}

func (w *Window) postGrid() bool {
	cols, rows := w.Size()
	return w.post(terminal.Event{Type: terminal.EventResize, Width: cols, Height: rows})
}

// resize follows the window's pixel size and posts the grid when it changed
func (w *Window) resize(width, height int) bool { return !w.fit(width, height) || w.postGrid() }

// pointerEvent is the terminal event for the pointer at a window pixel, as SGR mouse
// reporting gives it: button pressed or released, or for a move the button held,
// none for a bare one. A move is reported once per cell, as a drag with a button
// and without one only where every motion is asked for.
func (w *Window) pointerEvent(px, py int, button terminal.MouseButton, action terminal.MouseAction, mods terminal.Modifier) (terminal.Event, bool) {
	mode := w.pointer.Load()
	if mode == pointerOff {
		return terminal.Event{}, false
	}
	m := terminal.Event{Type: terminal.EventMouse, Modifiers: mods, MouseBtn: button, MouseAction: action}
	m.MouseX, m.MouseY = w.cellAt(px, py)
	moved := w.away || [2]int{m.MouseX, m.MouseY} != w.lastCell
	w.lastCell, w.away = [2]int{m.MouseX, m.MouseY}, false
	if action != terminal.MouseActionMove {
		return m, true
	}
	if button != terminal.MouseBtnNone {
		m.MouseAction = terminal.MouseActionDrag
	}
	return m, moved && (button != terminal.MouseBtnNone || mode == pointerMotion)
}

// left tells a program that asks for every motion, once, that the pointer left the window
// with no button held: a drag is followed past the edge, and leaves as its button comes up
func (w *Window) left() bool {
	if w.away {
		return true
	}
	w.away = true
	return w.pointer.Load() != pointerMotion || w.post(terminal.Event{Type: terminal.EventMouseLeave})
}

// cellAt is the cell under a window pixel, the frame being drawn centered; a pixel
// in the margin takes the nearest edge cell
func (w *Window) cellAt(px, py int) (int, int) {
	cols, rows := w.Size()
	if fw, fh := w.raster.Bounds(); fw > 0 {
		cols, rows = fw/w.cw, fh/w.ch
	}
	cw, ch := w.cell()
	x, y := (px-(w.winW-cols*cw)/2)/cw, (py-(w.winH-rows*ch)/2)/ch
	return min(max(x, 0), cols-1), min(max(y, 0), rows-1)
}

// Suspend minimizes the window, as a terminal's process stops at Ctrl+Z; it returns at
// once, the window's thread doing it. A Wayland compositor that minimizes none, as Hyprland
// and sway, leaves it where it is.
func (w *Window) Suspend() error {
	select {
	case w.iconify <- struct{}{}:
	default:
	}
	return nil
}

// Selection is terminal's, whose Copy reaches the window's. Windows has no
// primary, and takes no copy to it.
type Selection = terminal.Selection

const (
	Clipboard = terminal.SelectionClipboard
	Primary   = terminal.SelectionPrimary
)

// Copy hands text to sel, where any program's paste finds it until another copy
// takes its place, and reports whether it went: none does to a selection the system
// has not, nor on X11 past what one request of the server's carries, 16 MB on most.
// It returns at once, the window's thread doing it; on Wayland, where a window without the
// keyboard's focus may set no selection, one that has none copies as that comes back.
func (w *Window) Copy(sel Selection, text string) bool {
	if !w.host.takes(sel, len(text)) {
		return false
	}
	w.tell(func() { w.copies[sel] = &text })
	return true
}

// Paste posts sel's text as one terminal.EventPaste, as the paste chord posts the
// clipboard's, and nothing where it holds none, nor on Wayland without the keyboard's focus
func (w *Window) Paste(sel Selection) {
	if sel <= Primary {
		w.tell(func() { w.pastes[sel] = true })
	}
}

// ask is a selection's text asked for and not handed over yet
type ask struct {
	sel   Selection
	most  int
	text  chan string
	begun bool        // its owner was asked, by the window's thread alone,
	told  bool        // and its asker answered
	late  atomic.Bool // the owner has said nothing in askWait
	wait  *time.Timer // which that ends, nil for none
	asking
}

// asksMost bounds the asks out, each a window of its own on X11, and askWait how long an
// owner may say nothing: from the ask on, or from the last piece of a long text
const (
	asksMost = 16
	askWait  = time.Second
)

// AskSelection asks for sel's text for a program, apart from any paste of the user's: the
// channel brings it once, "" where sel holds none, at once where nothing does. It is closed
// with none where the text is longer than most bytes, its owner is silent for a second, sel
// is no selection of the system's, 16 asks are out already or the window closes, and on
// Wayland at once where the window has not the keyboard's focus, without which it is told none.
func (w *Window) AskSelection(sel Selection, most int) <-chan string {
	a := &ask{sel: sel, most: max(most, 0), text: make(chan string, 1)}
	taken := false
	w.tell(func() {
		if taken = !w.ended && len(w.wanted) < asksMost && w.host.takes(sel, 0); taken {
			w.wanted = append(w.wanted, a)
		}
	})
	if !taken {
		close(a.text)
	}
	return a.text
}

// tellAsker answers an ask, once: with a selection's text, or refused
func (a *ask) tellAsker(text string, ok bool) {
	if a.told {
		return
	}
	a.told = true
	if ok {
		a.text <- text
	}
	close(a.text)
}

// hand answers an ask where nothing has, and ends it
func (w *Window) hand(a *ask, text string, ok bool) {
	w.mu.Lock()
	w.wanted = slices.DeleteFunc(w.wanted, func(b *ask) bool { return b == a })
	w.mu.Unlock()
	if a.wait != nil {
		a.wait.Stop()
	}
	w.host.forget(a)
	a.tellAsker(text, ok)
}

// refuseAll refuses the asks out as the window's thread ends, and any from then on
func (w *Window) refuseAll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, a := range w.wanted {
		if a.wait != nil {
			a.wait.Stop()
		}
		a.tellAsker("", false)
	}
	w.wanted, w.ended = nil, true
}

// SetTitle names the window from here on, as Config.Title named it
func (w *Window) SetTitle(title string) { w.tell(func() { w.title = &title }) }

// Bell sounds the X server's bell, the Wayland compositor's where it has one, or Windows' own
func (w *Window) Bell() { w.tell(func() { w.bell = true }) }

// SetFullscreen takes the window to full screen, or back to the size and place it had,
// whatever Config.NoFullscreenChords is, and returns at once; the grid follows, posted
// as a resize. The window manager or the compositor is asked, as Config.Fullscreen has it
// asked: with none, or one that has no full screen, nothing comes of it.
func (w *Window) SetFullscreen(on bool) { w.tell(func() { w.fill = &on }) }

// Fullscreen is whether the window is in full screen, as last reported: by its window
// manager, whose own shortcuts count too, and never where that has no full screen
func (w *Window) Fullscreen() bool { return w.filled.Load() }

// Maximized is whether the window is maximized, as last reported: by its window manager, whose own
// shortcuts count too, and never where that maximizes none
func (w *Window) Maximized() bool { return w.grown.Load() }

// tell leaves the window's thread what set notes, and wakes it
func (w *Window) tell(set func()) {
	w.mu.Lock()
	set()
	w.mu.Unlock()
	select {
	case w.told <- struct{}{}:
	default:
	}
}

// heed does what tell left, on the window's thread
func (w *Window) heed() {
	w.mu.Lock()
	copies, pastes, title, bell, sized, fill := w.copies, w.pastes, w.title, w.bell, w.sized, w.fill
	wanted := slices.Clone(w.wanted)
	w.copies, w.pastes, w.title, w.bell, w.sized, w.fill = [2]*string{}, [2]bool{}, nil, false, false, nil
	w.mu.Unlock()
	if bell {
		w.host.ring()
	}
	if title != nil {
		w.host.setTitle(*title)
	}
	for sel := Clipboard; sel <= Primary; sel++ {
		if copies[sel] != nil {
			w.host.offer(sel, *copies[sel])
		}
		if pastes[sel] {
			w.host.request(sel)
		}
	}
	for _, a := range wanted {
		if !a.begun {
			a.begun = true
			w.host.begin(a)
		} else if a.late.Load() {
			w.hand(a, "", false)
		}
	}
	if sized && w.setCell(w.Cell()) {
		w.refit()
	}
	if fill != nil {
		w.host.askFullscreen(*fill)
	}
}

// modified reports a modifier pressed or let go while a button is held as the
// pointer's drag where it is, as a terminal does, so what a drop does with a
// modifier follows the key before the pointer moves
func (w *Window) modified(held terminal.MouseButton, mods terminal.Modifier) {
	if held != terminal.MouseBtnNone && w.pointer.Load() != pointerOff {
		w.post(terminal.Event{Type: terminal.EventMouse, MouseX: w.lastCell[0], MouseY: w.lastCell[1],
			MouseBtn: held, MouseAction: terminal.MouseActionDrag, Modifiers: mods})
	}
}

func (w *Window) post(ev terminal.Event) bool {
	select {
	case w.events <- ev:
		return true
	case <-w.stop:
		return false
	}
}
