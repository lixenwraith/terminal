package tui

import (
	"cmp"

	"github.com/lixenwraith/terminal"
)

// TableOpts configures table rendering
type TableOpts struct {
	ColWidths    []int   // Fixed widths per column, 0 = auto
	ColAligns    []Align // Alignment per column, default AlignLeft
	HeaderStyle  Style
	RowStyle     Style
	AltRowStyle  Style    // Alternating row style, zero = same as RowStyle
	ColSeparator rune     // Between columns, 0 = space
	RowSeparator LineType // Between rows, LineNone = no separator
}

// DefaultTableOpts returns sensible defaults
func DefaultTableOpts() TableOpts {
	return TableOpts{
		HeaderStyle:  Style{Attr: terminal.AttrBold},
		ColSeparator: ' ',
		RowSeparator: LineNone,
	}
}

// CalculateColumnWidths computes column widths for the data that fit within
// availableW, respecting fixed widths in opts; Table's are these for the rows
// it draws
func CalculateColumnWidths(availableW int, headers []string, rows [][]string, opts TableOpts) []int {
	if len(headers) == 0 {
		return nil
	}
	return columnWidths(make([]int, len(headers)), availableW, headers, rows, opts)
}

// columnWidths fills widths, one per header, with each column's widest cell
// or its fixed width, scaled down together where they do not fit
func columnWidths(widths []int, availableW int, headers []string, rows [][]string, opts TableOpts) []int {
	cols := len(headers)
	for i, h := range headers {
		widths[i] = RuneLen(h)
	}
	for _, row := range rows {
		for i := 0; i < cols && i < len(row); i++ {
			widths[i] = max(widths[i], RuneLen(row[i]))
		}
	}
	for i := 0; i < cols && i < len(opts.ColWidths); i++ {
		if opts.ColWidths[i] > 0 {
			widths[i] = opts.ColWidths[i]
		}
	}

	// A column apart from the next by one separator
	content := 0
	for _, w := range widths {
		content += w
	}
	if content+cols-1 > availableW && availableW > cols {
		scale := float64(availableW-(cols-1)) / float64(content)
		for i := range widths {
			widths[i] = max(int(float64(widths[i])*scale), 1)
		}
	}
	return widths
}

// Table renders a table with headers and rows, as many as fit, its columns
// as wide as the rows it draws need
func (r Region) Table(headers []string, rows [][]string, opts TableOpts) {
	if r.H < 1 || r.W < 1 || len(headers) == 0 {
		return
	}
	var buf [16]int
	widths := buf[:0]
	if len(headers) > len(buf) {
		widths = make([]int, len(headers))
	}
	shown := max(r.H-1-boolToInt(opts.RowSeparator != LineNone), 0)
	rows = rows[:min(len(rows), shown)]
	widths = columnWidths(widths[:len(headers)], r.W, headers, rows, opts)
	sep := cmp.Or(opts.ColSeparator, ' ')

	y := 0
	r.tableRow(y, headers, widths, opts.ColAligns, sep, opts.HeaderStyle)
	y++
	if opts.RowSeparator != LineNone && y < r.H {
		rule := Style{Fg: opts.HeaderStyle.Fg, Attr: opts.HeaderStyle.Attr & terminal.AttrFgColor}
		r.run(0, y, r.W, opts.RowSeparator.runes()[boxH], rule)
		y++
	}
	for i, row := range rows {
		if y >= r.H {
			break
		}
		style := opts.RowStyle
		if !opts.AltRowStyle.IsZero() && i%2 == 1 {
			style = opts.AltRowStyle
		}
		r.tableRow(y, row, widths, opts.ColAligns, sep, style)
		y++
	}
}

// tableRow draws a row's cells in their columns, the row's background across
// the region first so alternate rows band evenly; a zero style.Bg inherits
// the one beneath
func (r Region) tableRow(y int, cells []string, widths []int, aligns []Align, sep rune, style Style) {
	r.run(0, y, r.W, ' ', style.colors())
	x := 0
	for i, w := range widths {
		if x >= r.W {
			break
		}
		text, align := "", AlignLeft
		if i < len(cells) {
			text = cells[i]
		}
		if i < len(aligns) {
			align = aligns[i]
		}
		r.TextFit(x, y, w, text, align, style)
		x += w
		if i < len(widths)-1 && x < r.W {
			r.CellStyled(x, y, sep, style.dim())
			x++
		}
	}
}
