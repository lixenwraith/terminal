package fx

import (
	"math"

	"github.com/lixenwraith/color"
)

const (
	nearClip  = 0.2
	flareMost = 8.0  // pixels across a flare's core, at the most
	haloWide  = 0.22 // a halo's ring, in parts of its size
	smogReach = 1.5  // how far a wisp of smoke's edge strays, in parts of its size
	smogGrain = 1.7  // and how many turns of the noise that draws it a wisp spans, about
	smogEdge  = 0.45 // how fast a wisp thins to its edge where the noise is none
	smogSway  = 1.1  // and how much faster where the noise is one
)

// Point is a point in the eye's axes: X right, Y down, Z ahead. A vmath.Vec3
// converts to it.
type Point struct{ X, Y, Z float64 }

// lerp is a at t = 0 and, up to rounding, b at t = 1.
func (a Point) lerp(b Point, t float64) Point {
	return Point{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t, a.Z + (b.Z-a.Z)*t}
}

// Stroke is how a line burns: white down its middle, or in its color alone.
type Stroke uint8

const (
	Neon Stroke = iota
	Plain
)

// Screen is where on it a point shows, in pixels: one at or behind the eye, at
// its middle.
func (p *Picture) Screen(at Point) (x, y float64) {
	if at.Z > 0 {
		s := p.Focal / at.Z
		x, y = at.X*s, at.Y*s
	}
	return x + float64(p.W)/2, y + float64(p.H)/2
}

// fog is the part of a drawn light at depth z that shows.
func (p *Picture) fog(z float64) float64 {
	if p.Fog == 0 {
		return 1
	}
	return math.Exp(-z / p.Fog)
}

// veil is the smoke hung so far, a pixel each.
type veil struct {
	part []float32 // the part of the light behind a pixel's smoke that it lets by
	at   []float32 // and how deep that smoke hangs
	hung bool      // any hangs: until then what the two hold is stale
}

// smoke is the veil that dims what is drawn now, and whether any hangs: the
// frame's, or within a Bare the one hung in it.
func (p *Picture) smoke() (part, at []float32, hung bool) {
	if p.bare < len(p.veils) {
		v := &p.veils[p.bare]
		return v.part, v.at, v.hung
	}
	return nil, nil, false
}

// Line adds a glowing segment between two points, width across in world units
// and never under a pixel, where no wall stands before it.
func (p *Picture) Line(a, b Point, width float64, c color.Light, stroke Stroke) {
	if a.Z < nearClip && b.Z < nearClip || !(width >= 0) {
		return
	}
	if a.Z < nearClip {
		a = b.lerp(a, (b.Z-nearClip)/(b.Z-a.Z))
	} else if b.Z < nearClip {
		b = a.lerp(b, (a.Z-nearClip)/(a.Z-b.Z))
	}
	f := p.Focal
	veil, veilAt, hung := p.smoke()
	ax, ay := p.Screen(a)
	bx, by := p.Screen(b)
	ia, ib := 1/a.Z, 1/b.Z
	dx, dy := bx-ax, by-ay
	len2 := dx*dx + dy*dy
	reach := min(4*max(width*f*max(ia, ib), 0.5)+1.5, 48)
	x0, x1 := span(min(ax, bx)-reach, max(ax, bx)+reach, p.W)
	y0, y1 := span(min(ay, by)-reach, max(ay, by)+reach, p.H)
	fa, fb, core := p.fog(a.Z), p.fog(b.Z), 0.5
	if stroke == Plain {
		core = 0
	}
	for y := y0; y < y1; y++ {
		ey := float64(y) + 0.5 - ay
		lo, hi := x0, x1
		if math.Abs(dy) > 1e-6 {
			mid, half := ax+ey/dy*dx, reach*math.Sqrt(len2)/math.Abs(dy)
			lo, hi = span(max(float64(x0), mid-half), min(float64(x1), mid+half), p.W)
		}
		for x := lo; x < hi; x++ {
			ex := float64(x) + 0.5 - ax
			t := 0.0
			if len2 > 1e-9 {
				t = clamp((ex*dx+ey*dy)/len2, 0, 1)
			}
			iz := ia + t*(ib-ia)
			w, dim := width*f*iz, 1.0
			if w < 0.5 {
				w, dim = 0.5, math.Sqrt(max(w, 0)/0.5)
			}
			q := w * w / (w*w + sq(ex-t*dx) + sq(ey-t*dy))
			i := y*p.W + x
			if !(q >= 0.02) || 1/iz > float64(p.Depth[i])+0.25 { // what is no number too
				continue
			}
			k := dim * (fa + t*(fb-fa)) * smoothstep(nearClip, 2, 1/iz)
			if hung && 1/iz > float64(veilAt[i]) {
				k *= float64(veil[i])
			}
			p.Light[i] = p.Light[i].Add(c.Scale(k * (q*q + 0.06*q)).White(core * k * q * q * q * q))
		}
	}
}

