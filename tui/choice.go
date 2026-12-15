package tui

import "github.com/lixenwraith/terminal"

// Radio draws options as radio buttons in a row at (x, y): the chosen one
// with the On glyph in the accent style, the rest with Off, muted ("○ raw
// ● txt  ○ json"); chosen -1 marks none. Where the row does not fit, it shows
// the options around the chosen one, a muted cut mark where others are hidden.
// It returns the columns it drew.
func (r Region) Radio(x, y int, options []string, chosen int, th Theme) int {
	th = th.Full()
	width := func(lo, hi int) int { // the window [lo, hi), its cut marks included
		w := -2
		for _, o := range options[lo:hi] {
			w += RuneLen(o) + 4
		}
		return w + 2*min(lo, 1) + 3*min(len(options)-hi, 1)
	}
	lo, hi := 0, len(options)
	if width(lo, hi) > r.W-x && hi > 0 {
		lo = max(0, min(chosen, hi-1))
		hi = lo + 1
		for grown := true; grown; {
			grown = false
			if hi < len(options) && width(lo, hi+1) <= r.W-x {
				hi, grown = hi+1, true
			}
			if lo > 0 && width(lo-1, hi) <= r.W-x {
				lo, grown = lo-1, true
			}
		}
	}
	start := x
	if lo > 0 {
		r.CellStyled(x, y, th.Glyphs.Cut, th.Muted)
		x += 2
	}
	for i := lo; i < hi; i++ {
		mark, style := th.Glyphs.Off, th.Muted
		if i == chosen {
			mark, style = th.Glyphs.On, th.Accent
		}
		r.glyphText(x, y, r.W-x, mark, options[i], style, th.Glyphs.Cut)
		x += RuneLen(options[i]) + 4
	}
	if hi < len(options) {
		r.CellStyled(x, y, th.Glyphs.Cut, th.Muted)
		x += 3
	}
	return max(0, min(x-2, r.W)-start)
}

// glyphText draws g, a space and s from column x of row y within w columns,
// cut as Truncate would cut the three
func (r Region) glyphText(x, y, w int, g rune, s string, st Style, cut rune) {
	if w < 3 && w < 2+RuneLen(s) {
		if w == 2 {
			r.CellStyled(x, y, g, st)
			x++
		}
		if w > 0 {
			r.CellStyled(x, y, cut, st)
		}
		return
	}
	r.CellStyled(x, y, g, st)
	r.CellStyled(x+1, y, ' ', st)
	r.textCut(x+2, y, w-2, s, st, cut)
}

// StepChoice moves a choice among n options on Left or Right (h, l),
// stopping at either end, and reports whether it moved
func StepChoice(key terminal.Key, r rune, chosen, n int) (int, bool) {
	switch {
	case (key == terminal.KeyLeft || key == terminal.KeyRune && r == 'h') && chosen > 0:
		return chosen - 1, true
	case (key == terminal.KeyRight || key == terminal.KeyRune && r == 'l') && chosen < n-1:
		return chosen + 1, true
	}
	return chosen, false
}

// Toggle draws a switch at (x, y): the On glyph and "on" in the accent
// style, or the Off glyph and "off" muted, and returns the columns it drew
func (r Region) Toggle(x, y int, on bool, th Theme) int {
	th = th.Full()
	mark, label, style := th.Glyphs.Off, " off", th.Muted
	if on {
		mark, label, style = th.Glyphs.On, " on", th.Accent
	}
	r.CellStyled(x, y, mark, style)
	r.text(x+1, y, label, style)
	return 1 + RuneLen(label)
}
