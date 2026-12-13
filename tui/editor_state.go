package tui

import (
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/lixenwraith/terminal"
)

// EditorState holds multi-line text editor state
type EditorState struct {
	Lines      []string
	CursorLine int
	CursorCol  int
	ScrollX    int
	ScrollY    int
	ViewportW  int // Updated during render
	ViewportH  int // Updated during render
}

// NewEditorState creates initialized editor state
func NewEditorState(initial string) *EditorState {
	return &EditorState{Lines: strings.Split(initial, "\n")}
}

// Value returns all lines joined with newlines
func (e *EditorState) Value() string { return strings.Join(e.Lines, "\n") }

// SetValue replaces all content and resets cursor; lines split at "\n" alone,
// so a "\r" before it stays, as a file's own
func (e *EditorState) SetValue(s string) {
	e.Lines = strings.Split(s, "\n")
	e.CursorLine = 0
	e.CursorCol = 0
	e.ScrollX = 0
	e.ScrollY = 0
}

// Clear empties the editor
func (e *EditorState) Clear() {
	e.Lines = []string{""}
	e.CursorLine = 0
	e.CursorCol = 0
	e.ScrollX = 0
	e.ScrollY = 0
}

func (e *EditorState) LineCount() int {
	return len(e.Lines)
}

// CurrentLine is the cursor's line, "" where the cursor is off the text
func (e *EditorState) CurrentLine() string {
	if e.CursorLine < 0 || e.CursorLine >= len(e.Lines) {
		return ""
	}
	return e.Lines[e.CursorLine]
}

// clampCursor ensures cursor is within valid bounds
func (e *EditorState) clampCursor() {
	if len(e.Lines) == 0 {
		e.Lines = []string{""}
	}
	if e.CursorLine < 0 {
		e.CursorLine = 0
	}
	if e.CursorLine >= len(e.Lines) {
		e.CursorLine = len(e.Lines) - 1
	}
	e.CursorCol = max(min(e.CursorCol, RuneLen(e.Lines[e.CursorLine])), 0)
}

// split returns the current line's text before and after the cursor
func (e *EditorState) split() (before, after string) {
	line := e.Lines[e.CursorLine]
	at := skipRunes(line, e.CursorCol)
	return line[:at], line[at:]
}

// edit replaces the current line's runes [from, to) with s, the cursor
// landing after s
func (e *EditorState) edit(from, to int, s string) {
	line := e.Lines[e.CursorLine]
	e.Lines[e.CursorLine] = line[:skipRunes(line, from)] + s + line[skipRunes(line, to):]
	e.CursorCol = from + RuneLen(s)
}

// Insert adds a rune at cursor position
func (e *EditorState) Insert(r rune) {
	e.clampCursor()
	e.edit(e.CursorCol, e.CursorCol, string(r))
}

// InsertString adds s at the cursor, each line break in it ("\n", "\r\n" or
// "\r") splitting the line, and moves the cursor past it
func (e *EditorState) InsertString(s string) {
	e.clampCursor()
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	before, after := e.split()
	lines := strings.Split(s, "\n")
	last := len(lines) - 1
	col := RuneLen(lines[last])
	if last == 0 {
		col += e.CursorCol
	}
	lines[0] = before + lines[0]
	lines[last] += after
	e.Lines = slices.Replace(e.Lines, e.CursorLine, e.CursorLine+1, lines...)
	e.CursorLine += last
	e.CursorCol = col
}

// InsertNewline splits current line at cursor
func (e *EditorState) InsertNewline() {
	e.clampCursor()
	before, after := e.split()
	e.Lines[e.CursorLine] = before
	e.Lines = slices.Insert(e.Lines, e.CursorLine+1, after)
	e.CursorLine++
	e.CursorCol = 0
}

