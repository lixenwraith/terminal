package terminal

import (
	"slices"
	"strings"
	"testing"
)

// A key sent reads back as itself: every key input parsing reads from a legacy
// terminal, with the modifiers that terminal can send it with, and under the
// key protocol's flags its press, repeat and release; and every key in full
// under all the flags, its shifted and base-layout keys, text and modifiers
// with it. In a legacy terminal's bytes Ctrl with a character sends its
// control byte, else its base-layout key's, else the character. Alt with '['
// or 'O' is left out of the legacy bytes, where it starts a sequence.
func FuzzAKeySentReadsBackAsItself(f *testing.F) {
	for k := KeyRune; k <= KeyISOLevel5Shift; k++ {
		for mods := range uint8(8) {
			f.Add(uint16(k), 'a', mods, rune(0), rune(0), "")
		}
	}
	for _, r := range "A ~é€𝄞İ[O1" {
		f.Add(uint16(KeyRune), r, uint8(ModAlt), rune(0), rune(0), "")
	}
	f.Add(uint16(KeyRune), 'с', uint8(ModCtrl|ModShift), 'С', 'c', "")
	f.Add(uint16(KeyRune), '1', uint8(ModShift|ModCapsLock), '!', rune(0), "!")
	f.Add(uint16(KeyKP1), rune(0), uint8(ModNumLock|ModSuper), rune(0), rune(0), "1")
	f.Fuzz(func(t *testing.T, k uint16, r rune, mods uint8, shifted, base rune, text string) {
		sentLegacy(t, Key(k%uint16(KeyCtrlUnderscore+1)), r, Modifier(mods&7))
		sentInFull(t, Key(k%uint16(KeyISOLevel5Shift+1)), r, Modifier(mods), shifted, base, text)
	})
}

// sentLegacy checks a key as a legacy terminal sends it, as the fuzz has it
func sentLegacy(t *testing.T, k Key, r rune, mods Modifier) {
	ev := Event{Type: EventKey, Key: k, Modifiers: mods}
	switch {
	case k == KeyNone, k == KeyCtrlH, k == KeyCtrlI, k == KeyCtrlJ, k == KeyCtrlM, k == KeyCtrlBracketLeft:
		return // no key, or one read as Backspace, Tab, Enter or Escape
	case k == KeyRune:
		if !printable(r) || r >= 0xe000 && r <= 0xf8ff {
			return
		}
		ev.Rune, ev.Modifiers = r, ev.Modifiers&ModAlt
	case k == KeyBacktab:
		ev.Modifiers = ModShift | ev.Modifiers&ModAlt
	case k < KeyDelete || k > KeyF12:
		ev.Modifiers &= ModAlt
	}
	if ev.Key != KeyRune || ev.Modifiers == 0 || r != '[' && r != 'O' {
		if got := readBack(t, AppendKey(nil, ev, KeyModes{})); got != ev {
			t.Fatalf("%+v reads as %+v", ev, got)
		}
	}
	m := KeyModes{Protocol: protoFlags}
	want := []Event{ev, ev, ev}
	want[1].Action, want[2].Action = KeyRepeat, KeyRelease
	var sent []byte
	for _, e := range want {
		sent = AppendKey(sent, e, m)
	}
	if got := decoded(KeyReportReleases, string(sent)); !slices.Equal(got, want) {
		t.Fatalf("%+v sent by the protocol as %q reads as %+v", ev, sent, got)
	}
}

