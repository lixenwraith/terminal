package terminal

import "testing"

// TestAPagesKeyIsTheKeyInFull: a KeyboardEvent's key, code and modifiers make
// the key in full: a character's key is its lower case, or with Shift the base
// layout's in its place, the base layout's beneath it by its code; the keypad's
// key by its code and what it types; the right of a modifier pair by its code;
// and a key the page can't name is refused
func TestAPagesKeyIsTheKeyInFull(t *testing.T) {
	const shift, ctrl, meta, caps, num = pageShift, pageCtrl, pageMeta, pageCaps, pageNum
	full := func(k Key, r, shifted, base rune, text string, m Modifier) Event {
		return Event{Type: EventKey, Key: k, Rune: r, Shifted: shifted, Base: base, Text: text, Modifiers: m}
	}
	for _, c := range []struct {
		key, code string
		mods      uint8
		want      Event
	}{
		{"a", "KeyA", 0, full(KeyRune, 'a', 0, 0, "a", 0)},
		{"A", "KeyA", shift, full(KeyRune, 'a', 'A', 0, "A", ModShift)},
		{"A", "KeyA", caps, full(KeyRune, 'a', 0, 0, "A", ModCapsLock)},
		{"!", "Digit1", shift, full(KeyRune, '1', '!', 0, "!", ModShift)},
		{"c", "KeyC", ctrl, full(KeyRune, 'c', 0, 0, "", ModCtrl)},
		{"с", "KeyC", 0, full(KeyRune, 'с', 0, 'c', "с", 0)},
		{"λ", "", 0, full(KeyRune, 'λ', 0, 0, "λ", 0)},
		{"1", "Numpad1", num, full(KeyKP1, 0, 0, 0, "1", ModNumLock)},
		{"End", "Numpad1", 0, full(KeyKPEnd, 0, 0, 0, "", 0)},
		{"Enter", "NumpadEnter", 0, full(KeyKPEnter, 0, 0, 0, "", 0)},
		{"Shift", "ShiftRight", shift, full(KeyRightShift, 0, 0, 0, "", ModShift)},
		{"Meta", "MetaLeft", meta, full(KeyLeftSuper, 0, 0, 0, "", ModSuper)},
		{"Tab", "Tab", shift, full(KeyTab, 0, 0, 0, "", ModShift)},
		{"F13", "F13", 0, full(KeyF13, 0, 0, 0, "", 0)},
		{"Escape", "", 0, full(KeyEscape, 0, 0, 0, "", 0)},
	} {
		if got, ok := pageKey(c.key, c.code, c.mods); !ok || got != c.want {
			t.Errorf("%q at %q with %06b: %+v %v, want %+v", c.key, c.code, c.mods, got, ok, c.want)
		}
	}
	for _, c := range [][2]string{{"Dead", "Quote"}, {"Unidentified", ""}, {"Process", "KeyA"}, {"", ""}} {
		if ev, ok := pageKey(c[0], c[1], 0); ok {
			t.Errorf("%q at %q was taken as %+v", c[0], c[1], ev)
		}
	}
}

// TestAPagesPointerIsReportedInTheTerminalsNumbering: button and action as the page
// numbers them are the terminal's, with the modifiers and whether a finger made them,
// and a move is the one action without a button; a number outside either is refused.
func TestAPagesPointerIsReportedInTheTerminalsNumbering(t *testing.T) {
	want := Event{Type: EventMouse, MouseX: 3, MouseY: 7,
		MouseBtn: MouseBtnRight, MouseAction: MouseActionPress, Modifiers: ModCtrl}
	if got, ok := pageMouse(3, 7, 3, 1, pageCtrl, false); !ok || got != want {
		t.Errorf("right press: %+v %v, want %+v", got, ok, want)
	}
	want = Event{Type: EventMouse, MouseX: 0, MouseY: 0,
		MouseBtn: MouseBtnWheelDown, MouseAction: MouseActionPress}
	if got, ok := pageMouse(-1, -2, 5, 1, 0, false); !ok || got != want {
		t.Errorf("wheel: %+v %v, want %+v", got, ok, want)
	}
	want = Event{Type: EventMouse, MouseX: 2, MouseY: 5,
		MouseBtn: MouseBtnLeft, MouseAction: MouseActionDrag, Touch: true}
	if got, ok := pageMouse(2, 5, 1, 4, 0, true); !ok || got != want {
		t.Errorf("finger: %+v %v, want %+v", got, ok, want)
	}
	want = Event{Type: EventMouse, MouseX: 4, MouseY: 1, MouseAction: MouseActionMove}
	if got, ok := pageMouse(4, 1, 0, 3, 0, false); !ok || got != want {
		t.Errorf("move: %+v %v, want %+v", got, ok, want)
	}
	for _, c := range [][2]int{{0, 1}, {0, 4}, {1, 3}, {8, 1}, {1, 0}, {1, 5}} {
		if ev, ok := pageMouse(0, 0, c[0], c[1], 0, false); ok {
			t.Errorf("button %d action %d was taken as %+v", c[0], c[1], ev)
		}
	}
}
