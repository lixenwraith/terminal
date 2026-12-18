// Command lxt-play is the reference the C ABI's programs are played against: a
// small game beside a panel of what the Terminal reports, over the root package
// with PollEvent on a goroutine. ../README.md has the keys and the checklist.
package main

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

const (
	panelW = 46  // the panel's columns, the gap before it among them
	shown  = 12  // event lines shown
	kept   = 200 // event lines kept for the wheel to scroll back to
	q      = 16  // positions are in sixteenths of a cell
	stepX  = 8   // a held key's step a frame, across
	stepY  = 4   // and down, a cell being about twice as tall as wide
	dots   = 5
	foes   = 4
)

var (
	bg     = color.RGB{R: 16, G: 18, B: 24}
	text   = color.RGB{R: 205, G: 210, B: 220}
	dim    = color.RGB{R: 120, G: 128, B: 145}
	head   = color.RGB{R: 255, G: 200, B: 90}
	edge   = color.RGB{R: 90, G: 100, B: 130}
	player = color.RGB{R: 255, G: 220, B: 80}
	dot    = color.RGB{R: 90, G: 220, B: 130}
	foe    = color.RGB{R: 240, G: 90, B: 90}
	mark   = color.RGB{R: 110, G: 170, B: 255}
	pal    = color.RGB{R: 196} // a palette index, with AttrFg256

	foeSpeed     = [foes]int{2, -3, 4, -1}
	mouseNames   = []string{"none", "click", "drag", "motion"}
	click, drag  = terminal.MouseModeClick, terminal.MouseModeClick | terminal.MouseModeDrag
	mouseModes   = []terminal.MouseMode{terminal.MouseModeNone, click, drag, drag | terminal.MouseModeMotion}
	colorNames   = []string{"256", "truecolor", "16", "none"}
	buttons      = strings.Fields("none left middle right wheel_up wheel_down back forward wheel_left wheel_right")
	mouseActions = []string{"none", "press", "release", "move", "drag"}
	keyActions   = []string{"press", "repeat", "release"}
	sources      = []string{"none", "console", "protocol", "?", "host"}
	testRunes    = []rune{0x41, 0x253C, 0x4E2D, 0x1F600, 0x301, 0x7}
	samples      = []struct {
		name  string
		attrs terminal.Attr
	}{{"bold", terminal.AttrBold}, {"dim", terminal.AttrDim}, {"ital", terminal.AttrItalic},
		{"undr", terminal.AttrUnderline}, {"blnk", terminal.AttrBlink}, {"rvrs", terminal.AttrReverse},
		{"p196", terminal.AttrFg256}, {"dflt", terminal.AttrFgDefault | terminal.AttrBgDefault}}
)

// name is table[i], "?" past its end
func name[T ~uint8 | ~uint16](table []string, i T) string {
	if int(i) < len(table) {
		return table[i]
	}
	return "?"
}

func pick[T any](c bool, a, b T) T {
	if c {
		return a
	}
	return b
}

type play struct {
	term       terminal.Terminal
	cols, rows int
	cells      []terminal.Cell
	quit       bool
	px, py     int          // the player, in sixteenths
	held       uint         // movement keys held down, a bit each
	releases   bool         // the terminal reports releases
	dots       [dots][2]int // at 0, off the field, until a resize places them
	foes       [foes][2]int // a foe's x is in sixteenths
	mark       [2]int
	score      int
	hits       int
	want       bool
	mouse      int
	paste      bool
	focus      bool
	cursor     bool
	runes      bool
	resizes    int
	keys       string
	err        string
	focused    string
	frames     int
	secFrames  int
	stressN    int
	fps        int
	second     time.Time
	stressTill time.Time
	blocked    time.Duration
	peak       time.Duration
	peakNow    time.Duration
	phase      uint
	rng        uint32
	lines      []string
	scroll     int
}

func (p *play) rnd(n int) int {
	p.rng ^= p.rng << 13
	p.rng ^= p.rng >> 17
	p.rng ^= p.rng << 5
	return int(p.rng % uint32(n))
}

func (p *play) addLine(s string) {
	if len(p.lines) == kept {
		p.lines = append(p.lines[:0], p.lines[1:]...)
	}
	p.lines = append(p.lines, s)
	if p.scroll > 0 && p.scroll < len(p.lines)-shown {
		p.scroll++ // a view scrolled back stays on its lines
	}
}

func (p *play) note(format string, args ...any) { p.addLine("* " + fmt.Sprintf(format, args...)) }

