package glyph

import (
	"cmp"
	"encoding/binary"
	"slices"
)

// one is a pixel in the units a glyph is laid out in
const one = 256

// point is a point of an outline: in the font's units with y up, or laid out in a cell with
// y down from its top
type point struct {
	x, y int32
	on   bool // on the curve, else what a quadratic one bends to
}

// measures are a face's own in its units, heights over the line its letters stand on
type measures struct {
	wide    int32       // a column
	heights [6]int32    // the cell's foot, what hangs under the line, x, capitals, the tallest letters and the cell's top
	lines   [2][6]int32 // the edges of box drawing's upright lines, then level ones: a double's, a heavy's, a light's and back
}

// scale turns units into pixels: so many of the ones to so many of the others
type scale struct{ pixels, units int32 }

func (s scale) of(v int32) int32 {
	n, d := 2*int64(v)*int64(s.pixels)*one+int64(s.units), 2*int64(s.units)
	if n < 0 { // rounded down, so that a half goes up on either side of 0
		n -= d - 1
	}
	return int32(n / d)
}

// whole is the nearest whole pixel
func whole(v int32) int32 { return (v + one/2) &^ (one - 1) }

// node is a place in a face's units and where in a cell it goes
type node struct{ from, to int32 }

// axis is how a face lies in a cell one way, from the line letters stand on or the left edge
type axis struct {
	scale scale
	thin  int32   // the least a stroke takes
	edges [2]node // the cell's, or those of the columns a glyph keeps to
	zones [5]node // the heights letters share, each on a whole pixel
	lines [6]node // the edges of box drawing's lines
}

// narrow is the columns that three strokes a pixel wide, what is clear between them and to the next
// letter take: in a cell of fewer a stroke is not widened to a pixel, but to faint alone
const narrow, faint = 6, one * 3 / 4

// layout is how a face lies in a cell of w by h pixels: upright strokes and level ones
type layout [2]axis

// baseline is the rows of a cell h pixels tall above the line letters stand on
func baseline(h int) int { return (8*h + 5) / 10 }

func (m *measures) layout(w, h int) (l layout) {
	// An x is whole pixels tall, rounded up from a quarter of one on: small text is read by it
	small := m.heights[2]
	tall := max(1, int32((4*int64(small)*int64(w)+3*int64(m.wide))/(4*int64(m.wide))))
	x, y := &l[0], &l[1]
	x.scale, y.scale = scale{int32(w), m.wide}, scale{tall, small}
	if x.thin, y.thin = one, one; w < narrow {
		x.thin, y.thin = faint, faint
	}
	up := int32(baseline(h)) * one
	x.edges = [2]node{{0, 0}, {m.wide, int32(w) * one}}
	y.edges = [2]node{{m.heights[0], up - int32(h)*one}, {m.heights[5], up}}
	for i, height := range m.heights[1:5] {
		y.zones[i+1] = node{height, whole(y.scale.of(height))}
	}
	// A light line is as thick as an underline, a heavy one twice that about it, and a
	// double's two lie on either side of where it would
	thick, middle := int32(max(1, (h+8)/16)), int32(w)
	if spares(w) { // about the middle of the columns letters have
		middle--
	}
	for i, light := range [2]int32{(middle - thick + 1) / 2, int32(h) - (int32(h)-thick+1)/2 - thick} {
		heavy := light - (thick+1)/2 // a column left of the middle or a row above it, where it cannot be there
		if i == 1 {
			heavy = light - thick/2
		}
		for k, at := range [6]int32{light - thick, heavy, light, light + thick, heavy + 2*thick, light + 2*thick} {
			l[i].lines[k] = node{m.lines[i][k], l[i].edges[0].to + at*one}
		}
	}
	return l
}

// spares is whether a cell so many columns wide keeps its last one clear between two letters: of
// fewer it has none to spare, and of more letters leave one as they lie
func spares(w int) bool { return w == narrow-2 || w == narrow-1 }

// edge is where an outline runs along a line of one axis, from lo to hi on the other
type edge struct {
	at, lo, hi int32
	begins     bool // the ink lies past it, else before
}

