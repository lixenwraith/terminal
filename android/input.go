package android

import (
	"unicode"

	"github.com/lixenwraith/terminal"
)

// Android's KeyEvent meta state bits
const (
	metaShift    = 0x1
	metaAlt      = 0x2
	metaCtrl     = 0x1000
	metaMeta     = 0x10000
	metaCapsLock = 0x100000
	metaNumLock  = 0x200000
)

// androidKeys maps Android key codes of the keys that type no character to the
// keys they are in full; Back is Escape, the key that leaves what is open. The
// volume, media and system keys are the system's.
var androidKeys = map[int32]terminal.Key{
	4:   terminal.KeyEscape, // KEYCODE_BACK
	111: terminal.KeyEscape,
	66:  terminal.KeyEnter,
	160: terminal.KeyKPEnter,
	61:  terminal.KeyTab,
	67:  terminal.KeyBackspace, // KEYCODE_DEL
	112: terminal.KeyDelete,    // KEYCODE_FORWARD_DEL
	19:  terminal.KeyUp,
	20:  terminal.KeyDown,
	21:  terminal.KeyLeft,
	22:  terminal.KeyRight,
	122: terminal.KeyHome,
	123: terminal.KeyEnd,
	92:  terminal.KeyPageUp,
	93:  terminal.KeyPageDown,
	124: terminal.KeyInsert,
	131: terminal.KeyF1, 132: terminal.KeyF2, 133: terminal.KeyF3, 134: terminal.KeyF4,
	135: terminal.KeyF5, 136: terminal.KeyF6, 137: terminal.KeyF7, 138: terminal.KeyF8,
	139: terminal.KeyF9, 140: terminal.KeyF10, 141: terminal.KeyF11, 142: terminal.KeyF12,
	59: terminal.KeyLeftShift, 60: terminal.KeyRightShift, 113: terminal.KeyLeftCtrl, 114: terminal.KeyRightCtrl,
	57: terminal.KeyLeftAlt, 58: terminal.KeyRightAlt, 117: terminal.KeyLeftSuper, 118: terminal.KeyRightSuper,
	115: terminal.KeyCapsLock, 116: terminal.KeyScrollLock, 143: terminal.KeyNumLock, 121: terminal.KeyPause,
}

// androidKeypad maps the keypad's key codes to its keys: the one that types, and
// the one that moves where that differs, which a key typing nothing is
var androidKeypad = map[int32][2]terminal.Key{
	144: {terminal.KeyKP0, terminal.KeyKPInsert}, 145: {terminal.KeyKP1, terminal.KeyKPEnd},
	146: {terminal.KeyKP2, terminal.KeyKPDown}, 147: {terminal.KeyKP3, terminal.KeyKPPageDown},
	148: {terminal.KeyKP4, terminal.KeyKPLeft}, 149: {terminal.KeyKP5, terminal.KeyKPBegin},
	150: {terminal.KeyKP6, terminal.KeyKPRight}, 151: {terminal.KeyKP7, terminal.KeyKPHome},
	152: {terminal.KeyKP8, terminal.KeyKPUp}, 153: {terminal.KeyKP9, terminal.KeyKPPageUp},
	154: {terminal.KeyKPDivide}, 155: {terminal.KeyKPMultiply}, 156: {terminal.KeyKPSubtract},
	157: {terminal.KeyKPAdd}, 158: {terminal.KeyKPDecimal, terminal.KeyKPDelete}, 159: {terminal.KeyKPSeparator},
	161: {terminal.KeyKPEqual},
}

// androidBases are the characters the punctuation keys' codes name as the base
// layout (US) types them; a letter's and a digit's follow their codes
var androidBases = map[int32]rune{
	55: ',', 56: '.', 62: ' ', 68: '`', 69: '-', 70: '=', 71: '[', 72: ']', 73: '\\', 74: ';', 75: '\'', 76: '/',
}

// androidBase is the key in the base layout an Android key code names, zero for none
func androidBase(code int32) rune {
	switch {
	case code >= 29 && code <= 54: // KEYCODE_A to KEYCODE_Z
		return 'a' + code - 29
	case code >= 7 && code <= 16: // KEYCODE_0 to KEYCODE_9
		return '0' + code - 7
	}
	return androidBases[code]
}

// keyEvent is the key in full of an Android key: Android's code, the character it
// types without Ctrl or Alt and its meta state. A character's key is its lower
// case, or with Shift the base layout's in its place, a view naming no layout. ok
// is false for a key the view has not: a volume or media key, which the system
// takes.
func keyEvent(code int32, char rune, meta int32) (terminal.Event, bool) {
	ev := terminal.Event{Type: terminal.EventKey, Modifiers: modifiers(meta)}
	if key, ok := androidKeys[code]; ok {
		ev.Key = key
		return ev, true
	}
	if pad, ok := androidKeypad[code]; ok {
		switch ev.Key = pad[0]; {
		case char != 0 && meta&metaCtrl == 0:
			ev.Text = string(char)
		case char == 0 && pad[1] != terminal.KeyNone:
			ev.Key = pad[1]
		}
		return ev, true
	}
	if char == 0 {
		return ev, false
	}
	ev.Key, ev.Rune = terminal.KeyRune, unicode.ToLower(char)
	base := androidBase(code)
	if meta&metaShift != 0 {
		if ev.Shifted = char; !unicode.IsLetter(char) && base != 0 {
			ev.Rune = base
		}
	}
	if base != ev.Rune {
		ev.Base = base
	}
	if meta&metaCtrl == 0 {
		ev.Text = string(char)
	}
	return ev, true
}

