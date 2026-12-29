package terminal

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/lixenwraith/color"
	"golang.org/x/term"
)

// Attr represents text attributes, how to read a cell's colors, and whether it
// holds a wide rune or that rune's second column (bitmask)
type Attr uint16

const (
	AttrNone          Attr = 0
	AttrBold          Attr = 1 << 0
	AttrDim           Attr = 1 << 1
	AttrItalic        Attr = 1 << 2
	AttrUnderline     Attr = 1 << 3 // a single underline, or the shape AttrUnderlineShape names
	AttrBlink         Attr = 1 << 4
	AttrReverse       Attr = 1 << 5
	AttrFg256         Attr = 1 << 6 // Fg.R is 256-color palette index
	AttrBg256         Attr = 1 << 7 // Bg.R is 256-color palette index
	AttrFgDefault     Attr = 1 << 8 // Fg is the terminal's own (SGR 39); Fg is ignored
	AttrBgDefault     Attr = 1 << 9 // Bg is the terminal's own (SGR 49); Bg is ignored
	AttrStrikethrough Attr = 1 << 10
	AttrWide          Attr = 1 << 13 // Rune is drawn in this column and the next, an AttrSpacer
	AttrSpacer        Attr = 1 << 14 // the second column of the wide rune before it; Rune is 0
)

// An underline's shape, AttrUnderline with the two bits AttrUnderlineShape masks
const (
	AttrUnderlineDouble Attr = AttrUnderline | 1<<11
	AttrUnderlineCurly  Attr = AttrUnderline | 2<<11
	AttrUnderlineDotted Attr = AttrUnderline | 3<<11
	AttrUnderlineShape  Attr = 3 << 11
)

// AttrStyle masks only the style bits (excludes color mode flags and width)
const AttrStyle Attr = AttrBold | AttrDim | AttrItalic | AttrUnderline | AttrBlink | AttrReverse |
	AttrStrikethrough | AttrUnderlineShape

// AttrFgColor and AttrBgColor mask the bits that say how to read Fg and Bg
const (
	AttrFgColor Attr = AttrFg256 | AttrFgDefault
	AttrBgColor Attr = AttrBg256 | AttrBgDefault
)

// Cell is one column of a frame, or under AttrWide the first of two, in 12 bytes
type Cell struct {
	Rune  rune // or the number SetCluster names a cluster by
	Fg    color.RGB
	Bg    color.RGB
	Attrs Attr
}

// Surface is what a finished frame is handed to: a Terminal, or a host drawing
// the same cells, a window, a page or a phone's view. Flush must not wait on
// what draws; a frame held there is dropped for a newer one
type Surface interface {
	ColorMode() ColorMode
	Flush(cells []Cell, width, height int)
	Sync() // the next frame is drawn whole
}

// Terminal provides low-level terminal access; it is a Surface
type Terminal interface {
	// Init enters raw mode, alternate screen buffer, hides cursor
	Init() error

	// Fini restores terminal state. Safe to call more than once, from any
	// goroutine: each call returns once the state is restored
	Fini()

	// Suspend gives the screen back for a while, as Ctrl+Z does a program in a
	// cooked terminal: a terminal's process stops until its shell continues it,
	// then takes the screen back with its modes and draws the next frame whole; a
	// window is minimized. Other goroutines' calls meanwhile draw nothing on the
	// screen given back. The error says why where it cannot.
	Suspend() error

	Size() (width, height int)
	ResizeChan() <-chan ResizeEvent
	ColorMode() ColorMode

	// Flush hands a frame to the terminal; cells are row-major: cells[y*width + x].
	// It never waits on the terminal: while the writer has output it has not
	// written, the frame is held and drawn once that is out, a newer one replacing it
	Flush(cells []Cell, width, height int)

	// FlushExtras is Flush with a plane beside the cells: extras[y][x] is what cells[y*width+x]
	// holds past its twelve bytes. A row that is nil or short of width holds none past its
	// end, as the rows past the last do, and what lies past width or height is not read.
	// Flush is a frame with none: after it no underline has a color and no cell a link
	FlushExtras(cells []Cell, extras [][]Extra, width, height int)

	// SetCluster has n, one of ClusterMost from ClusterFirst on, stand in a cell's Rune for
	// a grapheme cluster, "" for none, and reports whether it does now: runes past 32 and
	// controls are left out. The program numbers its clusters and may number one again: the
	// next frame draws anew each cell on the screen that holds n, the first time too, and a
	// frame held is drawn with the names there are then. One that names none is U+FFFD
	SetCluster(n rune, runes string) bool

	// SetLink has n, any but 0, stand in an Extra's Link for uri, "" for none, as SetCluster
	// does for a cluster, and reports whether it does now: not past 2048 bytes, and over a
	// host never, whose links are the program's to show. The 4096 named last are held; a
	// cell whose link has no name sends none
	SetLink(n uint32, uri string) bool

	// Blocked reports how long the terminal has held the write in flight, zero
	// while output drains. A terminal that stops reading (a hidden tab, a client
	// that went away, flow control) shows here instead of as a caller that waits
	Blocked() time.Duration

	// Waits reports whether a frame flushed now would be held: a write is out, or
	// the pace holds frames for the terminal's answers. A program that draws no
	// frame while it does draws only frames that go at once, each as new as when
	// it went. A host draws the newest frame at its own pace and holds none
	Waits() bool

	// Clear fills screen with specified background color
	Clear(bg color.RGB)

	// SetCursorVisible shows or hides the cursor. The cursor's calls are kept
	// from frame to frame: a shown cursor's frame ends at it, inside the frame's
	// own update, so a program places it ahead of Flush; with no frame to come, a
	// call goes out on its own
	SetCursorVisible(visible bool)

	// MoveCursor places the cursor at cell x, y from the top left, 0, 0, kept
	// within the screen
	MoveCursor(x, y int)

	// SetCursorShape has the cursor drawn in shape while it is shown; Fini gives
	// a terminal its own back
	SetCursorShape(shape CursorShape)

	// SetCursorColor has the cursor in c, or with on false in the terminal's own color,
	// which Fini gives back. It may be called at any rate, as to run a cursor through a
	// palette: the last color set goes with the next frame, or on its own up to 60 times a
	// second. A text console, or a program shown no color, asks for none
	SetCursorColor(c color.RGB, on bool)

	// SetTitle names the terminal's window, or the host's, as text alone: control
	// characters are left out, and a title past 1024 bytes is cut there. Fini gives
	// a terminal that keeps titles back the one it had
	SetTitle(title string)

	// AskColors asks the terminal for its own colors, and an EventColors follows once it has
	// answered for each it has, or two seconds on where it never does; no call waits, nor any
	// frame or key. Where the terminal tells of a change (mode 2031), as of one light for one
	// dark, they are asked for again, and an EventColors follows where one is another: of any
	// other terminal the program asks again. A text console, or a program shown no color, is
	// asked nothing, and a host answers at once with what its cells are drawn in
	AskColors(which ...TermColor)

	// Color is one of the terminal's own colors as it last answered, known false for one not
	// asked for or not answered
	Color(which TermColor) (c color.RGB, known bool)

	// Copy hands text to sel, where any program's paste finds it, and reports whether
	// it went: a terminal is sent it whole as OSC 52 or, past 512 KiB, not at all, and
	// a host takes what its clipboard does. It says so at once, waiting on no write and
	// no window's thread, so true is handed on and not arrived: a terminal or a browser
	// may refuse it, and a clipboard be busy
	Copy(sel Selection, text string) bool

	// Bell rings the terminal's bell, or the host's
	Bell()

	// Sync has the next frame clear the screen and draw over it
	Sync()

	// PollEvent blocks until next input event. A terminal that is gone, its input
	// ended or a write to it failed, is one EventError and then EventClosed at every
	// poll, as a finished one is
	PollEvent() Event

	// PostEvent injects a synthetic event
	PostEvent(Event)

	// SetMouseMode enables/disables mouse event reporting
	// Modes can be combined: MouseModeClick | MouseModeDrag
	SetMouseMode(mode MouseMode) error

	// SetPasteMode turns bracketed paste on or off: on, a paste arrives as
	// one EventPaste rather than as keys, so its newlines don't press Enter
	SetPasteMode(on bool) error

	// SetFocusMode turns focus reports on or off: on, an EventFocus arrives as
	// the screen gains or loses focus, where the terminal or the host can
	// tell; until the first, nothing says which holds
	SetFocusMode(on bool) error

	// SetSignalMode turns on or off the taking of the signals that close a
	// terminal (SIGTERM, SIGHUP, a Windows console's close); on until turned off,
	// before Init or after. On, such a signal is an EventClosed, as a window's
	// close button is, and one that finds it unread resets the terminal and ends
	// the program as the signal would have. Off, the signals are the program's
	SetSignalMode(on bool) error

	// SetKeyReport asks for keys at level report, through the first source in allow
	// the terminal has, the console before the protocol, keys in full from its bytes
	// with none; KeyReportPresses gives the source up. It returns at once: an
	// EventKeyReport follows with what the terminal reports now, one for asks not yet
	// acted on; a change of source ends the holds it leaves as Lost
	SetKeyReport(report KeyReport, allow KeySource) error
}