// stem is a stroke between two edges, long units of them side by side
type stem struct{ from, to, long, begins, ends int32 } // the last two are which of the edges found

// pen draws the glyphs of outline fonts: what one goroutine keeps between two of them
type pen struct {
	points []point
	ends   []int // past each contour's last point
	edges  []edge
	stems  []stem
	nodes  [2][]node
	sums   []int32 // by row, a column past each edge: what a pixel covers more than the one before it
}

// pointsMost is the points a glyph may have, and the contours, some thirty times those of the
// most in any font baked: past them, or off the layout in another way, one is drawn as nothing
const pointsMost = 1 << 14

// load reads the outline that starts at byte at of a font's, moved by dx and dy, behind the
// points there are; whole is false for a part of another, which has none itself
func (p *pen) load(outlines []byte, at int, dx, dy int32, whole bool) bool {
	b, ok := outlines[at:], true
	number := func() (n int32) {
		for shift := 0; ; shift += 7 {
			if len(b) == 0 || shift > 28 {
				ok = false
				return 0
			}
			c := b[0]
			b = b[1:]
			if n |= int32(c&127) << shift; c < 128 {
				ok = ok && n >= 0
				return n
			}
		}
	}
	signed := func(n int32) int32 { return n>>1 ^ -(n & 1) }
	head := number()
	if head&1 != 0 {
		for range head >> 1 {
			back, dx, dy := int(number()), signed(number()), signed(number())
			if !ok || !whole || back < 1 || back > at || !p.load(outlines, at-back, dx, dy, false) {
				return false
			}
		}
		return ok
	}
	x, y := dx, dy
	for range head >> 1 {
		for range number() {
			n := number()
			x, y = x+signed(n>>1), y+signed(number())
			if !ok || len(p.points) == pointsMost || max(x, -x, y, -y) > 1<<15 {
				return false
			}
			p.points = append(p.points, point{x, y, n&1 != 0})
		}
		if !ok || len(p.ends) == pointsMost { // a contour of no points among them
			return false
		}
		p.ends = append(p.ends, len(p.points))
	}
	return ok
}

// The runes drawn by a rule and not from their outline: in the squares of a grid, or a share
// of every pixel
const (
	shadeLight, shadeDark     = '\u2591', '\u2593'
	brailleFirst, brailleLast = '\u2800', '\u28ff'
)

// draw writes how much glyph i of a's font covers of each pixel of a box width pixels wide
// and a's cell high, in a quarter of the shades there are, and reports whether it covers any
func (p *pen) draw(mask []byte, a *Atlas, i, width int) bool {
	f, r, l := a.font, a.font.rune(i), &a.lay
	mask = mask[:width*a.Height]
	switch {
	case r >= shadeLight && r <= shadeDark:
		for i := range mask {
			mask[i] = byte(r-shadeLight+1) * shades / 4
		}
		return true
	case r >= brailleFirst && r <= brailleLast:
		return braille(mask, int(r-brailleFirst), width, a.Height)
	}
	if width != a.Width {
		l = &layout{f.layout(width, a.Height)[0], a.lay[1]}
	}
	p.points, p.ends = p.points[:0], p.ends[:0]
	if !p.load(f.outlines, int(binary.LittleEndian.Uint32(f.where[4*i:])), 0, 0, true) || len(p.points) == 0 {
		clear(mask)
		return false
	}
	p.fit(r, l, f.wide)
	return p.fill(mask, width, a.Height)
}

// braille draws a pattern's dots as squares in a grid of two by four whose pitch runs on into
// the next cell, so that a canvas of them keeps one spacing
func braille(mask []byte, dots, w, h int) (inked bool) {
	clear(mask)
	px, py := max(1, w/2), max(1, h/4)
	if h < 2*narrow {
		py = max(1, (h+1)/4) // of 7 rows two each, one short
	}
	dx, dy := max(1, px/2), max(1, py/2)
	for bit := range 8 {
		if dots>>bit&1 == 0 {
			continue
		}
		col, row := bit/3, bit%3 // 1 to 3 down the left, 4 to 6 down the right, 7 and 8 across the foot
		if bit >= 6 {
			col, row = bit-6, 3
		}
		x, y := col*px+(px-dx)/2, row*py+(py-dy)/2
		for i := range dx * dy {
			if x+i%dx < w && y+i/dx < h { // a cell under two by four has not all of them
				mask[(y+i/dx)*w+x+i%dx], inked = shades, true
			}
		}
	}
	return inked
}

