package tui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/lixenwraith/terminal"
)

// isWordChar returns true for word-constituent characters
func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

// wordStart is where a word motion left from i lands: past the non-word
// runes before i, then the word before them
func wordStart(rs []rune, i int) int {
	for i > 0 && !isWordChar(rs[i-1]) {
		i--
	}
	for i > 0 && isWordChar(rs[i-1]) {
		i--
	}
	return i
}

// wordEnd is where a word motion right from i lands: past the word at i,
// then the non-word runes after it
func wordEnd(rs []rune, i int) int {
	for i < len(rs) && isWordChar(rs[i]) {
		i++
	}
	for i < len(rs) && !isWordChar(rs[i]) {
		i++
	}
	return i
}

// TextFieldState holds editable text field state
type TextFieldState struct {
	Text   []rune
	Cursor int  // Position before which the cursor sits (0 = before the first rune)
	Scroll int  // First visible rune index
	Mask   rune // Drawn in place of each rune, as a password is, 0 = none

	// Accept, when set, filters the runes typed or pasted: AcceptInteger
	// and AcceptNumber make a typed field
	Accept func(rune) bool
}

// AcceptInteger takes the runes of a decimal integer
func AcceptInteger(r rune) bool { return r >= '0' && r <= '9' || r == '-' }

// AcceptNumber takes the runes of a decimal number, exponent included
func AcceptNumber(r rune) bool { return AcceptInteger(r) || strings.ContainsRune(".eE+", r) }

// NewTextFieldState creates initialized text field state
func NewTextFieldState(initial string) *TextFieldState {
	runes := []rune(initial)
	return &TextFieldState{
		Text:   runes,
		Cursor: len(runes),
		Scroll: 0,
	}
}

func (t *TextFieldState) Value() string {
	return string(t.Text)
}

// SetValue replaces text and moves cursor to end
func (t *TextFieldState) SetValue(s string) {
	t.Text = []rune(s)
	t.Cursor = len(t.Text)
	t.Scroll = 0
}

// Clear empties the field
func (t *TextFieldState) Clear() {
	t.Text = nil
	t.Cursor = 0
	t.Scroll = 0
}

// clampCursor keeps Cursor within Text, which a caller may have replaced
func (t *TextFieldState) clampCursor() {
	t.Cursor = max(0, min(t.Cursor, len(t.Text)))
}

// Insert adds rune at cursor position
func (t *TextFieldState) Insert(r rune) {
	t.insert(r)
}

// insert adds runes at the cursor and moves it past them
func (t *TextFieldState) insert(rs ...rune) {
	t.clampCursor()
	t.Text = slices.Insert(t.Text, t.Cursor, rs...)
	t.Cursor += len(rs)
}

// InsertString adds string at cursor position
func (t *TextFieldState) InsertString(s string) {
	t.insert([]rune(s)...)
}

// Paste inserts pasted text at the cursor: a line break or tab becomes a
// space, and other control characters and runes Accept refuses are dropped.
// It reports whether anything was inserted.
func (t *TextFieldState) Paste(s string) bool {
	var runes []rune
	for _, r := range strings.ReplaceAll(s, "\r\n", "\n") {
		if r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		if !unicode.IsControl(r) && (t.Accept == nil || t.Accept(r)) {
			runes = append(runes, r)
		}
	}
	t.insert(runes...)
	return len(runes) > 0
}

// DeleteBackward removes rune before cursor
func (t *TextFieldState) DeleteBackward() bool {
	t.clampCursor()
	if t.Cursor > 0 {
		t.Text = slices.Delete(t.Text, t.Cursor-1, t.Cursor)
		t.Cursor--
		return true
	}
	return false
}

// DeleteForward removes rune at cursor
func (t *TextFieldState) DeleteForward() bool {
	t.clampCursor()
	if t.Cursor < len(t.Text) {
		t.Text = slices.Delete(t.Text, t.Cursor, t.Cursor+1)
		return true
	}
	return false
}