type ResizeEvent struct {
	Width  int
	Height int
}

// Selection is what the system keeps for a copy and a paste: the clipboard, or
// the primary selection, the text last selected, which X11 pastes with a middle
// click. A system that has no primary takes no copy to it: a caller tells its user of
// a false for a copy they asked for, and not for one made by selecting.
type Selection uint8

const (
	SelectionClipboard Selection = iota
	SelectionPrimary
)

// Stats is what a Terminal from New or NewWithBackend did with the frames handed
// to it and what its pace measured, for a debug log. It is read by assertion,
// outside the Terminal interface: t.(interface{ Stats() terminal.Stats }).
type Stats struct {
	Drawn    uint64        // frames rendered for the terminal
	Replaced uint64        // frames a newer one replaced while they waited
	Stale    uint64        // frames dropped for a size the terminal no longer had
	Bytes    uint64        // bytes handed to the terminal
	Paced    bool          // frames wait on the terminal's answers
	Trip     time.Duration // while paced, the least time an answer took: a round trip
	Rate     float64       // while paced, the most bytes a second answers came at lately
}

// postResize leaves re waiting in ch, in place of an older one nobody read
func postResize(ch chan ResizeEvent, re ResizeEvent) {
	select {
	case ch <- re:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- re:
		default:
		}
	}
}

// termImpl implements Terminal using the Backend interface
type termImpl struct {
	backend Backend

	output      *outputBuffer
	input       *inputReader
	resizeCh    chan ResizeEvent
	syntheticCh chan Event

	mu          sync.Mutex
	initialized bool
	finalized   bool
	finiDone    chan struct{} // closed as the first Fini ends
	suspended   bool          // the screen is given back: a call holds or notes what it would write
	resumed     chan struct{} // closed as the suspend in progress ends
	mouseMode   MouseMode
	paste       bool
	focus       bool // SetFocusMode asked for focus reports
	keyProto    bool // the key protocol's flags are pushed
	protoFocus  bool // the key protocol reads focus reports, to end its holds
	consoleRaw  bool // the console's keyboard is raw: mouse reports wait
	titled      bool // the terminal shows title, over the one it keeps for Fini
	title       string
	copies      [SelectionPrimary + 1]*string // the last copy to each, made while suspended
	colors      termColors

	// The signals that close the terminal: whether SetSignalMode has them taken,
	// the channel they come on while they are, and the event one posts
	signals bool
	sigCh   chan os.Signal
	closeCh chan struct{}

	// The guard: the backend where it can have one, whether Guard asked, the modes
	// it was told of and what an EventGuardLost says. Guarded by mu.
	keep      guarded
	guarding  bool
	modes     modeSet
	guardGone chan error

	// The terminal's end: gone once a write failed, guarded by mu, and over closed as
	// polls have nothing to wait for, failed holding what an EventError says of it
	gone   bool
	ended  sync.Once
	over   chan struct{}
	failed chan error

	// Output reaches the terminal on writeLoop's goroutine, so a terminal that
	// stops reading holds that goroutine rather than whoever draws. queued is what
	// was rendered and not yet taken; a frame Flush is handed while a write is out,
	// or while queued holds what the writer has yet to take, waits in held, newest
	// first, until both are done. Both are guarded by mu.
	queued     []byte
	writing    []byte // owned by writeLoop
	held       []Cell
	heldExtras [][]Extra
	heldW      int
	heldH      int
	holding    bool
	writeSince atomic.Int64  // unix nanoseconds the write out began; zero when none is
	drained    chan struct{} // a drain left nothing queued
	wake       chan struct{}
	quit       chan struct{}
	writerDone chan struct{}

	// Frames paced by the terminal's answers, where it can be asked; answered
	// signals each answer, and paceTimer wakes the writer to give up on a
	// terminal that stopped answering. Guarded by mu.
	pace      pace
	answered  chan struct{}
	paceTimer *time.Timer

	// Until when the answer to the input reader's request out may come, zero with none
	// out, and when focus reports were last turned on, which VTE answers. Guarded by mu.
	asked   time.Time
	focused time.Time

	// The delays of the last answers that told the round trip, newest over oldest,
	// and how many have. Guarded by mu.
	trips [8]time.Duration
	told  int

	// The cursor's calls no frame has taken go out on their own at cursorDue, zero
	// with none, a color alone where colorDue, which colorHeld has wait for the writer.
	// flushed is when the last frame that ended at a shown cursor was rendered, and
	// behind when a call was last made within cursorWait of that, zero where another
	// frame came as soon after the call. Guarded by mu.
	cursorTimer *time.Timer
	cursorDue   time.Time
	colorDue    bool
	colorHeld   bool
	flushed     time.Time
	behind      time.Time

	// The size of the last resize posted, width<<32 | height, zero before one, and
	// the counts Stats reads, guarded by mu
	resized atomic.Uint64
	stats   Stats
}

// finiDrainTimeout bounds how long Fini waits for the terminal to take what is
// queued, the restoring sequences last: a terminal that stopped reading would
// otherwise hold the process at exit
const finiDrainTimeout = 2 * time.Second