// sentInFull checks a key in full, as the fuzz has it: a key a source reports,
// with its fields as a source fills them
func sentInFull(t *testing.T, k Key, r rune, mods Modifier, shifted, base rune, text string) {
	if k == KeyNone || k == KeyBacktab || k >= KeyCtrlA && k <= KeyCtrlUnderscore {
		return // keys as a legacy terminal sends them
	}
	ev := Event{Type: EventKey, Key: k, Modifiers: mods, Report: KeyReportFull}
	if k == KeyRune {
		if !printable(r) || r >= 0xe000 && r <= 0xf8ff {
			return
		}
		ev.Rune = r
		if mods&ModShift != 0 && printable(shifted) {
			ev.Shifted = shifted
		}
		if printable(base) && base != r {
			ev.Base = base
		}
	}
	if k == KeyRune || keyInfo[k].char != 0 {
		var typed []rune
		for _, c := range text {
			if printable(c) && len(typed) < 8 {
				typed = append(typed, c)
			}
		}
		ev.Text = string(typed)
	}
	want := []Event{ev, ev, ev}
	want[1].Action, want[2].Action = KeyRepeat, KeyRelease
	var sent []byte
	for _, e := range want {
		sent = AppendKey(sent, e, KeyModes{Protocol: protoFlags})
	}
	if got := decoded(KeyReportReleases|KeyReportFull, string(sent)); !slices.Equal(got, want) {
		t.Fatalf("%+v sent by the protocol as %q reads as %+v", ev, sent, got)
	}

	if k != KeyRune || mods&ModCtrl == 0 {
		return
	}
	ch := ev.Rune
	if ev.Shifted != 0 {
		ch = ev.Shifted
	}
	legacy := Event{Type: EventKey, Key: KeyRune, Rune: ch, Modifiers: mods & ModAlt}
	if c, ok := ControlKey(ch); ok {
		legacy.Key, legacy.Rune = c, 0
	} else if c, ok := ControlKey(ev.Base); ok && ev.Base != 0 {
		legacy.Key, legacy.Rune = c, 0
	} else if mods&ModAlt != 0 && (ch == '[' || ch == 'O') {
		return
	}
	if got := readBack(t, AppendKey(nil, ev, KeyModes{})); got != legacy {
		t.Fatalf("%+v in a legacy terminal's bytes reads as %+v, want %+v", ev, got, legacy)
	}
}

// readBack is the one key a legacy terminal's bytes read as, an ESC or two
// alone read once input pauses
func readBack(t *testing.T, sent []byte) Event {
	t.Helper()
	if ev, lone := loneEscape[string(sent)]; lone {
		return ev
	}
	read, held := parsed(string(sent))
	if len(read) != 1 || held != 0 {
		t.Fatalf("%q reads as %+v, holding %d", sent, read, held)
	}
	return read[0]
}

