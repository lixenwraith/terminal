//go:build linux || freebsd

package window

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"golang.org/x/sys/unix"
)

// native is the X window on its display and what shows frames in it
type native struct {
	dpy, win   uintptr
	deleteAtom uintptr
	presenter  presenter
	detectable bool       // the server repeats a held key as presses alone
	hints      sizeHints  // the cell the manager sizes the window by, as last told
	state      uintptr    // _NET_WM_STATE, in which the manager keeps the window's states
	stateFull  uintptr    // the state of full screen
	stateMax   [2]uintptr // those of a window maximized, up and across
	held       bool       // in one of them, whose size is the manager's own, as last read
	opening    bool       // the states are the window's own, for the manager to open it with
	lost       bool       // the server went: no call on dpy follows, as one more may fault in Xlib
	waits      bool       // in calls Xlib may wait in for an input method's server (waited)

	gap  time.Duration // how far apart swaps that wait for no refresh are kept, 0 where they wait
	turn time.Time     // when the frame behind the last such swap may be shown

	// The input method keys are read through and the window's context there, 0 with
	// none, whether it knows the keys are the window's, and the last press it took
	// and has not handed back
	im, ic  uintptr
	icFocus bool
	taken   xEvent

	// A paste: the atoms it reads a selection by, the paste chord's key while it
	// is down, and a large selection's text as its pieces come
	selections            [2]uintptr // by Selection
	utf8, incr, pasteAtom uintptr
	pasteKey              uint32
	pieces                bool
	pasted                []byte

	// A copy: the text the window owns each selection with, nil where another
	// program's copy took it, the atoms a requestor asks by, and the longest text
	// one request of the server's carries, as create found it
	copied           [2]*string
	targets, netName uintptr
	most             int
}

// settleWait bounds Open's wait for the window manager to place the window, as the
// page's fit is bounded; settleQuiet is how long the size must then hold, since a
// manager may size a window just after mapping it, as a Wayland compositor's does
const (
	settleWait  = time.Second
	settleQuiet = 100 * time.Millisecond
)

// X event types and the input mask that selects them
const (
	xKeyPress         = 2
	xKeyRelease       = 3
	xButtonPress      = 4
	xButtonRelease    = 5
	xMotionNotify     = 6
	xLeaveNotify      = 8
	xFocusIn          = 9
	xFocusOut         = 10
	xExpose           = 12
	xGraphicsExpose   = 13
	xDestroyNotify    = 17
	xMapNotify        = 19
	xConfigureNotify  = 22
	xPropertyNotify   = 28
	xSelectionNotify  = 31
	xClientMessage    = 33
	xSelectionClear   = 29
	xSelectionRequest = 30
	xEventMask        = 1<<0 | 1<<1 | 1<<2 | 1<<3 | 1<<5 | 1<<6 | 1<<15 | xStructureMask | 1<<21 | xPropertyMask
	xStructureMask    = 1 << 17       // a window's own changes, its end among them
	xPropertyMask     = 1 << 22       // and its properties'
	xManagerMask      = 1<<19 | 1<<20 // on the root window, what a manager hears
	xaPrimary         = 1             // the PRIMARY selection's atom
	xaAtom            = 4             // the ATOM property type
	xaCardinal        = 6             // and CARDINAL
	xaString          = 31            // and STRING
	xaClientMachine   = 36            // the property WM_CLIENT_MACHINE
	xaClass           = 67            // and WM_CLASS
	propModeReplace   = 0
	propNewValue      = 0         // a PropertyNotify's state
	propWhole         = 1<<29 - 1 // in 32-bit units: whatever a property holds
	notifyInferior    = 2         // focus event details
	notifyPointer     = 5
	notifyGrab        = 1 // the mode of a crossing that is another program's grab
)

// xEvent is Xlib's XEvent union, 24 longs; fields are read at their LP64 offsets
type xEvent [24]int64

func (e *xEvent) int32At(off uintptr) int32 { return *(*int32)(unsafe.Add(unsafe.Pointer(e), off)) }
func (e *xEvent) uint64At(off uintptr) uint64 {
	return *(*uint64)(unsafe.Add(unsafe.Pointer(e), off))
}

// sizeHints is XSizeHints, so the window manager resizes the window by whole cells
type sizeHints struct {
	flags                  int64
	x, y, width, height    int32
	minW, minH, maxW, maxH int32
	incW, incH             int32
	minAspect, maxAspect   [2]int32
	baseW, baseH           int32
	gravity                int32
	_                      int32
}

