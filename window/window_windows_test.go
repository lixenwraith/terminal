package window

import (
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/atlas"
	"github.com/lixenwraith/terminal/glyph"
	"golang.org/x/sys/windows"
)

var (
	procGdiFlush         = gdi32.NewProc("GdiFlush")
	procDisableGhosting  = user32.NewProc("DisableProcessWindowsGhosting")
	procSetKeyboardState = user32.NewProc("SetKeyboardState")
	procInvalidateRect   = user32.NewProc("InvalidateRect")
	procCreateCompatDC   = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection = gdi32.NewProc("CreateDIBSection")
	procDeleteDC         = gdi32.NewProc("DeleteDC")
	procDeleteObject     = gdi32.NewProc("DeleteObject")
	procBitBlt           = gdi32.NewProc("BitBlt")
)

// keyboard is what a test types on w with. hold holds the modifiers named and lets
// go of any other. down is a key going down at a scan code, the characters queued
// behind it handled after it, as the window's loop would, and up its coming up.
// posted is the keys the window has posted since last read. What opening the window
// brings is handled first: focus given and taken again would end a hold.
func keyboard(w *Window) (hold func(modifiers ...int), down func(message uint32, vk, scan uintptr, chars ...rune),
	up func(vk, scan uintptr), posted func() []terminal.Event) {
	hold = func(modifiers ...int) {
		var state [256]byte
		for _, vk := range modifiers {
			state[vk] = 0x80
		}
		procSetKeyboardState.Call(uintptr(unsafe.Pointer(&state)))
	}
	down = func(message uint32, vk, scan uintptr, chars ...rune) {
		for _, c := range chars {
			procPostMessageW.Call(w.hwnd, uintptr(message+wmChar-wmKeyDown), uintptr(c), scan<<16|1)
		}
		w.handle(message, vk, scan<<16|1)
		for m := (msg{}); ; w.handle(m.message, m.wParam, m.lParam) {
			if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), w.hwnd, wmChar, wmSysChar, 1); r == 0 {
				return
			}
		}
	}
	up = func(vk, scan uintptr) { w.handle(wmKeyUp, vk, scan<<16|0xC0000001) }
	posted = func() (keys []terminal.Event) {
		for {
			select {
			case ev := <-w.events:
				if ev.Type == terminal.EventKey {
					keys = append(keys, ev)
				}
			default:
				return keys
			}
		}
	}
	for quiet := time.Now(); time.Since(quiet) < 100*time.Millisecond; time.Sleep(time.Millisecond) {
		var m msg
		if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r != 0 {
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
			quiet = time.Now()
		}
		for len(w.events) > 0 {
			<-w.events
			quiet = time.Now()
		}
	}
	return hold, down, up, posted
}

