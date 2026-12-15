package tui

import (
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// LineType is a box-drawing line. LineNone, its zero, draws spaces; a widget
// that is always framed takes it as its theme's line, one that need not be
// as no frame.
type LineType uint8

const (
	LineNone    LineType = iota // spaces
	LineSingle                  // ┌─┐│└┘
	LineDouble                  // ╔═╗║╚╝
	LineRounded                 // ╭─╮│╰╯
	LineHeavy                   // ┏━┓┃┗┛
	LineASCII                   // +-+|++, for a terminal outside UTF-8
	LineDashed                  // ╭╌╮╎╰╯
)

// lineRunes are each LineType's runes by the arms that meet in a cell: up 1,
// right 2, down 4, left 8, so corners, tees and crossings all join
var lineRunes = [...][16]rune{
	LineNone:    runes16("                "),
	LineSingle:  runes16(" │─└││┌├─┘─┴┐┤┬┼"),
	LineDouble:  runes16(" ║═╚║║╔╠═╝═╩╗╣╦╬"),
	LineRounded: runes16(" │─╰││╭├─╯─┴╮┤┬┼"),
	LineHeavy:   runes16(" ┃━┗┃┃┏┣━┛━┻┓┫┳╋"),
	LineASCII:   runes16(" |-+||++-+-+++++"),
	LineDashed:  runes16(" ╎╌╰╎╎╭├╌╯╌┴╮┤┬┼"),
}

func runes16(s string) (r [16]rune) {
	copy(r[:], []rune(s))
	return r
}

const (
	boxTL = 6  // top-left
	boxH  = 10 // horizontal
	boxTR = 12 // top-right
	boxV  = 5  // vertical
	boxBL = 3  // bottom-left
	boxBR = 9  // bottom-right
)

// runes returns the line's runes by arms; an unknown type draws single
func (l LineType) runes() *[16]rune {
	if int(l) >= len(lineRunes) {
		l = LineSingle
	}
	return &lineRunes[l]
}

// --- Box Rendering ---

// Box draws border around region edge
func (r Region) Box(line LineType, fg color.RGB) {
	r.BoxClipped(line, Style{Fg: fg}, r.H, 0)
}

// BoxStyle draws a border around the region's edge in a theme's style
func (r Region) BoxStyle(line LineType, s Style) {
	r.BoxClipped(line, s, r.H, 0)
}

// BoxClipped draws the visible slice of a box whose logical height is totalH,
// with off rows scrolled past its top edge. Rows outside the box are skipped,
// so a partially visible box keeps its sides and grows no false edges.
func (r Region) BoxClipped(line LineType, s Style, totalH, off int) {
	if r.W < 2 || r.H < 1 || totalH < 2 {
		return
	}
	chars := line.runes()
	for y := range r.H {
		left, right := chars[boxV], chars[boxV]
		switch c := off + y; {
		case c < 0 || c >= totalH:
			continue
		case c == 0:
			left, right = chars[boxTL], chars[boxTR]
			r.run(1, y, r.W-2, chars[boxH], s)
		case c == totalH-1:
			left, right = chars[boxBL], chars[boxBR]
			r.run(1, y, r.W-2, chars[boxH], s)
		}
		r.CellStyled(0, y, left, s)
		r.CellStyled(r.W-1, y, right, s)
	}
}

// BoxFilled fills the region with s's background and draws the border on it
func (r Region) BoxFilled(line LineType, s Style) {
	r.rect(' ', s)
	r.BoxStyle(line, s)
}

// or is l, or def where l is LineNone
func (l LineType) or(def LineType) LineType {
	if l == LineNone {
		return def
	}
	return l
}

// Shadow shades in s the cells box casts on r, a cell down and right of it,
// each keeping its rune; under the box too, which shows it where the box's
// background is transparent. Call it before the box is drawn.
func (r Region) Shadow(box Region, s Style) {
	r = r.Sub(box.X-r.X+1, box.Y-r.Y+1, box.W, box.H)
	for y := range r.H {
		cells, _ := r.span(y, 0, r.W)
		for i := range cells {
			s.put(&cells[i], cells[i].Rune)
		}
	}
}

// --- Line rendering ---

// HLine draws horizontal line across region width at row y
func (r Region) HLine(y int, line LineType, s Style) {
	r.run(0, y, r.W, line.runes()[boxH], s)
}

// VLine draws vertical line across region height at column x
func (r Region) VLine(x int, line LineType, s Style) {
	ch := line.runes()[boxV]
	for y := range r.H {
		r.CellStyled(x, y, ch, s)
	}
}

// Divider draws a horizontal line with an optional centered label, bold
func (r Region) Divider(y int, label string, line LineType, s Style) {
	r.HLine(y, line, s)
	if label != "" && r.W > 4 {
		s.Attr |= terminal.AttrBold
		r.title((r.W-min(RuneLen(label)+2, r.W-2))/2, y, r.W-2, label, s, '…')
	}
}

// title draws " s " from column x of row y within w columns, s cut to fit
// between its spaces, as a title or a hint on a border, and returns the
// column after it
func (r Region) title(x, y, w int, s string, st Style, cut rune) int {
	if w < 2 {
		return x
	}
	if w == 2 && s != "" { // no rune of it fits between the pads
		r.CellStyled(x, y, ' ', st)
		r.CellStyled(x+1, y, cut, st)
		return x + 2
	}
	r.CellStyled(x, y, ' ', st)
	x = r.textCut(x+1, y, w-2, s, st, cut)
	r.CellStyled(x, y, ' ', st)
	return x + 1
}

// --- Themed frames, rules and wires ---

// Frame fills the region with the theme's text style and draws its border
// in Glyphs.Line, the title on the top edge, and returns the inside with a
// column of padding each side. Callers size it to its content, with Center.
func (r Region) Frame(title string, th Theme) Region {
	th = th.Full()
	r.FillStyle(th.Text)
	r.BoxStyle(th.Glyphs.Line, th.Border)
	if title != "" && r.W > 6 {
		r.title(2, 0, r.W-4, title, th.Accent, th.Glyphs.Cut)
	}
	return r.Sub(2, 1, r.W-4, r.H-2)
}

// Rule draws a line across row y, the title at its third column and the
// hint muted at its end. The title keeps its room: the hint is dropped where
// both do not fit.
func (r Region) Rule(y int, title, hint string, th Theme) {
	th = th.Full()
	r.run(0, y, r.W, th.Glyphs.Line.runes()[boxH], th.Border)
	titleW := 0
	if title != "" && r.W > 6 {
		titleW = r.title(2, y, r.W-4, title, th.Text, th.Glyphs.Cut) - 2
	}
	if hint != "" && titleW+RuneLen(hint)+6 <= r.W {
		r.title(r.W-RuneLen(hint)-3, y, r.W, hint, th.Muted, th.Glyphs.Cut)
	}
}

// Wires are lines on a grid, each cell holding the arms that meet there: up
// 1, right 2, down 4, left 8. Wherever lines branch or cross, the cell draws
// the junction, whatever order they were laid in.
type Wires struct {
	W    int
	Arms []uint8
}

// NewWires creates an empty grid w by h
func NewWires(w, h int) Wires {
	return Wires{W: w, Arms: make([]uint8, max(0, w*h))}
}

// H lays a wire along row y between columns x0 and x1
func (g Wires) H(y, x0, x1 int) {
	for x := min(x0, x1); x < max(x0, x1); x++ {
		g.arm(x, y, 2)
		g.arm(x+1, y, 8)
	}
}

// V lays a wire down column x between rows y0 and y1
func (g Wires) V(x, y0, y1 int) {
	for y := min(y0, y1); y < max(y0, y1); y++ {
		g.arm(x, y, 4)
		g.arm(x, y+1, 1)
	}
}

// arm adds an arm to a cell; one off the grid is dropped
func (g Wires) arm(x, y int, a uint8) {
	if i := y*g.W + x; x >= 0 && x < g.W && y >= 0 && i < len(g.Arms) {
		g.Arms[i] |= a
	}
}

// DrawWires draws every cell of the grid that has arms, in the line type
func (r Region) DrawWires(g Wires, line LineType, s Style) {
	if g.W <= 0 {
		return
	}
	chars := line.runes()
	for i := 0; i < len(g.Arms); i++ {
		for i < len(g.Arms) && g.Arms[i] == 0 { // a grid is mostly empty
			i++
		}
		if i == len(g.Arms) {
			break
		}
		if c := r.at(i%g.W, i/g.W); c != nil {
			s.put(c, chars[g.Arms[i]&15])
		}
	}
}
