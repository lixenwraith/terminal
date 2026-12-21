//go:build linux || freebsd

package window

import "github.com/lixenwraith/terminal"

// modifierMask is the state bit a modifier key's keysym sets, 0 for another key
func modifierMask(keysym uint64) uint32 {
	switch keysym {
	case 0xffe1, 0xffe2: // Shift_L, Shift_R
		return stateShift
	case 0xffe3, 0xffe4: // Control_L, Control_R
		return stateControl
	case 0xffe7, 0xffe8, 0xffe9, 0xffea: // Meta_L, Meta_R, Alt_L, Alt_R
		return stateMod1
	}
	return 0
}

// heldButton is the first button a state holds
func heldButton(state uint32) terminal.MouseButton {
	switch {
	case state&stateButton1 != 0:
		return terminal.MouseBtnLeft
	case state&stateButton2 != 0:
		return terminal.MouseBtnMiddle
	case state&stateButton3 != 0:
		return terminal.MouseBtnRight
	}
	return terminal.MouseBtnNone
}

// X modifier state bits
const (
	stateShift   = 1 << 0
	stateLock    = 1 << 1 // Caps Lock
	stateControl = 1 << 2
	stateMod1    = 1 << 3 // Alt on every common layout
	stateMod2    = 1 << 4 // Num Lock on every common layout
	stateMod4    = 1 << 6 // Super on every common layout
	stateButton1 = 1 << 8
	stateButton2 = 1 << 9
	stateButton3 = 1 << 10
)

// keysymKeys maps the X keysyms of the keys that type no character, and of the
// keypad's, to the keys they are in full
var keysymKeys = map[uint64]terminal.Key{
	0xff1b: terminal.KeyEscape, 0xff0d: terminal.KeyEnter, 0xff09: terminal.KeyTab, 0xfe20: terminal.KeyTab,
	0xff08: terminal.KeyBackspace, 0xffff: terminal.KeyDelete, 0xff52: terminal.KeyUp, 0xff54: terminal.KeyDown,
	0xff51: terminal.KeyLeft, 0xff53: terminal.KeyRight, 0xff50: terminal.KeyHome, 0xff57: terminal.KeyEnd,
	0xff55: terminal.KeyPageUp, 0xff56: terminal.KeyPageDown, 0xff63: terminal.KeyInsert,
	0xffbe: terminal.KeyF1, 0xffbf: terminal.KeyF2, 0xffc0: terminal.KeyF3, 0xffc1: terminal.KeyF4,
	0xffc2: terminal.KeyF5, 0xffc3: terminal.KeyF6, 0xffc4: terminal.KeyF7, 0xffc5: terminal.KeyF8,
	0xffc6: terminal.KeyF9, 0xffc7: terminal.KeyF10, 0xffc8: terminal.KeyF11, 0xffc9: terminal.KeyF12,
	0xffe5: terminal.KeyCapsLock, 0xff14: terminal.KeyScrollLock, 0xff7f: terminal.KeyNumLock,
	0xff61: terminal.KeyPrintScreen, 0xff13: terminal.KeyPause, 0xff67: terminal.KeyMenu,
	0xffb0: terminal.KeyKP0, 0xffb1: terminal.KeyKP1, 0xffb2: terminal.KeyKP2, 0xffb3: terminal.KeyKP3,
	0xffb4: terminal.KeyKP4, 0xffb5: terminal.KeyKP5, 0xffb6: terminal.KeyKP6, 0xffb7: terminal.KeyKP7,
	0xffb8: terminal.KeyKP8, 0xffb9: terminal.KeyKP9, 0xffae: terminal.KeyKPDecimal, 0xffaf: terminal.KeyKPDivide,
	0xffaa: terminal.KeyKPMultiply, 0xffad: terminal.KeyKPSubtract, 0xffab: terminal.KeyKPAdd,
	0xff8d: terminal.KeyKPEnter, 0xffbd: terminal.KeyKPEqual, 0xffac: terminal.KeyKPSeparator,
	0xff96: terminal.KeyKPLeft, 0xff98: terminal.KeyKPRight, 0xff97: terminal.KeyKPUp, 0xff99: terminal.KeyKPDown,
	0xff9a: terminal.KeyKPPageUp, 0xff9b: terminal.KeyKPPageDown, 0xff95: terminal.KeyKPHome,
	0xff9c: terminal.KeyKPEnd, 0xff9e: terminal.KeyKPInsert, 0xff9f: terminal.KeyKPDelete, 0xff9d: terminal.KeyKPBegin,
	0xffe1: terminal.KeyLeftShift, 0xffe2: terminal.KeyRightShift, 0xffe3: terminal.KeyLeftCtrl,
	0xffe4: terminal.KeyRightCtrl, 0xffe9: terminal.KeyLeftAlt, 0xffea: terminal.KeyRightAlt,
	0xffeb: terminal.KeyLeftSuper, 0xffec: terminal.KeyRightSuper, 0xffed: terminal.KeyLeftHyper,
	0xffee: terminal.KeyRightHyper, 0xffe7: terminal.KeyLeftMeta, 0xffe8: terminal.KeyRightMeta,
	0xfe03: terminal.KeyISOLevel3Shift, 0xfe11: terminal.KeyISOLevel5Shift,
	0x1008ff14: terminal.KeyMediaPlay, 0x1008ff31: terminal.KeyMediaPause, 0x1008ff15: terminal.KeyMediaStop,
	0x1008ff97: terminal.KeyMediaFastForward, 0x1008ff3e: terminal.KeyMediaRewind,
	0x1008ff17: terminal.KeyMediaTrackNext, 0x1008ff16: terminal.KeyMediaTrackPrevious,
	0x1008ff1c: terminal.KeyMediaRecord, 0x1008ff11: terminal.KeyVolumeDown, 0x1008ff13: terminal.KeyVolumeUp,
	0x1008ff12: terminal.KeyVolumeMute,
}