// settleMost bounds how long Fini and Suspend wait for the answers the terminal owes: one
// that never answers would otherwise hold the process at exit
const settleMost = 500 * time.Millisecond

// New creates a Terminal on the tty, or in a browser on the page its Init opens.
// Without a mode it uses DetectColorMode's, or ColorModeNone when NO_COLOR is
// set; an explicit mode overrides both, as a --color=always or never would,
// except on a page, which is truecolor
func New(colorMode ...ColorMode) Terminal {
	c := DetectColorMode()
	if len(colorMode) > 0 {
		c = colorMode[0]
	} else if os.Getenv("NO_COLOR") != "" {
		c = ColorModeNone
	}

	return newTerminal(c)
}

// NewWithBackend creates a Terminal over b in color mode c, for a pipe, an
// in-process emulator or a test standing in for the tty. b must not be nil;
// the Terminal calls its Init on Init and its Fini on Fini, and writes to it
// on its own goroutine as New's does
func NewWithBackend(b Backend, c ColorMode) Terminal {
	return newTerm(b, c)
}

func newTerm(b Backend, c ColorMode) *termImpl {
	keep, _ := b.(guarded)
	return &termImpl{
		backend:     b,
		keep:        keep,
		guardGone:   make(chan error, 1),
		over:        make(chan struct{}),
		failed:      make(chan error, 1),
		output:      newOutputBuffer(c),
		syntheticCh: make(chan Event, 16),
		signals:     true,
		closeCh:     make(chan struct{}, 1),
		resizeCh:    make(chan ResizeEvent, 1),
		wake:        make(chan struct{}, 1),
		drained:     make(chan struct{}, 1),
		answered:    make(chan struct{}, 1),
		quit:        make(chan struct{}),
		writerDone:  make(chan struct{}),
		finiDone:    make(chan struct{}),
	}
}

// Guard has a second process give t's terminal back when the program dies by any
// means, a SIGKILL or its own panic among them: the termios as Init found it, the modes
// off, the main screen, a panic's text on it. Asked before Init or after, it fails where
// there can be none; one that ends first is an EventGuardLost, and may be asked for
// again. command is the absolute path of another binary to run as the guard.
func Guard(t Terminal, command ...string) error {
	path := ""
	if len(command) > 0 {
		if path = command[0]; !filepath.IsAbs(path) {
			return fmt.Errorf("terminal: a guard's command is an absolute path, not %q", path)
		}
	}
	switch t := t.(type) {
	case *termImpl:
		return t.guard(path)
	case *hostTerm:
		return nil // the host goes with its program
	}
	if runtime.GOOS == "js" {
		return nil
	}
	return errNoGuard
}

var errNoGuard = errors.New("terminal: no guard for this terminal")

// guarded is a backend whose terminal a guard can give back: startGuard asks for one,
// guardModes tells it of modes ahead of the terminal, and onGuardLost names what hears
// of one that ended
type guarded interface {
	startGuard(command string) error
	guardModes(m modeSet)
	onGuardLost(lost func(why error))
}

// guard asks the backend for a guard
func (t *termImpl) guard(command string) error {
	if t.keep == nil {
		return errNoGuard
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finalized {
		return errors.New("terminal: no guard once finished")
	}
	err := t.keep.startGuard(command)
	t.guarding = t.guarding || err == nil
	return err
}

// guards tells the guard, the first time each, of modes the terminal is about to be
// given. No frame calls it. Caller MUST hold mu.
func (t *termImpl) guards(m modeSet) {
	if t.keep != nil && t.modes&m != m {
		t.modes |= m
		t.keep.guardModes(t.modes)
	}
}

// guardLost tells the program that its guard ended first, once a console's keyboard,
// which nothing would switch back were the program to die, is switched back
func (t *termImpl) guardLost(why error) {
	t.mu.Lock()
	in, asked := t.input, t.guarding
	t.mu.Unlock()
	if in != nil && in.console != nil {
		in.console.cooked()
		in.unguarded.Store(true)
		in.backend.Wake()
	}
	if asked {
		select {
		case t.guardGone <- why:
		default:
		}
	}
}

// Init enters raw mode and sets up terminal
func (t *termImpl) Init() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.initialized {
		return nil
	}

	if t.keep != nil {
		t.keep.onGuardLost(t.guardLost)
	}
	if err := t.backend.Init(); err != nil {
		return err
	}

	// Resizes are caught before the size is read, so none falls between the two
	t.backend.SetResizeHandler(t.postSize)
	w, h := t.backend.Size()
	t.output.resize(w, h)

	t.input = newInputReader(t.backend)
	t.input.sources = backendKeySources(t.backend)
	t.input.write = t.keyWrite
	t.input.status, t.input.trip, t.input.lost = t.answer, t.trip, t.lose
	t.input.closed = t.exchanged
	t.input.colors.questions, t.input.colors.answered, t.input.colors.again = t.colorQuestions, t.colorAnswered, t.colorsAgain
	if t.input.console = backendConsole(t.backend); t.input.console != nil {
		t.input.keysRaw, t.input.keysCooked = t.keysRaw, t.keysCooked
	}

	go t.writeLoop()

	// Enter alternate screen, hide cursor, and turn off auto-wrap, so a write to
	// the bottom-right corner does not scroll
	o := t.output
	o.buf = append(o.buf, csiAltScreenEnter...)
	o.buf = append(o.buf, csiCursorHide...)
	o.buf = append(o.buf, csiAutoWrapOff...)

	// The probes: REP's ahead of the clear that wipes it, and the pace's, which
	// paces a terminal that answers it. A console is local, and answers there
	// would read as keys while its keyboard is raw.
	probe := t.input.sources&KeySourceProtocol != 0 && t.input.console == nil
	if probe {
		o.buf = append(append(o.buf, csiRepProbe...), csiDA1...)
		t.input.repAsked, t.input.repBy, t.input.rep = true, time.Now().Add(protoTimeout), t.repeats
	}
	t.output.clear(color.RGB{}, AttrBgDefault)
	if probe {
		t.pace.start(time.Now())
		o.buf = append(o.buf, csiStatus...)
	}
	t.sendLocked()

	t.input.start()

	t.initialized = true
	t.takeSignalsLocked()
	return nil
}

// repeats has frames send a run of like cells as REP, for the input reader, the
// probe having found that the terminal repeats
func (t *termImpl) repeats() {
	t.mu.Lock()
	t.output.rep = true
	t.mu.Unlock()
}

// suspender is a backend that can hand its terminal back while the process
// stops: suspend restores the terminal's own mode, stops the process until a
// shell continues it, and makes the terminal raw again
type suspender interface {
	suspend() error
}

