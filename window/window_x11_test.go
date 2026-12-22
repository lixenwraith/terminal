//go:build linux || freebsd

package window

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"image"
	"math/bits"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/atlas"
	"github.com/lixenwraith/terminal/glyph"
)

// TestAKeyPressIsTheKeyInFullItsKeysymsName: a press is the key its keysym names,
// or the character it types: the key by its keysym with Shift and Lock cleared, with
// the character Shift gives while Shift is down, the first group's beneath where it
// differs, its text with no Ctrl, and the modifiers the state holds and a modifier
// key adds; a dead key, which types nothing, is none
func TestAKeyPressIsTheKeyInFullItsKeysymsName(t *testing.T) {
	const shift, ctrl, num, super = stateShift, stateControl, stateMod2, stateMod4
	full := func(k terminal.Key, r, shifted, base rune, text string, m terminal.Modifier) terminal.Event {
		return terminal.Event{Type: terminal.EventKey, Key: k, Rune: r, Shifted: shifted, Base: base, Text: text, Modifiers: m}
	}
	es := uint64(0x01000441) // с, a Cyrillic layout's in Unicode
	for _, c := range []struct {
		name                             string
		keysym, unshifted, shifted, base uint64
		state                            uint32
		want                             terminal.Event
	}{
		{"a", 'a', 'a', 'A', 'a', 0, full(terminal.KeyRune, 'a', 0, 0, "a", 0)},
		{"shift+a", 'A', 'a', 'A', 'a', shift, full(terminal.KeyRune, 'a', 'A', 0, "A", terminal.ModShift)},
		{"ctrl+shift+t", 'T', 't', 'T', 't', ctrl | shift, full(terminal.KeyRune, 't', 'T', 0, "", terminal.ModCtrl|terminal.ModShift)},
		{"ctrl+с", es, es, es - 0x20, 'c', ctrl, full(terminal.KeyRune, 'с', 0, 'c', "", terminal.ModCtrl)},
		{"super+λ", 0x010003bb, 0x010003bb, 0x0100039b, 'l', super, full(terminal.KeyRune, 'λ', 0, 'l', "λ", terminal.ModSuper)},
		{"keypad 1, num lock on", 0xffb1, 0xffb1, 0xff9c, 0xff9c, num, full(terminal.KeyKP1, 0, 0, 0, "1", terminal.ModNumLock)},
		{"keypad end", 0xff9c, 0xff9c, 0xffb1, 0xff9c, 0, full(terminal.KeyKPEnd, 0, 0, 0, "", 0)},
		{"shift+tab", 0xfe20, 0xff09, 0xfe20, 0xff09, shift, full(terminal.KeyTab, 0, 0, 0, "", terminal.ModShift)},
		{"left shift going down", 0xffe1, 0xffe1, 0xffe1, 0xffe1, 0, full(terminal.KeyLeftShift, 0, 0, 0, "", terminal.ModShift)},
		{"left super going down", 0xffeb, 0xffeb, 0xffeb, 0xffeb, 0, full(terminal.KeyLeftSuper, 0, 0, 0, "", terminal.ModSuper)},
		{"f13", 0xffca, 0xffca, 0xffca, 0xffca, 0, full(terminal.KeyF13, 0, 0, 0, "", 0)},
		{"volume up", 0x1008ff13, 0x1008ff13, 0x1008ff13, 0x1008ff13, 0, full(terminal.KeyVolumeUp, 0, 0, 0, "", 0)},
		{"a dead key", 0xfe51, 0xfe51, 0xfe51, 'e', 0, full(terminal.KeyNone, 0, 0, 0, "", 0)},
	} {
		if got := keyIn(c.keysym, c.unshifted, c.shifted, c.base, c.state); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestCtrlWithAZoomKeyOrTheWheelZooms: Ctrl with =, + or the wheel up zooms in a
// step and with - or the wheel down out, the keypad's keys too, and Ctrl+0 puts the
// font's own cell back; no other key or wheel step zooms
func TestCtrlWithAZoomKeyOrTheWheelZooms(t *testing.T) {
	const ctrl, in, out = stateControl, zoomStep, 1 / zoomStep
	for _, c := range []struct {
		keysym uint64
		state  uint32
		by     float64
		ok     bool
	}{
		{'=', ctrl, in, true}, {'+', ctrl | stateShift, in, true}, {0xffab, ctrl, in, true},
		{'-', ctrl, out, true}, {0xffad, ctrl, out, true}, {'0', ctrl, 0, true}, {0xffb0, ctrl, 0, true},
		{'=', 0, 0, false}, {'=', ctrl | stateMod1, 0, false}, {'a', ctrl, 0, false},
	} {
		if by, ok := zoomKey(c.keysym, c.state); by != c.by || ok != c.ok {
			t.Errorf("keysym %#x state %#x zooms by %v %v, want %v %v", c.keysym, c.state, by, ok, c.by, c.ok)
		}
	}
	for _, c := range []struct {
		button int32
		state  uint32
		by     float64
		ok     bool
	}{{4, ctrl, in, true}, {5, ctrl, out, true}, {4, 0, 0, false}, {1, ctrl, 0, false}} {
		if by, ok := zoomWheel(c.button, c.state); by != c.by || ok != c.ok {
			t.Errorf("button %d state %#x zooms by %v %v, want %v %v", c.button, c.state, by, ok, c.by, c.ok)
		}
	}
}

// TestAButtonReportsWhatATerminalReports: X's buttons 1 to 9 become the buttons SGR
// mouse reporting names; a wheel step reports its press alone, any other button
// its press and its release
func TestAButtonReportsWhatATerminalReports(t *testing.T) {
	w := newWindow(Config{Font: atlas.Hack(), Cols: 10, Rows: 5, Scale: 1})
	w.raster.Flush(make([]terminal.Cell, 10*5), 10, 5)
	w.winW, w.winH = 10*12, 5*24
	w.pointer.Store(pointerButtons)
	event := func(kind, button int32) *xEvent {
		var ev xEvent
		*(*int32)(unsafe.Pointer(&ev)) = kind
		*(*int32)(unsafe.Add(unsafe.Pointer(&ev), 84)) = button
		return &ev
	}
	wheel := []terminal.MouseButton{terminal.MouseBtnWheelUp, terminal.MouseBtnWheelDown, terminal.MouseBtnWheelLeft, terminal.MouseBtnWheelRight}
	for i, want := range []terminal.MouseButton{terminal.MouseBtnLeft, terminal.MouseBtnMiddle, terminal.MouseBtnRight,
		wheel[0], wheel[1], wheel[2], wheel[3], terminal.MouseBtnBack, terminal.MouseBtnForward} {
		button := int32(i + 1)
		if got, ok := w.mouseEvent(event(xButtonPress, button)); !ok || got.MouseBtn != want || got.MouseAction != terminal.MouseActionPress {
			t.Errorf("button %d pressed: %v %v %v, want a press of %v", button, got.MouseBtn, got.MouseAction, ok, want)
		}
		step := slices.Contains(wheel, want)
		if got, ok := w.mouseEvent(event(xButtonRelease, button)); ok == step || ok && got.MouseAction != terminal.MouseActionRelease {
			t.Errorf("button %d released: %v %v, a wheel step %v", button, got.MouseAction, ok, step)
		}
	}
	if ev, ok := w.mouseEvent(event(xButtonPress, 10)); ok {
		t.Errorf("button 10 reported %+v", ev)
	}
}

// TestFocusLeavingAndComingBackIsPosted: the window posts a focus event as focus
// leaves it, after the releases of the keys it held, and as focus comes back; focus
// that moves within the window posts none
func TestFocusLeavingAndComingBackIsPosted(t *testing.T) {
	w := newWindow(Config{Font: atlas.Hack(), Cols: 10, Rows: 5, Scale: 1})
	event := func(kind, detail int32) *xEvent {
		var ev xEvent
		*(*int32)(unsafe.Pointer(&ev)) = kind
		*(*int32)(unsafe.Add(unsafe.Pointer(&ev), 44)) = detail
		return &ev
	}
	posted := func() (evs []terminal.Event) {
		for {
			select {
			case ev := <-w.events:
				evs = append(evs, ev)
			default:
				return evs
			}
		}
	}
	key := terminal.Event{Type: terminal.EventKey, Key: terminal.KeyRune, Rune: 'a'}
	lost := key
	lost.Action, lost.Lost = terminal.KeyRelease, true
	focus := func(in bool) terminal.Event { return terminal.Event{Type: terminal.EventFocus, Focused: in} }
	w.keys.Ask(terminal.KeyReportReleases, terminal.KeySourceHost, true)
	typed := key
	typed.Text = "a" // the key in full, as the window hands it on
	w.keys.Down(38, typed, false)
	posted()
	for _, c := range []struct {
		name         string
		kind, detail int32
		want         []terminal.Event
	}{
		{"focus leaves with a key held", xFocusOut, 0, []terminal.Event{lost, focus(false)}},
		{"focus comes back", xFocusIn, 0, []terminal.Event{focus(true)}},
		{"focus goes to a child", xFocusOut, notifyInferior, nil},
		{"the pointer's part of a change", xFocusIn, notifyPointer, nil},
	} {
		if w.handle(event(c.kind, c.detail)); !slices.Equal(posted(), c.want) {
			t.Errorf("%s: posted other than %+v", c.name, c.want)
		}
	}
}

// TestAWindowOpensAtTheSizeItsManagerGivesIt: a window settles on the grid of the
// last size its manager gave and posts no resize for it, whether the manager sizes
// it before mapping it, after, or late for a state asked of it, and Open returns
// settled. The test is the manager, on an X server of its own.
func TestAWindowOpensAtTheSizeItsManagerGivesIt(t *testing.T) {
	xvfb(t)
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xResizeWindow func(dpy, win uintptr, w, h uint32) int32
	var xSync func(dpy uintptr, discard int32) int32
	purego.RegisterLibFunc(&xResizeWindow, lib, "XResizeWindow")
	purego.RegisterLibFunc(&xSync, lib, "XSync")
	const xMapRequest, substructureRedirect = 20, 1 << 20
	// manage takes the next window that asks to be mapped and runs steps on it, those
	// past | once the caller has heard of the first; it holds the redirect on return
	manage := func(steps string) (acted, done chan struct{}) {
		ready := make(chan bool)
		acted, done = make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			dpy := xOpenDisplay(0)
			if ready <- dpy != 0; dpy == 0 {
				return
			}
			defer xCloseDisplay(dpy)
			xSelectInput(dpy, xRootWindow(dpy, xDefaultScreen(dpy)), substructureRedirect)
			xSync(dpy, 0) // the server redirects from here
			ready <- true
			var ev xEvent
			for ev.int32At(0) != xMapRequest {
				xNextEvent(dpy, &ev)
			}
			win := uintptr(ev.uint64At(40))
			act := func(steps string) {
				for _, step := range strings.Fields(steps) {
					switch step {
					case "map":
						xMapWindow(dpy, win)
					case "half":
						xResizeWindow(dpy, win, 360, 360)
					default:
						xResizeWindow(dpy, win, 480, 480)
					}
				}
				xSync(dpy, 0) // the server has sent the window its events
			}
			first, late, _ := strings.Cut(steps, "|")
			act(first)
			close(acted)
			if late != "" {
				time.Sleep(2 * settleQuiet)
				act(late)
			}
		}()
		if !<-ready || !<-ready {
			t.Fatal("the manager reached no display")
		}
		return acted, done
	}
	given := func(name string, w *Window) {
		t.Helper()
		if cols, rows := w.Size(); cols != 40 || rows != 20 {
			t.Errorf("%s: settled at %dx%d, want the 40x20 its manager gave", name, cols, rows)
		}
		select {
		case ev := <-w.events:
			t.Errorf("%s: posted %+v for the size it opened at", name, ev)
		default:
		}
	}
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for name, c := range map[string]struct {
		asked bool
		steps string
	}{
		"sized before it is mapped":    {false, "size map"},
		"sized after it is mapped":     {false, "map size"},
		"sized again and mapped late":  {false, "half | size map"},
		"sized late for a state asked": {true, "map | size"},
	} {
		acted, done := manage(c.steps)
		cfg.Maximized = c.asked
		w := newWindow(cfg)
		if err := w.open(cfg); err != nil {
			t.Skip(err)
		}
		xFlush(w.dpy)
		<-acted // its events are sent before settle reads, so no clock decides the order
		start := time.Now()
		w.settle(c.asked)
		if took := time.Since(start); took < settleQuiet {
			t.Errorf("%s: settled in %v, before its size had held %v", name, took, settleQuiet)
		}
		given(name, w)
		<-done // before the window goes, which the manager may still be sizing
		w.release()
	}

	_, done := manage("size map")
	cfg.Maximized = false
	w, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	given("opened", w)
	<-done
	w.Close()
}

// TestCtrlShiftVOrShiftInsertPastesTheClipboard: either chord posts the
// clipboard's text as one paste and no key, a text larger than a piece read in
// pieces. The clipboard's owner is xclip, on an X server of the test's own.
func TestCtrlShiftVOrShiftInsertPastesTheClipboard(t *testing.T) {
	xvfb(t)
	xclip, err := exec.LookPath("xclip")
	if err != nil {
		t.Skip("no xclip to own the clipboard")
	}
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xKeysymToKeycode func(dpy uintptr, keysym uint64) uint8
	purego.RegisterLibFunc(&xKeysymToKeycode, lib, "XKeysymToKeycode")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	// chord hands the window a press and a release of keysym's key, as the server would
	chord := func(keysym uint64, state uint32) {
		for _, kind := range []int32{xKeyPress, xKeyRelease} {
			var ev xEvent
			at := func(off uintptr) unsafe.Pointer { return unsafe.Add(unsafe.Pointer(&ev), off) }
			*(*int32)(at(0)), *(*uintptr)(at(24)), *(*uintptr)(at(32)) = kind, w.dpy, w.win
			*(*uint32)(at(80)), *(*uint32)(at(84)) = state, uint32(xKeysymToKeycode(w.dpy, keysym))
			w.handle(&ev)
		}
	}
	for _, c := range []struct {
		name   string
		keysym uint64
		state  uint32
		text   string
	}{
		{"Ctrl-Shift-V", 'v', stateControl | stateShift, "héllo\nworld ✓"},
		{"Shift-Insert, a text of pieces", 0xff63, stateShift, strings.Repeat("0123456789abcdef", 3<<16)},
	} {
		owner := exec.Command(xclip, "-selection", "clipboard", "-quiet")
		owner.Stdin = strings.NewReader(c.text)
		if err := owner.Start(); err != nil {
			t.Fatal(err)
		}
		// Asked again until the paste is this owner's, which takes the clipboard at its own pace
		var got []terminal.Event
		for until := time.Now().Add(10 * time.Second); time.Now().Before(until); {
			got = got[:0]
			chord(c.keysym, c.state)
			for wait := time.Now().Add(time.Second); len(got) == 0 && time.Now().Before(wait); time.Sleep(10 * time.Millisecond) {
				w.pump()
				for len(w.events) > 0 {
					got = append(got, <-w.events)
				}
			}
			if len(got) > 0 && (got[0].Type != terminal.EventPaste || got[0].Text == c.text) {
				break
			}
		}
		owner.Process.Kill()
		owner.Wait()
		if len(got) != 1 || got[0].Type != terminal.EventPaste || got[0].Text != c.text {
			first := append(got, terminal.Event{})[0]
			t.Errorf("%s: posted %d events, the first of type %d, key %s and %d bytes of text; want one paste of %d",
				c.name, len(got), first.Type, terminal.KeyName(first.Key), len(first.Text), len(c.text))
		}
	}
}

// TestAKeyIsReportedInFullAsTheServersKeymapHasIt: asked for keys in full, a press
// is the key the server's keymap names at each level, Shift's character beneath
// it, the first group's key beneath a second group's character, and the keypad
// by Num Lock; with Ctrl Xlib names a key by the first group where the second's
// character has no control byte, as xterm reads it
func TestAKeyIsReportedInFullAsTheServersKeymapHasIt(t *testing.T) {
	xvfb(t)
	setxkbmap, err := exec.LookPath("setxkbmap")
	if err != nil {
		t.Skip("no setxkbmap to give the server a second layout")
	}
	if out, err := exec.Command(setxkbmap, "-layout", "us,de").CombinedOutput(); err != nil {
		t.Skipf("setxkbmap: %v %s", err, out)
	}
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xKeysymToKeycode func(dpy uintptr, keysym uint64) uint8
	purego.RegisterLibFunc(&xKeysymToKeycode, lib, "XKeysymToKeycode")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	go w.keys.Ask(terminal.KeyReportFull, terminal.KeySourceHost, true)
	if ev := <-w.events; ev.Type != terminal.EventKeyReport || ev.Report != terminal.KeyReportFull {
		t.Fatalf("asked for keys in full: %+v", ev)
	}
	full := func(k terminal.Key, r, shifted, base rune, text string, m terminal.Modifier) terminal.Event {
		return terminal.Event{Type: terminal.EventKey, Key: k, Rune: r, Shifted: shifted, Base: base, Text: text,
			Modifiers: m, Report: terminal.KeyReportFull}
	}
	const second = 1 << 13 // the second group, German
	for _, c := range []struct {
		name   string
		keysym uint64 // of the key in the first group, US
		state  uint32
		want   terminal.Event
	}{
		{"shift+a", 'a', stateShift, full(terminal.KeyRune, 'a', 'A', 0, "A", terminal.ModShift)},
		{"shift+1", '1', stateShift, full(terminal.KeyRune, '1', '!', 0, "!", terminal.ModShift)},
		{"ctrl+shift+t", 't', stateControl | stateShift, full(terminal.KeyRune, 't', 'T', 0, "", terminal.ModCtrl|terminal.ModShift)},
		{"German y on the US z", 'z', second, full(terminal.KeyRune, 'y', 0, 'z', "y", 0)},
		{"ü on the US [", '[', second, full(terminal.KeyRune, 'ü', 0, '[', "ü", 0)},
		{"ctrl+ü, the US [", '[', second | stateControl, full(terminal.KeyRune, '[', 0, 0, "", terminal.ModCtrl)},
		{"keypad 1, num lock on", 0xffb1, stateMod2, full(terminal.KeyKP1, 0, 0, 0, "1", terminal.ModNumLock)},
		{"left shift going down", 0xffe1, 0, full(terminal.KeyLeftShift, 0, 0, 0, "", terminal.ModShift)},
	} {
		var ev xEvent
		at := func(off uintptr) unsafe.Pointer { return unsafe.Add(unsafe.Pointer(&ev), off) }
		*(*int32)(at(0)), *(*uintptr)(at(24)), *(*uintptr)(at(32)) = xKeyPress, w.dpy, w.win
		*(*uint32)(at(80)), *(*uint32)(at(84)) = c.state, uint32(xKeysymToKeycode(w.dpy, c.keysym))
		go w.handle(&ev)
		select {
		case got := <-w.events:
			if got != c.want {
				t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("%s: no event", c.name)
		}
	}
}

// TestACopyIsWhatAPasteReads: text a window copies to the clipboard or to the
// primary selection is the paste that window, and another one, posts when asked
// for that selection, a text past one plain request among them
func TestACopyIsWhatAPasteReads(t *testing.T) {
	xvfb(t)
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	var wins [2]*Window
	for i := range wins {
		w, err := Open(cfg)
		if err != nil {
			t.Skip(err)
		}
		defer w.Close()
		wins[i] = w
	}
	pasted := func(w *Window, sel Selection) string {
		w.Paste(sel)
		for until := time.After(10 * time.Second); ; {
			select {
			case ev := <-w.Events():
				if ev.Type == terminal.EventPaste {
					return ev.Text
				}
			case <-until:
				return "no paste"
			}
		}
	}
	for _, c := range []struct {
		sel  Selection
		text string
	}{
		{Clipboard, "héllo\nworld ✓"},
		{Primary, "selected"},
		{Clipboard, strings.Repeat("0123456789abcdef", 1<<16)},
	} {
		wins[0].Copy(c.sel, c.text)
		for i, w := range wins { // its own paste first: the copy is then the server's to hand on
			if got := pasted(w, c.sel); got != c.text {
				t.Errorf("selection %d, window %d: pasted %d bytes, %.20q; want the %d copied", c.sel, i, len(got), got, len(c.text))
			}
		}
	}
	if got := pasted(wins[1], Primary); got != "selected" {
		t.Errorf("after a copy to the clipboard the primary selection pastes %.20q, want its own text", got)
	}
}

// TestARequestorThatIsGoneEndsNothing: an answer to a selection's requestor whose
// window no longer exists is an X error, which Xlib ends the process on, dropped
func TestARequestorThatIsGoneEndsNothing(t *testing.T) {
	xvfb(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	w.offer(Clipboard, "text")
	for _, target := range []uintptr{w.targets, w.utf8} {
		var ev xEvent
		at := func(off uintptr) *uintptr { return (*uintptr)(unsafe.Add(unsafe.Pointer(&ev), off)) }
		*(*int32)(unsafe.Pointer(&ev)) = xSelectionRequest
		*at(24), *at(32), *at(40) = w.dpy, w.win, 0x7ffffff0 // a window of no client's
		*at(48), *at(56), *at(64) = w.selections[Clipboard], target, w.pasteAtom
		w.handle(&ev)
		xSync(w.dpy, 0) // the errors are in by its return
	}
}

// TestTheTitleSetIsTheWindowsName: a title set while the window is open is the
// name a window manager reads, in UTF-8
func TestTheTitleSetIsTheWindowsName(t *testing.T) {
	xvfb(t)
	w, err := Open(Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10})
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dpy := xOpenDisplay(0)
	if dpy == 0 {
		t.Skip("no display")
	}
	defer xCloseDisplay(dpy)
	const title = "ünï ✓"
	w.SetTitle(title)
	var got string
	for until := time.Now().Add(5 * time.Second); got != title && time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		var kind uintptr
		var format int32
		var n, after uint64
		var data *byte
		xGetWindowProperty(dpy, w.win, xInternAtom(dpy, "_NET_WM_NAME", 0), 0, propWhole, 0, 0, &kind, &format, &n, &after, &data)
		if data != nil {
			got = string(unsafe.Slice(data, n))
			xFree(data)
		}
	}
	if got != title {
		t.Errorf("the window is named %q, want %q", got, title)
	}
}

// TestTheWindowDrawsWithEachGLLibraryThatLoads: desktop OpenGL takes the context
// and the shaders GLES 2 takes, so the window draws with GL on a system that has it
// and no GLES, as a Steam Linux Runtime
func TestTheWindowDrawsWithEachGLLibraryThatLoads(t *testing.T) {
	xvfb(t)
	all := glLibs
	t.Cleanup(func() { glLibs, loaded.done = all, false }) // the next test binds the first again
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	for i := range all {
		glLibs, loaded.done = all[i:i+1], false
		if load(); loaded.gl == nil {
			t.Logf("not on this system: %v", loaded.noGL)
			continue
		}
		w, err := openWith(cfg, "gl")
		if err != nil {
			t.Errorf("%s: %v", all[i].path, err)
			continue
		}
		w.Flush(make([]terminal.Cell, cfg.Cols*cfg.Rows), cfg.Cols, cfg.Rows)
		w.present()
		w.release()
	}
}

// TestTheServerCopiesTheFramesWhereGLRunsOnTheCPUOrNotAtAll: a GL renderer of a
// GPU's draws, but where the renderer is the CPU's, as Xvfb's llvmpipe, or no GL
// library loads, the window opens all the same and the X server copies its frames
func TestTheServerCopiesTheFramesWhereGLRunsOnTheCPUOrNotAtAll(t *testing.T) {
	for renderer, cpu := range map[string]bool{
		"llvmpipe (LLVM 19.1.1, 256 bits)": true,
		"softpipe":                         true,
		"zink Vulkan 1.3(llvmpipe (LLVM 15.0.7, 256 bits))":  true,
		"AMD Radeon RX 6800 (radeonsi, navi21, LLVM 19.1.1)": false,
		"Mesa Intel(R) UHD Graphics 620 (KBL GT2)":           false,
		"NVIDIA GeForce RTX 3080/PCIe/SSE2":                  false,
		"virgl (Mesa Intel(R) UHD Graphics 620 (KBL GT2))":   false,
	} {
		if software(renderer) != cpu {
			t.Errorf("%q runs on the CPU: %v, want %v", renderer, !cpu, cpu)
		}
	}
	xvfb(t)
	all := glLibs
	t.Cleanup(func() { glLibs, loaded.done = all, false })
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	for _, libs := range [][]glLib{all, nil} {
		glLibs, loaded.done = libs, false
		load()
		w := newWindow(cfg)
		if err := w.open(cfg); err != nil {
			t.Fatalf("with %d GL libraries to try: %v", len(libs), err)
		}
		if _, ok := w.presenter.(*ximage); !ok {
			t.Errorf("with %d GL libraries to try, %v, the window shows frames by %T", len(libs), loaded.noGL, w.presenter)
		}
		w.release()
	}
}

// TestTheWindowShowsTheRastersPixels: whatever a frame changed, no row, one, some,
// all, or rows that moved, the window shows the frame glyph.Raster draws, pixel for
// pixel, by GL or by the X server's copy, having taken what changed alone; the copy
// leaves black what a frame a zoom shrank leaves of the window, and follows a new
// raster
func TestTheWindowShowsTheRastersPixels(t *testing.T) {
	xvfb(t)
	for _, with := range presenters {
		t.Run(with, func(t *testing.T) {
			runtime.LockOSThread() // a subtest's goroutine is its own, and so is GL's thread
			defer runtime.UnlockOSThread()
			cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 8, Rows: 9, Zoom: glyph.Zoom{Least: 4, Most: 40, Step: 0.5}}
			w, err := openWith(cfg, with)
			if err != nil {
				t.Skip(err)
			}
			defer w.release()
			p, scrolled := newPlayer(cfg), 0
			show := func(k int) {
				t.Helper()
				w.Flush(p.cells, cfg.Cols, cfg.Rows)
				w.present()
				holds(t, w, p.cells, cfg.Cols, cfg.Rows, k, image.Rectangle{})
			}
			for k := range 24 {
				p.step(k)
				show(k)
				if moved, _ := w.raster.Changed(); moved.By != 0 {
					scrolled++
				}
			}
			if scrolled != 8 {
				t.Errorf("%d frames moved rows, want the 8 that a step moved them in", scrolled)
			}
			if with == "gl" { // which filters a zoomed cell the raster draws at the strike's
				return
			}
			w.zoom(1 / zoomStep)
			holds(t, w, p.cells, cfg.Cols, cfg.Rows, 24, image.Rectangle{})
			p.step(1)
			show(25)
			w.raster = glyph.NewRaster(w.atlas) // as a zoom to another strike at the same cell
			w.recell()
			p.step(1)
			show(26)
		})
	}
}