// Flare adds a point of light size across, with a streak through it.
func (p *Picture) Flare(at Point, size float64, c color.Light) {
	if at.Z < 2*nearClip {
		return
	}
	f := p.Focal
	veil, veilAt, hung := p.smoke()
	sx, sy := p.Screen(at)
	// A flare grows no wider than flareMost, however near: its light has to end
	// within the pixels it is given.
	rad, k := min(size*f/at.Z, flareMost), p.fog(at.Z)
	if rad < 0.6 {
		rad, k = 0.6, k*rad/0.6
	}
	reach := 5*rad + 2
	y0, y1 := span(sy-reach, sy+reach, p.H)
	r2, thin, long := rad*rad, sq(0.3*rad+0.2), sq(6*rad)
	for y := y0; y < y1; y++ {
		dy2 := sq(float64(y) + 0.5 - sy)
		wide := reach
		if dy2 < 16*thin {
			wide = 3 * reach // the streak's rows
		}
		x0, x1 := span(sx-wide, sx+wide, p.W)
		for x := x0; x < x1; x++ {
			dx2 := sq(float64(x) + 0.5 - sx)
			q := r2 / (r2 + dx2 + dy2)
			streak := thin / (thin + dy2) * long / (long + dx2)
			light := q*q + 0.1*q + 0.4*streak*streak
			i := y*p.W + x
			if !(light >= 0.01) || at.Z > float64(p.Depth[i])+0.25 {
				continue
			}
			k := k
			if hung && at.Z > float64(veilAt[i]) {
				k *= float64(veil[i])
			}
			p.Light[i] = p.Light[i].Add(c.Scale(k * light).White(0.7 * k * q * q * q * q))
		}
	}
}

// Halo adds a ring of light, size from its middle to its brightest and dark
// within: a flare's hollow twin, in its color alone. Too small to show hollow, it
// is a point.
func (p *Picture) Halo(at Point, size float64, c color.Light) {
	if at.Z < 2*nearClip {
		return
	}
	f := p.Focal
	veil, veilAt, hung := p.smoke()
	sx, sy := p.Screen(at)
	rad, k := min(size*f/at.Z, float64(p.H)), p.fog(at.Z)
	if rad < 0.8 {
		rad, k = 0.8, k*rad/0.8
	}
	hollow, reach := smoothstep(1.2, 3, rad), 1.7*rad+2
	x0, x1 := span(sx-reach, sx+reach, p.W)
	y0, y1 := span(sy-reach, sy+reach, p.H)
	for y := y0; y < y1; y++ {
		dy2 := sq(float64(y) + 0.5 - sy)
		for x := x0; x < x1; x++ {
			t := math.Sqrt(sq(float64(x)+0.5-sx)+dy2) / rad
			point := 1 / sq(1+t*t)
			light := point + hollow*(1/sq(1+sq((t-1)/haloWide))-point)
			i := y*p.W + x
			if !(light >= 0.01) || at.Z > float64(p.Depth[i])+0.25 {
				continue
			}
			k := k
			if hung && at.Z > float64(veilAt[i]) {
				k *= float64(veil[i])
			}
			p.Light[i] = p.Light[i].Add(c.Scale(k * light))
		}
	}
}

// dim keeps part of pixel i's light, for smoke at depth z: what is drawn behind
// it from here on is dimmed as much. The first smoke of a frame, and of a Bare,
// clears what hung there last, and a Bare's veil is made when it first hangs any.
func (p *Picture) dim(i int, z float64, part float32) {
	for len(p.veils) <= p.bare {
		p.veils = append(p.veils, veil{})
	}
	v := &p.veils[p.bare]
	if !v.hung {
		if len(v.part) != len(p.Light) {
			v.part, v.at = make([]float32, len(p.Light)), make([]float32, len(p.Light))
		}
		for j := range v.part {
			v.part[j], v.at[j] = 1, math.MaxFloat32
		}
		v.hung = true
	}
	c := &p.Light[i]
	c.R, c.G, c.B = c.R*part, c.G*part, c.B*part
	v.part[i], v.at[i] = v.part[i]*part, min(v.at[i], float32(z))
}