// Suspend leaves the screen as Fini does, has the backend stop the process, and
// sets the screen up again on its return with the modes asked for meanwhile; the
// size is read again, the shell's terminal having changed it alone. A frame
// flushed meanwhile is held and drawn whole on return, a request of the input
// reader's waits for it, and a second Suspend returns with the first.
func (t *termImpl) Suspend() error {
	s, ok := t.backend.(suspender)
	if !ok {
		return errors.New("terminal: no suspend on this terminal")
	}
	t.mu.Lock()
	if t.suspended {
		t.awaitResumeLocked()
		t.mu.Unlock()
		return nil
	}
	if !t.initialized || t.finalized {
		t.mu.Unlock()
		return nil
	}
	if t.consoleRaw {
		t.mu.Unlock()
		return errors.New("terminal: no suspend while the console's keyboard is raw")
	}
	t.releaseLocked()
	t.suspended, t.resumed = true, make(chan struct{})
	o := t.output
	t.holdMouseLocked()
	if t.paste {
		o.buf = append(o.buf, csiPasteOff...)
	}
	if t.keyProto {
		o.buf = append(o.buf, csiKeyPop...)
		keyProtoPushed.Store(false)
	}
	if t.focus || t.protoFocus {
		o.buf = append(o.buf, csiFocusOff...)
	}
	if t.colors.told {
		o.buf = append(o.buf, csiSchemesOff...)
	}
	t.giveBackLocked()
	t.idleLocked(finiDrainTimeout)
	t.settleLocked()
	links := t.modes & modeLink // named still when the screen comes back
	t.modes = 0                 // the backend has the guard undo none meanwhile
	t.mu.Unlock()

	err := s.suspend()

	t.mu.Lock()
	defer t.mu.Unlock()
	t.suspended = false
	close(t.resumed)
	t.guards(links)
	o.buf = append(o.buf, csiAltScreenEnter...)
	o.clearNext = true
	o.buf = append(o.buf, csiAutoWrapOff...)
	if t.titled {
		t.titleLocked()
	}
	t.styledLocked()
	if t.paste {
		t.guards(modePaste)
		o.buf = append(o.buf, csiPasteOn...)
	}
	if t.keyProto {
		t.guards(modeKeys)
		o.buf = append(o.buf, csiKeyPush...)
		keyProtoPushed.Store(true)
	}
	if t.focus || t.protoFocus {
		t.focusOnLocked()
	}
	if t.colors.told { // and asked for again, as no change was told of meanwhile
		o.buf = t.schemesOnLocked(o.buf)
		t.colors.due = t.colors.wanted
		t.input.askColors(false)
	}
	if w, h := t.backend.Size(); w != o.width || h != o.height {
		t.postSize(w, h)
	}
	t.mouseBackLocked()
	t.releaseLocked()
	t.cursorLocked()
	for sel, text := range t.copies {
		if t.copies[sel] = nil; text != nil {
			t.copyLocked(Selection(sel), *text)
		}
	}
	return err
}

// giveBackLocked sends what leaves the screen to whoever had it before, the
// title it had first. Caller MUST hold mu.
func (t *termImpl) giveBackLocked() {
	if t.titled {
		t.output.buf = append(t.output.buf, csiTitlePop...)
	}
	t.output.giveBack()
	titlePushed.Store(false)
	cursorShaped.Store(false)
	cursorColored.Store(false)
	schemesOn.Store(false)
	t.sendLocked()
}

// awaitResumeLocked waits, mu released meanwhile, until no suspend is in
// progress. Caller MUST hold mu.
func (t *termImpl) awaitResumeLocked() {
	for t.suspended {
		resumed := t.resumed
		t.mu.Unlock()
		<-resumed
		t.mu.Lock()
	}
}

// postSize posts a resize to the terminal's size, the last one posted
func (t *termImpl) postSize(w, h int) {
	t.resized.Store(uint64(w)<<32 | uint64(uint32(h)))
	postResize(t.resizeCh, ResizeEvent{Width: w, Height: h})
}

// Fini restores terminal state once a suspend in progress has taken the screen
// back; a call that finds another begun returns as that one ends
func (t *termImpl) Fini() {
	t.mu.Lock()
	t.awaitResumeLocked()
	if t.finalized {
		t.mu.Unlock()
		<-t.finiDone
		return
	}
	if !t.initialized {
		t.mu.Unlock()
		return
	}
	t.finalized = true
	defer close(t.finiDone)
	t.holding = false // a frame not yet drawn is not drawn over the restored screen
	for _, timer := range [...]*time.Timer{t.paceTimer, t.cursorTimer} {
		if timer != nil {
			timer.Stop()
		}
	}
	o := t.output

	// Disable mouse before other cleanup
	if t.mouseMode != MouseModeNone {
		o.buf = append(o.buf, csiMouseMotionOff...)
		o.buf = append(o.buf, csiMouseDragOff...)
		o.buf = append(o.buf, csiMouseClickOff...)
		o.buf = append(o.buf, csiMouseSGROff...)
		t.sendLocked()
	}

	if t.paste {
		o.buf = append(o.buf, csiPasteOff...)
	}

	// Key reports as the terminal had them, before the screen they were pushed on goes
	if t.keyProto {
		o.buf = append(o.buf, csiKeyPop...)
		t.keyProto = false
		keyProtoPushed.Store(false)
	}
	t.setFocusLocked(false, false)
	if t.colors.told {
		o.buf = append(o.buf, csiSchemesOff...)
	}
	t.sendLocked()
	// Answers to requests out are read here rather than typed into the shell
	t.settleLocked()
	t.mu.Unlock()

	// Stop handlers; the reader may be waiting on mu to write, and finds Fini begun
	if t.input != nil {
		t.input.stop()
	}
	t.ended.Do(func() { close(t.over) })
	t.mu.Lock()

	t.giveBackLocked()
	t.mu.Unlock()

	// The restoring sequences leave before raw mode does, unless the terminal has
	// stopped reading: then the termios is restored without them
	close(t.quit)
	select {
	case <-t.writerDone:
	case <-time.After(finiDrainTimeout):
	}

	t.backend.Fini()

	// Taken to the end: a signal while the terminal is restored kills nothing
	t.mu.Lock()
	t.takeSignalsLocked()
	t.mu.Unlock()
}

// settleLocked waits, mu released meanwhile, until the terminal has answered all it was
// asked, by Init and frames (pace) and the input reader (asked), so no answer reaches what
// takes the terminal next. One past its own deadline is not coming, and settleMost ends the
// wait. Focus reports just turned on, which VTE answers with the focus there is, have a
// request put behind them. Caller MUST hold mu.
func (t *termImpl) settleLocked() {
	now := time.Now()
	if t.pace.state != paceOff && t.pace.n < paceMost && now.Sub(t.focused) < settleMost {
		t.pace.push(now, len(csiStatus), false)
		t.output.buf = append(t.output.buf, csiStatus...)
		t.sendLocked()
	}
	for by := now.Add(settleMost); ; {
		until := t.asked
		if t.pace.n > 0 && t.pace.deadline().After(until) {
			until = t.pace.deadline()
		}
		if until.After(by) {
			until = by
		}
		left := time.Until(until)
		if left <= 0 {
			return
		}
		t.mu.Unlock()
		select {
		case <-t.answered:
		case <-time.After(left):
		}
		t.mu.Lock()
	}
}

// exchanged notes that the input reader's request out is answered, or given up
func (t *termImpl) exchanged() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.asked = time.Time{}
	t.answerLocked()
}

// answerLocked wakes who waits for an answer. Caller MUST hold mu.
func (t *termImpl) answerLocked() {
	select {
	case t.answered <- struct{}{}:
	default:
	}
}

func (t *termImpl) Size() (int, int) {
	return t.backend.Size()
}

