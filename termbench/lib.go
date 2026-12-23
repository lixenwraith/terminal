package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/gdamore/tcell/v3"
	tcolor "github.com/gdamore/tcell/v3/color"
	"github.com/gdamore/tcell/v3/tty"
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// A sink encodes a scene's frames headless and counts the bytes it would send. It
// is made for one scene and builds every frame in its library's own form then, so
// no library's frame time holds a conversion from the module's cells
type sink interface {
	// frame encodes frame i, changed saying whether it differs from the last one
	frame(i int, changed bool) (caller time.Duration)
	bytes() uint64
	close()
}

func newSink(lib string, s *scene, mode terminal.ColorMode) (sink, error) {
	switch lib {
	case "terminal":
		return newTermSink(s, mode)
	case "tcell", "tcell-full":
		return newTcellSink(s, mode, lib == "tcell-full")
	case "bubbletea":
		return newTeaSink(s, mode)
	}
	return nil, fmt.Errorf("unknown lib %q", lib)
}

// --- the terminal module, over a backend that drops what it is given ---

type nullBackend struct {
	w, h   int
	n      atomic.Uint64
	writes atomic.Uint64
	wake   chan struct{}
}

func (b *nullBackend) Init() error                     { return nil }
func (b *nullBackend) Fini()                           {}
func (b *nullBackend) Size() (int, int)                { return b.w, b.h }
func (b *nullBackend) SetResizeHandler(func(int, int)) {}
func (b *nullBackend) Write(p []byte) error {
	b.n.Add(uint64(len(p)))
	b.writes.Add(1)
	return nil
}
func (b *nullBackend) Read(wait time.Duration) ([]byte, error) {
	var passed <-chan time.Time
	if wait >= 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		passed = t.C
	}
	select {
	case <-b.wake:
	case <-passed:
	}
	return nil, nil
}

func (b *nullBackend) Wake() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

type termSink struct {
	b      *nullBackend
	t      terminal.Terminal
	frames [][]terminal.Cell
	extras [][][]terminal.Extra // nil for a scene with none
}

func newTermSink(s *scene, mode terminal.ColorMode) (*termSink, error) {
	b := &nullBackend{w: s.w, h: s.h, wake: make(chan struct{}, 1)}
	t := terminal.NewWithBackend(b, mode)
	if err := t.Init(); err != nil {
		return nil, err
	}
	name(t, s)
	return &termSink{b: b, t: t, frames: s.frames, extras: s.extras}, nil
}

// name has t name the numbers in s's frames
func name(t terminal.Terminal, s *scene) {
	for n, runes := range s.clusters {
		t.SetCluster(n, runes)
	}
	for n, uri := range s.links {
		t.SetLink(n, uri)
	}
}

// frame flushes and, as a frame that changed a cell always writes, waits for the
// writer goroutine to take it, so every frame is encoded and none is held
func (s *termSink) frame(i int, changed bool) time.Duration {
	w0 := s.b.writes.Load()
	t0 := time.Now()
	if s.extras == nil {
		s.t.Flush(s.frames[i], s.b.w, s.b.h)
	} else {
		s.t.FlushExtras(s.frames[i], s.extras[i], s.b.w, s.b.h)
	}
	d := time.Since(t0)
	if changed {
		for deadline := time.Now().Add(time.Second); s.b.writes.Load() == w0 && time.Now().Before(deadline); {
			runtime.Gosched()
		}
	}
	return d
}

func (s *termSink) bytes() uint64 { return s.b.n.Load() }
func (s *termSink) close()        { s.t.Fini() }

// --- tcell, over a tty that drops what it is given ---

type nullTty struct {
	w, h int
	n    atomic.Uint64
	stop chan struct{}
	once sync.Once
}

func (t *nullTty) Start() error             { return nil }
func (t *nullTty) Stop() error              { return nil }
func (t *nullTty) Close() error             { return nil }
func (t *nullTty) NotifyResize(chan<- bool) {}
func (t *nullTty) Drain() error {
	t.once.Do(func() { close(t.stop) })
	return nil
}
func (t *nullTty) WindowSize() (tty.WindowSize, error) {
	return tty.WindowSize{Width: t.w, Height: t.h}, nil
}
func (t *nullTty) Read([]byte) (int, error) {
	<-t.stop
	return 0, io.EOF
}
func (t *nullTty) Write(p []byte) (int, error) {
	t.n.Add(uint64(len(p)))
	return len(p), nil
}