// fit lays the outline out in a cell: its strokes start on whole pixels, none thinner than
// one, and what lies between two moves in proportion. A rune that joins the next cell's goes
// by what all such share, so that an arm meets its neighbor's.
func (p *pen) fit(r rune, l *layout, wide int32) {
	square := false // every corner on a whole pixel
	lines, blocks, status := r >= 0x2500 && r < 0x2580, r >= 0x2580 && r < 0x25a0, r >= 0xe0b0 && r < 0xe0b4
	if w := l[0].edges[1].to; spares(int(w/one)) && !lines && !blocks && !status && p.across() < 3 {
		// Half a pixel to the left a letter lies in all columns but the last. Five have one with no
		// stroke at either side as it is too, its middle a column's, where it lies in them no less so.
		p.stroke(0, wide)
		if s := l[0].scale; w == 4*one || len(p.stems) > 1 || p.astray(s, -one/2) < p.astray(s, 0) {
			for i := range p.points {
				p.points[i].x -= wide / (2 * s.pixels)
			}
			kept := *l
			kept[0].edges[1].to = w - one
			l = &kept
		}
	}
	for way := range l {
		axis := &l[way]
		switch {
		case lines:
			p.nodes[way] = append(append(append(p.nodes[way][:0], axis.edges[0]), axis.lines[:]...), axis.edges[1])
			square = (r < 0x2571 || r > 0x2573) && !slices.ContainsFunc(p.points, func(p point) bool { return !p.on })
		case blocks:
			p.nodes[way], square = append(p.nodes[way][:0], axis.edges[:]...), true
			foot, top := axis.edges[0], axis.edges[1]
			if eighth := (top.from - foot.from) / 8; axis.scale.of(eighth) <= one/2 { // a pixel all the same
				p.nodes[way] = slices.Insert(p.nodes[way], 1, node{foot.from + eighth, foot.to + one}, node{top.from - eighth, top.to - one})
			}
		case status: // its triangles
			p.nodes[way] = append(p.nodes[way][:0], axis.edges[:]...)
		default:
			p.stroke(way, wide)
			p.place(way, axis, wide)
		}
	}
	up := l[1].edges[1].to
	for i := range p.points {
		at := &p.points[i]
		at.x, at.y = laid(p.nodes[0], l[0].scale, at.x), up-laid(p.nodes[1], l[1].scale, at.y)
		if square {
			at.x, at.y = whole(at.x), whole(at.y)
		}
	}
}

// laid is where a place goes: between two nodes in proportion, past them all by the scale
func laid(nodes []node, s scale, v int32) int32 {
	i := 0
	for i < len(nodes) && nodes[i].from <= v {
		i++
	}
	switch {
	case len(nodes) == 0:
		return s.of(v)
	case i == 0:
		return nodes[0].to + s.of(v-nodes[0].from)
	case i == len(nodes):
		return nodes[i-1].to + s.of(v-nodes[i-1].from)
	}
	a, b := nodes[i-1], nodes[i]
	return a.to + int32(int64(b.to-a.to)*int64(v-a.from)/int64(b.from-a.from))
}

// across is how many strokes lie side by side in a glyph: the most that a quarter of its level
// lines cross
func (p *pen) across() int {
	low, high := p.points[0].y, p.points[0].y
	for _, q := range p.points {
		low, high = min(low, q.y), max(high, q.y)
	}
	var edges [16]int // that each of so many lines crosses
	first := 0
	for _, end := range p.ends {
		contour := p.points[first:end]
		first = end
		for i, q := range contour {
			a, b := onto(contour, (i+len(contour)-1)%len(contour)), onto(contour, i)
			middle := b
			if !q.on {
				middle.y = (a.y + 2*q.y + b.y) / 4
			}
			for k := range edges {
				y := low + (high-low)*int32(2*k+1)/int32(2*len(edges))
				if (a.y < y) != (middle.y < y) {
					edges[k]++
				}
				if (middle.y < y) != (b.y < y) {
					edges[k]++
				}
			}
		}
	}
	slices.Sort(edges[:])
	return edges[len(edges)*3/4] / 2
}

