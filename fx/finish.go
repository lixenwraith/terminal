package fx

import (
	"math"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// Finish is one of a picture's finishes, each to be had or not.
type Finish uint8

const (
	Blur     Finish = iota // of motion: a part of the last picture stays in this one
	Glow                   // about the brightest light
	Fringe                 // of color, toward the corners
	Dither                 // that keeps the dark gradients from banding
	Vignette               // the edges dimmed
	Edge                   // the far side of a step in depth dimmed, so a shape reads: Edges lays it
	Finishes
)

// Looks are the finishes a picture has, a bit each.
type Looks uint8

func (l Looks) Has(f Finish) bool { return l>>f&1 != 0 }

// NoMark is the Sharp that keeps no pixel sharp, so no pixel to be kept sharp
// is marked with it.
const NoMark = 0

// Grade is how a frame is finished. A finish's own figures count only where
// Looks has it. Usual holds the customary ones: a program copies it and sets
// the rest each frame.
type Grade struct {
	Looks    Looks
	Keep     float64     // Blur: the part of the last picture that stays
	Flash    color.Light // light added, most of it toward the screen's edge
	Dark     float64     // how far the picture has gone out: 1 is black
	Calm     float64     // how far glow, fringe and vignette are held back: 1 leaves them off
	Held     bool        // the last picture stays the one it was, so a frame drawn again comes out the same
	Sharp    uint8       // Blur: a Mark whose pixels keep none of the last picture; NoMark for none
	GlowFrom float64     // Glow: the light over which a pixel glows
	GlowPart float64     // and how much of that it spreads about it
	FringeBy float64     // Fringe: pixels red and blue part by, at a corner of the screen
	Dim      float64     // Vignette: how much a corner is dimmed
	Step     float64     // Edge: the share of its depth a step is over which it starts to show
	Line     float64     // and how much the far side of a full step is dimmed
}

var Usual = Grade{GlowFrom: 0.6, GlowPart: 1, FringeBy: 2, Dim: 0.35, Step: 0.06, Line: 0.55}

// taps are a glow's weights on the pixels in a line about one.
var taps = [...]float32{1. / 64, 6. / 64, 15. / 64, 20. / 64, 15. / 64, 6. / 64, 1. / 64}

// A stage is a pass of Present over a band's rows. One that reads, or writes
// over, what the stages before it left in another band's rows has a wall before
// it: every band comes to the wall before any goes past. The rest follow on in
// their band, which spares waking the workers for each.
type stage struct {
	pass func(p *Picture, y0, y1 int)
	wall bool
}

// Present finishes the frame by g and writes it as half blocks: a cell's upper
// pixel its foreground, its lower its background, and a cell of one color a
// blank. Too few cells for the picture are left as they are. The glow stays in
// Light: a frame is set anew before it is presented again.
func (p *Picture) Present(cells []terminal.Cell, g *Grade) {
	if len(cells) < p.W*(p.H/2) {
		return
	}
	p.grade, p.cells = *g, cells
	if !g.Held {
		p.shown, p.last = p.last, p.shown
	}
	todo := p.todo[:0]
	if g.Looks.Has(Glow) && g.Calm < 1 && g.GlowPart != 0 {
		todo = append(todo, stage{pass: (*Picture).soak}, stage{(*Picture).sink, true},
			stage{(*Picture).widen, true}, stage{(*Picture).seep, true})
	}
	todo = append(todo, stage{pass: (*Picture).blend}, stage{(*Picture).pack, g.Looks.Has(Fringe)})
	for len(todo) > 0 {
		n := 1
		for n < len(todo) && !todo[n].wall {
			n++
		}
		p.run, todo = todo[:n], todo[n:]
		p.bands(p.H/2, (*Picture).stages)
	}
	p.run, p.cells = nil, nil
}

// stages makes the passes under way over a band of cell rows, each to its end
// before the next: a cell's two rows of pixels are one band's.
func (p *Picture) stages(cy0, cy1 int) {
	for _, s := range p.run {
		s.pass(p, 2*cy0, 2*cy1)
	}
}

// Edges dims the far side of each step in depth, where g has Edge: a pixel that
// stands farther than the nearest of the four about it, by its share of its own
// depth. It is laid after the cast and before anything is drawn over the walls,
// so that what is drawn before a step keeps its light.
func (p *Picture) Edges(g *Grade) {
	if g.Looks.Has(Edge) {
		p.grade = *g
		p.bands(p.H, (*Picture).edge)
	}
}

func (p *Picture) edge(y0, y1 int) {
	g, w := &p.grade, p.W
	for y := max(y0, 1); y < min(y1, p.H-1); y++ {
		for i := y*w + 1; i < y*w+w-1; i++ {
			z := float64(p.Depth[i])
			near := float64(min(p.Depth[i-1], p.Depth[i+1], p.Depth[i-w], p.Depth[i+w]))
			if e := (z - near) / z; e > g.Step {
				p.Light[i] = p.Light[i].Scale(1 - g.Line*min((e-g.Step)*6, 1))
			}
		}
	}
}

// A glow spreads what light a pixel has over GlowFrom to the pixels about it, a
// handful either way, and adds GlowPart of it to the frame: across, then down,
// and again with the taps apart, to spread it wide. soak takes that light and
// spreads it across, sink down, widen across again and seep down into the frame.
func (p *Picture) soak(y0, y1 int) {
	from := float32(p.grade.GlowFrom)
	for i := y0 * p.W; i < y1*p.W; i++ {
		c := p.Light[i]
		p.lit[i] = color.Light{R: max(c.R-from, 0), G: max(c.G-from, 0), B: max(c.B-from, 0)}
	}
	p.across(y0, y1, 1)
}

func (p *Picture) sink(y0, y1 int) { gather(p.lit, p.spread, y0*p.W, y1*p.W, p.W, 0, len(p.lit)) }

func (p *Picture) widen(y0, y1 int) { p.across(y0, y1, 3) }

func (p *Picture) seep(y0, y1 int) {
	g := &p.grade
	gather(p.lit, p.spread, y0*p.W, y1*p.W, 3*p.W, 0, len(p.lit))
	for i := y0 * p.W; i < y1*p.W; i++ {
		p.Light[i] = p.Light[i].Add(p.lit[i].Scale(g.GlowPart * (1 - g.Calm)))
	}
}

// across spreads the glow's light along each of its rows.
func (p *Picture) across(y0, y1, step int) {
	for row := y0 * p.W; row < y1*p.W; row += p.W {
		gather(p.spread, p.lit, row, row+p.W, step, row, row+p.W)
	}
}

// gather sums into each pixel from i0 to i1 the light about it, on taps step
// apart: those outside lo to hi fall on nothing. A pixel with all its taps
// within is summed with no test on each, in the same order.
func gather(to, from []color.Light, i0, i1, step, lo, hi int) {
	for i := i0; i < i1; i++ {
		var sum color.Light
		if j := i - 3*step; j >= lo && j+6*step < hi {
			at := from[j : j+6*step+1]
			sum = tap(tap(tap(tap(tap(tap(tap(sum, taps[0], &at[0]), taps[1], &at[step]), taps[2], &at[2*step]), taps[3], &at[3*step]),
				taps[4], &at[4*step]), taps[5], &at[5*step]), taps[6], &at[6*step])
		} else {
			for t, k := range taps {
				if j := i + (t-len(taps)/2)*step; j >= lo && j < hi {
					sum = tap(sum, k, &from[j])
				}
			}
		}
		to[i] = sum
	}
}

// tap is a sum with one more tap's light in it.
func tap(c color.Light, k float32, d *color.Light) color.Light {
	return color.Light{R: c.R + k*d.R, G: c.G + k*d.G, B: c.B + k*d.B}
}

// blend lays the frame over the last picture, Keep of which stays.
func (p *Picture) blend(y0, y1 int) {
	g := &p.grade
	i0, i1 := y0*p.W, y1*p.W
	if !g.Looks.Has(Blur) || g.Keep == 0 {
		copy(p.shown[i0:i1], p.Light[i0:i1])
		return
	}
	keep := float32(g.Keep)
	for i := i0; i < i1; i++ {
		c := p.Light[i]
		if g.Sharp != NoMark && p.Mark[i] == g.Sharp {
			p.shown[i] = c
			continue
		}
		o := p.last[i]
		oR, oG, oB := settle(o.R), settle(o.G), settle(o.B)
		p.shown[i] = color.Light{R: c.R + (oR-c.R)*keep, G: c.G + (oG-c.G)*keep, B: c.B + (oB-c.B)*keep}
	}
}

// The least light a kept picture holds, and the span from it to the greatest,
// as a float32's bits less its sign.
const (
	faintest = 0x0da24260 << 1 // 1e-30
	settled  = 0x7f800000<<1 - faintest
)

// settle is a kept channel, and none where it is too faint to show or no
// number: left to run down it turns subnormal and slows every frame after, and
// what is no number would stay in the picture for good.
func settle(v float32) float32 {
	if math.Float32bits(v)<<1-faintest >= settled {
		return 0
	}
	return v
}

// pack tones the picture's pixels, with the finishes that are a pixel's own,
// and writes their cells.
func (p *Picture) pack(y0, y1 int) {
	g := &p.grade
	fringe, dither, vignette := g.Looks.Has(Fringe), g.Looks.Has(Dither), g.Looks.Has(Vignette)
	midX, midY := float64(p.W)/2, float64(p.H)/2
	half := sq(midX) + sq(midY)
	part := g.FringeBy * (1 - g.Calm) / math.Sqrt(half)
	flash := g.Flash
	for y := y0; y < y1; y++ {
		for x := range p.W {
			dx, dy := float64(x)+0.5-midX, float64(y)+0.5-midY
			a := p.shown[y*p.W+x]
			if fringe {
				// Red is seen a little farther from the middle than it is, and blue
				// a little nearer.
				sx, sy := int(math.Round(dx*part)), int(math.Round(dy*part))
				a.R = p.shown[min(max(y-sy, 0), p.H-1)*p.W+min(max(x-sx, 0), p.W-1)].R
				a.B = p.shown[min(max(y+sy, 0), p.H-1)*p.W+min(max(x+sx, 0), p.W-1)].B
			}
			out := float32((dx*dx + dy*dy) / half)
			gain, lit, d := float32(1-g.Dark), 0.15+0.85*out, float32(0.5)
			if vignette {
				gain *= 1 - float32(g.Dim)*out*float32(1-g.Calm)
			}
			if dither {
				d = color.Dither(x, y)
			}
			px := color.RGB{R: color.Tone(a.R*gain+flash.R*lit, d), G: color.Tone(a.G*gain+flash.G*lit, d), B: color.Tone(a.B*gain+flash.B*lit, d)}
			cell := &p.cells[y/2*p.W+x]
			if y&1 == 0 {
				*cell = terminal.Cell{Rune: ' ', Fg: px, Bg: px}
			} else if px != cell.Bg {
				cell.Rune, cell.Bg = '▀', px
			}
		}
	}
}
