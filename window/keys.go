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
	stateControl = 1 << 2
	stateMod1    = 1 << 3 // Alt on every common layout
	stateButton1 = 1 << 8
	stateButton2 = 1 << 9
	stateButton3 = 1 << 10
)

// keysymKeys maps the X keysyms of non-printing keys to the key a terminal reports
// for them, keypad variants included
var keysymKeys = map[uint64]terminal.Key{
	0xff1b: terminal.KeyEscape, 0xff0d: terminal.KeyEnter, 0xff8d: terminal.KeyEnter,
	0xff09: terminal.KeyTab, 0xfe20: terminal.KeyBacktab, 0xff08: terminal.KeyBackspace,
	0xffff: terminal.KeyDelete, 0xff9f: terminal.KeyDelete,
	0xff52: terminal.KeyUp, 0xff97: terminal.KeyUp, 0xff54: terminal.KeyDown, 0xff99: terminal.KeyDown,
	0xff51: terminal.KeyLeft, 0xff96: terminal.KeyLeft, 0xff53: terminal.KeyRight, 0xff98: terminal.KeyRight,
	0xff50: terminal.KeyHome, 0xff95: terminal.KeyHome, 0xff57: terminal.KeyEnd, 0xff9c: terminal.KeyEnd,
	0xff55: terminal.KeyPageUp, 0xff9a: terminal.KeyPageUp, 0xff56: terminal.KeyPageDown, 0xff9b: terminal.KeyPageDown,
	0xff63: terminal.KeyInsert, 0xff9e: terminal.KeyInsert,
	0xffbe: terminal.KeyF1, 0xffbf: terminal.KeyF2, 0xffc0: terminal.KeyF3, 0xffc1: terminal.KeyF4,
	0xffc2: terminal.KeyF5, 0xffc3: terminal.KeyF6, 0xffc4: terminal.KeyF7, 0xffc5: terminal.KeyF8,
	0xffc6: terminal.KeyF9, 0xffc7: terminal.KeyF10, 0xffc8: terminal.KeyF11, 0xffc9: terminal.KeyF12,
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