// DeleteWordBackward removes word before cursor
func (t *TextFieldState) DeleteWordBackward() bool {
	t.clampCursor()
	if t.Cursor == 0 {
		return false
	}
	start := wordStart(t.Text, t.Cursor)
	t.Text = slices.Delete(t.Text, start, t.Cursor)
	t.Cursor = start
	return true
}

// DeleteWordForward removes word after cursor
func (t *TextFieldState) DeleteWordForward() bool {
	t.clampCursor()
	if t.Cursor >= len(t.Text) {
		return false
	}
	t.Text = slices.Delete(t.Text, t.Cursor, wordEnd(t.Text, t.Cursor))
	return true
}

// DeleteToEnd removes from cursor to end
func (t *TextFieldState) DeleteToEnd() bool {
	t.clampCursor()
	if t.Cursor < len(t.Text) {
		t.Text = t.Text[:t.Cursor]
		return true
	}
	return false
}

// DeleteToStart removes from start to cursor
func (t *TextFieldState) DeleteToStart() bool {
	t.clampCursor()
	if t.Cursor > 0 {
		t.Text = t.Text[t.Cursor:]
		t.Cursor = 0
		t.Scroll = 0
		return true
	}
	return false
}

// MoveLeft moves cursor left
func (t *TextFieldState) MoveLeft() {
	t.clampCursor()
	if t.Cursor > 0 {
		t.Cursor--
	}
}

// MoveRight moves cursor right
func (t *TextFieldState) MoveRight() {
	t.clampCursor()
	if t.Cursor < len(t.Text) {
		t.Cursor++
	}
}

// MoveWordLeft moves cursor to previous word boundary
func (t *TextFieldState) MoveWordLeft() {
	t.clampCursor()
	t.Cursor = wordStart(t.Text, t.Cursor)
}

// MoveWordRight moves cursor to next word boundary
func (t *TextFieldState) MoveWordRight() {
	t.clampCursor()
	t.Cursor = wordEnd(t.Text, t.Cursor)
}

// MoveToStart moves cursor to beginning
func (t *TextFieldState) MoveToStart() {
	t.Cursor = 0
}

// MoveToEnd moves cursor to end
func (t *TextFieldState) MoveToEnd() {
	t.Cursor = len(t.Text)
}

// AdjustScroll updates scroll to keep the cursor visible within viewport
// width, and the viewport filled up to the end of the text
func (t *TextFieldState) AdjustScroll(viewportW int) {
	if viewportW <= 0 {
		return
	}
	t.clampCursor()
	t.Scroll = AdjustScroll(t.Cursor, t.Scroll, viewportW, len(t.Text)+1)
}

// HandleKey processes keyboard input, returns true if state changed
func (t *TextFieldState) HandleKey(key terminal.Key, r rune, mod terminal.Modifier) bool {
	switch key {
	case terminal.KeyLeft:
		if mod&terminal.ModCtrl != 0 {
			t.MoveWordLeft()
		} else {
			t.MoveLeft()
		}
		return true
	case terminal.KeyRight:
		if mod&terminal.ModCtrl != 0 {
			t.MoveWordRight()
		} else {
			t.MoveRight()
		}
		return true
	case terminal.KeyHome, terminal.KeyCtrlA:
		t.MoveToStart()
		return true
	case terminal.KeyEnd, terminal.KeyCtrlE:
		t.MoveToEnd()
		return true
	case terminal.KeyBackspace:
		if mod&terminal.ModCtrl != 0 {
			return t.DeleteWordBackward()
		}
		return t.DeleteBackward()
	case terminal.KeyDelete:
		if mod&terminal.ModCtrl != 0 {
			return t.DeleteWordForward()
		}
		return t.DeleteForward()
	case terminal.KeyCtrlK:
		return t.DeleteToEnd()
	case terminal.KeyCtrlU:
		return t.DeleteToStart()
	case terminal.KeyCtrlW:
		return t.DeleteWordBackward()
	case terminal.KeyRune:
		if !unicode.IsControl(r) && (t.Accept == nil || t.Accept(r)) {
			t.Insert(r)
			return true
		}
	}
	return false
}