type tcellSink struct {
	tty  *nullTty
	s    tcell.Screen
	w, h int
	// frames hold each cell as an index into cells, the scene's distinct ones:
	// frames of strings and styles would be pointers the collector scans on every
	// cycle tcell's own garbage starts
	cells  []tcellCell
	frames [][]uint32
	// text holds a frame's rows that are ASCII throughout as strings, a byte a
	// cell, and "" for any other row
	text [][]string
	prev []uint32
	full bool
}

// newTcellSink builds tcell's screen as it runs on xterm-256color with the mode's
// colors; a tty that answers nothing has no capabilities to negotiate
func newTcellSink(s *scene, mode terminal.ColorMode, full bool) (*tcellSink, error) {
	colors, err := tcellColors(mode)
	if err != nil {
		return nil, err
	}
	// tcell takes its charset from the locale
	os.Setenv("LC_ALL", "C.UTF-8")
	tty := &nullTty{w: s.w, h: s.h, stop: make(chan struct{})}
	sc, err := tcell.NewTerminfoScreenFromTty(tty, colors, tcell.OptTerm("xterm-256color"), tcell.OptNegotiation(false))
	if err != nil {
		return nil, err
	}
	if err := sc.Init(); err != nil {
		return nil, err
	}
	k := &tcellSink{tty: tty, s: sc, w: s.w, h: s.h, prev: make([]uint32, s.w*s.h), full: full}
	for i := range k.prev {
		k.prev[i] = math.MaxUint32
	}
	put, seen := newTcellPutter(0, 0), map[terminal.Cell]uint32{}
	row := make([]byte, 0, s.w)
	for _, f := range s.frames {
		idx, text := make([]uint32, len(f)), make([]string, s.h)
		for i, c := range f {
			j, ok := seen[c]
			if !ok {
				j = uint32(len(k.cells))
				seen[c] = j
				k.cells = append(k.cells, tcellCell{put.str(c.Rune), tcellStyle(c)})
			}
			idx[i] = j
		}
		for y := range text {
			b := row[:0]
			for _, j := range idx[y*s.w : (y+1)*s.w] {
				// One byte is an ASCII rune
				if str := k.cells[j].str; len(str) == 1 {
					b = append(b, str[0])
				}
			}
			if len(b) == s.w {
				text[y] = string(b)
			}
		}
		k.frames, k.text = append(k.frames, idx), append(k.text, text)
	}
	return k, nil
}

// frame Puts as a game would: each cell that changed since the last frame, or
// every cell when full, and a run of them in one style on a row of text as the
// string it is, the way text is drawn with tcell
func (s *tcellSink) frame(i int, _ bool) time.Duration {
	t0 := time.Now()
	for y := range s.h {
		f, was := s.frames[i][y*s.w:(y+1)*s.w], s.prev[y*s.w:(y+1)*s.w]
		if !s.full && slices.Equal(f, was) {
			continue
		}
		text := s.text[i][y]
		for x := 0; x < s.w; x++ {
			if !s.full && f[x] == was[x] {
				continue
			}
			c, n := &s.cells[f[x]], 1
			for text != "" && x+n < s.w && (s.full || f[x+n] != was[x+n]) && s.cells[f[x+n]].style == c.style {
				n++
			}
			if n > 1 {
				s.s.PutStrStyled(x, y, text[x:x+n], c.style)
			} else {
				s.s.Put(x, y, c.str, c.style)
			}
			x += n - 1
		}
		copy(was, f)
	}
	s.s.Show()
	return time.Since(t0)
}

func (s *tcellSink) bytes() uint64 { return s.tty.n.Load() }
func (s *tcellSink) close()        { s.s.Fini() }

// tcellColors is the color count that gives tcell the mode
func tcellColors(mode terminal.ColorMode) (tcell.OptColors, error) {
	switch mode {
	case terminal.ColorModeTrueColor:
		return 1 << 24, nil
	case terminal.ColorMode256:
		return 256, nil
	}
	return 0, fmt.Errorf("tcell: mode %d not run", mode)
}

// tcellCell is a cell as Put takes it
type tcellCell struct {
	str   string
	style tcell.Style
}