// astray is how much of the stems found lies past the pixel that has the most of each, were the
// glyph moved by so much
func (p *pen) astray(px scale, by int32) (past int32) {
	for _, s := range p.stems {
		from, to := px.of(s.from)+by, px.of(s.to)+by-1
		if from&^(one-1) != to&^(one-1) {
			past += min(one-from&(one-1), to&(one-1)+1)
		}
	}
	return past
}

// beside is whether of two of the stems found neither lies over the other, as a tilde's
func (p *pen) beside(a, b stem) bool {
	over, under := p.edges[a.ends], p.edges[b.begins]
	return min(over.hi, under.hi) <= max(over.lo, under.lo)
}

// flat is how far apart on an axis two points on one edge lie at most
func flat(wide int32) int32 { return wide / 200 }

// stroke finds the outline's stems, upright ones or level: an edge where ink begins and the
// nearest that faces it where it ends, and of those that lie over each other the longest
func (p *pen) stroke(way int, wide int32) {
	p.edges, p.stems = p.edges[:0], p.stems[:0]
	first := 0
	for _, end := range p.ends {
		contour := p.points[first:end]
		if first = end; len(contour) < 3 {
			continue
		}
		// Ink lies right of the way a contour goes: past an edge that goes up, or to the left
		on := func(i int) (at, along int32) {
			if q := contour[i%len(contour)]; way == 0 {
				return q.x, q.y
			} else {
				return q.y, -q.x
			}
		}
		start := 0
		for i := range contour { // a point at another place than the one before it, so that no edge is cut
			at, _ := on(i)
			if was, _ := on(i + len(contour) - 1); max(at-was, was-at) > flat(wide) {
				start = i
				break
			}
		}
		for i := start; i < start+len(contour); {
			at, from := on(i)
			last, to, next := at, from, i+1
			long, lies := int32(0), at // where its longest piece does
			for ; next <= start+len(contour); next++ {
				a, b := on(next)
				if max(a-at, at-a) > flat(wide) || to != from && (b > to) != (to > from) {
					break
				}
				if piece := max(b-to, to-b); piece > long {
					long, lies = piece, (a+last)/2
				}
				last, to = a, b
			}
			if max(to-from, from-to) >= wide/14 {
				p.edges = append(p.edges, edge{lies, min(from, to), max(from, to), to > from})
			}
			i = max(next-1, i+1)
		}
	}
	for i, a := range p.edges {
		if !a.begins {
			continue
		}
		s := stem{from: a.at, to: a.at + wide/3, begins: int32(i)}
		for i, b := range p.edges {
			long := min(a.hi, b.hi) - max(a.lo, b.lo)
			if !b.begins && b.at > a.at && b.at < s.to && long >= wide/30 && 4*long >= min(a.hi-a.lo, b.hi-b.lo) {
				s.to, s.long, s.ends = b.at, long, int32(i)
			}
		}
		if s.long > 0 {
			p.stems = append(p.stems, s)
		}
	}
	slices.SortFunc(p.stems, func(a, b stem) int { return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(a.to, b.to)) })
	n := 0
	for _, s := range p.stems {
		if n > 0 && s.from < p.stems[n-1].to {
			if s.long > p.stems[n-1].long {
				p.stems[n-1] = s
			}
			continue
		}
		p.stems[n] = s
		n++
	}
	p.stems = p.stems[:n]
}

// thick is a stroke's pixels: thin at least, and past one a share of the next left out where it
// would be the faintest or taken whole where it nearly is, as from three on
func thick(w, thin int32) int32 {
	switch part := w % one; {
	case w < one:
		return max(w, thin)
	case w >= 3*one:
		return whole(w)
	case part < one*5/32:
		return w - part
	case part >= one*27/32:
		return w - part + one
	}
	return w
}