// TestRowsMovedFromUnderAnotherWindowAreDrawn: rows the X server moves from where
// another window covers this one have no pixels to bring: the window hears of them
// before its next frame and draws them
func TestRowsMovedFromUnderAnotherWindowAreDrawn(t *testing.T) {
	xvfb(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 12}
	w, err := openWith(cfg, "ximage")
	if err != nil {
		t.Skip(err)
	}
	defer w.release()
	p := newPlayer(cfg)
	w.Flush(p.cells, cfg.Cols, cfg.Rows)
	w.present()
	over := image.Rect(10*w.cw, 6*w.ch, 20*w.cw, 9*w.ch)
	cover := xCreateSimpleWindow(w.dpy, xRootWindow(w.dpy, xDefaultScreen(w.dpy)), int32(over.Min.X), int32(over.Min.Y),
		uint32(over.Dx()), uint32(over.Dy()), 0, 0, 0xffffff)
	defer xDestroyWindow(w.dpy, cover)
	xMapWindow(w.dpy, cover)
	xSync(w.dpy, 0)
	w.pump()
	for k := range 4 {
		p.step(4)
		w.Flush(p.cells, cfg.Cols, cfg.Rows)
		w.present()
		if moved, _ := w.raster.Changed(); moved.By != 1 {
			t.Fatalf("frame %d moved %v, want its rows up by one", k, moved)
		}
		w.pump()
		holds(t, w, p.cells, cfg.Cols, cfg.Rows, k, over)
	}
}

