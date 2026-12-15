package canvas

import (
	"math"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/tui"
)

// Light is a layer of light on a Pixels' grid, with no upper bound: light
// adds up, Decay fades it and Blur spreads it. A draw maps it onto what is
// beneath, so a hot core burns to white while its edge keeps its color.
// The zero Light is empty until Fit sizes it.
type Light struct {
	W, H int          // in pixels, as a Pixels'
	P    [][3]float32 // red, green and blue; 1 takes a channel 63 % of the way to full
	tmp  [][3]float32
}

// Fit sizes the layer to w by h cells. A layer of that size keeps its light;
// any other is made anew, dark.
func (l *Light) Fit(w, h int) {
	if w, h = max(w, 0), max(h, 0); l.W != w || l.H != h*2 {
		*l = Light{W: w, H: h * 2, P: make([][3]float32, w*h*2), tmp: make([][3]float32, w*h*2)}
	}
}

// Clear puts all light out
func (l *Light) Clear() {
	clear(l.P)
}

// Add puts light of color c and strength k on one pixel; one outside the
// layer is dropped
func (l *Light) Add(x, y int, c color.RGB, k float64) {
	if x < 0 || y < 0 || x >= l.W || y >= l.H || !(k > 0) {
		return
	}
	p, f := &l.P[y*l.W+x], float32(k/255)
	p[0], p[1], p[2] = p[0]+float32(c.R)*f, p[1]+float32(c.G)*f, p[2]+float32(c.B)*f
}

// disc calls put for each pixel within r of x, y, with its distance from
// there as a share of r
func (l *Light) disc(x, y, r float64, put func(px, py int, d2 float64)) {
	x0, x1 := max(int(x-r), 0), min(int(x+r)+1, l.W-1)
	y0, y1 := max(int(y-r), 0), min(int(y+r)+1, l.H-1)
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			dx, dy := float64(px)-x, float64(py)-y
			if d2 := (dx*dx + dy*dy) / (r * r); d2 <= 1 {
				put(px, py, d2)
			}
		}
	}
}

// Glow adds a soft disc of radius r pixels, brightest at its center
func (l *Light) Glow(x, y, r float64, c color.RGB, k float64) {
	if !(r > 0) {
		return
	}
	l.disc(x, y, r, func(px, py int, d2 float64) {
		l.Add(px, py, c, k*(1-d2)*(1-d2))
	})
}

// Line adds a stroke between two points, width pixels thick and as bright
// along its middle whatever its width. A stroke longer than lineMax pixels
// is not drawn.
func (l *Light) Line(x0, y0, x1, y1, width float64, c color.RGB, k float64) {
	n := max(math.Abs(x1-x0), math.Abs(y1-y0))
	if !(n <= lineMax) {
		return
	}
	r := width / 2
	for i := 0; i <= int(n)+1; i++ {
		t := float64(i) / (float64(int(n)) + 1)
		x, y := x0+(x1-x0)*t, y0+(y1-y0)*t
		if r <= 0.75 {
			l.Add(int(math.Round(x)), int(math.Round(y)), c, k)
			continue
		}
		l.disc(x, y, r, func(px, py int, _ float64) {
			l.Add(px, py, c, k/width)
		})
	}
}

// Decay fades all light by f: 0 keeps it, 1 puts it out
func (l *Light) Decay(f float64) {
	k := float32(1 - min(max(f, 0), 1))
	for i := range l.P {
		l.P[i][0], l.P[i][1], l.P[i][2] = l.P[i][0]*k, l.P[i][1]*k, l.P[i][2]*k
	}
}

// Blur moves the share a of each pixel's light to its four neighbors, the
// bloom around what is bright; light moved past an edge is lost
func (l *Light) Blur(a float64) {
	k, q := float32(1-a), float32(a/4)
	for y := range l.H {
		for x := range l.W {
			i := y*l.W + x
			var s [3]float32
			for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				if xx, yy := x+d[0], y+d[1]; xx >= 0 && yy >= 0 && xx < l.W && yy < l.H {
					n := l.P[yy*l.W+xx]
					s[0], s[1], s[2] = s[0]+n[0], s[1]+n[1], s[2]+n[2]
				}
			}
			p := l.P[i]
			l.tmp[i] = [3]float32{p[0]*k + s[0]*q, p[1]*k + s[1]*q, p[2]*k + s[2]*q}
		}
	}
	l.P, l.tmp = l.tmp, l.P
}

// tone maps light v onto a channel that shows under: 1-exp(-v) of the way
// from under to full, so no light changes nothing and none overflows
func tone(v float32, under uint8) uint8 {
	if !(v > 0) {
		return under
	}
	return under + uint8(float64(255-under)*(1-math.Exp(-float64(v))))
}

// lit is color under in the light p
func lit(p [3]float32, under color.RGB) color.RGB {
	return color.RGB{R: tone(p[0], under.R), G: tone(p[1], under.G), B: tone(p[2], under.B)}
}

// At is the color a pixel of color under shows in the light on x, y
func (l *Light) At(x, y int, under color.RGB) color.RGB {
	if x < 0 || y < 0 || x >= l.W || y >= l.H {
		return under
	}
	return lit(l.P[y*l.W+x], under)
}

// Draw puts the layer on r as upper half blocks, over scene's pixels where
// scene holds them and over black elsewhere, as where scene is nil
func (l *Light) Draw(r tui.Region, scene *Pixels) {
	if scene == nil {
		scene = &Pixels{}
	}
	for y := range l.H / 2 {
		cells := row(r, y, l.W)
		for x := range cells {
			cells[x] = terminal.Cell{Rune: '▀', Fg: l.At(x, 2*y, scene.Get(x, 2*y)), Bg: l.At(x, 2*y+1, scene.Get(x, 2*y+1))}
		}
	}
}

// Shine lights the cells r shows already, which keep their runes: a cell's
// foreground and background each take the light of the cell's two pixels,
// evenly. A color that is a palette index or the terminal's own stays.
func (l *Light) Shine(r tui.Region) {
	for y := range l.H / 2 {
		top, low := l.P[2*y*l.W:], l.P[(2*y+1)*l.W:]
		cells := row(r, y, l.W)
		for x := range cells {
			c, p := &cells[x], [3]float32{(top[x][0] + low[x][0]) / 2, (top[x][1] + low[x][1]) / 2, (top[x][2] + low[x][2]) / 2}
			if c.Attrs&terminal.AttrFgColor == 0 {
				c.Fg = lit(p, c.Fg)
			}
			if c.Attrs&terminal.AttrBgColor == 0 {
				c.Bg = lit(p, c.Bg)
			}
		}
	}
}