func (t *termImpl) ResizeChan() <-chan ResizeEvent {
	return t.resizeCh
}

func (t *termImpl) ColorMode() ColorMode {
	return t.output.colorMode
}

// Flush is a frame with no plane
func (t *termImpl) Flush(cells []Cell, width, height int) { t.FlushExtras(cells, nil, width, height) }

// FlushExtras renders a frame and queues it for the terminal, or holds it while the
// writer has output to finish (a write out, or what it has yet to take) and while
// suspended. Holds lock for entire operation to prevent race with Clear/MoveCursor
func (t *termImpl) FlushExtras(cells []Cell, extras [][]Extra, width, height int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.initialized || t.finalized || t.gone {
		return
	}
	// The frame the cursor's last calls were made ahead of takes them, held or not
	due := !t.cursorDue.IsZero()
	if due && !t.colorDue || !t.behind.IsZero() && time.Since(t.behind) < cursorWait {
		t.behind = time.Time{}
	}
	if due {
		t.cursorDue = time.Time{}
		t.cursorTimer.Stop()
	}

	if t.holding {
		t.stats.Replaced++
	}
	if waits, paced := t.waitsLocked(); waits {
		t.held = append(t.held[:0], cells[:min(len(cells), width*height)]...)
		t.heldExtras = copyExtras(t.heldExtras, extras, width, height)
		t.heldW, t.heldH, t.holding = width, height, true
		if paced {
			t.paceWakeLocked()
		}
		return
	}
	// A frame is a whole screen, so one rendered now supersedes any held
	t.holding = false
	t.renderLocked(cells, extras, width, height)
}

// copyExtras is what src holds of a frame, in dst's storage
func copyExtras(dst, src [][]Extra, width, height int) [][]Extra {
	src = src[:min(len(src), height)]
	dst = slices.Grow(dst[:0], len(src))[:len(src)]
	for y, row := range src {
		dst[y] = append(dst[y][:0], row[:min(len(row), width)]...)
	}
	return dst
}

// SetCluster names a cluster, for the frames drawn from here on
func (t *termImpl) SetCluster(n rune, runes string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.finalized && t.output.setCluster(n, runes)
}

// SetLink names a link, for the frames drawn from here on
func (t *termImpl) SetLink(n uint32, uri string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finalized || !t.output.setLink(n, uri) {
		return false
	}
	t.guards(modeLink)
	return true
}

// waitsLocked reports whether a frame flushed now waits, as one does while
// suspended and while output is out or queued, and whether for the pace, which
// holds frames for its answers. Caller MUST hold mu.
func (t *termImpl) waitsLocked() (waits, paced bool) {
	paced = t.pace.state != paceOff && t.pace.holds(time.Now())
	return t.suspended || paced || t.writeSince.Load() != 0 || len(t.queued) > 0, paced
}

// renderLocked diffs one frame into the queue. Caller MUST hold mu.
func (t *termImpl) renderLocked(cells []Cell, extras [][]Extra, width, height int) {
	// A frame of a size the terminal no longer has would draw over the wrong rows: it
	// is dropped, the cursor's calls it took go without it, and a program no resize
	// told of the size is told it once
	currW, currH := t.backend.Size()
	if currW != width || currH != height {
		t.stats.Stale++
		if t.resized.Load() != uint64(currW)<<32|uint64(uint32(currH)) {
			t.postSize(currW, currH)
		}
		t.cursorLocked()
		return
	}
	t.stats.Drawn++
	if t.output.cursor.Visible {
		t.flushed = time.Now()
	}

	if t.pace.state == paceOff {
		t.output.flushExtras(cells, extras, width, height)
		t.sendLocked()
		return
	}
	now := time.Now()
	if t.pace.reprobes() {
		t.pace.probe(now)
		t.output.buf = append(t.output.buf, csiStatus...)
	}
	n := len(t.output.buf)
	t.output.flushExtras(cells, extras, width, height)
	if n := len(t.output.buf) - n; n > 0 && t.pace.request(now, n) {
		t.output.buf = append(t.output.buf, csiStatus...)
	}
	t.sendLocked()
}

// releaseLocked renders a held frame ahead of a control sequence, so the terminal
// receives the two in the order they were asked for. Caller MUST hold mu.
func (t *termImpl) releaseLocked() {
	if t.holding {
		t.holding = false
		t.renderLocked(t.held, t.heldExtras, t.heldW, t.heldH)
	}
}

// An answer tells the round trip where the terminal had tripBytes at most to take for
// it and had been quiet for tripQuiet: over a heavy frame, or while it still draws
// the last, a terminal at hand is as late as one behind a link (doc/pacing.md)
const (
	tripBytes = 16 << 10
	tripQuiet = 100 * time.Millisecond
)

// answer takes the terminal's answer to its oldest request out, for the input reader
func (t *termImpl) answer() {
	t.mu.Lock()
	if p := &t.pace; p.n > 0 {
		if f := &p.out[p.head]; f.took == p.took && f.bytes <= tripBytes && f.at.Sub(f.heard) >= tripQuiet {
			t.trips[t.told%len(t.trips)] = time.Since(f.at)
			t.told++
		}
	}
	t.mu.Unlock()
	t.paceAnswer()
}

// trip is the least the last answers told of the round trip, zero until enough have
func (t *termImpl) trip() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.told < len(t.trips) {
		return 0
	}
	return slices.Min(t.trips[:])
}

// Stats is what the terminal did with its frames so far, and its pace's measures
func (t *termImpl) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.stats
	if s.Paced = t.pace.state == paceOn; s.Paced {
		s.Trip, s.Rate = t.pace.least, max(t.pace.rate[0], t.pace.rate[1])
	}
	return s
}

// Blocked reports how long the write in flight has waited on the terminal
func (t *termImpl) Blocked() time.Duration {
	if since := t.writeSince.Load(); since != 0 {
		return time.Since(time.Unix(0, since))
	}
	return 0
}

// Waits reports whether a frame flushed now would wait on a write or on the pace
func (t *termImpl) Waits() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	waits, _ := t.waitsLocked()
	return waits
}

// Clear fills screen with background color
func (t *termImpl) Clear(bg color.RGB) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.initialized || t.finalized {
		return
	}
	if t.suspended { // the screen comes back blank, which covers a frame held
		t.holding = false
		return
	}

	t.releaseLocked()
	t.output.clear(bg, 0)
	t.cursorLocked()
}

// cursorWait is how long a cursor call waits for the frame it was made ahead of, and
// colorWait one that changes its color alone, a refresh at 60 Hz: any rate of them sends
// no more than one in each
const cursorWait, colorWait = time.Millisecond, 16 * time.Millisecond

// cursorShaped, cursorColored and titlePushed are whether a Terminal gave the terminal a
// cursor's shape or color or a title of its own, for EmergencyReset to give the terminal's
// back, and linked whether it opened a link, which a frame cut short leaves open
var cursorShaped, cursorColored, titlePushed, linked atomic.Bool

func (t *termImpl) SetCursorVisible(visible bool) {
	t.setCursor(func(c *Cursor) { c.Visible = visible })
}

func (t *termImpl) MoveCursor(x, y int) {
	t.setCursor(func(c *Cursor) { c.X, c.Y = x, y })
}