const hintMinSize, hintResizeInc, hintBaseSize = 1 << 4, 1 << 6, 1 << 8

// xColor is XColor: a color of 16 bits a channel, and its pixel in a colormap
type xColor struct {
	pixel            uint64
	red, green, blue uint16
	flags, _         byte
}

// run opens the window on $DISPLAY, reports to opened once the window manager has
// placed it (settle), and is its thread until Close. A server that goes is one
// EventClosed, found gone while the window is open or as it closes.
func (w *Window) run(cfg Config, opened chan<- error) {
	defer close(w.done)
	defer w.refuseAll()
	// Xlib and the GL context belong to the thread that made them
	runtime.LockOSThread()
	if err := w.open(cfg); err != nil {
		opened <- err
		return
	}
	gone, said := terminal.Event{Type: terminal.EventClosed}, false
	defer func() {
		if w.release(); w.lost && !said {
			select {
			case w.events <- gone:
			default:
			}
		}
	}()
	w.settle(cfg.Fullscreen || cfg.Maximized)
	wake := make(chan struct{})
	end, err := w.watch(wake)
	if err != nil {
		opened <- err
		return
	}
	defer end()
	opened <- nil

	var due <-chan time.Time // the turn of a frame that came ahead of it
	for w.pump() {
		ready := w.ready
		if due != nil { // the newest frame is the one shown then, whatever comes meanwhile
			ready = nil
		}
		select {
		case <-w.stop:
			return
		case <-wake:
		case <-ready:
			if due = w.early(); due == nil {
				w.present()
			}
		case <-due:
			due = nil
			w.present()
		case a := <-w.asks:
			w.keys.Ask(a.report, a.allow, w.detectable)
		case <-w.iconify:
			xIconifyWindow(w.dpy, w.win, xDefaultScreen(w.dpy))
			xFlush(w.dpy)
		case <-w.told:
			w.heed()
		}
	}
	if w.lost {
		w.refuseAll() // ahead of Close, for which the thread waits
		if said = w.post(gone); said {
			<-w.stop
		}
	}
}

func (w *Window) open(cfg Config) error {
	if err := w.create(cfg); err != nil {
		return err
	}
	p, err := newPresenter(w)
	if err != nil {
		w.release()
		return err
	}
	w.presenter = p
	w.recell()
	return nil
}

// frameGap keeps frames apart where no swap waits for a refresh and a program flushes without
// end: a window draws 250 a second and no more, and a frame behind another waits less than a
// refresh of a 240 Hz screen. doc/window.md has what other gaps cost.
const frameGap = 4 * time.Millisecond

// The clock frames are kept apart by, which a test sets
var now, after = time.Now, time.After

// early is what a frame that came ahead of its turn waits on, nil for one shown at once
func (w *Window) early() <-chan time.Time {
	if left := w.turn.Sub(now()); left > 0 {
		return after(left)
	}
	return nil
}

// took gives the frame behind the one a swap shows its turn, a gap from now at the latest,
// however often a dragged edge drew that one again. A rest saves a turn up: a frame drawn for
// the cursor alone, set ahead of its own, does not hold that back.
func (w *Window) took() {
	if w.gap == 0 {
		return
	}
	at := now()
	if w.turn = w.turn.Add(w.gap); w.turn.Before(at) {
		w.turn = at
	} else if last := at.Add(w.gap); w.turn.After(last) {
		w.turn = last
	}
}

// created counts the windows this process made, and idsAhead bounds the ids one skips
var created atomic.Int32

const idsAhead = 61

