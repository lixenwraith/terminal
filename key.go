package terminal

import (
	"unicode"
	"unicode/utf8"
)

// Key represents a parsed input key
type Key uint16

// Key constants - designed for expansion
const (
	KeyNone Key = iota
	KeyRune     // Printable character (check Event.Rune)

	// Control keys
	KeyEscape
	KeyEnter
	KeyTab
	KeyBacktab // Shift+Tab
	KeyBackspace
	KeyDelete

	// Navigation
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyInsert

	// Function keys
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12

	// Ctrl+letter (Ctrl+A = 0x01, Ctrl+Z = 0x1A)
	KeyCtrlA
	KeyCtrlB
	KeyCtrlC
	KeyCtrlD
	KeyCtrlE
	KeyCtrlF
	KeyCtrlG
	KeyCtrlH // Often same as Backspace
	KeyCtrlI // Often same as Tab
	KeyCtrlJ // Often same as Enter
	KeyCtrlK
	KeyCtrlL
	KeyCtrlM // Often same as Enter
	KeyCtrlN
	KeyCtrlO
	KeyCtrlP
	KeyCtrlQ
	KeyCtrlR
	KeyCtrlS
	KeyCtrlT
	KeyCtrlU
	KeyCtrlV
	KeyCtrlW
	KeyCtrlX
	KeyCtrlY
	KeyCtrlZ

	// Ctrl+special
	KeyCtrlSpace // Ctrl+@ / Ctrl+Space (Ctrl+@ produces NUL byte 0x00)
	KeyCtrlBackslash
	KeyCtrlBracketLeft
	KeyCtrlBracketRight
	KeyCtrlCaret
	KeyCtrlUnderscore

	// The keys reported only in full (KeyReportFull), in the key protocol's order
	KeyCapsLock
	KeyScrollLock
	KeyNumLock
	KeyPrintScreen
	KeyPause
	KeyMenu
	KeyF13
	KeyF14
	KeyF15
	KeyF16
	KeyF17
	KeyF18
	KeyF19
	KeyF20
	KeyF21
	KeyF22
	KeyF23
	KeyF24
	KeyF25
	KeyF26
	KeyF27
	KeyF28
	KeyF29
	KeyF30
	KeyF31
	KeyF32
	KeyF33
	KeyF34
	KeyF35
	KeyKP0 // the keypad's keys
	KeyKP1
	KeyKP2
	KeyKP3
	KeyKP4
	KeyKP5
	KeyKP6
	KeyKP7
	KeyKP8
	KeyKP9
	KeyKPDecimal
	KeyKPDivide
	KeyKPMultiply
	KeyKPSubtract
	KeyKPAdd
	KeyKPEnter
	KeyKPEqual
	KeyKPSeparator
	KeyKPLeft
	KeyKPRight
	KeyKPUp
	KeyKPDown
	KeyKPPageUp
	KeyKPPageDown
	KeyKPHome
	KeyKPEnd
	KeyKPInsert
	KeyKPDelete
	KeyKPBegin
	KeyMediaPlay
	KeyMediaPause
	KeyMediaPlayPause
	KeyMediaReverse
	KeyMediaStop
	KeyMediaFastForward
	KeyMediaRewind
	KeyMediaTrackNext
	KeyMediaTrackPrevious
	KeyMediaRecord
	KeyVolumeDown
	KeyVolumeUp
	KeyVolumeMute
	KeyLeftShift // the modifier keys
	KeyLeftCtrl
	KeyLeftAlt
	KeyLeftSuper
	KeyLeftHyper
	KeyLeftMeta
	KeyRightShift
	KeyRightCtrl
	KeyRightAlt
	KeyRightSuper
	KeyRightHyper
	KeyRightMeta
	KeyISOLevel3Shift // AltGr
	KeyISOLevel5Shift
)

// Modifier flags, the key protocol's: Super and those after it are reported in
// full alone (KeyReportFull), and a lock's while it is on
type Modifier uint8

const (
	ModNone     Modifier = 0
	ModShift    Modifier = 1 << 0
	ModAlt      Modifier = 1 << 1
	ModCtrl     Modifier = 1 << 2
	ModSuper    Modifier = 1 << 3
	ModHyper    Modifier = 1 << 4
	ModMeta     Modifier = 1 << 5
	ModCapsLock Modifier = 1 << 6
	ModNumLock  Modifier = 1 << 7

	modLegacy = ModShift | ModAlt | ModCtrl // the modifiers a legacy terminal sends
	modLocks  = ModCapsLock | ModNumLock    // the locks, which no chord holds
)