// TestAKeyMessageReportsWhatATerminalReports: a key going down posts, with the
// characters queued behind it, what a terminal reports for the key, paired with
// its release, and asked for keys in full the key in full; a chord of the window's
// own posts nothing, and text of no key going down is pressed and let go at once.
// The test is TranslateMessage: it queues the characters Windows would.
func TestAKeyMessageReportsWhatATerminalReports(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := load(); err != nil {
		t.Skip(err)
	}
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10, Zoom: glyph.Zoom{Least: 4, Most: 40, Step: 0.5}}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()

	hold, down, up, posted := keyboard(w)
	defer hold() // the keyboard state is the OS thread's, which a later test may lock
	// held is a key's press and its release, lost for one that had no key
	held := func(k terminal.Key, r rune, m terminal.Modifier, lost bool) []terminal.Event {
		ev := terminal.Event{Type: terminal.EventKey, Key: k, Rune: r, Modifiers: m}
		release := ev
		release.Action, release.Lost = terminal.KeyRelease, lost
		return []terminal.Event{ev, release}
	}
	// inFull is held for a key in full, its text, shifted and base-layout keys
	inFull := func(k terminal.Key, r rune, text string, shifted, base rune, m terminal.Modifier, lost bool) []terminal.Event {
		ev := held(k, r, m, lost)
		for i := range ev {
			ev[i].Text, ev[i].Shifted, ev[i].Base, ev[i].Report = text, shifted, base, terminal.KeyReportFull
		}
		return ev
	}
	const shift, ctrl, alt, typed = vkShift, vkControl, vkMenu, terminal.KeyRune
	const mShift, mCtrl, mAlt = terminal.ModShift, terminal.ModCtrl, terminal.ModAlt
	cases := []struct {
		name       string
		keys       func()
		want, full []terminal.Event
	}{
		{"a letter", func() { down(wmKeyDown, 'A', 0x1e, 'a'); up('A', 0x1e) }, held(typed, 'a', 0, false),
			inFull(typed, 'a', "a", 0, 0, 0, false)},
		{"Shift with a letter", func() { hold(shift); down(wmKeyDown, 'A', 0x1e, 'A'); up('A', 0x1e) },
			held(typed, 'A', 0, false), inFull(typed, 'a', "A", 'A', 0, mShift, false)},
		{"Enter, its character dropped", func() { down(wmKeyDown, vkReturn, 0x1c, '\r'); up(vkReturn, 0x1c) },
			held(terminal.KeyEnter, 0, 0, false), inFull(terminal.KeyEnter, 0, "", 0, 0, 0, false)},
		{"Shift+Tab", func() { hold(shift); down(wmKeyDown, vkTab, 0x0f, '\t'); up(vkTab, 0x0f) },
			held(terminal.KeyBacktab, 0, terminal.ModShift, false), inFull(terminal.KeyTab, 0, "", 0, 0, mShift, false)},
		{"Ctrl with a letter", func() { hold(ctrl); down(wmKeyDown, 'C', 0x2e, 3); up('C', 0x2e) },
			held(terminal.KeyCtrlC, 0, 0, false), inFull(typed, 'c', "", 0, 0, mCtrl, false)},
		{"Ctrl with a digit, no control byte", func() { hold(ctrl); down(wmKeyDown, '1', 0x02); up('1', 0x02) },
			nil, inFull(typed, '1', "", 0, 0, mCtrl, false)},
		{"Ctrl+Space, its character dropped", func() { hold(ctrl); down(wmKeyDown, ' ', 0x39, ' '); up(' ', 0x39) },
			held(terminal.KeyCtrlSpace, 0, 0, false), inFull(typed, ' ', "", 0, 0, mCtrl, false)},
		{"Ctrl+Alt with no character", func() { hold(ctrl, alt); down(wmKeyDown, 'X', 0x2d); up('X', 0x2d) },
			held(terminal.KeyCtrlX, 0, terminal.ModAlt, false), inFull(typed, 'x', "", 0, 0, mCtrl|mAlt, false)},
		{"AltGr with its character", func() { hold(ctrl, alt); down(wmKeyDown, 'Q', 0x10, '@'); up('Q', 0x10) },
			held(typed, '@', 0, false), inFull(typed, '@', "@", 0, 'q', 0, false)},
		{"Alt with a letter", func() { hold(alt); down(wmSysKeyDown, 'X', 0x2d, 'x'); up('X', 0x2d) },
			held(typed, 'x', terminal.ModAlt, false), inFull(typed, 'x', "x", 0, 0, mAlt, false)},
		{"a dead key, then the letter it marks", func() {
			procPostMessageW.Call(w.hwnd, wmDeadChar, '´', 0x0d<<16|1)
			down(wmKeyDown, 0xdd, 0x0d)
			up(0xdd, 0x0d)
			down(wmKeyDown, 'E', 0x12, 'é')
			up('E', 0x12)
		}, held(typed, 'é', 0, false), inFull(typed, 'e', "é", 0, 0, 0, false)},
		{"a pair of surrogates", func() { down(wmKeyDown, 'E', 0x12, 0xd83d, 0xde00); up('E', 0x12) },
			held(typed, '😀', 0, false), inFull(typed, 'e', "😀", 0, 0, 0, false)},
		{"text of no key", func() { w.handle(wmChar, 'あ', 1) }, held(typed, 'あ', 0, true),
			inFull(typed, 0, "あ", 0, 0, 0, true)},
		{"the keypad's 1", func() { down(wmKeyDown, vkNumpad0+1, 0x4f, '1'); up(vkNumpad0+1, 0x4f) },
			held(typed, '1', 0, false), inFull(terminal.KeyKP1, 0, "1", 0, 0, 0, false)},
		{"the keypad's End", func() { down(wmKeyDown, 0x23, 0x4f); up(0x23, 0x4f) },
			held(terminal.KeyEnd, 0, 0, false), inFull(terminal.KeyKPEnd, 0, "", 0, 0, 0, false)},
		{"Shift alone", func() { hold(shift); down(wmKeyDown, vkShift, 0x2a); up(vkShift, 0x2a) },
			nil, inFull(terminal.KeyLeftShift, 0, "", 0, 0, mShift, false)},
		{"F13", func() { down(wmKeyDown, 0x7c, 0x64); up(0x7c, 0x64) }, nil, inFull(terminal.KeyF13, 0, "", 0, 0, 0, false)},
		{"an input method's key", func() { down(wmKeyDown, vkProcessKey, 0x1e); up(vkProcessKey, 0x1e) }, nil, nil},
		{"Ctrl with a zoom key", func() { hold(ctrl); down(wmKeyDown, vkOEMPlus, 0x0d); up(vkOEMPlus, 0x0d) }, nil, nil},
		{"Ctrl-Shift-V, its character dropped", func() { hold(ctrl, shift); down(wmKeyDown, 'V', 0x2f, 0x16); up('V', 0x2f) },
			nil, nil},
	}
	for _, report := range []terminal.KeyReport{terminal.KeyReportReleases, terminal.KeyReportReleases | terminal.KeyReportFull} {
		w.keys.Ask(report, terminal.KeySourceHost, true)
		posted() // the answer to the ask
		for _, c := range cases {
			hold()
			c.keys()
			want := c.want
			if report&terminal.KeyReportFull != 0 {
				want = c.full
			}
			if got := posted(); !slices.Equal(got, want) {
				t.Errorf("%s, %v: posted %+v, want %+v", c.name, report, got, want)
			}
		}
	}
}

