package terminal

import (
	"bytes"
	"unicode/utf8"
)

// KeyModes are the modes a program set that decide how a terminal sends it a
// key: the cursor keys' application mode (DECCKM), the keypad's (DECKPAM), and
// the key protocol's flags in force (CSI > flags u), zero for a legacy
// terminal's bytes
type KeyModes struct {
	AppCursor bool
	AppKeypad bool
	Protocol  uint8
}

// AppendKey appends what a terminal in modes m sends for the key event ev, which
// input parsing reads back as ev: a legacy terminal's bytes, or the key
// protocol's as its flags ask. ev is a key as a legacy terminal sends it, or a
// key in full (KeyReportFull), whose fields the protocol carries whole. It
// appends nothing for what the modes cannot say: a release without the
// protocol's event types; in a legacy terminal's bytes a lone modifier, a key
// past F12 or a media key, and Super, Hyper and Meta on any key.
func AppendKey(dst []byte, ev Event, m KeyModes) []byte {
	if ev.Type != EventKey {
		return dst
	}
	ev = unfold(ev)
	f, mods := m.Protocol, ev.Modifiers
	event := 1 + int(ev.Action) // the protocol's event type: press, repeat, release
	if f&protoEventTypes == 0 {
		if ev.Action == KeyRelease {
			return dst
		}
		event = 1
	}
	if f&protoAllKeys == 0 {
		mods &^= modLocks // the locks go with every key or none
	}
	// The protocol sends as CSI u what legacy bytes leave ambiguous
	coded := f&(protoDisambiguate|protoAllKeys) != 0
	k := ev.Key
	if int(k) >= len(keyInfo) {
		return dst
	}
	info := keyInfo[k]
	switch {
	case k == KeyRune:
		return appendRuneKey(dst, ev, mods, event, f, coded)
	case keypad(k) && info.char != 0:
		return appendKeypadKey(dst, ev, mods, event, f, coded, m.AppKeypad)
	case keypad(k) && !coded && info.twin != KeyNone:
		if m.AppKeypad && k == KeyKPEnter && mods&^ModShift == 0 && event != 3 {
			return append(dst, 0x1b, 'O', 'M')
		}
		k, info = info.twin, keyInfo[info.twin] // a legacy terminal sends its twin
	case info.code >= protoFirst && info.seq == "":
		// The keys only the protocol sends; a lone modifier or lock with all keys alone
		lone := k >= KeyCapsLock && k <= KeyNumLock || k >= KeyLeftShift
		if !coded || lone && f&protoAllKeys == 0 {
			return dst
		}
		return appendCSIu(dst, info.code, 0, 0, mods, event, "")
	case info.code >= protoFirst && coded:
		return appendCSIu(dst, info.code, 0, 0, mods, event, "")
	}
	switch {
	case info.seq == "":
		return dst
	case info.code == 0 || info.code >= protoFirst:
		if f == 0 {
			mods &= modLegacy
		}
		return appendFunctionKey(dst, info.seq, mods, event, f != 0, m.AppCursor)
	case coded && (f&protoAllKeys != 0 || mods != 0 || k == KeyEscape):
		return appendCSIu(dst, info.code, 0, 0, mods, event, "")
	case event == 3:
		return dst
	}
	if mods&ModAlt != 0 {
		dst = append(dst, 0x1b)
	}
	if k == KeyTab && mods&ModShift != 0 {
		return append(dst, "\x1b[Z"...)
	}
	return append(dst, info.seq...)
}

// appendRuneKey appends a key that types a character: what appendTyped sends, or
// where the protocol's flags f ask, CSI u with the key's code, its shifted and
// base-layout keys and its text as f has them
func appendRuneKey(dst []byte, ev Event, mods Modifier, event int, f uint8, coded bool) []byte {
	if !utf8.ValidRune(ev.Rune) {
		return dst
	}
	if f&protoAllKeys == 0 && (!coded || mods&^ModShift == 0) {
		if event == 3 {
			return dst
		}
		return appendTyped(dst, ev, mods)
	}
	var shifted, base rune
	if f&protoAlternates != 0 {
		if mods&ModShift != 0 {
			shifted = ev.Shifted
		}
		base = ev.Base
	}
	text := ""
	if f&protoAllKeys != 0 && f&protoText != 0 && event != 3 {
		text = ev.Text
	}
	return appendCSIu(dst, ev.Rune, shifted, base, mods, event, text)
}

