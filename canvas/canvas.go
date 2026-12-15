// Package canvas draws below the size of a cell: a canvas of half blocks, two
// pixels a cell; one of braille, eight dots a cell; and a layer of light that
// adds up and burns toward white. Each is sized in cells, drawn on in its own
// units and put on a tui.Region from the region's corner, clipped to it.
package canvas

import (
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/tui"
)

// row is the first n cells of row y of r, fewer where r or its buffer ends
// sooner, none where the row is outside either
func row(r tui.Region, y, n int) []terminal.Cell {
	n = min(n, r.W, r.TotalW-r.X)
	at := (r.Y+y)*r.TotalW + r.X
	if y < 0 || y >= r.H || n <= 0 || r.X < 0 || at < 0 || at+n > len(r.Cells) {
		return nil
	}
	return r.Cells[at : at+n]
}

// Pixels is a canvas of half blocks: two pixels a cell, one above the other,
// each a color of its own. The zero Pixels is empty until Fit sizes it.
type Pixels struct {
	W, H int         // in pixels: a cell wide, half a cell high
	P    []color.RGB // row by row, the pixel at x, y is P[y*W+x]
}

// Fit sizes the canvas to w by h cells. A canvas of that size keeps its
// pixels; any other is made anew, black.
func (p *Pixels) Fit(w, h int) {
	if w, h = max(w, 0), max(h, 0); p.W != w || p.H != h*2 {
		*p = Pixels{W: w, H: h * 2, P: make([]color.RGB, w*h*2)}
	}
}

// in reports whether the canvas holds the pixel at x, y
func (p *Pixels) in(x, y int) bool {
	return x >= 0 && y >= 0 && x < p.W && y < p.H
}

// Set colors one pixel; one outside the canvas is dropped, here and in
// every draw on it
func (p *Pixels) Set(x, y int, c color.RGB) {
	if p.in(x, y) {
		p.P[y*p.W+x] = c
	}
}

// Get is a pixel's color, black outside the canvas
func (p *Pixels) Get(x, y int) color.RGB {
	if p.in(x, y) {
		return p.P[y*p.W+x]
	}
	return color.RGB{}
}

// Add brightens a pixel by c, each channel stopping at full
func (p *Pixels) Add(x, y int, c color.RGB) {
	if p.in(x, y) {
		p.P[y*p.W+x] = color.Add(p.P[y*p.W+x], c, 1)
	}
}

// Mix moves a pixel toward c by a: 0 keeps it, 1 replaces it
func (p *Pixels) Mix(x, y int, c color.RGB, a float64) {
	if p.in(x, y) {
		p.P[y*p.W+x] = p.P[y*p.W+x].Lerp(c, min(max(a, 0), 1))
	}
}

// Clear colors every pixel c
func (p *Pixels) Clear(c color.RGB) {
	for i := range p.P {
		p.P[i] = c
	}
}

// Fade scales every pixel toward black by f: 0 keeps it, 1 clears it, and a
// little each frame leaves a trail
func (p *Pixels) Fade(f float64) {
	for i, c := range p.P {
		p.P[i] = color.Scale(c, 1-f)
	}
}

// Draw puts the canvas on r as upper half blocks, a cell's foreground its
// upper pixel and its background its lower
func (p *Pixels) Draw(r tui.Region) {
	for y := range p.H / 2 {
		top, low := p.P[2*y*p.W:], p.P[(2*y+1)*p.W:]
		cells := row(r, y, p.W)
		for x := range cells {
			cells[x] = terminal.Cell{Rune: '▀', Fg: top[x], Bg: low[x]}
		}
	}
}