// DeleteBackward deletes character before cursor or merges lines
func (e *EditorState) DeleteBackward() bool {
	e.clampCursor()
	if e.CursorCol > 0 {
		e.edit(e.CursorCol-1, e.CursorCol, "")
		return true
	}
	if e.CursorLine > 0 {
		e.CursorLine--
		e.CursorCol = RuneLen(e.Lines[e.CursorLine])
		e.joinNext()
		return true
	}
	return false
}

// DeleteForward deletes character at cursor or merges with next line
func (e *EditorState) DeleteForward() bool {
	e.clampCursor()
	if e.CursorCol < RuneLen(e.Lines[e.CursorLine]) {
		e.edit(e.CursorCol, e.CursorCol+1, "")
		return true
	}
	return e.joinNext()
}

// joinNext joins the next line onto the current one
func (e *EditorState) joinNext() bool {
	if e.CursorLine >= len(e.Lines)-1 {
		return false
	}
	e.Lines[e.CursorLine] += e.Lines[e.CursorLine+1]
	e.Lines = slices.Delete(e.Lines, e.CursorLine+1, e.CursorLine+2)
	return true
}

// DeleteWordBackward deletes word before cursor
func (e *EditorState) DeleteWordBackward() bool {
	e.clampCursor()
	if e.CursorCol == 0 {
		return e.DeleteBackward()
	}

	e.edit(wordStart([]rune(e.Lines[e.CursorLine]), e.CursorCol), e.CursorCol, "")
	return true
}

// DeleteWordForward deletes word after cursor
func (e *EditorState) DeleteWordForward() bool {
	e.clampCursor()
	line := []rune(e.Lines[e.CursorLine])
	if e.CursorCol >= len(line) {
		return e.DeleteForward()
	}
	e.edit(e.CursorCol, wordEnd(line, e.CursorCol), "")
	return true
}

// DeleteToEndOfLine deletes from cursor to end of line
func (e *EditorState) DeleteToEndOfLine() bool {
	e.clampCursor()
	if before, after := e.split(); after != "" {
		e.Lines[e.CursorLine] = before
		return true
	}
	// At end of line - merge with next
	return e.DeleteForward()
}

// DeleteToStartOfLine deletes from start to cursor
func (e *EditorState) DeleteToStartOfLine() bool {
	e.clampCursor()
	if e.CursorCol > 0 {
		e.edit(0, e.CursorCol, "")
		return true
	}
	return false
}

// DeleteLine removes current line
func (e *EditorState) DeleteLine() bool {
	if len(e.Lines) == 1 {
		e.Lines[0] = ""
		e.CursorCol = 0
		return true
	}
	e.clampCursor()
	e.Lines = slices.Delete(e.Lines, e.CursorLine, e.CursorLine+1)
	e.clampCursor()
	return true
}

// MoveUp moves cursor to previous line
func (e *EditorState) MoveUp() {
	if e.CursorLine > 0 {
		e.CursorLine--
		e.clampCursor()
	}
}

// MoveDown moves cursor to next line
func (e *EditorState) MoveDown() {
	if e.CursorLine < len(e.Lines)-1 {
		e.CursorLine++
		e.clampCursor()
	}
}

// MoveLeft moves cursor left, wrapping to previous line
func (e *EditorState) MoveLeft() {
	if e.CursorCol > 0 {
		e.CursorCol--
	} else if e.CursorLine > 0 {
		e.CursorLine--
		e.CursorCol = RuneLen(e.Lines[e.CursorLine])
	}
}

// MoveRight moves cursor right, wrapping to next line
func (e *EditorState) MoveRight() {
	if e.CursorCol < RuneLen(e.Lines[e.CursorLine]) {
		e.CursorCol++
	} else if e.CursorLine < len(e.Lines)-1 {
		e.CursorLine++
		e.CursorCol = 0
	}
}

// MoveWordLeft moves cursor to previous word boundary
func (e *EditorState) MoveWordLeft() {
	if e.CursorCol == 0 {
		e.MoveLeft()
		return
	}
	e.CursorCol = wordStart([]rune(e.Lines[e.CursorLine]), e.CursorCol)
}