// create makes the window and maps it, with nothing yet to show frames in it
func (w *Window) create(cfg Config) error {
	if w.dpy = xOpenDisplay(0); w.dpy == 0 {
		return errors.New("window: cannot open the X display; is DISPLAY set?")
	}
	windows.Store(w.dpy, w)
	if xSetIOErrorExitHandler != nil {
		xSetIOErrorExitHandler(w.dpy, loaded.lost, 0)
	}
	screen := xDefaultScreen(w.dpy)
	cw, ch := w.cell()
	w.winW, w.winH = cfg.Cols*cw, cfg.Rows*ch
	if cfg.NoRefreshWait {
		w.gap = frameGap
	}
	root := xRootWindow(w.dpy, screen)
	// A connection's first id is the one the last connection's window had, and a manager not
	// yet done with that one does to this one what was its due: the window's id comes after
	// some made and freed, as many as the window before it had not
	for range 1 + (os.Getpid()+int(created.Add(1)))%idsAhead {
		xFreePixmap(w.dpy, xCreatePixmap(w.dpy, root, 1, 1, 1))
	}
	// The background is the server's to draw, from the map on and wherever a resize uncovers
	back := w.pixel(w.back)
	w.win = xCreateSimpleWindow(w.dpy, root, 0, 0, uint32(w.winW), uint32(w.winH), 0, back, back)
	xSelectInput(w.dpy, w.win, xEventMask)
	if xkbSetDetectableAutoRepeat != nil {
		var supported int32
		w.detectable = xkbSetDetectableAutoRepeat(w.dpy, 1, &supported) != 0 && supported != 0
	}
	w.deleteAtom = xInternAtom(w.dpy, "WM_DELETE_WINDOW", 0)
	w.selections = [2]uintptr{Clipboard: xInternAtom(w.dpy, "CLIPBOARD", 0), Primary: xaPrimary}
	w.utf8, w.targets = xInternAtom(w.dpy, "UTF8_STRING", 0), xInternAtom(w.dpy, "TARGETS", 0)
	w.incr, w.pasteAtom = xInternAtom(w.dpy, "INCR", 0), xInternAtom(w.dpy, "TERMINAL_PASTE", 0)
	w.netName = xInternAtom(w.dpy, "_NET_WM_NAME", 0)
	// A request's words less its own header and a property's, in bytes
	w.most = 4*int(max(xExtendedMaxRequestSize(w.dpy), xMaxRequestSize(w.dpy))) - 64
	w.setTitle(cfg.Title)
	w.identify(cfg.Class)
	xSetWMProtocols(w.dpy, w.win, &w.deleteAtom, 1)
	w.state, w.stateFull = xInternAtom(w.dpy, "_NET_WM_STATE", 0), xInternAtom(w.dpy, "_NET_WM_STATE_FULLSCREEN", 0)
	w.stateMax = [2]uintptr{xInternAtom(w.dpy, "_NET_WM_STATE_MAXIMIZED_VERT", 0), xInternAtom(w.dpy, "_NET_WM_STATE_MAXIMIZED_HORZ", 0)}
	w.hint(0, 0)
	// States set before the map are those the window manager opens the window with
	if w.opening = cfg.Fullscreen || cfg.Maximized; w.opening {
		states := []uintptr{w.stateFull}
		if !cfg.Fullscreen {
			states = w.stateMax[:]
		}
		xChangeProperty(w.dpy, w.win, w.state, xaAtom, 32, propModeReplace, &states[0], int32(len(states)))
	}
	w.openIM()
	xMapWindow(w.dpy, w.win)
	return nil
}

// pixel is c as the screen's default colormap has it
func (w *Window) pixel(c color.RGB) uint64 {
	of := xColor{red: uint16(c.R) * 0x101, green: uint16(c.G) * 0x101, blue: uint16(c.B) * 0x101}
	xAllocColor(w.dpy, xDefaultColormap(w.dpy, xDefaultScreen(w.dpy)), &of)
	return of.pixel
}

// recolored gives the server a backdrop that is new with the frame, for what a resize
// uncovers, and reports whether a frame of width by height pixels leaves the window any of it
func (w *Window) recolored(width, height int) bool {
	if !w.edged {
		return false
	}
	w.edged = false
	xSetBackground(w.dpy, w.win, w.pixel(w.back))
	return width < w.winW || height < w.winH
}

// identify names the window's program ahead of its map, as a manager reads that once then: the
// class, and the process with the machine it runs on, which EWMH has beside it
func (w *Window) identify(class string) {
	if class == "" && len(os.Args) > 0 {
		class = filepath.Base(os.Args[0])
	}
	both := class + "\x00" + class + "\x00"
	xChangeBytes(w.dpy, w.win, xaClass, xaString, 8, propModeReplace, both, int32(len(both)))
	if machine, err := os.Hostname(); err == nil {
		pid := uintptr(os.Getpid())
		xChangeBytes(w.dpy, w.win, xaClientMachine, xaString, 8, propModeReplace, machine, int32(len(machine)))
		xChangeProperty(w.dpy, w.win, xInternAtom(w.dpy, "_NET_WM_PID", 0), xaCardinal, 32, propModeReplace, &pid, 1)
	}
}

