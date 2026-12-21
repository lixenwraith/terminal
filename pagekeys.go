package terminal

import (
	"hash/fnv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Modifier bits as a page reports them on a key or a pointer event, the locks
// on a key's
const (
	pageShift = 1 << 0
	pageAlt   = 1 << 1
	pageCtrl  = 1 << 2
	pageMeta  = 1 << 3
	pageCaps  = 1 << 4
	pageNum   = 1 << 5
)

// pageKeys maps KeyboardEvent.key values of the keys that type no character to
// the keys they are in full, a modifier the left one of its pair
var pageKeys = map[string]Key{
	"Escape": KeyEscape, "Enter": KeyEnter, "Tab": KeyTab,
	"Backspace": KeyBackspace, "Delete": KeyDelete,
	"ArrowUp": KeyUp, "ArrowDown": KeyDown,
	"ArrowLeft": KeyLeft, "ArrowRight": KeyRight,
	"Home": KeyHome, "End": KeyEnd,
	"PageUp": KeyPageUp, "PageDown": KeyPageDown, "Insert": KeyInsert,
	"F1": KeyF1, "F2": KeyF2, "F3": KeyF3, "F4": KeyF4,
	"F5": KeyF5, "F6": KeyF6, "F7": KeyF7, "F8": KeyF8,
	"F9": KeyF9, "F10": KeyF10, "F11": KeyF11, "F12": KeyF12,
	"F13": KeyF13, "F14": KeyF14, "F15": KeyF15, "F16": KeyF16, "F17": KeyF17, "F18": KeyF18,
	"F19": KeyF19, "F20": KeyF20, "F21": KeyF21, "F22": KeyF22, "F23": KeyF23, "F24": KeyF24,
	"CapsLock": KeyCapsLock, "ScrollLock": KeyScrollLock, "NumLock": KeyNumLock,
	"PrintScreen": KeyPrintScreen, "Pause": KeyPause, "ContextMenu": KeyMenu, "Clear": KeyKPBegin,
	"Shift": KeyLeftShift, "Control": KeyLeftCtrl, "Alt": KeyLeftAlt, "Meta": KeyLeftSuper, "OS": KeyLeftSuper,
	"Hyper": KeyLeftHyper, "AltGraph": KeyISOLevel3Shift,
	"MediaPlay": KeyMediaPlay, "MediaPause": KeyMediaPause, "MediaPlayPause": KeyMediaPlayPause,
	"MediaStop": KeyMediaStop, "MediaFastForward": KeyMediaFastForward, "MediaRewind": KeyMediaRewind,
	"MediaTrackNext": KeyMediaTrackNext, "MediaTrackPrevious": KeyMediaTrackPrevious,
	"MediaRecord": KeyMediaRecord, "AudioVolumeDown": KeyVolumeDown, "AudioVolumeUp": KeyVolumeUp,
	"AudioVolumeMute": KeyVolumeMute,
}

// pageRight are the right keys of the modifiers' pairs, by KeyboardEvent.code
var pageRight = map[string]Key{
	"ShiftRight": KeyRightShift, "ControlRight": KeyRightCtrl, "AltRight": KeyRightAlt,
	"MetaRight": KeyRightSuper, "OSRight": KeyRightSuper,
}

// pageKeypad are the keypad's keys by KeyboardEvent.code: the key that types,
// and the one it is where it types nothing, with Num Lock off
var pageKeypad = map[string][2]Key{
	"Numpad0": {KeyKP0, KeyKPInsert}, "Numpad1": {KeyKP1, KeyKPEnd}, "Numpad2": {KeyKP2, KeyKPDown},
	"Numpad3": {KeyKP3, KeyKPPageDown}, "Numpad4": {KeyKP4, KeyKPLeft}, "Numpad5": {KeyKP5, KeyKPBegin},
	"Numpad6": {KeyKP6, KeyKPRight}, "Numpad7": {KeyKP7, KeyKPHome}, "Numpad8": {KeyKP8, KeyKPUp},
	"Numpad9": {KeyKP9, KeyKPPageUp}, "NumpadDecimal": {KeyKPDecimal, KeyKPDelete},
	"NumpadDivide": {KeyKPDivide}, "NumpadMultiply": {KeyKPMultiply}, "NumpadSubtract": {KeyKPSubtract},
	"NumpadAdd": {KeyKPAdd}, "NumpadEnter": {1: KeyKPEnter}, "NumpadEqual": {KeyKPEqual},
	"NumpadComma": {KeyKPSeparator},
}

// pageBases are the characters of the keys a KeyboardEvent.code names by their
// place, as the base layout (US) types them, the letters and digits aside
var pageBases = map[string]rune{
	"Minus": '-', "Equal": '=', "BracketLeft": '[', "BracketRight": ']', "Backslash": '\\',
	"Semicolon": ';', "Quote": '\'', "Backquote": '`', "Comma": ',', "Period": '.', "Slash": '/', "Space": ' ',
}

// pageBase is the key in the base layout a KeyboardEvent.code names, zero for none
func pageBase(code string) rune {
	switch {
	case len(code) == 4 && strings.HasPrefix(code, "Key") && code[3] >= 'A' && code[3] <= 'Z':
		return rune(code[3]) + 'a' - 'A'
	case len(code) == 6 && strings.HasPrefix(code, "Digit") && code[5] >= '0' && code[5] <= '9':
		return rune(code[5])
	}
	return pageBases[code]
}

// pageKey is the key in full of a key press on a page: key as the browser
// resolved it, code the physical key, mods the modifier and lock bits. A
// character's key is its lower case, or with Shift the key the base layout has
// in its place, a page naming no layout. ok is false for a key it can't name:
// a dead key, or the "Unidentified" a soft keyboard sends ahead of its text.
func pageKey(key, code string, mods uint8) (Event, bool) {
	ev := Event{Type: EventKey, Modifiers: pageKeyMods(mods)}
	r, size := utf8.DecodeRuneInString(key)
	char := size > 0 && size == len(key) && r != utf8.RuneError && printable(r)
	if pad, ok := pageKeypad[code]; ok {
		if ev.Key = pad[1]; char && pad[0] != KeyNone {
			ev.Key = pad[0]
			if mods&pageCtrl == 0 {
				ev.Text = key
			}
		}
		return ev, ev.Key != KeyNone
	}
	if k, ok := pageKeys[key]; ok {
		if ev.Key = k; k >= KeyLeftShift && pageRight[code] != KeyNone {
			ev.Key = pageRight[code]
		}
		return ev, true
	}
	if !char {
		return ev, false
	}
	ev.Key, ev.Rune = KeyRune, unicode.ToLower(r)
	base := pageBase(code)
	if mods&pageShift != 0 {
		if ev.Shifted = r; !unicode.IsLetter(r) && base != 0 {
			ev.Rune = base
		}
	}
	if base != ev.Rune {
		ev.Base = base
	}
	if mods&pageCtrl == 0 {
		ev.Text = key
	}
	return ev, true
}

// pageKeyCode names the physical key a KeyboardEvent.code names, which pairs a keyup
// with its keydown however the layout or the modifiers changed the key between them
func pageKeyCode(code string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(code))
	return h.Sum32()
}