// KeyAction is what happened to a key. Only a terminal reporting releases (see
// SetKeyReport) tells them apart; elsewhere every key event is a press, and a
// key held down arrives as more presses at the keyboard's repeat rate.
type KeyAction uint8

const (
	KeyPress   KeyAction = iota // the key went down
	KeyRepeat                   // the keyboard repeated a key held down
	KeyRelease                  // the key came up
)

// String returns the action's name
func (a KeyAction) String() string {
	switch a {
	case KeyPress:
		return "Press"
	case KeyRepeat:
		return "Repeat"
	case KeyRelease:
		return "Release"
	default:
		return "None"
	}
}

// keyInfo is what is known of each named key, indexed by it: its name in
// settings; the bytes a legacy terminal sends for it unmodified; the key
// protocol's code for it as CSI code u, zero where the protocol sends its legacy
// form; and for a keypad key the character it types or its main-block twin, for
// a Ctrl key the character it is Ctrl with
var keyInfo = [...]struct {
	name string
	seq  string
	code int32
	char rune
	twin Key
}{
	KeyEscape:             {name: "escape", seq: "\x1b", code: 27},
	KeyEnter:              {name: "enter", seq: "\r", code: 13},
	KeyTab:                {name: "tab", seq: "\t", code: 9},
	KeyBacktab:            {name: "backtab"},
	KeyBackspace:          {name: "backspace", seq: "\x7f", code: 127},
	KeyDelete:             {name: "delete", seq: "\x1b[3~"},
	KeyUp:                 {name: "up", seq: "\x1b[A"},
	KeyDown:               {name: "down", seq: "\x1b[B"},
	KeyLeft:               {name: "left", seq: "\x1b[D"},
	KeyRight:              {name: "right", seq: "\x1b[C"},
	KeyHome:               {name: "home", seq: "\x1b[H"},
	KeyEnd:                {name: "end", seq: "\x1b[F"},
	KeyPageUp:             {name: "page_up", seq: "\x1b[5~"},
	KeyPageDown:           {name: "page_down", seq: "\x1b[6~"},
	KeyInsert:             {name: "insert", seq: "\x1b[2~"},
	KeyF1:                 {name: "f1", seq: "\x1bOP"},
	KeyF2:                 {name: "f2", seq: "\x1bOQ"},
	KeyF3:                 {name: "f3", seq: "\x1bOR"},
	KeyF4:                 {name: "f4", seq: "\x1bOS"},
	KeyF5:                 {name: "f5", seq: "\x1b[15~"},
	KeyF6:                 {name: "f6", seq: "\x1b[17~"},
	KeyF7:                 {name: "f7", seq: "\x1b[18~"},
	KeyF8:                 {name: "f8", seq: "\x1b[19~"},
	KeyF9:                 {name: "f9", seq: "\x1b[20~"},
	KeyF10:                {name: "f10", seq: "\x1b[21~"},
	KeyF11:                {name: "f11", seq: "\x1b[23~"},
	KeyF12:                {name: "f12", seq: "\x1b[24~"},
	KeyCtrlA:              {name: "ctrl_a", char: 'a'},
	KeyCtrlB:              {name: "ctrl_b", char: 'b'},
	KeyCtrlC:              {name: "ctrl_c", char: 'c'},
	KeyCtrlD:              {name: "ctrl_d", char: 'd'},
	KeyCtrlE:              {name: "ctrl_e", char: 'e'},
	KeyCtrlF:              {name: "ctrl_f", char: 'f'},
	KeyCtrlG:              {name: "ctrl_g", char: 'g'},
	KeyCtrlH:              {name: "ctrl_h", char: 'h'},
	KeyCtrlI:              {name: "ctrl_i", char: 'i'},
	KeyCtrlJ:              {name: "ctrl_j", char: 'j'},
	KeyCtrlK:              {name: "ctrl_k", char: 'k'},
	KeyCtrlL:              {name: "ctrl_l", char: 'l'},
	KeyCtrlM:              {name: "ctrl_m", char: 'm'},
	KeyCtrlN:              {name: "ctrl_n", char: 'n'},
	KeyCtrlO:              {name: "ctrl_o", char: 'o'},
	KeyCtrlP:              {name: "ctrl_p", char: 'p'},
	KeyCtrlQ:              {name: "ctrl_q", char: 'q'},
	KeyCtrlR:              {name: "ctrl_r", char: 'r'},
	KeyCtrlS:              {name: "ctrl_s", char: 's'},
	KeyCtrlT:              {name: "ctrl_t", char: 't'},
	KeyCtrlU:              {name: "ctrl_u", char: 'u'},
	KeyCtrlV:              {name: "ctrl_v", char: 'v'},
	KeyCtrlW:              {name: "ctrl_w", char: 'w'},
	KeyCtrlX:              {name: "ctrl_x", char: 'x'},
	KeyCtrlY:              {name: "ctrl_y", char: 'y'},
	KeyCtrlZ:              {name: "ctrl_z", char: 'z'},
	KeyCtrlSpace:          {name: "ctrl_space", char: ' '},
	KeyCtrlBackslash:      {name: "ctrl_backslash", char: '\\'},
	KeyCtrlBracketLeft:    {name: "ctrl_bracket_left", char: '['},
	KeyCtrlBracketRight:   {name: "ctrl_bracket_right", char: ']'},
	KeyCtrlCaret:          {name: "ctrl_caret", char: '^'},
	KeyCtrlUnderscore:     {name: "ctrl_underscore", char: '_'},
	KeyCapsLock:           {name: "caps_lock", code: 57358},
	KeyScrollLock:         {name: "scroll_lock", code: 57359},
	KeyNumLock:            {name: "num_lock", code: 57360},
	KeyPrintScreen:        {name: "print_screen", code: 57361},
	KeyPause:              {name: "pause", code: 57362},
	KeyMenu:               {name: "menu", seq: "\x1b[29~", code: 57363},
	KeyF13:                {name: "f13", code: 57376},
	KeyF14:                {name: "f14", code: 57377},
	KeyF15:                {name: "f15", code: 57378},
	KeyF16:                {name: "f16", code: 57379},
	KeyF17:                {name: "f17", code: 57380},
	KeyF18:                {name: "f18", code: 57381},
	KeyF19:                {name: "f19", code: 57382},
	KeyF20:                {name: "f20", code: 57383},
	KeyF21:                {name: "f21", code: 57384},
	KeyF22:                {name: "f22", code: 57385},
	KeyF23:                {name: "f23", code: 57386},
	KeyF24:                {name: "f24", code: 57387},
	KeyF25:                {name: "f25", code: 57388},
	KeyF26:                {name: "f26", code: 57389},
	KeyF27:                {name: "f27", code: 57390},
	KeyF28:                {name: "f28", code: 57391},
	KeyF29:                {name: "f29", code: 57392},
	KeyF30:                {name: "f30", code: 57393},
	KeyF31:                {name: "f31", code: 57394},
	KeyF32:                {name: "f32", code: 57395},
	KeyF33:                {name: "f33", code: 57396},
	KeyF34:                {name: "f34", code: 57397},
	KeyF35:                {name: "f35", code: 57398},
	KeyKP0:                {name: "kp_0", code: 57399, char: '0'},
	KeyKP1:                {name: "kp_1", code: 57400, char: '1'},
	KeyKP2:                {name: "kp_2", code: 57401, char: '2'},
	KeyKP3:                {name: "kp_3", code: 57402, char: '3'},
	KeyKP4:                {name: "kp_4", code: 57403, char: '4'},
	KeyKP5:                {name: "kp_5", code: 57404, char: '5'},
	KeyKP6:                {name: "kp_6", code: 57405, char: '6'},
	KeyKP7:                {name: "kp_7", code: 57406, char: '7'},
	KeyKP8:                {name: "kp_8", code: 57407, char: '8'},
	KeyKP9:                {name: "kp_9", code: 57408, char: '9'},
	KeyKPDecimal:          {name: "kp_decimal", code: 57409, char: '.'},
	KeyKPDivide:           {name: "kp_divide", code: 57410, char: '/'},
	KeyKPMultiply:         {name: "kp_multiply", code: 57411, char: '*'},
	KeyKPSubtract:         {name: "kp_subtract", code: 57412, char: '-'},
	KeyKPAdd:              {name: "kp_add", code: 57413, char: '+'},
	KeyKPEnter:            {name: "kp_enter", code: 57414, twin: KeyEnter},
	KeyKPEqual:            {name: "kp_equal", code: 57415, char: '='},
	KeyKPSeparator:        {name: "kp_separator", code: 57416, char: ','},
	KeyKPLeft:             {name: "kp_left", code: 57417, twin: KeyLeft},
	KeyKPRight:            {name: "kp_right", code: 57418, twin: KeyRight},
	KeyKPUp:               {name: "kp_up", code: 57419, twin: KeyUp},
	KeyKPDown:             {name: "kp_down", code: 57420, twin: KeyDown},
	KeyKPPageUp:           {name: "kp_page_up", code: 57421, twin: KeyPageUp},
	KeyKPPageDown:         {name: "kp_page_down", code: 57422, twin: KeyPageDown},
	KeyKPHome:             {name: "kp_home", code: 57423, twin: KeyHome},
	KeyKPEnd:              {name: "kp_end", code: 57424, twin: KeyEnd},
	KeyKPInsert:           {name: "kp_insert", code: 57425, twin: KeyInsert},
	KeyKPDelete:           {name: "kp_delete", code: 57426, twin: KeyDelete},
	KeyKPBegin:            {name: "kp_begin", seq: "\x1b[E"},
	KeyMediaPlay:          {name: "media_play", code: 57428},
	KeyMediaPause:         {name: "media_pause", code: 57429},
	KeyMediaPlayPause:     {name: "media_play_pause", code: 57430},
	KeyMediaReverse:       {name: "media_reverse", code: 57431},
	KeyMediaStop:          {name: "media_stop", code: 57432},
	KeyMediaFastForward:   {name: "media_fast_forward", code: 57433},
	KeyMediaRewind:        {name: "media_rewind", code: 57434},
	KeyMediaTrackNext:     {name: "media_track_next", code: 57435},
	KeyMediaTrackPrevious: {name: "media_track_previous", code: 57436},
	KeyMediaRecord:        {name: "media_record", code: 57437},
	KeyVolumeDown:         {name: "volume_down", code: 57438},
	KeyVolumeUp:           {name: "volume_up", code: 57439},
	KeyVolumeMute:         {name: "volume_mute", code: 57440},
	KeyLeftShift:          {name: "left_shift", code: 57441},
	KeyLeftCtrl:           {name: "left_ctrl", code: 57442},
	KeyLeftAlt:            {name: "left_alt", code: 57443},
	KeyLeftSuper:          {name: "left_super", code: 57444},
	KeyLeftHyper:          {name: "left_hyper", code: 57445},
	KeyLeftMeta:           {name: "left_meta", code: 57446},
	KeyRightShift:         {name: "right_shift", code: 57447},
	KeyRightCtrl:          {name: "right_ctrl", code: 57448},
	KeyRightAlt:           {name: "right_alt", code: 57449},
	KeyRightSuper:         {name: "right_super", code: 57450},
	KeyRightHyper:         {name: "right_hyper", code: 57451},
	KeyRightMeta:          {name: "right_meta", code: 57452},
	KeyISOLevel3Shift:     {name: "iso_level3_shift", code: 57453},
	KeyISOLevel5Shift:     {name: "iso_level5_shift", code: 57454},
}