// shown is the window's pixels as the server holds them, R, G and B, a swap of
// GL's waited on
func shown(t *testing.T, w *Window) (rgb []byte) {
	t.Helper()
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xGetImage func(dpy, d uintptr, x, y int32, w, h uint32, planes uint64, format int32) *xImage
	var xDestroyImage func(img *xImage) int32
	purego.RegisterLibFunc(&xGetImage, lib, "XGetImage")
	purego.RegisterLibFunc(&xDestroyImage, lib, "XDestroyImage")
	if _, ok := w.presenter.(*gpu); ok {
		glFinish()
		xSync(w.dpy, 0)
	}
	img := xGetImage(w.dpy, w.win, 0, 0, uint32(w.winW), uint32(w.winH), ^uint64(0), zPixmap)
	if img == nil {
		t.Fatal("the window's pixels cannot be read")
	}
	defer xDestroyImage(img)
	v := xDefaultVisual(w.dpy, xDefaultScreen(w.dpy))
	got := unsafe.Slice(img.data, int(img.bytesPerLine)*w.winH)
	for y := range w.winH {
		for x := range w.winW {
			p := binary.LittleEndian.Uint32(got[y*int(img.bytesPerLine)+x*4:])
			if img.byteOrder != lsbFirst {
				p = bits.ReverseBytes32(p)
			}
			for _, m := range []uint64{v.red, v.green, v.blue} {
				rgb = append(rgb, byte(uint64(p)&m>>bits.TrailingZeros64(m)))
			}
		}
	}
	return rgb
}

