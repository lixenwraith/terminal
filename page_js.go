//go:build js && wasm

package terminal

import (
	"encoding/binary"
	"errors"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"
)

// pageQueue matches the tty reader's; a post never waits, since the poster is the
// worker's event loop, which a blocked callback would hold
const pageQueue = 256

// fitWait bounds OpenPage's wait for the page to fit its grid to the zoom: a round
// trip to the page's thread, so only a page that never answers runs out of it
const fitWait = time.Second

// jsPage is the bridge, the one global the page's worker defines before the program
// runs: grid, cell, kept, features and hidden as the page has them, frame and post, which
// hand the page a frame with its glyphs and a message, and event, which Go sets to take the
// page's
const jsPage = "terminalPage"

// PageConfig is what a program tells the page it opens on
type PageConfig struct {
	// BarRows is the rows at the grid's foot a finger still presses with the
	// pointer off, and whose three taps raise or drop the keyboard; 0 for none
	BarRows int
	// Cell is a cell's height in CSS pixels the page opens at, 0 for its own (16
	// unless its script names another); CellLeast, CellMost and CellStep the range
	// and step a zoom keeps to, each 0 for the page's own: 4 to 40 in steps of 0.5
	Cell, CellLeast, CellMost, CellStep float64
	// Font is a web font (woff2, ttf) the page draws glyphs with, nil for its own
	Font []byte
	// Face draws the glyphs it has in Font's place, at the pixels the page's cell takes on the
	// screen, as a window does: glyph.NewTextures' of a font. nil for none.
	Face PageFace
}

// PageFace draws the glyphs of a page, which calls it from one goroutine at a time
type PageFace interface {
	// Cover is how much of each pixel of a cell width by height r covers under attrs' bold and
	// italic: a byte a pixel, 255 for all of it, rows top first. It is nil for a rune the face
	// has not, which the page draws with its fonts.
	Cover(r rune, attrs Attr, width, height int) []byte
}

// Page is a Host over a web page: the program runs in a Worker, and the page draws
// the frames handed to it, one at a time and the newest once it has drawn the last,
// and reports its keys, its pointer and its size as the events a terminal would.
// Flush and Sync may be called from any goroutine; the page's messages arrive on
// the worker's event loop.
type Page struct {
	*Frames
	events  chan Event
	grid    atomic.Uint64 // cols<<32 | rows
	keys    HostKeys
	barRows int           // the bottom rows a finger still presses with the pointer off
	pointer atomic.Bool   // the program takes pointer events
	covered atomic.Int32  // the grid's rows at the foot a keyboard and the strip above it hide
	cell    atomic.Uint64 // the zoom, float64 bits
	finger  bool          // a finger's press was taken; the event loop's alone
	fitted  chan struct{} // closed once the page has fitted its grid to the zoom
	fitOnce sync.Once

	mu       sync.Mutex
	inflight bool                      // a frame the page has not reported drawn
	own      map[string]func(js.Value) // what takes each of the program's own kinds
	face     PageFace
	cw, ch   int         // the page's cell in the screen's pixels, 0 from a page that names none
	handed   [4][]uint64 // by a glyph's bold and twice its italic, the runes the page was handed or the face has not, a bit each
}

// OpenPage presents on the page: the font and the zoom go over first, then frames
// as the page takes them. A zoom kept from an earlier visit shows another grid than
// the page measured, so OpenPage returns once the page has fitted it and the
// program starts at the grid on screen. A page lives as long as its worker: nothing
// closes it. The error is a program with no page, as under Node.
func OpenPage(c PageConfig) (*Page, error) {
	if bridge("frame").Type() != js.TypeFunction || bridge("post").Type() != js.TypeFunction {
		return nil, errors.New("terminal: no page: the worker defines no " + jsPage + " with frame and post")
	}
	p := &Page{Frames: NewFrames(nil), events: make(chan Event, pageQueue), barRows: c.BarRows,
		fitted: make(chan struct{}), own: map[string]func(js.Value){}, face: c.Face}
	if cell := bridge("cell"); cell.Type() == js.TypeObject {
		p.cw, p.ch = cell.Get("width").Int(), cell.Get("height").Int()
	}
	p.cell.Store(math.Float64bits(c.Cell))
	p.keys.Post = p.post
	p.setGrid(noPage{}.Size())
	js.Global().Get(jsPage).Set("event", js.FuncOf(p.handle))
	if len(c.Font) > 0 {
		PagePost("font", map[string]any{"data": PageBytes(c.Font)})
	}
	PagePost("zoom", map[string]any{"cell": c.Cell, "least": c.CellLeast, "most": c.CellMost,
		"step": c.CellStep, "bar": c.BarRows})
	select {
	case <-p.fitted:
	case <-time.After(fitWait): // a page that never answers starts at its own grid
	}
	return p, nil
}