// The key protocol's codes past Unicode's private use: Caps Lock's, the first,
// and one past the last, ISO Level 5 Shift's
const protoFirst, protoEnd = 57358, 57455

// protoKeys are the keys the protocol names by a code of its own, from protoFirst
var protoKeys [protoEnd - protoFirst]Key

func init() {
	for k, info := range keyInfo {
		if info.code >= protoFirst {
			protoKeys[info.code-protoFirst] = Key(k)
		}
	}
}

// protoKey is the key the protocol's code names past Unicode's, KeyNone for none
func protoKey(code int32) Key {
	if code < protoFirst || code >= protoEnd {
		return KeyNone
	}
	return protoKeys[code-protoFirst]
}

// keypad reports whether k is one of the keypad's keys
func keypad(k Key) bool { return k >= KeyKP0 && k <= KeyKPBegin }

// KeypadTwin is a keypad key as the main block has it, which a legacy terminal sends
// in its place: KeyRune and the character it types, or its twin there; KeyNone for
// Begin, which has none, and for a key off the keypad
func KeypadTwin(k Key) (Key, rune) {
	if !keypad(k) {
		return KeyNone, 0
	}
	if c := keyInfo[k].char; c != 0 {
		return KeyRune, c
	}
	return keyInfo[k].twin, 0
}

