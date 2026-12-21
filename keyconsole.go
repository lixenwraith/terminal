package terminal

// The console source: a kernel console's keyboard switched to raw keycodes.
// Each key types what the console types for it cooked, read as a legacy
// terminal's bytes are, or in full is the key its keymap names, and is held by
// its keycode.

// keyConsole is a kernel console whose keyboard the reader can switch to raw
// keycodes: the Linux console, FreeBSD's vt(4). The reader calls it from its
// goroutine; close comes from Fini, on another.
type keyConsole interface {
	// prepare reads what translating keys needs and readies the switch: the
	// keymap, the guard, output a Scroll Lock stopped. False when the console
	// can't go raw.
	prepare() bool

	// raw switches the keyboard to raw keycodes, false when the console refuses
	raw() bool

	// cooked switches the keyboard back to the mode raw found
	cooked()

	// keys decodes raw keycodes, keeping a partial one for the next call, and
	// reports each key event with what the console types for it and the key in
	// full its keymap names, as named makes it
	keys(data []byte, key func(code uint32, action KeyAction, typed []byte, named Event))

	// front is whether the console is the one on screen, the one the
	// keyboard types into
	front() bool

	// close switches the keyboard back if it is raw and ends the guard
	close()
}

// consoleAct is what a key asks of the console beside typing
type consoleAct struct {
	vt    int  // a console to switch to, from 1, or vtPrev or vtNext; zero for none
	leds  bool // the lock flags changed
	start bool // restart output stopped with Scroll Lock
}

// Console switches a key asks for beside switching to a console by number
const (
	vtPrev = -1 // the console before this one
	vtNext = -2 // the console after this one
)

// consoleBackend is a backend on a kernel console
type consoleBackend interface {
	keyConsole() keyConsole
}

// backendConsole is the console b runs on, nil for none
func backendConsole(b Backend) keyConsole {
	if c, ok := b.(consoleBackend); ok {
		return c.keyConsole()
	}
	return nil
}

// rawConsole switches the console's keyboard raw for releases; a console that
// refuses is not asked again, or not until the next ask when it may not
// refuse then
func (r *inputReader) rawConsole() {
	// An ESC waiting for its timeout was Escape, pressed before the switch
	if ev, ok := loneEscape[string(r.buf)]; ok {
		r.sendKey(0, ev)
	}
	r.buf = r.buf[:0]
	if r.keysRaw == nil {
		r.consoleHas = -1
		return
	}
	if ok, again := r.keysRaw(); !ok {
		r.consoleHas = -1
		if again {
			r.consoleHas = -2
		}
		return
	}
	r.holds = KeyHolds{}
	r.source = KeySourceConsole
}

// consoleRead reads raw keycodes, and ends every hold while another console
// has the keyboard: their releases go there
func (r *inputReader) consoleRead(data []byte) {
	if len(data) > 0 {
		r.console.keys(data, r.consoleKey)
	}
	if !r.console.front() {
		r.holds.ReleaseAll(r.sendEvent)
	}
}

// consoleKey sends a key event as what the console types for it reads: the
// last key held by the keycode, any before it as taps, as a dead key's
// character the key types before its own. In full the key held is the one its
// keymap names, typing the character the console typed for it.
func (r *inputReader) consoleKey(code uint32, action KeyAction, typed []byte, named Event) {
	if action == KeyRelease {
		r.sendKey(code, Event{Type: EventKey, Action: KeyRelease})
		return
	}
	var last Event
	have := false
	r.typedKeys(typed, func(ev Event) {
		if have {
			r.sendKey(0, last)
		}
		last, have = ev, true
	})
	switch {
	case r.report&KeyReportFull != 0 && named.Key != KeyNone:
		if have && last.Key == KeyRune {
			named.Text = runeText(last.Rune)
		}
		named.Action = action
		r.sendKey(code, named)
	case have:
		last.Action = action
		r.sendKey(code, last)
	}
}

// pc101 is the character each key types unshifted in the PC-101 layout, by its
// keycode, which the Linux console and FreeBSD's vt(4) share for these keys
const pc101 = "\x00\x001234567890-=\x00\x00qwertyuiop[]\x00\x00asdfghjkl;'`\x00\\zxcvbnm,./\x00\x00\x00 "

// baseKey is the key in the base layout of a keycode, zero for none or for the
// key itself
func baseKey(code int, key rune) rune {
	if code >= len(pc101) || rune(pc101[code]) == key {
		return 0
	}
	return rune(pc101[code])
}

// textKey is the key a console keymap's character names: Escape, Tab,
// Backspace and Enter by their control characters, KeyNone for another
func textKey(r rune) (Key, rune) {
	switch {
	case r == 0x1b:
		return KeyEscape, 0
	case r == '\t':
		return KeyTab, 0
	case r == 0x7f, r == 0x08:
		return KeyBackspace, 0
	case r == '\r', r == '\n':
		return KeyEnter, 0
	case !printable(r):
		return KeyNone, 0
	}
	return KeyRune, r
}

// typedKeys reads what a console types for one key as a legacy terminal's
// input reads, the key whole: an ESC it ends with is Escape
func (r *inputReader) typedKeys(typed []byte, key func(Event)) {
	if len(typed) == 0 {
		return
	}
	p := r.typer
	if p == nil {
		// A parser of its own: no paste, no protocol, no stop
		p = &inputReader{eventCh: make(chan Event, 512)}
		r.typer = p
	}
	p.dropCSI = false
	n := p.parseInput(typed)
	if ev, ok := loneEscape[string(typed[n:])]; ok {
		p.sendKey(0, ev)
	}
	for {
		select {
		case ev := <-p.eventCh:
			if ev.Type == EventKey && ev.Key != KeyNone {
				key(ev)
			}
		default:
			return
		}
	}
}
