package tui

import (
	"math"
	"strconv"
	"unicode/utf8"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// boolToInt converts boolean to integer (0 or 1)
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// past is the column n after x, saturated so a huge n reaches past any region
func past(x, n int) int {
	if n <= 0 {
		return x
	}
	if e := x + n; e > x {
		return e
	}
	return math.MaxInt
}

// run draws n cells of ch in s from column x of row y
func (r Region) run(x, y, n int, ch rune, s Style) {
	cells, _ := r.span(y, x, past(x, n))
	for i := range cells {
		s.put(&cells[i], ch)
	}
}

// rect draws ch in s over the whole region, a transparent s keeping each
// cell's background
func (r Region) rect(ch rune, s Style) {
	r.fill(ch, s, s.hasBg())
}

// text draws s from column x of row y, cut at the region's edge, and returns
// the column after it, or where s was cut: no more of s is read than shows
func (r Region) text(x, y int, s string, st Style) int {
	cells, at := r.span(y, x, r.W)
	for _, ch := range s {
		i := x - at
		if i >= len(cells) {
			break
		}
		if i >= 0 {
			st.put(&cells[i], ch)
		}
		x++
	}
	return x
}

// textCut draws s from column x of row y within w columns, its last rune
// shown as cut where s is longer, as Truncate cuts it with '…', and returns
// the column after what it drew
func (r Region) textCut(x, y, w int, s string, st Style, cut rune) int {
	end := past(x, w)
	cells, at := r.span(y, x, end)
	for k, ch := range s {
		if x >= end {
			break
		}
		if x == end-1 {
			if _, n := utf8.DecodeRuneInString(s[k:]); k+n < len(s) {
				ch = cut
			}
		}
		if i := x - at; i >= 0 && i < len(cells) {
			st.put(&cells[i], ch)
		}
		x++
	}
	return x
}

// Number renders n right-aligned in the w columns from x, spaces before it,
// without building a string: a line number, a size, a count
func (r Region) Number(x, y, w, n int, st Style) {
	var buf [20]byte
	d := strconv.AppendInt(buf[:0], int64(n), 10)
	cells, at := r.span(y, x, past(x, w))
	for i := range cells {
		// Too wide, its leading digits show, cut with '…' as text is
		ch, k := ' ', at+i-x-max(w-len(d), 0)
		switch {
		case len(d) > w && k == w-1:
			ch = '…'
		case k >= 0:
			ch = rune(d[k])
		}
		st.put(&cells[i], ch)
	}
}

// Text renders text at position, truncates at region edge
func (r Region) Text(x, y int, s string, fg, bg color.RGB, attr terminal.Attr) {
	r.text(x, y, s, Style{Fg: fg, Bg: bg, Attr: attr})
}

// TextStyled renders text using Style struct
func (r Region) TextStyled(x, y int, s string, style Style) {
	r.text(x, y, s, style)
}

// CellStyled sets a single cell in style, transparent where Cell is
func (r Region) CellStyled(x, y int, ch rune, style Style) {
	if c := r.at(x, y); c != nil {
		style.put(c, ch)
	}
}

// Align specifies text alignment within a column
type Align uint8

const (
	AlignLeft Align = iota
	AlignRight
	AlignCenter
)

// alignShift is each Align's share of a column's spare cells before its
// text, in halves
var alignShift = [...]int{AlignLeft: 0, AlignRight: 2, AlignCenter: 1}

// TextFit renders s in the w columns from x, aligned in them where it is
// shorter, and where it is longer cut with '…' as Truncate cuts it, without
// building a string; it returns the column after what it drew
func (r Region) TextFit(x, y, w int, s string, a Align, style Style) int {
	return r.textFit(x, y, w, s, a, style, '…')
}

// textFit is TextFit with the cut's rune, a theme's for its widgets
func (r Region) textFit(x, y, w int, s string, a Align, style Style, cut rune) int {
	if a == AlignLeft {
		return r.textCut(x, y, w, s, style, cut)
	}
	n := 0 // s's width, counted no further than w
	for range s {
		if n == w {
			break
		}
		n++
	}
	if spare := w - n; int(a) < len(alignShift) {
		x += spare/2*alignShift[a] + spare%2*alignShift[a]/2 // spare*shift/2, as wide as w can be
	}
	return r.textCut(x, y, n, s, style, cut)
}

// Spans renders spans one after another from x, each in its own style, cut at
// the region's edge, and returns the column after the last
func (r Region) Spans(x, y int, spans []Span) int {
	for _, s := range spans {
		r.text(x, y, s.Text, s.Style)
		x += RuneLen(s.Text)
	}
	return x
}

// TextRight renders text right-aligned on row
func (r Region) TextRight(y int, s string, fg, bg color.RGB, attr terminal.Attr) {
	r.text(r.W-RuneLen(s), y, s, Style{Fg: fg, Bg: bg, Attr: attr})
}

// TextCenter renders text centered on row
func (r Region) TextCenter(y int, s string, fg, bg color.RGB, attr terminal.Attr) {
	r.text((r.W-RuneLen(s))/2, y, s, Style{Fg: fg, Bg: bg, Attr: attr})
}

// TextBlock renders wrapped text within region bounds, returns number of lines rendered
func (r Region) TextBlock(x, y int, text string, fg, bg color.RGB, attr terminal.Attr) int {
	return r.TextBlockStyled(x, y, text, Style{Fg: fg, Bg: bg, Attr: attr})
}

// TextBlockStyled renders wrapped text using Style struct, returns number of lines rendered
func (r Region) TextBlockStyled(x, y int, text string, style Style) int {
	if x >= r.W || y >= r.H || text == "" {
		return 0
	}
	n := 0
	for line := range wrapLines(text, r.W-x) {
		if y+n >= r.H {
			break
		}
		r.text(x, y+n, line, style)
		n++
	}
	return n
}
