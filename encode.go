package terminal

import (
	"bytes"
	"unicode"
	"unicode/utf8"
)

// KeyModes are the modes a program set that decide how a terminal sends it a
// key: the cursor keys' application mode (DECCKM), and the key protocol's flags
// in force (CSI > flags u), zero for a legacy terminal's bytes
type KeyModes struct {
	AppCursor bool
	Protocol  uint8
}

// keySent is how a terminal sends each key but KeyRune and Ctrl with a letter:
// seq as a legacy terminal sends it unmodified, and for a key the protocol
// reports as CSI code u that code, with the modifier the key itself holds
var keySent = [...]struct {
	seq  string
	code int32
	held Modifier
}{
	KeyEscape:           {"\x1b", 27, 0},
	KeyEnter:            {"\r", 13, 0},
	KeyTab:              {"\t", 9, 0},
	KeyBacktab:          {"\x1b[Z", 9, ModShift},
	KeyBackspace:        {"\x7f", 127, 0},
	KeyDelete:           {seq: "\x1b[3~"},
	KeyUp:               {seq: "\x1b[A"},
	KeyDown:             {seq: "\x1b[B"},
	KeyLeft:             {seq: "\x1b[D"},
	KeyRight:            {seq: "\x1b[C"},
	KeyHome:             {seq: "\x1b[H"},
	KeyEnd:              {seq: "\x1b[F"},
	KeyPageUp:           {seq: "\x1b[5~"},
	KeyPageDown:         {seq: "\x1b[6~"},
	KeyInsert:           {seq: "\x1b[2~"},
	KeyF1:               {seq: "\x1bOP"},
	KeyF2:               {seq: "\x1bOQ"},
	KeyF3:               {seq: "\x1bOR"},
	KeyF4:               {seq: "\x1bOS"},
	KeyF5:               {seq: "\x1b[15~"},
	KeyF6:               {seq: "\x1b[17~"},
	KeyF7:               {seq: "\x1b[18~"},
	KeyF8:               {seq: "\x1b[19~"},
	KeyF9:               {seq: "\x1b[20~"},
	KeyF10:              {seq: "\x1b[21~"},
	KeyF11:              {seq: "\x1b[23~"},
	KeyF12:              {seq: "\x1b[24~"},
	KeyCtrlSpace:        {"\x00", ' ', ModCtrl},
	KeyCtrlBackslash:    {"\x1c", '\\', ModCtrl},
	KeyCtrlBracketLeft:  {"\x1b", '[', ModCtrl},
	KeyCtrlBracketRight: {"\x1d", ']', ModCtrl},
	KeyCtrlCaret:        {"\x1e", '^', ModCtrl},
	KeyCtrlUnderscore:   {"\x1f", '_', ModCtrl},
}

// ctrlLetters are the bytes Ctrl with A to Z sends
const ctrlLetters = "\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a"

// sentAs is keySent's row for k, Ctrl with a letter its control byte
func sentAs(k Key) (seq string, code int32, held Modifier) {
	if k >= KeyCtrlA && k <= KeyCtrlZ {
		i := int(k - KeyCtrlA)
		return ctrlLetters[i : i+1], int32('a' + i), ModCtrl
	}
	if int(k) < len(keySent) {
		s := keySent[k]
		return s.seq, s.code, s.held
	}
	return "", 0, 0
}

// AppendKey appends what a terminal in modes m sends for the key event ev, which
// input parsing reads back as ev: a legacy terminal's bytes, or the key
// protocol's as its flags ask. It appends nothing for what the modes cannot
// say: a release without the protocol's event types, a modifier a legacy
// terminal drops.
func AppendKey(dst []byte, ev Event, m KeyModes) []byte {
	if ev.Type != EventKey {
		return dst
	}
	f, mods := m.Protocol, ev.Modifiers&(ModShift|ModAlt|ModCtrl)
	event := 1 + int(ev.Action) // the protocol's event type: press, repeat, release
	if f&protoEventTypes == 0 {
		if ev.Action == KeyRelease {
			return dst
		}
		event = 1
	}
	// The protocol sends as CSI u what legacy bytes leave ambiguous
	coded := f&(protoDisambiguate|protoAllKeys) != 0
	if ev.Key == KeyRune && mods&ModCtrl != 0 {
		if k, ok := ControlKey(ev.Rune); ok {
			ev.Key, mods = k, mods&ModAlt
		}
	}
	if ev.Key == KeyRune {
		return appendRuneKey(dst, ev.Rune, mods, event, f, coded)
	}
	seq, code, held := sentAs(ev.Key)
	switch {
	case seq == "":
		return dst
	case code == 0:
		return appendFunctionKey(dst, seq, mods, event, f != 0, m.AppCursor)
	case coded && (f&protoAllKeys != 0 || mods|held != 0 || ev.Key == KeyEscape):
		return appendCSIu(dst, code, 0, mods|held, event, 0)
	case event == 3:
		return dst
	}
	if mods&ModAlt != 0 {
		dst = append(dst, 0x1b)
	}
	return append(dst, seq...)
}

// appendRuneKey appends a key that types r: its text, after ESC for Alt, or
// where the protocol's flags f ask, CSI u with the key's code, the lower case
// of a letter, and its shifted character and text as f has them
func appendRuneKey(dst []byte, r rune, mods Modifier, event int, f uint8, coded bool) []byte {
	if !utf8.ValidRune(r) {
		return dst
	}
	if f&protoAllKeys == 0 && (!coded || mods&(ModAlt|ModCtrl) == 0) {
		if event == 3 {
			return dst
		}
		if mods&ModAlt != 0 {
			dst = append(dst, 0x1b)
		}
		return utf8.AppendRune(dst, r)
	}
	code, shifted, text := r, rune(0), rune(0)
	if lower := unicode.ToLower(r); lower != r {
		code, mods = lower, mods|ModShift
		if f&protoAlternates != 0 {
			shifted = r
		}
	}
	if f&protoAllKeys != 0 && f&protoText != 0 && mods&(ModAlt|ModCtrl) == 0 && event != 3 {
		text = r
	}
	return appendCSIu(dst, code, shifted, mods, event, text)
}

// appendCSIu appends CSI code[:shifted] ; modifiers[:event] ; text u, each part
// left out where it is the default
func appendCSIu(dst []byte, code, shifted rune, mods Modifier, event int, text rune) []byte {
	dst = appendInt(append(dst, csi...), int(code))
	if shifted > 0 {
		dst = appendInt(append(dst, ':'), int(shifted))
	}
	if mods != 0 || event != 1 {
		dst = appendInt(append(dst, ';'), 1+int(mods))
		if event != 1 {
			dst = append(dst, ':', byte('0'+event))
		}
	} else if text > 0 {
		dst = append(dst, ';')
	}
	if text > 0 {
		dst = appendInt(append(dst, ';'), int(text))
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