// Bare draws as if no smoke hung before it. What dims within it dims what is
// drawn behind that until it is over, and no longer: the smoke hung before it
// hangs after it as it did. A Bare within a Bare is as bare of the outer's.
func (p *Picture) Bare(draw func()) {
	p.bare++
	if p.bare < len(p.veils) {
		p.veils[p.bare].hung = false
	}
	defer func() { p.bare-- }()
	draw()
}

// Shade hangs a ball of smoke at a point, size from its middle to its edge,
// that keeps back thick of the light behind its middle and less toward its
// edge, and glows as much with a light of its own, where no wall stands
// before it. Light drawn behind it later in the frame is kept back as much.
func (p *Picture) Shade(at Point, size, thick float64, own color.Light) {
	if at.Z < 1 {
		return
	}
	f := p.Focal
	sx, sy := p.Screen(at)
	rad := clamp(size*f/at.Z, 0.7, float64(p.H))
	x0, x1 := span(sx-rad, sx+rad, p.W)
	y0, y1 := span(sy-rad, sy+rad, p.H)
	for y := y0; y < y1; y++ {
		dy2 := sq(float64(y) + 0.5 - sy)
		for x := x0; x < x1; x++ {
			k := 1 - (sq(float64(x)+0.5-sx)+dy2)/(rad*rad)
			if i := y*p.W + x; k > 0 && at.Z <= float64(p.Depth[i])+0.25 {
				if thick > 0 {
					// Dense to most of its way out, thinning over the last of it.
					p.dim(i, at.Z, float32(1-thick*sq(min(2*k, 1))))
				}
				p.Light[i] = p.Light[i].Add(own.Scale(k * k))
			}
		}
	}
}

// Smog hangs a wisp of smoke as Shade does a ball, but thin from its middle out
// and ragged at its edge, a new edge to each seed, so that wisps hung together
// blend into one cloud.
func (p *Picture) Smog(at Point, size, thick float64, own color.Light, seed uint64) {
	if at.Z < 1 {
		return
	}
	f := p.Focal
	sx, sy := p.Screen(at)
	rad := clamp(size*f/at.Z, 1, float64(p.H))
	reach := smogReach * rad
	x0, x1 := span(sx-reach, sx+reach, p.W)
	y0, y1 := span(sy-reach, sy+reach, p.H)
	ox, oy := float64(seed&0xff)+0.35*p.Time, float64(seed>>8&0xff)-0.2*p.Time
	for y := y0; y < y1; y++ {
		dy := (float64(y) + 0.5 - sy) / rad
		// The noise is smooth between the corners of its cells, and a wisp is a few
		// cells across: a row keeps the four it stands between from pixel to pixel.
		ny := smogGrain*dy + oy
		iy := math.Floor(ny)
		ty := ease(ny - iy)
		cell, c00, c10, c01, c11 := math.NaN(), 0.0, 0.0, 0.0, 0.0
		for x := x0; x < x1; x++ {
			dx := (float64(x) + 0.5 - sx) / rad
			d2, i := dx*dx+dy*dy, y*p.W+x
			// The noise only draws the edge in: past where none of it would, there
			// is no smoke to read it for. Nor is there behind a wall.
			if d2*smogEdge >= 1 || !(at.Z <= float64(p.Depth[i])+0.25) {
				continue
			}
			nx := smogGrain*dx + ox
			ix := math.Floor(nx)
			if ix != cell {
				cell = ix
				c00, c10, c01, c11 = grain(ix, iy, seed), grain(ix+1, iy, seed), grain(ix, iy+1, seed), grain(ix+1, iy+1, seed)
			}
			tx := ease(nx - ix)
			k := 1 - d2*(smogEdge+smogSway*lerp(lerp(c00, c10, tx), lerp(c01, c11, tx), ty))
			if k > 0 {
				k *= k
				if thick > 0 {
					p.dim(i, at.Z, float32(1-thick*k))
				}
				p.Light[i] = p.Light[i].Add(own.Scale(k))
			}
		}
	}
}

// grain is the noise at a corner of its cells, from none to one: a field to
// each seed, smooth where it is eased between four corners.
func grain(i, j float64, seed uint64) float64 {
	return float64(mix64(seed^uint64(int64(i))*0x9e3779b97f4a7c15^uint64(int64(j))*0xc2b2ae3d27d4eb4f)>>40) / (1 << 24)
}