// settle takes the size the window manager places the window at, so Size is the
// grid on screen when Open returns and no resize is posted for it: once the window
// is mapped, and resized where a state was asked, its size has held for settleQuiet
func (w *Window) settle(asked bool) {
	fds := []unix.PollFd{{Fd: xConnectionNumber(w.dpy), Events: unix.POLLIN}}
	openW, openH, mapped := w.winW, w.winH, false
	bound := time.Now().Add(settleWait) // a wait on the window manager
	until := bound
	for {
		var ev xEvent
		for xPending(w.dpy) > 0 {
			xNextEvent(w.dpy, &ev)
			switch ev.int32At(0) {
			case xMapNotify:
				mapped = true
			case xConfigureNotify:
				w.fit(int(ev.int32At(56)), int(ev.int32At(60)))
			default:
				w.handle(&ev)
				continue
			}
			until = bound
			if quiet := time.Now().Add(settleQuiet); mapped && (!asked || w.winW != openW || w.winH != openH) && quiet.Before(bound) {
				until = quiet
			}
		}
		left := time.Until(until)
		if left <= 0 || w.lost {
			return
		}
		if _, err := unix.Poll(fds, int(left/time.Millisecond)+1); err != nil && err != unix.EINTR {
			return
		}
	}
}

// release closes the window and what draws in it. What Xlib and GL hold of a display
// whose server went is left to them, as a call on it may fault: one that goes meanwhile is
// this window's to find as at any other time, so its display is known as its own until
// that is closed, by when another window may have one in its place.
func (w *Window) release() {
	if w.presenter != nil && !w.lost {
		w.presenter.release()
		w.presenter = nil
		// Takes the connection back from a GL driver and reads: a server gone is found ahead
		// of the first request, which would have no buffer to be written in
		xFlush(w.dpy)
	}
	if !w.lost {
		w.closeIM()
	}
	if w.dpy != 0 && !w.lost {
		xDestroyWindow(w.dpy, w.win)
		xCloseDisplay(w.dpy)
	}
	windows.CompareAndDelete(w.dpy, w)
	imWindows.Delete(w.im)
	w.dpy = 0
}

// watch has a goroutine send on wake whenever the X connection has input. It waits on
// that and on a pipe with no limit; end closes the pipe, and returns once the
// goroutine is done with the connection.
func (w *Window) watch(wake chan<- struct{}) (end func(), err error) {
	var pipe [2]int
	if err := unix.Pipe2(pipe[:], unix.O_CLOEXEC); err != nil {
		return nil, fmt.Errorf("window: a pipe to wait on: %w", err)
	}
	fds := []unix.PollFd{{Fd: xConnectionNumber(w.dpy), Events: unix.POLLIN}, {Fd: int32(pipe[0]), Events: unix.POLLIN}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, err := unix.Poll(fds, -1); err != nil && err != unix.EINTR || fds[1].Revents != 0 {
				return
			}
			if fds[0].Revents == 0 {
				continue
			}
			select {
			case wake <- struct{}{}:
			case <-w.stop:
				return
			}
		}
	}()
	return func() {
		unix.Close(pipe[1]) // read as its end
		<-done
		unix.Close(pipe[0])
	}, nil
}

// present shows the newest frame posted, by what it changed: a frame that changed
// nothing, at the cell drawn last, is not drawn again
func (w *Window) present() {
	if !w.lost { // as a zoom's hints may have found
		w.presenter.show(w)
	}
}

// draw shows the frame last shown in the window as it now is
func (w *Window) draw() { w.presenter.draw(w) }

// press takes a key going down, or repeating: a chord the window keeps for itself,
// or a key it posts
func (w *Window) press(ev *xEvent) bool {
	code, state := uint32(ev.int32At(84)), uint32(ev.int32At(80))
	keysym := lookup(ev, state)
	if mask := modifierMask(keysym); mask != 0 {
		w.modified(heldButton(state), modifiers(state|mask))
	}
	if by, ok := zoomKey(keysym, state); ok && w.zooms() {
		return w.zoom(by)
	}
	if pasteKey(keysym, state) && !w.leaves.paste {
		if code != w.pasteKey { // a repeat pastes nothing
			w.pasteKey = code
			xConvertSelection(w.dpy, w.selections[Clipboard], w.utf8, w.pasteAtom, w.win, ev.uint64At(56))
			xFlush(w.dpy)
		}
		return true
	}
	if k := keyOf(ev); k.Key != terminal.KeyNone {
		w.keys.Down(code, k, w.keys.Held(code))
	}
	return true
}

