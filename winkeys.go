package terminal

import (
	"unicode/utf16"
	"unicode/utf8"
)

// The types of a Windows console's input records this package reads (wincon.h)
const (
	winKeyEvent  = 0x1
	winSizeEvent = 0x4
)

// winVKMenu is Alt's virtual key
const winVKMenu = 0x12

// winUnitRoom is the most bytes one UTF-16 unit types: U+FFFD for a high half
// left unpaired, then its own three
const winUnitRoom = 6

// winRecord is INPUT_RECORD laid out as a KEY_EVENT_RECORD, the fields a key
// has; a size record keeps its COORD in down
type winRecord struct {
	kind   uint16 // EventType
	_      uint16
	down   uint32 // bKeyDown
	repeat uint16 // wRepeatCount
	vk     uint16 // wVirtualKeyCode
	scan   uint16 // wVirtualScanCode
	char   uint16 // uChar.UnicodeChar
	state  uint32 // dwControlKeyState
}

// winKeys turns a console's input records into the bytes they type. With VT
// input on, the console sends a key's sequence as one key press for each UTF-16
// unit, so the high half of a pair waits here for its low half, across reads
type winKeys struct {
	high rune
}

// take appends to dst what recs type, as UTF-8, while dst has room for a unit.
// It returns the records it is done with and whether a size record was among
// them; a record whose repeats did not all fit keeps those still to come.
func (k *winKeys) take(dst []byte, recs []winRecord) (out []byte, done int, sized bool) {
	for i := range recs {
		r := &recs[i]
		switch {
		case r.kind == winSizeEvent:
			sized = true
		case r.kind == winKeyEvent && r.types():
			for n := max(r.repeat, 1); n > 0; n-- {
				if cap(dst)-len(dst) < winUnitRoom {
					r.repeat = n
					return dst, i, sized
				}
				dst = k.unit(dst, r.char)
			}
		}
	}
	return dst, len(recs), sized
}

// types reports whether a key record carries a unit to type: a press with a
// character; Alt's release with one, which Alt and the number pad composed; and
// NUL, Ctrl+Space, a press the console makes with no scan code, which a key
// pressed alone has, so a modifier, a lock or a key with no sequence types nothing
func (r *winRecord) types() bool {
	switch {
	case r.down == 0:
		return r.vk == winVKMenu && r.char != 0
	case r.char != 0:
		return true
	}
	return r.scan == 0 && !winModifier(r.vk)
}

// winModifier reports whether vk is a modifier or a lock: Shift, Ctrl, Alt, the
// Windows keys and their left and right forms, Caps, Num and Scroll Lock. A
// program that plays keys may send one with no scan code
func winModifier(vk uint16) bool {
	switch vk {
	case 0x10, 0x11, winVKMenu, 0x14, 0x5b, 0x5c, 0x90, 0x91:
		return true
	}
	return vk >= 0xa0 && vk <= 0xa5
}

// unit appends one UTF-16 unit as UTF-8. A half that never gets its other is
// U+FFFD, as the system's own conversion writes it
func (k *winKeys) unit(dst []byte, u uint16) []byte {
	c := rune(u)
	if high := k.high; high != 0 {
		k.high = 0
		if pair := utf16.DecodeRune(high, c); pair != utf8.RuneError {
			return utf8.AppendRune(dst, pair)
		}
		dst = utf8.AppendRune(dst, utf8.RuneError)
	}
	if utf16.IsSurrogate(c) && c < 0xdc00 {
		k.high = c
		return dst
	}
	return utf8.AppendRune(dst, c)
}
