package window

import (
	"unicode"
	"unicode/utf16"
	"unsafe"

	"github.com/lixenwraith/terminal"
)

// Virtual-key codes the window reads by name; a letter's or a digit's is its
// ASCII, the letter in upper case
const (
	vkShift, vkControl, vkMenu = 0x10, 0x11, 0x12
	vkTab, vkReturn, vkInsert  = 0x09, 0x0D, 0x2D
	vkNumpad0, vkAdd, vkSub    = 0x60, 0x6B, 0x6D
	vkF4, vkF11                = 0x73, 0x7A
	vkOEMPlus, vkOEMMinus      = 0xBB, 0xBD
	vkLWin, vkRWin             = 0x5B, 0x5C
	vkCapital, vkNumLock       = 0x14, 0x90
	vkProcessKey               = 0xE5 // a key an input method has taken
)

// vkKeys maps the virtual-key codes of the keys that type no character to the
// keys they are in full; the keypad's that move with Num Lock off send the main
// block's codes without the extended bit
var vkKeys = [256]terminal.Key{
	0x1B: terminal.KeyEscape, vkReturn: terminal.KeyEnter, vkTab: terminal.KeyTab, 0x08: terminal.KeyBackspace,
	0x2E: terminal.KeyDelete, vkInsert: terminal.KeyInsert,
	0x26: terminal.KeyUp, 0x28: terminal.KeyDown, 0x25: terminal.KeyLeft, 0x27: terminal.KeyRight,
	0x24: terminal.KeyHome, 0x23: terminal.KeyEnd, 0x21: terminal.KeyPageUp, 0x22: terminal.KeyPageDown,
	0x70: terminal.KeyF1, 0x71: terminal.KeyF2, 0x72: terminal.KeyF3, vkF4: terminal.KeyF4,
	0x74: terminal.KeyF5, 0x75: terminal.KeyF6, 0x76: terminal.KeyF7, 0x77: terminal.KeyF8,
	0x78: terminal.KeyF9, 0x79: terminal.KeyF10, vkF11: terminal.KeyF11, 0x7B: terminal.KeyF12,
	0x7C: terminal.KeyF13, 0x7D: terminal.KeyF14, 0x7E: terminal.KeyF15, 0x7F: terminal.KeyF16,
	0x80: terminal.KeyF17, 0x81: terminal.KeyF18, 0x82: terminal.KeyF19, 0x83: terminal.KeyF20,
	0x84: terminal.KeyF21, 0x85: terminal.KeyF22, 0x86: terminal.KeyF23, 0x87: terminal.KeyF24,
	vkCapital: terminal.KeyCapsLock, 0x91: terminal.KeyScrollLock, vkNumLock: terminal.KeyNumLock,
	0x2C: terminal.KeyPrintScreen, 0x13: terminal.KeyPause, 0x5D: terminal.KeyMenu,
	vkShift: terminal.KeyLeftShift, vkControl: terminal.KeyLeftCtrl, vkMenu: terminal.KeyLeftAlt,
	vkLWin: terminal.KeyLeftSuper, vkRWin: terminal.KeyRightSuper,
	0xFA: terminal.KeyMediaPlay, 0xB3: terminal.KeyMediaPlayPause, 0xB2: terminal.KeyMediaStop,
	0xB0: terminal.KeyMediaTrackNext, 0xB1: terminal.KeyMediaTrackPrevious,
	0xAE: terminal.KeyVolumeDown, 0xAF: terminal.KeyVolumeUp, 0xAD: terminal.KeyVolumeMute,
}

// vkKeypad maps the keypad's own virtual-key codes, and the main block's its
// keys send with Num Lock off, to its keys
var vkKeypad = map[uintptr][2]terminal.Key{ // its own code, the main block's
	vkNumpad0: {terminal.KeyKP0}, 0x61: {terminal.KeyKP1}, 0x62: {terminal.KeyKP2}, 0x63: {terminal.KeyKP3},
	0x64: {terminal.KeyKP4}, 0x65: {terminal.KeyKP5}, 0x66: {terminal.KeyKP6}, 0x67: {terminal.KeyKP7},
	0x68: {terminal.KeyKP8}, 0x69: {terminal.KeyKP9}, 0x6E: {terminal.KeyKPDecimal}, 0x6F: {terminal.KeyKPDivide},
	0x6A: {terminal.KeyKPMultiply}, vkSub: {terminal.KeyKPSubtract}, vkAdd: {terminal.KeyKPAdd},
	0x6C: {terminal.KeyKPSeparator}, 0x0C: {terminal.KeyKPBegin},
	vkInsert: {1: terminal.KeyKPInsert}, 0x23: {1: terminal.KeyKPEnd}, 0x28: {1: terminal.KeyKPDown},
	0x22: {1: terminal.KeyKPPageDown}, 0x25: {1: terminal.KeyKPLeft}, 0x27: {1: terminal.KeyKPRight},
	0x24: {1: terminal.KeyKPHome}, 0x26: {1: terminal.KeyKPUp}, 0x21: {1: terminal.KeyKPPageUp},
	0x2E: {1: terminal.KeyKPDelete},
}

