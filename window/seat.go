//go:build linux || freebsd

package window

import (
	"cmp"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lixenwraith/terminal"
	"golang.org/x/sys/unix"
)

// seat is a Wayland window's keyboard, its pointer and the selections, one user's
type seat struct {
	self, board, mouse uintptr // the seat, its keyboard and its pointer, 0 for none

	focused bool
	serial  uint32 // of the last key, button or focus, by which the compositor takes a selection
	state   uint32 // the modifiers and the buttons held, as X's state has them
	group   uint32
	layout  func() *keymap // read by a goroutine as it comes, and waited for
	compose func() *composer

	delay, every time.Duration // until a held key repeats, and between its repeats; every 0 for never
	repeating    uint32        // the key that does, 0 for none
	timer        *time.Timer

	px, py int // where the pointer is, in pixels of the cells' surface
	wheels [2]wheel
	shapes uintptr // the compositor's own pointers, 0 where it has none
	shape  uintptr
	theme  theme

	held [2]selected // by Selection
}

// wheel is what a wheel or a finger moved along an axis, down or right: in 120ths of a notch,
// or logical pixels, since the last frame, and what is short of a step since those before
type wheel struct {
	notches int
	slid    float64
	rest    int
}

// theme is the user's pointer in pictures, for a compositor with no shapes
type theme struct {
	loaded, surface, view uintptr
	scale                 ratio
}

// listen binds the seat and what the window hears of it
func (y *wayland) listen() {
	y.layout, y.compose = func() *keymap { return nil }, sync.OnceValue(newComposer)
	go y.compose()
	y.timer = time.NewTimer(time.Hour)
	y.timer.Stop()
	y.repeat = y.timer.C
	if y.self = y.bind("wl_seat", 8); y.self == 0 {
		return
	}
	y.shapes = y.bind("wp_cursor_shape_manager_v1", 1)
	y.hear(y.self, func(event uint32, a *wlArgs) {
		const hasPointer, hasKeyboard = 1, 2
		if event != 0 {
			return
		}
		if has := a.uint(0)&hasPointer != 0; has && y.mouse == 0 {
			y.mouse = y.make(y.self, 0, "wl_pointer", 0)
			y.hear(y.mouse, y.pointed)
			if y.shapes != 0 {
				y.shape = y.make(y.shapes, 1, "wp_cursor_shape_device_v1", 0, y.mouse)
			}
		} else if !has && y.mouse != 0 {
			if y.shape != 0 {
				y.destroy(y.shape, 0)
			}
			y.dismiss(y.mouse, 1)
			y.mouse, y.shape = 0, 0
		}
		if has := a.uint(0)&hasKeyboard != 0; has && y.board == 0 {
			y.board = y.make(y.self, 1, "wl_keyboard", 0)
			y.hear(y.board, y.keyed)
		} else if !has && y.board != 0 {
			y.dismiss(y.board, 0)
			y.board = 0
			y.blur()
		}
	})
	if texts := y.bind("zwp_text_input_manager_v3", 1); texts != 0 {
		y.method.text = y.make(texts, 1, "zwp_text_input_v3", 0, y.self)
		y.hear(y.method.text, y.composes)
	}
	for sel := range y.held {
		s := &y.held[sel]
		s.kind = &selectionKinds[sel]
		s.offers = map[uintptr][]string{}
		if s.maker = y.bind(s.kind.maker, s.kind.version); s.maker != 0 {
			s.device = y.make(s.maker, 1, s.kind.device, 0, y.self)
			y.hear(s.device, func(event uint32, a *wlArgs) { y.selects(s, event, a) })
		}
	}
}

// dismiss ends a keyboard or a pointer that is gone, which a seat before version 3 has no
// request for
func (y *wayland) dismiss(proxy uintptr, request uint32) {
	if wlVersion(proxy) < 3 {
		y.drop(proxy)
	} else {
		y.destroy(proxy, request)
	}
}

