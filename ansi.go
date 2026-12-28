package terminal

import (
	"strconv"
	"unsafe"
)

// Pre-allocated ANSI sequence fragments (avoid allocations during render)
var (
	// CSI sequences
	csi      = []byte("\x1b[")
	csiClear = []byte("\x1b[2J\x1b[H")
	csiSGR0  = []byte("\x1b[0m")

	// Cursor control
	csiCursorHide = []byte("\x1b[?25l")
	csiCursorShow = []byte("\x1b[?25h")
	csiCursorPos  = []byte("\x1b[") // followed by row;colH

	// The cursor's color (OSC 12), up to the digits that ST ends, and the terminal's own
	// again (OSC 112)
	oscCursorColor = []byte("\x1b]12;#")
	oscCursorOwn   = []byte("\x1b]112\x1b\\")

	// A title (OSC 0, the window's and its icon's) and a copy (OSC 52), up to the
	// text that ends in ST, and the terminal's own stack of titles (XTWINOPS)
	oscTitle     = []byte("\x1b]0;")
	oscCopy      = []byte("\x1b]52;") // followed by the selection's letter and ;
	st           = []byte("\x1b\\")
	csiTitlePush = []byte("\x1b[22;0t")
	csiTitlePop  = []byte("\x1b[23;0t")

	// A link (OSC 8), up to its number as its id and the ; and URI that ST ends, and its
	// close; an underline's color (SGR 58), whose sub-parameters a terminal without it
	// skips, up to its first channel or its index, and the text's again (59)
	oscLink       = []byte("\x1b]8;id=")
	oscLinkEnd    = []byte("\x1b]8;;\x1b\\")
	csiUnderRGB   = []byte("\x1b[58:2::")
	csiUnderIndex = []byte("\x1b[58:5:")
	csiUnderText  = []byte("\x1b[59m")

	// A margin's reset, the whole screen scrolling again (DECSTBM), and the
	// reverse index that scrolls a margin down at its head (RI)
	csiMarginReset  = []byte("\x1b[r")
	csiReverseIndex = []byte("\x1bM")

	// Screen modes; the alternate screen also turns off the terminal's own bidi
	// reordering (ECMA-48 BDSM, mode 8), so right-to-left text keeps its cells
	csiAltScreenEnter = []byte("\x1b[?1049h\x1b[8l")
	csiAltScreenExit  = []byte("\x1b[?1049l\x1b[8h")
	// Synchronized output (DEC mode 2026): a terminal that has it shows what lies
	// between the two at once, so it never draws half a frame; others ignore both
	csiSyncBegin = []byte("\x1b[?2026h")
	csiSyncEnd   = []byte("\x1b[?2026l")

	// The REP probe, DA1 after it: a rune at the top left, repeated once, and a
	// cursor report, at column 3 where the terminal repeats. A tmux before 3.5
	// repeats ASCII alone, so the rune is one past it, a blank of one column.
	csiRepProbe = []byte("\x1b[1;1H\u2800\x1b[1b\x1b[6n")

	// DECAWM: Auto-Wrap Mode
	// ?7l disables wrapping (cursor sticks at right edge), preventing scroll when writing to bottom-right corner
	csiAutoWrapOn  = []byte("\x1b[?7h")
	csiAutoWrapOff = []byte("\x1b[?7l")

	// Mouse mode sequences (SGR 1006 for extended coordinates)
	csiMouseClickOn   = []byte("\x1b[?1000h") // Enable click reporting
	csiMouseClickOff  = []byte("\x1b[?1000l")
	csiMouseDragOn    = []byte("\x1b[?1002h") // Enable button-event (drag) tracking
	csiMouseDragOff   = []byte("\x1b[?1002l")
	csiMouseMotionOn  = []byte("\x1b[?1003h") // Enable any-event (all motion) tracking
	csiMouseMotionOff = []byte("\x1b[?1003l")
	csiMouseSGROn     = []byte("\x1b[?1006h") // Enable SGR extended mode
	csiMouseSGROff    = []byte("\x1b[?1006l")

	// Bracketed paste: the terminal wraps pasted text in pasteStart, pasteEnd
	csiPasteOn  = []byte("\x1b[?2004h")
	csiPasteOff = []byte("\x1b[?2004l")
	pasteStart  = []byte("\x1b[200~")
	pasteEnd    = []byte("\x1b[201~")
)

// decimal holds each byte value's digits, then how many there are in its last
// byte, so a value appends as one store of three bytes, with no branch
var decimal = func() (t [256][4]byte) {
	for v := range t {
		t[v][3] = byte(len(strconv.AppendUint(t[v][:0:3], uint64(v), 10)))
	}
	return t
}()

// appendU8 appends v in decimal
func appendU8(b []byte, v uint8) []byte {
	d := &decimal[v]
	n := len(b) + int(d[3])
	return append(b, d[0], d[1], d[2])[:n]
}

// putU8 puts v in decimal at p and returns where it ends: its store is four
// bytes whatever v's length, in room the caller keeps
func putU8(p unsafe.Pointer, v uint8) unsafe.Pointer {
	d := &decimal[v]
	*(*[4]byte)(p) = *d
	return unsafe.Add(p, d[3])
}

// putByte puts c at p, in room the caller keeps, and returns the byte after
func putByte(p unsafe.Pointer, c byte) unsafe.Pointer {
	*(*byte)(p) = c
	return unsafe.Add(p, 1)
}

// appendInt appends n in decimal, a negative n as 0
func appendInt(b []byte, n int) []byte {
	if uint(n) < 256 {
		return appendU8(b, uint8(n))
	}
	return strconv.AppendInt(b, int64(max(n, 0)), 10)
}

// appendCursorPos appends a cursor position (0-indexed input), leaving out a
// column of 1, and a row of 1 with it
func appendCursorPos(b []byte, x, y int) []byte {
	b = append(b, csiCursorPos...)
	if x == 0 {
		if y > 0 {
			b = appendInt(b, y+1)
		}
		return append(b, 'H')
	}
	b = appendInt(b, y+1)
	return append(appendInt(append(b, ';'), x+1), 'H')
}

// appendCursorShape appends shape as DECSCUSR sets it, CursorDefault the
// terminal's own
func appendCursorShape(b []byte, shape CursorShape) []byte {
	return append(append(b, csi...), '0'+byte(shape), ' ', 'q')
}

// appendCursorColor appends the cursor's color as Cursor.color has it, 0 the terminal's own
func appendCursorColor(b []byte, ink uint32) []byte {
	if ink == 0 {
		return append(b, oscCursorOwn...)
	}
	b = append(b, oscCursorColor...)
	for shift := 20; shift >= 0; shift -= 4 {
		b = append(b, "0123456789abcdef"[ink>>shift&0xf])
	}
	return append(b, st...)
}

// appendTitle appends title, which holds text alone, as the terminal's
func appendTitle(b []byte, title string) []byte {
	return append(append(append(b, oscTitle...), title...), st...)
}

// appendCursorForward appends cursor forward N positions
func appendCursorForward(b []byte, n int) []byte {
	if n <= 0 {
		return b
	}
	if n == 1 {
		return append(b, "\x1b[C"...)
	}
	return append(appendInt(append(b, csi...), n), 'C')
}