// check notes a call that failed, with why
func (p *play) check(err error, call string) bool {
	if err != nil {
		p.note("%s: %v", call, err)
	}
	return err == nil
}

func keyName(ev terminal.Event) string {
	switch {
	case ev.Key == terminal.KeyRune && ev.Rune >= 0x20 && ev.Rune < 0x7f:
		return fmt.Sprintf("rune '%c'", ev.Rune)
	case ev.Key == terminal.KeyRune:
		return fmt.Sprintf("rune U+%04X", ev.Rune)
	case ev.Key == terminal.KeyNone:
		return "none"
	}
	return cmp.Or(terminal.KeyName(ev.Key), "?")
}

func mods(m terminal.Modifier) string {
	bit := func(b terminal.Modifier, c byte) byte { return pick(m&b != 0, c, '-') }
	return string([]byte{bit(terminal.ModCtrl, 'C'), bit(terminal.ModAlt, 'A'), bit(terminal.ModShift, 'S')})
}

// describe writes every field an event carries in one line
func describe(ev terminal.Event) string {
	switch ev.Type {
	case terminal.EventKey:
		return fmt.Sprintf("key %s %s %s%s", keyName(ev), mods(ev.Modifiers), name(keyActions, ev.Action), pick(ev.Lost, " lost", ""))
	case terminal.EventMouse:
		return fmt.Sprintf("mouse %d,%d %s %s %s%s", ev.MouseX, ev.MouseY, name(buttons, ev.MouseBtn),
			name(mouseActions, ev.MouseAction), mods(ev.Modifiers), pick(ev.Touch, " touch", ""))
	case terminal.EventResize:
		return fmt.Sprintf("resize %dx%d", ev.Width, ev.Height)
	case terminal.EventPaste:
		first := []byte(ev.Text[:min(20, len(ev.Text))])
		for i, b := range first {
			first[i] = pick(b >= 0x20 && b < 0x7f, b, '.')
		}
		return fmt.Sprintf("paste %d \"%s\"", len(ev.Text), first)
	case terminal.EventFocus:
		return "focus " + pick(ev.Focused, "in", "out")
	case terminal.EventKeyReport:
		return fmt.Sprintf("report %s %s", pick(ev.Report == terminal.KeyReportReleases, "releases", "presses"), name(sources, ev.Source))
	case terminal.EventError:
		return fmt.Sprintf("error %v", ev.Err)
	case terminal.EventClosed:
		return "closed"
	}
	return fmt.Sprintf("event %d", ev.Type)
}

func (p *play) fieldW() int          { return p.cols - panelW }
func (p *play) playable() bool       { return p.fieldW() >= 8 && p.rows >= 6 }
func (p *play) inside(x, y int) bool { return x >= 1 && x <= p.fieldW()-2 && y >= 1 && y <= p.rows-2 }

func (p *play) clampPlayer() {
	p.px = max(q, min(p.px, (p.fieldW()-2)*q+q-1))
	p.py = max(q, min(p.py, (p.rows-2)*q+q-1))
}

func (p *play) placeDot(i int) {
	for range 100 {
		x, y := 1+p.rnd(p.fieldW()-2), 1+p.rnd(p.rows-2)
		taken := x == p.px/q && y == p.py/q
		for j := range p.dots {
			taken = taken || j != i && p.dots[j] == [2]int{x, y}
		}
		if !taken {
			p.dots[i] = [2]int{x, y}
			return
		}
	}
}

// spawnFoe starts foe i on a row, at the edge it enters from or anywhere
func (p *play) spawnFoe(i int, edge bool) {
	w := p.fieldW() - 2
	p.foes[i][1] = 1 + p.rnd(p.rows-2)
	switch {
	case edge && foeSpeed[i] > 0:
		p.foes[i][0] = q
	case edge:
		p.foes[i][0] = w*q + q - 1
	default:
		p.foes[i][0] = (1 + p.rnd(w)) * q
	}
}

// resize takes the new size and puts what the field lost back inside it
func (p *play) resize(cols, rows int) {
	p.cols, p.rows = cols, rows
	p.cells = slices.Grow(p.cells[:0], max(cols, 1)*max(rows, 1))[:max(cols, 1)*max(rows, 1)]
	if !p.playable() {
		return
	}
	p.clampPlayer()
	for i, d := range p.dots {
		if !p.inside(d[0], d[1]) {
			p.placeDot(i)
		}
	}
	for i, f := range p.foes {
		if !p.inside(f[0]/q, f[1]) {
			p.spawnFoe(i, false)
		}
	}
}