// LoneKey reports whether k is a modifier or a lock: a key that goes with the next
// one pressed, no chord by itself
func LoneKey(k Key) bool {
	return k >= KeyCapsLock && k <= KeyNumLock || k >= KeyLeftShift && k <= KeyISOLevel5Shift
}

// asciiText holds every ASCII character, so a key's text of one is a slice of it
const asciiText = "\x00\x01\x02\x03\x04\x05\x06\x07\x08\t\n\x0b\x0c\r\x0e\x0f" +
	"\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f" +
	" !\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~\x7f"

// runeText is r as text, allocating nothing for ASCII
func runeText(r rune) string {
	if r >= 0 && r < 0x80 {
		return asciiText[r : r+1]
	}
	return string(r)
}

// UnfoldKey is ev, a key as a legacy terminal sends it, in full as far as those
// bytes say: a Ctrl key is its character with Ctrl, Backtab is Tab with Shift,
// a capital is its letter with Shift, and a character typed with no Alt or Ctrl
// is its text. A key in full already is left as it is.
func UnfoldKey(ev Event) Event {
	if ev.Type != EventKey || ev.Report&KeyReportFull != 0 {
		return ev
	}
	ev.Report = KeyReportFull
	switch k := ev.Key; {
	case k >= KeyCtrlA && k <= KeyCtrlUnderscore:
		ev.Key, ev.Rune, ev.Modifiers = KeyRune, keyInfo[k].char, ev.Modifiers|ModCtrl
	case k == KeyBacktab:
		ev.Key, ev.Modifiers = KeyTab, ev.Modifiers|ModShift
	case k == KeyRune:
		r := ev.Rune
		if lower := unicode.ToLower(r); lower != r {
			ev.Rune, ev.Shifted, ev.Modifiers = lower, r, ev.Modifiers|ModShift
		}
		if ev.Modifiers&^ModShift == 0 && utf8.ValidRune(r) {
			ev.Text = runeText(r)
		}
	}
	return ev
}