// pinned is where a place goes that is one of the heights letters share, or as far past it as a
// round letter's is
func pinned(zones []node, v, wide int32) (to int32, ok bool) {
	for _, z := range zones {
		past := v - z.from
		if z.from <= 0 {
			past = -past
		}
		if past >= -flat(wide) && past <= wide/36 {
			return z.to, true
		}
	}
	return 0, false
}

// place lays an axis' stems on whole pixels, those outmost first and each between them where a
// whole one stays clear beside it, and the glyph's ends: on a height letters share, or on the
// cell's edge where the glyph reaches that or would pass it
func (p *pen) place(way int, axis *axis, wide int32) {
	nodes, px, zones := p.nodes[way][:0], axis.scale.of, axis.zones[:0]
	if way == 1 {
		zones = axis.zones[:]
	}
	foot, top := axis.edges[0], axis.edges[1]
	low, high := node{from: 1 << 30}, node{from: -1 << 30}
	for _, q := range p.points {
		v := q.x
		if way == 1 {
			v = q.y
		}
		low.from, high.from = min(low.from, v), max(high.from, v)
	}
	var lowHeld, highHeld bool // each has its place
	if low.to, lowHeld = pinned(zones, low.from, wide); !lowHeld || low.to < foot.to {
		low.to, lowHeld = foot.to, lowHeld || low.from <= foot.from || px(low.from) < foot.to
	}
	if high.to, highHeld = pinned(zones, high.from, wide); !highHeld || high.to > top.to {
		high.to, highHeld = top.to, highHeld || high.from >= top.from || px(high.from) > top.to
	}
	lay := func(s stem) (at, w int32) { // where its first pixel starts, and how wide it is
		w = thick(px(s.to)-px(s.from), axis.thin)
		at = whole((px(s.from) + px(s.to) - w) / 2)
		if to, ok := pinned(zones, s.from, wide); ok {
			at = to
		} else if to, ok := pinned(zones, s.to, wide); ok {
			at = to - w
		}
		if highHeld && high.from-s.to <= flat(wide) {
			at = high.to - w
		}
		if lowHeld && s.from-low.from <= flat(wide) {
			at = low.to
		}
		return max(min(at, top.to-w), foot.to), w
	}
	gap := func(a, b stem) int32 { // what stays clear between two: a pixel where there was most of one
		if px(b.from)-px(a.to) <= one*2/5 || axis.thin < one && p.beside(a, b) {
			return 0
		}
		return one
	}
	add := func(s stem, at, w int32) { nodes = append(nodes, node{s.from, at}, node{s.to, at + w}) }
	up := func(v int32) int32 { return (v + one - 1) &^ (one - 1) } // to a whole pixel
	if n := len(p.stems); n > 0 {
		was, last := p.stems[0], p.stems[n-1]
		at, w := lay(was)
		end, wide := lay(last)
		if clear := gap(was, last); n > 1 && end < at+w+clear {
			// Apart, or where the cell has no room for that the first moved back
			end = min(up(at+w+clear), (top.to-wide)&^(one-1))
			at = max(min(at, (end-clear-w)&^(one-1)), foot.to)
		}
		add(was, at, w)
		if n > 1 && end >= at+w {
			for _, s := range p.stems[1 : n-1] {
				from, room := nodes[len(nodes)-1].to+gap(was, s), end-gap(s, last)
				at, w := lay(s)
				if at = max(at, up(from)); at+w > room {
					at = (room - w) &^ (one - 1)
				}
				if at >= from {
					add(s, at, w)
					was = s
				}
			}
			add(last, end, wide)
		}
	}
	// What the stems moved past the cell is held too, and what holding the other end did
	for range 2 {
		if n := len(nodes); lowHeld || laid(nodes, axis.scale, low.from) < foot.to {
			if n == 0 {
				nodes = append(nodes, low)
			} else if low.from < nodes[0].from {
				nodes = slices.Insert(nodes, 0, node{low.from, min(low.to, nodes[0].to)})
			}
		}
		if n := len(nodes); highHeld || laid(nodes, axis.scale, high.from) > top.to {
			if n == 0 {
				nodes = append(nodes, high)
			} else if last := nodes[n-1]; high.from > last.from {
				nodes = append(nodes, node{high.from, max(high.to, last.to)})
			}
		}
	}
	p.nodes[way] = nodes
}