// A key goes as the modes ask where reading it back cannot tell: a cursor key
// and the keypad in application mode, what a legacy terminal drops, and under
// the protocol only what each flag asks for
func TestAKeyGoesAsItsModesAsk(t *testing.T) {
	up, a := Event{Type: EventKey, Key: KeyUp}, key('a')
	inFull := func(k Key, m Modifier) Event {
		return Event{Type: EventKey, Key: k, Modifiers: m, Report: KeyReportFull}
	}
	typing := func(r rune, m Modifier, text string) Event {
		ev := inFull(KeyRune, m)
		ev.Rune, ev.Text = r, text
		return ev
	}
	cyrillic, bang, superA, capsA := typing('с', ModCtrl, ""), typing('1', ModShift, "!"), typing('a', ModSuper, "a"),
		typing('a', ModCapsLock, "A")
	cyrillic.Base, bang.Shifted = 'c', '!'
	kp1 := inFull(KeyKP1, 0)
	kp1.Text = "1"
	with := func(ev Event, mods Modifier, action KeyAction) Event {
		ev.Modifiers, ev.Action = mods, action
		return ev
	}
	for _, c := range []struct {
		name string
		ev   Event
		m    KeyModes
		want string
	}{
		{"an arrow", up, KeyModes{}, "\x1b[A"},
		{"an arrow in application mode", up, KeyModes{AppCursor: true}, "\x1bOA"},
		{"a modified arrow in application mode", with(up, ModCtrl, 0), KeyModes{AppCursor: true}, "\x1b[1;5A"},
		{"Shift+Enter, legacy", with(Event{Type: EventKey, Key: KeyEnter}, ModShift, 0), KeyModes{}, "\r"},
		{"Ctrl with a letter as text", with(a, ModCtrl, 0), KeyModes{}, "\x01"},
		{"Ctrl with no control byte", with(key('1'), ModCtrl, 0), KeyModes{}, "1"},
		{"a release, legacy", with(up, 0, KeyRelease), KeyModes{}, ""},
		{"text, disambiguated", a, KeyModes{Protocol: 1}, "a"},
		{"Enter, disambiguated", Event{Type: EventKey, Key: KeyEnter}, KeyModes{Protocol: 1}, "\r"},
		{"Escape, disambiguated", Event{Type: EventKey, Key: KeyEscape}, KeyModes{Protocol: 1}, "\x1b[27u"},
		{"Alt+a, disambiguated", with(a, ModAlt, 0), KeyModes{Protocol: 1}, "\x1b[97;3u"},
		{"Ctrl+A, disambiguated", Event{Type: EventKey, Key: KeyCtrlA}, KeyModes{Protocol: 1}, "\x1b[97;5u"},
		{"a release without event types", with(up, 0, KeyRelease), KeyModes{Protocol: 1}, ""},
		{"a release with them", with(up, 0, KeyRelease), KeyModes{Protocol: 3}, "\x1b[1;1:3A"},
		{"text released with them alone", with(a, 0, KeyRelease), KeyModes{Protocol: 3}, ""},
		{"F3 under the protocol", Event{Type: EventKey, Key: KeyF3}, KeyModes{Protocol: 1}, "\x1b[13~"},
		{"every key coded, no text", key('A'), KeyModes{Protocol: 8}, "\x1b[97;2u"},
		{"every key coded, with alternates and text", key('A'), KeyModes{Protocol: 31}, "\x1b[97:65;2;65u"},
		{"Ctrl with a character of no control byte, its base-layout key's", cyrillic, KeyModes{}, "\x03"},
		{"the base-layout key among the alternates", cyrillic, KeyModes{Protocol: 5}, "\x1b[1089::99;5u"},
		{"the key beneath a shifted character", bang, KeyModes{Protocol: 31}, "\x1b[49:33;2;33u"},
		{"a shifted character, legacy", bang, KeyModes{}, "!"},
		{"Super, legacy", superA, KeyModes{}, "a"},
		{"Super, disambiguated", superA, KeyModes{Protocol: 1}, "\x1b[97;9u"},
		{"a lock, disambiguated", capsA, KeyModes{Protocol: 1}, "A"},
		{"a lock with every key coded", capsA, KeyModes{Protocol: 31}, "\x1b[97;65;65u"},
		{"the keypad in application mode", kp1, KeyModes{AppKeypad: true}, "\x1bOq"},
		{"its Enter in application mode", inFull(KeyKPEnter, 0), KeyModes{AppKeypad: true}, "\x1bOM"},
		{"the keypad otherwise", kp1, KeyModes{}, "1"},
		{"the keypad, disambiguated", kp1, KeyModes{Protocol: 1}, "1"},
		{"a keypad arrow", inFull(KeyKPLeft, 0), KeyModes{}, "\x1b[D"},
		{"a keypad arrow, disambiguated", inFull(KeyKPLeft, 0), KeyModes{Protocol: 1}, "\x1b[57417u"},
		{"a lone modifier, disambiguated", inFull(KeyLeftShift, ModShift), KeyModes{Protocol: 1}, ""},
		{"a lone modifier with every key coded", inFull(KeyLeftShift, ModShift), KeyModes{Protocol: 8}, "\x1b[57441;2u"},
		{"F13, legacy", inFull(KeyF13, 0), KeyModes{}, ""},
		{"F13, disambiguated", inFull(KeyF13, 0), KeyModes{Protocol: 1}, "\x1b[57376u"},
		{"Menu, legacy", inFull(KeyMenu, 0), KeyModes{}, "\x1b[29~"},
		{"Shift+Tab in full, legacy", inFull(KeyTab, ModShift), KeyModes{}, "\x1b[Z"},
	} {
		if got := string(AppendKey(nil, c.ev, c.m)); got != c.want {
			t.Errorf("%s: sent %q, want %q", c.name, got, c.want)
		}
	}
}

