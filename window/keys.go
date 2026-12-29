//go:build linux || freebsd

package window

import (
	"runtime"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/lixenwraith/terminal"
)

// imStyle is XIMPreeditNothing with XIMStatusNothing: the input method shows what
// it composes in a window of its own
const imStyle = 0x0008 | 0x0400

// lcCType is the C library's LC_CTYPE, the part of the locale a method goes by
var lcCType = map[string]int32{"freebsd": 2}[runtime.GOOS]

// ximCallback is XIMCallback
type ximCallback struct{ client, call uintptr }

// imWindows are the windows by the input method each reads its keys through
var imWindows sync.Map

// imEnded is what Xlib calls as an input method's server goes: Xlib frees the
// method and its contexts behind it, so the window lets go of both
func imEnded(im, _, _ uintptr) uintptr {
	if w, ok := imWindows.LoadAndDelete(im); ok {
		w.(*Window).im, w.(*Window).ic = 0, 0
	}
	return 0
}

// openIM opens the input method the window's keys are read through, and its
// context there: the one XMODIFIERS names, or Xlib's own, which composes dead keys
// and Compose sequences by the locale's table. With neither, im stays 0.
func (w *Window) openIM() {
	loaded.mu.Lock() // the locale is the process's, and is put back
	defer loaded.mu.Unlock()
	locale := func(name string) string { return setlocale(lcCType, &append([]byte(name), 0)[0]) }
	defer locale(setlocale(lcCType, nil))
	if name := locale(""); name == "" || name == "C" || name == "POSIX" {
		locale("C.UTF-8") // whose table is the whole one, a plain C's Latin-1's
	}
	w.waits = true
	defer w.waited()
	for _, named := range [...]string{"", "@im=none"} {
		xSetLocaleModifiers(named)
		im := xOpenIM(w.dpy, 0, 0, 0)
		if im == 0 {
			continue
		}
		if ic := xCreateIC(im, "inputStyle", imStyle, "clientWindow", w.win, "focusWindow", w.win, 0); ic != 0 {
			w.im, w.ic, w.icFocus = im, ic, false
			imWindows.Store(im, w)
			xSetIMValues(im, "destroyCallback", &ximCallback{call: loaded.ended}, 0)
			return
		}
		xCloseIM(im)
	}
}

func (w *Window) closeIM() {
	if w.im == 0 {
		return
	}
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	w.waits = true
	defer w.waited()
	imWindows.Delete(w.im)
	xDestroyIC(w.ic)
	xCloseIM(w.im)
	w.im, w.ic = 0, 0
}

// waited ends the calls Xlib may wait in for an input method's server, deferred by who
// makes them: it waits in a loop that an X server gone never ends (XIfEvent), so the
// loss is a panic out of it, serverLost's, and their maker returns.
func (w *Window) waited() {
	w.waits = false
	if p := recover(); p != nil && p != errLost {
		panic(p)
	}
}

// focusIM tells the input method whether the keys are the window's
func (w *Window) focusIM(in bool) {
	if w.ic == 0 || in == w.icFocus {
		return
	}
	if w.icFocus = in; in {
		xSetICFocus(w.ic)
	} else {
		xUnsetICFocus(w.ic)
	}
}

// filtered gives an event to the input method first and reports whether it kept
// it: a key it composes with, which posts nothing, or one it hands back as an event
// of its own. A release it takes ends the key's hold all the same, since it may
// keep it, but where a press of that key is still to come back before it.
func (w *Window) filtered(ev *xEvent) bool {
	came, kind, code := *ev, ev.int32At(0), ev.int32At(84) // composing takes the keycode out of ev
	if kind == xKeyPress {
		w.focusIM(true) // with no window manager no event says the keys come here
	}
	kept := xFilterEvent(ev, 0) != 0
	if w.im == 0 {
		w.openIM() // its server went
	}
	if kind != xKeyPress && kind != xKeyRelease {
		return kept
	}
	switch last := code == w.taken.int32At(84); {
	case kept && kind == xKeyPress:
		w.taken = came
	case kept && !last:
		w.up(uint32(code))
	case !kept && last && ev.uint64At(56) >= w.taken.uint64At(56):
		w.taken = xEvent{} // handed back, or let go since
	}
	return kept
}