// TestAChordTheConfigTurnsOffIsTheProgramsKey: with no range to zoom in, Ctrl with
// a zoom key or the wheel is the program's, and so are the paste's chords and full
// screen's where the Config leaves them; each the window keeps posts nothing
func TestAChordTheConfigTurnsOffIsTheProgramsKey(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := load(); err != nil {
		t.Skip(err)
	}
	const shift, ctrl, alt = vkShift, vkControl, vkMenu
	const mShift, mCtrl, mAlt = terminal.ModShift, terminal.ModCtrl, terminal.ModAlt
	for _, left := range []bool{false, true} {
		cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10, NoPasteChords: left, NoFullscreenChords: left}
		if !left {
			cfg.Zoom = glyph.Zoom{Least: 4, Most: 40, Step: 0.5}
		}
		w := newWindow(cfg)
		if err := w.open(cfg); err != nil {
			t.Skip(err)
		}
		hold, down, up, posted := keyboard(w)
		w.keys.Ask(terminal.KeyReportFull, terminal.KeySourceHost, true)
		w.SetPointerMode(true, false)
		for _, c := range []struct {
			name     string
			mods     []int
			message  uint32
			vk, scan uintptr
			char     []rune
			key      terminal.Key
			r        rune
			with     terminal.Modifier
			full     bool // the window is full screen after it, where it keeps its chords
		}{
			{"Ctrl+=", []int{ctrl}, wmKeyDown, vkOEMPlus, 0x0d, nil, terminal.KeyRune, '=', mCtrl, false},
			{"Ctrl+-", []int{ctrl}, wmKeyDown, vkOEMMinus, 0x0c, nil, terminal.KeyRune, '-', mCtrl, false},
			{"Ctrl+0", []int{ctrl}, wmKeyDown, '0', 0x0b, nil, terminal.KeyRune, '0', mCtrl, false},
			{"Ctrl with the keypad's +", []int{ctrl}, wmKeyDown, vkAdd, 0x4e, nil, terminal.KeyKPAdd, 0, mCtrl, false},
			{"Ctrl-Shift-V", []int{ctrl, shift}, wmKeyDown, 'V', 0x2f, []rune{0x16}, terminal.KeyRune, 'v', mCtrl | mShift, false},
			{"Shift-Insert", []int{shift}, wmKeyDown, vkInsert, 0x152, nil, terminal.KeyInsert, 0, mShift, false},
			{"F11", nil, wmKeyDown, vkF11, 0x57, nil, terminal.KeyF11, 0, 0, true},
			{"Alt+Enter", []int{alt}, wmSysKeyDown, vkReturn, 0x1c, []rune{'\r'}, terminal.KeyEnter, 0, mAlt, false},
		} {
			posted()
			hold(c.mods...)
			down(c.message, c.vk, c.scan, c.char...)
			up(c.vk, c.scan)
			hold()
			var want []terminal.Event
			if left {
				want = []terminal.Event{{Type: terminal.EventKey, Key: c.key, Rune: c.r, Modifiers: c.with, Report: terminal.KeyReportFull}}
			}
			if got := posted(); !slices.Equal(got, want) {
				t.Errorf("%s, left to the program %v: posted %+v, want %+v", c.name, left, got, want)
			}
			if want := c.full && !left; w.full != want {
				t.Errorf("%s, left to the program %v: full screen %v, want %v", c.name, left, w.full, want)
			}
		}
		hold(ctrl)
		w.handle(wmMouseWheel, wheelDelta<<16, 0)
		hold()
		wheel := 0
		for len(w.events) > 0 {
			if ev := <-w.events; ev.Type == terminal.EventMouse && ev.MouseBtn == terminal.MouseBtnWheelUp && ev.Modifiers == mCtrl {
				wheel++
			}
		}
		if left != (wheel == 1) {
			t.Errorf("Ctrl with the wheel, left to the program %v: posted %d steps", left, wheel)
		}
		w.release()
	}
}

// TestFocusLeavingAndComingBackIsPosted: the window posts a focus event as focus
// leaves it and as it comes back, and none as a loop of the system's takes its
// keys, which leaves it in focus
func TestFocusLeavingAndComingBackIsPosted(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := load(); err != nil {
		t.Skip(err)
	}
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	posted := func() (focus []terminal.Event) {
		for {
			select {
			case ev := <-w.events:
				if ev.Type == terminal.EventFocus {
					focus = append(focus, ev)
				}
			default:
				return focus
			}
		}
	}
	posted() // what opening the window posted
	for _, c := range []struct {
		name    string
		message uint32
		want    []terminal.Event
	}{
		{"focus leaves", wmKillFocus, []terminal.Event{{Type: terminal.EventFocus}}},
		{"focus comes back", wmSetFocus, []terminal.Event{{Type: terminal.EventFocus, Focused: true}}},
		{"the system's menu loop", wmEnterMenuLoop, nil},
	} {
		if w.handle(c.message, 0, 0); !slices.Equal(posted(), c.want) {
			t.Errorf("%s: posted other than %+v", c.name, c.want)
		}
	}
}

