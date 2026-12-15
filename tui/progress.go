package tui

import "cmp"

// Progress draws a horizontal progress bar (0.0-1.0) in whole cells, the
// done part in the theme's Accent color and the rest in its Track
func (r Region) Progress(x, y, w int, pct float64, th Theme) {
	th = th.Full()
	r.bar(x, y, w, pct, [3]rune{th.Glyphs.Fill, 0, th.Glyphs.Rest}, th.Accent.colors(), th.Track)
}

// unit is f within [0, 1], a NaN 0
func unit(f float64) float64 {
	if !(f > 0) {
		return 0
	}
	return min(f, 1)
}

// bar draws a bar w wide from column x of row y filled to pct (0.0-1.0) in
// set's runes: full cells in fill and the rest empty. Where half a cell or
// more is left over it draws one cell more: the set's head, or with none a
// full one, as a half block beside a shaded track shows a gap.
func (r Region) bar(x, y, w int, pct float64, set [3]rune, fill, empty Style) {
	if w <= 0 {
		return
	}
	full := w // float64(w) can round past MaxInt, so a full bar is w itself
	if f := float64(w) * unit(pct); f < float64(w) {
		full = int(f)
	}
	r.run(x, y, full, set[0], fill)
	if full < w && float64(w)*unit(pct)-float64(full) >= 0.5 {
		r.CellStyled(x+full, y, cmp.Or(set[1], set[0]), fill)
		full++
	}
	r.run(x+full, y, w-full, set[2], empty)
}

// percent draws pct right-aligned and its '%' in the last of w columns
func (r Region) percent(x, y, w, pct int, st Style) {
	r.Number(x, y, w-1, pct, st)
	r.CellStyled(x+w-1, y, '%', st)
}

// ProgressV draws a vertical progress bar, filled from the bottom up
func (r Region) ProgressV(x, y, h int, pct float64, th Theme) {
	if h <= 0 {
		return
	}
	th = th.Full()
	full := h
	if f := float64(h) * unit(pct); f < float64(h) {
		full = int(f)
	}
	for i := max(-y, 0); i < h && y+i < r.H; i++ { // the rows in the region alone
		ch, st := th.Glyphs.Rest, th.Track
		if h-1-i < full {
			ch, st = th.Glyphs.Fill, th.Accent.colors()
		}
		r.CellStyled(x, y+i, ch, st)
	}
}

// Spinner draws the theme's spinner at its frame
func (r Region) Spinner(x, y int, frame int, th Theme) {
	th = th.Full()
	r.CellStyled(x, y, th.Glyphs.Spinner.frame(frame), th.Accent.colors())
}

// Gauge draws labeled gauge with percentage, as "[████░░░░]  75%", the
// percent left out where the width leaves the bar under a cell
func (r Region) Gauge(x, y, w int, value, total int, th Theme) {
	if w < 3 {
		return
	}
	th = th.Full()
	var pct float64
	if total > 0 {
		pct = unit(float64(value) / float64(total))
	}
	barW := w - 7
	if barW < 1 {
		barW = w - 2
	}
	r.CellStyled(x, y, '[', th.Muted)
	r.Progress(x+1, y, barW, pct, th)
	r.CellStyled(x+1+barW, y, ']', th.Muted)
	if barW == w-7 {
		r.percent(x+2+barW, y, 5, int(pct*100), th.Text.ink())
	}
}