// holds compares what the window shows, but for what over covers, with what an RGBA
// raster draws of frame at the window's cell, centered, and black around it
func holds(t *testing.T, w *Window, frame []terminal.Cell, cols, rows, k int, over image.Rectangle) {
	t.Helper()
	ref := glyph.NewRaster(w.atlas)
	ref.SetCell(w.cw, w.ch)
	ref.Flush(frame, cols, rows)
	pw, ph := ref.Bounds()
	fx, fy := (w.winW-pw)/2, (w.winH-ph)/2
	got := shown(t, w)
	for y := range w.winH {
		for x := range w.winW {
			want := []byte{0, 0, 0}
			if x >= fx && x < fx+pw && y >= fy && y < fy+ph {
				want = ref.Pix()[((y-fy)*pw+x-fx)*4:][:3]
			}
			if at := (y*w.winW + x) * 3; !bytes.Equal(got[at:at+3], want) && !image.Pt(x, y).In(over) {
				t.Fatalf("frame %d: pixel %d,%d is %v, want %v", k, x, y, got[at:at+3], want)
			}
		}
	}
}

// xvfb starts an X server of the test's own, with no window manager, and makes it
// the display; a machine with none to start, or no Xlib, skips
func xvfb(t *testing.T) {
	t.Helper()
	path, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("no Xvfb to open a window on")
	}
	if err := load(); err != nil {
		t.Skip(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// -noreset: a server that starts over as its last client goes refuses the next
	cmd := exec.Command(path, "-displayfd", "3", "-noreset", "-screen", "0", "640x480x24", "-nolisten", "tcp")
	cmd.ExtraFiles = []*os.File{w}
	err = cmd.Start()
	w.Close()
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() {
		cmd.Process.Signal(syscall.SIGTERM) // it removes its socket and lock as it goes
		cmd.Wait()
	})
	r.SetReadDeadline(time.Now().Add(10 * time.Second))
	number, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Skipf("Xvfb named no display: %v", err)
	}
	t.Setenv("DISPLAY", ":"+strings.TrimSpace(number))
	t.Setenv("LIBGL_ALWAYS_SOFTWARE", "1")
}