// TestAButtonHeldAsFocusLeavesIsLetGo: as focus leaves, or a loop of the system's
// takes the pointer, each button whose press was posted is let go where the
// pointer was, its own release going elsewhere; should it come back, it and a move
// with the button held post nothing more of it
func TestAButtonHeldAsFocusLeavesIsLetGo(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := load(); err != nil {
		t.Skip(err)
	}
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	w.SetPointerMode(true, false)
	posted := func() (mouse []terminal.Event) {
		for {
			select {
			case ev := <-w.events:
				if ev.Type == terminal.EventMouse {
					mouse = append(mouse, ev)
				}
			default:
				return mouse
			}
		}
	}
	px, py := 2*w.cw+1, 3*w.ch+1
	x, y := w.cellAt(px, py)
	at := uintptr(py)<<16 | uintptr(px)
	button := func(b terminal.MouseButton, a terminal.MouseAction) terminal.Event {
		return terminal.Event{Type: terminal.EventMouse, MouseX: x, MouseY: y, MouseBtn: b, MouseAction: a}
	}
	const left, right, middle = terminal.MouseBtnLeft, terminal.MouseBtnRight, terminal.MouseBtnMiddle
	const press, release = terminal.MouseActionPress, terminal.MouseActionRelease
	for _, c := range []struct {
		name string
		do   func()
		want []terminal.Event
	}{
		{"two pressed, one let go, then focus leaves", func() {
			w.handle(wmLButtonDown, mkLButton, at)
			w.handle(wmRButtonDown, mkLButton|mkRButton, at)
			w.handle(wmRButtonUp, mkLButton, at)
			w.handle(wmKillFocus, 0, 0)
		}, []terminal.Event{button(left, press), button(right, press), button(right, release), button(left, release)}},
		{"focus leaves again", func() { w.handle(wmKillFocus, 0, 0) }, nil},
		{"the left one moved and let go after", func() {
			w.handle(wmMouseMove, mkLButton, at+uintptr(2*w.ch)<<16)
			w.handle(wmLButtonUp, 0, at)
		}, nil},
		{"the system's size loop", func() {
			w.handle(wmMButtonDown, mkMButton, at)
			w.handle(wmEnterSizeMove, 0, 0)
		}, []terminal.Event{button(middle, press), button(middle, release)}},
	} {
		c.do()
		if got := posted(); !slices.Equal(got, c.want) {
			t.Errorf("%s: posted %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestThePointersLeavingIsPosted: where every motion is asked for the window posts that
// the pointer left it, and its next move in whatever cell; not in a drag, which is followed
// past the edge until its button comes up, whichever way the system tells of that; and
// nothing where less is asked for
func TestThePointersLeavingIsPosted(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := load(); err != nil {
		t.Skip(err)
	}
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	in, out := uintptr(3*w.ch+1)<<16|uintptr(2*w.cw+1), uintptr(uint16(0xffff-40))<<16|uintptr(2*w.cw+1) // out: above it
	x, y := w.cellAt(2*w.cw+1, 3*w.ch+1)
	event := func(y int, b terminal.MouseButton, a terminal.MouseAction) terminal.Event {
		return terminal.Event{Type: terminal.EventMouse, MouseX: x, MouseY: y, MouseBtn: b, MouseAction: a}
	}
	const none, button = terminal.MouseBtnNone, terminal.MouseBtnLeft
	const move, press, drag, release = terminal.MouseActionMove, terminal.MouseActionPress, terminal.MouseActionDrag, terminal.MouseActionRelease
	left := terminal.Event{Type: terminal.EventMouseLeave}
	w.SetPointerMode(true, true)
	for len(w.events) > 0 {
		<-w.events // what opening the window posted
	}
	for _, c := range []struct {
		name string
		do   func()
		want []terminal.Event
	}{
		{"it comes in", func() { w.handle(wmMouseMove, 0, in) }, []terminal.Event{event(y, none, move)}},
		{"it leaves", func() { w.handle(wmMouseLeave, 0, 0) }, []terminal.Event{left}},
		{"it comes back to the cell it was in", func() { w.handle(wmMouseMove, 0, in) }, []terminal.Event{event(y, none, move)}},
		{"a drag crosses the edge", func() {
			w.handle(wmLButtonDown, mkLButton, in)
			w.handle(wmMouseMove, mkLButton, out)
			w.handle(wmMouseLeave, 0, 0) // as Wine has it, and Windows not
		}, []terminal.Event{event(y, button, press), event(0, button, drag)}},
		{"its button comes up there", func() { w.handle(wmLButtonUp, 0, out) }, []terminal.Event{event(0, button, release), left}},
		{"the system tells of it after", func() { w.handle(wmMouseLeave, 0, 0) }, nil},
		{"only buttons are asked for", func() {
			w.SetPointerMode(true, false)
			w.handle(wmMouseMove, 0, in)
			w.handle(wmMouseLeave, 0, 0)
		}, nil},
	} {
		c.do()
		var got []terminal.Event
		for len(w.events) > 0 {
			got = append(got, <-w.events)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: posted %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestTheWindowShowsTheRastersPixels: a frame posted is one paint, and whatever it
// changed, no row, one, some, all, or rows that moved, the window then shows the
// frame glyph.Raster draws, pixel for pixel, at the font's own cell, at twice that and at
// the largest SetCell gives; a part of it the system lost is drawn again with no
// frame posted
func TestTheWindowShowsTheRastersPixels(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := load(); err != nil {
		t.Skip(err)
	}
	for i, scale := range []int{1, 2, 1} {
		cfg, largest := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 9, Scale: scale}, i == 2
		if largest {
			cfg.Rows = 16 // 4 of the largest cell
		}
		w := newWindow(cfg)
		if err := w.open(cfg); err != nil {
			t.Skip(err)
		}
		relayed := make(chan struct{})
		go func() { w.relay(); close(relayed) }()
		// painted handles messages until one is a paint, a second at most, and any behind it
		painted := func() (paints int) {
			for until := time.Now().Add(time.Second); time.Now().Before(until); {
				var m msg
				if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r != 0 {
					if m.message == wmPaint {
						paints, until = paints+1, time.Now().Add(20*time.Millisecond)
					}
					procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
				} else {
					time.Sleep(time.Millisecond)
				}
			}
			return paints
		}
		painted() // what showing the window owes
		if largest {
			w.SetCell(1000)
			painted()
			if cfg.Cols, cfg.Rows = w.Size(); w.Cell() != 96 || cfg.Cols != 5 || cfg.Rows != 4 {
				t.Fatalf("a cell of %v dp, a %dx%d grid; want 96 dp, 5x4", w.Cell(), cfg.Cols, cfg.Rows)
			}
		}
		p, scrolled := newPlayer(cfg), 0
		for k := range 13 {
			if k < 12 {
				p.step(k)
				w.Flush(p.cells, cfg.Cols, cfg.Rows)
			} else {
				procPatBlt.Call(w.dc, 5, 5, 90, 90, patCopy)
				procInvalidateRect.Call(w.hwnd, uintptr(unsafe.Pointer(&windows.Rect{Left: 5, Top: 5, Right: 95, Bottom: 95})), 0)
			}
			if n := painted(); n != 1 {
				t.Errorf("scale %d, frame %d: painted %d times, want once", scale, k, n)
			}
			if moved, _ := w.raster.Changed(); moved.By != 0 {
				scrolled++
			}
			ref := glyph.NewRaster(w.tex.Atlas())
			ref.SetBGRA(true)
			ref.Flush(p.cells, cfg.Cols, cfg.Rows)
			got, wrong := shown(w), 0
			for i := 0; i < len(got); i += 4 {
				if string(got[i:i+3]) != string(ref.Pix()[i:i+3]) {
					wrong++
				}
			}
			if wrong > 0 {
				t.Errorf("scale %d, frame %d: %d of %d pixels are not the raster's", scale, k, wrong, len(got)/4)
			}
		}
		if scrolled != 4 && !largest { // in 4 rows a step draws them all
			t.Errorf("scale %d: %d frames moved rows, want the 4 that a step moved them in", scale, scrolled)
		}
		w.once.Do(func() { close(w.stop) })
		<-relayed
		w.release()
	}
}

// shown is the window's pixels as GDI holds them, B, G, R and a byte unused
func shown(w *Window) []byte {
	info := bitmapInfo{width: int32(w.winW), height: -int32(w.winH), planes: 1, bits: 32}
	info.size = uint32(unsafe.Sizeof(info))
	var bits uintptr
	mem, _, _ := procCreateCompatDC.Call(w.dc)
	defer procDeleteDC.Call(mem)
	bitmap, _, _ := procCreateDIBSection.Call(w.dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	defer procDeleteObject.Call(bitmap)
	procSelectObject.Call(mem, bitmap)
	procBitBlt.Call(mem, 0, 0, uintptr(w.winW), uintptr(w.winH), w.dc, 0, 0, srcCopy)
	procGdiFlush.Call()
	return slices.Clone(unsafe.Slice(at[byte](bits), w.winW*w.winH*4))
}

// TestWhereNoCellIsTheWindowIsItsBackdrop: a window is the color Config.Backdrop names as it
// is shown, before it takes a message, as its size changes and as it is painted with no
// frame, and past its whole cells in one, at a size that is no number of them; and there the
// color SetBackdrop has named since
func TestWhereNoCellIsTheWindowIsItsBackdrop(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := load(); err != nil {
		t.Skip(err)
	}
	for _, maximized := range []bool{false, true} {
		cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 8, Maximized: maximized, Backdrop: color.RGB{R: 0x2e, G: 0x9c, B: 0xf1}}
		w, back := newWindow(cfg), []byte{0xf1, 0x9c, 0x2e}
		if err := w.open(cfg); err != nil {
			t.Skip(err)
		}
		// holds compares the window with a frame of its cells, centered, or with none
		holds := func(when string, pix []byte, pw, ph int) {
			t.Helper()
			got, fx, fy := shown(w), (w.winW-pw)/2, (w.winH-ph)/2
			for i := 0; i < len(got); i += 4 {
				x, y, want := i/4%w.winW-fx, i/4/w.winW-fy, back
				if x >= 0 && x < pw && y >= 0 && y < ph {
					want = pix[(y*pw+x)*4:][:3]
				}
				if string(got[i:i+3]) != string(want) {
					t.Fatalf("maximized %v, %s: pixel %d,%d of %dx%d is %v, want %v", maximized, when, x+fx, y+fy, w.winW, w.winH, got[i:i+3], want)
				}
			}
		}
		holds("shown", nil, 0, 0)
		width, height := w.winW, w.winH
		procSetWindowPos.Call(w.hwnd, 0, 0, 0, 700, 500, swpNoZOrder)
		if w.winW == width || w.winH == height || w.winW%w.cw == 0 || w.winH%w.ch == 0 {
			t.Fatalf("maximized %v: the window went from %dx%d to %dx%d, want one of no whole number of cells", maximized, width, height, w.winW, w.winH)
		}
		holds("resized", nil, 0, 0)
		w.handle(wmPaint, 0, 0)
		holds("painted", nil, 0, 0)
		p := newPlayer(cfg)
		w.Flush(p.cells, cfg.Cols, cfg.Rows)
		w.present()
		ref := glyph.NewRaster(w.tex.Atlas())
		ref.SetBGRA(true)
		ref.Flush(p.cells, cfg.Cols, cfg.Rows)
		holds("a frame", ref.Pix(), cfg.Cols*w.cw, cfg.Rows*w.ch)
		// Set while it is open it is the edge's from the next frame, one that changed no cell too
		back = []byte{0x60, 0x50, 0x40}
		w.SetBackdrop(color.RGB{R: 0x40, G: 0x50, B: 0x60})
		w.present()
		holds("set again", ref.Pix(), cfg.Cols*w.cw, cfg.Rows*w.ch)
		w.release()
	}
}

// TestAMinimizedWindowHoldsItsFrame: a frame posted while the window is minimized
// waits, as Blocked tells its program, which may then draw none, and is taken as
// the window is restored
func TestAMinimizedWindowHoldsItsFrame(t *testing.T) {
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 9}
	w, err := Open(cfg)
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	p := newPlayer(cfg)
	taken := func() bool { // within a second, a paint coming after any other message
		for until := time.Now().Add(time.Second); w.Blocked() > 0; time.Sleep(time.Millisecond) {
			if time.Now().After(until) {
				return false
			}
		}
		return true
	}
	w.Flush(p.cells, cfg.Cols, cfg.Rows)
	if !taken() {
		t.Fatal("a window shown took no frame")
	}
	procShowWindow.Call(w.hwnd, windows.SW_MINIMIZE)
	w.Flush(p.cells, cfg.Cols, cfg.Rows)
	if taken() {
		t.Error("a window minimized took the frame")
	}
	procShowWindow.Call(w.hwnd, windows.SW_RESTORE)
	if !taken() {
		t.Error("restored, the window left the frame waiting")
	}
}

// TestAScaleChangeRescalesTheCellAndKeepsTheGrid: on WM_DPICHANGED the cell takes
// the new DPI's size, whose pixels to a dp Density says, and the window the rectangle
// the system suggests; the frame is
// drawn in the raster that cell needs before the window is resized, and no resize
// is posted while the rectangle holds the grid it held
func TestAScaleChangeRescalesTheCellAndKeepsTheGrid(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := load(); err != nil {
		t.Skip(err)
	}
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	for len(w.events) > 0 {
		<-w.events // what opening the window posted, the focus the system may give it
	}
	w.Flush(make([]terminal.Cell, cfg.Cols*cfg.Rows), cfg.Cols, cfg.Rows)
	w.present()

	// Half as many dots an inch again, and the rectangle a system suggests for
	// it: the frame as it is around the same grid of the cells that DPI gives
	dpi := uintptr(w.density / w.scale * 96 * 3 / 2)
	cell := w.font.Cell(w.scale*float64(dpi)/96, w.own)
	cw, ch := cell.Width, cell.Height
	var to, client windows.Rect
	procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&to)))
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&client)))
	to.Right += int32(cfg.Cols*cw) - client.Right
	to.Bottom += int32(cfg.Rows*ch) - client.Bottom
	w.handle(wmDpiChanged, dpi|dpi<<16, uintptr(unsafe.Pointer(&to)))

	if w.cw != cw || w.ch != ch || w.winW != cfg.Cols*cw || w.winH != cfg.Rows*ch {
		t.Errorf("at %d DPI a cell is %dx%d in a window of %dx%d pixels, want %dx%d in %dx%d",
			dpi, w.cw, w.ch, w.winW, w.winH, cw, ch, cfg.Cols*cw, cfg.Rows*ch)
	}
	if got, want := w.Density(), w.scale*float64(dpi)/96; got != want {
		t.Errorf("at %d DPI a dp is %v pixels, want %v", dpi, got, want)
	}
	if fw, fh := w.raster.Bounds(); fw != cfg.Cols*cw || fh != cfg.Rows*ch {
		t.Errorf("the raster holds %dx%d pixels, want the frame's %dx%d cells", fw, fh, cfg.Cols, cfg.Rows)
	}
	if cols, rows := w.Size(); cols != cfg.Cols || rows != cfg.Rows {
		t.Errorf("the grid became %dx%d", cols, rows)
	}
	select {
	case ev := <-w.events:
		t.Errorf("posted %+v for a rectangle of the same grid", ev)
	default:
	}
}