// tcellPutter ports a live []Cell frame to tcell: Put for each cell that changed
// since the last frame, runes as cached strings
type tcellPutter struct {
	w, h  int
	prev  []terminal.Cell
	first bool
	strs  map[rune]string
}

var asciiStr = func() (t [128]string) {
	for i := range t {
		t[i] = string(rune(i))
	}
	return t
}()

func newTcellPutter(w, h int) tcellPutter {
	return tcellPutter{w: w, h: h, prev: make([]terminal.Cell, w*h), first: true, strs: map[rune]string{}}
}

func (p *tcellPutter) resize(w, h int) {
	p.w, p.h, p.prev, p.first = w, h, make([]terminal.Cell, w*h), true
}

func (p *tcellPutter) draw(s tcell.Screen, cells []terminal.Cell) {
	for y := range p.h {
		for x := range p.w {
			i := y*p.w + x
			c := cells[i]
			if !p.first && c == p.prev[i] {
				continue
			}
			p.prev[i] = c
			s.Put(x, y, p.str(c.Rune), tcellStyle(c))
		}
	}
	p.first = false
}

func (p *tcellPutter) str(r rune) string {
	if r >= 0 && r < 128 {
		if r < ' ' {
			return " "
		}
		return asciiStr[r]
	}
	s, ok := p.strs[r]
	if !ok {
		s = string(r)
		p.strs[r] = s
	}
	return s
}

var tcellAttrs = [...]struct {
	a   terminal.Attr
	set func(tcell.Style, bool) tcell.Style
}{
	{terminal.AttrBold, tcell.Style.Bold}, {terminal.AttrDim, tcell.Style.Dim}, {terminal.AttrItalic, tcell.Style.Italic},
	{terminal.AttrUnderline, func(s tcell.Style, on bool) tcell.Style { return s.Underline(on) }},
	{terminal.AttrBlink, tcell.Style.Blink}, {terminal.AttrReverse, tcell.Style.Reverse},
}

func tcellStyle(c terminal.Cell) tcell.Style {
	st := tcell.StyleDefault.
		Foreground(tcellColor(c.Fg, c.Attrs&terminal.AttrFg256 != 0, c.Attrs&terminal.AttrFgDefault != 0)).
		Background(tcellColor(c.Bg, c.Attrs&terminal.AttrBg256 != 0, c.Attrs&terminal.AttrBgDefault != 0))
	for _, e := range tcellAttrs {
		if c.Attrs&e.a != 0 {
			st = e.set(st, true)
		}
	}
	return st
}

func tcellColor(c color.RGB, palette, deflt bool) tcolor.Color {
	switch {
	case deflt:
		return tcolor.Default
	case palette:
		return tcolor.PaletteColor(int(c.R))
	}
	return tcolor.NewRGBColor(int32(c.R), int32(c.G), int32(c.B))
}

// --- Bubble Tea, a program whose view is the frame as a styled string ---

// teaFrameMsg carries a frame to the program's model
type teaFrameMsg string

// teaModel holds the frame for View; live is nil headless
type teaModel struct {
	content string
	live    *teaScreen
}

func (m *teaModel) Init() tea.Cmd { return nil }

func (m *teaModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if f, ok := msg.(teaFrameMsg); ok {
		m.content = string(f)
	} else if m.live != nil {
		m.live.took(msg)
	}
	return m, nil
}

func (m *teaModel) View() tea.View {
	v := tea.NewView(m.content)
	v.AltScreen = true
	if m.live != nil && m.live.wantMouse.Load() {
		v.MouseMode = tea.MouseModeAllMotion
	}
	return v
}

// teaFPS is the most frames a second Bubble Tea's renderer draws
const teaFPS = 120

func teaProfile(mode terminal.ColorMode) colorprofile.Profile {
	switch mode {
	case terminal.ColorMode256:
		return colorprofile.ANSI256
	case terminal.ColorMode16:
		return colorprofile.ANSI
	}
	return colorprofile.TrueColor
}

// teaFrame writes cells as the styled string a view holds, as a game would: an
// SGR where the style changes, each row opened with its style and closed with a
// reset, which lets the renderer redraw a changed row alone
type teaFrame struct{ buf []byte }