// presenters are what a benchmark or a test shows frames by: GL, whatever its
// renderer, and the X server's copy
var presenters = []string{"gl", "ximage"}

// openWith opens a window that shows its frames by the presenter named, whatever
// GL's renderer
func openWith(cfg Config, with string) (*Window, error) {
	w := newWindow(cfg)
	if err := w.create(cfg); err != nil {
		return nil, err
	}
	var err error
	switch {
	case with == "ximage":
		var x *ximage
		if x, err = newXImage(w.dpy, w.win); err == nil {
			w.presenter = x
		}
	case loaded.gl == nil:
		err = loaded.noGL
	default:
		var g *gpu
		if g, err = newGPU(w.dpy); err == nil {
			w.presenter = g
			err = g.attach(w.win)
		}
	}
	if err != nil {
		w.release()
		return nil, err
	}
	w.recell()
	return w, nil
}

// benchWindow opens the window a benchmark draws in, showing frames by the
// presenter named and never waiting on the display's refresh, and how a frame is
// finished: on the GPU, or held by the server, the copy's own wait. Under a
// compositor the swap still waits.
func benchWindow(b *testing.B, cfg Config, with string) (*Window, func()) {
	if os.Getenv("DISPLAY") == "" {
		b.Skip("no X display")
	}
	if err := load(); err != nil {
		b.Skip(err)
	}
	w, err := openWith(cfg, with)
	if err != nil {
		b.Skip(err)
	}
	if g, ok := w.presenter.(*gpu); ok {
		eglSwapInterval(g.display, 0)
		return w, glFinish
	}
	return w, func() {}
}