// TestAWindowOpensHoldingTheGridOnScreen: Open returns with the window shown, its
// grid the one asked for or, full screen, the cells its monitor holds, and posts
// no resize for the size it opened at
func TestAWindowOpensHoldingTheGridOnScreen(t *testing.T) {
	for _, full := range []bool{false, true} {
		w, err := Open(Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10, Fullscreen: full})
		if err != nil {
			t.Skip(err)
		}
		// Read on the test's thread: the window's own is idle until a message comes
		wantCols, wantRows := 20, 10
		if over := w.monitor().monitor; full {
			wantCols, wantRows = int(over.Right-over.Left)/w.cw, int(over.Bottom-over.Top)/w.ch
		}
		if cols, rows := w.Size(); cols != wantCols || rows != wantRows {
			t.Errorf("full screen %v: opened at %dx%d, want %dx%d", full, cols, rows, wantCols, wantRows)
		}
		for len(w.Events()) > 0 { // the system may focus the window as it opens
			if ev := <-w.Events(); ev.Type != terminal.EventFocus {
				t.Errorf("full screen %v: posted %+v for the size it opened at", full, ev)
			}
		}
		w.Close()
	}
}

// TestFullScreenIsSetAndReadByTheProgram: SetFullscreen covers the window's monitor and
// puts back the size it had, posting each as a resize, and Fullscreen reads which,
// whatever Config.NoFullscreenChords is; asked twice for one it stays, and a minimized
// window is restored to it
func TestFullScreenIsSetAndReadByTheProgram(t *testing.T) {
	w, err := Open(Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10, NoFullscreenChords: true})
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	over := w.monitor().monitor
	whole := [2]int{int(over.Right-over.Left) / 12, int(over.Bottom-over.Top) / 24}
	resized := func(what string, want [2]int) {
		t.Helper()
		for until := time.After(5 * time.Second); ; {
			select {
			case ev := <-w.Events():
				if ev.Type != terminal.EventResize {
					continue
				}
				if got := [2]int{ev.Width, ev.Height}; got != want || w.Fullscreen() != (want == whole) {
					t.Errorf("%s: a resize to %v, full screen %v; want %v", what, got, w.Fullscreen(), want)
				}
			case <-until:
				t.Errorf("%s: no resize", what)
			}
			return
		}
	}
	until := func(done func() bool) {
		for by := time.Now().Add(5 * time.Second); !done() && time.Now().Before(by); {
			time.Sleep(time.Millisecond)
		}
	}
	w.SetFullscreen(true)
	resized("set", whole)
	w.SetFullscreen(true)
	until(func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.fill == nil // heeded
	})
	w.SetFullscreen(false)
	resized("set back", [2]int{20, 10})
	w.Suspend()
	until(func() bool {
		iconic, _, _ := procIsIconic.Call(w.hwnd)
		return iconic != 0
	})
	w.SetFullscreen(true)
	resized("set while minimized", whole)
}