func init() {
	for k := terminal.KeyF13; k <= terminal.KeyF35; k++ { // F13 to F35 follow F12 in X's keysyms
		keysymKeys[0xffca+uint64(k-terminal.KeyF13)] = k
	}
}

// keyIn is the key in full of a key press: keysym is what the server makes of
// the key with the event's state, unshifted with Shift and Lock cleared,
// shifted with Shift alone added, and base with no modifier in the first group,
// the key in the base layout. A key that types no character and names no key,
// a dead key among them, is none.
func keyIn(keysym, unshifted, shifted, base uint64, state uint32) terminal.Event {
	ev := terminal.Event{Type: terminal.EventKey, Modifiers: keyModifiers(state | ownMask(keysym))}
	if keysym == 0xfe20 { // ISO_Left_Tab is Tab with Shift
		ev.Modifiers |= terminal.ModShift
	}
	r := keysymRune(keysym)
	if k := keysymKeys[keysym]; k != terminal.KeyNone {
		ev.Key = k
	} else if r != 0 {
		ev.Key, ev.Rune = terminal.KeyRune, keysymRune(unshifted)
		if ev.Rune == 0 {
			ev.Rune = r
		}
		if state&stateShift != 0 {
			ev.Shifted = keysymRune(shifted)
		}
		if b := keysymRune(base); b != ev.Rune {
			ev.Base = b
		}
	}
	if r != 0 && state&stateControl == 0 {
		ev.Text = string(r)
	}
	return ev
}

// ownMask is the state bit a modifier key's press adds, which X's state, that
// of the moment before, does not hold yet
func ownMask(keysym uint64) uint32 {
	switch keysym {
	case 0xffeb, 0xffec: // Super_L, Super_R
		return stateMod4
	}
	return modifierMask(keysym)
}

// keyModifiers are the modifiers and locks of a state, as the protocol names them
func keyModifiers(state uint32) terminal.Modifier {
	m := modifiers(state)
	for _, b := range [...]struct {
		bit uint32
		mod terminal.Modifier
	}{{stateMod4, terminal.ModSuper}, {stateLock, terminal.ModCapsLock}, {stateMod2, terminal.ModNumLock}} {
		if state&b.bit != 0 {
			m |= b.mod
		}
	}
	return m
}

// zoomKey is the zoom step of a key press: Ctrl with = or + in, with - out and with
// 0 back to the font's own, the keypad's too, as a factor, 0 for the last. A
// terminal emulator and a browser keep these chords for their own zoom, and no
// terminal reports them, so no game key is taken.
func zoomKey(keysym uint64, state uint32) (by float64, ok bool) {
	if state&stateControl == 0 || state&stateMod1 != 0 {
		return 0, false
	}
	switch keysym {
	case '=', '+', 0xffab:
		return zoomStep, true
	case '-', 0xffad:
		return 1 / zoomStep, true
	case '0', 0xffb0:
		return 0, true
	}
	return 0, false
}

// pasteKey reports a press of Ctrl-Shift-V or Shift-Insert, which pastes the
// clipboard's text, as in the Windows window
func pasteKey(keysym uint64, state uint32) bool {
	switch mods := modifiers(state); keysym {
	case 'V', 'v':
		return mods == terminal.ModCtrl|terminal.ModShift
	case 0xff63: // Insert
		return mods == terminal.ModShift
	}
	return false
}

// zoomWheel is the zoom step of a wheel step with Ctrl held, as on a page, whose
// pointer mode it takes no part in
func zoomWheel(button int32, state uint32) (by float64, ok bool) {
	switch {
	case state&stateControl == 0:
	case button == 4:
		return zoomStep, true
	case button == 5:
		return 1 / zoomStep, true
	}
	return 0, false
}

// keysymRune is the character of a printing keysym: Latin-1 keysyms are their
// code points, the keypad's characters ASCII's offset by 0xff80 and the Unicode
// block offset by 0x01000000
func keysymRune(keysym uint64) rune {
	switch {
	case keysym >= 0x20 && keysym <= 0x7e, keysym >= 0xa0 && keysym <= 0xff:
		return rune(keysym)
	case keysym >= 0xffaa && keysym <= 0xffb9, keysym == 0xffbd, keysym == 0xff80: // KP_Multiply to KP_9, KP_Equal, KP_Space
		return rune(keysym - 0xff80)
	case keysym >= 0x01000100 && keysym <= 0x0110ffff:
		return rune(keysym - 0x01000000)
	}
	return 0
}

func modifiers(state uint32) terminal.Modifier {
	var m terminal.Modifier
	if state&stateShift != 0 {
		m |= terminal.ModShift
	}
	if state&stateMod1 != 0 {
		m |= terminal.ModAlt
	}
	if state&stateControl != 0 {
		m |= terminal.ModCtrl
	}
	return m
}