// unseat lets go of what the window has of a keyboard's layout and a pointer's pictures
func (y *wayland) unseat() {
	if y.layout == nil {
		return
	}
	y.timer.Stop()
	y.layout().end()
	y.compose().end()
	if y.theme.loaded != 0 {
		wlThemeDestroy(y.theme.loaded)
	}
}

// keyed takes a keyboard's events
func (y *wayland) keyed(event uint32, a *wlArgs) {
	switch event {
	case 0: // a layout; the one before may still be compiling
		text := keymapText(a.uint(0), int(a.int(1)), int(a.uint(2)))
		old := y.layout
		y.layout = sync.OnceValue(func() *keymap {
			old().end()
			return newKeymap(text)
		})
		go y.layout()
	case 1:
		y.serial, y.focused = a.uint(0), true
		for sel := range y.held {
			if later := y.held[sel].later; later != nil {
				y.offer(Selection(sel), *later)
			}
		}
		y.going = y.post(terminal.Event{Type: terminal.EventFocus, Focused: true}) && y.going
	case 2:
		y.blur()
	case 3:
		y.serial = a.uint(0)
		y.key(a.uint(2)+evdevCode, a.uint(3) != 0)
	case 4:
		mods := a.uint(1) | a.uint(2) | a.uint(3)
		y.state, y.group = y.state&^stateMods|mods&stateMods, a.uint(4)
	case 5:
		if y.every, y.delay = 0, time.Duration(a.int(1))*time.Millisecond; a.int(0) > 0 {
			y.every = time.Second / time.Duration(a.int(0))
		}
	}
}

// evdevCode is what a layout's code of a key has over the kernel's, as X's has, and stateMods
// are the bits of X's state that are modifiers, a layout's first eight
const evdevCode, stateMods = 8, 0xff

// blur is the keyboard's focus leaving: the keys held are let go of, and none repeats
func (y *wayland) blur() {
	y.halt()
	y.keys.Lost()
	y.pasteKey, y.state = 0, y.state&^stateMods
	y.compose().reset()
	if y.focused {
		y.focused = false
		y.going = y.post(terminal.Event{Type: terminal.EventFocus}) && y.going
	}
}

// key takes a key going down, with its first repeat to come, or up
func (y *wayland) key(code uint32, down bool) {
	keys := y.layout()
	if keys == nil {
		return
	}
	if !down {
		if code == y.repeating {
			y.halt()
		}
		if mask := modifierMask(keys.sym(code, y.state, y.group)); mask != 0 {
			y.modified(heldButton(y.state), modifiers(y.state&^mask))
		}
		y.up(code)
		return
	}
	y.stroke(keys, code)
	if y.every > 0 && xkbRepeats(keys.keys, code) != 0 {
		y.repeating = code
		y.timer.Reset(y.delay)
	}
}

// again repeats the key held, at the rate the compositor named
func (y *wayland) again() {
	if keys := y.layout(); y.repeating != 0 && keys != nil {
		y.stroke(keys, y.repeating)
		y.timer.Reset(y.every)
	}
}

func (y *wayland) halt() {
	y.repeating = 0
	y.timer.Stop()
}

// stroke takes a key going down, or repeating: one a dead key or a Compose sequence is
// composed with, or as an X window's press
func (y *wayland) stroke(keys *keymap, code uint32) {
	key, sym := keys.key(code, y.state, y.group), keys.sym(code, y.state, y.group)
	if y.state&stateControl != 0 {
		y.compose().reset() // a chord, which types nothing
	} else if text, kept := y.compose().feed(sym); kept {
		if text != "" {
			if key.Text == "" { // a dead key pressed twice, for one, which alone types nothing
				key = terminal.Event{Type: terminal.EventKey, Key: terminal.KeyRune, Modifiers: key.Modifiers}
			}
			y.spell(typeable(text), key, code)
		}
		return
	}
	y.going = y.pressed(code, y.state, sym, key, func() { y.request(Clipboard) }) && y.going
}

// keymap is a keyboard's layout, as the compositor hands it over, and a state to look a key up in
type keymap struct{ ctx, keys, state uintptr }