func ease(t float64) float64 { return t * t * (3 - 2*t) }

// Rift cuts a dark segment between two points, a line's black twin: width
// across in world units and never under a pixel and a half.
func (p *Picture) Rift(a, b Point, width, thick float64) {
	if a.Z < 1 || b.Z < 1 {
		return
	}
	f := p.Focal
	ax, ay := p.Screen(a)
	bx, by := p.Screen(b)
	ia, ib := 1/a.Z, 1/b.Z
	dx, dy := bx-ax, by-ay
	len2 := dx*dx + dy*dy
	half := clamp(width*f*max(ia, ib), 0.75, 24)
	x0, x1 := span(min(ax, bx)-half, max(ax, bx)+half, p.W)
	y0, y1 := span(min(ay, by)-half, max(ay, by)+half, p.H)
	for y := y0; y < y1; y++ {
		ey := float64(y) + 0.5 - ay
		for x := x0; x < x1; x++ {
			ex := float64(x) + 0.5 - ax
			t := 0.0
			if len2 > 1e-9 {
				t = clamp((ex*dx+ey*dy)/len2, 0, 1)
			}
			k, z := 1-(sq(ex-t*dx)+sq(ey-t*dy))/(half*half), 1/(ia+t*(ib-ia))
			if i := y*p.W + x; k > 0 && z <= float64(p.Depth[i])+0.25 {
				p.dim(i, z, float32(1-thick*k))
			}
		}
	}
}

// Orb sets a lit sphere over what stands behind it: each pixel of its disk the
// light shade gives its normal there, a unit toward the eye where its Z is
// under zero, and its depth and mark the orb's. One too small to show round is
// a dot laid over the light by the share of it that it fills, with no depth.
// It takes no heed of smoke: what hangs before an orb is hung after it is set.
func (p *Picture) Orb(at Point, radius float64, mark uint8, shade func(n Point) color.Light) {
	if at.Z < 2*nearClip {
		return
	}
	sx, sy := p.Screen(at)
	rad, cover := radius*p.Focal/at.Z, 1.0
	if !(rad > 0 && rad < math.Inf(1)) {
		return
	}
	if rad < 0.6 {
		rad, cover = 0.6, rad/0.6
	}
	x0, x1 := span(sx-rad, sx+rad, p.W)
	y0, y1 := span(sy-rad, sy+rad, p.H)
	for y := y0; y < y1; y++ {
		dy := (float64(y) + 0.5 - sy) / rad
		for x := x0; x < x1; x++ {
			dx := (float64(x) + 0.5 - sx) / rad
			d2 := dx*dx + dy*dy
			if !(d2 <= 1) {
				continue
			}
			n := Point{dx, dy, -math.Sqrt(1 - d2)}
			z, i := at.Z+radius*n.Z, y*p.W+x
			if z >= float64(p.Depth[i]) {
				continue
			}
			if c := shade(n); cover < 1 {
				p.Light[i] = p.Light[i].Scale(1 - cover).Add(c.Scale(cover))
			} else {
				p.Light[i], p.Depth[i], p.Mark[i] = c, float32(z), mark
			}
		}
	}
}

// Arc draws a jagged line from a to b as segments: every seed strays its kinks
// anew, by up to sway.
func Arc(a, b Point, kinks int, sway float64, seed uint64, draw func(p, q Point)) {
	from := a
	for i := 1; i <= kinks; i++ {
		to := a.lerp(b, float64(i)/float64(kinks))
		if h := mix64(seed + uint64(i)); i < kinks {
			to = Point{to.X + Stray(h)*sway, to.Y + Stray(h>>16)*sway, to.Z + Stray(h>>32)*sway}
		}
		draw(from, to)
		from = to
	}
}

// Stray is a number up to one either side of zero, from a hash's low bits.
func Stray(h uint64) float64 { return float64(h&0xffff)/0x8000 - 1 }

// span is the pixels of [lo, hi) on a screen n across: none where either end is
// no number, which a point at the eye or a size without end would make it.
func span(lo, hi float64, n int) (int, int) {
	if !(lo < hi) {
		return 0, 0
	}
	return int(clamp(math.Floor(lo), 0, float64(n))), int(clamp(math.Ceil(hi), 0, float64(n)))
}

// The four below are vmath's, restated to the letter so that a picture's bits
// are those of a program that drew with vmath.

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func smoothstep(lo, hi, x float64) float64 {
	t := clamp((x-lo)/(hi-lo), 0, 1)
	return t * t * (3 - 2*t)
}

func mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}