func (p *Page) Events() <-chan Event { return p.events }

// Size is the grid of whole cells the page holds
func (p *Page) Size() (cols, rows int) {
	g := p.grid.Load()
	return int(g >> 32), int(uint32(g))
}

func (p *Page) setGrid(cols, rows int) {
	p.grid.Store(uint64(max(cols, 1))<<32 | uint64(uint32(max(rows, 1))))
}

// Flush is FlushExtras with no plane
func (p *Page) Flush(cells []Cell, width, height int) { p.FlushExtras(cells, nil, width, height) }

// FlushExtras keeps the frame as the newest and hands it to the page if none is on its way
func (p *Page) FlushExtras(cells []Cell, extras [][]Extra, width, height int) {
	p.Frames.FlushExtras(cells, extras, width, height)
	p.present()
}

// SetCluster hands the page the text n names, ahead of the frames that hold it
func (p *Page) SetCluster(n rune, runes string) {
	PagePost("cluster", map[string]any{"n": int(n), "text": runes})
	p.Frames.SetCluster(n, runes)
}

// SetCursor draws c in the frames the page is handed, the newest again for it
func (p *Page) SetCursor(c Cursor) {
	p.Frames.SetCursor(c)
	p.present()
}

// SetTitle names the page's document
func (p *Page) SetTitle(title string) { PagePost("title", map[string]any{"text": title}) }

// Copy hands text to the browser's clipboard, which a browser allows a secure page
// soon after a key or a press; it has no primary selection, and takes no copy to it
func (p *Page) Copy(sel Selection, text string) bool {
	if sel != SelectionClipboard {
		return false
	}
	PagePost("copy", map[string]any{"text": text})
	return true
}

// Bell sounds a short tone, once the page has had a key or a press
func (p *Page) Bell() { PagePost("bell", nil) }

// SetKeyReport asks for each key's release, which the page's keyups give, and
// for keys in full, for which the page takes the chords it leaves the browser
// otherwise; a key the page has no keyup for, typed on a soft keyboard or the key
// strip, lets go as it presses
func (p *Page) SetKeyReport(report KeyReport, allow KeySource) error {
	p.keys.Ask(report, allow, true)
	PagePost("keys", map[string]any{"full": report&KeyReportFull != 0 && allow&KeySourceHost != 0})
	return nil
}

func (p *Page) SetPointerMode(enabled, motion bool) {
	p.pointer.Store(enabled)
	PagePost("pointer", map[string]any{"enabled": enabled, "motion": motion})
}

// Covered is the grid's rows at the foot a soft keyboard hides with the strip the
// page draws above it; 0 with no keyboard
func (p *Page) Covered() int { return int(p.covered.Load()) }

// Cell is the zoom the page was left at, a cell's height in CSS pixels, 0 for its own
func (p *Page) Cell() float64 { return math.Float64frombits(p.cell.Load()) }

// Handle has fn take the page's messages of kind, one of the program's own, as the
// page's script posted them. fn runs on the worker's event loop, which it must not
// hold; a message of a kind nothing handles is dropped.
func (p *Page) Handle(kind string, fn func(msg js.Value)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.own[kind] = fn
}

// admit is the pointer mode applied to what the page reports, as a phone's view
// applies it: with the pointer off, a finger still presses on the bar's rows, where
// a program keeps the way back to its pointer, and lifts from a press that was taken
func (p *Page) admit(ev Event) bool {
	switch {
	case ev.MouseAction == MouseActionPress && ev.MouseBtn == MouseBtnLeft:
		_, rows := p.Size()
		p.finger = p.pointer.Load() || ev.Touch && ev.MouseY >= rows-p.barRows
		return p.finger
	case ev.MouseAction == MouseActionRelease && ev.MouseBtn == MouseBtnLeft:
		taken := p.finger || p.pointer.Load()
		p.finger = false
		return taken
	}
	return p.pointer.Load()
}