// typed posts text the input method made, a press with no keycode. Its last character is
// typed by the key the method took last, and held until that comes up, where Xlib composed it of that press, whose time it
// has, or a method's server sends what the key types, as ibus's does past ASCII;
// any other is of no key.
func (w *Window) typed(ev *xEvent) bool {
	buf := make([]byte, 64)
	n := int(xutf8LookupString(w.ic, ev, &buf[0], int32(len(buf)), nil, 0))
	if n > len(buf) {
		buf = make([]byte, n)
		n = int(xutf8LookupString(w.ic, ev, &buf[0], int32(len(buf)), nil, 0))
	}
	text := typeable(string(buf[:max(n, 0)]))
	key, code := terminal.Event{Type: terminal.EventKey, Key: terminal.KeyRune}, uint32(0)
	if by := w.taken; by.int32At(84) != 0 {
		own, composed := keyOf(&by), by.uint64At(56) == ev.uint64At(56)
		switch {
		case composed && own.Modifiers&terminal.ModCtrl != 0:
			return w.press(&by) // a chord, which types nothing
		case composed && own.Text == "": // a dead key pressed twice, for one, which alone types nothing
			key.Modifiers, code = own.Modifiers, uint32(by.int32At(84))
		case composed, own.Text == text:
			key, code = own, uint32(by.int32At(84))
		}
	}
	w.spell(text, key, code)
	return true
}

// typeable is text without its control characters
func typeable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

// spell posts text as typed, a character at a time as a terminal sends it, the last by the key
// held, until that comes up, where code names one
func (w *Window) spell(text string, key terminal.Event, code uint32) {
	for i, r := range text {
		if code != 0 && i+utf8.RuneLen(r) == len(text) {
			key.Text = string(r)
			w.keys.Down(code, key, w.keys.Held(code))
		} else {
			w.keys.Tap(terminal.Event{Type: terminal.EventKey, Key: terminal.KeyRune, Text: string(r)})
		}
	}
}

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
// code points, the keypad's characters ASCII's offset by 0xff80, the Unicode block
// offset by 0x01000000, and the scripts' of before that block in legacyKeysyms
func keysymRune(keysym uint64) rune {
	switch {
	case keysym >= 0x20 && keysym <= 0x7e, keysym >= 0xa0 && keysym <= 0xff:
		return rune(keysym)
	case keysym >= 0xffaa && keysym <= 0xffb9, keysym == 0xffbd, keysym == 0xff80: // KP_Multiply to KP_9, KP_Equal, KP_Space
		return rune(keysym - 0xff80)
	case keysym >= 0x01000100 && keysym <= 0x0110ffff:
		return rune(keysym - 0x01000000)
	case keysym > 0xff && keysym <= 0x20ff:
		for _, block := range legacyKeysyms {
			at := block.first
			for _, r := range block.runes {
				if at == keysym && r != ' ' {
					return r
				}
				at++
			}
		}
	}
	return 0
}