// vkKey is the key in full a key message's virtual key names, with its extended
// bit and scan code: the keypad's by its codes, the main block's sent without the
// extended bit, and Enter with it; right and left modifiers
func vkKey(vk, lParam uintptr) terminal.Key {
	ext, scan := lParam>>24&1 != 0, lParam>>16&0xff
	switch pad := vkKeypad[vk]; {
	case pad[0] != terminal.KeyNone:
		return pad[0]
	case pad[1] != terminal.KeyNone && !ext:
		return pad[1]
	case vk == vkReturn && ext:
		return terminal.KeyKPEnter
	case vk == vkShift && scan == 0x36:
		return terminal.KeyRightShift
	case vk == vkControl && ext:
		return terminal.KeyRightCtrl
	case vk == vkMenu && ext:
		return terminal.KeyRightAlt
	}
	return vkKeys[uint8(vk)]
}

// vkBases are the characters the virtual keys of punctuation stand for in the
// base layout (US), as Windows names them
var vkBases = map[uintptr]rune{
	0xBA: ';', vkOEMPlus: '=', 0xBC: ',', vkOEMMinus: '-', 0xBE: '.', 0xBF: '/', 0xC0: '`',
	0xDB: '[', 0xDC: '\\', 0xDD: ']', 0xDE: '\'', ' ': ' ',
}

// vkBase is the key in the base layout a virtual key stands for, zero for none
// or for key itself: a letter's and a digit's their own
func vkBase(vk uintptr, key rune) rune {
	b := vkBases[vk]
	switch {
	case vk >= 'A' && vk <= 'Z':
		b = rune(vk) + 'a' - 'A'
	case vk >= '0' && vk <= '9':
		b = rune(vk)
	}
	if b == key {
		return 0
	}
	return b
}

// vkRune is the character a key types unshifted, as its Ctrl chord goes: a
// letter key's name, whatever script its layout types, or else what the layout
// gives it, 0 for a dead key, whose top bit Windows sets
func vkRune(vk uintptr) rune {
	if vk >= 'A' && vk <= 'Z' {
		return rune(vk)
	}
	c, _, _ := procMapVirtualKeyW.Call(vk, mapvkVKToChar)
	return max(rune(uint32(c)), 0)
}

// noKey is native.down when no key message's characters are waited for
const noKey = ^uint32(0)

// pressed is the first mouse button down as of the message being handled
func pressed() terminal.MouseButton {
	for _, b := range [...]struct {
		vk     uintptr
		button terminal.MouseButton
	}{{0x01, terminal.MouseBtnLeft}, {0x04, terminal.MouseBtnMiddle}, {0x02, terminal.MouseBtnRight}} {
		if state, _, _ := procGetKeyState.Call(b.vk); state&0x8000 != 0 {
			return b.button
		}
	}
	return terminal.MouseBtnNone
}

// held is the modifiers down as of the message being handled
func held() terminal.Modifier {
	var mods terminal.Modifier
	for _, m := range [...]struct {
		vk  uintptr
		mod terminal.Modifier
	}{{vkShift, terminal.ModShift}, {vkMenu, terminal.ModAlt}, {vkControl, terminal.ModCtrl}} {
		if state, _, _ := procGetKeyState.Call(m.vk); state&0x8000 != 0 {
			mods |= m.mod
		}
	}
	return mods
}

// keyMods are the modifiers and locks as of the message being handled, as the
// protocol names them
func keyMods() terminal.Modifier {
	mods := held()
	for _, m := range [...]struct {
		vk, bit uintptr // a key down sets the top bit, a lock on the low one
		mod     terminal.Modifier
	}{{vkLWin, 0x8000, terminal.ModSuper}, {vkRWin, 0x8000, terminal.ModSuper},
		{vkCapital, 1, terminal.ModCapsLock}, {vkNumLock, 1, terminal.ModNumLock}} {
		if state, _, _ := procGetKeyState.Call(m.vk); state&m.bit != 0 {
			mods |= m.mod
		}
	}
	return mods
}

// keyCode names the physical key of a key message for its hold: its scan code with
// the extended bit, or the virtual key where an injected one has no scan code
func keyCode(vk, lParam uintptr) uint32 {
	if scan := uint32(lParam>>16) & 0x1ff; scan&0xff != 0 {
		return scan
	}
	return 0x200 | uint32(vk)
}