func modifiers(meta int32) terminal.Modifier {
	var m terminal.Modifier
	for _, b := range [...]struct {
		bit int32
		mod terminal.Modifier
	}{{metaShift, terminal.ModShift}, {metaAlt, terminal.ModAlt}, {metaCtrl, terminal.ModCtrl},
		{metaMeta, terminal.ModSuper}, {metaCapsLock, terminal.ModCapsLock}, {metaNumLock, terminal.ModNumLock}} {
		if meta&b.bit != 0 {
			m |= b.mod
		}
	}
	return m
}

// KeyDown is a key the view received going down, or repeating while held:
// Android's key code, the character it types without Ctrl or Alt (0 for none) and
// its meta state. It reports whether the view has the key; one it has not, a
// volume or media key, is left to the system.
func (v *View) KeyDown(code, typed, meta int32, repeat bool) bool {
	ev, ok := keyEvent(code, rune(typed), meta)
	if ok {
		v.keys.Down(uint32(code), ev, repeat)
	}
	return ok
}

// KeyUp is a key the view received coming up, taken as its KeyDown was
func (v *View) KeyUp(code, typed, meta int32) bool {
	_, ok := keyEvent(code, rune(typed), meta)
	if ok {
		v.keys.Up(uint32(code))
	}
	return ok
}

// Key is a key pressed and let go at once, with no up of its own to come: Back, or
// the system keyboard's delete
func (v *View) Key(code, typed, meta int32) bool {
	ev, ok := keyEvent(code, rune(typed), meta)
	if ok {
		v.keys.Tap(ev)
	}
	return ok
}

// Text is what the system keyboard committed or a paste brought: one event carries
// it, so a long paste fits the queue whole
func (v *View) Text(s string) {
	if s != "" {
		v.Post(terminal.Event{Type: terminal.EventPaste, Text: s})
	}
}

// FocusLost ends every key held: the window's keys go elsewhere, their ups too
func (v *View) FocusLost() { v.keys.Lost() }

// Touch is a finger going down or up at the view's pixel x, y: the left button
// pressed or released on the cell under it
func (v *View) Touch(x, y int, down bool) {
	if ev, ok := v.touch(x, y, down); ok {
		v.Post(ev)
	}
}

// Drag is a pressed finger moving to the view's pixel x, y: the left button dragged
// to the cell under it, once per cell
func (v *View) Drag(x, y int) {
	if ev, ok := v.drag(x, y); ok {
		v.Post(ev)
	}
}

// OnBar reports whether the view's pixel row y is drawn on the bar, where a finger
// presses with the pointer off
func (v *View) OnBar(y int) bool {
	_, cy := v.cellAt(0, y)
	return v.onBar(cy)
}

// touch is the left button pressed or released by a finger on the cell drawn under
// pixel x, y, the nearest edge cell for one past the view's edge. With the pointer
// off the bar, the last rows, still takes a press, where a program can offer the
// pointer back; a release follows a press that was taken.
func (v *View) touch(x, y int, down bool) (terminal.Event, bool) {
	cx, cy := v.cellAt(x, y)
	if !v.pointer.Load() && (down && !v.onBar(cy) || !down && !v.finger.down) {
		return terminal.Event{}, false
	}
	v.finger.down, v.finger.x, v.finger.y = down, cx, cy
	action := terminal.MouseActionRelease
	if down {
		action = terminal.MouseActionPress
	}
	return terminal.Event{Type: terminal.EventMouse, MouseBtn: terminal.MouseBtnLeft, MouseAction: action,
		MouseX: cx, MouseY: cy, Touch: true}, true
}

// drag is a pressed finger moving: the left button dragged to the cell drawn under
// pixel x, y, reported once per cell as a terminal reports motion
func (v *View) drag(x, y int) (terminal.Event, bool) {
	if !v.pointer.Load() || !v.finger.down {
		return terminal.Event{}, false
	}
	cx, cy := v.cellAt(x, y)
	if cx == v.finger.x && cy == v.finger.y {
		return terminal.Event{}, false
	}
	v.finger.x, v.finger.y = cx, cy
	return terminal.Event{Type: terminal.EventMouse, MouseBtn: terminal.MouseBtnLeft,
		MouseAction: terminal.MouseActionDrag, MouseX: cx, MouseY: cy, Touch: true}, true
}

// onBar reports whether row cy is the bar's, one of the grid's last rows
func (v *View) onBar(cy int) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return cy >= v.rows-v.barRows
}

// cellAt is the cell drawn under pixel x, y, the grid stretched over the view; the
// nearest edge cell for one past its edge
func (v *View) cellAt(x, y int) (int, int) {
	v.mu.Lock()
	cols, rows, w, h := v.cols, v.rows, v.w, v.h
	v.mu.Unlock()
	return min(max(x*cols/w, 0), cols-1), min(max(y*rows/h, 0), rows-1)
}
