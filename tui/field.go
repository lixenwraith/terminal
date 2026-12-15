package tui

import (
	"github.com/lixenwraith/terminal"
)

// Focus is a focus ring over a form's controls, numbered 0 to Len-1
type Focus struct {
	Index, Len int
}

// HandleKey moves focus on Tab and Shift+Tab, wrapping, and reports whether
// it moved
func (f *Focus) HandleKey(key terminal.Key, mod terminal.Modifier) bool {
	if f.Len < 1 {
		return false
	}
	switch {
	case key == terminal.KeyTab && mod&terminal.ModShift == 0:
		f.Index = (f.Index + 1) % f.Len
	case key == terminal.KeyTab || key == terminal.KeyBacktab:
		f.Index = (f.Index - 1 + f.Len) % f.Len
	default:
		return false
	}
	return true
}

// Field labels one form row
type Field struct {
	Label    string
	Required bool
	Help     string // shown under the field while it has focus
	Error    string // shown under the field, in place of Help
}

// Field draws a form row at y: the focus mark, the label labelW wide with the
// required mark, and under it the error, or while focused the help, wrapped.
// The label leaves the value half the row; labelW 0 stacks the label above
// the value, indented. It returns the value's region, for a TextInput, Radio
// or Toggle, and the rows it used.
func (r Region) Field(y, labelW int, f Field, focused bool, th Theme) (Region, int) {
	th = th.Full()
	label := th.Muted
	if focused {
		label = th.Text
		r.CellStyled(0, y, th.Glyphs.Focus, th.Accent)
	}
	x, rows := 4, 2 // stacked: the label's own row, the value under it
	if labelW > 0 {
		labelW = min(labelW, max(1, (r.W-3)/2))
		x, rows = 2+labelW+1, 1
	} else {
		labelW = r.W - 2
	}
	nameW := labelW
	if f.Required {
		nameW = labelW - 2
		r.run(2+min(RuneLen(f.Label), max(nameW, 0))+1, y, 1, th.Glyphs.Required, th.Accent)
	}
	r.textCut(2, y, nameW, f.Label, label, th.Glyphs.Cut)
	value := r.Sub(x, y+rows-1, r.W-x, 1)

	note, style := f.Error, th.Error
	if note == "" && focused {
		note, style = f.Help, th.Muted
	}
	if note == "" {
		return value, rows
	}
	n := 0
	for l := range wrapLines(note, r.W-x) {
		r.text(x, y+rows+n, l, style)
		n++
	}
	return value, rows + n
}

// TextInput draws state's text on r's first row, or, empty, the placeholder
// muted: a default shows what an empty value means. Focused, it draws on the
// Input background with the cursor, scrolling to keep the cursor in view; a
// muted cut mark stands for text out of view.
func (r Region) TextInput(state *TextFieldState, placeholder string, focused bool, th Theme) {
	if r.W < 1 || r.H < 1 {
		return
	}
	th = th.Full()
	var bg Style
	if focused {
		bg = th.Input
	}
	r.Sub(0, 0, r.W, 1).edit(state, placeholder, focused, th.On(bg), th.Cursor, th.Faint(th.Muted, bg), th.Glyphs.Cut)
}

// Group draws a foldable group's header at y: the focus mark, the Folded or
// Unfolded glyph and the title, and while folded, a muted summary of what
// it holds
func (r Region) Group(y int, title, summary string, open, focused bool, th Theme) {
	th = th.Full()
	mark, style := th.Glyphs.Folded, th.Muted
	if open {
		mark = th.Glyphs.Unfolded
	}
	if focused {
		style = th.Text
		r.CellStyled(0, y, th.Glyphs.Focus, th.Accent)
	}
	r.CellStyled(2, y, mark, style)
	r.CellStyled(3, y, ' ', style)
	r.text(4, y, title, style)
	if !open && summary != "" {
		x := 2 + 2 + RuneLen(title) + 2
		r.textCut(x, y, r.W-x, summary, th.Muted, th.Glyphs.Cut)
	}
}