// TestMaximizedIsTheSizesLastWord: Maximized is as WM_SIZE last said, minimized and in full
// screen what the window goes back to; one opened with Config.Maximized and restored says no
func TestMaximizedIsTheSizesLastWord(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := load(); err != nil {
		t.Skip(err)
	}
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10, Maximized: true}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	show := func(how uintptr) func() { return func() { procShowWindow.Call(w.hwnd, how) } }
	full := func(on bool) func() { return func() { w.fullscreen(on) } }
	for _, c := range []struct {
		name string
		do   func()
		want bool
	}{
		{"opened maximized", func() {}, true},
		{"minimized", show(windows.SW_MINIMIZE), true},
		{"and back", show(windows.SW_RESTORE), true},
		{"in full screen", full(true), true},
		{"and back", full(false), true},
		{"restored", show(windows.SW_RESTORE), false},
		{"in full screen", full(true), false},
		{"and back", full(false), false},
		{"maximized", show(windows.SW_MAXIMIZE), true},
	} {
		if c.do(); w.Maximized() != c.want {
			t.Errorf("%s: Maximized is %v, want %v", c.name, !c.want, c.want)
		}
	}
}

// TestACopyIsWhatAPasteReads: text a window copies to the clipboard is the paste
// it posts when asked, its line ends LF again, and a copy to the primary
// selection, which Windows has none of, leaves the clipboard its own
func TestACopyIsWhatAPasteReads(t *testing.T) {
	w, err := Open(Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10})
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	const text = "héllo\nworld ✓ 𝄞"
	if !w.Copy(Clipboard, text) || w.Copy(Primary, "selected") {
		t.Error("want a copy to the clipboard to go, and none to the primary selection")
	}
	w.Paste(Clipboard)
	for until := time.After(10 * time.Second); ; {
		select {
		case ev := <-w.Events():
			if ev.Type != terminal.EventPaste {
				continue
			}
			if ev.Text != text {
				t.Errorf("pasted %q, want %q", ev.Text, text)
			}
		case <-until:
			t.Error("no paste")
		}
		return
	}
}