// legacyKeysyms are the characters keysymdef.h gives its keysyms past Latin-1,
// which most layouts of these scripts still use, a block from its first keysym on;
// a space is a keysym with none. What a terminal would not show alone is escaped.
var legacyKeysyms = []struct {
	first uint64
	runes string
}{
	{0x1a1, "Ą˘Ł ĽŚ  ŠŞŤŹ ŽŻ ą˛ł ľśˇ šşťź˝žżŔ  Ă ĹĆ Č Ę Ě  ĎĐŃŇ  Ő  ŘŮ Ű  Ţ ŕ  ă ĺć č ę ě  ďđńň  ő  řů ű  ţ˙"},
	{0x2a1, "Ħ    Ĥ  İ ĞĴ    ħ    ĥ  ı ğĵ"},
	{0x2c5, "ĊĈ"},
	{0x2d5, "Ġ  Ĝ    ŬŜ      ċĉ"},
	{0x2f5, "ġ  ĝ    ŭŝ"},
	{0x3a2, "ĸŖ ĨĻ   ĒĢŦ      ŗ ĩļ   ēģŧŊ ŋĀ      Į    Ė  Ī ŅŌĶ     Ų   ŨŪ ā      į    ė  ī ņōķ     ų   ũū"},
	{0x47e, "‾"},
	{0x4a1, "。「」、・ヲァィゥェォャュョッーアイウエオカキクケコサシスセソタチツテトナニヌネノハヒフヘホマミムメモヤユヨラリルレロワン゛゜"},
	{0x5ac, "،"},
	{0x5bb, "\u061b   \u061f \u0621\u0622\u0623\u0624\u0625\u0626\u0627\u0628\u0629\u062a\u062b\u062c\u062d\u062e" +
		"\u062f\u0630\u0631\u0632\u0633\u0634\u0635\u0636\u0637\u0638\u0639\u063a     \u0640\u0641\u0642" +
		"\u0643\u0644\u0645\u0646\u0647\u0648\u0649\u064a\u064b\u064c\u064d\u064e\u064f\u0650\u0651\u0652"},
	{0x6a1, "ђѓёєѕіїјљњћќґўџ№ЂЃЁЄЅІЇЈЉЊЋЌҐЎЏюабцдефгхийклмнопярстужвьызшэщчъЮАБЦДЕФГХИЙКЛМНОПЯРСТУЖВЬЫЗШЭЩЧЪ"},
	{0x7a1, "ΆΈΉΊΪ ΌΎΫ Ώ  ΅― άέήίϊΐόύϋΰώ     ΑΒΓΔΕΖΗΘΙΚΛΜΝΞΟΠΡΣ ΤΥΦΧΨΩ       αβγδεζηθικλμνξοπρσςτυφχψω"},
	{0x8a1, "⎷┌─⌠⌡│⎡⎣⎤⎦⎛⎝⎞⎠⎨⎬"},
	{0x8bc, "≤≠≥∫∴∝∞  ∇  ∼≃   ⇔⇒≡      √   ⊂⊃∩∪∧∨"},
	{0x8ef, "∂      ƒ    ←↑→↓"},
	{0x9e0, "◆▒␉␌␍␊  ␤␋┘┐┌└┼⎺⎻─⎼⎽├┤┴┬│"},
	{0xaa1, "\u2003\u2002\u2004\u2005\u2007\u2008\u2009\u200a—– ␣ …‥⅓⅔⅕⅖⅗⅘⅙⅚℅  ‒\u2329.\u232a    ⅛⅜⅝⅞  ™☓ ◁▷○▯‘’“" +
		"”℞‰′″ ✝ ▬◀▶●▮◦▫▭△▽☆•▪▲▼☜☞♣♦♥ ✠†‡✓✗♯♭♂♀☎⌕℗‸‚„"},
	{0xba3, "<  > ∨∧"},
	{0xbc0, "¯ ⊤∩⌊ _   ∘ ⎕ ⊥○   ⌈  ∪ ⊃ ⊂ ⊣"},
	{0xbfc, "⊢"},
	{0xcdf, "‗\u05d0\u05d1\u05d2\u05d3\u05d4\u05d5\u05d6\u05d7\u05d8\u05d9\u05da\u05db\u05dc\u05dd\u05de\u05df" +
		"\u05e0\u05e1\u05e2\u05e3\u05e4\u05e5\u05e6\u05e7\u05e8\u05e9\u05ea"},
	{0xda1, "กขฃคฅฆงจฉชซฌญฎฏฐฑฒณดตถทธนบปผฝพฟภมยรฤลฦวศษสหฬอฮฯะ\u0e31าำ\u0e34\u0e35\u0e36\u0e37\u0e38\u0e39\u0e3a  " +
		"  ฿เแโใไๅๆ\u0e47\u0e48\u0e49\u0e4a\u0e4b\u0e4c\u0e4d  ๐๑๒๓๔๕๖๗๘๙"},
	{0xea1, "ㄱㄲㄳㄴㄵㄶㄷㄸㄹㄺㄻㄼㄽㄾㄿㅀㅁㅂㅃㅄㅅㅆㅇㅈㅉㅊㅋㅌㅍㅎㅏㅐㅑㅒㅓㅔㅕㅖㅗㅘㅙㅚㅛㅜㅝㅞㅟㅠㅡㅢㅣ\u11a8\u11a9\u11aa\u11ab\u11ac\u11ad\u11ae\u11af" +
		"\u11b0\u11b1\u11b2\u11b3\u11b4\u11b5\u11b6\u11b7\u11b8\u11b9\u11ba\u11bb\u11bc\u11bd\u11be\u11bf" +
		"\u11c0\u11c1\u11c2ㅭㅱㅸㅿㆁㆄㆆㆍㆎ\u11eb\u11f0\u11f9    ₩"},
	{0x13bc, "ŒœŸ"},
	{0x20ac, "€"},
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
