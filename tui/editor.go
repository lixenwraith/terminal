package tui

// EditorOpts configures editor rendering
type EditorOpts struct {
	LineNumbers  bool
	LineNumWidth int      // 0 = auto-size
	Border       LineType // LineNone, no border
	Focused      bool
	Theme        Theme
}

// Editor renders a multi-line editor in its theme's Text, the cursor's line
// on its Input while focused, and returns the content height used
func (r Region) Editor(state *EditorState, opts EditorOpts) int {
	if r.W < 3 || r.H < 1 {
		return 0
	}
	th := opts.Theme.Full()

	content := r
	if opts.Border != LineNone {
		if r.H < 3 {
			return 0
		}
		border := th.Border
		if opts.Focused {
			border = th.Focus
		}
		r.BoxStyle(opts.Border, border.On(th.Text))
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

	num, rule := th.Muted.On(th.Text), th.Border.On(th.Text)
	for y := range text.H {
		line := state.ScrollY + y
		if gutterW > 0 {
			if line < len(state.Lines) {
				gutter.Number(0, y, gutterW-1, line+1, num)
			} else {
				gutter.run(0, y, gutterW-1, ' ', num)
			}
			gutter.CellStyled(gutterW-1, y, th.Glyphs.Line.runes()[boxV], rule)
		}

		st, mark := th.Text, th.Muted.dim().On(th.Text)
		if line == state.CursorLine && opts.Focused {
			st, mark = th.On(th.Input), th.Ink(th.Muted.dim(), th.Input)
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
			edge(0, th.Glyphs.Left)
		}
		if len(shown) < len(rest) {
			edge(text.W-1, th.Glyphs.Right)
		}
		if y == 0 && state.ScrollY > 0 {
			edge(text.W-1, th.Glyphs.Up)
		}
		if y == text.H-1 && state.ScrollY+text.H < len(state.Lines) {
			edge(text.W-1, th.Glyphs.Down)
		}
		if here {
			text.cursor(at, y, th.Cursor)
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