func (f *teaFrame) build(cells []terminal.Cell, w, h int) string {
	b := f.buf[:0]
	for y := range h {
		if y > 0 {
			b = append(b, '\n')
		}
		var last terminal.Cell
		for x, c := range cells[y*w : (y+1)*w] {
			if x == 0 || c.Fg != last.Fg || c.Bg != last.Bg || c.Attrs != last.Attrs {
				b, last = teaSGR(b, c), c
			}
			b = utf8.AppendRune(b, max(c.Rune, ' '))
		}
		b = append(b, "\x1b[m"...)
	}
	f.buf = b
	return string(b)
}

var teaAttrs = [...]struct {
	a   terminal.Attr
	sgr string
}{
	{terminal.AttrBold, ";1"}, {terminal.AttrDim, ";2"}, {terminal.AttrItalic, ";3"},
	{terminal.AttrUnderline, ";4"}, {terminal.AttrBlink, ";5"}, {terminal.AttrReverse, ";7"},
}

// teaSGR appends c's whole style after a reset; colors go out as the cell names
// them, and the program's color profile brings RGB down to what the mode has
func teaSGR(b []byte, c terminal.Cell) []byte {
	b = append(b, "\x1b[0"...)
	for _, e := range teaAttrs {
		if c.Attrs&e.a != 0 {
			b = append(b, e.sgr...)
		}
	}
	b = teaColor(b, ";38", c.Fg, c.Attrs&terminal.AttrFg256 != 0, c.Attrs&terminal.AttrFgDefault != 0)
	b = teaColor(b, ";48", c.Bg, c.Attrs&terminal.AttrBg256 != 0, c.Attrs&terminal.AttrBgDefault != 0)
	return append(b, 'm')
}

func teaColor(b []byte, ground string, c color.RGB, palette, deflt bool) []byte {
	switch {
	case deflt:
		return b
	case palette:
		return strconv.AppendUint(append(append(b, ground...), ";5;"...), uint64(c.R), 10)
	}
	b = strconv.AppendUint(append(append(b, ground...), ";2;"...), uint64(c.R), 10)
	b = strconv.AppendUint(append(b, ';'), uint64(c.G), 10)
	return strconv.AppendUint(append(b, ';'), uint64(c.B), 10)
}

// teaOut counts what the program writes and says when a write landed
type teaOut struct {
	n     atomic.Uint64
	wrote chan struct{}
}

func (o *teaOut) Write(p []byte) (int, error) {
	o.n.Add(uint64(len(p)))
	select {
	case o.wrote <- struct{}{}:
	default:
	}
	return len(p), nil
}

type teaSink struct {
	p    *tea.Program
	out  *teaOut
	msgs []tea.Msg
	wait *time.Timer
	done chan struct{}
}

// newTeaSink runs a program with no input, so it asks the terminal nothing, and
// the color profile the mode names
func newTeaSink(sc *scene, mode terminal.ColorMode) (*teaSink, error) {
	s := &teaSink{out: &teaOut{wrote: make(chan struct{}, 1)}, wait: time.NewTimer(time.Hour), done: make(chan struct{})}
	var f teaFrame
	for _, cells := range sc.frames {
		s.msgs = append(s.msgs, teaFrameMsg(f.build(cells, sc.w, sc.h)))
	}
	s.p = tea.NewProgram(&teaModel{}, tea.WithInput(nil), tea.WithOutput(s.out), tea.WithWindowSize(sc.w, sc.h),
		tea.WithEnvironment([]string{"TERM=xterm-256color"}), tea.WithColorProfile(teaProfile(mode)),
		tea.WithFPS(teaFPS), tea.WithoutSignalHandler())
	var err error
	go func() {
		_, err = s.p.Run()
		close(s.done)
	}()
	// The program's first write enters the alternate screen; a frame sent before
	// it would take that write for its own
	select {
	case <-s.out.wrote:
	case <-s.done:
		return nil, fmt.Errorf("bubbletea sink: program ended: %v", err)
	case <-time.After(5 * time.Second):
		s.p.Kill()
		return nil, fmt.Errorf("bubbletea sink: program wrote nothing")
	}
	return s, nil
}