// up takes the key of a keycode coming up
func (w *Window) up(code uint32) {
	if code == w.pasteKey {
		w.pasteKey = 0
	}
	w.keys.Up(code)
}

// keyOf is the key in full of a key press, as the server's keymap names it
func keyOf(ev *xEvent) terminal.Event {
	state := uint32(ev.int32At(80))
	return keyIn(lookup(ev, state), lookup(ev, state&^(stateShift|stateLock)), lookup(ev, (state|stateShift)&^stateLock),
		lookup(ev, 0), state)
}

// lookup is the keysym a key event's key gives with the modifiers and group
// state holds, the group in its bits 13 and 14 as XKB keeps it
func lookup(ev *xEvent, state uint32) uint64 {
	e := *ev
	*(*uint32)(unsafe.Add(unsafe.Pointer(&e), 80)) = state
	var keysym uint64
	var buf [32]byte
	xLookupString(&e, &buf[0], int32(len(buf)), &keysym, 0)
	return keysym
}

// recell hands the presenter the cell a zoom or the scale left, and the window manager. The
// pixels past whole cells are the base its steps count from, or it might resize the window
// at once, until it next sizes the window itself.
func (w *Window) recell() {
	w.presenter.cell(w)
	w.hint(w.winW%w.cw, w.winH%w.ch)
}

// hint tells the window manager the cell to resize the window by, from a base of pixels on,
// where it was told another; but in a state that holds the size, as one may then restore
// the window to another than it had. The state is read here, as it may come after a resize.
func (w *Window) hint(baseW, baseH int) {
	h := sizeHints{flags: hintMinSize | hintResizeInc | hintBaseSize,
		minW: int32(min(baseW+w.cw, w.winW)), minH: int32(min(baseH+w.ch, w.winH)),
		incW: int32(w.cw), incH: int32(w.ch), baseW: int32(baseW), baseH: int32(baseH)}
	if h == w.hints || w.lost {
		return
	}
	if _, held := w.states(); !held && !w.lost {
		w.hints = h
		xSetWMNormalHints(w.dpy, w.win, &w.hints)
	}
}

// pump handles every X event queued; false once the window was told to stop
// while posting, or its server went
func (w *Window) pump() bool {
	var ev xEvent
	for !w.lost && xPending(w.dpy) > 0 {
		xNextEvent(w.dpy, &ev)
		if !w.handle(&ev) {
			return false
		}
	}
	return !w.lost
}