// present hands the page the newest frame once the one it was handed is drawn
func (p *Page) present() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.inflight {
		return
	}
	frame := p.Take()
	if frame == nil {
		return
	}
	p.inflight = true
	if glyphs := p.glyphs(frame); glyphs != nil {
		js.Global().Get(jsPage).Call("frame", PageBytes(frame), PageBytes(glyphs))
		return
	}
	js.Global().Get(jsPage).Call("frame", PageBytes(frame))
}

// glyphs is what the page was not handed yet of the glyphs a frame names, as the face draws
// them: the cell's width and height as words, then a word a glyph, its rune under its bold and
// italic from bit 21 on, and its bytes; nil where there is none. mu held.
func (p *Page) glyphs(frame []byte) (glyphs []byte) {
	if p.face == nil || p.cw < 1 || p.ch < 1 {
		return nil
	}
	le := binary.LittleEndian
	for records := frame[12:][:16*le.Uint32(frame[8:])]; len(records) > 0; records = records[16:] {
		r, attrs := rune(le.Uint32(records[4:])), Attr(records[11])|Attr(records[15])<<8
		if r <= ' ' || r >= ClusterFirst || attrs&(AttrWide|AttrSpacer) != 0 {
			continue
		}
		style := attrs&AttrBold | attrs&AttrItalic>>1
		handed, word := p.handed[style], int(r>>6)
		if word < len(handed) && handed[word]>>(r&63)&1 != 0 {
			continue
		}
		if word >= len(handed) {
			handed = append(handed, make([]uint64, word+1-len(handed))...)
			p.handed[style] = handed
		}
		handed[word] |= 1 << (r & 63)
		if mask := p.face.Cover(r, attrs, p.cw, p.ch); mask != nil {
			if glyphs == nil {
				glyphs = appendWords(nil, uint32(p.cw), uint32(p.ch))
			}
			glyphs = append(appendWords(glyphs, uint32(r)|uint32(style)<<21), mask...)
		}
	}
	return glyphs
}

// resized has a page whose cell takes other pixels handed its glyphs anew, with all the cells
// of the frame it holds
func (p *Page) resized(width, height int) {
	p.mu.Lock()
	p.cw, p.ch, p.handed = width, height, [4][]uint64{}
	faced := p.face != nil
	p.mu.Unlock()
	if faced {
		p.SetEncoder(nil)
		p.present()
	}
}

// handle takes what the page sent: a frame drawn, a key going down or up, its keys
// going elsewhere, text, the pointer, a keyboard over it, a zoom, a new size, the
// pixels a cell takes, the grid fitted to the zoom OpenPage sent, a request for a whole
// frame, or a message of the program's own
func (p *Page) handle(_ js.Value, args []js.Value) any {
	if len(args) == 0 {
		return nil
	}
	msg := args[0]
	switch kind := msg.Get("type").String(); kind {
	case "drawn":
		p.mu.Lock()
		p.inflight = false
		p.mu.Unlock()
		p.present()
	case "key":
		if ev, ok := pageKey(msg.Get("key").String(), msg.Get("code").String(), uint8(msg.Get("mods").Int())); ok {
			if code := msg.Get("code"); code.Type() == js.TypeString && code.String() != "" {
				p.keys.Down(pageKeyCode(code.String()), ev, msg.Get("repeat").Truthy())
			} else {
				p.keys.Tap(ev)
			}
		}
	case "keyup":
		p.keys.Up(pageKeyCode(msg.Get("code").String()))
	case "blur":
		p.keys.Lost()
	case "text":
		// One event, which a program types a character at a time, so a long paste fits the queue
		if text := msg.Get("text").String(); text != "" {
			p.post(Event{Type: EventPaste, Text: text})
		}
	case "mouse":
		if ev, ok := pageMouse(msg.Get("x").Int(), msg.Get("y").Int(), msg.Get("button").Int(),
			msg.Get("action").Int(), uint8(msg.Get("mods").Int()), msg.Get("touch").Truthy()); ok && p.admit(ev) {
			p.post(ev)
		}
	case "covered":
		p.covered.Store(int32(max(msg.Get("rows").Int(), 0)))
	case "zoom":
		p.cell.Store(math.Float64bits(msg.Get("cell").Float()))
	case "resize":
		cols, rows := max(msg.Get("cols").Int(), 1), max(msg.Get("rows").Int(), 1)
		if c, r := p.Size(); c != cols || r != rows {
			p.setGrid(cols, rows)
			p.post(Event{Type: EventResize, Width: cols, Height: rows})
		}
	case "cell":
		p.resized(msg.Get("width").Int(), msg.Get("height").Int())
	case "fitted": // after the resize the fit sent, if it changed the grid
		p.fitOnce.Do(func() { close(p.fitted) })
	case "sync":
		p.Sync()
	default:
		p.mu.Lock()
		fn := p.own[kind]
		p.mu.Unlock()
		if fn != nil {
			fn(msg)
		}
	}
	return nil
}