// fill writes the share of each pixel of a box w by h the outline covers, by a quarter of the
// shades, and reports whether it covers any
func (p *pen) fill(mask []byte, w, h int) (inked bool) {
	p.sums = slices.Grow(p.sums[:0], (w+2)*h)[:(w+2)*h]
	clear(p.sums)
	first := 0
	for _, end := range p.ends {
		contour := p.points[first:end]
		first = end
		if len(contour) == 0 {
			continue
		}
		at := onto(contour, len(contour)-1)
		for i, q := range contour {
			next := onto(contour, i)
			if q.on {
				p.line(at, next, w, h)
			} else {
				p.curve(at, q, next, w, h)
			}
			at = next
		}
	}
	const all = 2 * one * one // a pixel's sum
	for y := range h {
		sum, row := int32(0), p.sums[y*(w+2):][:w]
		for x, by := range row {
			sum += by
			level := (min(max(sum, -sum), all)*(shades/coarse) + all/2) / all * coarse
			mask[y*w+x] = byte(level)
			inked = inked || level > 0
		}
	}
	return inked
}

// onto is where the piece of a contour that point i ends or bends comes to: between two points a
// curve bends to it passes midway
func onto(contour []point, i int) point {
	q := contour[i]
	if next := contour[(i+1)%len(contour)]; !q.on && next.on {
		return next
	} else if !q.on {
		return point{(q.x + next.x) / 2, (q.y + next.y) / 2, true}
	}
	return q
}

// curve adds a quadratic curve as lines, as many as keep them within a fortieth of a pixel
func (p *pen) curve(a, b, c point, w, h int) {
	bend, n := max(a.x-2*b.x+c.x, 2*b.x-a.x-c.x)+max(a.y-2*b.y+c.y, 2*b.y-a.y-c.y), int64(1)
	for int64(bend) > 48*n*n {
		n++
	}
	at := a
	for t := int64(1); t < n; t++ {
		u, d := n-t, n*n
		next := point{x: int32((u*u*int64(a.x) + 2*u*t*int64(b.x) + t*t*int64(c.x)) / d),
			y: int32((u*u*int64(a.y) + 2*u*t*int64(b.y) + t*t*int64(c.y)) / d)}
		p.line(at, next, w, h)
		at = next
	}
	p.line(at, c, w, h)
}

// line adds what lies right of a line, row by row, less where it goes up
func (p *pen) line(a, b point, w, h int) {
	down := int32(1)
	if a.y > b.y {
		a, b, down = b, a, -1
	}
	y, foot := max(a.y, 0), min(b.y, int32(h)*one)
	if y >= foot {
		return
	}
	dx, dy := int64(b.x-a.x), int64(b.y-a.y)
	x := a.x + int32(dx*int64(y-a.y)/dy)
	for y < foot {
		next := min(y&^(one-1)+one, foot)
		to := b.x
		if next < b.y {
			to = a.x + int32(dx*int64(next-a.y)/dy)
		}
		slope(p.sums[int(y/one)*(w+2):][:w+2], x, to, (next-y)*down)
		x, y = to, next
	}
}

// slope adds a line within a row from x to to, tall of its 256ths, to the sums of the pixels it
// crosses: all of what is right of it counts, and of its own what it leaves there
func slope(row []int32, x, to, tall int32) {
	if x > to {
		x, to = to, x
	}
	from, done := x, int32(0)
	for {
		cut, upto := min(from&^(one-1)+one, to), tall
		if cut < to {
			upto = int32(int64(tall) * int64(cut-x) / int64(to-x))
		}
		switch i := int(from >> 8); {
		case i < 0:
			row[0] += 2 * one * (upto - done)
		case i < len(row)-2:
			left := from + cut - 2*int32(i)*one // twice its own mean, from the pixel's left
			row[i] += (upto - done) * (2*one - left)
			row[i+1] += (upto - done) * left
		}
		if cut == to {
			return
		}
		from, done = cut, upto
	}
}