// step moves the player by the keys in held: up 0x11, down 0x22, left 0x44, right 0x88
func (p *play) step(held uint, sx, sy int) {
	if !p.playable() {
		return
	}
	on := func(bits uint) int { return pick(held&bits != 0, 1, 0) }
	p.px += (on(0x88) - on(0x44)) * sx
	p.py += (on(0x22) - on(0x11)) * sy
	p.clampPlayer()
}

// moveBit is a movement key's bit: the arrows up, down, left and right, then w, s, a and d
func moveBit(ev terminal.Event) int {
	if ev.Key >= terminal.KeyUp && ev.Key <= terminal.KeyRight {
		return int(ev.Key - terminal.KeyUp)
	}
	if i := strings.IndexRune("wsad", ev.Rune); ev.Key == terminal.KeyRune && i >= 0 {
		return 4 + i
	}
	return -1
}

func (p *play) command(ev terminal.Event) {
	c := pick(ev.Key == terminal.KeyRune, ev.Rune, 0)
	p.quit = p.quit || ev.Key == terminal.KeyEscape || c == 'q'
	switch {
	case ev.Key == terminal.KeyCtrlZ || c == 'z':
		if p.check(p.term.Suspend(), "suspend") {
			p.note("suspend: back")
		}
	case c == 'r':
		p.want = !p.want
		p.keys = "asking for " + pick(p.want, "releases", "presses")
		if p.want {
			p.check(p.term.SetKeyReport(terminal.KeyReportReleases, terminal.KeySourceConsole|terminal.KeySourceProtocol), "set_key_report")
		} else {
			p.check(p.term.SetKeyReport(terminal.KeyReportPresses, 0), "set_key_report")
		}
	case c == 'm':
		p.mouse = (p.mouse + 1) % 4
		p.check(p.term.SetMouseMode(mouseModes[p.mouse]), "set_mouse")
	case c == 'v':
		p.paste = !p.paste
		p.check(p.term.SetPasteMode(p.paste), "set_paste")
	case c == 'f':
		p.focus, p.focused = !p.focus, pick(!p.focus, "on", "off")
		p.check(p.term.SetFocusMode(p.focus), "set_focus")
	case c == 'c':
		p.cursor = !p.cursor
		p.term.SetCursorVisible(p.cursor)
	case c == 'S':
		p.term.Sync()
	case c == 't':
		p.stressTill = time.Now().Add(3 * time.Second)
	case c == 'u':
		p.runes = !p.runes
	case c == 'e':
		terminal.EmergencyReset(os.Stdout)
		os.Exit(3) // no Fini
	case c == 'k':
		p.note("fork: none in Go")
	}
}

// handle logs an event, a wheel step only at the log's end, and acts on it
func (p *play) handle(ev terminal.Event) {
	wheel := ev.Type == terminal.EventMouse && (ev.MouseBtn == terminal.MouseBtnWheelUp || ev.MouseBtn == terminal.MouseBtnWheelDown)
	if !wheel || p.scroll == 0 {
		p.addLine(describe(ev))
	}
	switch ev.Type {
	case terminal.EventResize:
		p.resizes++
		p.resize(ev.Width, ev.Height)
	case terminal.EventKeyReport:
		p.releases, p.held = ev.Report == terminal.KeyReportReleases, 0
		p.keys = pick(p.releases, "releases", "presses") + pick(ev.Source != 0, " from "+name(sources, ev.Source), "")
	case terminal.EventFocus:
		p.focused = pick(ev.Focused, "in", "out")
	case terminal.EventMouse:
		// The wheel scrolls one line a step, from the end past its own line
		if ev.MouseBtn == terminal.MouseBtnWheelUp {
			p.scroll = min(p.scroll+1+pick(p.scroll == 0, 1, 0), max(len(p.lines)-shown, 0))
		}
		if ev.MouseBtn == terminal.MouseBtnWheelDown && p.scroll > 0 {
			p.scroll--
		}
		pressed := ev.MouseAction == terminal.MouseActionPress || ev.MouseAction == terminal.MouseActionDrag
		if pressed && ev.MouseBtn >= terminal.MouseBtnLeft && ev.MouseBtn <= terminal.MouseBtnRight && p.inside(ev.MouseX, ev.MouseY) {
			p.mark = [2]int{ev.MouseX, ev.MouseY}
		}
	case terminal.EventError:
		p.err, p.quit = fmt.Sprint(ev.Err), true
	case terminal.EventClosed:
		p.quit = true
	case terminal.EventKey:
		switch bit := moveBit(ev); {
		case bit < 0 && ev.Action == terminal.KeyPress:
			p.command(ev)
		case bit >= 0 && p.releases && ev.Action == terminal.KeyPress:
			p.held |= 1 << bit
		case bit >= 0 && p.releases && ev.Action == terminal.KeyRelease:
			p.held &^= 1 << bit
		case bit >= 0 && !p.releases && ev.Action != terminal.KeyRelease:
			p.step(1<<bit, q, q)
		}
	}
}