// frame hands the view over and, as the renderer draws on its own clock, waits
// for the one write a changed frame makes, so every frame is drawn and none is
// dropped; the wait is idle, which is why encode counts this sink's CPU time
func (s *teaSink) frame(i int, changed bool) time.Duration {
	select {
	case <-s.out.wrote:
	default:
	}
	t0 := time.Now()
	s.p.Send(s.msgs[i])
	d := time.Since(t0)
	if changed {
		s.wait.Reset(time.Second)
		select {
		case <-s.out.wrote:
		case <-s.wait.C:
		}
		s.wait.Stop()
	}
	return d
}

func (s *teaSink) bytes() uint64 { return s.out.n.Load() }

func (s *teaSink) close() {
	s.p.Quit()
	<-s.done
}

// --- live screens: each library on its own platform backend ---

type liveEvent struct {
	text                string
	quit, resize, mouse bool
}

type screen interface {
	size() (int, int)
	mouse()
	event() (liveEvent, bool)
	// frame draws cells and returns what the call cost the loop and, for the
	// terminal module, how long the write in flight had waited when it was made
	frame(cells []terminal.Cell, w, h int) (time.Duration, time.Duration)
	fini()
}

func openScreen(lib string, mode terminal.ColorMode) (screen, error) {
	switch lib {
	case "terminal":
		t := terminal.New(mode)
		if err := t.Init(); err != nil {
			return nil, err
		}
		s := &termScreen{t: t, ev: make(chan liveEvent, 256)}
		go s.read()
		return s, nil
	case "tcell":
		colors, err := tcellColors(mode)
		if err != nil {
			return nil, err
		}
		sc, err := tcell.NewScreen(colors)
		if err != nil {
			return nil, err
		}
		if err := sc.Init(); err != nil {
			return nil, err
		}
		w, h := sc.Size()
		s := &tcellScreen{s: sc, ev: make(chan liveEvent, 256), put: newTcellPutter(w, h)}
		go s.read()
		return s, nil
	case "bubbletea":
		return openTeaScreen(mode)
	}
	return nil, fmt.Errorf("unknown lib %q", lib)
}

type termScreen struct {
	t  terminal.Terminal
	ev chan liveEvent
}

func (s *termScreen) size() (int, int) { return s.t.Size() }
func (s *termScreen) mouse() {
	s.t.SetMouseMode(terminal.MouseModeClick | terminal.MouseModeDrag | terminal.MouseModeMotion)
}
func (s *termScreen) fini() { s.t.Fini() }

func (s *termScreen) event() (liveEvent, bool) {
	select {
	case e := <-s.ev:
		return e, true
	default:
		return liveEvent{}, false
	}
}

func (s *termScreen) frame(cells []terminal.Cell, w, h int) (time.Duration, time.Duration) {
	held := s.t.Blocked()
	t0 := time.Now()
	s.t.Flush(cells, w, h)
	return time.Since(t0), held
}

func (s *termScreen) read() {
	for {
		ev := s.t.PollEvent()
		var e liveEvent
		switch ev.Type {
		case terminal.EventKey:
			e.text = fmt.Sprintf("key %s %q mod %d", terminal.KeyName(ev.Key), ev.Rune, ev.Modifiers)
			e.quit = ev.Key == terminal.KeyEscape || ev.Key == terminal.KeyCtrlC || ev.Rune == 'q'
		case terminal.EventMouse:
			e.text = fmt.Sprintf("mouse %d,%d %s %s mod %d", ev.MouseX, ev.MouseY, ev.MouseBtn, ev.MouseAction, ev.Modifiers)
			e.mouse = true
		case terminal.EventResize:
			e.text, e.resize = fmt.Sprintf("resize %dx%d", ev.Width, ev.Height), true
		case terminal.EventClosed, terminal.EventError:
			s.ev <- liveEvent{text: "input closed", quit: true}
			return
		default:
			e.text = fmt.Sprintf("event %d", ev.Type)
		}
		s.ev <- e
	}
}

type tcellScreen struct {
	s   tcell.Screen
	ev  chan liveEvent
	put tcellPutter
}

func (s *tcellScreen) size() (int, int) { return s.s.Size() }
func (s *tcellScreen) mouse()           { s.s.EnableMouse() }
func (s *tcellScreen) fini()            { s.s.Fini() }

func (s *tcellScreen) event() (liveEvent, bool) {
	select {
	case e := <-s.ev:
		return e, true
	default:
		return liveEvent{}, false
	}
}

