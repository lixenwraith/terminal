package tui

import "github.com/lixenwraith/color"

// Progress draws horizontal progress bar (0.0-1.0)
func (r Region) Progress(x, y, w int, pct float64, fg, bg color.RGB) {
	r.bar(x, y, w, pct, barRunes[BarStyleBlock], Style{Fg: fg, Bg: bg}, Style{Fg: fg, Bg: bg})
}

// unit is f within [0, 1], a NaN 0
func unit(f float64) float64 {
	if !(f > 0) {
		return 0
	}
	return min(f, 1)
}

// bar draws a bar w wide from column x of row y filled to pct (0.0-1.0) in
// set's runes: full cells in fill, a partial one where half a cell or more
// is left over, and the rest empty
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
		r.CellStyled(x+full, y, set[1], fill)
		full++
	}
	r.run(x+full, y, w-full, set[2], empty)
}

// percent draws pct right-aligned and its '%' in the last of w columns
func (r Region) percent(x, y, w, pct int, st Style) {
	r.Number(x, y, w-1, pct, st)
	r.CellStyled(x+w-1, y, '%', st)
}

// ProgressV draws vertical progress bar (fills bottom-up)
func (r Region) ProgressV(x, y, h int, pct float64, fg, bg color.RGB) {
	if h <= 0 {
		return
	}
	set, st := barRunes[BarStyleBlock], Style{Fg: fg, Bg: bg}
	full := h
	if f := float64(h) * unit(pct); f < float64(h) {
		full = int(f)
	}
	for i := max(-y, 0); i < h && y+i < r.H; i++ { // the rows in the region alone
		ch := set[2]
		if h-1-i < full {
			ch = set[0]
		}
		r.CellStyled(x, y+i, ch, st)
	}
}

// Spinner draws spinner character based on frame counter
func (r Region) Spinner(x, y int, frame int, fg color.RGB) {
	r.CellStyled(x, y, SpinnerBraille.frame(frame), Style{Fg: fg})
}

// Gauge draws labeled gauge with percentage, as "[████░░░░]  75%", the
// percent left out where the width leaves the bar under a cell
func (r Region) Gauge(x, y, w int, value, total int, fg, bg color.RGB) {
	if w < 3 {
		return
	}
	var pct float64
	if total > 0 {
		pct = unit(float64(value) / float64(total))
	}
	barW := w - 7
	if barW < 1 {
		barW = w - 2
	}
	st := Style{Fg: fg, Bg: bg}
	r.CellStyled(x, y, '[', st)
	r.Progress(x+1, y, barW, pct, fg, bg)
	r.CellStyled(x+1+barW, y, ']', st)
	if barW == w-7 {
		r.percent(x+2+barW, y, 5, int(pct*100), st)
	}
}
