package tui

import "cmp"

// TextFieldOpts configures text field rendering
type TextFieldOpts struct {
	Placeholder string   // Shown while the text is empty
	Prefix      string   // Left prompt (e.g., "> ")
	Border      LineType // LineNone, no border
	Focused     bool     // Show cursor and accept input
	Theme       Theme
}

// TextField renders a text field on its theme's Input, the prefix in its
// Accent, the border in its Focus while focused, and returns the content
// height used
func (r Region) TextField(state *TextFieldState, opts TextFieldOpts) int {
	if r.W < 3 || r.H < 1 {
		return 0
	}
	th := opts.Theme.Full()
	used, row := 1, r.Sub(0, 0, r.W, 1)
	if opts.Border != LineNone {
		if r.H < 3 {
			return 0
		}
		border := th.Border
		if opts.Focused {
			border = th.Focus
		}
		r.BoxStyle(opts.Border, border)
		used, row = 3, r.Sub(1, 1, r.W-2, 1)
	}

	text := th.On(th.Input)
	row.run(0, 0, row.W, ' ', text)
	row.text(0, 0, opts.Prefix, th.Ink(th.Accent.colors(), th.Input))
	x := RuneLen(opts.Prefix) // where drawn or not, so the field scrolls at its own width
	field := row.Sub(x, 0, row.W-x, 1)
	if field.W < 1 {
		return used
	}
	field.edit(state, opts.Placeholder, opts.Focused, text, th.Cursor, th.Faint(th.Muted, th.Input), th.Glyphs.Cut)
	return used
}

// edit draws state's text across the region's first row from its scroll,
// scrolled first to keep the cursor in view: each rune its Mask where set,
// the placeholder in muted where the text is empty, cut in muted where text
// is out of view on either side but not under the cursor, and focused, the
// cursor's cell in cur
func (r Region) edit(state *TextFieldState, placeholder string, focused bool, text, cur, muted Style, cut rune) {
	if r.W < 1 {
		return
	}
	state.AdjustScroll(r.W)
	shown := state.Text[state.Scroll:]
	if len(state.Text) == 0 {
		r.run(0, 0, r.W, ' ', muted)
		r.textCut(0, 0, r.W, placeholder, muted, cut)
	} else {
		cells, at := r.span(0, 0, r.W)
		for i := range cells {
			ch := ' '
			if x := at + i; x < len(shown) {
				ch = cmp.Or(state.Mask, shown[x])
			}
			text.put(&cells[i], ch)
		}
	}
	at := state.Cursor - state.Scroll
	if state.Scroll > 0 && (at != 0 || !focused) {
		r.CellStyled(0, 0, cut, muted)
	}
	if end := r.W - 1; len(shown) > r.W && (at != end || !focused) {
		r.CellStyled(end, 0, cut, muted)
	}
	if focused {
		r.cursor(at, 0, cur)
	}
}

// cursor restyles the cell at (x, y) in cur, keeping its rune
func (r Region) cursor(x, y int, cur Style) {
	if c := r.at(x, y); c != nil {
		cur.put(c, c.Rune)
	}
}
