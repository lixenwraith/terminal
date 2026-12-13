package tui

import (
	"cmp"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// TextFieldOpts configures text field rendering
type TextFieldOpts struct {
	Placeholder string   // Shown while the text is empty
	Prefix      string   // Left prompt (e.g., "> ")
	Border      LineType // Border style, LineNone = no border
	Focused     bool     // Show cursor and accept input
	Style       TextFieldStyle
}

// DefaultTextFieldStyle returns default colors
func DefaultTextFieldStyle() TextFieldStyle {
	return TextFieldStyle{
		TextFg:        color.RGB{R: 220, G: 220, B: 220},
		TextBg:        color.RGB{R: 30, G: 30, B: 40},
		CursorFg:      color.RGB{R: 0, G: 0, B: 0},
		CursorBg:      color.RGB{R: 200, G: 200, B: 200},
		PlaceholderFg: color.RGB{R: 100, G: 100, B: 110},
		PrefixFg:      color.RGB{R: 150, G: 150, B: 180},
		BorderFg:      color.RGB{R: 80, G: 80, B: 100},
	}
}

// TextFieldStyle defines text field colors
type TextFieldStyle struct {
	TextFg        color.RGB
	TextBg        color.RGB
	CursorFg      color.RGB
	CursorBg      color.RGB
	PlaceholderFg color.RGB // the placeholder, and the marks of text out of view
	PrefixFg      color.RGB
	BorderFg      color.RGB
}

// TextField renders text field and returns content height used
func (r Region) TextField(state *TextFieldState, opts TextFieldOpts) int {
	if r.W < 3 || r.H < 1 {
		return 0
	}
	style := opts.Style
	if style == (TextFieldStyle{}) {
		style = DefaultTextFieldStyle()
	}
	used, row := 1, r.Sub(0, 0, r.W, 1)
	if opts.Border != LineNone {
		if r.H < 3 {
			return 0
		}
		r.Box(opts.Border, style.BorderFg)
		used, row = 3, r.Sub(1, 1, r.W-2, 1)
	}

	text := Style{Fg: style.TextFg, Bg: style.TextBg}
	row.run(0, 0, row.W, ' ', text)
	row.text(0, 0, opts.Prefix, Style{Fg: style.PrefixFg, Bg: style.TextBg})
	x := RuneLen(opts.Prefix) // where drawn or not, so the field scrolls at its own width
	field := row.Sub(x, 0, row.W-x, 1)
	if field.W < 1 {
		return used
	}
	muted := Style{Fg: style.PlaceholderFg, Bg: style.TextBg, Attr: terminal.AttrDim}
	field.edit(state, opts.Placeholder, opts.Focused, text, Style{Fg: style.CursorFg, Bg: style.CursorBg}, muted)
	return used
}

// edit draws state's text across the region's first row from its scroll,
// scrolled first to keep the cursor in view: each rune its Mask where set,
// the placeholder in muted where the text is empty, a '…' in muted where
// text is out of view on either side but not under the cursor, and focused,
// the cursor's cell in cur
func (r Region) edit(state *TextFieldState, placeholder string, focused bool, text, cur, muted Style) {
	if r.W < 1 {
		return
	}
	state.AdjustScroll(r.W)
	shown := state.Text[state.Scroll:]
	if len(state.Text) == 0 {
		r.run(0, 0, r.W, ' ', muted)
		r.textCut(0, 0, r.W, placeholder, muted)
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
		r.CellStyled(0, 0, '…', muted)
	}
	if end := r.W - 1; len(shown) > r.W && (at != end || !focused) {
		r.CellStyled(end, 0, '…', muted)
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