func (t *termImpl) SetCursorShape(shape CursorShape) {
	t.setCursor(func(c *Cursor) { c.Shape = shape.known() })
}

// SetCursorColor is for a terminal of colors: a text console's cursor is the console's
func (t *termImpl) SetCursorColor(rgb color.RGB, on bool) {
	if mode := t.output.colorMode; mode == ColorMode256 || mode == ColorModeTrueColor {
		t.setCursor(func(c *Cursor) { c.colored(rgb, on) })
	}
}

// setCursor changes the cursor frames end at. A frame held, the screen's return
// from a suspend or a frame flushed within cursorWait takes it; else it goes out on
// its own. One right behind a frame waits too, as it may be ahead of the next, but
// goes at once where no frame came for the last such call: the program places its
// cursor behind its frames. A color alone waits colorWait, and none is sent for a
// hidden cursor.
func (t *termImpl) setCursor(set func(c *Cursor)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.initialized || t.finalized {
		return
	}
	was := t.output.cursor
	set(&t.output.cursor)
	c := t.output.cursor
	if c == was {
		return
	}
	t.styledLocked()
	recolors, due := c.recolored(was), !t.cursorDue.IsZero()
	if t.holding || t.suspended || due && !t.colorDue || recolors && (due || t.colorHeld || !c.Visible) {
		return
	}
	now, wait := time.Now(), colorWait
	if !recolors {
		if wait = cursorWait; now.Sub(t.flushed) < cursorWait {
			last := t.behind
			if t.behind = now; !last.IsZero() {
				t.cursorLocked()
				return
			}
		}
	}
	t.colorDue, t.cursorDue = recolors, now.Add(wait)
	if t.cursorTimer == nil {
		t.cursorTimer = time.AfterFunc(wait, t.cursorAlone)
		return
	}
	t.cursorTimer.Reset(wait)
}

// cursorAlone sends the cursor's calls no frame took in time. A timer that waited for
// mu while a frame took them may find newer ones, which wait yet. A color waits on for
// a terminal that would hold a frame, so that none queues behind another.
func (t *termImpl) cursorAlone() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cursorDue.IsZero() || time.Now().Before(t.cursorDue) {
		return
	}
	t.cursorDue = time.Time{}
	if waits, paced := t.waitsLocked(); t.colorDue && waits {
		if t.colorHeld = true; paced {
			t.paceWakeLocked()
		}
		return
	}
	t.cursorLocked()
}

// cursorLocked sends what changed of the cursor and no frame has taken, unless a
// held one, or the screen's return, is to. Caller MUST hold mu.
func (t *termImpl) cursorLocked() {
	if !t.holding && !t.suspended && !t.finalized {
		t.output.buf = t.output.appendCursor(t.output.buf)
		t.sendLocked()
	}
}

// styledLocked notes for EmergencyReset and the guard a shape or a color the terminal
// is given for its cursor or about to be. Caller MUST hold mu.
func (t *termImpl) styledLocked() {
	if t.suspended {
		return
	}
	if t.output.cursor.Shape != CursorDefault {
		cursorShaped.Store(true)
		t.guards(modeShape)
	}
	if t.output.cursor.Colored {
		cursorColored.Store(true)
		t.guards(modeColor)
	}
}

// titleMost bounds a title in bytes: a longer one is cut there, between characters
const titleMost = 1024

// textAlone is s without its control characters but those in keep, for a terminal to
// show and none to obey: each is left out, and a byte that is no UTF-8, as an 8-bit
// control is, goes as U+FFFD
func textAlone(s, keep string) string {
	return strings.Map(func(r rune) rune {
		if printable(r) || strings.ContainsRune(keep, r) {
			return r
		}
		return -1
	}, s)
}

// titleText is title as text alone, cut to titleMost. A control character would
// end the sequence that carries it and begin another of the title's own.
func titleText(title string) string {
	title = textAlone(title, "")
	if len(title) > titleMost {
		n := titleMost
		for !utf8.RuneStart(title[n]) {
			n--
		}
		title = title[:n]
	}
	return title
}

// SetTitle names the terminal's window, the first time over the title it is told
// to keep; while suspended it is the title the screen comes back with
func (t *termImpl) SetTitle(title string) {
	title = titleText(title)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.initialized || t.finalized || t.titled && title == t.title {
		return
	}
	first := !t.titled
	t.titled, t.title = true, title
	switch {
	case t.suspended:
		return
	case first:
		t.titleLocked()
	default:
		t.output.buf = appendTitle(t.output.buf, title)
	}
	t.sendLocked()
}

// titleLocked queues the title over the one the terminal keeps from here on.
// Caller MUST hold mu.
func (t *termImpl) titleLocked() {
	titlePushed.Store(true)
	t.guards(modeTitle)
	t.output.buf = appendTitle(append(t.output.buf, csiTitlePush...), t.title)
}

// copyMost bounds a text copied to a terminal, in bytes. Nothing is sent of a
// longer one: half of it would paste as if it were all. tmux takes 786 KB, which
// base64 makes the 1 MB of its longest sequence.
const copyMost = 512 << 10

// Copy queues text for the terminal's selection; while suspended it is kept for the
// screen's return
func (t *termImpl) Copy(sel Selection, text string) bool {
	if sel > SelectionPrimary || len(text) > copyMost {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case !t.initialized || t.finalized:
		return false
	case t.suspended:
		t.copies[sel] = &text
	default:
		t.copyLocked(sel, text)
	}
	return true
}

// copyLocked queues text for sel as OSC 52. Caller MUST hold mu.
func (t *termImpl) copyLocked(sel Selection, text string) {
	b := append(append(t.output.buf, oscCopy...), "cp"[sel], ';')
	t.output.buf = append(base64.StdEncoding.AppendEncode(b, []byte(text)), st...)
	t.sendLocked()
}

// Bell rings the bell of a terminal whose screen is the program's
func (t *termImpl) Bell() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.initialized && !t.finalized && !t.suspended {
		t.output.buf = append(t.output.buf, '\a')
		t.sendLocked()
	}
}

// Sync has the next frame clear the screen and draw over it, since the diff
// assumes the terminal shows the front buffer
func (t *termImpl) Sync() {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.initialized || t.finalized {
		return
	}
	t.output.clearNext = true
}

// PollEvent blocks until next input event, a synthetic one first. Once the terminal is
// finished or gone it is what was queued, a gone one's failure, and EventClosed for good.
func (t *termImpl) PollEvent() Event {
	select {
	case ev := <-t.syntheticCh:
		return ev
	default:
	}

	select {
	case ev := <-t.syntheticCh:
		return ev
	case ev := <-t.input.events():
		return ev
	case re := <-t.resizeCh:
		return Event{
			Type:   EventResize,
			Width:  re.Width,
			Height: re.Height,
		}
	case <-t.closeCh:
		return Event{Type: EventClosed}
	case why := <-t.guardGone:
		return Event{Type: EventGuardLost, Err: why}
	case <-t.over:
	}
	select {
	case ev := <-t.input.events():
		return ev
	default:
	}
	select {
	case err := <-t.failed:
		return Event{Type: EventError, Err: err}
	default:
		return Event{Type: EventClosed}
	}
}