// appendTyped appends what a legacy terminal sends for a key that types: with
// Ctrl the control byte of its character, else of its key in the base layout,
// else the character; without, its text; ESC first for Alt
func appendTyped(dst []byte, ev Event, mods Modifier) []byte {
	ch := ev.Rune
	if mods&ModShift != 0 && ev.Shifted != 0 {
		ch = ev.Shifted
	}
	at := len(dst)
	if mods&ModAlt != 0 {
		dst = append(dst, 0x1b)
	}
	b, ok := controlByte(ch)
	if !ok && ev.Base != 0 {
		b, ok = controlByte(ev.Base)
	}
	switch {
	case mods&ModCtrl != 0 && ok:
		return append(dst, b)
	case ev.Text != "" && mods&ModCtrl == 0:
		return append(dst, ev.Text...)
	case ch != 0 && utf8.ValidRune(ch):
		return utf8.AppendRune(dst, ch)
	}
	return dst[:at]
}

// appendKeypadKey appends a keypad key that types a character: under the
// protocol's flags f its own code, as text where they leave a key that types
// alone; in application keypad mode SS3 and its letter; else its character as
// appendTyped sends one
func appendKeypadKey(dst []byte, ev Event, mods Modifier, event int, f uint8, coded, app bool) []byte {
	c := keyInfo[ev.Key].char
	if f&protoAllKeys != 0 || coded && mods&^ModShift != 0 {
		text := ""
		if f&protoText != 0 && event != 3 {
			text = ev.Text
		}
		return appendCSIu(dst, keyInfo[ev.Key].code, 0, 0, mods, event, text)
	}
	if event == 3 {
		return dst
	}
	if app && !coded && mods&^ModShift == 0 {
		if c == '=' {
			return append(dst, 0x1b, 'O', 'X')
		}
		return append(dst, 0x1b, 'O', byte(c)+0x40)
	}
	typed := ev
	typed.Rune, typed.Shifted, typed.Base = c, 0, 0
	return appendTyped(dst, typed, mods)
}

// appendCSIu appends CSI code[:shifted[:base]] ; modifiers[:event] ; text u,
// each part left out where it is the default, the text's code points split by ':'
func appendCSIu(dst []byte, code, shifted, base rune, mods Modifier, event int, text string) []byte {
	dst = appendInt(append(dst, csi...), int(code))
	if shifted > 0 || base > 0 {
		dst = append(dst, ':')
		if shifted > 0 {
			dst = appendInt(dst, int(shifted))
		}
		if base > 0 {
			dst = appendInt(append(dst, ':'), int(base))
		}
	}
	if mods != 0 || event != 1 {
		dst = appendInt(append(dst, ';'), 1+int(mods))
		if event != 1 {
			dst = append(dst, ':', byte('0'+event))
		}
	} else if text != "" {
		dst = append(dst, ';')
	}
	if text != "" {
		dst = append(dst, ';')
		for i, r := range []rune(text) {
			if i > 0 {
				dst = append(dst, ':')
			}
			dst = appendInt(dst, int(r))
		}
	}
	return append(dst, 'u')
}

// appendFunctionKey appends a key sent as CSI number ~ or as a letter: seq
// unmodified, SS3 for a cursor key in application mode, and with modifiers or
// an event type CSI number ; modifiers[:event] final. Under the protocol every
// form is CSI, and F3 is CSI 13 ~, since CSI R would read as a cursor report.
func appendFunctionKey(dst []byte, seq string, mods Modifier, event int, proto, appCursor bool) []byte {
	num, final := seq[2:len(seq)-1], seq[len(seq)-1]
	if proto && final == 'R' {
		num, final = "13", '~'
	}
	if mods == 0 && event == 1 {
		switch {
		case proto:
			return append(append(append(dst, csi...), num...), final)
		case appCursor && seq[1] == '[' && final != '~':
			return append(dst, 0x1b, 'O', final)
		}
		return append(dst, seq...)
	}
	if num == "" {
		num = "1"
	}
	dst = appendInt(append(append(append(dst, csi...), num...), ';'), 1+int(mods))
	if event != 1 {
		dst = append(dst, ':', byte('0'+event))
	}
	return append(dst, final)
}