func (s *tcellScreen) frame(cells []terminal.Cell, w, h int) (time.Duration, time.Duration) {
	if w != s.put.w || h != s.put.h {
		s.put.resize(w, h)
	}
	t0 := time.Now()
	s.put.draw(s.s, cells)
	s.s.Show()
	return time.Since(t0), 0
}

func (s *tcellScreen) read() {
	for ev := range s.s.EventQ() {
		var e liveEvent
		switch ev := ev.(type) {
		case *tcell.EventKey:
			e.text = "key " + ev.Name()
			e.quit = ev.Key() == tcell.KeyEscape || ev.Key() == tcell.KeyCtrlC || ev.Str() == "q"
		case *tcell.EventMouse:
			x, y := ev.Position()
			e.text = fmt.Sprintf("mouse %d,%d buttons %#x mod %d", x, y, ev.Buttons(), ev.Modifiers())
			e.mouse = true
		case *tcell.EventResize:
			w, h := ev.Size()
			e.text, e.resize = fmt.Sprintf("resize %dx%d", w, h), true
		case *tcell.EventError:
			s.ev <- liveEvent{text: "input error: " + ev.Error(), quit: true}
			return
		default:
			e.text = fmt.Sprintf("event %T", ev)
		}
		s.ev <- e
	}
}

// teaScreen runs a program on this terminal; its model forwards what Update is
// given, and the first window size it reports is the screen's, not a resize
type teaScreen struct {
	p         *tea.Program
	ev        chan liveEvent
	f         teaFrame
	w, h      atomic.Int32
	wantMouse atomic.Bool
	sized     bool
	ready     chan struct{}
	done      chan struct{}
}

func openTeaScreen(mode terminal.ColorMode) (screen, error) {
	s := &teaScreen{ev: make(chan liveEvent, 256), ready: make(chan struct{}), done: make(chan struct{})}
	s.p = tea.NewProgram(&teaModel{live: s}, tea.WithColorProfile(teaProfile(mode)), tea.WithFPS(teaFPS))
	var err error
	go func() {
		_, err = s.p.Run()
		close(s.done)
		s.post(liveEvent{text: "program ended", quit: true})
	}()
	select {
	case <-s.ready:
	case <-s.done:
		return nil, fmt.Errorf("bubbletea: program ended: %v", err)
	case <-time.After(5 * time.Second):
		s.p.Kill()
		return nil, fmt.Errorf("bubbletea: no window size reported")
	}
	return s, nil
}

func (s *teaScreen) size() (int, int) { return int(s.w.Load()), int(s.h.Load()) }
func (s *teaScreen) mouse()           { s.wantMouse.Store(true) }

func (s *teaScreen) fini() {
	s.p.Quit()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		s.p.Kill()
	}
}

func (s *teaScreen) event() (liveEvent, bool) {
	select {
	case e := <-s.ev:
		return e, true
	default:
		return liveEvent{}, false
	}
}

// post drops an event rather than wait: Update runs on the program's loop, which
// the frame call is waiting on
func (s *teaScreen) post(e liveEvent) {
	select {
	case s.ev <- e:
	default:
	}
}

// frame costs the loop the string and the hand-over; the program draws it later,
// on its own clock
func (s *teaScreen) frame(cells []terminal.Cell, w, h int) (time.Duration, time.Duration) {
	t0 := time.Now()
	s.p.Send(teaFrameMsg(s.f.build(cells, w, h)))
	return time.Since(t0), 0
}

// took turns a message Update was given into a live event
func (s *teaScreen) took(msg tea.Msg) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		k := msg.String()
		s.post(liveEvent{text: "key " + k, quit: k == "q" || k == "esc" || k == "ctrl+c"})
	case tea.MouseMsg:
		m := msg.Mouse()
		s.post(liveEvent{text: fmt.Sprintf("mouse %d,%d %s mod %d", m.X, m.Y, msg, m.Mod), mouse: true})
	case tea.WindowSizeMsg:
		s.w.Store(int32(msg.Width))
		s.h.Store(int32(msg.Height))
		if !s.sized {
			s.sized = true
			close(s.ready)
			return
		}
		s.post(liveEvent{text: fmt.Sprintf("resize %dx%d", msg.Width, msg.Height), resize: true})
	}
}