// escapeSequence maps escape sequences to keys
// Key: sequence after ESC [ (e.g., "A" for up arrow)
type escapeSequence struct {
	seq string
	key Key
	mod Modifier
}

// Known escape sequences (CSI sequences: ESC [ ...)
var csiSequences = []escapeSequence{
	// Arrow keys
	{"A", KeyUp, ModNone},
	{"B", KeyDown, ModNone},
	{"C", KeyRight, ModNone},
	{"D", KeyLeft, ModNone},
	{"Z", KeyBacktab, ModShift}, // Shift+Tab

	// Arrow keys with modifiers (xterm style: ESC [ 1 ; mod X)
	{"1;2A", KeyUp, ModShift},
	{"1;2B", KeyDown, ModShift},
	{"1;2C", KeyRight, ModShift},
	{"1;2D", KeyLeft, ModShift},
	{"1;3A", KeyUp, ModAlt},
	{"1;3B", KeyDown, ModAlt},
	{"1;3C", KeyRight, ModAlt},
	{"1;3D", KeyLeft, ModAlt},
	{"1;5A", KeyUp, ModCtrl},
	{"1;5B", KeyDown, ModCtrl},
	{"1;5C", KeyRight, ModCtrl},
	{"1;5D", KeyLeft, ModCtrl},

	// Navigation
	{"H", KeyHome, ModNone},
	{"F", KeyEnd, ModNone},
	{"1~", KeyHome, ModNone},
	{"4~", KeyEnd, ModNone},
	{"5~", KeyPageUp, ModNone},
	{"6~", KeyPageDown, ModNone},
	{"2~", KeyInsert, ModNone},
	{"3~", KeyDelete, ModNone},
	{"7~", KeyHome, ModNone},
	{"8~", KeyEnd, ModNone},
	{"29~", KeyMenu, ModNone},
	{"E", KeyKPBegin, ModNone},

	// Function keys (xterm)
	{"11~", KeyF1, ModNone},
	{"12~", KeyF2, ModNone},
	{"13~", KeyF3, ModNone},
	{"14~", KeyF4, ModNone},
	{"15~", KeyF5, ModNone},
	{"17~", KeyF6, ModNone},
	{"18~", KeyF7, ModNone},
	{"19~", KeyF8, ModNone},
	{"20~", KeyF9, ModNone},
	{"21~", KeyF10, ModNone},
	{"23~", KeyF11, ModNone},
	{"24~", KeyF12, ModNone},

	// Function keys (vt style)
	{"[A", KeyF1, ModNone},
	{"[B", KeyF2, ModNone},
	{"[C", KeyF3, ModNone},
	{"[D", KeyF4, ModNone},
	{"[E", KeyF5, ModNone},

	// Shift+Navigation (mod=2)
	{"1;2H", KeyHome, ModShift},
	{"1;2F", KeyEnd, ModShift},
	{"2;2~", KeyInsert, ModShift},
	{"3;2~", KeyDelete, ModShift},
	{"5;2~", KeyPageUp, ModShift},
	{"6;2~", KeyPageDown, ModShift},

	// Alt+Arrows (mod=3) - already have 1;3A-D
	// Alt+Navigation (mod=3)
	{"1;3H", KeyHome, ModAlt},
	{"1;3F", KeyEnd, ModAlt},
	{"2;3~", KeyInsert, ModAlt},
	{"3;3~", KeyDelete, ModAlt},
	{"5;3~", KeyPageUp, ModAlt},
	{"6;3~", KeyPageDown, ModAlt},

	// Shift+Alt (mod=4)
	{"1;4A", KeyUp, ModShift | ModAlt},
	{"1;4B", KeyDown, ModShift | ModAlt},
	{"1;4C", KeyRight, ModShift | ModAlt},
	{"1;4D", KeyLeft, ModShift | ModAlt},
	{"1;4H", KeyHome, ModShift | ModAlt},
	{"1;4F", KeyEnd, ModShift | ModAlt},
	{"2;4~", KeyInsert, ModShift | ModAlt},
	{"3;4~", KeyDelete, ModShift | ModAlt},
	{"5;4~", KeyPageUp, ModShift | ModAlt},
	{"6;4~", KeyPageDown, ModShift | ModAlt},

	// Ctrl+Arrows (mod=5) - already have 1;5A-D
	// Ctrl+Navigation (mod=5)
	{"1;5H", KeyHome, ModCtrl},
	{"1;5F", KeyEnd, ModCtrl},
	{"2;5~", KeyInsert, ModCtrl},
	{"3;5~", KeyDelete, ModCtrl},
	{"5;5~", KeyPageUp, ModCtrl},
	{"6;5~", KeyPageDown, ModCtrl},

	// Shift+Ctrl (mod=6)
	{"1;6A", KeyUp, ModShift | ModCtrl},
	{"1;6B", KeyDown, ModShift | ModCtrl},
	{"1;6C", KeyRight, ModShift | ModCtrl},
	{"1;6D", KeyLeft, ModShift | ModCtrl},
	{"1;6H", KeyHome, ModShift | ModCtrl},
	{"1;6F", KeyEnd, ModShift | ModCtrl},
	{"2;6~", KeyInsert, ModShift | ModCtrl},
	{"3;6~", KeyDelete, ModShift | ModCtrl},
	{"5;6~", KeyPageUp, ModShift | ModCtrl},
	{"6;6~", KeyPageDown, ModShift | ModCtrl},

	// Alt+Ctrl (mod=7)
	{"1;7A", KeyUp, ModAlt | ModCtrl},
	{"1;7B", KeyDown, ModAlt | ModCtrl},
	{"1;7C", KeyRight, ModAlt | ModCtrl},
	{"1;7D", KeyLeft, ModAlt | ModCtrl},
	{"1;7H", KeyHome, ModAlt | ModCtrl},
	{"1;7F", KeyEnd, ModAlt | ModCtrl},
	{"2;7~", KeyInsert, ModAlt | ModCtrl},
	{"3;7~", KeyDelete, ModAlt | ModCtrl},
	{"5;7~", KeyPageUp, ModAlt | ModCtrl},
	{"6;7~", KeyPageDown, ModAlt | ModCtrl},

	// Shift+Alt+Ctrl (mod=8)
	{"1;8A", KeyUp, ModShift | ModAlt | ModCtrl},
	{"1;8B", KeyDown, ModShift | ModAlt | ModCtrl},
	{"1;8C", KeyRight, ModShift | ModAlt | ModCtrl},
	{"1;8D", KeyLeft, ModShift | ModAlt | ModCtrl},
	{"1;8H", KeyHome, ModShift | ModAlt | ModCtrl},
	{"1;8F", KeyEnd, ModShift | ModAlt | ModCtrl},
	{"2;8~", KeyInsert, ModShift | ModAlt | ModCtrl},
	{"3;8~", KeyDelete, ModShift | ModAlt | ModCtrl},
	{"5;8~", KeyPageUp, ModShift | ModAlt | ModCtrl},
	{"6;8~", KeyPageDown, ModShift | ModAlt | ModCtrl},

	// F-keys with modifiers (CSI style: ESC [ 1 ; mod P/Q/R/S for F1-F4)
	// F1-F4 with Shift (mod=2)
	{"1;2P", KeyF1, ModShift},
	{"1;2Q", KeyF2, ModShift},
	{"1;2R", KeyF3, ModShift},
	{"1;2S", KeyF4, ModShift},
	// F1-F4 with Alt (mod=3)
	{"1;3P", KeyF1, ModAlt},
	{"1;3Q", KeyF2, ModAlt},
	{"1;3R", KeyF3, ModAlt},
	{"1;3S", KeyF4, ModAlt},
	// F1-F4 with Ctrl (mod=5)
	{"1;5P", KeyF1, ModCtrl},
	{"1;5Q", KeyF2, ModCtrl},
	{"1;5R", KeyF3, ModCtrl},
	{"1;5S", KeyF4, ModCtrl},
	// F1-F4 with Shift+Alt (mod=4)
	{"1;4P", KeyF1, ModShift | ModAlt},
	{"1;4Q", KeyF2, ModShift | ModAlt},
	{"1;4R", KeyF3, ModShift | ModAlt},
	{"1;4S", KeyF4, ModShift | ModAlt},
	// F1-F4 with Shift+Ctrl (mod=6)
	{"1;6P", KeyF1, ModShift | ModCtrl},
	{"1;6Q", KeyF2, ModShift | ModCtrl},
	{"1;6R", KeyF3, ModShift | ModCtrl},
	{"1;6S", KeyF4, ModShift | ModCtrl},
	// F1-F4 with Alt+Ctrl (mod=7)
	{"1;7P", KeyF1, ModAlt | ModCtrl},
	{"1;7Q", KeyF2, ModAlt | ModCtrl},
	{"1;7R", KeyF3, ModAlt | ModCtrl},
	{"1;7S", KeyF4, ModAlt | ModCtrl},
	// F1-F4 with Shift+Alt+Ctrl (mod=8)
	{"1;8P", KeyF1, ModShift | ModAlt | ModCtrl},
	{"1;8Q", KeyF2, ModShift | ModAlt | ModCtrl},
	{"1;8R", KeyF3, ModShift | ModAlt | ModCtrl},
	{"1;8S", KeyF4, ModShift | ModAlt | ModCtrl},

	// F5-F12 with modifiers (ESC [ N ; mod ~)
	// F5 (15~)
	{"15;2~", KeyF5, ModShift},
	{"15;3~", KeyF5, ModAlt},
	{"15;4~", KeyF5, ModShift | ModAlt},
	{"15;5~", KeyF5, ModCtrl},
	{"15;6~", KeyF5, ModShift | ModCtrl},
	{"15;7~", KeyF5, ModAlt | ModCtrl},
	{"15;8~", KeyF5, ModShift | ModAlt | ModCtrl},
	// F6 (17~)
	{"17;2~", KeyF6, ModShift},
	{"17;3~", KeyF6, ModAlt},
	{"17;4~", KeyF6, ModShift | ModAlt},
	{"17;5~", KeyF6, ModCtrl},
	{"17;6~", KeyF6, ModShift | ModCtrl},
	{"17;7~", KeyF6, ModAlt | ModCtrl},
	{"17;8~", KeyF6, ModShift | ModAlt | ModCtrl},
	// F7 (18~)
	{"18;2~", KeyF7, ModShift},
	{"18;3~", KeyF7, ModAlt},
	{"18;4~", KeyF7, ModShift | ModAlt},
	{"18;5~", KeyF7, ModCtrl},
	{"18;6~", KeyF7, ModShift | ModCtrl},
	{"18;7~", KeyF7, ModAlt | ModCtrl},
	{"18;8~", KeyF7, ModShift | ModAlt | ModCtrl},
	// F8 (19~)
	{"19;2~", KeyF8, ModShift},
	{"19;3~", KeyF8, ModAlt},
	{"19;4~", KeyF8, ModShift | ModAlt},
	{"19;5~", KeyF8, ModCtrl},
	{"19;6~", KeyF8, ModShift | ModCtrl},
	{"19;7~", KeyF8, ModAlt | ModCtrl},
	{"19;8~", KeyF8, ModShift | ModAlt | ModCtrl},
	// F9 (20~)
	{"20;2~", KeyF9, ModShift},
	{"20;3~", KeyF9, ModAlt},
	{"20;4~", KeyF9, ModShift | ModAlt},
	{"20;5~", KeyF9, ModCtrl},
	{"20;6~", KeyF9, ModShift | ModCtrl},
	{"20;7~", KeyF9, ModAlt | ModCtrl},
	{"20;8~", KeyF9, ModShift | ModAlt | ModCtrl},
	// F10 (21~)
	{"21;2~", KeyF10, ModShift},
	{"21;3~", KeyF10, ModAlt},
	{"21;4~", KeyF10, ModShift | ModAlt},
	{"21;5~", KeyF10, ModCtrl},
	{"21;6~", KeyF10, ModShift | ModCtrl},
	{"21;7~", KeyF10, ModAlt | ModCtrl},
	{"21;8~", KeyF10, ModShift | ModAlt | ModCtrl},
	// F11 (23~)
	{"23;2~", KeyF11, ModShift},
	{"23;3~", KeyF11, ModAlt},
	{"23;4~", KeyF11, ModShift | ModAlt},
	{"23;5~", KeyF11, ModCtrl},
	{"23;6~", KeyF11, ModShift | ModCtrl},
	{"23;7~", KeyF11, ModAlt | ModCtrl},
	{"23;8~", KeyF11, ModShift | ModAlt | ModCtrl},
	// F12 (24~)
	{"24;2~", KeyF12, ModShift},
	{"24;3~", KeyF12, ModAlt},
	{"24;4~", KeyF12, ModShift | ModAlt},
	{"24;5~", KeyF12, ModCtrl},
	{"24;6~", KeyF12, ModShift | ModCtrl},
	{"24;7~", KeyF12, ModAlt | ModCtrl},
	{"24;8~", KeyF12, ModShift | ModAlt | ModCtrl},
}