// update moves what moves a frame: the keys held, the foes, and what touches
func (p *play) update() {
	if !p.playable() {
		return
	}
	if p.releases {
		p.step(p.held, stepX, stepY)
	}
	at := [2]int{p.px / q, p.py / q}
	for i := range p.dots {
		if p.dots[i] == at {
			p.score++
			p.placeDot(i)
		}
	}
	for i := range p.foes {
		p.foes[i][0] += foeSpeed[i]
		if !p.inside(p.foes[i][0]/q, p.foes[i][1]) {
			p.spawnFoe(i, true)
		}
		if [2]int{p.foes[i][0] / q, p.foes[i][1]} == at {
			p.score, p.hits = 0, p.hits+1
			p.spawnFoe(i, true)
		}
	}
}

func (p *play) put(x, y int, r rune, fg color.RGB, attrs terminal.Attr) {
	if x >= 0 && y >= 0 && x < p.cols && y < p.rows {
		c := &p.cells[y*p.cols+x]
		c.Rune, c.Fg, c.Attrs = r, fg, attrs
	}
}

// text draws ASCII, anything else as '?', and returns the column after it
func (p *play) text(x, y int, s string, fg color.RGB, attrs terminal.Attr) int {
	for i := range len(s) {
		p.put(x+i, y, pick(s[i] >= 0x20 && s[i] < 0x7f, rune(s[i]), '?'), fg, attrs)
	}
	return x + len(s)
}

func tri(v uint) uint8 { return uint8(pick(v&511 < 256, v&511, 511-v&511)) }

func (p *play) draw(stress bool) {
	for i := range p.cells {
		x, y := uint(i%max(p.cols, 1)), uint(i/max(p.cols, 1))
		p.cells[i] = terminal.Cell{Rune: ' ', Fg: text, Bg: bg}
		if stress { // every cell another color each frame
			p.cells[i].Bg = color.RGB{R: tri(x*4 + p.phase*6), G: tri(y*8+p.phase*4) / 3, B: 40 + tri((x+y)*3+p.phase*2)/4}
		}
	}
	w, x := p.fieldW(), max(p.fieldW(), 0)+1
	if p.playable() {
		for y := range p.rows {
			l, m, r := '│', ' ', '│'
			switch y {
			case 0:
				l, m, r = '┌', '─', '┐'
			case p.rows - 1:
				l, m, r = '└', '─', '┘'
			}
			for i := range w {
				p.put(i, y, pick(i == 0, l, pick(i == w-1, r, m)), edge, 0)
			}
		}
		for _, d := range p.dots {
			p.put(d[0], d[1], '•', dot, 0)
		}
		for _, f := range p.foes {
			p.put(f[0]/q, f[1], '■', foe, 0)
		}
		if p.inside(p.mark[0], p.mark[1]) {
			p.put(p.mark[0], p.mark[1], '+', mark, terminal.AttrBold)
		}
		p.put(p.px/q, p.py/q, '@', player, terminal.AttrBold)
	}

	p.text(x, 0, "lxt-play Go", head, terminal.AttrBold)
	for i, line := range []string{
		fmt.Sprintf("size %dx%d  color %s", p.cols, p.rows, name(colorNames, p.term.ColorMode())),
		"keys " + p.keys,
		fmt.Sprintf("mouse %s  paste %s  focus %s", mouseNames[p.mouse], pick(p.paste, "on", "off"), p.focused),
		fmt.Sprintf("fps %d  flushed %d%s", p.fps, p.frames, pick(stress, "  stress", "")),
		fmt.Sprintf("blocked %.1f ms  peak %.1f ms", float64(p.blocked)/1e6, float64(p.peak)/1e6),
		fmt.Sprintf("resizes %d  hook calls n/a", p.resizes),
		fmt.Sprintf("score %d  hits %d  cursor %s", p.score, p.hits, pick(p.cursor, "on", "off")),
		pick(p.scroll > 0, fmt.Sprintf("events back %d", p.scroll), "events"),
	} {
		p.text(x, 1+i, line, pick(i == 7, head, text), 0)
	}
	for i := range shown {
		if age := p.scroll + shown - 1 - i; age < len(p.lines) {
			p.text(x, 9+i, p.lines[len(p.lines)-1-age], text, 0)
		}
	}
	if p.runes {
		end := p.text(x, 21, "runes", text, 0)
		for _, r := range testRunes {
			end = p.text(end, 21, fmt.Sprintf(" %X:", r), text, 0)
			p.put(end, 21, terminal.CellRune(r), text, terminal.AttrReverse)
			end++
		}
		end = p.text(x, 22, "attrs", text, 0)
		for _, s := range samples {
			end = p.text(p.text(end, 22, " ", text, 0), 22, s.name, pick(s.attrs&terminal.AttrFg256 != 0, pal, text), s.attrs)
		}
	} else {
		p.text(x, 21, "q quit  r keys  m mouse  v paste  f focus", dim, 0)
		p.text(x, 22, "c cursor  S sync  t stress  z suspend", dim, 0)
	}
	p.text(x, 23, "u runes  e crash  k fork  arrows/wasd", dim, 0)
}

