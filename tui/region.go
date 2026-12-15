package tui

import (
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// Region represents a rectangular area within a cell buffer
// All coordinates are relative to the region's origin
type Region struct {
	Cells  []terminal.Cell
	TotalW int // Total width of the underlying cell buffer
	X, Y   int // Absolute position in cell buffer
	W, H   int // Region dimensions
}

// NewRegion creates a region referencing a cell slice with bounds
func NewRegion(cells []terminal.Cell, totalW, x, y, w, h int) Region {
	return Region{Cells: cells, TotalW: totalW, X: x, Y: y, W: w, H: h}
}

// Sub returns a nested region with coordinates relative to parent, result is clipped to parent bounds
func (r Region) Sub(x, y, w, h int) Region {
	if x < 0 {
		w += x
		x = 0
	}
	if y < 0 {
		h += y
		y = 0
	}
	w = max(min(w, r.W-x), 0)
	h = max(min(h, r.H-y), 0)
	return Region{Cells: r.Cells, TotalW: r.TotalW, X: r.X + x, Y: r.Y + y, W: w, H: h}
}

// Inset returns a region shrunk by n cells on all sides
func (r Region) Inset(n int) Region {
	return r.Sub(n, n, r.W-2*n, r.H-2*n)
}

// span returns row y's cells in columns [x0, x1), cut to the region and its
// buffer, and the column of its first cell: a run is clipped once rather than
// a cell at a time, and at clips a single cell by the same bounds
func (r Region) span(y, x0, x1 int) ([]terminal.Cell, int) {
	ay := r.Y + y // a row past the buffer's length is none of it, and cannot overflow
	if y < 0 || y >= r.H || uint(ay) > uint(len(r.Cells)) {
		return nil, x0
	}
	row := ay*r.TotalW + r.X
	x0, x1 = max(x0, 0, -r.X), min(x1, r.W, r.TotalW-r.X, len(r.Cells)-row)
	if x0 >= x1 {
		return nil, x0
	}
	return r.Cells[row+x0 : row+x1], x0
}

// at returns the cell at (x, y), nil outside the region or its buffer
func (r Region) at(x, y int) *terminal.Cell {
	if x < 0 || x >= r.W || y < 0 || y >= r.H {
		return nil
	}
	i := (r.Y+y)*r.TotalW + r.X + x
	if uint(r.X+x) >= uint(r.TotalW) || uint(i) >= uint(len(r.Cells)) {
		return nil
	}
	return &r.Cells[i]
}

// Cell sets a single cell with bounds checking. A zero bg with no Bg color
// bits in attr is none: the cell keeps its background, bits and all, so a
// base comes first (Fill, or a buffer set beforehand). Black as a background
// is CellOpaque's, Fill's, or a Style made Opaque.
func (r Region) Cell(x, y int, ch rune, fg, bg color.RGB, attr terminal.Attr) {
	if c := r.at(x, y); c != nil {
		Style{Fg: fg, Bg: bg, Attr: attr}.put(c, ch)
	}
}

// CellOpaque sets a single cell writing bg verbatim, including zero (black),
// as a base layer must
func (r Region) CellOpaque(x, y int, ch rune, fg, bg color.RGB, attr terminal.Attr) {
	if c := r.at(x, y); c != nil {
		*c = terminal.Cell{Rune: ch, Fg: fg, Bg: bg, Attrs: attr}
	}
}

// Fill fills entire region with background color.
// Opaque by definition: Fill establishes the base layer, so bg is written
// verbatim (including zero/black) rather than treated as transparent.
func (r Region) Fill(bg color.RGB) {
	r.fill(' ', Style{Bg: bg}, true)
}

// FillStyle fills the region with spaces in s, a style with no background
// keeping each cell's: a theme's Text fills the panel its widgets draw on,
// its Bar a row of that panel
func (r Region) FillStyle(s Style) {
	r.rect(' ', s)
}

// fill writes ch in s over the region: opaque, a row is written once and
// copied to the rest; transparent, each cell keeps its background
func (r Region) fill(ch rune, s Style, opaque bool) {
	var first []terminal.Cell
	for y := range r.H {
		cells, _ := r.span(y, 0, r.W)
		switch {
		case !opaque:
			for i := range cells {
				s.put(&cells[i], ch)
			}
		case first == nil:
			for i := range cells {
				cells[i] = terminal.Cell{Rune: ch, Fg: s.Fg, Bg: s.Bg, Attrs: s.Attr &^ marks}
			}
			first = cells
		default:
			copy(cells, first)
		}
	}
}

// Contains reports whether the buffer's cell (x, y) is in the region, as a
// mouse event's is in the region a widget drew
func (r Region) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// Bounds returns absolute position and dimensions
func (r Region) Bounds() (x, y, w, h int) {
	return r.X, r.Y, r.W, r.H
}