// pageMouse is the event for a page's pointer at cell x, y: button and action in the
// package's own numbering, which the page uses, a move being the one action without
// a button, and touch for a finger's; ok is false outside it
func pageMouse(x, y, button, action int, mods uint8, touch bool) (Event, bool) {
	if button < int(MouseBtnNone) || button > int(MouseBtnForward) ||
		action < int(MouseActionPress) || action > int(MouseActionDrag) ||
		(button == int(MouseBtnNone)) != (action == int(MouseActionMove)) {
		return Event{}, false
	}
	return Event{Type: EventMouse, MouseX: max(x, 0), MouseY: max(y, 0),
		MouseBtn: MouseButton(button), MouseAction: MouseAction(action),
		Modifiers: pageMods(mods), Touch: touch}, true
}

// pageKeyMods are a key's modifier and lock bits as the protocol names them
func pageKeyMods(mods uint8) Modifier {
	m := pageMods(mods)
	for _, b := range [...]struct {
		bit uint8
		mod Modifier
	}{{pageMeta, ModSuper}, {pageCaps, ModCapsLock}, {pageNum, ModNumLock}} {
		if mods&b.bit != 0 {
			m |= b.mod
		}
	}
	return m
}

func pageMods(mods uint8) Modifier {
	var m Modifier
	if mods&pageShift != 0 {
		m |= ModShift
	}
	if mods&pageAlt != 0 {
		m |= ModAlt
	}
	if mods&pageCtrl != 0 {
		m |= ModCtrl
	}
	return m
}