// lose notes that the terminal is gone, its input ended or a write to it failed: the
// first of them is what the one EventError says. No answer comes any more, so no frame
// waits for one, nor do Fini and Suspend.
func (t *termImpl) lose(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loseLocked(err)
}

// loseLocked is lose. Caller MUST hold mu.
func (t *termImpl) loseLocked(err error) {
	t.ended.Do(func() {
		t.failed <- err
		close(t.over)
	})
	t.pace, t.asked = pace{}, time.Time{}
	t.answerLocked()
}

// PostEvent injects a synthetic event
func (t *termImpl) PostEvent(ev Event) {
	select {
	case t.syntheticCh <- ev:
	default:
	}
}

// SetMouseMode enables or disables mouse mode
func (t *termImpl) SetMouseMode(mode MouseMode) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.initialized || t.finalized {
		return nil
	}
	if t.consoleRaw || t.suspended {
		t.mouseMode = mode // reported once the console's keyboard is cooked or the screen back
		return nil
	}
	t.setMouseModeLocked(mode)
	return nil
}

// setMouseModeLocked writes what moves the terminal's mouse reporting to mode.
// Caller MUST hold mu.
func (t *termImpl) setMouseModeLocked(mode MouseMode) {
	oldMode := t.mouseMode
	t.mouseMode = mode
	if mode != MouseModeNone {
		t.guards(modeMouse)
	}

	t.releaseLocked()
	o := t.output

	// Disable modes no longer needed (reverse order of enable): VTE 0.54+,
	// WezTerm and Windows Terminal keep each one set and report by the highest
	if oldMode&MouseModeMotion != 0 && mode&MouseModeMotion == 0 {
		o.buf = append(o.buf, csiMouseMotionOff...)
	}
	if oldMode&MouseModeDrag != 0 && mode&MouseModeDrag == 0 {
		o.buf = append(o.buf, csiMouseDragOff...)
	}
	if oldMode&MouseModeClick != 0 && mode&MouseModeClick == 0 {
		o.buf = append(o.buf, csiMouseClickOff...)
	}

	// Disable SGR if disabling all mouse
	if mode == MouseModeNone && oldMode != MouseModeNone {
		o.buf = append(o.buf, csiMouseSGROff...)
	}

	// Enable SGR first if enabling any mouse mode
	if mode != MouseModeNone && oldMode == MouseModeNone {
		o.buf = append(o.buf, csiMouseSGROn...)
	}

	// xterm, kitty, tmux and Konsole keep one mode, which setting another
	// replaces and resetting any turns off, and alacritty's and urxvt's set
	// clears the others: on any change the highest mode wanted is written last,
	// even when already on
	var top MouseMode
	switch {
	case mode == oldMode:
	case mode&MouseModeMotion != 0:
		top = MouseModeMotion
	case mode&MouseModeDrag != 0:
		top = MouseModeDrag
	case mode&MouseModeClick != 0:
		top = MouseModeClick
	}

	// Enable new modes, and the highest again (click is base, drag extends,
	// motion extends further)
	if mode&MouseModeClick != 0 && (oldMode&MouseModeClick == 0 || top == MouseModeClick) {
		o.buf = append(o.buf, csiMouseClickOn...)
	}
	if mode&MouseModeDrag != 0 && (oldMode&MouseModeDrag == 0 || top == MouseModeDrag) {
		o.buf = append(o.buf, csiMouseDragOn...)
	}
	if mode&MouseModeMotion != 0 && (oldMode&MouseModeMotion == 0 || top == MouseModeMotion) {
		o.buf = append(o.buf, csiMouseMotionOn...)
	}

	t.sendLocked()
}

// SetPasteMode turns bracketed paste on or off
func (t *termImpl) SetPasteMode(on bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.initialized || t.finalized || t.paste == on {
		return nil
	}
	t.paste = on
	t.input.pasteMode.Store(on)
	if t.suspended {
		return nil // turned on as the screen comes back
	}
	t.releaseLocked()
	if on {
		t.guards(modePaste)
		t.output.buf = append(t.output.buf, csiPasteOn...)
	} else {
		t.output.buf = append(t.output.buf, csiPasteOff...)
	}
	t.sendLocked()
	return nil
}

// SetFocusMode turns focus reports on or off
func (t *termImpl) SetFocusMode(on bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.initialized || t.finalized || t.focus == on {
		return nil
	}
	t.input.focusMode.Store(on)
	if t.suspended {
		t.focus = on // asked of the terminal as the screen comes back
		return nil
	}
	t.releaseLocked()
	t.setFocusLocked(on, t.protoFocus)
	t.sendLocked()
	return nil
}

// setFocusLocked notes who wants focus reports, the application or the key
// protocol, and has the terminal send them while either does
func (t *termImpl) setFocusLocked(app, proto bool) {
	was := t.focus || t.protoFocus
	t.focus, t.protoFocus = app, proto
	switch now := app || proto; {
	case now && !was:
		t.focusOnLocked()
	case was && !now:
		t.output.buf = append(t.output.buf, csiFocusOff...)
	}
}

// focusOnLocked turns the terminal's focus reports on. Caller MUST hold mu.
func (t *termImpl) focusOnLocked() {
	t.guards(modeFocus)
	t.output.buf = append(t.output.buf, csiFocusOn...)
	t.focused = time.Now()
}

// keyProtoPushed is whether a Terminal has the key protocol's flags pushed, for
// EmergencyReset to pop
var keyProtoPushed atomic.Bool

// keyWrite queues seq, the input reader's request, for the terminal unless Fini
// has begun, once a suspend in progress has taken the screen back; pushed is
// whether the protocol's flags are pushed once it is written, which Fini and
// EmergencyReset undo, and focus whether the protocol reads focus reports from then
func (t *termImpl) keyWrite(seq []byte, pushed, focus bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.awaitResumeLocked()
	if !t.initialized || t.finalized {
		return false
	}
	t.releaseLocked()
	if pushed {
		t.guards(modeKeys)
	}
	t.output.buf = append(t.output.buf, seq...)
	if len(seq) > 0 {
		t.asked = time.Now().Add(protoTimeout)
	}
	t.setFocusLocked(t.focus, focus)
	t.sendLocked()
	// A terminal that takes a request for its own (an old st restores the
	// cursor on CSI ? u) has moved it as far as the next frame knows
	t.output.invalidateCursor()
	t.keyProto = pushed
	keyProtoPushed.Store(pushed)
	return true
}

// consoleDrainTimeout bounds how long switching a console's keyboard raw waits
// for the console to take what is queued, its mouse reports off among it
const consoleDrainTimeout = 500 * time.Millisecond

