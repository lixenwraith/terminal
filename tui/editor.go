package tui

import (
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// EditorOpts configures editor rendering
type EditorOpts struct {
	LineNumbers  bool
	LineNumWidth int // 0 = auto-size
	Border       LineType
	Focused      bool
	Style        EditorStyle
}

// EditorStyle defines editor colors
type EditorStyle struct {
	TextFg        color.RGB
	TextBg        color.RGB
	CursorFg      color.RGB
	CursorBg      color.RGB
	LineNumFg     color.RGB
	LineNumBg     color.RGB
	CurrentLineBg color.RGB
	BorderFg      color.RGB
}

// DefaultEditorStyle returns default colors
func DefaultEditorStyle() EditorStyle {
	return EditorStyle{
		TextFg:        color.RGB{R: 220, G: 220, B: 220},
		TextBg:        color.RGB{R: 25, G: 25, B: 35},
		CursorFg:      color.RGB{R: 0, G: 0, B: 0},
		CursorBg:      color.RGB{R: 200, G: 200, B: 200},
		LineNumFg:     color.RGB{R: 100, G: 100, B: 120},
		LineNumBg:     color.RGB{R: 30, G: 30, B: 40},
		CurrentLineBg: color.RGB{R: 35, G: 35, B: 50},
		BorderFg:      color.RGB{R: 80, G: 80, B: 100},
	}
}

// Editor renders multi-line editor and returns content height used
func (r Region) Editor(state *EditorState, opts EditorOpts) int {
	if r.W < 3 || r.H < 1 {
		return 0
	}
	style := opts.Style
	if style == (EditorStyle{}) {
		style = DefaultEditorStyle()
	}

	content := r
	if opts.Border != LineNone {
		if r.H < 3 {
			return 0
		}
		r.Box(opts.Border, style.BorderFg)
		content = r.Inset(1)
	}

	gutterW := 0
	if opts.LineNumbers {
		gutterW = opts.LineNumWidth
		if gutterW == 0 {
			gutterW = digits(len(state.Lines)) + 1
		}
	}
	gutter := content.Sub(0, 0, gutterW, content.H)
	text := content.Sub(gutterW, 0, content.W-gutterW, content.H)
	if text.W < 1 || text.H < 1 {
		return 0
	}
	state.AdjustScroll(text.W, text.H)

	num := Style{Fg: style.LineNumFg, Bg: style.LineNumBg}
	mark := Style{Fg: style.LineNumFg, Attr: terminal.AttrDim}
	for y := range text.H {
		line := state.ScrollY + y
		if gutterW > 0 {
			if line < len(state.Lines) {
				gutter.Number(0, y, gutterW-1, line+1, num)
			} else {
				gutter.run(0, y, gutterW-1, ' ', num)
			}
			gutter.CellStyled(gutterW-1, y, '│', Style{Fg: num.Fg, Bg: num.Bg, Attr: terminal.AttrDim})
		}

		st := Style{Fg: style.TextFg, Bg: style.TextBg}
		if line == state.CursorLine && opts.Focused {
			st.Bg = style.CurrentLineBg
		}
		if line >= len(state.Lines) {
			text.run(0, y, text.W, ' ', st)
			continue
		}
		// No rune right of the view is read, however long the line
		s := state.Lines[line]
		rest := s[skipRunes(s, state.ScrollX):]
		shown := rest[:skipRunes(rest, text.W)]
		x := text.text(0, y, shown, st)
		text.run(x, y, text.W-x, ' ', st)

		// Marks of text out of view, never under the cursor, which is drawn last
		at, here := state.CursorCol-state.ScrollX, opts.Focused && line == state.CursorLine
		edge := func(x int, ch rune) {
			if !here || at != x {
				text.CellStyled(x, y, ch, mark)
			}
		}
		if state.ScrollX > 0 && s != "" {
			edge(0, '◀')
		}
		if len(shown) < len(rest) {
			edge(text.W-1, '▶')
		}
		if y == 0 && state.ScrollY > 0 {
			edge(text.W-1, '▲')
		}
		if y == text.H-1 && state.ScrollY+text.H < len(state.Lines) {
			edge(text.W-1, '▼')
		}
		if here {
			text.cursor(at, y, Style{Fg: style.CursorFg, Bg: style.CursorBg})
		}
	}

	if opts.Border != LineNone {
		return r.H
	}
	return text.H
}

// digits is the number of decimal digits in n
func digits(n int) int {
	d := 1
	for ; n >= 10; n /= 10 {
		d++
	}
	return d
}