// A pointer event sent in SGR's encoding reads back as itself: each button's
// press, release and drag, a bare move, a wheel step, with every modifier
func TestAPointerSentReadsBackAsItself(t *testing.T) {
	actions := func(b MouseButton) []MouseAction {
		switch {
		case b == MouseBtnNone:
			return []MouseAction{MouseActionMove}
		case b >= MouseBtnWheelUp && b <= MouseBtnWheelDown, b >= MouseBtnWheelLeft:
			return []MouseAction{MouseActionPress}
		}
		return []MouseAction{MouseActionPress, MouseActionRelease, MouseActionDrag}
	}
	for b := MouseBtnNone; b <= MouseBtnWheelRight; b++ {
		for _, action := range actions(b) {
			for mods := Modifier(0); mods < 8; mods++ {
				for _, at := range [][2]int{{0, 0}, {4, 2}, {300, 120}} {
					ev := Event{Type: EventMouse, MouseX: at[0], MouseY: at[1], MouseBtn: b, MouseAction: action, Modifiers: mods}
					sent := string(AppendMouse(nil, ev, MouseEncodingSGR))
					if got, held := parsed(sent); len(got) != 1 || got[0] != ev || held != 0 {
						t.Fatalf("%+v sent as %q reads as %+v", ev, sent, got)
					}
				}
			}
		}
	}
}

// X10's encoding is three bytes offset by 32, a release naming no button, and
// nothing for what a byte cannot hold: a cell past 223, a back button
func TestX10SendsThePointerInThreeBytes(t *testing.T) {
	at := func(b MouseButton, action MouseAction, mods Modifier, x int) Event {
		return Event{Type: EventMouse, MouseX: x, MouseY: 2, MouseBtn: b, MouseAction: action, Modifiers: mods}
	}
	for _, c := range []struct {
		ev   Event
		want string
	}{
		{at(MouseBtnLeft, MouseActionPress, 0, 4), "\x1b[M %#"},
		{at(MouseBtnLeft, MouseActionRelease, 0, 4), "\x1b[M#%#"},
		{at(MouseBtnRight, MouseActionDrag, ModCtrl, 4), "\x1b[MR%#"},
		{at(MouseBtnWheelUp, MouseActionPress, 0, 4), "\x1b[M`%#"},
		{at(MouseBtnLeft, MouseActionPress, 0, 222), "\x1b[M \xff#"},
		{at(MouseBtnLeft, MouseActionPress, 0, 223), ""},
		{at(MouseBtnBack, MouseActionPress, 0, 4), ""},
	} {
		if got := string(AppendMouse(nil, c.ev, MouseEncodingX10)); got != c.want {
			t.Errorf("%+v: sent %q, want %q", c.ev, got, c.want)
		}
	}
}

// A bracketed paste arrives as one paste and nothing else, whatever the text:
// what it holds less every end mark, those that taking one out joins among them
func FuzzABracketedPasteArrivesWhole(f *testing.F) {
	for _, s := range []string{"ls\nrm -rf x\n", "a\x1b[201~b", "\x1b[20\x1b[201~1~\rdate\r", "\x1b[200~", "é\x00\x1b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		want := text
		for strings.Contains(want, string(pasteEnd)) {
			want = strings.Replace(want, string(pasteEnd), "", 1)
		}
		sent := string(AppendPaste(nil, text, true))
		got, held := parsed(sent)
		if len(got) != 1 || got[0].Type != EventPaste || got[0].Text != want || held != 0 {
			t.Fatalf("%q sent as %q reads as %+v, holding %d", text, sent, got, held)
		}
	})
}

// A paste typed, to a program that asked for no brackets, ends each line with
// the CR Enter sends
func TestAPasteTypedEndsItsLinesAsEnterDoes(t *testing.T) {
	if got := string(AppendPaste(nil, "a\nb\r\nc\rd", false)); got != "a\rb\rc\rd" {
		t.Errorf("sent %q, want %q", got, "a\rb\rc\rd")
	}
}