// keysRaw switches the console's keyboard raw for the input reader, on the
// screen a suspend in progress takes back: false when it stays cooked, and
// whether it may not for a later ask. The console types its mouse reports into
// the input the keycodes come through, so they are off while it is raw, the
// console having taken that before the switch, which drops reports already sent.
func (t *termImpl) keysRaw() (ok, again bool) {
	c := t.input.console
	if !c.prepare() {
		return false, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.awaitResumeLocked()
	if !t.initialized || t.finalized {
		return false, false
	}
	t.holdMouseLocked()
	t.consoleRaw = true
	if t.idleLocked(consoleDrainTimeout) && !t.finalized && c.raw() {
		return true, false
	}
	t.mouseBackLocked()
	return false, !t.finalized
}

// keysCooked switches the console's keyboard back for the input reader, and
// mouse reports on again
func (t *termImpl) keysCooked() {
	t.input.console.cooked()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.initialized {
		t.mouseBackLocked()
	}
}

// holdMouseLocked turns mouse reports off and keeps the mode asked for, which
// mouseBackLocked reports again. Caller MUST hold mu.
func (t *termImpl) holdMouseLocked() {
	if mode := t.mouseMode; mode != MouseModeNone {
		t.setMouseModeLocked(MouseModeNone)
		t.mouseMode = mode
	}
}

// mouseBackLocked ends the hold on mouse reports that a raw console's keyboard
// or a suspend put, reporting as asked. Caller MUST hold mu.
func (t *termImpl) mouseBackLocked() {
	t.consoleRaw = false
	if mode := t.mouseMode; mode != MouseModeNone && !t.finalized {
		t.mouseMode = MouseModeNone
		t.setMouseModeLocked(mode)
	}
}

// idleLocked waits, mu released meanwhile, until the terminal has taken all
// that is queued, or for timeout; it returns with mu held, and whether the
// queue emptied. Caller MUST hold mu.
func (t *termImpl) idleLocked(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for len(t.queued) > 0 || t.writeSince.Load() != 0 {
		left := time.Until(deadline)
		if left <= 0 || t.finalized {
			return false
		}
		t.mu.Unlock()
		select {
		case <-t.drained:
		case <-time.After(left):
		}
		t.mu.Lock()
	}
	return true
}

// closer is a backend whose terminal the system closes by signal: the signals
// that say so, and die, which ends the program as one of them would have
type closer interface {
	closeSignals() []os.Signal
	die(sig os.Signal)
}

// SetSignalMode has the signals that close the terminal taken, or left
func (t *termImpl) SetSignalMode(on bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.signals = on
	t.takeSignalsLocked()
	return nil
}

// takeSignalsLocked takes the closing signals from Init to Fini's end while the
// signal mode is on, and gives them back otherwise; one the program was started
// ignoring, as under nohup, stays ignored. Caller MUST hold mu.
func (t *termImpl) takeSignalsLocked() {
	c, ok := t.backend.(closer)
	if !ok {
		return
	}
	if !t.signals || !t.initialized || t.finalized {
		if t.sigCh != nil {
			signal.Stop(t.sigCh)
			close(t.sigCh)
			t.sigCh = nil
		}
		return
	}
	if t.sigCh != nil {
		return
	}
	var sigs []os.Signal
	for _, s := range c.closeSignals() {
		if !signal.Ignored(s) {
			sigs = append(sigs, s)
		}
	}
	if len(sigs) == 0 {
		return
	}
	t.sigCh = make(chan os.Signal, 1)
	signal.Notify(t.sigCh, sigs...)
	go t.closeLoop(c, t.sigCh)
}

// closeLoop posts an EventClosed for a closing signal, and for one that finds
// that event unread resets the terminal and has the program die of it: a
// program that polls is told, and one that does not is still ended
func (t *termImpl) closeLoop(c closer, sigs <-chan os.Signal) {
	for sig := range sigs {
		select {
		case t.closeCh <- struct{}{}:
		default:
			EmergencyReset(writerAdapter{t.backend})
			c.die(sig)
		}
	}
}

// SetKeyReport hands the ask to the input reader, which answers it
func (t *termImpl) SetKeyReport(report KeyReport, allow KeySource) error {
	if report&^(KeyReportReleases|KeyReportFull) != 0 {
		return fmt.Errorf("terminal: unknown key report %d", report)
	}
	t.mu.Lock()
	ready := t.initialized && !t.finalized
	t.mu.Unlock()
	if ready {
		t.input.askKeys(report, allow)
	}
	return nil
}

// modeSet is the modes a Terminal sets past those every one has (bitmask), for what
// gives the terminal back without it: EmergencyReset and the guard
type modeSet uint32

const (
	modeLink  modeSet = 1 << iota // a frame cut short may leave one open
	modeMouse                     // any pointer report
	modePaste
	modeFocus
	modeKeys  // the key protocol's flags, pushed
	modeTitle // over the one the terminal keeps
	modeShape // the cursor's, and its color
	modeColor
	modeSchemes // changes of the terminal's own colors told of
)

// modesOff is what turns each mode off, by its bit
var modesOff = [...][]byte{
	oscLinkEnd,
	slices.Concat(csiMouseMotionOff, csiMouseDragOff, csiMouseClickOff, csiMouseSGROff),
	csiPasteOff,
	csiFocusOff,
	csiKeyPop,
	csiTitlePop,
	appendCursorShape(nil, CursorDefault),
	oscCursorOwn,
	csiSchemesOff,
}

// appendModesOff appends what turns the modes in m off and shows the cursor. A frame
// cut short would hold back what follows until the terminal times out, and could leave
// a scroll margin set: both end first.
func appendModesOff(b []byte, m modeSet) []byte {
	b = append(append(b, csiSyncEnd...), csiMarginReset...)
	for i, off := range modesOff {
		if m&(1<<i) != 0 {
			b = append(b, off...)
		}
	}
	return append(b, csiCursorShow...)
}

// appendScreenOff appends what gives the main screen back
func appendScreenOff(b []byte) []byte {
	return append(append(append(b, csiAltScreenExit...), csiSGR0...), csiAutoWrapOn...)
}

// EmergencyReset restores the terminal where Fini cannot be called, as in a
// panic's recovery: the screen and its modes, and the tty's mode as Init found
// it. Given a redirected stdout, it writes to the controlling terminal instead.
// In a browser it does nothing: a page keeps no terminal state.
func EmergencyReset(w io.Writer) {
	if runtime.GOOS == "js" {
		return
	}
	// A console keyboard left raw types nothing a player can use
	restoreConsoleKeys()
	restoreStderr()

	if f, ok := w.(*os.File); ok && !term.IsTerminal(int(f.Fd())) {
		if tty := controllingTTY(); tty != nil {
			defer tty.Close()
			w = tty
		}
	}

	m := modeMouse | modePaste | modeFocus
	for mode, set := range map[modeSet]*atomic.Bool{modeLink: &linked, modeKeys: &keyProtoPushed, modeTitle: &titlePushed, modeShape: &cursorShaped, modeColor: &cursorColored, modeSchemes: &schemesOn} {
		if set.Load() {
			m |= mode
		}
	}
	w.Write(appendScreenOff(appendModesOff(nil, m)))

	// Flush if it's a file
	if f, ok := w.(*os.File); ok {
		f.Sync()
	}

	// The sequences restore no termios: the mode Init found, best-effort
	resetTerminalMode()
	disarmGuard()
}

// crashed is deferred by each goroutine of the package's own: it resets the
// terminal as the goroutine panics and lets the panic go on, so the program
// dies as any panic ends it, on a screen that shows why
func crashed(b Backend) {
	if p := recover(); p != nil {
		EmergencyReset(writerAdapter{b})
		panic(p)
	}
}