// frame moves the game a frame, draws it and hands it over, and keeps the counts
func (p *play) frame(now time.Time, stress bool) {
	p.update()
	p.draw(stress)
	p.term.Flush(p.cells, p.cols, p.rows)
	if p.cursor && p.playable() {
		p.term.MoveCursor(p.px/q, p.py/q)
	}
	p.frames, p.secFrames = p.frames+1, p.secFrames+1
	p.blocked = p.term.Blocked()
	p.peakNow = max(p.peakNow, p.blocked)
	if elapsed := now.Sub(p.second); elapsed >= time.Second {
		p.fps = int(int64(p.secFrames) * int64(time.Second) / int64(elapsed))
		p.peak, p.peakNow, p.secFrames, p.second = p.peakNow, 0, 0, now
	}
	if stress {
		p.stressN, p.phase = p.stressN+1, p.phase+1
	} else if p.stressN > 0 {
		p.note("stress: %d frames in 3 s", p.stressN)
		p.stressN = 0
	}
}

func main() {
	modeFlag := flag.String("mode", "detect", "color mode: detect, 256, true, 16 or none")
	fps := flag.Int("fps", 60, "frames a second")
	flag.Usage = func() { fmt.Fprintln(os.Stderr, "usage: lxt-play [--mode=detect|256|true|16|none] [--fps=N]") }
	flag.Parse()
	mode := slices.Index([]string{"detect", "256", "true", "16", "none"}, *modeFlag) - 1 // ColorMode's values after detect
	if mode < -1 || *fps < 1 || *fps > 1000 || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	var modes []terminal.ColorMode // none to detect
	if mode >= 0 {
		modes = append(modes, terminal.ColorMode(mode))
	}
	term := terminal.New(modes...)
	defer func() { // the terminal back before a panic prints
		if r := recover(); r != nil {
			terminal.EmergencyReset(os.Stdout)
			panic(r)
		}
	}()
	if err := term.Init(); err != nil {
		fmt.Fprintln(os.Stderr, "lxt-play:", err)
		os.Exit(1)
	}
	cols, rows := term.Size()
	p := &play{term: term, keys: "presses", focused: "off", rng: 0x9E3779B9, second: time.Now()}
	p.px, p.py = (cols-panelW)/2*q, rows/2*q
	p.resize(cols, rows)

	events := make(chan terminal.Event, 256)
	go func() {
		for {
			ev := term.PollEvent()
			events <- ev
			if ev.Type == terminal.EventClosed {
				return
			}
		}
	}()
	period := time.Second / time.Duration(*fps)
	next, timer := time.Now(), time.NewTimer(0)
	for !p.quit {
		now := time.Now()
		stress := now.Before(p.stressTill)
		if wait := next.Sub(now); !stress && wait > 0 {
			timer.Reset(wait) // wait for events until the frame is due
			select {
			case ev := <-events:
				p.handle(ev)
			case <-timer.C:
			}
		}
		for drained := false; !drained && !p.quit; {
			select {
			case ev := <-events:
				p.handle(ev)
			default:
				drained = true
			}
		}
		if now = time.Now(); !p.quit && (stress || !now.Before(next)) {
			p.frame(now, stress)
			next = pick(!stress && next.Add(period).After(now), next.Add(period), now.Add(period))
		}
	}

	term.Fini()
	fmt.Printf("lxt-play Go: %d frames, %d resizes, no resize hook\n", p.frames, p.resizes)
	if p.err != "" {
		fmt.Fprintln(os.Stderr, "lxt-play:", p.err)
		os.Exit(1)
	}
}