// TestASelectionIsHandedToWhoAskedForIt: a program's ask brings the clipboard's text by its
// channel, apart from the user's paste of it: an empty one's at once, and none of one too long,
// of one another window holds open, of the primary selection Windows lacks, or once closed
func TestASelectionIsHandedToWhoAskedForIt(t *testing.T) {
	w, err := Open(Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10})
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	const text = "héllo\nworld ✓ 𝄞"
	ask := func(what string, sel Selection, most int, want string, handed bool) {
		t.Helper()
		select {
		case got, ok := <-w.AskSelection(sel, most):
			if got != want || ok != handed {
				t.Errorf("%s: %q, handed over %v; want %q, %v", what, got, ok, want, handed)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: no answer", what)
		}
	}
	w.Copy(Clipboard, text)
	w.Paste(Clipboard)
	ask("a text", Clipboard, len(text), text, true)
	ask("one byte longer than it may be", Clipboard, len(text)-1, "", false)
	ask("far longer", Clipboard, 2, "", false)
	ask("the primary selection", Primary, 100, "", false)
	w.Copy(Clipboard, "")
	ask("no text", Clipboard, 0, "", true)
	pastes := 0
	for len(w.events) > 0 {
		if ev := <-w.events; ev.Type == terminal.EventPaste {
			if pastes++; ev.Text != text {
				t.Errorf("the user's paste is %q, want %q", ev.Text, text)
			}
		}
	}
	if pastes != 1 {
		t.Errorf("%d pastes, want the user's", pastes)
	}
	w.Close()
	ask("once closed", Clipboard, 100, "", false)
}

