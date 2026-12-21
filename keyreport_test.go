package terminal

import (
	"slices"
	"testing"
	"time"
	"unicode"
)

// A release carries what its press carried, whatever the source read when the
// key came up; a report the holds contradict is taken as one the source lost
func TestKeyHoldsPairReleasesWithPresses(t *testing.T) {
	press := func(r rune) Event { return Event{Type: EventKey, Key: KeyRune, Rune: r} }
	as := func(ev Event, a KeyAction, lost bool) Event { ev.Action, ev.Lost = a, lost; return ev }
	var h KeyHolds
	var got []Event
	send := func(ev Event) { got = append(got, ev) }
	report := func(code uint32, ev Event, a KeyAction) { h.Report(code, as(ev, a, false), send) }

	report(30, press('A'), KeyPress)   // Shift+a
	report(30, press('A'), KeyRepeat)  // held
	report(30, press('a'), KeyRelease) // Shift came up first
	report(31, press('s'), KeyRelease) // never pressed
	report(32, press('d'), KeyRepeat)  // its press was lost
	report(32, press('d'), KeyPress)   // and so was its release
	report(33, press('f'), KeyPress)
	h.ReleaseAll(send) // focus left
	want := []Event{
		press('A'), as(press('A'), KeyRepeat, false), as(press('A'), KeyRelease, false),
		press('d'), as(press('d'), KeyRelease, true), press('d'),
		press('f'), as(press('d'), KeyRelease, true), as(press('f'), KeyRelease, true),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if h.Held(32) || h.Held(33) || len(h.held) != 0 {
		t.Fatalf("holds left after ReleaseAll: %+v", h.held)
	}
}

// A source that never releases can't hold more keys down than maxHolds: the
// oldest hold ends to make room
func TestKeyHoldsStayBounded(t *testing.T) {
	var h KeyHolds
	var lost []rune
	for code := range uint32(maxHolds + 2) {
		h.Report(code, Event{Type: EventKey, Key: KeyRune, Rune: 'a' + rune(code)}, func(ev Event) {
			if ev.Action == KeyRelease && ev.Lost {
				lost = append(lost, ev.Rune)
			}
		})
	}
	if len(h.held) != maxHolds || !slices.Equal(lost, []rune{'a', 'b'}) || !h.Held(maxHolds+1) {
		t.Fatalf("%d held, lost %q", len(h.held), lost)
	}
}

// Focus reports are read only while asked for; as focus leaves, the keys held
// are released first, marked Lost, since their own releases go elsewhere
func TestFocusEndsHolds(t *testing.T) {
	r := &inputReader{eventCh: make(chan Event, 16)}
	if r.parseInput([]byte("\x1b[O\x1b[Ix")); len(r.eventCh) != 1 || (<-r.eventCh) != key('x') {
		t.Fatal("focus reports read while not asked for")
	}

	r.focus = true
	r.focusMode.Store(true)
	w := Event{Type: EventKey, Key: KeyRune, Rune: 'w'}
	r.holds.Report(17, w, func(Event) {})
	r.parseInput([]byte("\x1b[O\x1b[I"))
	close(r.eventCh)
	var got []Event
	for ev := range r.eventCh {
		got = append(got, ev)
	}
	w.Action, w.Lost = KeyRelease, true
	if want := []Event{w, {Type: EventFocus}, {Type: EventFocus, Focused: true}}; !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// A terminal with no source of releases answers every ask with presses, and an
// ask for keys in full with them from its bytes, and sends the terminal nothing
func TestKeyReportWithoutSourceIsPresses(t *testing.T) {
	f := &fakeBackend{}
	term := newTerm(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	waitFor(t, "Init's output", func() bool { return f.written() != "" })
	before := f.written()

	if err := term.SetKeyReport(KeyReportFull<<1, KeySourceProtocol); err == nil {
		t.Fatal("an unknown report was taken")
	}
	for _, report := range []KeyReport{KeyReportReleases, KeyReportPresses, KeyReportReleases | KeyReportFull, KeyReportPresses} {
		if err := term.SetKeyReport(report, KeySourceConsole|KeySourceProtocol); err != nil {
			t.Fatal(err)
		}
		got := make(chan Event, 1)
		go func() { got <- term.PollEvent() }()
		select {
		case ev := <-got:
			if ev != (Event{Type: EventKeyReport, Report: report & KeyReportFull}) {
				t.Fatalf("asked for %v: %+v", report, ev)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("asked for %v: no answer", report)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if got := f.written(); got != before {
		t.Fatalf("asks wrote %q", got[len(before):])
	}
}

// At presses a repeat is one more press and a release is dropped, as on any
// terminal; at releases a key the terminal names no physical key for is a tap,
// its release at once, and a named one is held until its own release
func TestKeysAtEachLevel(t *testing.T) {
	as := func(ev Event, a KeyAction) Event { ev.Action = a; return ev }
	for _, c := range []struct {
		report KeyReport
		want   []Event
	}{
		{KeyReportPresses, []Event{key('x'), key('w'), key('w')}},
		{KeyReportReleases, []Event{key('x'), as(key('x'), KeyRelease), key('w'), as(key('w'), KeyRepeat), as(key('w'), KeyRelease)}},
	} {
		r := &inputReader{eventCh: make(chan Event, 16), report: c.report}
		r.sendKey(0, key('x'))
		r.sendKey(17, key('w'))
		r.sendKey(17, as(key('w'), KeyRepeat))
		r.sendKey(17, as(key('w'), KeyRelease))
		close(r.eventCh)
		var got []Event
		for ev := range r.eventCh {
			got = append(got, ev)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v: got %+v, want %+v", c.report, got, c.want)
		}
	}
}

// TestAHostKeyHoldsUntilItComesUpOnceAsked: keys are presses, repeats too, until a
// game asks a host that can for releases; then a press holds until its key comes up,
// the release carrying what the press did, a tap lets go as it presses, and focus
// leaving or an ask for presses ends every hold as lost
func TestAHostKeyHoldsUntilItComesUpOnceAsked(t *testing.T) {
	var got []Event
	k := HostKeys{Post: func(ev Event) { got = append(got, ev) }}
	key := func(c rune, action KeyAction, lost bool) Event {
		return Event{Type: EventKey, Key: KeyRune, Rune: c, Action: action, Lost: lost}
	}
	typed := func(c rune) Event { // a key in full, as a host hands it on
		return Event{Type: EventKey, Key: KeyRune, Rune: unicode.ToLower(c), Text: string(c)}
	}
	report := func(releases bool) Event {
		if releases {
			return Event{Type: EventKeyReport, Report: KeyReportReleases, Source: KeySourceHost}
		}
		return Event{Type: EventKeyReport, Report: KeyReportPresses}
	}
	expect := func(step string, want ...Event) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: posted %+v, want %+v", step, got, want)
		}
		got = nil
	}
	press, a, s := key('a', KeyPress, false), typed('a'), typed('s')

	k.Down(38, a, false)
	k.Down(38, a, true)
	k.Up(38)
	expect("before an ask", press, press)

	k.Ask(KeyReportReleases, KeySourceProtocol, true)
	k.Ask(KeyReportReleases, KeySourceHost, false)
	expect("asks a host can't take", report(false), report(false))

	k.Ask(KeyReportReleases, KeySourceProtocol|KeySourceHost, true)
	k.Down(38, typed('A'), false)
	k.Down(38, typed('A'), true)
	k.Up(38)
	k.Up(38)
	expect("a hold", report(true), key('A', KeyPress, false), key('A', KeyRepeat, false),
		key('A', KeyRelease, false))

	k.Tap(a)
	expect("a tap", press, key('a', KeyRelease, true))

	k.Down(38, a, false)
	k.Down(39, s, false)
	k.Lost()
	expect("focus leaving", press, key('s', KeyPress, false), key('a', KeyRelease, true),
		key('s', KeyRelease, true))

	k.Down(38, a, false)
	k.Ask(KeyReportPresses, KeySourceHost, true)
	k.Up(38)
	expect("an ask for presses", press, key('a', KeyRelease, true), report(false))

	// In full a key goes as the host has it; with the host not allowed, as far
	// as a legacy terminal would say; a key no legacy terminal sends goes alone
	shift := Event{Type: EventKey, Key: KeyLeftShift, Modifiers: ModShift}
	inFull := func(ev Event) Event { ev.Report = KeyReportFull; return ev }
	k.Down(40, shift, false)
	k.Ask(KeyReportFull, KeySourceHost, true)
	k.Down(40, shift, false)
	k.Down(38, typed('A'), false)
	k.Ask(KeyReportFull, 0, true)
	k.Down(38, typed('A'), false)
	expect("in full", Event{Type: EventKeyReport, Report: KeyReportFull, Source: KeySourceHost}, inFull(shift),
		inFull(typed('A')), Event{Type: EventKeyReport, Report: KeyReportFull},
		inFull(Event{Type: EventKey, Key: KeyRune, Rune: 'a', Shifted: 'A', Text: "A", Modifiers: ModShift}))
}

// A key a host hands on in full goes, until a game asks for keys in full, as the
// hosts have always sent it, the event input parsing reads from the bytes a
// terminal sends for it: Shift in the character, Ctrl with one its control key,
// modifiers on the editing, navigation and function keys alone and Alt on a
// character, the keypad as its twins; and nothing for what a terminal sends
// nothing for
func TestAHostsKeyGoesAsATerminalSendsIt(t *testing.T) {
	const shift, alt, ctrl = ModShift, ModAlt, ModCtrl
	key := func(k Key, m Modifier) Event { return Event{Type: EventKey, Key: k, Modifiers: m} }
	char := func(r rune, m Modifier) Event { return Event{Type: EventKey, Key: KeyRune, Rune: r, Modifiers: m} }
	typing := func(r, shifted rune, text string, m Modifier) Event {
		return Event{Type: EventKey, Key: KeyRune, Rune: r, Shifted: shifted, Text: text, Modifiers: m}
	}
	keypadKey := func(k Key, text string, m Modifier) Event {
		return Event{Type: EventKey, Key: k, Text: text, Modifiers: m}
	}
	for _, c := range []struct {
		in, want Event
	}{
		{typing('a', 0, "a", 0), char('a', 0)},
		{typing('a', 'A', "A", shift), char('A', 0)},
		{typing('a', 0, "A", ModCapsLock), char('A', 0)},
		{typing(' ', 0, " ", 0), char(' ', 0)},
		{typing('x', 0, "x", alt), char('x', alt)},
		{typing('a', 0, "a", ModSuper), char('a', 0)},
		{typing('λ', 0, "λ", 0), char('λ', 0)},
		{typing('c', 0, "", ctrl), key(KeyCtrlC, 0)},
		{typing('c', 'C', "", ctrl|shift), key(KeyCtrlC, 0)},
		{typing('x', 0, "", ctrl|alt), key(KeyCtrlX, alt)},
		{typing('h', 0, "", ctrl), key(KeyBackspace, 0)},
		{typing('[', 0, "", ctrl), key(KeyEscape, 0)},
		{typing('2', '@', "", ctrl|shift), key(KeyCtrlSpace, 0)},
		{key(KeyEnter, alt), key(KeyEnter, 0)},
		{key(KeyEscape, 0), key(KeyEscape, 0)},
		{key(KeyBackspace, ctrl), key(KeyBackspace, 0)},
		{key(KeyTab, shift|alt), key(KeyBacktab, shift)},
		{key(KeyUp, shift|ModNumLock), key(KeyUp, shift)},
		{key(KeyF12, ctrl|alt), key(KeyF12, ctrl|alt)},
		{keypadKey(KeyKP1, "1", alt|ModNumLock), char('1', alt)},
		{keypadKey(KeyKP3, "", ctrl|ModNumLock), key(KeyEscape, 0)},
		{keypadKey(KeyKPDivide, "", ctrl), key(KeyCtrlUnderscore, 0)},
		{key(KeyKPEnter, alt), key(KeyEnter, 0)},
		{key(KeyKPLeft, shift), key(KeyLeft, shift)},
	} {
		if got, ok := hostLegacy(c.in); !ok || got != c.want {
			t.Errorf("%+v goes as %+v %v, want %+v", c.in, got, ok, c.want)
		}
	}
	for _, in := range []Event{
		key(KeyLeftShift, shift), typing('1', 0, "", ctrl), typing('a', 0, "", 0), key(KeyF13, 0),
		key(KeyKPBegin, 0), keypadKey(KeyKP1, "", 0), keypadKey(KeyKP1, "", ctrl), key(KeyVolumeUp, 0),
	} {
		if ev, ok := hostLegacy(in); ok {
			t.Errorf("%+v goes as %+v", in, ev)
		}
	}
}