// MoveWordRight moves cursor to next word boundary
func (e *EditorState) MoveWordRight() {
	line := []rune(e.Lines[e.CursorLine])
	if e.CursorCol >= len(line) {
		e.MoveRight()
		return
	}
	e.CursorCol = wordEnd(line, e.CursorCol)
}

// MoveToLineStart moves cursor to start of line
func (e *EditorState) MoveToLineStart() {
	e.CursorCol = 0
}

// MoveToLineEnd moves cursor to end of line
func (e *EditorState) MoveToLineEnd() {
	e.CursorCol = RuneLen(e.Lines[e.CursorLine])
}

// MoveToStart moves cursor to start of document
func (e *EditorState) MoveToStart() {
	e.CursorLine = 0
	e.CursorCol = 0
}

// MoveToEnd moves cursor to end of document
func (e *EditorState) MoveToEnd() {
	e.CursorLine = len(e.Lines) - 1
	e.CursorCol = RuneLen(e.Lines[e.CursorLine])
}

// PageUp moves cursor up by half viewport
func (e *EditorState) PageUp() {
	e.CursorLine -= PageDelta(e.ViewportH)
	e.clampCursor()
}

// PageDown moves cursor down by half viewport
func (e *EditorState) PageDown() {
	e.CursorLine += PageDelta(e.ViewportH)
	e.clampCursor()
}

// AdjustScroll updates scroll to keep cursor visible
func (e *EditorState) AdjustScroll(viewportW, viewportH int) {
	e.ViewportW = viewportW
	e.ViewportH = viewportH

	e.ScrollY = AdjustScroll(e.CursorLine, e.ScrollY, viewportH, len(e.Lines))
	// Lines differ in length, so no line's bounds the column's scroll
	e.ScrollX = AdjustScroll(e.CursorCol, e.ScrollX, viewportW, math.MaxInt)
}

// HandleKey processes keyboard input, returns true if state changed
func (e *EditorState) HandleKey(key terminal.Key, r rune, mod terminal.Modifier) bool {
	switch key {
	case terminal.KeyUp:
		e.MoveUp()
		return true
	case terminal.KeyDown:
		e.MoveDown()
		return true
	case terminal.KeyLeft:
		if mod&terminal.ModCtrl != 0 {
			e.MoveWordLeft()
		} else {
			e.MoveLeft()
		}
		return true
	case terminal.KeyRight:
		if mod&terminal.ModCtrl != 0 {
			e.MoveWordRight()
		} else {
			e.MoveRight()
		}
		return true
	case terminal.KeyHome:
		if mod&terminal.ModCtrl != 0 {
			e.MoveToStart()
		} else {
			e.MoveToLineStart()
		}
		return true
	case terminal.KeyEnd:
		if mod&terminal.ModCtrl != 0 {
			e.MoveToEnd()
		} else {
			e.MoveToLineEnd()
		}
		return true
	case terminal.KeyPageUp:
		e.PageUp()
		return true
	case terminal.KeyPageDown:
		e.PageDown()
		return true
	case terminal.KeyEnter:
		e.InsertNewline()
		return true
	case terminal.KeyBackspace:
		if mod&terminal.ModCtrl != 0 {
			return e.DeleteWordBackward()
		}
		return e.DeleteBackward()
	case terminal.KeyDelete:
		if mod&terminal.ModCtrl != 0 {
			return e.DeleteWordForward()
		}
		return e.DeleteForward()
	case terminal.KeyCtrlA:
		e.MoveToLineStart()
		return true
	case terminal.KeyCtrlE:
		e.MoveToLineEnd()
		return true
	case terminal.KeyCtrlK:
		return e.DeleteToEndOfLine()
	case terminal.KeyCtrlU:
		return e.DeleteToStartOfLine()
	case terminal.KeyCtrlW:
		return e.DeleteWordBackward()
	case terminal.KeyRune:
		if !unicode.IsControl(r) {
			e.Insert(r)
			return true
		}
	}
	return false
}