// keymapText reads the layout a compositor sent, nil for one of another format than XKB's
func keymapText(format uint32, fd, size int) []byte {
	defer unix.Close(fd)
	if format != 1 || size <= 0 {
		return nil
	}
	mapped, err := unix.Mmap(fd, 0, size, unix.PROT_READ, unix.MAP_PRIVATE)
	if err != nil {
		return nil
	}
	defer unix.Munmap(mapped)
	return append(slices.Clone(mapped), 0)
}

// newKeymap compiles a layout's text, some ms of work, nil for one that is none
func newKeymap(text []byte) *keymap {
	if text == nil {
		return nil
	}
	k := &keymap{ctx: xkbContext(0)}
	const textV1 = 1
	if k.keys = xkbKeymap(k.ctx, &text[0], textV1, 0); k.keys == 0 {
		xkbContextEnd(k.ctx)
		return nil
	}
	k.state = xkbState(k.keys)
	return k
}

func (k *keymap) end() {
	if k != nil {
		xkbStateEnd(k.state)
		xkbKeymapEnd(k.keys)
		xkbContextEnd(k.ctx)
	}
}

// sym is the keysym a key gives with the modifiers of state in a group. With Control a key
// whose group has no ASCII character is the one it is in the first that has, as Xlib finds it.
func (k *keymap) sym(code, state, group uint32) uint64 {
	in := func(group uint32) uint64 {
		xkbUpdate(k.state, state&stateMods, 0, 0, 0, 0, group)
		return uint64(xkbSym(k.state, code))
	}
	sym := in(group)
	if state&stateControl != 0 && sym > 0x7f {
		for other := range xkbGroups(k.keys, code) {
			if s := in(other); s != 0 && s < 0x80 {
				return s
			}
		}
	}
	return sym
}

// key is the key in full of a press, as keyOf has it of an X server's
func (k *keymap) key(code, state, group uint32) terminal.Event {
	return keyIn(k.sym(code, state, group), k.sym(code, state&^(stateShift|stateLock), group),
		k.sym(code, (state|stateShift)&^stateLock, group), k.sym(code, 0, 0), state)
}

// composer composes dead keys and Compose sequences by the locale's table, as Xlib does
type composer struct{ ctx, table, state uintptr }

// newComposer reads the table of the locale the environment names, a plain C one's being the
// whole one; a system with none composes nothing
func newComposer() *composer {
	c := &composer{ctx: xkbContext(0)}
	locale := cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_CTYPE"), os.Getenv("LANG"))
	if locale == "" || locale == "C" || locale == "POSIX" {
		locale = "C.UTF-8"
	}
	for _, name := range []string{locale, "en_US.UTF-8"} {
		if c.table = xkbTable(c.ctx, name, 0); c.table != 0 {
			c.state = xkbCompose(c.table, 0)
			break
		}
	}
	return c
}

func (c *composer) end() {
	if c.state != 0 {
		xkbComposeEnd(c.state)
		xkbTableEnd(c.table)
	}
	xkbContextEnd(c.ctx)
}

func (c *composer) reset() {
	if c.state != 0 {
		xkbReset(c.state)
	}
}

// feed takes a key's keysym, and reports whether a sequence keeps it, with the text one
// composes that it ends: "" while it goes on, and where it comes to nothing
func (c *composer) feed(sym uint64) (text string, kept bool) {
	const accepted, composing, composed, cancelled = 1, 1, 2, 3
	if c.state == 0 || xkbFeed(c.state, uint32(sym)) != accepted {
		return "", false // a modifier's, which ends none
	}
	switch xkbStatus(c.state) {
	case composing, cancelled:
		return "", true
	case composed:
		buf := make([]byte, 256)
		n := int(xkbText(c.state, &buf[0], uint64(len(buf))))
		return string(buf[:min(max(n, 0), len(buf)-1)]), true
	}
	return "", false
}