// MouseEncoding is how a terminal sends the pointer to a program that asked
// for it
type MouseEncoding uint8

const (
	// MouseEncodingX10 is CSI M and three bytes, the button, column and row each
	// offset by 32: a cell past 223, or a back or forward button, is not sent
	MouseEncodingX10 MouseEncoding = iota
	// MouseEncodingSGR is CSI < button ; column ; row M, or m for a release (mode 1006)
	MouseEncodingSGR
)

// mouseCodes are the button numbers of a pointer report
var mouseCodes = [...]int{MouseBtnNone: 3, MouseBtnLeft: 0, MouseBtnMiddle: 1, MouseBtnRight: 2,
	MouseBtnWheelUp: 64, MouseBtnWheelDown: 65, MouseBtnWheelLeft: 66, MouseBtnWheelRight: 67,
	MouseBtnBack: 128, MouseBtnForward: 129}

// AppendMouse appends what a terminal sends for the pointer event ev in the
// encoding enc, which input parsing reads back as ev from SGR's. Which events a
// program is sent, clicks alone, drags or every move, is the caller's to decide.
func AppendMouse(dst []byte, ev Event, enc MouseEncoding) []byte {
	if ev.Type != EventMouse || int(ev.MouseBtn) >= len(mouseCodes) || ev.MouseX < 0 || ev.MouseY < 0 {
		return dst
	}
	code := mouseCodes[ev.MouseBtn] | int(ev.Modifiers&(ModShift|ModAlt|ModCtrl))<<2
	if ev.MouseAction == MouseActionDrag || ev.MouseAction == MouseActionMove {
		code |= 32
	}
	release := ev.MouseAction == MouseActionRelease
	if enc == MouseEncodingSGR {
		dst = appendInt(append(dst, "\x1b[<"...), code)
		dst = appendInt(append(dst, ';'), ev.MouseX+1)
		dst = appendInt(append(dst, ';'), ev.MouseY+1)
		if release {
			return append(dst, 'm')
		}
		return append(dst, 'M')
	}
	if release {
		code |= 3 // X10 names no button let go
	}
	if code >= 128 || ev.MouseX > 222 || ev.MouseY > 222 {
		return dst
	}
	return append(dst, 0x1b, '[', 'M', byte(32+code), byte(33+ev.MouseX), byte(33+ev.MouseY))
}

// AppendPaste appends text as a terminal pastes it. Bracketed (mode 2004) it
// goes between the paste's marks with every end mark in it taken out, so a
// paste cannot end itself and type the rest; else as typed, a line end as CR.
func AppendPaste(dst []byte, text string, bracketed bool) []byte {
	if !bracketed {
		for i := 0; i < len(text); i++ {
			switch b := text[i]; {
			case b == '\n' && i > 0 && text[i-1] == '\r':
			case b == '\n':
				dst = append(dst, '\r')
			default:
				dst = append(dst, b)
			}
		}
		return dst
	}
	dst = append(dst, pasteStart...)
	at := len(dst)
	dst = append(dst, text...)
	// Taking a mark out can join the bytes around it into another
	for {
		i := bytes.Index(dst[at:], pasteEnd)
		if i < 0 {
			break
		}
		dst = append(dst[:at+i], dst[at+i+len(pasteEnd):]...)
	}
	return append(dst, pasteEnd...)
}

// AppendFocus appends the focus report (mode 1004) of a screen that gained or
// lost focus
func AppendFocus(dst []byte, focused bool) []byte {
	if focused {
		return append(dst, "\x1b[I"...)
	}
	return append(dst, "\x1b[O"...)
}