// zoomKey is the zoom step of a key going down with Ctrl: = or + in, - out and 0
// back to the font's own, the keypad's too, as a factor, 0 for the last. A key is
// one of them by its name or by r, its unshifted character: the name holds on a
// layout that shifts for a digit, the character where a key is named otherwise.
func zoomKey(vk uintptr, r rune) (by float64, ok bool) {
	switch {
	case vk == vkOEMPlus, vk == vkAdd, r == '=', r == '+':
		return zoomStep, true
	case vk == vkOEMMinus, vk == vkSub, r == '-':
		return 1 / zoomStep, true
	case vk == '0', vk == vkNumpad0, r == '0':
		return 0, true
	}
	return 0, false
}

// keyDown takes a key going down: a chord the window keeps for itself, a key
// that types no character or a Ctrl chord, posted at once, or a key whose press
// is the characters TranslateMessage queued behind it, which char posts
func (w *Window) keyDown(vk, lParam uintptr) {
	mods, repeat, code := held(), lParam>>30&1 != 0, keyCode(vk, lParam)
	w.down, w.typed = uint32(lParam>>16)&0x1ff, false
	key := vkKey(vk, lParam)
	ev := terminal.Event{Type: terminal.EventKey, Key: key, Modifiers: keyMods()}
	if key == terminal.KeyNone {
		ev.Key, ev.Rune, ev.Base = terminal.KeyRune, unicode.ToLower(vkRune(vk)), vkBase(vk, 0)
	}
	switch {
	case !w.leaves.fullscreen && (vk == vkF11 && mods == 0 || vk == vkReturn && mods == terminal.ModAlt):
		if !repeat {
			w.fullscreen(!w.full)
		}
	case !w.leaves.paste && (vk == 'V' && mods == terminal.ModCtrl|terminal.ModShift || vk == vkInsert && mods == terminal.ModShift):
		if !repeat {
			w.paste()
		}
	case key != terminal.KeyNone && !keyTypes(key):
		w.keys.Down(code, ev, repeat)
	// Ctrl makes a chord of the key's own character, which types nothing. With Alt
	// it is AltGr where the layout types a character for the three, then queued.
	case mods&terminal.ModCtrl != 0 && (mods&terminal.ModAlt == 0 || !w.queued()):
		if by, ok := zoomKey(vk, vkRune(vk)); ok && w.zooms() && mods&terminal.ModAlt == 0 {
			w.zoom(by)
		} else if ev.Key != terminal.KeyRune || ev.Rune != 0 {
			w.keys.Down(code, baseOff(ev), repeat)
		}
	case vk == vkProcessKey || w.down&0xff == 0:
		w.down = noKey // an input method's, or injected with no key: its text is of no key
	default:
		w.typed, w.pending = true, ev
	}
}

// baseOff is ev with no base-layout key where that is its own
func baseOff(ev terminal.Event) terminal.Event {
	if ev.Base == ev.Rune {
		ev.Base = 0
	}
	return ev
}

// keyTypes reports whether a key in full types a character: a keypad key that does
func keyTypes(k terminal.Key) bool {
	return k >= terminal.KeyKP0 && k <= terminal.KeyKPSeparator && k != terminal.KeyKPEnter
}

// queued reports whether TranslateMessage queued a character behind the key
// message being handled
func (w *Window) queued() bool {
	var m msg
	r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), w.hwnd, wmChar, wmDeadChar, pmNoRemove)
	return r != 0
}

// char takes a UTF-16 unit of text: the press of the key going down that queued
// it, its text, or text of no key, an input method's or an Alt code's, which is
// let go as it is pressed. alt is a character typed with Alt held. A character
// typed with AltGr is its key; one typed with Shift is the key's shifted one.
func (w *Window) char(alt bool, unit rune, lParam uintptr) {
	own := lParam>>31&1 == 0 && uint32(lParam>>16)&0x1ff == w.down
	if own && !w.typed {
		return // its key was posted as it went down
	}
	if w.high != 0 {
		unit, w.high = utf16.DecodeRune(w.high, unit), 0
	} else if utf16.IsSurrogate(unit) {
		w.high = unit // the pair's second half follows
		return
	}
	if unit < ' ' || unit == 0x7f {
		return // a control character is a key's, which was posted
	}
	if !own {
		ev := terminal.Event{Type: terminal.EventKey, Key: terminal.KeyRune, Text: string(unit)}
		if alt {
			ev.Modifiers = terminal.ModAlt
		}
		w.keys.Tap(ev)
		return
	}
	ev, altGr := w.pending, terminal.ModCtrl|terminal.ModAlt
	ev.Text = string(unit)
	switch {
	case ev.Modifiers&altGr == altGr && !alt:
		ev.Rune, ev.Modifiers = unit, ev.Modifiers&^altGr
	case ev.Modifiers&terminal.ModShift != 0:
		ev.Shifted = unit
	}
	w.keys.Down(w.down, baseOff(ev), lParam>>30&1 != 0)
}