// pointed takes a pointer's events
func (y *wayland) pointed(event uint32, a *wlArgs) {
	if y.steer(event, a) {
		return
	}
	switch event {
	case 0:
		y.aim(a.uint(0), arrow)
		y.moveTo(a.fixed(2), a.fixed(3))
	case 1:
		for i, bit := range [...]uint32{stateButton1, stateButton2, stateButton3} {
			if y.state&bit != 0 { // its release goes elsewhere
				y.state &^= bit
				y.point(xButtons[i], terminal.MouseActionRelease)
			}
		}
		y.going = y.left() && y.going
	case 2:
		y.moveTo(a.fixed(1), a.fixed(2))
	case 3:
		y.serial = a.uint(0)
		y.button(a.uint(2), a.uint(3) != 0)
	case 4:
		if w := y.wheel(a.uint(1)); w != nil {
			w.slid += a.fixed(2)
		}
	case 7: // fingers lifted
		if w := y.wheel(a.uint(1)); w != nil {
			w.rest = 0
		}
	case 8:
		if w := y.wheel(a.uint(0)); w != nil {
			w.notches += 120 * a.int(1)
		}
	case 9:
		if w := y.wheel(a.uint(0)); w != nil {
			w.notches += a.int(1)
		}
	}
	const framed = 5 // the version from which on one tells that all of a move is said
	if event == framed || event == 4 && wlVersion(y.mouse) < framed {
		y.scroll()
	}
}

// moveTo takes the pointer to a point of the window, which comes cut to a 256th: half of one
// more has a pixel's own corner on it at any scale
func (y *wayland) moveTo(x, at float64) {
	pixel := func(v float64, of int) int {
		return int(math.Floor((v + 1.0/512 - float64((of-y.whole(of))/2)) * y.scale.float()))
	}
	y.px, y.py = pixel(x, y.width), pixel(at, y.height)
	y.point(heldButton(y.state), terminal.MouseActionMove)
}

// point posts what the pointer does where it is, where the program asked for it
func (y *wayland) point(button terminal.MouseButton, action terminal.MouseAction) {
	if ev, ok := y.pointerEvent(y.px, y.py, button, action, modifiers(y.state)); ok {
		y.going = y.post(ev) && y.going
	}
}

// button takes a button by the kernel's number, from the left one's on: left, right, middle,
// back and forward, any other passed over as X's are
func (y *wayland) button(code uint32, down bool) {
	const left = 0x110
	of := [...]struct {
		button terminal.MouseButton
		bit    uint32
	}{{terminal.MouseBtnLeft, stateButton1}, {terminal.MouseBtnRight, stateButton3}, {terminal.MouseBtnMiddle, stateButton2},
		{terminal.MouseBtnBack, 0}, {terminal.MouseBtnForward, 0}}
	if code < left || code-left >= uint32(len(of)) {
		return
	}
	if b := of[code-left]; down {
		y.point(b.button, terminal.MouseActionPress)
		y.state |= b.bit
	} else {
		y.state &^= b.bit
		y.point(b.button, terminal.MouseActionRelease)
	}
}

func (y *wayland) wheel(axis uint32) *wheel {
	if axis >= uint32(len(y.wheels)) {
		return nil
	}
	return &y.wheels[axis]
}

// slidStep is how many logical pixels a finger slides for a step, as many as Xwayland has
const slidStep = 10

// scroll takes what the wheels moved a step at a time: a zoom's with Ctrl held, or else a
// wheel button's press, by X's numbers from the wheel up on
func (y *wayland) scroll() {
	for axis := range y.wheels {
		w := &y.wheels[axis]
		by := w.notches
		if by == 0 {
			by = int(w.slid * 120 / slidStep)
		}
		w.notches, w.slid = 0, 0
		for w.rest += by; w.rest >= 120 || w.rest <= -120; {
			back := int32(1)
			if w.rest < 0 {
				back = 0
				w.rest += 240
			}
			w.rest -= 120
			button := 4 + 2*int32(axis) + back
			if zoom, ok := zoomWheel(button, y.state); ok && y.zooms() {
				y.going = y.zoom(zoom) && y.going
			} else {
				y.point(xButtons[button-1], terminal.MouseActionPress)
			}
		}
	}
}