func (w *Window) handle(ev *xEvent) bool {
	if w.im != 0 && w.filtered(ev) {
		return true
	}
	switch ev.int32At(0) {
	case xKeyPress:
		if ev.int32At(84) == 0 && w.ic != 0 {
			return w.typed(ev)
		}
		return w.press(ev)
	case xKeyRelease:
		var keysym uint64
		var buf [32]byte
		xLookupString(ev, &buf[0], int32(len(buf)), &keysym, 0)
		if mask := modifierMask(keysym); mask != 0 {
			state := uint32(ev.int32At(80))
			w.modified(heldButton(state), modifiers(state&^mask))
		}
		w.up(uint32(ev.int32At(84)))
	case xFocusIn, xFocusOut:
		// Focus gone to a child, or the pointer's part in a change to the pointer
		// root, leaves the keys here; any other change takes their releases away
		if detail := ev.int32At(44); detail != notifyInferior && detail != notifyPointer {
			in := ev.int32At(0) == xFocusIn
			if !in {
				w.keys.Lost()
			}
			w.focusIM(in)
			return w.post(terminal.Event{Type: terminal.EventFocus, Focused: in})
		}
	case xButtonPress, xButtonRelease, xMotionNotify:
		if ev.int32At(0) == xButtonPress {
			if by, ok := zoomWheel(ev.int32At(84), uint32(ev.int32At(80))); ok && w.zooms() {
				return w.zoom(by)
			}
		}
		if m, ok := w.mouseEvent(ev); ok {
			return w.post(m)
		}
	case xLeaveNotify: // but by a grab, which leaves the pointer where it is, or in a drag
		if ev.int32At(80) != notifyGrab && heldButton(uint32(ev.int32At(96))) == terminal.MouseBtnNone {
			return w.left()
		}
	case xExpose, xGraphicsExpose: // uncovered, or moved from where it was covered
		if ev.int32At(56) == 0 { // the last of a run
			w.draw()
		}
	case xConfigureNotify:
		width, height := int(ev.int32At(56)), int(ev.int32At(60))
		sized := width != w.winW || height != w.winH
		going := w.resize(width, height)
		if sized {
			w.hint(0, 0)
		}
		return going
	case xClientMessage:
		if uintptr(ev.uint64At(56)) == w.deleteAtom {
			return w.post(terminal.Event{Type: terminal.EventClosed})
		}
	case xSelectionNotify: // the property is None where the clipboard has no text
		of, text := uintptr(ev.uint64At(32)), uintptr(ev.uint64At(56)) == w.pasteAtom
		if a := w.asker(of); a != nil && text {
			w.readAsk(a)
		} else if a != nil {
			w.hand(a, "", true)
		} else if of == w.win && text {
			w.pieces, w.pasted = false, nil
			return w.paste()
		}
	case xDestroyNotify: // of a selection's owner, which hands over nothing any more
		for _, a := range w.asksOf(uintptr(ev.uint64At(40))) {
			w.hand(a, "", true)
		}
	case xPropertyNotify:
		if of := uintptr(ev.uint64At(32)); of != w.win {
			if a := w.asker(of); a != nil && a.pieces && uintptr(ev.uint64At(40)) == w.pasteAtom && ev.int32At(56) == propNewValue {
				w.readAsk(a)
			}
			return true
		}
		switch atom := uintptr(ev.uint64At(40)); {
		case w.pieces && atom == w.pasteAtom && ev.int32At(56) == propNewValue:
			return w.paste()
		case atom == w.state && w.opening:
			w.opening = false // the window's own writing; a manager's comes behind it
		case atom == w.state:
			full, held := w.states()
			w.filled.Store(full)
			if w.held && !held { // sized again by its manager, by the cell a zoom left meanwhile
				w.hint(0, 0)
			}
			w.held = held
		}
	case xSelectionRequest:
		w.answer(ev)
	case xSelectionClear: // another program's copy took the selection
		for sel, atom := range w.selections {
			if atom == uintptr(ev.uint64At(40)) {
				w.copied[sel] = nil
			}
		}
	}
	return true
}

// setTitle names the window, for a window manager that reads UTF-8 and one that
// reads Latin-1 alone
func (w *Window) setTitle(title string) {
	xStoreName(w.dpy, w.win, title)
	xChangeBytes(w.dpy, w.win, w.netName, w.utf8, 8, propModeReplace, title, int32(len(title)))
	xFlush(w.dpy)
}

// askFullscreen asks the window manager for full screen, or back, as EWMH has a window
// on screen ask: by a message to the root window
func (w *Window) askFullscreen(on bool) {
	// ClientMessage: the window, the message's atom, its format and data, after the
	// event's type, serial, flag and display. The data are 1 to add a state or 0 to
	// take it away, the state, no second, and 1 for an application's ask.
	var ev xEvent
	*(*int32)(unsafe.Pointer(&ev)) = xClientMessage
	if on {
		ev[7] = 1
	}
	ev[4], ev[5], ev[6], ev[8], ev[10] = int64(w.win), int64(w.state), 32, int64(w.stateFull), 1
	xSendEvent(w.dpy, xRootWindow(w.dpy, xDefaultScreen(w.dpy)), 0, xManagerMask, &ev)
	xFlush(w.dpy)
}

// states reads whether the window is in full screen, and whether that or being maximized
// holds its size, by the states its manager wrote on it
func (w *Window) states() (full, held bool) {
	var kind uintptr
	var format int32
	var n, after uint64
	var data *byte
	xGetWindowProperty(w.dpy, w.win, w.state, 0, propWhole, 0, xaAtom, &kind, &format, &n, &after, &data)
	if data == nil {
		return false, false
	}
	defer xFree(data)
	if format == 32 { // atoms, a C long each
		in := unsafe.Slice((*uintptr)(unsafe.Pointer(data)), n)
		full = slices.Contains(in, w.stateFull)
		held = full || slices.Contains(in, w.stateMax[0]) || slices.Contains(in, w.stateMax[1])
	}
	return full, held
}

// ring sounds the server's bell at the volume its user set
func (w *Window) ring() {
	xBell(w.dpy, 0)
	xFlush(w.dpy)
}