// post queues an event for the program; with the queue full the event is lost, which
// an event loop that must not wait on the program prefers
func (p *Page) post(ev Event) {
	select {
	case p.events <- ev:
	default:
	}
}

// bridge is what the page's worker holds under name in terminalPage, undefined where
// there is no worker, as under Node
func bridge(name string) js.Value {
	if page := js.Global().Get(jsPage); page.Type() == js.TypeObject {
		return page.Get(name)
	}
	return js.Undefined()
}

// PagePost sends the page a message of the program's own kind with its fields, which
// its script handles; a PageBytes among them moves to the page. No page, no message.
func PagePost(kind string, fields map[string]any) {
	if bridge("post").Type() == js.TypeFunction {
		js.Global().Get(jsPage).Call("post", kind, fields)
	}
}

// PageHas reports whether the page's script handles the program's own messages
// named feature, so a program on a page without it does without
func PageHas(feature string) bool {
	f := bridge("features")
	return f.Type() == js.TypeObject && f.Call("includes", feature).Bool()
}

// PageKept is the document the page kept under name from an earlier visit, nil for none
func PageKept(name string) []byte {
	if kept := bridge("kept"); kept.Type() == js.TypeObject {
		if text := kept.Get(name); text.Type() == js.TypeString && text.String() != "" {
			return []byte(text.String())
		}
	}
	return nil
}

// PageKeep hands the page a document to keep under name; for how long is the page's
func PageKeep(name string, doc []byte) {
	PagePost("keep", map[string]any{"name": name, "text": string(doc)})
}

// PageHidden reports a page nobody sees, which a program draws nothing for: its
// frames would wait behind the page's throttled timers
func PageHidden() bool { return bridge("hidden").Truthy() }

// PageBytes copies b into a Uint8Array of its own, whose buffer the worker moves to
// the page instead of copying it again
func PageBytes(b []byte) js.Value {
	arr := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(arr, b)
	return arr
}

// WindowSize is the grid the page measured, whatever f is; ok is false with no page
func WindowSize(_ *os.File) (w, h int, ok bool) {
	grid := bridge("grid")
	if grid.Type() != js.TypeObject {
		return 0, 0, false
	}
	return grid.Get("cols").Int(), grid.Get("rows").Int(), true
}

// newTerminal is New in a browser: a page is truecolor whatever mode was asked
func newTerminal(ColorMode) Terminal { return &pageTerm{newTerm(noPage{}, ColorModeTrueColor)} }

// pageTerm is a Terminal over the page its Init opens. Until then, and after an
// Init that failed, it is a tty's not yet opened: the page's grid in truecolor,
// drawing nothing.
type pageTerm struct{ Terminal }

func (t *pageTerm) Init() error {
	if _, open := t.Terminal.(*hostTerm); !open {
		p, err := OpenPage(PageConfig{})
		if err != nil {
			return err
		}
		t.Terminal = NewWithHost(p)
	}
	return t.Terminal.Init()
}

// noPage is the backend of a Terminal whose page is not open, of which a tty's
// Terminal reads the size alone before Init
type noPage struct{}

// Size is the grid the page measured, 80x24 with no page, as a tty that reports none
func (noPage) Size() (cols, rows int) {
	if cols, rows, ok := WindowSize(nil); ok {
		return cols, rows
	}
	return 80, 24
}

func (noPage) Init() error                        { return errors.New("terminal: no page") }
func (noPage) Fini()                              {}
func (noPage) Write([]byte) error                 { return nil }
func (noPage) Read(time.Duration) ([]byte, error) { return nil, nil }
func (noPage) Wake()                              {}
func (noPage) SetResizeHandler(func(int, int))    {}