// SS3 sequences (ESC O ...)
var ss3Sequences = []escapeSequence{
	{"A", KeyUp, ModNone},
	{"B", KeyDown, ModNone},
	{"C", KeyRight, ModNone},
	{"D", KeyLeft, ModNone},
	{"H", KeyHome, ModNone},
	{"F", KeyEnd, ModNone},
	{"P", KeyF1, ModNone},
	{"Q", KeyF2, ModNone},
	{"R", KeyF3, ModNone},
	{"S", KeyF4, ModNone},
	{"E", KeyKPBegin, ModNone},

	// The keypad in application mode (DECKPAM)
	{"M", KeyKPEnter, ModNone},
	{"X", KeyKPEqual, ModNone},
	{"j", KeyKPMultiply, ModNone},
	{"k", KeyKPAdd, ModNone},
	{"l", KeyKPSeparator, ModNone},
	{"m", KeyKPSubtract, ModNone},
	{"n", KeyKPDecimal, ModNone},
	{"o", KeyKPDivide, ModNone},
	{"p", KeyKP0, ModNone},
	{"q", KeyKP1, ModNone},
	{"r", KeyKP2, ModNone},
	{"s", KeyKP3, ModNone},
	{"t", KeyKP4, ModNone},
	{"u", KeyKP5, ModNone},
	{"v", KeyKP6, ModNone},
	{"w", KeyKP7, ModNone},
	{"x", KeyKP8, ModNone},
	{"y", KeyKP9, ModNone},
}

var csiMap = buildSequenceMap(csiSequences)
var ss3Map = buildSequenceMap(ss3Sequences)

func buildSequenceMap(seqs []escapeSequence) map[string]escapeSequence {
	m := make(map[string]escapeSequence, len(seqs))
	for _, s := range seqs {
		m[s.seq] = s
	}
	return m
}

// lookupCSI performs zero-alloc map lookup via compiler optimization
// The string([]byte) conversion inline in map access does not allocate
func lookupCSI(seq []byte) (Key, Modifier, bool) {
	if s, ok := csiMap[string(seq)]; ok {
		return s.key, s.mod, true
	}
	return KeyNone, ModNone, false
}

// lookupSS3 performs zero-alloc map lookup
func lookupSS3(seq []byte) (Key, Modifier, bool) {
	if s, ok := ss3Map[string(seq)]; ok {
		return s.key, s.mod, true
	}
	return KeyNone, ModNone, false
}