// takes reports whether a text of n bytes is copied to sel: a requestor is answered
// in one request
func (w *Window) takes(sel Selection, n int) bool { return sel <= Primary && n <= w.most }

// offer takes sel for the window, to answer its requestors with text
func (w *Window) offer(sel Selection, text string) {
	w.copied[sel] = &text
	xSetSelectionOwner(w.dpy, w.selections[sel], w.win, 0)
	xFlush(w.dpy)
}

// request asks sel's owner for its text, which handle posts as a paste
func (w *Window) request(sel Selection) {
	xConvertSelection(w.dpy, w.selections[sel], w.utf8, w.pasteAtom, w.win, 0)
	xFlush(w.dpy)
}

// answer gives a program that asked for a selection the window owns its text, or
// the targets it comes as, in the property the program named, and tells it so;
// any other ask is refused with no property
func (w *Window) answer(ev *xEvent) {
	requestor, selection := uintptr(ev.uint64At(40)), uintptr(ev.uint64At(48))
	target, property := uintptr(ev.uint64At(56)), uintptr(ev.uint64At(64))
	if property == 0 {
		property = target // a requestor older than ICCCM names none
	}
	var text *string
	for sel, atom := range w.selections {
		if atom == selection {
			text = w.copied[sel]
		}
	}
	switch {
	case text == nil:
		property = 0
	case target == w.targets:
		atoms := [2]uintptr{w.targets, w.utf8}
		xChangeProperty(w.dpy, requestor, property, xaAtom, 32, propModeReplace, &atoms[0], int32(len(atoms)))
	case target == w.utf8:
		xChangeBytes(w.dpy, requestor, property, w.utf8, 8, propModeReplace, *text, int32(len(*text)))
	default:
		property = 0
	}
	// SelectionNotify: the requestor, the selection, the target, the property
	// and the request's time, after the event's type, serial, flag and display
	var notify xEvent
	*(*int32)(unsafe.Pointer(&notify)) = xSelectionNotify
	notify[3], notify[4], notify[5] = int64(w.dpy), int64(requestor), int64(selection)
	notify[6], notify[7], notify[8] = int64(target), int64(property), int64(ev.uint64At(72))
	xSendEvent(w.dpy, requestor, 0, 0, &notify)
	xFlush(w.dpy)
}

// paste reads what the clipboard's owner wrote to the paste's property, deleting
// it, and posts the text as one paste. A large text comes in pieces, INCR first:
// each deletion asks for the next piece, and an empty one ends it.
func (w *Window) paste() bool {
	var kind uintptr
	var format int32
	var n, after uint64
	var data *byte
	xGetWindowProperty(w.dpy, w.win, w.pasteAtom, 0, propWhole, 1, 0, &kind, &format, &n, &after, &data)
	if data != nil {
		defer xFree(data)
	}
	var text []byte
	if format == 8 {
		text = unsafe.Slice(data, n)
	}
	switch {
	case kind == w.incr:
		w.pieces = true
		return true
	case w.pieces && len(text) > 0:
		w.pasted = append(w.pasted, text...)
		return true
	case w.pieces:
		text, w.pasted, w.pieces = w.pasted, nil, false
	}
	return len(text) == 0 || w.post(terminal.Event{Type: terminal.EventPaste, Text: string(text)})
}

// asking is what the X server is asked by for an ask: the window the text comes to, the one
// of the selection's owner, 0 for this window itself, and the text as its pieces come, or
// that they are too many and go unread
type asking struct {
	win, owner       uintptr
	pieces, overlong bool
	got              []byte
}

// begin asks sel's owner for its text, to a window of the ask's own: so its answer is told
// from the user's paste, and one that comes too late from the next ask's. The server says
// nothing of an owner that ends before it answered, so its window is watched.
func (w *Window) begin(a *ask) {
	if w.lost {
		return // and refused as the thread ends
	}
	owner := xGetSelectionOwner(w.dpy, w.selections[a.sel])
	if w.lost {
		return
	}
	if owner == 0 {
		w.hand(a, "", true)
		return
	}
	a.win = xCreateSimpleWindow(w.dpy, xRootWindow(w.dpy, xDefaultScreen(w.dpy)), 0, 0, 1, 1, 0, 0, 0)
	xSelectInput(w.dpy, a.win, xPropertyMask)
	if owner != w.win {
		a.owner = owner
		xSelectInput(w.dpy, owner, xStructureMask)
	}
	xConvertSelection(w.dpy, w.selections[a.sel], w.utf8, w.pasteAtom, a.win, 0)
	xFlush(w.dpy)
	a.wait = time.AfterFunc(askWait, func() { w.tell(func() { a.late.Store(true) }) })
}