// aim gives the pointer a shape: the compositor's own, or the picture the user's theme has of
// it. serial is that of its coming in.
func (y *wayland) aim(serial uint32, as pointerShape) {
	if y.shape != 0 {
		y.send(y.shape, 1, serial, as.number)
		return
	}
	if loadCursor() != nil {
		return
	}
	t := &y.theme
	if t.scale != y.scale {
		size := pointerSize(os.Getenv("XCURSOR_SIZE")) * y.scale.pixels / y.scale.to
		loaded := wlThemeLoad(cmp.Or(os.Getenv("XCURSOR_THEME"), "default"), int32(size), y.shm)
		if loaded == 0 {
			return
		}
		if t.loaded != 0 {
			wlThemeDestroy(t.loaded)
		}
		t.loaded, t.scale = loaded, y.scale
	}
	cursor := wlThemeCursor(t.loaded, as.names[0])
	if cursor == nil {
		cursor = wlThemeCursor(t.loaded, as.names[1])
	}
	if cursor == nil || cursor.images == 0 {
		return
	}
	if t.surface == 0 {
		t.surface = y.make(y.surfaces, 0, "wl_surface", 0)
		t.view = y.make(y.views, 1, "wp_viewport", 0, t.surface)
	}
	image := *cursor.image
	points := func(pixels uint32) int { return ratio{y.scale.to, y.scale.pixels}.of(int(pixels)) }
	y.send(t.surface, 1, wlCursorPicture(image), 0, 0)
	y.send(t.view, 2, max(points(image.width), 1), max(points(image.height), 1))
	y.send(t.surface, 9, 0, 0, int(image.width), int(image.height))
	y.send(t.surface, 6)
	y.send(y.mouse, 0, serial, t.surface, points(image.hotX), points(image.hotY))
}

// selected is one of the two selections: what other programs offer as it, and what the
// window does
type selected struct {
	kind          *selectionKind
	maker, device uintptr              // 0 where the compositor has none
	offers        map[uintptr][]string // the offers held, by what each comes as
	offer         uintptr              // the one that is the selection, 0 for none
	source        uintptr              // the window's own, 0 for none, its text and what it was taken by
	text          string
	by            uint32
	later         *string // a copy made without the keyboard's focus, which may set none
}

// selectionKind is a selection's protocol: its interfaces, and the numbers where they part
type selectionKind struct {
	maker, device, source     string
	version                   uint32
	set, receive, endOffer    uint32 // requests, and events
	drags                     bool
	selects, sends, cancelled uint32
}

var selectionKinds = [2]selectionKind{
	Clipboard: {maker: "wl_data_device_manager", device: "wl_data_device", source: "wl_data_source", version: 3,
		set: 1, receive: 1, endOffer: 2, drags: true, selects: 5, sends: 1, cancelled: 2},
	Primary: {maker: "zwp_primary_selection_device_manager_v1", device: "zwp_primary_selection_device_v1",
		source: "zwp_primary_selection_source_v1", version: 1, endOffer: 1, selects: 1, cancelled: 1},
}

// textKinds are what a text is asked for as and offered as, the first it comes as taken
var textKinds = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING"}

// selects takes a selection's events: an offer that comes, which is the selection from the
// next on, or something dragged over the window, which takes none
func (y *wayland) selects(s *selected, event uint32, a *wlArgs) {
	end := func(offer uintptr) {
		if _, held := s.offers[offer]; held {
			delete(s.offers, offer)
			y.destroy(offer, s.kind.endOffer)
		}
	}
	switch {
	case event == 0:
		offer := a.proxy(0)
		s.offers[offer] = nil
		y.hear(offer, func(event uint32, a *wlArgs) {
			if event == 0 {
				s.offers[offer] = append(s.offers[offer], a.text(0))
			}
		})
	case event == s.kind.selects:
		if s.offer != a.proxy(0) {
			end(s.offer)
		}
		s.offer = a.proxy(0)
	case event == 1 && s.kind.drags:
		end(a.proxy(4))
	}
}

