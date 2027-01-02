//go:build linux || freebsd

package window

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"iter"
	"maps"
	"math"
	"math/bits"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/atlas"
	"github.com/lixenwraith/terminal/glyph"
	"golang.org/x/sys/unix"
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

// TestThePointersLeavingIsPosted: where every motion is asked for the window posts that
// the pointer left it, and its next move in whatever cell; not in a drag, which is followed
// past the edge until its button comes up, nor as another program grabs the pointer, nor
// where less is asked for
func TestThePointersLeavingIsPosted(t *testing.T) {
	xvfb(t)
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var warp func(dpy, from, to uintptr, x, y int32, w, h uint32, toX, toY int32) int32
	var grab func(dpy, win uintptr, owner int32, mask uint32, pointer, keyboard int32, confine, cursor uintptr, time uint64) int32
	purego.RegisterLibFunc(&warp, lib, "XWarpPointer")
	purego.RegisterLibFunc(&grab, lib, "XGrabPointer")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	other := xOpenDisplay(0) // a second program
	defer func() { xCloseDisplay(other) }()
	root := xRootWindow(w.dpy, xDefaultScreen(w.dpy))
	to := func(x, y int32) { warp(w.dpy, 0, root, 0, 0, 0, 0, x, y) }
	crosses := func(mode int32, state uint32) {
		var ev xEvent
		*(*int32)(unsafe.Pointer(&ev)) = xLeaveNotify
		ev[3], ev[4] = int64(w.dpy), int64(w.win)
		*(*int32)(unsafe.Add(unsafe.Pointer(&ev), 80)), *(*uint32)(unsafe.Add(unsafe.Pointer(&ev), 96)) = mode, state
		w.handle(&ev)
	}
	move := terminal.Event{Type: terminal.EventMouse, MouseX: 100 / 12, MouseY: 100 / 24, MouseAction: terminal.MouseActionMove}
	left := terminal.Event{Type: terminal.EventMouseLeave}
	w.SetPointerMode(true, true)
	to(500, 400)
	for _, c := range []struct {
		name string
		do   func()
		want []terminal.Event
	}{
		{"it comes in", func() { to(100, 100) }, []terminal.Event{move}},
		{"it leaves", func() { to(500, 400) }, []terminal.Event{left}},
		{"it comes back to the cell it was in", func() { to(100, 100) }, []terminal.Event{move}},
		{"another program grabs it", func() {
			grab(other, xRootWindow(other, xDefaultScreen(other)), 0, 0, 1, 1, 0, 0, 0)
			xSync(other, 0)
		}, nil},
		{"and is gone", func() { xCloseDisplay(other); other = xOpenDisplay(0) }, nil},
		{"a drag crosses the edge", func() { crosses(0, stateButton1) }, nil},
		{"its button comes up there", func() { crosses(2, 0) }, []terminal.Event{left}},
		{"only buttons are asked for", func() { w.SetPointerMode(true, false); to(110, 110); to(500, 400) }, nil},
	} {
		c.do()
		xSync(w.dpy, 0)
		w.pump()
		var got []terminal.Event
		for len(w.events) > 0 {
			got = append(got, <-w.events)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: posted %+v, want %+v", c.name, got, c.want)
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

// TestFullScreenIsTheManagersToGive: SetFullscreen asks the window manager by a message
// to the root window, whatever Config.NoFullscreenChords is, and Fullscreen is what the
// manager last wrote on the window; with none, neither that nor Config.Fullscreen has
// Fullscreen say more than false
func TestFullScreenIsTheManagersToGive(t *testing.T) {
	xvfb(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10, Fullscreen: true, NoFullscreenChords: true}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	// says is what Fullscreen reads once the window has every event the server sent it
	says := func(when string, want bool) {
		t.Helper()
		xSync(w.dpy, 0)
		if w.pump(); w.Fullscreen() != want {
			t.Errorf("%s: Fullscreen is %v, want %v", when, !want, want)
		}
	}
	ask := func(on bool) {
		w.SetFullscreen(!on)
		w.SetFullscreen(on) // the last of two holds
		<-w.told
		w.heed()
	}
	w.settle(false)
	says("opened in full screen with no manager", false)
	ask(true)
	says("asked for with no manager", false)

	manager := xOpenDisplay(0)
	defer xCloseDisplay(manager)
	root := xRootWindow(manager, xDefaultScreen(manager))
	xSelectInput(manager, root, xManagerMask)
	xSync(manager, 0) // it hears the root window from here
	state, full := xInternAtom(manager, "_NET_WM_STATE", 0), xInternAtom(manager, "_NET_WM_STATE_FULLSCREEN", 0)
	for _, on := range []bool{true, false} {
		ask(on)
		says("asked for and not given yet", !on)
		var ev xEvent
		for xSync(manager, 0); xPending(manager) > 0 && ev.int32At(0) != xClientMessage; {
			xNextEvent(manager, &ev)
		}
		want := []uint64{uint64(w.win), uint64(state), 32, 0, uint64(full), 0, 1}
		if on {
			want[3] = 1
		}
		got := []uint64{ev.uint64At(32), ev.uint64At(40), uint64(ev.int32At(48)), ev.uint64At(56), ev.uint64At(64), ev.uint64At(72), ev.uint64At(80)}
		if ev.int32At(0) != xClientMessage || !slices.Equal(got, want) {
			t.Errorf("asked for %v the manager heard event %d of %v, want a message of %v", on, ev.int32At(0), got, want)
		}
		if on {
			writes(manager, w, "ABOVE", "FULLSCREEN")
		} else {
			writes(manager, w, "ABOVE")
		}
		says("given", on)
	}
	writes(manager, w, "FULLSCREEN")
	says("by the manager's own shortcut", true)
	writes(manager, w)
	says("and back", false)
}

// writes has a manager, on a connection of its own, write a window's states by the ends of
// their names, which the window has heard of by the return
func writes(manager uintptr, w *Window, names ...string) {
	atoms := make([]uintptr, len(names)+1)
	for i, name := range names {
		atoms[i] = xInternAtom(manager, "_NET_WM_STATE_"+name, 0)
	}
	xChangeProperty(manager, w.win, xInternAtom(manager, "_NET_WM_STATE", 0), xaAtom, 32, propModeReplace, &atoms[0], int32(len(names)))
	xSync(manager, 0)
	xSync(w.dpy, 0)
	w.pump()
}

// TestMaximizedIsWhatTheManagerLastWrote: Maximized is so both ways and by neither alone, and in
// full screen what it was before, whether its manager keeps that written or, as openbox, does not;
// a window opened with Config.Maximized says no while no manager has written that, and once one
// has given it back its size
func TestMaximizedIsWhatTheManagerLastWrote(t *testing.T) {
	xvfb(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10, Maximized: true}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	manager := xOpenDisplay(0)
	defer xCloseDisplay(manager)
	xSync(w.dpy, 0)
	if w.pump(); w.Maximized() {
		t.Error("opened with no manager, the window says it is maximized")
	}
	for _, c := range []struct {
		states string
		want   bool
	}{
		{"MAXIMIZED_VERT MAXIMIZED_HORZ", true},
		{"", false},
		{"FULLSCREEN", false},
		{"MAXIMIZED_VERT", false},
		{"MAXIMIZED_HORZ ABOVE MAXIMIZED_VERT", true},
		{"MAXIMIZED_HORZ", false},
		{"MAXIMIZED_VERT MAXIMIZED_HORZ FULLSCREEN", true},
		{"FULLSCREEN", true},
		{"", false},
	} {
		if writes(manager, w, strings.Fields(c.states)...); w.Maximized() != c.want {
			t.Errorf("its states %q, Maximized is %v, want %v", c.states, !c.want, c.want)
		}
	}
}

// TestTheManagerIsToldTheCellAZoomLeaves: the size hints step by the zoomed cell, from a
// base the window's size is already a whole step from, so that no manager resizes it for
// them, and from none once its manager sized it; a window maximized or in full screen is
// left as it is, its hints told as it is given back
func TestTheManagerIsToldTheCellAZoomLeaves(t *testing.T) {
	xvfb(t)
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xResizeWindow func(dpy, win uintptr, w, h uint32) int32
	purego.RegisterLibFunc(&xResizeWindow, lib, "XResizeWindow")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	manager := xOpenDisplay(0)
	defer xCloseDisplay(manager)
	hints := xInternAtom(manager, "WM_NORMAL_HINTS", 0)
	hears := func(dpy uintptr) { // what was asked on dpy, once the server has done it
		xSync(dpy, 0)
		xSync(w.dpy, 0)
		w.pump()
	}
	zoom := func(px float64) {
		w.SetCell(px)
		<-w.told
		w.heed()
		hears(w.dpy)
	}
	size := func(width, height uint32) {
		xResizeWindow(manager, w.win, width, height)
		hears(manager)
	}
	states := func(names ...string) { writes(manager, w, names...) }
	type told struct{ incW, incH, baseW, baseH, minW, minH int64 }
	for _, c := range []struct {
		name string
		do   func()
		want told
	}{
		{"as it opens, 240x240", func() {}, told{12, 24, 0, 0, 12, 24}},
		{"a cell it holds whole ones of", func() { zoom(16) }, told{8, 16, 0, 0, 8, 16}},
		{"one it does not", func() { zoom(36) }, told{18, 36, 6, 24, 24, 60}},
		{"its manager sizes it", func() { size(18*9+6, 36*3+24) }, told{18, 36, 0, 0, 18, 36}},
		{"a cell larger than it", func() { size(60, 60); zoom(96) }, told{48, 96, 12, 60, 60, 60}},
		{"maximized", func() { states("MAXIMIZED_HORZ"); size(601, 401); zoom(16) }, told{48, 96, 12, 60, 60, 60}},
		{"given back", func() { states("ABOVE"); size(240, 240) }, told{8, 16, 0, 0, 8, 16}},
		{"in full screen", func() { states("FULLSCREEN"); size(640, 480); zoom(36) }, told{8, 16, 0, 0, 8, 16}},
		{"and back", func() { size(240, 240); states() }, told{18, 36, 0, 0, 18, 36}},
		{"another state alone", func() { zoom(0); zoom(36); states("ABOVE") }, told{18, 36, 6, 24, 24, 60}},
	} {
		c.do()
		xSync(w.dpy, 0) // the last hints are the server's
		var kind uintptr
		var format int32
		var n, after uint64
		var data *byte
		xGetWindowProperty(manager, w.win, hints, 0, 18, 0, 0, &kind, &format, &n, &after, &data)
		if data == nil || n != 18 {
			t.Fatalf("%s: %d words of hints", c.name, n)
		}
		h := unsafe.Slice((*int64)(unsafe.Pointer(data)), n) // as ICCCM lays out WM_SIZE_HINTS
		if got := (told{h[9], h[10], h[15], h[16], h[5], h[6]}); got != c.want {
			t.Errorf("%s: the manager is told %+v, want %+v", c.name, got, c.want)
		}
		xFree(data)
	}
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
	keycode := keycodes(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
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
			stroke(w, keycode(w.dpy, c.keysym), c.state)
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
	layout(t, "us,de")
	keycode := keycodes(t)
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
	const second, altGr = 1 << 13, 1 << 7 // the second group, German, and its third level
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
		{"€ on the German e", 'e', second | altGr, full(terminal.KeyRune, '€', 0, 'e', "€", 0)},
		{"keypad 1, num lock on", 0xffb1, stateMod2, full(terminal.KeyKP1, 0, 0, 0, "1", terminal.ModNumLock)},
		{"left shift going down", 0xffe1, 0, full(terminal.KeyLeftShift, 0, 0, 0, "", terminal.ModShift)},
	} {
		go w.handle(keyEvent(w, xKeyPress, keycode(w.dpy, c.keysym), c.state, 0))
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

// TestAKeyTypesWhatItsLayoutAndTheInputMethodMakeOfIt: a letter of a layout of
// legacy keysyms, and the one a dead key or a Compose sequence ends in, posts the
// character typed: as its key at presses, and in full as the text of the key that
// typed it, with its release; the keys before it in a sequence post nothing
func TestAKeyTypesWhatItsLayoutAndTheInputMethodMakeOfIt(t *testing.T) {
	xvfb(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// row is the keys from one keycode to another, on every layout a row of letters
	row := func(from, to uint32) (codes []uint32) {
		for ; from <= to; from++ {
			codes = append(codes, from)
		}
		return codes
	}
	const deadAcute, compose = "\u0301", 108 // the right Alt
	for _, c := range []struct {
		name   string
		layout []string
		codes  []uint32
		types  string
		keys   string // the characters of the keys that type them
	}{
		{"Russian", []string{"ru"}, slices.Concat(row(24, 35), row(38, 48), row(52, 60)),
			"йцукенгшщзхъфывапролджэячсмитьбю", "йцукенгшщзхъфывапролджэячсмитьбю"},
		{"Greek", []string{"gr"}, slices.Concat(row(25, 33), row(38, 46), row(52, 58)),
			"ςερτυθιοπασδφγηξκλζχψωβνμ", "ςερτυθιοπασδφγηξκλζχψωβνμ"},
		{"a Greek tonos, then α and ω", []string{"gr"}, []uint32{47, 38, 47, 55}, "άώ", "αω"},
		{"a Spanish dead acute, then e, then e alone", []string{"es"}, []uint32{48, 26, 26}, "ée", "ee"},
		{"a dead acute, then the space that types it", []string{"es"}, []uint32{48, 65}, "'", " "},
		{"a dead acute pressed twice", []string{"es"}, []uint32{48, 48}, "´", "\x00"},
		{"Compose, o, c", []string{"us", "-option", "compose:ralt"}, []uint32{compose, 32, 54}, "©", "c"},
	} {
		layout(t, c.layout...)
		cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
		w := newWindow(cfg)
		if err := w.open(cfg); err != nil {
			t.Skip(err)
		}
		for _, report := range []terminal.KeyReport{terminal.KeyReportPresses, terminal.KeyReportFull | terminal.KeyReportReleases} {
			var want []terminal.Event
			keys := []rune(c.keys)
			for i, r := range []rune(c.types) {
				ev := terminal.Event{Type: terminal.EventKey, Key: terminal.KeyRune, Rune: r}
				if report != terminal.KeyReportPresses {
					ev.Rune, ev.Text, ev.Report = keys[i], string(r), terminal.KeyReportFull
					release := ev
					release.Action = terminal.KeyRelease
					want = append(want, ev, release)
					continue
				}
				want = append(want, ev)
			}
			w.keys.Ask(report, terminal.KeySourceHost, true)
			// Focus leaves, and the keys come back with no word of it, as with no window manager
			w.handle(keyEvent(w, xFocusIn, 0, 0, 0))
			w.handle(keyEvent(w, xFocusOut, 0, 0, 0))
			posted(w)
			for _, code := range c.codes {
				stroke(w, code, 0)
			}
			if got := posted(w); !slices.Equal(got, want) {
				t.Errorf("%s, %v: posted %+v, want %+v", c.name, report, got, want)
			}
		}
		w.release()
	}
	if now := setlocale(lcCType, nil); now != "C" {
		t.Errorf("the windows left the process the locale %q, want its own, C", now)
	}
}

// TestACtrlChordAfterADeadKeyIsTheChord: Ctrl with a letter the dead key before it
// would mark types nothing and is the chord it is alone
func TestACtrlChordAfterADeadKeyIsTheChord(t *testing.T) {
	xvfb(t)
	layout(t, "es")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	for report, want := range map[terminal.KeyReport]terminal.Event{
		terminal.KeyReportPresses: {Type: terminal.EventKey, Key: terminal.KeyCtrlC},
		terminal.KeyReportFull: {Type: terminal.EventKey, Key: terminal.KeyRune, Rune: 'c', Modifiers: terminal.ModCtrl,
			Report: terminal.KeyReportFull},
	} {
		w.keys.Ask(report, terminal.KeySourceHost, true)
		posted(w)
		stroke(w, 48, 0) // the dead acute, then C
		stroke(w, 54, stateControl)
		if got := posted(w); !slices.Equal(got, []terminal.Event{want}) {
			t.Errorf("%v: posted %+v, want %+v", report, got, want)
		}
	}
}

// TestWithNoInputMethodTheLayoutTypes: where no input method opens, neither the one
// XMODIFIERS names nor Xlib's own, a layout's letters are typed all the same, and
// a dead key alone types nothing; where the one named has no server, Xlib's own
// composes
func TestWithNoInputMethodTheLayoutTypes(t *testing.T) {
	xvfb(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	open := xOpenIM
	t.Cleanup(func() { xOpenIM = open })
	for _, c := range []struct {
		name, layout string
		named        string
		none         bool
		codes        []uint32
		types        string
	}{
		{"none, Russian", "ru", "", true, []uint32{38, 39, 40}, "фыв"},
		{"none, Spanish", "es", "", true, []uint32{48, 26}, "e"},
		{"one with no server, Spanish", "es", "@im=none-such", false, []uint32{48, 26}, "é"},
	} {
		t.Setenv("XMODIFIERS", c.named)
		if xOpenIM = open; c.none {
			xOpenIM = func(dpy, db, name, class uintptr) uintptr { return 0 }
		}
		layout(t, c.layout)
		cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
		w := newWindow(cfg)
		if err := w.open(cfg); err != nil {
			t.Skip(err)
		}
		posted(w)
		for _, code := range c.codes {
			stroke(w, code, 0)
		}
		var typed []rune
		for _, ev := range posted(w) {
			typed = append(typed, ev.Rune)
		}
		if string(typed) != c.types {
			t.Errorf("%s: typed %q, want %q", c.name, string(typed), c.types)
		}
		w.release()
	}
}

// TestWhatAnInputMethodsServerDoesWithAKey: a key a server takes posts nothing
// until it hands the key back or types it, and is then held until it comes up,
// whether or not the server keeps the release; other text it sends is of no key; and
// as the server goes the window reads its keys through another method
func TestWhatAnInputMethodsServerDoesWithAKey(t *testing.T) {
	xvfb(t)
	layout(t, "ru")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	w := newWindow(cfg)
	if err := w.open(cfg); err != nil {
		t.Skip(err)
	}
	defer w.release()
	if w.im == 0 {
		t.Skip("no input method to stand in for")
	}
	filter, read := xFilterEvent, xutf8LookupString
	defer func() { xFilterEvent, xutf8LookupString = filter, read }()
	// The server is the test: whether it keeps the next event, and the text it sent
	var keeps, goes bool
	var sent string
	xFilterEvent = func(ev *xEvent, win uintptr) int32 {
		if goes {
			imEnded(w.im, 0, 0)
		}
		if keeps {
			return 1
		}
		return 0
	}
	xutf8LookupString = func(ic uintptr, ev *xEvent, buf *byte, size int32, _ *uint64, _ uintptr) int32 {
		if len(sent) <= int(size) {
			copy(unsafe.Slice(buf, size), sent)
		}
		return int32(len(sent))
	}
	w.keys.Ask(terminal.KeyReportReleases, terminal.KeySourceHost, true)
	posted(w)
	const f = 38 // ф
	take := func(kind int32, time uint64) { keeps = true; w.handle(keyEvent(w, kind, f, 0, time)) }
	back := func(kind int32, time uint64) { keeps = false; w.handle(keyEvent(w, kind, f, 0, time)) }
	// text is what a server sends, at no time, or Xlib composes, at the time of the press it took
	text := func(s string, time uint64) { keeps, sent = false, s; w.handle(keyEvent(w, xKeyPress, 0, 0, time)) }
	key := func(r rune, a terminal.KeyAction, lost bool) terminal.Event {
		return terminal.Event{Type: terminal.EventKey, Key: terminal.KeyRune, Rune: r, Action: a, Lost: lost}
	}
	const press, repeat, release = terminal.KeyPress, terminal.KeyRepeat, terminal.KeyRelease
	long := strings.Repeat("你", 50) // past the first buffer
	var typed []terminal.Event
	for _, r := range long {
		typed = append(typed, key(r, press, false), key(r, release, true))
	}
	long += "\n" // which is no character a key types
	for _, c := range []struct {
		name string
		do   func()
		want []terminal.Event
	}{
		{"it takes a key", func() { take(xKeyPress, 10) }, nil},
		{"and hands it back", func() { back(xKeyPress, 10) }, []terminal.Event{key('ф', press, false)}},
		{"it takes the release", func() { take(xKeyRelease, 20) }, []terminal.Event{key('ф', release, false)}},
		{"and hands it back", func() { back(xKeyRelease, 20) }, nil},
		{"it types a key it took", func() { take(xKeyPress, 30); text("ф", 0) }, []terminal.Event{key('ф', press, false)}},
		{"and repeats it", func() { take(xKeyPress, 40); text("ф", 0) }, []terminal.Event{key('ф', repeat, false)}},
		{"and has a repeat as the key comes up", func() { take(xKeyPress, 50); take(xKeyRelease, 60) }, nil},
		{"and types that first", func() { text("ф", 0); back(xKeyRelease, 60) },
			[]terminal.Event{key('ф', repeat, false), key('ф', release, false)}},
		{"it sends other text", func() { take(xKeyPress, 70); text(long, 0); back(xKeyRelease, 80) }, typed},
		{"Xlib composes two characters", func() { take(xKeyPress, 90); text("а\u0301", 90); back(xKeyRelease, 100) },
			[]terminal.Event{key('а', press, false), key('а', release, true), key('\u0301', press, false), key('\u0301', release, false)}},
		{"it keeps the release of the paste's chord", func() {
			const insert = 118
			keeps = false
			w.handle(keyEvent(w, xKeyPress, insert, stateShift, 110))
			keeps = true
			w.handle(keyEvent(w, xKeyRelease, insert, stateShift, 120))
			if w.pasteKey != 0 {
				t.Error("the chord's next press would be a repeat, which pastes nothing")
			}
		}, nil},
		{"it goes", func() {
			was := w.im
			goes = true
			take(xKeyPress, 130)
			if goes, xFilterEvent, xutf8LookupString = false, filter, read; w.im == 0 || w.im == was {
				t.Error("its server gone, the window opened no other method")
			}
			stroke(w, f, 0)
		}, []terminal.Event{key('ф', press, false), key('ф', release, false)}},
	} {
		c.do()
		if got := posted(w); !slices.Equal(got, c.want) {
			t.Errorf("%s: posted %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestAChordTheConfigTurnsOffIsTheProgramsKey: with no range to zoom in, Ctrl with
// a zoom key or the wheel is the program's, and so are the paste's chords where the
// Config leaves them; each the window keeps posts nothing
func TestAChordTheConfigTurnsOffIsTheProgramsKey(t *testing.T) {
	xvfb(t)
	keycode := keycodes(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const shift, ctrl = stateShift, stateControl
	const mShift, mCtrl = terminal.ModShift, terminal.ModCtrl
	in := func(k terminal.Key, r, shifted rune, m terminal.Modifier) terminal.Event {
		return terminal.Event{Type: terminal.EventKey, Key: k, Rune: r, Shifted: shifted, Modifiers: m, Report: terminal.KeyReportFull}
	}
	zooms, pastes := []struct {
		keysym uint64
		state  uint32
		want   terminal.Event
	}{
		{'=', ctrl, in(terminal.KeyRune, '=', 0, mCtrl)}, {'=', ctrl | shift, in(terminal.KeyRune, '=', '+', mCtrl|mShift)},
		{'-', ctrl, in(terminal.KeyRune, '-', 0, mCtrl)}, {'0', ctrl, in(terminal.KeyRune, '0', 0, mCtrl)},
		{0xffab, ctrl, in(terminal.KeyKPAdd, 0, 0, mCtrl)}, {0xffad, ctrl, in(terminal.KeyKPSubtract, 0, 0, mCtrl)},
	}, []struct {
		keysym uint64
		state  uint32
		want   terminal.Event
	}{
		{'v', ctrl | shift, in(terminal.KeyRune, 'v', 'V', mCtrl|mShift)}, {0xff63, shift, in(terminal.KeyInsert, 0, 0, mShift)},
	}
	for _, c := range []struct {
		name         string
		zoom         glyph.Zoom
		noPaste      bool
		zooms, posts bool // whether the window zooms, and whether the paste's chords are keys
	}{
		{"a Config that sets nothing", glyph.Zoom{}, false, false, false},
		{"a range and NoPasteChords", glyph.Zoom{Least: 4, Most: 40, Step: 0.5}, true, true, true},
	} {
		cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10, Zoom: c.zoom, NoPasteChords: c.noPaste}
		w := newWindow(cfg)
		if err := w.open(cfg); err != nil {
			t.Skip(err)
		}
		w.keys.Ask(terminal.KeyReportFull, terminal.KeySourceHost, true)
		w.SetPointerMode(true, false)
		for i, chord := range slices.Concat(zooms, pastes) {
			posted(w)
			stroke(w, keycode(w.dpy, chord.keysym), chord.state)
			var want []terminal.Event
			if i < len(zooms) && !c.zooms || i >= len(zooms) && c.posts {
				want = []terminal.Event{chord.want}
			}
			if got := posted(w); !slices.Equal(got, want) {
				t.Errorf("%s, keysym %#x with state %#x: posted %+v, want %+v", c.name, chord.keysym, chord.state, got, want)
			}
		}
		w.handle(keyEvent(w, xButtonPress, 4, ctrl, 0)) // the wheel, whose button lies where a key's code does
		var wheel []terminal.MouseButton
		for len(w.events) > 0 {
			if ev := <-w.events; ev.Type == terminal.EventMouse && ev.Modifiers == mCtrl {
				wheel = append(wheel, ev.MouseBtn)
			}
		}
		if took := len(wheel) == 0; took != c.zooms {
			t.Errorf("%s: Ctrl with the wheel posted %v, want the zoom to take it: %v", c.name, wheel, c.zooms)
		}
		if zoomed := w.Cell() != 0; zoomed != c.zooms {
			t.Errorf("%s: the cell is %v dp, want a zoom: %v", c.name, w.Cell(), c.zooms)
		}
		w.release()
	}
}

// TestACopyIsWhatAPasteReads: text a window copies to the clipboard or to the
// primary selection is the paste that window, and another one, posts when asked
// for that selection, as long as one request of the server's carries; a longer text
// does not go, and what was copied before stays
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
		{Clipboard, strings.Repeat("x", wins[0].most)},
	} {
		if !wins[0].Copy(c.sel, c.text) || wins[0].Copy(c.sel, strings.Repeat("y", wins[0].most+1)) || wins[0].Copy(Primary+1, "z") {
			t.Fatalf("a copy of %d bytes to %d did not go, or one past %d or to no selection did", len(c.text), c.sel, wins[0].most)
		}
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

// owner is another program's window that holds a selection on a connection of its own, and
// what it makes of an ask for it: one of the ways below
type owner struct {
	dpy, win   uintptr
	how, text  string
	incr, utf8 uintptr
	rest       map[uintptr]string // what is still to come of a text in pieces, by the window it goes to
	giving     atomic.Int32       // how many of those there are
	stop, done chan struct{}
}

// ownerPiece is as much of a text as an owner gives at once
const ownerPiece = 1 << 16

// owns has another program own sel until its end is called: one that hands over text "whole",
// in "pieces" with their size named or of "unknown" size, "refuses", says "nothing", "goes" as
// it is asked, or gives one piece of the text and then says nothing, "stalls", or is "gone"
func owns(t *testing.T, sel Selection, how, text string) (o *owner) {
	t.Helper()
	o = &owner{how: how, text: text, rest: map[uintptr]string{}, stop: make(chan struct{}), done: make(chan struct{})}
	owned := make(chan struct{})
	go func() {
		defer close(o.done)
		runtime.LockOSThread()
		o.dpy = xOpenDisplay(0)
		defer func() { xCloseDisplay(o.dpy) }()
		o.win = xCreateSimpleWindow(o.dpy, xRootWindow(o.dpy, xDefaultScreen(o.dpy)), 0, 0, 1, 1, 0, 0, 0)
		o.incr, o.utf8 = xInternAtom(o.dpy, "INCR", 0), xInternAtom(o.dpy, "UTF8_STRING", 0)
		of := []uintptr{Clipboard: xInternAtom(o.dpy, "CLIPBOARD", 0), Primary: xaPrimary}[sel]
		xSetSelectionOwner(o.dpy, of, o.win, 0)
		xSync(o.dpy, 0)
		close(owned)
		for {
			for xPending(o.dpy) > 0 {
				var ev xEvent
				if xNextEvent(o.dpy, &ev); ev.int32At(0) == xSelectionRequest {
					o.asked(&ev)
				} else if ev.int32At(0) == xPropertyNotify && ev.int32At(56) == 1 { // deleted: the next piece is asked for
					o.piece(uintptr(ev.uint64At(32)), uintptr(ev.uint64At(40)))
				}
				xSync(o.dpy, 0)
			}
			select {
			case <-o.stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	<-owned
	return o
}

func (o *owner) end() {
	close(o.stop)
	<-o.done
}

func (o *owner) asked(ev *xEvent) {
	requestor, property := uintptr(ev.uint64At(40)), uintptr(ev.uint64At(64))
	switch o.how {
	case "nothing":
		return
	case "goes":
		o.goes()
		return
	case "refuses":
		property = 0
	case "whole":
		xChangeBytes(o.dpy, requestor, property, o.utf8, 8, propModeReplace, o.text, int32(len(o.text)))
	default:
		size := uintptr(len(o.text))
		if o.how == "unknown" {
			size = 0
		}
		o.rest[requestor] = o.text
		o.giving.Add(1)
		xSelectInput(o.dpy, requestor, xPropertyMask)
		xChangeProperty(o.dpy, requestor, property, o.incr, 32, propModeReplace, &size, 1)
	}
	var notify xEvent
	*(*int32)(unsafe.Pointer(&notify)) = xSelectionNotify
	notify[3], notify[4], notify[5] = int64(o.dpy), int64(requestor), int64(ev.uint64At(48))
	notify[6], notify[7], notify[8] = int64(ev.uint64At(56)), int64(property), int64(ev.uint64At(72))
	xSendEvent(o.dpy, requestor, 0, 0, &notify)
}

// goes ends the owner's window, once however many ask
func (o *owner) goes() {
	if o.win != 0 {
		xDestroyWindow(o.dpy, o.win)
		o.win = 0
	}
}

func (o *owner) piece(requestor, property uintptr) {
	rest, asked := o.rest[requestor]
	if !asked || len(rest) < len(o.text) && (o.how == "stalls" || o.how == "gone") {
		if asked && o.how == "gone" {
			o.goes()
		}
		return
	}
	piece := rest[:min(len(rest), ownerPiece)]
	if o.rest[requestor] = rest[len(piece):]; piece == "" {
		delete(o.rest, requestor)
		o.giving.Add(-1)
	}
	xChangeBytes(o.dpy, requestor, property, o.utf8, 8, propModeReplace, piece, int32(len(piece)))
}

// TestASelectionIsHandedToWhoAskedForIt: a program's ask brings the selection's text once by its
// channel, whatever pieces it comes in: nothing at once where none owns the selection or its
// owner goes, and no text of one that is too long or whose owner says nothing for a second. One
// refused in pieces is taken to its end all the same, or its owner may give no more. The
// user's own paste of it, asked for around it, is a paste each time, and the ask is none.
func TestASelectionIsHandedToWhoAskedForIt(t *testing.T) {
	xvfb(t)
	w, err := Open(Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10})
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	long := strings.Repeat("0123456789abcdé\n", 3*ownerPiece/17)
	for _, c := range []struct {
		how, text string
		sel       Selection
		most      int
		want      string
		handed    bool
		waits     time.Duration
	}{
		{how: "whole", text: "héllo\nworld ✓", most: 1 << 20, want: "héllo\nworld ✓", handed: true},
		{how: "whole", text: "selected", sel: Primary, most: len("selected"), want: "selected", handed: true},
		{how: "whole", text: "selected", most: len("selected") - 1},
		{how: "whole", text: long, most: 100},
		{how: "whole", most: 0, handed: true},
		{how: "pieces", text: long, most: len(long), want: long, handed: true},
		{how: "unknown", text: long, most: math.MaxInt, want: long, handed: true},
		{how: "pieces", text: long, most: len(long) - 1},
		{how: "unknown", text: long, most: len(long) - 1},
		{how: "refuses", text: long, most: 1 << 20, handed: true},
		{how: "goes", text: long, most: 1 << 20, handed: true},
		{how: "gone", text: long, most: 1 << 20, handed: true},
		{how: "nothing", text: long, most: 1 << 20, waits: askWait},
		{how: "stalls", text: long, most: 1 << 20, waits: askWait},
		{how: "none", most: 1 << 20, handed: true},
	} {
		t.Run(fmt.Sprintf("%s, %d bytes of %d", c.how, len(c.text), c.most), func(t *testing.T) {
			var o *owner
			if c.how != "none" {
				o = owns(t, c.sel, c.how, c.text)
				defer o.end()
			}
			pastes := 0
			if (c.how == "whole" || c.how == "pieces") && c.text != "" { // whose owner hands every one over
				pastes = 2
				w.Paste(c.sel)
			}
			start := time.Now()
			got := w.AskSelection(c.sel, c.most)
			if pastes > 0 {
				time.Sleep(50 * time.Millisecond)
				w.Paste(c.sel)
			}
			select {
			case text, handed := <-got:
				if took := time.Since(start); text != c.want || handed != c.handed || took < c.waits || took > c.waits+700*time.Millisecond {
					t.Errorf("%d bytes, %.20q, handed over %v after %v; want %d, %v, in %v", len(text), text, handed, took, len(c.want), c.handed, c.waits)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no answer")
			}
			if _, more := <-got; more {
				t.Error("a second answer")
			}
			for until := time.Now().Add(askWait / 2); c.how == "pieces" || c.how == "unknown"; time.Sleep(time.Millisecond) {
				if n := o.giving.Load(); n == 0 {
					break
				} else if time.Now().After(until) {
					t.Errorf("the owner has %d texts to give still", n)
					break
				}
			}
			for until := time.After(5 * time.Second); pastes > 0; {
				select {
				case ev := <-w.Events():
					if ev.Type != terminal.EventPaste {
						break
					}
					if pastes--; ev.Text != c.text {
						t.Errorf("the user's paste is %d bytes, %.20q; want %d", len(ev.Text), ev.Text, len(c.text))
					}
				case <-until:
					t.Fatalf("%d of the user's pastes did not come", pastes)
				}
			}
			time.Sleep(20 * time.Millisecond)
			for len(w.events) > 0 {
				if ev := <-w.events; ev.Type == terminal.EventPaste {
					t.Errorf("a paste nobody made: %.20q", ev.Text)
				}
			}
		})
	}
	if _, handed := <-w.AskSelection(Primary+1, 1); handed {
		t.Error("a selection there is not was handed over")
	}
	w.Copy(Clipboard, "its own")
	if text := <-w.AskSelection(Clipboard, 100); text != "its own" {
		t.Errorf("the window's own copy is %q", text)
	}
}

// TestAsksWithoutEndLeaveNoWindowOnTheServer: a thousand asks, some read, some refused and most
// abandoned, whether their owner answers, says nothing, is slow or is none, are no more than 16
// windows on the X server at any time, the ones past those refused at once, and none at last
func TestAsksWithoutEndLeaveNoWindowOnTheServer(t *testing.T) {
	xvfb(t)
	w, err := Open(Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10})
	if err != nil {
		t.Skip(err)
	}
	defer w.Close()
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xQueryTree func(dpy, win uintptr, root, parent *uintptr, children **byte, n *uint32) int32
	purego.RegisterLibFunc(&xQueryTree, lib, "XQueryTree")
	dpy := xOpenDisplay(0)
	defer xCloseDisplay(dpy)
	windows := func() int {
		var root, parent uintptr
		var children *byte
		var n uint32
		xQueryTree(dpy, xRootWindow(dpy, xDefaultScreen(dpy)), &root, &parent, &children, &n)
		if children != nil {
			xFree(children)
		}
		return int(n)
	}
	// settled waits until every ask has ended and the server has as many windows as it had
	settled := func(had int) (windowsLeft, asksLeft int) {
		for until := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			w.mu.Lock()
			asksLeft = len(w.wanted)
			w.mu.Unlock()
			if windowsLeft = windows() - had; asksLeft == 0 && windowsLeft <= 0 || time.Now().After(until) {
				return windowsLeft, asksLeft
			}
		}
	}
	before, most := windows(), 0
	read, refused, abandoned := 0, 0, 0
	long := strings.Repeat("x", 3*ownerPiece)
	for _, how := range []string{"whole", "pieces", "nothing", "stalls", "goes", "none"} {
		var o *owner
		if how != "none" {
			o = owns(t, Clipboard, how, long)
		}
		own := windows()
		for i := range 170 {
			got := w.AskSelection(Clipboard, len(long)-i%2) // every other text too long
			select {
			case _, handed := <-got:
				if !handed {
					refused++
				}
			default:
				if i%5 == 0 && (how == "whole" || how == "pieces") {
					<-got
					read++
				} else {
					abandoned++
				}
			}
			most = max(most, windows()-own)
		}
		if n, asks := settled(own); how != "goes" && n != 0 || asks != 0 { // whose own window went too
			t.Errorf("owner %q: %d windows of asks are left, and %d asks out", how, n, asks)
		}
		if o != nil {
			o.end()
		}
	}
	if n, _ := settled(before); n != 0 || most > asksMost || most == 0 {
		t.Errorf("%d windows more at last than before, and %d of asks at most, want none and %d", n, most, asksMost)
	}
	if read == 0 || refused == 0 || abandoned == 0 {
		t.Errorf("%d asks read, %d refused, %d abandoned; want some of each", read, refused, abandoned)
	}
}

// TestAWindowThatEndsRefusesTheAsksOut: an ask out as its window closes, or its server goes,
// is refused then, and any behind that at once
func TestAWindowThatEndsRefusesTheAsksOut(t *testing.T) {
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	for _, killed := range []bool{false, true} {
		server := xvfb(t)
		if killed && xSetIOErrorExitHandler == nil {
			t.Skip("this Xlib ends the process as a server goes")
		}
		within(t, "the window that owns the selection", func() {
			silent := newWindow(cfg) // whose events nobody takes
			if err := silent.open(cfg); err != nil {
				t.Log(err)
				return
			}
			defer silent.release()
			silent.offer(Clipboard, "never handed over")
			xSync(silent.dpy, 0)
			w, err := Open(cfg)
			if err != nil {
				t.Log(err)
				return
			}
			defer w.Close()
			out := w.AskSelection(Clipboard, 100)
			time.Sleep(50 * time.Millisecond)
			start := time.Now()
			if killed {
				kill(server, silent)
			} else {
				w.Close()
			}
			_, handed := <-out
			if took := time.Since(start); handed || took > askWait/2 {
				t.Errorf("killed %v: an ask out was handed over %v after %v", killed, handed, took)
			}
			if _, handed := <-w.AskSelection(Clipboard, 100); handed || time.Since(start) > askWait/2 {
				t.Errorf("killed %v: an ask after that was handed over %v", killed, handed)
			}
		})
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

// TestAServerKilledUnderAWindowIsItsClose: a program whose X server goes, its window
// at rest, drawing or opening its input method, is told by an EventClosed and ends by its
// own Fini; whatever shows a window's frames, its thread finds the server gone and calls
// it no more
func TestAServerKilledUnderAWindowIsItsClose(t *testing.T) {
	xvfb(t)
	if xSetIOErrorExitHandler == nil {
		t.Skip("this Xlib ends the process as a server goes")
	}
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	waits, method := forGood(t), xOpenIM
	for what, draws := range map[string]bool{"at rest": false, "drawing": true, "opening": false} {
		server := xvfb(t)
		if what == "opening" {
			xOpenIM = func(dpy, _, _, _ uintptr) uintptr { kill(server, nil); waits(dpy); return 0 }
		}
		w, err := Open(cfg)
		xOpenIM = method
		if err != nil {
			t.Skip(err)
		}
		term, p := terminal.NewWithHost(w), newPlayer(cfg)
		term.Init()
		ended := make(chan struct{})
		go func() {
			for k := 0; draws; k++ {
				select {
				case <-ended:
					return
				default:
					p.step(k)
					term.Flush(p.cells, cfg.Cols, cfg.Rows)
				}
			}
		}()
		time.Sleep(20 * time.Millisecond)
		kill(server, nil)
		within(t, what, func() {
			for term.PollEvent().Type != terminal.EventClosed {
			}
			term.Fini()
		})
		close(ended)
	}
	tell, put := xSetWMNormalHints, xPutImage
	defer func() { xSetWMNormalHints, xPutImage = tell, put }()
	for _, with := range presenters {
		server := xvfb(t)
		within(t, with, func() {
			w, err := openWith(cfg, with)
			if err != nil {
				t.Logf("%s: not run: %v", with, err)
				return
			}
			p := newPlayer(cfg)
			for k := 0; w.pump(); k++ {
				if k == 10 {
					kill(server, w) // a zoom's hints find it gone, ahead of its frame
					xSetWMNormalHints = func(uintptr, uintptr, *sizeHints) { t.Errorf("%s: hints told a server that went", with) }
					xPutImage = func(uintptr, uintptr, uintptr, *xImage, int32, int32, int32, int32, uint32, uint32) int32 {
						t.Errorf("%s: a frame put on a server that went", with)
						return 0
					}
					w.SetCell(36)
					w.heed()
					xSetWMNormalHints, xPutImage = tell, put
				}
				p.step(k)
				w.Flush(p.cells, cfg.Cols, cfg.Rows)
				w.present()
			}
			w.release()
		})
	}
}

// kill ends the display's server as a kill does, what it leaves behind too, and waits
// for w's connection to be closed, nil for none
func kill(server *os.Process, w *Window) {
	server.Kill()
	number := strings.TrimPrefix(os.Getenv("DISPLAY"), ":")
	os.Remove("/tmp/.X11-unix/X" + number)
	os.Remove("/tmp/.X" + number + "-lock")
	if w != nil {
		unix.Poll([]unix.PollFd{{Fd: xConnectionNumber(w.dpy), Events: unix.POLLIN}}, 5000)
	}
}

// within runs do on a thread of its own, for GL, whose context goes with the thread, and
// fails where that has not returned in time
func within(t *testing.T, what string, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		do()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: the program was not told, or its window did not close", what)
	}
}

// forGood is a wait of Xlib's for what never comes, as for the answer of an input method's
// server once the X server is gone
func forGood(t *testing.T) func(dpy uintptr) {
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xIfEvent func(dpy uintptr, ev *xEvent, is, arg uintptr) int32
	purego.RegisterLibFunc(&xIfEvent, lib, "XIfEvent")
	never := purego.NewCallback(func(_, _, _ uintptr) uintptr { return 0 })
	return func(dpy uintptr) { xIfEvent(dpy, new(xEvent), never, 0) }
}

// TestAServerEndedAsAWindowClosesIsItsCloseOnce: a server that goes as a window closes ends
// no program and holds none, at each call that closes one, whatever showed its frames, a
// wait on an input method's server among them; and of a hundred windows closed as theirs
// go, each that finds it gone tells of it by one EventClosed
func TestAServerEndedAsAWindowClosesIsItsCloseOnce(t *testing.T) {
	xvfb(t)
	if xSetIOErrorExitHandler == nil {
		t.Skip("this Xlib ends the process as a server goes")
	}
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	waits := forGood(t)
	terminate, method, window, display := eglTerminate, xDestroyIC, xDestroyWindow, xCloseDisplay
	restore := func() { eglTerminate, xDestroyIC, xDestroyWindow, xCloseDisplay = terminate, method, window, display }
	defer restore()
	for what, at := range map[string]func(w *Window, goes func()){
		"ahead of it": func(_ *Window, goes func()) {
			goes()
			xDestroyWindow = func(uintptr, uintptr) int32 { t.Error("a request made of a server that went"); return 0 }
		},
		"GL":               func(_ *Window, goes func()) { eglTerminate = func(d uintptr) uint32 { goes(); return terminate(d) } },
		"its input method": func(w *Window, goes func()) { xDestroyIC = func(uintptr) { goes(); waits(w.dpy) } },
		"the window": func(_ *Window, goes func()) {
			xDestroyWindow = func(d, w uintptr) int32 { goes(); return window(d, w) }
		},
		"the display": func(_ *Window, goes func()) { xCloseDisplay = func(d uintptr) int32 { goes(); return display(d) } },
	} {
		for _, with := range presenters {
			if what == "GL" && with == "ximage" {
				continue
			}
			server := xvfb(t)
			within(t, what+", "+with, func() {
				w, err := openWith(cfg, with)
				if err != nil {
					t.Logf("%s: not run: %v", with, err)
					return
				}
				dpy := w.dpy
				at(w, func() { kill(server, w) })
				w.release()
				if _, known := windows.Load(dpy); known || !w.lost {
					t.Errorf("%s, %s: found gone %v, its display still the window's %v", what, with, w.lost, known)
				}
			})
			restore()
		}
	}
	for range 10 {
		server := xvfb(t)
		wins := make([]*Window, 10)
		var opening, closing sync.WaitGroup
		for i := range wins {
			opening.Go(func() { wins[i], _ = Open(cfg) })
		}
		opening.Wait()
		within(t, "at any moment", func() {
			closing.Go(func() { time.Sleep(rand.N(time.Millisecond)); kill(server, nil) })
			for _, w := range wins {
				if w != nil {
					closing.Go(func() { time.Sleep(rand.N(2 * time.Millisecond)); w.Close() })
				}
			}
			closing.Wait()
		})
		for _, w := range wins {
			if w == nil {
				t.Error("a window did not open")
				continue
			}
			told := 0
			for len(w.events) > 0 {
				if (<-w.events).Type == terminal.EventClosed {
					told++
				}
			}
			if told > 1 || (told == 1) != w.lost {
				t.Errorf("a window that found its server gone %v told of it %d times", w.lost, told)
			}
		}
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
		_, got = property(dpy, w.win, "_NET_WM_NAME")
	}
	if got != title {
		t.Errorf("the window is named %q, want %q", got, title)
	}
}

// property is the type of a window's property, by its atom, and what it holds: its text, or its
// words as Go prints them
func property(dpy, win uintptr, name string) (kind uintptr, holds string) {
	var format int32
	var n, after uint64
	var data *byte
	xGetWindowProperty(dpy, win, xInternAtom(dpy, name, 0), 0, propWhole, 0, 0, &kind, &format, &n, &after, &data)
	if data == nil {
		return 0, ""
	}
	defer xFree(data)
	if format == 32 { // a C long each
		return kind, fmt.Sprint(unsafe.Slice((*uint64)(unsafe.Pointer(data)), n))
	}
	return kind, string(unsafe.Slice(data, n))
}

// TestAWindowNamesItsProgramAsItIsMapped: a manager finds on it, as it is asked to map it, the
// class in both parts of WM_CLASS, the program's file name for none, and the program's process
// beside the machine that runs it
func TestAWindowNamesItsProgramAsItIsMapped(t *testing.T) {
	xvfb(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	machine, err := os.Hostname()
	if err != nil {
		t.Skip(err)
	}
	maps := xMapWindow
	defer func() { xMapWindow = maps }()
	const str, cardinal = 31, 6 // the predefined atoms STRING and CARDINAL
	for class, name := range map[string]string{"org.example.App": "org.example.App", "": filepath.Base(os.Args[0])} {
		w, mapped := newWindow(Config{Font: atlas.Hack(), Cols: 8, Rows: 4}), 0
		xMapWindow = func(dpy, win uintptr) int32 {
			mapped++
			for _, want := range []struct {
				property string
				kind     uintptr
				holds    string
			}{{"WM_CLASS", str, name + "\x00" + name + "\x00"}, {"WM_CLIENT_MACHINE", str, machine}, {"_NET_WM_PID", cardinal, fmt.Sprint([]int{os.Getpid()})}} {
				if kind, holds := property(dpy, win, want.property); kind != want.kind || holds != want.holds {
					t.Errorf("with the class %q, %s is %q of type %d, want %q of %d", class, want.property, holds, kind, want.holds, want.kind)
				}
			}
			return maps(dpy, win)
		}
		if err := w.create(Config{Class: class, Cols: 8, Rows: 4}); err != nil {
			t.Fatal(err)
		}
		if w.release(); mapped != 1 {
			t.Errorf("the window was mapped %d times", mapped)
		}
	}
}

// TestTheWindowDrawsWithEachGLLibraryThatLoads: desktop OpenGL takes the context
// and the shaders GLES 2 takes, the cells' and the picture's, so the window draws
// with GL on a system that has it and no GLES, as a Steam Linux Runtime: letters, and
// what faces draw in each style, wide runes and clusters in a column and in a pair
func TestTheWindowDrawsWithEachGLLibraryThatLoads(t *testing.T) {
	screen(t)
	all := glLibs
	t.Cleanup(func() { glLibs, loaded.done = all, false }) // the next test binds the first again
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: withFaces(t, atlas.HackFamily()), Cols: 28, Rows: 10}
	frame := newPlayer(cfg).cells
	copy(frame[2*cfg.Cols:], strange())
	had := loaded.xError
	for i := range all {
		glLibs, loaded.done = all[i:i+1], false
		if load(); loaded.xError != had {
			t.Fatal("bound again, the window hands an X error to its own handler")
		}
		if loaded.gl == nil {
			t.Logf("not on this system: %v", loaded.noGL)
			continue
		}
		for _, with := range []string{"cells", "gl"} {
			w, err := openWith(cfg, with)
			if err != nil {
				t.Errorf("%s, %s: %v", all[i].path, with, err)
				continue
			}
			name(w)
			w.Flush(frame, cfg.Cols, cfg.Rows)
			w.present()
			shows(t, w, func(ref *glyph.Raster) {
				name(ref)
				ref.Flush(frame, cfg.Cols, cfg.Rows)
			}, 0, image.Rectangle{})
			w.release()
		}
	}
}

// TestTheServerCopiesTheFramesWhereGLRunsOnTheCPUOrNotAtAll: a GL renderer of a
// GPU's draws, the cells on a display the run named that has one, but where the
// renderer is the CPU's, as Xvfb's llvmpipe, or no GL library loads, the window
// opens all the same and the X server copies its frames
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
	screen(t)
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
		d, drawn := w.presenter.(*drawer)
		if _, ok := w.presenter.(*ximage); !ok && (!drawn || !managed() || software(d.renderer)) {
			t.Errorf("with %d GL libraries to try, %v, the window shows frames by %T", len(libs), loaded.noGL, w.presenter)
		}
		if drawn {
			t.Logf("%s draws the cells", d.renderer)
		}
		w.release()
	}
}

// TestTheWindowShowsTheRastersPixels: whatever a frame changed, no row, one, some,
// all, or rows that moved, the window shows the frame glyph.Raster draws, pixel for
// pixel, by GL or by the X server's copy, having taken what changed alone; the copy
// leaves black what a frame a zoom shrank leaves of the window, and follows a new
// raster; and so of the probe, at every cell from the font's own to the smallest
func TestTheWindowShowsTheRastersPixels(t *testing.T) {
	screen(t)
	for _, with := range presenters {
		t.Run(with, func(t *testing.T) {
			runtime.LockOSThread() // a subtest's goroutine is its own, and so is GL's thread
			defer runtime.UnlockOSThread()
			cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 8, Rows: 9, Zoom: glyph.Zoom{Least: 4, Most: 40, Step: 0.5}}
			w, err := openWith(cfg, with)
			if err != nil {
				t.Skip(err)
			}
			defer func() { w.release() }()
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
			if scrolled != 8 && with != "cells" { // which draw with no raster
				t.Errorf("%d frames moved rows, want the 8 that a step moved them in", scrolled)
			}
			w.zoom(1 / zoomStep)
			holds(t, w, p.cells, cfg.Cols, cfg.Rows, 24, image.Rectangle{})
			p.step(1)
			show(25)
			w.raster = w.tex.Raster() // as a zoom away and back leaves it
			w.recell()
			p.step(1)
			show(26)
			if with == "cells" { // of which TestAGPUDrawsACellAsTheRasterDoes has the probe
				return
			}
			w.release()
			if w, err = openWith(Config{Title: "test", Font: atlas.HackFamily(), Cols: 52, Rows: 19, OddLines: true}, with); err != nil {
				t.Fatal(err)
			}
			for height := 24.; height >= 7; height-- {
				for page, frame := range probes(w, height) {
					cols, _ := w.Size()
					holds(t, w, frame, cols, len(frame)/cols, page, image.Rectangle{})
				}
			}
		})
	}
}

// TestTheWindowShowsAnUnderlineInItsColorAndACluster: whatever shows the frames, a color
// that comes, goes or changes alone, rows that move with theirs, a cluster in a column or
// a pair, named ahead of its frame or again between two, and at the size a zoom comes to, by
// every name, are the pixels of a raster new to the frame
func TestTheWindowShowsAnUnderlineInItsColorAndACluster(t *testing.T) {
	screen(t)
	font := withFaces(t, atlas.Hack())
	shapes := []terminal.Attr{terminal.AttrUnderline, terminal.AttrUnderlineDouble, terminal.AttrUnderlineCurly, terminal.AttrUnderlineDotted}
	for _, with := range presenters {
		t.Run(with, func(t *testing.T) {
			runtime.LockOSThread() // for GL, a subtest's goroutine being its own
			defer runtime.UnlockOSThread()
			cfg := Config{Title: "test", Font: font, Cols: 9, Rows: 8, Zoom: glyph.Zoom{Least: 4, Most: 40, Step: 0.5}}
			w, err := openWith(cfg, with)
			if err != nil {
				t.Skip(err)
			}
			defer w.release()
			p, rng := newPlayer(cfg), rand.New(rand.NewPCG(9, 10))
			names, plane := map[rune]string{}, make([][]terminal.Extra, cfg.Rows)
			name := func(n rune, runes string) {
				names[n] = runes
				w.SetCluster(n, runes)
			}
			name(terminal.ClusterFirst, "a\u0301")
			show := func(k int, extras [][]terminal.Extra) {
				t.Helper()
				w.FlushExtras(p.cells, extras, cfg.Cols, cfg.Rows)
				w.present()
				shows(t, w, func(ref *glyph.Raster) {
					for n, runes := range names {
						ref.SetCluster(n, runes)
					}
					ref.FlushExtras(p.cells, extras, cfg.Cols, cfg.Rows)
				}, k, image.Rectangle{})
			}
			for k := range 40 {
				if p.step(k); k%6 == 4 {
					copy(plane, plane[1:])
				}
				for range 5 {
					i := rng.IntN(len(p.cells) - 1)
					if p.cells[i].Attrs = shapes[rng.IntN(4)]; rng.IntN(2) == 0 {
						p.cells[i].Rune = terminal.ClusterFirst + rng.Int32N(4)
						if rng.IntN(2) == 0 {
							p.cells[i].Attrs |= terminal.AttrWide
							p.cells[i+1].Rune, p.cells[i+1].Attrs = 0, terminal.AttrUnderline|terminal.AttrSpacer
						}
					}
				}
				if k%2 == 1 {
					row := make([]terminal.Extra, 1+rng.IntN(cfg.Cols+1))
					for x := range row {
						row[x] = terminal.Extra{Under: color.RGB{R: uint8(rng.Uint32()), B: 200}, Kind: uint8(rng.IntN(3))}
					}
					plane[rng.IntN(cfg.Rows)] = row
				}
				if k%3 == 2 {
					name(terminal.ClusterFirst+rng.Int32N(3), []string{"a\u0301", "b\u0301", "一\u0301", ""}[rng.IntN(4)])
				}
				if show(k, plane); k%5 == 0 { // the colors alone go, and come back
					show(k, nil)
					show(k, plane)
				}
			}
			name(terminal.ClusterFirst, "a\u0301")
			p.cells[0].Rune, p.cells[0].Attrs = terminal.ClusterFirst, 0
			show(40, plane)
			w.zoom(0.5)
			show(41, plane)
		})
	}
}

// withFaces is a font with a face for what it lacks, and one of the bold's own that
// draws otherwise, until the test ends
func withFaces(t testing.TB, font *glyph.Font) *glyph.Font {
	fonts := []*glyph.Font{font}
	if font.Fallback = []glyph.Face{marked{}}; font.Bold != nil {
		fonts, font.Bold.Fallback = append(fonts, font.Bold), []glyph.Face{heavy{}}
	}
	t.Cleanup(func() {
		for _, f := range fonts {
			f.Fallback = nil
		}
	})
	return font
}

// heavy is marked with each pixel's share turned over
type heavy struct{}

func (heavy) Cover(mask []byte, runes []rune, width, height, baseline int) bool {
	drawn := marked{}.Cover(mask, runes, width, height, baseline)
	for i := range mask {
		mask[i] ^= 0xff
	}
	return drawn
}

// strangers are the clusters a frame of strange holds: a letter with a mark, a wide rune with
// one, an emoji joined of three, and one no face has
var strangers = []string{"e\u0301", "一\u0301", "👩\u200d👩\u200d👧", string(unmarked) + "\u0301"}

// strange is a row of cells of which the font holds one alone, in every style: wide runes, clusters
// in a column and in a pair, and a rune no face has
func strange() (row []terminal.Cell) {
	lines := []terminal.Attr{0, terminal.AttrUnderlineCurly, terminal.AttrStrikethrough, terminal.AttrReverse | terminal.AttrDim}
	add := func(r rune, attrs terminal.Attr) {
		i := len(row)
		row = append(row, terminal.Cell{Rune: r, Fg: color.RGB{R: uint8(i * 37), G: uint8(i * 91), B: 200}, Bg: color.RGB{R: uint8(i * 13), B: uint8(i * 7)}, Attrs: attrs})
	}
	for i := range 8 {
		style := terminal.Attr(i&1)*terminal.AttrBold | terminal.Attr(i>>1&1)*terminal.AttrItalic | lines[i/2]
		for _, r := range []rune{'漢' + rune(i), terminal.ClusterFirst, terminal.ClusterFirst + 1, terminal.ClusterFirst + 2, terminal.ClusterFirst + 3} {
			add(r, style|terminal.AttrWide)
			add(0, style|terminal.AttrSpacer)
		}
		for _, r := range []rune{terminal.ClusterFirst, unmarked, 'x', terminal.ClusterFirst + 1} {
			add(r, style)
		}
	}
	return row
}

// name names the strangers to what draws them
func name(draws interface{ SetCluster(rune, string) }) {
	for i, runes := range strangers {
		draws.SetCluster(terminal.ClusterFirst+rune(i), runes)
	}
}

// TestACellAtItsLargestIsShown: the largest cell SetCell gives, set in one go from the
// smallest, is shown by whatever shows frames as the raster draws it, the frame of the
// grid before with its cells outside the window left out, their underlines' colors with
// them, then one of the grid the program is told of, which is one cell where the cell is
// larger than the window; a window grown shows what was left out
func TestACellAtItsLargestIsShown(t *testing.T) {
	screen(t)
	for _, with := range presenters {
		for _, size := range [][4]int{{40, 20, 5, 2}, {5, 4, 1, 1}} { // the grid at 6x12, and at 48x96
			t.Run(fmt.Sprintf("%s/%dx%d", with, size[0], size[1]), func(t *testing.T) {
				runtime.LockOSThread() // for GL, a subtest's goroutine being its own
				defer runtime.UnlockOSThread()
				cfg := Config{Title: "test", Font: atlas.Hack(), Cols: size[0], Rows: size[1], Cell: 12}
				w, err := openWith(cfg, with)
				if err != nil {
					t.Skip(err)
				}
				defer w.release()
				before, plane := newPlayer(cfg).cells, make([][]terminal.Extra, size[1])
				for i := range before { // each underlined in a color of its own, a row's last two in the text's
					before[i].Attrs = terminal.AttrUnderline
					if y := i / size[0]; i%size[0] < size[0]-2 {
						plane[y] = append(plane[y], terminal.Extra{Under: color.RGB{R: uint8(i), B: uint8(255 - i)}, Kind: terminal.UnderRGB})
					}
				}
				w.SetCursor(terminal.Cursor{X: size[0] / 2, Y: size[1] / 2, Visible: true, Shape: terminal.CursorBar})
				w.FlushExtras(before, plane, size[0], size[1])
				w.present()
				w.SetCell(1000)
				<-w.told
				w.heed()
				shows(t, w, func(ref *glyph.Raster) { ref.FlushExtras(before, plane, size[0], size[1]) }, 0, image.Rectangle{})
				if pw, ph := w.raster.Bounds(); pw >= w.winW+2*w.cw || ph >= w.winH+2*w.ch {
					t.Errorf("a window of %dx%d pixels has %dx%d drawn", w.winW, w.winH, pw, ph)
				}
				ev := <-w.events
				for ev.Type == terminal.EventFocus { // which a window manager gives
					ev = <-w.events
				}
				if w.cw != 48 || w.ch != 96 || ev.Type != terminal.EventResize || ev.Width != size[2] || ev.Height != size[3] {
					t.Fatalf("a %dx%d cell posted %+v; want 48x96 and a resize to %dx%d", w.cw, w.ch, ev, size[2], size[3])
				}
				cfg.Cols, cfg.Rows = size[2], size[3]
				w.SetCursor(terminal.Cursor{})
				w.Flush(newPlayer(cfg).cells, cfg.Cols, cfg.Rows)
				w.present()
				holds(t, w, newPlayer(cfg).cells, cfg.Cols, cfg.Rows, 1, image.Rectangle{})
			})
		}
	}
}

// TestAWindowGrownShowsTheCellsLeftOut: a frame larger than the window has its cells
// outside left out of the raster, and is taken again once the window has grown, with
// no frame posted; a picture that is whole is drawn as it is
func TestAWindowGrownShowsTheCellsLeftOut(t *testing.T) {
	cfg := Config{Font: atlas.Hack(), Cols: 10, Rows: 10, Cell: 12}
	w, x := newWindow(cfg), &taker{}
	w.presenter = x
	has := func(cols, rows, taken int) {
		t.Helper()
		if pw, ph := w.raster.Bounds(); pw != cols*6 || ph != rows*12 || x.taken != taken {
			t.Errorf("the window of %dx%d has %dx%d pixels drawn, its frame taken %d times; want %d by %d cells of 6x12, taken %d times",
				w.winW, w.winH, pw, ph, x.taken, cols, rows, taken)
		}
	}
	w.winW, w.winH = 20, 30
	w.Flush(newPlayer(cfg).cells, 10, 10)
	w.present()
	has(4, 4, 1)
	w.fit(60, 120)
	has(10, 10, 2)
	w.fit(61, 121)
	has(10, 10, 2)
}

// taker is a presenter that has the raster draw each frame taken and shows it nowhere
type taker struct{ taken int }

func (s *taker) cell(*Window)   {}
func (s *taker) show(w *Window) { s.taken++; w.rasterize() }
func (s *taker) draw(*Window)   {}
func (s *taker) release()       {}

// TestAGPUDrawsACellAsTheRasterDoes: the probe's cells, every glyph of each face and of
// those read at run time under each color rule and line, a pair among them, and the
// cursor in each shape over a pair, a glyph and one its own ground's color, in a color and in
// none, are the raster's pixels at every cell from the smallest to the font's own, and at one
// larger by half and one twice as large
func TestAGPUDrawsACellAsTheRasterDoes(t *testing.T) {
	screen(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: withFaces(t, atlas.HackFamily()), Cols: 52, Rows: 19, Zoom: glyph.Zoom{Least: 4, Most: 48, Step: 0.5}, OddLines: true}
	w, err := openWith(cfg, "cells")
	if err != nil {
		t.Skip(err)
	}
	defer w.release()
	for _, height := range []float64{24, 23, 22, 21, 20, 19, 18, 17, 16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 30, 48} {
		cols := 0
		for page, frame := range probes(w, height) {
			cols, _ = w.Size()
			holds(t, w, frame, cols, len(frame)/cols, page, image.Rectangle{})
			if page > 0 || !slices.Contains([]float64{7, 9, 12, 17, 24, 30, 48}, height) { // a cursor is tried at these
				continue
			}
			for i, shape := range []terminal.CursorShape{terminal.CursorBlock, terminal.CursorUnderline, terminal.CursorBar, terminal.CursorHollow} {
				row := frame[i*cols:][:cols]
				row[cols/2].Fg = row[cols/2].Bg
				row[0], row[1] = terminal.Cell{Rune: '一', Fg: color.RGB{G: 200}, Attrs: terminal.AttrWide}, terminal.Cell{Attrs: terminal.AttrSpacer}
				w.Flush(frame, cols, len(frame)/cols)
				for _, x := range []int{0, 3, cols - 1 - i, cols / 2} { // a pair, two glyphs, a cell of one color
					for _, colored := range []bool{false, true} {
						w.SetCursor(terminal.Cursor{X: x, Y: i, Visible: true, Shape: shape, Color: color.RGB{G: 9, B: 250}, Colored: colored})
						w.present()
						holds(t, w, frame, cols, len(frame)/cols, page, image.Rectangle{})
					}
				}
			}
		}
		if t.Failed() {
			t.Fatalf("a cell of %dx%d", w.cw, w.ch)
		}
	}
}

// TestAZoomIsThePictureOfAWindowOpenedAtItsSize: zoomed out through every size to the smallest and
// back in, a window shows at each what one opened at it shows, of the frame before the zoom and of
// the one after, by whatever shows frames, and that is the raster's; the frame's runes come and go
// meanwhile, wide ones, clusters and colored underlines among them, and so does the cursor
func TestAZoomIsThePictureOfAWindowOpenedAtItsSize(t *testing.T) {
	screen(t)
	const own, wide, tall = 24, 300, 192
	for _, with := range presenters {
		t.Run(with, func(t *testing.T) {
			runtime.LockOSThread() // for GL, a subtest's goroutine being its own
			defer runtime.UnlockOSThread()
			cfg := Config{Title: "test", Font: withFaces(t, atlas.HackFamily()), Cols: wide * 2 / own, Rows: tall / own, OddLines: true, Backdrop: color.RGB{R: 90, G: 10, B: 50}}
			open := func(height int) *Window {
				t.Helper()
				cfg := cfg
				if cfg.Cell = float64(height); height > 0 {
					a := cfg.Font.Strike(height)
					cfg.Cols, cfg.Rows = wide/a.Width, tall/a.Height
				}
				w, err := openWith(cfg, with)
				if err != nil {
					t.Skip(err)
				}
				name(w)
				return w
			}
			rng := rand.New(rand.NewPCG(3, 4))
			// draw has w show a frame of the grid it has, another each time, and says how a raster draws it
			draw := func(w *Window) func(*glyph.Raster) {
				cols, rows := w.Size()
				cells, plane := make([]terminal.Cell, cols*rows), make([][]terminal.Extra, rows)
				for i := range cells {
					style := terminal.Attr(rng.IntN(2))*terminal.AttrBold | terminal.Attr(rng.IntN(2))*terminal.AttrItalic | terminal.Attr(rng.IntN(2))*terminal.AttrUnderline
					cells[i] = terminal.Cell{Rune: '!' + rng.Int32N(0x250), Fg: color.RGB{R: uint8(rng.Uint32()), G: 200}, Bg: color.RGB{B: uint8(rng.Uint32())}, Attrs: style}
					plane[i/cols] = append(plane[i/cols], terminal.Extra{Under: color.RGB{R: uint8(i), B: 90}, Kind: uint8(rng.IntN(3))})
				}
				copy(cells[cols*rng.IntN(rows):], strange())
				at := terminal.Cursor{X: rng.IntN(cols), Y: rng.IntN(rows), Visible: true, Shape: terminal.CursorShape(rng.IntN(int(terminal.CursorHollow) + 1))}
				w.SetCursor(at)
				w.FlushExtras(cells, plane, cols, rows)
				w.present()
				return func(ref *glyph.Raster) {
					name(ref)
					ref.FlushExtras(cells, plane, cols, rows)
				}
			}
			// The windows opened at a size come after the zoomed one, which they would lie over
			type seen struct {
				height, cols, rows int
				cells              []terminal.Cell
				plane              [][]terminal.Extra
				cursor             terminal.Cursor
				pix                []byte
			}
			var zoomed []seen
			w := open(0)
			defer func() { w.release() }()
			before := draw(w)
			shows(t, w, before, own, image.Rectangle{})
			for step := range 2 * (own - 7) {
				height := max(own-1-step, 7+step-(own-1-7)) // down to 7, and up again
				w.SetCell(float64(height))
				<-w.told
				w.heed()
				if cols, rows := w.Size(); w.ch != height || cols != max(w.winW/w.cw, 1) || rows != max(w.winH/w.ch, 1) {
					t.Fatalf("a cell of %d asked for is one of %dx%d, its grid %dx%d", height, w.cw, w.ch, cols, rows)
				}
				shows(t, w, before, height, image.Rectangle{})
				before = draw(w)
				shows(t, w, before, height, image.Rectangle{})
				cols, rows := w.Size()
				zoomed = append(zoomed, seen{height, cols, rows, slices.Clone(w.frame), copied(w.extras), w.cursor, cellsOf(t, w)})
			}
			for _, z := range zoomed {
				w.release()
				w = open(z.height)
				if cols, rows := w.Size(); cols != z.cols || rows != z.rows {
					t.Fatalf("a window opened at %d has %dx%d cells, want %dx%d", z.height, cols, rows, z.cols, z.rows)
				}
				w.SetCursor(z.cursor)
				w.FlushExtras(z.cells, z.plane, z.cols, z.rows)
				if w.present(); !bytes.Equal(cellsOf(t, w), z.pix) {
					t.Fatalf("a window zoomed to a cell of %d shows another picture than one opened at it", z.height)
				}
			}
		})
	}
}

// copied is a plane of its own
func copied(plane [][]terminal.Extra) (copied [][]terminal.Extra) {
	for _, row := range plane {
		copied = append(copied, slices.Clone(row))
	}
	return copied
}

// cellsOf is what a window shows of its cells, centered in it
func cellsOf(t *testing.T, w *Window) (rgb []byte) {
	t.Helper()
	pix := shown(t, w)
	cols, rows := w.Size()
	wide, tall := cols*w.cw, rows*w.ch
	for y := range tall {
		rgb = append(rgb, pix[(((w.winH-tall)/2+y)*w.winW+(w.winW-wide)/2)*3:][:wide*3]...)
	}
	return rgb
}

// probes has w show the probe of its font in a cell so many pixels high, a page of its grid after another
func probes(w *Window, height float64) iter.Seq2[int, []terminal.Cell] {
	return func(yield func(int, []terminal.Cell) bool) {
		w.setCell(height)
		w.refit()
		cols, rows := w.Size()
		cells, _, lines := glyph.NewProbe(glyph.NewTexture(w.tex.Atlas()), cols).Cells()
		for page := 0; page*rows < lines; page++ {
			frame := cells[page*rows*cols : min((page+1)*rows, lines)*cols]
			w.SetCursor(terminal.Cursor{})
			w.Flush(frame, cols, len(frame)/cols)
			if w.present(); !yield(page, frame) {
				return
			}
		}
	}
}

// TestTheCellsTakeTheRowsAFrameChanged: a frame's changed rows of cells are
// uploaded, a row a plane and no other, with the rows the cursor left and came to, or
// was colored on; a frame that changed nothing uploads and draws nothing
func TestTheCellsTakeTheRowsAFrameChanged(t *testing.T) {
	screen(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 8, Rows: 9}
	w, err := openWith(cfg, "cells")
	if err != nil {
		t.Skip(err)
	}
	defer w.release()
	sub, swap := glTexSubImage2D, eglSwapBuffers
	defer func() { glTexSubImage2D, eglSwapBuffers = sub, swap }()
	var rows []int32 // the rows of each upload, first and count
	swaps := 0
	glTexSubImage2D = func(target uint32, level, x, y, w, h int32, format, kind uint32, pix unsafe.Pointer) {
		rows = append(rows, y, h)
		sub(target, level, x, y, w, h, format, kind, pix)
	}
	eglSwapBuffers = func(dpy, surface uintptr) uint32 { swaps++; return swap(dpy, surface) }
	p := newPlayer(cfg)
	show := func(what string, drawn int, want ...int32) {
		t.Helper()
		rows, swaps = rows[:0], 0
		w.Flush(p.cells, cfg.Cols, cfg.Rows)
		w.present()
		if !slices.Equal(rows, want) || swaps != drawn {
			t.Errorf("%s uploaded rows %v and drew %d times, want %v and %d", what, rows, swaps, want, drawn)
		}
		holds(t, w, p.cells, cfg.Cols, cfg.Rows, 0, image.Rectangle{})
	}
	for i := range 26 { // every letter in its slot ahead of the frames that count
		p.cells[i].Rune = 'a' + rune(i)
	}
	w.Flush(p.cells, cfg.Cols, cfg.Rows)
	w.present()
	show("a frame that changed nothing", 0)
	p.paint(p.cells[2*cfg.Cols+3:][:1])
	show("a cell", 1, 2, 1, 2, 1, 2, 1)
	p.paint(p.cells[4*cfg.Cols:][:2*cfg.Cols])
	p.paint(p.cells[8*cfg.Cols:][:1])
	show("two rows and one apart", 1, 4, 2, 4, 2, 4, 2, 8, 1, 8, 1, 8, 1)
	w.SetCursor(terminal.Cursor{X: 1, Y: 7, Visible: true})
	show("the cursor", 1, 7, 1, 7, 1, 7, 1)
	w.SetCursor(terminal.Cursor{X: 1, Y: 1, Visible: true})
	show("the cursor moved", 1, 1, 1, 1, 1, 1, 1, 7, 1, 7, 1, 7, 1)
	for _, shape := range []terminal.CursorShape{terminal.CursorBar, terminal.CursorBlock} {
		w.SetCursor(terminal.Cursor{X: 1, Y: 1, Visible: true, Shape: shape})
		show("the cursor in another shape", 1, 1, 1, 1, 1, 1, 1)
		w.SetCursor(terminal.Cursor{X: 1, Y: 1, Visible: true, Shape: shape, Color: color.RGB{R: 1}, Colored: true})
		show("the cursor in a color", 1, 1, 1, 1, 1, 1, 1)
		w.SetCursor(terminal.Cursor{X: 1, Y: 1, Visible: true, Shape: shape, Color: color.RGB{R: 99}, Colored: true})
		show("and in another", 1, 1, 1, 1, 1, 1, 1)
	}
	p.step(4)
	show("rows moved up by one", 1, 0, 9, 0, 9, 0, 9)
}

// late is a face that has a wide rune, 漢, once it is told, and counts what it is asked for
type late struct {
	has, asked atomic.Int32
	lacks      func() // called as it is about to say so
}

func (l *late) Cover(mask []byte, runes []rune, width, height, baseline int) bool {
	l.asked.Add(1)
	if l.has.Load() > 0 {
		return marked{}.Cover(mask, runes, width, height, baseline)
	}
	if l.lacks != nil {
		l.lacks()
	}
	return false
}

// TestARuneAFaceHasLaterIsDrawn: a box is the glyph once AskAgain is called, with no frame posted, and
// from however many goroutines it is one frame, which asks for no glyph that was drawn. A call that comes
// as the face is asked, ahead of its answer, holds for that too.
func TestARuneAFaceHasLaterIsDrawn(t *testing.T) {
	screen(t)
	for _, with := range presenters {
		t.Run(with, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			face, font := &late{}, atlas.Hack()
			font.Fallback = []glyph.Face{face}
			defer func() { font.Fallback = nil }()
			w, err := openWith(Config{Title: "test", Font: font, Cols: 8, Rows: 2}, with)
			if err != nil {
				t.Skip(err)
			}
			defer w.release()
			cells := slices.Repeat([]terminal.Cell{{Rune: 'x', Fg: color.RGB{R: 200}}}, 16)
			cells[2], cells[3] = terminal.Cell{Rune: '漢', Fg: color.RGB{G: 200}, Attrs: terminal.AttrWide}, terminal.Cell{Fg: color.RGB{G: 200}, Attrs: terminal.AttrSpacer}
			w.Flush(cells, 8, 2)
			<-w.ready
			w.present()
			holds(t, w, cells, 8, 2, 0, image.Rectangle{})
			face.has.Store(1)
			var all sync.WaitGroup
			for range 8 {
				all.Go(w.AskAgain)
			}
			all.Wait()
			for k := 1; len(w.ready) > 0; k++ {
				<-w.ready
				asked := face.asked.Load()
				if w.present(); face.asked.Load() != asked+1 || k > 1 {
					t.Errorf("frame %d asks for %d glyphs", k, face.asked.Load()-asked)
				}
			}
			holds(t, w, cells, 8, 2, 1, image.Rectangle{})
			w.Sync()
			asked := face.asked.Load()
			if w.present(); face.asked.Load() != asked {
				t.Error("what is drawn is asked for again")
			}
			face.has.Store(0)
			face.lacks = func() { face.has.Store(1); w.AskAgain() } // as another goroutine may
			cells[2].Rune = '字'
			w.Flush(cells, 8, 2)
			for len(w.ready) > 0 {
				<-w.ready
				w.present()
			}
			holds(t, w, cells, 8, 2, 2, image.Rectangle{})
		})
	}
}

// TestAFrameUploadsTheSlotsItMade: the mask's texture is made as a size is first drawn, with room for
// 512 slots, whether the font has a face to ask or none. A frame
// then uploads the slots of the glyphs it brings and no other: none for one held, wherever it is
// drawn, whatever number names it, nor for one no face has; a zoom back those there were. A GPU
// with no room for the 8 MiB a size may come to have draws no cells.
func TestAFrameUploadsTheSlotsItMade(t *testing.T) {
	screen(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	image2D, sub, active, get := glTexImage2D, glTexSubImage2D, glActiveTexture, glGetIntegerv
	defer func() { glTexImage2D, glTexSubImage2D, glActiveTexture, glGetIntegerv = image2D, sub, active, get }()
	var unit uint32
	var rooms []int // the pixels of each texture made for the mask
	uploaded := 0   // and those uploaded to it
	glActiveTexture = func(u uint32) { unit = u - glTexture0; active(u) }
	glTexImage2D = func(target uint32, level, internal, w, h, border int32, format, kind uint32, pix unsafe.Pointer) {
		if unit == texMask {
			rooms = append(rooms, int(w*h))
		}
		image2D(target, level, internal, w, h, border, format, kind, pix)
	}
	glTexSubImage2D = func(target uint32, level, x, y, w, h int32, format, kind uint32, pix unsafe.Pointer) {
		if unit == texMask {
			uploaded += int(w * h)
		}
		sub(target, level, x, y, w, h, format, kind, pix)
	}
	for _, font := range []*glyph.Font{atlas.Hack(), withFaces(t, atlas.HackFamily())} {
		cfg := Config{Title: "test", Font: font, Cols: 12, Rows: 2, Zoom: glyph.Zoom{Least: 4, Most: 48, Step: 0.5}}
		rooms, uploaded = nil, 0
		w, err := openWith(cfg, "cells")
		if err != nil {
			t.Skip(err)
		}
		size := w.cw * w.ch
		const fixed = 10 + 3 // the lines, and ▯ in a column and across a pair
		if len(rooms) != 1 || uploaded != fixed*size || rooms[0] < 512*size || rooms[0] > 540*size {
			t.Errorf("the masks made have room for %v pixels, %d uploaded", rooms, uploaded)
		}
		cells := slices.Repeat([]terminal.Cell{{Rune: 'x', Fg: color.RGB{R: 200}}}, 24)
		pair := func(x int, r rune, attrs terminal.Attr) {
			cells[x].Rune, cells[x].Attrs, cells[x+1].Rune, cells[x+1].Attrs = r, attrs|terminal.AttrWide, 0, attrs|terminal.AttrSpacer
		}
		show := func(what string, slots int) {
			t.Helper()
			uploaded = 0
			w.Flush(cells, cfg.Cols, cfg.Rows)
			w.present()
			if uploaded != slots*size || len(rooms) != 1 {
				t.Errorf("%s uploads %d pixels of slots, want %d slots of %d; masks made: %v", what, uploaded, slots, size, rooms)
			}
		}
		show("a frame of one letter", 1)
		show("and again", 0)
		if font.Fallback == nil {
			cells[3].Rune, cells[9].Rune, cells[10].Rune = 'y', 'y', 'z'
			show("two letters more", 2)
			w.release()
			continue
		}
		pair(0, '漢', 0)
		cells[4].Rune = unmarked
		show("a wide rune, and one no face has", 2)
		pair(6, '漢', terminal.AttrItalic)
		cells[0], cells[1] = cells[20], cells[21]
		show("it moved, in a style of the same faces", 0)
		pair(2, '漢', terminal.AttrBold)
		show("it in a style of others", 2)
		w.SetCluster(terminal.ClusterFirst, "e\u0301")
		w.SetCluster(terminal.ClusterFirst+1, "一\u0301")
		cells[12].Rune = terminal.ClusterFirst
		pair(14, terminal.ClusterFirst+1, 0)
		cells[18].Rune = 'ꙮ'
		show("a cluster in a column and one in a pair, and a letter", 1+2+1)
		w.SetCluster(terminal.ClusterFirst, "一\u0301") // a wide one in a column is U+FFFD
		w.SetCluster(terminal.ClusterFirst+1, "e\u0301")
		show("their names changed over", 2+1)
		w.SetCluster(terminal.ClusterFirst, "e\u0301")
		w.SetCluster(terminal.ClusterFirst+1, "一\u0301")
		show("and back", 0)
		w.zoom(0.5)
		uploaded = 0
		if w.zoom(2); len(rooms) != 3 || uploaded != (fixed+1+2+2+4+3)*size {
			t.Errorf("a zoom away and back made masks of %v and uploaded %d slots", rooms, uploaded/size)
		}
		w.release()
		glGetIntegerv = func(name uint32, out *int32) {
			if get(name, out); name == glMaxTextureSize {
				*out = 2048
			}
		}
		w, err = openWith(cfg, "cells")
		if glGetIntegerv = get; err == nil {
			t.Error("a GPU of textures 2048 pixels a side opens a window of cells")
		}
		if err == nil {
			w.release()
		}
	}
}

// TestPastItsMostTheWindowDrawsEachCellsOwnGlyph: frames that bring more glyphs than the mask has
// room for, their cells changed, moved and named anew, are shown as the raster draws them, and
// ▯ is shown for what one frame has past that room by itself
func TestPastItsMostTheWindowDrawsEachCellsOwnGlyph(t *testing.T) {
	screen(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: withFaces(t, atlas.Hack()), Cols: 40, Rows: 16}
	w, err := openWith(cfg, "cells")
	if err != nil {
		t.Skip(err)
	}
	defer w.release()
	rng := rand.New(rand.NewPCG(15, 16))
	const cols, rows = 160, 50 // what lies past the window takes slots too
	cells, names := make([]terminal.Cell, cols*rows), map[rune]string{}
	change := func(i int) {
		c := terminal.Cell{Rune: 0xf0001 + rng.Int32N(60000), Fg: color.RGB{R: uint8(rng.Uint32()), G: 180}, Bg: color.RGB{B: uint8(rng.Uint32())}}
		switch rng.IntN(5) {
		case 0:
			c.Rune = terminal.ClusterFirst + rng.Int32N(40)
		case 1, 2, 3:
			if i%cols < cols-1 {
				c.Rune, c.Attrs = 0x20000+rng.Int32N(100000), terminal.AttrWide
				cells[i+1] = terminal.Cell{Fg: c.Fg, Bg: c.Bg, Attrs: terminal.AttrSpacer}
			}
		}
		cells[i] = c
	}
	for i := range cells {
		change(i)
	}
	brought := 0
	for k := range 40 {
		for range len(cells) / 3 {
			change(rng.IntN(len(cells)))
			brought++
		}
		if k%4 == 3 {
			copy(cells, cells[2*cols:])
		}
		for range 10 {
			n := terminal.ClusterFirst + rng.Int32N(40)
			names[n] = []string{"e", "漢", "👩"}[rng.IntN(3)] + string('\u0301'+rng.Int32N(9))
			w.SetCluster(n, names[n])
		}
		w.Flush(cells, cols, rows)
		w.present()
		shows(t, w, func(ref *glyph.Raster) {
			for n, runes := range names {
				ref.SetCluster(n, runes)
			}
			ref.Flush(cells, cols, rows)
		}, k, image.Rectangle{})
	}
	size := w.cw * w.ch
	if brought < 2*(8<<20)/size {
		t.Errorf("%d cells changed bring too few glyphs to have tried a mask of %d", brought, 8<<20/size)
	}

	// 92 rows of 320 glyphs not held yet come ahead of the first cell shown
	const wide, tall = 320, 200
	cells = make([]terminal.Cell, wide*tall)
	for i := range cells {
		cells[i] = terminal.Cell{Rune: 0x100000 + rune(i), Fg: color.RGB{R: uint8(i), G: 180}}
	}
	w.Flush(cells, wide, tall)
	w.present()
	for i := range cells {
		cells[i].Rune = unmarked
	}
	holds(t, w, cells, wide, tall, 40, image.Rectangle{})
}

// TestTheMasksTextureGrowsAsSlotsAreMade: a frame whose glyphs have no room is drawn with twice the
// room, all the slots there are uploaded once, and no other frame makes a texture or uploads one that
// is held. A pixel is the raster's through it all, under a cursor's line too, and in a context made again.
func TestTheMasksTextureGrowsAsSlotsAreMade(t *testing.T) {
	screen(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	image2D, sub, active := glTexImage2D, glTexSubImage2D, glActiveTexture
	defer func() { glTexImage2D, glTexSubImage2D, glActiveTexture = image2D, sub, active }()
	var unit uint32
	made, uploaded := 0, 0
	glActiveTexture = func(u uint32) { unit = u - glTexture0; active(u) }
	glTexImage2D = func(target uint32, level, internal, w, h, border int32, format, kind uint32, pix unsafe.Pointer) {
		if unit == texMask {
			made++
		}
		image2D(target, level, internal, w, h, border, format, kind, pix)
	}
	glTexSubImage2D = func(target uint32, level, x, y, w, h int32, format, kind uint32, pix unsafe.Pointer) {
		if unit == texMask {
			uploaded += int(w * h)
		}
		sub(target, level, x, y, w, h, format, kind, pix)
	}
	const cols, rows, a = 32, 9, 32 * 9 // a slot a cell
	font := withFaces(t, atlas.Hack())
	w, err := openWith(Config{Title: "test", Font: font, Cols: cols, Rows: rows, Cell: 8, Zoom: glyph.Zoom{Least: 4, Most: 48, Step: 1}}, "cells")
	if err != nil {
		t.Skip(err)
	}
	defer w.release()
	w.SetCursor(terminal.Cursor{X: 3, Y: 2, Visible: true, Shape: terminal.CursorUnderline, Color: color.RGB{G: 255}, Colored: true})
	d, cells := w.presenter.(*drawer), make([]terminal.Cell, a)
	size, slots, grown := w.cw*w.ch, 10+3, 0
	for k := range 16 {
		for i := range a / 2 {
			style := terminal.Attr(i&1) * terminal.AttrUnderline
			cells[2*i] = terminal.Cell{Rune: rune(0x4e00 + k*a/2 + i), Fg: color.RGB{R: uint8(i)}, Bg: color.RGB{B: uint8(k)}, Attrs: style | terminal.AttrWide}
			cells[2*i+1] = terminal.Cell{Fg: cells[2*i].Fg, Bg: cells[2*i].Bg, Attrs: style | terminal.AttrSpacer}
		}
		w.Flush(cells, cols, rows)
		made, uploaded = 0, 0
		room := d.room
		w.present()
		slots += a
		switch {
		case slots <= room && (made != 0 || uploaded != a*size || d.room != room),
			slots > room && (made != 1 || uploaded != slots*size || d.room != 2*room):
			t.Errorf("a frame that has %d slots, of a texture for %d, makes %d of them, for %d, and uploads %d slots", slots, room, made, d.room, uploaded/size)
		}
		grown += made
		holds(t, w, cells, cols, rows, k, image.Rectangle{})
		made, uploaded = 0, 0
		w.Sync()
		if w.present(); made+uploaded > 0 {
			t.Errorf("a frame with no glyph of its own makes %d textures and uploads %d slots", made, uploaded/size)
		}
	}
	if grown != 4 { // 512, 1024, 2048, 4096, 8192
		t.Errorf("a texture grew %d times to %d slots", grown, slots)
	}
	d.detach() // as a context lost
	if !d.restore(w) {
		t.Fatal("no context is made again")
	}
	w.Sync()
	w.present()
	holds(t, w, cells, cols, rows, 16, image.Rectangle{})
}

// TestAResizeAndALostContextLeaveTheCellsWhole: the frame held, faces' glyphs in it, is
// drawn in a window of another size and a frame of another grid after it; a context that is
// gone is made again with all it held, the frame that found it gone drawn in it; and a zoom
// to another size, by the names given before it, and one back draw it too
func TestAResizeAndALostContextLeaveTheCellsWhole(t *testing.T) {
	screen(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xResizeWindow func(dpy, win uintptr, w, h uint32) int32
	purego.RegisterLibFunc(&xResizeWindow, lib, "XResizeWindow")
	cfg := Config{Title: "test", Font: withFaces(t, atlas.HackFamily()), Cols: 30, Rows: 12, Backdrop: color.RGB{R: 250, G: 128, B: 1}}
	w, err := openWith(cfg, "cells")
	if err != nil {
		t.Skip(err)
	}
	defer w.release()
	name(w)
	cells, cols, _ := glyph.NewProbe(glyph.NewTexture(w.tex.Atlas()), cfg.Cols).Cells()
	for k := range 5 { // a row of them in each frame shown, others from one to the next
		copy(cells[(k+6)*cols:][:cols], strange()[k*14:])
	}
	plane := slices.Repeat([][]terminal.Extra{slices.Repeat([]terminal.Extra{{Under: color.RGB{R: 9, B: 250}, Kind: terminal.UnderRGB}}, cols)}, cfg.Rows)
	held := func(k, rows int) {
		t.Helper()
		shows(t, w, func(ref *glyph.Raster) {
			name(ref)
			ref.FlushExtras(cells[k*cols:], plane, cols, rows)
		}, k, image.Rectangle{})
	}
	show := func(k, cols, rows int) {
		t.Helper()
		w.FlushExtras(cells[k*cols:], plane, cols, rows)
		w.present()
		held(k, rows)
	}
	w.SetCursor(terminal.Cursor{X: 4, Y: 1, Visible: true, Shape: terminal.CursorHollow, Color: color.RGB{G: 9, B: 250}, Colored: true})
	show(0, cols, cfg.Rows)
	// A manager sizes the window by whole cells, with no margin around them
	width, height := w.winW, w.winH
	xResizeWindow(w.dpy, w.win, uint32(width+5*w.cw+7), uint32(height-2*w.ch-5))
	for until := time.Now().Add(time.Second); w.winW == width && time.Now().Before(until); time.Sleep(time.Millisecond) {
		xSync(w.dpy, 0)
		w.pump()
	}
	if w.winW == width || w.winH == height {
		t.Fatalf("the window stayed %dx%d", w.winW, w.winH)
	}
	held(0, cfg.Rows)
	show(1, cols, cfg.Rows-2)
	show(2, cols, cfg.Rows-2)

	g, swap, failed := context(w.presenter), eglSwapBuffers, 0
	defer func() { eglSwapBuffers = swap }()
	eglSwapBuffers = func(dpy, surface uintptr) uint32 {
		ok := swap(dpy, surface)
		if ok == 0 {
			failed++
		}
		return ok
	}
	eglMakeCurrent(g.display, 0, 0, 0)
	eglDestroyContext(g.display, g.context)
	show(3, cols, cfg.Rows-2)
	show(4, cols, cfg.Rows-2)
	if failed != 1 {
		t.Errorf("%d swaps failed, want the one that found the context gone", failed)
	}
	w.zoom(0.5)
	show(0, cols, cfg.Rows-2)
	w.SetCluster(terminal.ClusterFirst, "o\u0308")
	strangers[0] = "o\u0308"
	defer func() { strangers[0] = "e\u0301" }()
	w.zoom(2)
	show(1, cols, cfg.Rows-2)
}

// TestASwapWaitsForTheRefreshAsTheConfigAsks: a window's swaps wait for one refresh, and with
// Config.NoRefreshWait for none, whether GL draws its cells or a picture of them, and in a
// context made again for one that was lost too
func TestASwapWaitsForTheRefreshAsTheConfigAsks(t *testing.T) {
	screen(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	set := eglSwapInterval
	defer func() { eglSwapInterval = set }()
	var asked []int32
	eglSwapInterval = func(dpy uintptr, interval int32) uint32 {
		asked = append(asked, interval)
		return set(dpy, interval)
	}
	for _, with := range []string{"cells", "gl"} {
		for _, none := range []bool{false, true} {
			if !none && noRefreshWait {
				continue
			}
			asked = nil
			cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 8, Rows: 2, NoRefreshWait: none}
			w, err := openWith(cfg, with)
			if err != nil {
				t.Skip(err)
			}
			want := []int32{1}
			if none {
				want[0] = 0
			}
			if with == "cells" {
				g := context(w.presenter)
				eglMakeCurrent(g.display, 0, 0, 0)
				eglDestroyContext(g.display, g.context)
				w.Flush(newPlayer(cfg).cells, cfg.Cols, cfg.Rows)
				w.present()
				want = append(want, want[0])
			}
			if w.release(); !slices.Equal(asked, want) {
				t.Errorf("%s, NoRefreshWait %v: swaps told to wait for %v refreshes, want %v", with, none, asked, want)
			}
		}
	}
}

// TestFramesThatWaitForNoRefreshKeepApart: by a clock of the test's, a window whose swaps wait
// for no refresh shows a frame after a rest at once and one more behind it, and those of a
// program that flushes without end 250 a second, each the newest there is and none flushed
// more than 4 ms before, however often it was drawn again meanwhile. One whose swaps wait,
// and the server's copy, hold back none.
func TestFramesThatWaitForNoRefreshKeepApart(t *testing.T) {
	screen(t)
	runtime.LockOSThread() // for the window drawn here, not on a thread of its own
	defer runtime.UnlockOSThread()
	was, wait, libs := now, after, glLibs
	defer func() { now, after, glLibs, loaded.done = was, wait, libs, false }() // the next test binds again
	var clock atomic.Int64
	shown, held, turn := make(chan uint8), make(chan time.Duration), make(chan time.Time)
	now = func() time.Time { return time.Unix(0, clock.Load()) }
	after = func(d time.Duration) <-chan time.Time { held <- d; return turn }
	if w, err := openWith(Config{Title: "test", Font: atlas.Hack(), Cols: 4, Rows: 1, NoRefreshWait: true}, "cells"); err != nil {
		t.Logf("not run: %v", err)
	} else {
		for range 50 { // as an edge dragged has it
			w.draw()
		}
		if back := w.turn.Sub(now()); back != frameGap {
			t.Errorf("a window drawn 50 times over holds its next frame back %v, want %v", back, frameGap)
		}
		w.release()
	}
	for name, c := range map[string]struct {
		none  bool // Config.NoRefreshWait
		libs  []glLib
		apart time.Duration
	}{
		"swaps that wait":   {false, libs, 0},
		"swaps that do not": {true, libs, frameGap},
		"the server's copy": {true, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			glLibs, loaded.done = c.libs, false
			load()
			if c.libs != nil && loaded.gl == nil {
				t.Skip(loaded.noGL)
			}
			renderer, swap, put, last := glGetString, eglSwapBuffers, xPutImage, uint8(0)
			glGetString = func(name uint32) string { renderer(name); return "a GPU" } // which Open draws with
			eglSwapBuffers = func(dpy, surface uintptr) uint32 {
				windows.Range(func(_, w any) bool { // a frame's number is its first cell's red
					if d := w.(*Window).presenter.(*drawer); d.cols > 0 && d.planes[texFore][2] != last {
						last = d.planes[texFore][2]
						shown <- last
					}
					return true
				})
				return swap(dpy, surface)
			}
			xPutImage = func(dpy, win, gc uintptr, img *xImage, sx, sy, dx, dy int32, width, height uint32) int32 {
				last++
				shown <- last
				return put(dpy, win, gc, img, sx, sy, dx, dy, width, height)
			}
			cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 4, Rows: 1, NoRefreshWait: c.none}
			w, err := Open(cfg)
			if err != nil {
				t.Skip(err)
			}
			defer func() {
				closed := make(chan struct{})
				go func() { w.Close(); close(closed) }()
				for {
					select {
					case <-shown: // whatever its thread is still to tell
					case <-held:
					case <-closed:
						return
					}
				}
			}()
			cells, frame := make([]terminal.Cell, cfg.Cols), uint8(0)
			flush := func() {
				frame++
				cells[0].Fg.R = frame
				w.Flush(cells, cfg.Cols, cfg.Rows)
			}
			// next is what comes of the frames flushed: 0 as the newest is shown, or how long it is held back
			next := func() (back time.Duration) {
				t.Helper()
				select {
				case got := <-shown:
					if got != frame {
						t.Errorf("frame %d is shown where %d is the newest", got, frame)
					}
				case back = <-held:
				case <-time.After(10 * time.Second):
					t.Fatalf("frame %d is neither shown nor held back", frame)
				}
				return back
			}
			clock.Add(int64(time.Second))
			for i, want := range []time.Duration{0, 0, c.apart} {
				flush()
				if back := next(); back != want {
					t.Fatalf("frame %d after a rest is held back %v, want %v", i+1, back, want)
				}
			}
			if c.apart == 0 {
				return
			}
			// The last held back comes at its turn, and a frame each 100 us of a second behind it
			const step = 100 * time.Microsecond
			count, due, waited, longest := 0, c.apart, time.Duration(0), time.Duration(0)
			for at := step; at <= time.Second; at += step {
				clock.Add(int64(step))
				if waited += step; due > 0 && at >= due {
					longest = max(longest, waited)
					turn <- time.Time{}
					next()
					count, due = count+1, 0
				}
				if flush(); due > 0 {
					continue // shown in the place of the one held back
				}
				waited = 0
				if back := next(); back > 0 {
					due = at + back
				} else {
					count++
				}
			}
			if count < 249 || count > 250 || longest != c.apart {
				t.Errorf("%d frames shown in a second and one %v after its flush, want 250 and %v at most", count, longest, c.apart)
			}
		})
	}
}

// TestWhereNoCellIsTheWindowIsItsBackdrop: whatever shows its frames, a window is the color
// Config.Backdrop names from its map to its first frame, and past its whole cells in one, at
// a size that is no number of them. It is read back after every call of Xlib's and every
// swap the window makes, so each picture the server held of it meanwhile is seen.
func TestWhereNoCellIsTheWindowIsItsBackdrop(t *testing.T) {
	xvfb(t)
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xResizeWindow func(dpy, win uintptr, w, h uint32) int32
	purego.RegisterLibFunc(&xResizeWindow, lib, "XResizeWindow")
	for _, with := range presenters {
		t.Run(with, func(t *testing.T) {
			runtime.LockOSThread() // for GL, a subtest's goroutine being its own
			defer runtime.UnlockOSThread()
			var pictures [][]byte // each other than the last
			mapped, reads := false, false
			defer wrapped(func(name string) {
				if strings.HasPrefix(name, "gl") {
					return // a read in the middle of a frame finishes half of one
				}
				if mapped = name == "XMapWindow" || mapped && name != "XDestroyWindow"; mapped && !reads {
					reads = true // calls of its own
					windows.Range(func(_, w any) bool {
						if now := shown(t, w.(*Window)); len(pictures) == 0 || !bytes.Equal(now, pictures[len(pictures)-1]) {
							pictures = append(pictures, now)
						}
						return true
					})
					reads = false
				}
			})()
			cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 8, Backdrop: color.RGB{R: 0x2e, G: 0x9c, B: 0xf1}}
			w, err := openWith(cfg, with)
			if err != nil {
				t.Skip(err)
			}
			defer w.release()
			width, height := w.winW+5, w.winH+9
			xResizeWindow(w.dpy, w.win, uint32(width), uint32(height))
			for until := time.Now().Add(time.Second); w.winW != width && time.Now().Before(until); {
				xSync(w.dpy, 0)
				w.pump()
			}
			w.present() // as for a cursor set ahead of any frame
			p := newPlayer(cfg)
			w.Flush(p.cells, cfg.Cols, cfg.Rows)
			w.present()
			if w.winW != width || w.winH != height || len(pictures) != 3 {
				t.Errorf("%d pictures of the window, %dx%d at last; want one as it opened, one at %dx%d and the frame",
					len(pictures), w.winW, w.winH, width, height)
			}
			back := []byte{cfg.Backdrop.R, cfg.Backdrop.G, cfg.Backdrop.B}
			for i, picture := range pictures[:len(pictures)-1] {
				if !bytes.Equal(picture, bytes.Repeat(back, len(picture)/3)) {
					t.Errorf("picture %d, ahead of the first frame, is not the backdrop alone", i)
				}
			}
			holds(t, w, p.cells, cfg.Cols, cfg.Rows, 0, image.Rectangle{})
		})
	}
}

// wrapped has after told the name of each call of Xlib's, and of GL's that uploads, clears,
// draws or swaps, once that is done, until what it returns is called
func wrapped(after func(name string)) (unwrap func()) {
	var unwraps []func()
	for _, s := range append(slices.Clone(xSyms), symbol{"eglSwapBuffers", &eglSwapBuffers}, symbol{"glClear", &glClear},
		symbol{"glTexImage2D", &glTexImage2D}, symbol{"glTexSubImage2D", &glTexSubImage2D}, symbol{"glDrawArrays", &glDrawArrays}) {
		call := reflect.ValueOf(s.fptr).Elem()
		if call.IsNil() {
			continue // of a library that is not there
		}
		was := reflect.ValueOf(call.Interface())
		unwraps = append(unwraps, func() { call.Set(was) })
		call.Set(reflect.MakeFunc(call.Type(), func(args []reflect.Value) []reflect.Value {
			got := was.Call(args)
			after(s.name)
			return got
		}))
	}
	return func() {
		for _, unwrap := range unwraps {
			unwrap()
		}
	}
}

// TestABackdropSetIsTheEdgesFromTheNextFrame: a backdrop set while the window is open goes
// with the frame flushed behind it, in one swap of GL's, or by itself where none comes, the
// frame held drawn again by GL with nothing uploaded and no cell of it by the server. No
// picture on the way has an edge in a third color. The color it has already draws nothing,
// nor does one in a window with no edge, which a resize then uncovers in it.
func TestABackdropSetIsTheEdgesFromTheNextFrame(t *testing.T) {
	xvfb(t)
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xResizeWindow func(dpy, win uintptr, w, h uint32) int32
	purego.RegisterLibFunc(&xResizeWindow, lib, "XResizeWindow")
	draws := []string{"XPutImage", "XCopyArea", "XClearArea", "glTexImage2D", "glTexSubImage2D", "glClear", "glDrawArrays", "eglSwapBuffers"}
	for _, with := range presenters {
		t.Run(with, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 8, Backdrop: color.RGB{R: 0x10, G: 0x20, B: 0x30}}
			w, err := openWith(cfg, with)
			if err != nil {
				t.Skip(err)
			}
			defer w.release()
			resize := func(width, height int) {
				t.Helper()
				xResizeWindow(w.dpy, w.win, uint32(width), uint32(height))
				for until := time.Now().Add(time.Second); w.winW != width && time.Now().Before(until); {
					xSync(w.dpy, 0)
					w.pump()
				}
				if w.winW != width || w.winH != height {
					t.Fatalf("the window is %dx%d, want %dx%d", w.winW, w.winH, width, height)
				}
			}
			p := newPlayer(cfg)
			flush := func() { w.Flush(p.cells, cfg.Cols, cfg.Rows) }
			// drawn is what the next frame draws by, and each edge a picture on the way has: read
			// after each call that shows a thing, GL's swap alone among its own
			drawn := func(edges bool) (calls map[string]int, seen []color.RGB) {
				calls = map[string]int{}
				reads := false
				defer wrapped(func(name string) {
					if reads || !slices.Contains(draws, name) {
						return
					}
					calls[name]++
					if edges && (name[0] == 'X' || name == "eglSwapBuffers") {
						reads = true
						rgb := shown(t, w)
						if of := (color.RGB{R: rgb[0], G: rgb[1], B: rgb[2]}); !slices.Contains(seen, of) {
							seen = append(seen, of)
						}
						reads = false
					}
				})()
				w.present()
				return calls, seen
			}
			const wide, high = 5, 9
			whole := [2]int{w.winW, w.winH}
			resize(whole[0]+wide, whole[1]+high)
			flush()
			w.present()
			was, next := cfg.Backdrop, color.RGB{R: 0xf0, G: 0xe0, B: 0xd0}

			p.step(1)
			w.SetBackdrop(next)
			flush()
			calls, seen := drawn(true)
			if with != "ximage" && calls["eglSwapBuffers"] != 1 {
				t.Errorf("a frame and its backdrop: %v, want one swap", calls)
			}
			if i := slices.IndexFunc(seen, func(c color.RGB) bool { return c != was && c != next }); i >= 0 {
				t.Errorf("a frame and its backdrop: the edge was %v on the way from %v to %v", seen[i], was, next)
			}
			holds(t, w, p.cells, cfg.Cols, cfg.Rows, 1, image.Rectangle{})

			alone := color.RGB{R: 0x40, G: 0x50, B: 0x60}
			<-w.ready // the frame's
			w.SetBackdrop(alone)
			select {
			case <-w.ready:
			case <-time.After(5 * time.Second):
				t.Fatal("no frame came, and nothing has the window draw its edge")
			}
			want := map[string]int{"glClear": 1, "glDrawArrays": 1, "eglSwapBuffers": 1}
			if with == "ximage" {
				want = map[string]int{"XClearArea": 4}
			}
			if calls, _ = drawn(false); !maps.Equal(calls, want) {
				t.Errorf("a backdrop alone is drawn by %v, want %v", calls, want)
			}
			holds(t, w, p.cells, cfg.Cols, cfg.Rows, 2, image.Rectangle{})

			w.SetBackdrop(alone)
			if calls, _ = drawn(false); len(calls) > 0 {
				t.Errorf("the backdrop it has is drawn by %v, want nothing", calls)
			}
			resize(whole[0], whole[1])
			w.SetBackdrop(next)
			if calls, _ = drawn(false); len(calls) > 0 {
				t.Errorf("with no edge to show, a backdrop is drawn by %v, want nothing", calls)
			}
			resize(whole[0]+wide, whole[1]+high)
			holds(t, w, p.cells, cfg.Cols, cfg.Rows, 3, image.Rectangle{})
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
	if context(w.presenter) != nil {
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

// holds is shows for a frame of cells alone
func holds(t *testing.T, w *Window, frame []terminal.Cell, cols, rows, k int, over image.Rectangle) {
	t.Helper()
	shows(t, w, func(ref *glyph.Raster) { ref.Flush(frame, cols, rows) }, k, over)
}

// shows compares what the window shows, but for what over covers, with what an RGBA
// raster handed frame k by draw has at the window's cell under the window's cursor,
// centered, and its backdrop around it. A GPU's swap reaches a desktop's server when its
// compositor takes it, so a display the run named is read until it holds the frame.
func shows(t *testing.T, w *Window, draw func(*glyph.Raster), k int, over image.Rectangle) {
	t.Helper()
	ref := glyph.NewRaster(w.tex.Atlas())
	ref.SetCursor(w.cursor)
	draw(ref)
	pw, ph := ref.Bounds()
	fx, fy := (w.winW-pw)/2, (w.winH-ph)/2
	differs := func() string {
		got := shown(t, w)
		for y := range w.winH {
			for x := range w.winW {
				want := []byte{w.back.R, w.back.G, w.back.B}
				if x >= fx && x < fx+pw && y >= fy && y < fy+ph {
					want = ref.Pix()[((y-fy)*pw+x-fx)*4:][:3]
				}
				if at := (y*w.winW + x) * 3; !bytes.Equal(got[at:at+3], want) && !image.Pt(x, y).In(over) {
					return fmt.Sprintf("frame %d: pixel %d,%d is %v, want %v", k, x, y, got[at:at+3], want)
				}
			}
		}
		return ""
	}
	wrong := differs()
	for until := time.Now().Add(time.Second); wrong != "" && managed() && time.Now().Before(until); wrong = differs() {
		time.Sleep(10 * time.Millisecond)
	}
	if wrong != "" {
		t.Fatal(wrong)
	}
}

// keyEvent is a key going down or coming up on the window, as the server sends it
func keyEvent(w *Window, kind int32, code, state uint32, time uint64) *xEvent {
	var ev xEvent
	at := func(off uintptr) unsafe.Pointer { return unsafe.Add(unsafe.Pointer(&ev), off) }
	*(*int32)(at(0)), *(*uintptr)(at(24)), *(*uintptr)(at(32)) = kind, w.dpy, w.win
	*(*uint64)(at(56)), *(*uint32)(at(80)), *(*uint32)(at(84)) = time, state, code
	return &ev
}

// stroke hands the window a press and a release of a key, and takes what an input
// method put back in the queue for each
func stroke(w *Window, code, state uint32) {
	for _, kind := range []int32{xKeyPress, xKeyRelease} {
		w.handle(keyEvent(w, kind, code, state, 0))
		w.pump()
	}
}

// posted is the keys the window has posted since last read
func posted(w *Window) (keys []terminal.Event) {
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

// keycodes finds a keysym's key on a server
func keycodes(t *testing.T) func(dpy uintptr, keysym uint64) uint32 {
	lib, err := purego.Dlopen(libX11, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skip(err)
	}
	var xKeysymToKeycode func(dpy uintptr, keysym uint64) uint8
	purego.RegisterLibFunc(&xKeysymToKeycode, lib, "XKeysymToKeycode")
	return func(dpy uintptr, keysym uint64) uint32 { return uint32(xKeysymToKeycode(dpy, keysym)) }
}

// layout gives the test's X server a keyboard layout, named as setxkbmap takes it
func layout(t *testing.T, name ...string) {
	t.Helper()
	setxkbmap, err := exec.LookPath("setxkbmap")
	if err != nil {
		t.Skip("no setxkbmap to give the server a layout")
	}
	if out, err := exec.Command(setxkbmap, append([]string{"-option", "", "-layout"}, name...)...).CombinedOutput(); err != nil {
		t.Skipf("setxkbmap: %v %s", err, out)
	}
}

// screen is the display a test that only draws opens its window on: the one the
// run named, as it is, or else an Xvfb of the test's own
func screen(t *testing.T) {
	t.Helper()
	display := os.Getenv(realDisplay)
	if display == "" {
		xvfb(t)
		return
	}
	if err := load(); err != nil {
		t.Skip(err)
	}
	t.Setenv("DISPLAY", display)
}

// xvfb starts an X server of the test's own, with no window manager, and makes it
// the display; a machine with none to start, or no Xlib, skips
func xvfb(t *testing.T) *os.Process {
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
	// Xlib's own input method and compose table, not the user's, in a plain C locale
	t.Setenv("XMODIFIERS", "")
	t.Setenv("LC_ALL", "C")
	t.Setenv("HOME", "/nonexistent")
	return cmd.Process
}

// presenters are what a benchmark or a test shows frames by: GL drawing the cells
// or the raster's picture, whatever its renderer, and the X server's copy
var presenters = []string{"cells", "gl", "ximage"}

// realDisplay names the display a run has the tests that only draw open their
// windows on: a desktop's, whose GL is a GPU's and whose manager places each
const realDisplay = "WINDOW_TEST_DISPLAY"

// noRefreshWait has the tests that show frames by a presenter they name run with
// Config.NoRefreshWait, which the run asks for by WINDOW_TEST_NO_REFRESH_WAIT
var noRefreshWait = os.Getenv("WINDOW_TEST_NO_REFRESH_WAIT") != ""

// managed reports whether the display is the one the run named
func managed() bool { return os.Getenv("DISPLAY") == os.Getenv(realDisplay) }

// openWith opens a window that shows its frames by the presenter named, whatever
// GL's renderer, and waits for a manager to place it on a display the run named
func openWith(cfg Config, with string) (*Window, error) {
	cfg.NoRefreshWait = cfg.NoRefreshWait || noRefreshWait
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
		if g, err = newGPU(w.dpy); err != nil {
			break
		}
		w.presenter = g
		if err = g.attach(w); err != nil {
			break
		}
		if with == "gl" {
			err = g.setup()
		} else if d, failed := newDrawer(g, w); failed == nil {
			w.presenter = d
		} else {
			err = failed
		}
	}
	if err != nil {
		w.release()
		return nil, err
	}
	w.recell()
	if managed() {
		w.settle(false)
	}
	return w, nil
}

// context is the GL context a presenter draws in, nil for the server's copy
func context(p presenter) *gpu {
	switch p := p.(type) {
	case *gpu:
		return p
	case *drawer:
		return p.gpu
	}
	return nil
}

// benchWindow opens the window a benchmark draws in, showing frames by the
// presenter named and never waiting on the display's refresh, and how a frame is
// finished: on the GPU, or held by the server, the copy's own wait. Under a compositor
// the swap still waits, which swapWait keeps apart, and WINDOW_BENCH_NO_SWAP=1 leaves
// it out: a frame is drawn and finished, and shown nowhere.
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
	if g := context(w.presenter); g != nil {
		eglSwapInterval(g.display, 0)
		swap := eglSwapBuffers
		b.Cleanup(func() { eglSwapBuffers = swap })
		eglSwapBuffers = func(dpy, surface uintptr) uint32 {
			glFinish()
			if os.Getenv("WINDOW_BENCH_NO_SWAP") != "" {
				return 1
			}
			defer func(from time.Time) { swapWait += time.Since(from) }(time.Now())
			return swap(dpy, surface)
		}
		return w, glFinish
	}
	return w, func() {}
}

// A window's id is not the one the window before it had, though its connection takes that
// one's place: a manager not yet done with the last does its due to whatever has its id
func TestAWindowTakesAnIdTheLastOneHadNot(t *testing.T) {
	xvfb(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 10}
	var last uintptr
	for range 4 {
		w := newWindow(cfg)
		if err := w.open(cfg); err != nil {
			t.Skip(err)
		}
		id := w.win
		if w.release(); id == last {
			t.Fatalf("a window has the id %#x of the one closed before it", id)
		}
		last = id
	}
}