// forget takes an ask's window from the server, and the watch on its owner with the last
// ask of that
func (w *Window) forget(a *ask) {
	if a.win == 0 || w.lost {
		return
	}
	xDestroyWindow(w.dpy, a.win)
	if a.owner != 0 && len(w.asksOf(a.owner)) == 0 {
		xSelectInput(w.dpy, a.owner, 0)
	}
	xFlush(w.dpy)
}

// asksOf are the asks out of the selections a window owns
func (w *Window) asksOf(owner uintptr) (of []*ask) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, a := range w.wanted {
		if a.owner == owner {
			of = append(of, a)
		}
	}
	return of
}

// asker is the ask whose window win is, nil for none
func (w *Window) asker(win uintptr) *ask {
	if win == w.win || win == 0 {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, a := range w.wanted {
		if a.win == win {
			return a
		}
	}
	return nil
}

// readAsk reads what a selection's owner wrote for an ask, and no more of it than the ask
// takes: a longer text is refused, by the size INCR names or once its pieces are more, and
// what is still to come of it is deleted unread: an owner left with a piece may hand nothing
// to anyone again, as xclip.
func (w *Window) readAsk(a *ask) {
	var kind uintptr
	var format int32
	var n, after uint64
	var data *byte
	words := int64(0)
	if !a.overlong {
		words = min(int64(a.most-len(a.got))/4+1, propWhole)
	}
	xGetWindowProperty(w.dpy, a.win, w.pasteAtom, 0, words, 0, 0, &kind, &format, &n, &after, &data)
	if data != nil {
		defer xFree(data)
	}
	if w.lost || a.pieces && kind == 0 {
		return // nothing there: the next piece is to come
	}
	var text []byte
	if format == 8 {
		text = unsafe.Slice(data, n)
	}
	first := kind == w.incr && !a.pieces
	size := uint64(len(a.got)+len(text)) + after
	if first && format == 32 && n > 0 {
		size = *(*uint64)(unsafe.Pointer(data))
	}
	if a.got = append(a.got, text...); size > uint64(a.most) || a.overlong {
		a.overlong, a.got = true, nil
		a.tellAsker("", false)
	}
	if !first && (!a.pieces || len(text) == 0 && after == 0) { // the whole of it, or its end
		w.hand(a, string(a.got), true)
		return
	}
	a.pieces = true
	xDeleteProperty(w.dpy, a.win, w.pasteAtom) // which asks for the next piece
	xFlush(w.dpy)
	a.wait.Reset(askWait)
	a.late.Store(false)
}

// mouseEvent is the terminal event for a button or motion event, a motion carrying
// the first button its state holds; a wheel step is its press alone
func (w *Window) mouseEvent(ev *xEvent) (terminal.Event, bool) {
	state := uint32(ev.int32At(80))
	px, py, mods := int(ev.int32At(64)), int(ev.int32At(68)), modifiers(state)
	kind, button := ev.int32At(0), ev.int32At(84)
	if kind == xMotionNotify {
		return w.pointerEvent(px, py, heldButton(state), terminal.MouseActionMove, mods)
	}
	named, action := terminal.MouseBtnNone, terminal.MouseActionPress
	if button >= 1 && int(button) <= len(xButtons) {
		named = xButtons[button-1]
	}
	if kind == xButtonRelease {
		action = terminal.MouseActionRelease
	}
	m, ok := w.pointerEvent(px, py, named, action, mods)
	return m, ok && named != terminal.MouseBtnNone && (kind == xButtonPress || button < 4 || button > 7)
}

// xButtons is X's button numbering from 1: left, middle, right, the wheel up,
// down, left and right, then back and forward
var xButtons = []terminal.MouseButton{terminal.MouseBtnLeft, terminal.MouseBtnMiddle, terminal.MouseBtnRight,
	terminal.MouseBtnWheelUp, terminal.MouseBtnWheelDown, terminal.MouseBtnWheelLeft, terminal.MouseBtnWheelRight,
	terminal.MouseBtnBack, terminal.MouseBtnForward}
