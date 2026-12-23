package terminal

import (
	"strings"
	"testing"
)

func TestControlKey(t *testing.T) {
	cases := map[rune]Key{
		'a': KeyCtrlA, 'G': KeyCtrlG, 'z': KeyCtrlZ,
		'h': KeyBackspace, 'i': KeyTab, 'j': KeyEnter, 'm': KeyEnter,
		' ': KeyCtrlSpace, '@': KeyCtrlSpace, '2': KeyCtrlSpace,
		'[': KeyEscape, '3': KeyEscape,
		'\\': KeyCtrlBackslash, '4': KeyCtrlBackslash,
		']': KeyCtrlBracketRight, '5': KeyCtrlBracketRight,
		'^': KeyCtrlCaret, '6': KeyCtrlCaret,
		'_': KeyCtrlUnderscore, '-': KeyCtrlUnderscore, '/': KeyCtrlUnderscore, '7': KeyCtrlUnderscore,
	}
	for r, want := range cases {
		if got, ok := ControlKey(r); !ok || got != want {
			t.Errorf("ControlKey(%q) = %v, %v; want %v, true", r, got, ok, want)
		}
	}
	for _, r := range []rune{'1', '8', '.', '~', 'é', 0} {
		if _, ok := ControlKey(r); ok {
			t.Errorf("ControlKey(%q) ok, want none", r)
		}
	}
}

// TestAKeysFoldsAreWhatATerminalMakesOfIt: a control key unfolds to the character that
// with Ctrl is it, or is the Backspace, Tab, Enter or Escape its byte is read as; a
// keypad key sends what its twin does, Begin alone having none; and the lone keys are
// those named for a modifier or a lock
func TestAKeysFoldsAreWhatATerminalMakesOfIt(t *testing.T) {
	sent := func(ev Event) string { return string(AppendKey(nil, ev, KeyModes{})) }
	for k := KeyNone; k <= KeyISOLevel5Shift; k++ {
		ev, name := Event{Type: EventKey, Key: k}, KeyName(k)
		full := UnfoldKey(ev)
		if k >= KeyCtrlA && k <= KeyCtrlUnderscore {
			if back, ok := ControlKey(full.Rune); !ok || back != k && (back < KeyEscape || back > KeyBackspace) ||
				full.Key != KeyRune || full.Modifiers != ModCtrl {
				t.Errorf("%s in full is %+v, which with Ctrl is %q", name, full, KeyName(back))
			}
		}
		twin, char := KeypadTwin(k)
		if has := strings.HasPrefix(name, "kp_") && k != KeyKPBegin; (twin != KeyNone) != has ||
			has && sent(ev) != sent(Event{Type: EventKey, Key: twin, Rune: char}) {
			t.Errorf("%s sends %q, its twin %q %q", name, sent(ev), KeyName(twin), char)
		}
		lone := strings.HasSuffix(name, "_lock")
		for _, of := range []string{"left_", "right_", "iso_"} {
			lone = lone || strings.HasPrefix(name, of)
		}
		if LoneKey(k) != lone {
			t.Errorf("%s is a modifier or a lock: %v", name, LoneKey(k))
		}
	}
}