// takes reports whether the compositor has sel, for a text of any length
func (y *wayland) takes(sel Selection, _ int) bool { return sel <= Primary && y.held[sel].maker != 0 }

// offer makes text sel's, now or as the keyboard's focus comes back. A compositor takes one
// selection by a key's or a button's number: another copy behind the same is the same one's text.
func (y *wayland) offer(sel Selection, text string) {
	s := &y.held[sel]
	if !y.focused {
		s.later = &text
		return
	}
	s.later = nil
	if s.text = text; s.source != 0 && s.by == y.serial {
		return
	}
	source := y.make(s.maker, 0, s.kind.source, 0)
	y.hear(source, func(event uint32, a *wlArgs) {
		switch event {
		case s.kind.sends:
			go give(int(a.int(1)), s.text)
		case s.kind.cancelled:
			if y.destroy(source, 1); source == s.source {
				s.source, s.text = 0, ""
			}
		}
	})
	for _, kind := range textKinds {
		y.send(source, 0, kind)
	}
	s.source, s.by = source, y.serial
	y.send(s.device, s.kind.set, source, y.serial)
	y.flush()
}

// give writes text to who asked for it, for as long as they read
func give(fd int, text string) {
	unix.SetNonblock(fd, true)
	f := os.NewFile(uintptr(fd), "selection")
	defer f.Close()
	for len(text) > 0 {
		f.SetWriteDeadline(time.Now().Add(10 * askWait))
		n, err := f.WriteString(text[:min(len(text), 1<<16)])
		if err != nil {
			return
		}
		text = text[n:]
	}
}

// request posts sel's text as a paste
func (y *wayland) request(sel Selection) {
	y.text(sel, math.MaxInt, func(text string, ok bool) {
		if ok && text != "" {
			y.going = y.post(terminal.Event{Type: terminal.EventPaste, Text: text}) && y.going
		}
	})
}

func (y *wayland) begin(a *ask) {
	y.text(a.sel, a.most, func(text string, ok bool) { y.hand(a, text, ok) })
}

func (y *wayland) forget(*ask) {}

// text hands take sel's text, "" where it holds none, or that there is none to have: it is
// longer than most, its owner says nothing for askWait, or the window has not the keyboard's
// focus, without which no compositor tells it what the selection is
func (y *wayland) text(sel Selection, most int, take func(text string, ok bool)) {
	s := &y.held[sel]
	kind := ""
	for _, k := range textKinds {
		if slices.Contains(s.offers[s.offer], k) {
			kind = k
			break
		}
	}
	switch {
	case s.source != 0:
		take(s.text, len(s.text) <= most)
		return
	case !y.focused:
		take("", false)
		return
	case kind == "":
		take("", true)
		return
	}
	var pipe [2]int
	if unix.Pipe2(pipe[:], unix.O_CLOEXEC) != nil {
		take("", false)
		return
	}
	y.send(s.offer, s.kind.receive, kind, pipe[1])
	y.flush()
	unix.Close(pipe[1])
	unix.SetNonblock(pipe[0], true)
	from := os.NewFile(uintptr(pipe[0]), "selection")
	go func() {
		text, ok := drain(from, most)
		from.Close()
		select {
		case y.calls <- func() {
			y.read(0) // a compositor that goes ends the text with it
			take(text, ok && !y.gone)
		}:
		case <-y.done:
		}
	}()
}

// drain reads a selection's text to its end, false where it is longer than most or its owner
// is silent
func drain(from *os.File, most int) (string, bool) {
	var text strings.Builder
	piece := make([]byte, 1<<16)
	for {
		from.SetReadDeadline(time.Now().Add(askWait))
		n, err := from.Read(piece)
		if n > most-text.Len() {
			return "", false
		}
		if text.Write(piece[:n]); err != nil {
			return text.String(), errors.Is(err, io.EOF)
		}
	}
}