// TestTheTitleSetIsTheWindowsName: a title set while the window is open is the
// text the system holds for it
func TestTheTitleSetIsTheWindowsName(t *testing.T) {
	w, err := Open(Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10})
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	const title = "ünï ✓"
	w.SetTitle(title)
	getText := user32.NewProc("GetWindowTextW")
	var got string
	for until := time.Now().Add(5 * time.Second); got != title && time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		var buf [64]uint16
		getText.Call(w.hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		got = windows.UTF16ToString(buf[:])
	}
	if got != title {
		t.Errorf("the window is named %q, want %q", got, title)
	}
}

// presenters are what a benchmark shows frames by: GDI alone
var presenters = []string{"gdi"}

// benchWindow opens the window a benchmark draws in: borderless, the grid's pixels
// at the font's own cell whatever the display's scale. A frame is finished once
// GDI has drawn it; a display that holds no window of that size skips.
func benchWindow(b *testing.B, cfg Config, _ string) (*Window, func()) {
	if err := load(); err != nil {
		b.Skip(err)
	}
	procDisableGhosting.Call() // a benchmark takes no messages, which the system reads as hung
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		b.Skip(err)
	}
	w.scale = float64(max(cfg.Scale, 1))
	w.rescaled(96)
	const wsVisible = 0x10000000
	width, height := cfg.Cols*w.cw, cfg.Rows*w.ch
	procSetWindowLongPtrW.Call(w.hwnd, gwlStyle, wsPopup|wsVisible)
	procSetWindowPos.Call(w.hwnd, 0, 0, 0, uintptr(width), uintptr(height), swpNoZOrder|swpFrameChanged)
	if w.winW != width || w.winH != height {
		w.release()
		b.Skipf("the display gave the window %dx%d of %dx%d pixels", w.winW, w.winH, width, height)
	}
	return w, func() { procGdiFlush.Call() }
}
