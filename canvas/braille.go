package canvas

import (
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/tui"
)

// Braille is a canvas of braille dots, two by four a cell. A cell's dots are
// one color, that of the last dot set in it. The zero Braille is empty until
// Fit sizes it.
type Braille struct {
	W, H int // in dots: half a cell wide, a quarter of a cell high
	bits []uint8
	fg   []color.RGB
}

// Fit sizes the canvas to w by h cells. A canvas of that size keeps its dots;
// any other is made anew, empty.
func (b *Braille) Fit(w, h int) {
	if w, h = max(w, 0), max(h, 0); b.W != w*2 || b.H != h*4 {
		*b = Braille{W: w * 2, H: h * 4, bits: make([]uint8, w*h), fg: make([]color.RGB, w*h)}
	}
}

// Clear unsets every dot
func (b *Braille) Clear() {
	clear(b.bits)
}

// dotBit is a dot's bit in its cell's pattern, by its row and column there
var dotBit = [4][2]uint8{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// Dot sets one dot in color c; one outside the canvas is dropped
func (b *Braille) Dot(x, y int, c color.RGB) {
	if x < 0 || y < 0 || x >= b.W || y >= b.H {
		return
	}
	i := (y/4)*(b.W/2) + x/2
	b.bits[i] |= dotBit[y%4][x%2]
	b.fg[i] = c
}

// Line sets the dots from one dot to another, the part on the canvas
// showing. A line of more dots than lineMax is not drawn.
func (b *Braille) Line(x0, y0, x1, y1 int, c color.RGB) {
	dx, dy := x1-x0, y1-y0
	sx, sy := 1, 1
	if dx < 0 {
		dx, sx = -dx, -1
	}
	if dy < 0 {
		dy, sy = -dy, -1
	}
	if max(dx, dy) > lineMax {
		return
	}
	for e := dx - dy; ; {
		b.Dot(x0, y0, c)
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * e
		if e2 >= -dy {
			e -= dy
			x0 += sx
		}
		if e2 <= dx {
			e += dx
			y0 += sy
		}
	}
}

// lineMax bounds a line's length in dots: a coordinate gone wild, as one
// from a NaN, draws nothing where it would loop for seconds
const lineMax = 1 << 16

// Draw puts the cells that hold a dot on r, their pattern in the dots'
// color. Such a cell keeps its background, and a cell without a dot is not
// touched, so the canvas lies over what r shows.
func (b *Braille) Draw(r tui.Region) {
	w := b.W / 2
	for y := range b.H / 4 {
		bits, fg := b.bits[y*w:], b.fg[y*w:]
		cells := row(r, y, w)
		for x := range cells {
			if bits[x] == 0 {
				continue
			}
			c := &cells[x]
			c.Rune, c.Fg = 0x2800+rune(bits[x]), fg[x]
			c.Attrs &^= terminal.AttrFgColor
		}
	}
}
