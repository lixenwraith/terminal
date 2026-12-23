package fx

import (
	"errors"
	"math"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// every is a grade with all the finishes and each of its figures at work, the
// fringe wide enough to reach from one band's rows into the next's.
var every = Grade{
	Looks: 1<<Finishes - 1, Keep: 0.5, Flash: color.Light{R: 0.3, G: 0.1, B: 0.2}, Dark: 0.1, Calm: 0.2, Sharp: 3,
	GlowFrom: 0.6, GlowPart: 1, FringeBy: 6, Dim: 0.35, Step: 0.06, Line: 0.55,
}

// rig is a picture and its cells, with a frame to cast: light in grains, a
// wall in steps of depth and a mark to each step.
type rig struct {
	p     Picture
	cells []terminal.Cell
	cast  func(y0, y1 int) // kept from frame to frame, as Rows wants it
	tick  int
}

func newRig(cols, rows int) *rig {
	s := &rig{cells: make([]terminal.Cell, cols*rows)}
	s.p.Fit(cols, rows)
	s.p.Focal, s.p.Fog = 60, 30
	s.cast = func(y0, y1 int) {
		p := &s.p
		for i := y0 * p.W; i < y1*p.W; i++ {
			h, step := mix64(uint64(i)+uint64(s.tick)<<32), i%p.W/9+i/p.W/7
			p.Light[i] = color.Light{R: float32(h&0xff) / 160, G: float32(h>>8&0xff) / 200, B: float32(h>>16&0xff) / 120}
			p.Depth[i], p.Mark[i] = 12+6*float32(step&1), uint8(1+step%5)
		}
	}
	return s
}

// frame casts the next frame, draws one of each thing over it and presents it.
func (s *rig) frame(g *Grade) {
	p, c := &s.p, color.Light{R: 1.2, G: 0.5, B: 2}
	s.tick++
	p.Time = float64(s.tick) / 60
	p.Rows(s.cast)
	p.Edges(g)
	p.Smog(Point{-1, 0.5, 8}, 2, 0.6, c.Scale(0.1), 7)
	p.Shade(Point{2, -1, 9}, 1.5, 0.7, c.Scale(0.2))
	p.Line(Point{-4, -2, 10}, Point{5, 2, 6}, 0.1, c, Neon)
	p.Flare(Point{1, 1, 7}, 0.4, c)
	p.Halo(Point{-2, 1, 6}, 0.8, c)
	p.Bare(func() {
		p.Rift(Point{-3, 2, 9}, Point{3, -2, 9}, 0.2, 0.9)
		p.Line(Point{-3, 2, 9}, Point{3, -2, 9}, 0.3, c, Plain)
	})
	Arc(Point{-5, 3, 11}, Point{4, -3, 5}, 5, 0.6, uint64(s.tick), func(a, b Point) { p.Line(a, b, 0.05, c, Neon) })
	p.Orb(Point{0.5, -0.5, 5}, 0.8, 9, func(n Point) color.Light { return c.Scale(0.4 - 0.6*n.Z) })
	p.Orb(Point{3, 2, 400}, 0.5, 9, func(Point) color.Light { return c })
	p.Present(s.cells, g)
}

// four gives a test four processors, for four bands, and skips it on a host
// that gives a program one.
func four(t *testing.T) {
	old := runtime.GOMAXPROCS(4)
	t.Cleanup(func() { runtime.GOMAXPROCS(old) })
	if runtime.GOMAXPROCS(0) != 4 {
		t.Skip("this host gives a program one processor, where a pass has one band")
	}
}

// bits tells a light from one that only compares equal to it.
func bits(c color.Light) [3]uint32 {
	return [3]uint32{math.Float32bits(c.R), math.Float32bits(c.G), math.Float32bits(c.B)}
}

// shownAt is the color the cells show in the pixel at x, y.
func shownAt(cells []terminal.Cell, w, x, y int) color.RGB {
	if y&1 == 0 {
		return cells[y/2*w+x].Fg
	}
	return cells[y/2*w+x].Bg
}

// A frame is made sixty times a second: what it leaves the collector to clear
// comes back as a pause. testing.AllocsPerRun counts on one processor, where a
// frame has one band and no worker, so the count is made here on four as well.
func TestAFrameAllocatesNothing(t *testing.T) {
	for _, procs := range []int{1, 4} {
		func() {
			defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(procs))
			s := newRig(80, 24)
			defer s.p.Close()
			g := every
			s.frame(&g)
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			before := m.Mallocs
			const runs = 100
			for range runs {
				s.frame(&g)
			}
			runtime.ReadMemStats(&m)
			if n := (m.Mallocs - before) / runs; n != 0 {
				t.Errorf("on %d processors a frame allocates %d times", procs, n)
			}
		}()
	}
}

// A pixel's light comes of its inputs alone, so the bands a pass is cut in,
// and how many, change no bit of it.
func TestBandsGiveTheBitsOfOneBand(t *testing.T) {
	four(t)
	one, many := newRig(80, 24), newRig(80, 24)
	defer many.p.Close()
	for frame := range 3 {
		g := every
		runtime.GOMAXPROCS(1)
		one.frame(&g)
		runtime.GOMAXPROCS(4)
		many.frame(&g)
		if cap(one.p.crew) != 0 || cap(many.p.crew) != 4 {
			t.Fatalf("the pictures have %d and %d workers, not none and 4", cap(one.p.crew), cap(many.p.crew))
		}
		for i, c := range one.cells {
			if c != many.cells[i] {
				t.Fatalf("frame %d, cell %d: %+v in one band, %+v in four", frame, i, c, many.cells[i])
			}
		}
		for i, c := range one.p.Light {
			if d := many.p.Light[i]; bits(c) != bits(d) {
				t.Fatalf("frame %d, pixel %d: light %v in one band, %v in four", frame, i, c, d)
			}
		}
	}
}

// A terminal is sent a blank as its background alone, and a run of them as one:
// a cell is a half block only where its two pixels differ.
func TestACellOfOneColorStaysBlank(t *testing.T) {
	var p Picture
	defer p.Close()
	p.Fit(2, 1)
	up, low := color.RGB{R: 200, G: 100, B: 50}, color.RGB{R: 10, G: 20, B: 30}
	p.Light[0], p.Light[2] = color.Lit(up), color.Lit(up)
	p.Light[1], p.Light[3] = color.Lit(up), color.Lit(low)
	cells := make([]terminal.Cell, 2)
	p.Present(cells, &Grade{})
	if want := (terminal.Cell{Rune: ' ', Fg: up, Bg: up}); cells[0] != want {
		t.Errorf("a cell of one color is %+v, not %+v", cells[0], want)
	}
	if want := (terminal.Cell{Rune: '▀', Fg: up, Bg: low}); cells[1] != want {
		t.Errorf("a cell of two colors is %+v, not %+v", cells[1], want)
	}
}

// The light color.Lit gives tones a hair under its color's byte, and the
// picture's rounding brings it back, dithered or plain. A channel's brightest
// is left out: no light tones to it, and a dither shows it as 254 and 255.
func TestALitColorShowsAsItself(t *testing.T) {
	var p Picture
	defer p.Close()
	p.Fit(60, 34)
	want := func(x, y int) color.RGB {
		v := y/4*15 + x/4 // a block of the dither's four by four to each value
		return color.RGB{R: uint8(v), G: uint8(254 - v), B: uint8((v + 100) % 255)}
	}
	cells := make([]terminal.Cell, 60*34)
	for _, looks := range []Looks{0, 1 << Dither} {
		for i := range p.Light {
			p.Light[i] = color.Lit(want(i%p.W, i/p.W))
		}
		p.Present(cells, &Grade{Looks: looks})
		for i := range p.Light {
			x, y := i%p.W, i/p.W
			if got := shownAt(cells, p.W, x, y); got != want(x, y) {
				t.Fatalf("looks %06b: the light of %v shows as %v at %d, %d", looks, want(x, y), got, x, y)
			}
		}
	}
}

// A pause draws its frame again and again, to show a finish switched under it:
// held, the last picture is not moved on, so the blur has the same past each time.
func TestAHeldFrameComesOutTheSame(t *testing.T) {
	s := newRig(40, 12)
	defer s.p.Close()
	g := every
	s.frame(&g)
	s.frame(&g)
	first := slices.Clone(s.cells)
	g.Held = true
	s.tick--
	s.frame(&g)
	if !slices.Equal(s.cells, first) {
		t.Error("a frame drawn again, held, shows other cells")
	}
	g.Held = false
	s.tick--
	s.frame(&g)
	if slices.Equal(s.cells, first) {
		t.Error("a frame drawn again, not held, shows the same cells: its blur kept nothing")
	}
}

// What is drawn stands at a depth, and a wall nearer than that hides it: no
// pixel of the wall's is lit, dimmed, set back or marked.
func TestNothingIsDrawnBehindAWall(t *testing.T) {
	at, to, c := Point{0.5, -0.5, 6}, Point{-2, 1, 8}, color.Light{R: 1, G: 2, B: 3}
	things := []struct {
		name string
		draw func(p *Picture)
	}{
		{"Line", func(p *Picture) { p.Line(at, to, 0.2, c, Neon) }},
		{"Flare", func(p *Picture) { p.Flare(at, 0.5, c) }},
		{"Halo", func(p *Picture) { p.Halo(at, 1, c) }},
		{"Shade", func(p *Picture) { p.Shade(at, 1, 0.5, c) }},
		{"Smog", func(p *Picture) { p.Smog(at, 1, 0.5, c, 1) }},
		{"Rift", func(p *Picture) { p.Rift(at, to, 0.2, 0.5) }},
		{"Orb", func(p *Picture) { p.Orb(at, 1, 9, func(Point) color.Light { return c }) }},
	}
	for _, thing := range things {
		for _, wall := range []float32{100, 3} {
			var p Picture
			p.Fit(40, 12)
			p.Focal = 20
			for i := range p.Light {
				p.Light[i], p.Depth[i], p.Mark[i] = color.Light{R: 0.5, G: 0.5, B: 0.5}, wall, 1
			}
			light, depth, mark := slices.Clone(p.Light), slices.Clone(p.Depth), slices.Clone(p.Mark)
			thing.draw(&p)
			same := slices.Equal(p.Light, light) && slices.Equal(p.Depth, depth) && slices.Equal(p.Mark, mark)
			if hidden := wall < 5; same != hidden {
				t.Errorf("%s behind a wall at %v: the picture is left as it was: %v", thing.name, wall, same)
			}
		}
	}
}

// A panic on a worker's goroutine would end the program there, past the recover
// that gives a program's terminal back: it is the caller's to meet, and only
// once no band is left casting into a picture its caller thinks it has back.
func TestAPanicInABandReachesTheCaller(t *testing.T) {
	four(t)
	var p Picture
	defer p.Close()
	p.Fit(8, 8)
	slip, slipped := errors.New("a slip in a band"), make(chan struct{})
	var cast atomic.Int64
	func() {
		defer func() {
			if got := recover(); got != slip {
				t.Errorf("the caller recovers %v, not %v", got, slip)
			}
		}()
		p.Rows(func(y0, y1 int) {
			if y1 == p.H { // the last band
				close(slipped)
				panic(slip)
			}
			<-slipped
			time.Sleep(time.Millisecond) // the panic is kept by now, and these bands not yet done
			cast.Add(int64(y1 - y0))
		})
		t.Error("Rows returned")
	}()
	if got, want := cast.Load(), int64(p.H-p.H/4); got != want {
		t.Errorf("the other bands had cast %d rows of their %d when the panic was raised", got, want)
	}
	cast.Store(0)
	p.Rows(func(y0, y1 int) { cast.Add(int64(y1 - y0)) })
	if got := cast.Load(); got != int64(p.H) {
		t.Errorf("after a panic, %d rows of %d are cast", got, p.H)
	}
}

// names are the finishes as a benchmark lists them.
var names = [Finishes]string{Blur: "blur", Glow: "glow", Fringe: "fringe", Dither: "dither", Vignette: "vignette", Edge: "edge"}

// BenchmarkPresent is what a frame of 191 by 49 cells costs to finish. Each run
// casts the frame's light anew through Rows, as a frame does: glow and edge
// leave theirs in it. A run's time is both; µs/present is the finish alone,
// Edges and Present.
func BenchmarkPresent(b *testing.B) {
	s := newRig(191, 49)
	defer s.p.Close()
	s.frame(&Grade{})
	light := slices.Clone(s.p.Light)
	set := func(y0, y1 int) { copy(s.p.Light[y0*s.p.W:y1*s.p.W], light[y0*s.p.W:y1*s.p.W]) }
	run := func(name string, looks Looks) {
		b.Run(name, func(b *testing.B) {
			g := Usual
			g.Looks, g.Keep = looks, 0.35
			var spent time.Duration
			for b.Loop() {
				s.p.Rows(set)
				start := time.Now()
				s.p.Edges(&g)
				s.p.Present(s.cells, &g)
				spent += time.Since(start)
			}
			b.ReportMetric(float64(spent.Nanoseconds())/1e3/float64(b.N), "µs/present")
		})
	}
	run("plain", 0)
	for f, name := range names {
		run(name, 1<<f)
	}
	run("default", 1<<Blur|1<<Dither|1<<Vignette)
}

// BenchmarkRows is the bare hand-off: what a pass costs before it casts a
// pixel. It leaves out the wait for other processors to wake, which bands with
// nothing to do never need.
func BenchmarkRows(b *testing.B) {
	var p Picture
	defer p.Close()
	p.Fit(191, 49)
	cast := func(y0, y1 int) {}
	for b.Loop() {
		p.Rows(cast)
	}
}

// A point at the eye, a size without end and what is no number make spans no
// loop can run: each thing drawn with them returns, and leaves no light that is
// no number behind.
func TestWhatIsNoNumberDrawsNothingAmiss(t *testing.T) {
	s := newRig(40, 12)
	p, c := &s.p, color.Light{R: 1, G: 0.5, B: 2}
	p.Rows(s.cast)
	odd := []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64, -math.MaxFloat64, 0, -1}
	shade := func(Point) color.Light { return c }
	for _, v := range odd {
		for _, w := range odd {
			for _, f := range []float64{60, v} {
				p.Focal = f
				at, far, mid := Point{v, w, 5}, Point{w, v, v}, Point{0.5, 0.5, 5}
				p.Line(at, far, 0.1, c, Neon)
				p.Line(mid, at, v, c, Plain)
				p.Flare(at, 0.5, c)
				p.Flare(far, w, c)
				p.Halo(at, w, c)
				p.Shade(far, v, 0.5, c)
				p.Smog(at, w, 0.5, c, 1)
				p.Rift(at, far, v, 0.5)
				p.Orb(at, 0.5, 1, shade)
				p.Orb(mid, v, 1, shade)
			}
		}
	}
	for i, l := range p.Light {
		if !(l.Peak() < math.MaxFloat32) || !(l.R == l.R && l.G == l.G && l.B == l.B) {
			t.Fatalf("pixel %d is left with light %v", i, l)
		}
	}
}

// Smoke hung before a Bare dims what is drawn behind it after the Bare as well,
// whatever dimmed within it; what dimmed within it dims what the Bare draws
// behind it after, and nothing once the Bare is over. So does a Bare in a Bare.
func TestSmokeHangsOnAfterABareAndABaresNoLonger(t *testing.T) {
	const (
		smoke  = 1 << iota // smoke hung before all
		rift               // a Bare that dims, drawn before the light
		within             // the light drawn within that Bare, behind what it dimmed
		nested             // and a Bare that dims within it, before the light
	)
	lit := func(how int) color.Light {
		var p Picture
		defer p.Close()
		p.Fit(20, 10)
		p.Focal = 20
		p.Rows(func(y0, y1 int) {
			for i := y0 * p.W; i < y1*p.W; i++ {
				p.Light[i], p.Depth[i] = color.Light{}, 50
			}
		})
		cut := func() { p.Rift(Point{-1, 0, 4}, Point{1, 0, 4}, 0.5, 0.9) }
		flare := func() { p.Flare(Point{0, 0, 10}, 1, color.Light{R: 1, G: 1, B: 1}) }
		if how&smoke != 0 {
			p.Shade(Point{0, 0, 5}, 3, 0.8, color.Light{})
		}
		switch {
		case how&within != 0:
			p.Bare(func() {
				cut()
				if how&nested != 0 {
					p.Bare(cut)
				}
				flare()
			})
		case how&rift != 0:
			p.Bare(cut)
			flare()
		default:
			flare()
		}
		return p.Light[(p.H/2)*p.W+p.W/2]
	}
	clear, veiled, cut := lit(0), lit(smoke), lit(rift|within)
	if !(veiled.R < clear.R) || !(cut.R < clear.R) || veiled == cut {
		t.Fatalf("smoke dims nothing, or all alike: %v with none, %v behind a ball, %v behind a rift in its Bare", clear, veiled, cut)
	}
	for _, c := range []struct {
		name string
		how  int
		want color.Light
	}{
		{"behind the frame's smoke, after a Bare that dimmed", smoke | rift, veiled},
		{"behind no smoke, after a Bare that dimmed", rift, clear},
		{"in a Bare, behind what it dimmed, with smoke hung before it", smoke | rift | within, cut},
		{"in a Bare, behind what it dimmed, after a Bare within it dimmed", rift | within | nested, cut},
	} {
		if got := lit(c.how); got != c.want {
			t.Errorf("a light %s is %v, want %v", c.name, got, c.want)
		}
	}
}

// A kept picture that runs down to nothing is nothing: left to halve for ever it
// would turn subnormal, and every frame after would crawl.
func TestAKeptPictureRunsDownToNone(t *testing.T) {
	var p Picture
	defer p.Close()
	p.Fit(8, 4)
	cells := make([]terminal.Cell, 8*4)
	g := Grade{Looks: 1 << Blur, Keep: 0.5}
	fill := func(l color.Light) {
		p.Rows(func(y0, y1 int) {
			for i := y0 * p.W; i < y1*p.W; i++ {
				p.Light[i], p.Depth[i] = l, 10
			}
		})
	}
	fill(color.Light{R: 1, G: float32(math.NaN()), B: float32(math.Inf(1))})
	p.Present(cells, &g)
	for range 200 {
		fill(color.Light{})
		p.Present(cells, &g)
	}
	for i, l := range p.shown {
		if l != (color.Light{}) {
			t.Fatalf("pixel %d keeps %v of a picture 200 frames gone", i, l)
		}
	}
}

// A kept channel is kept whole from the faintest that counts to the greatest
// there is, of either sign: only what is fainter or no number is let go.
func TestAKeptChannelIsKeptWhereItCounts(t *testing.T) {
	inf, tiny := float32(math.Inf(1)), math.Float32frombits(1)
	under := math.Nextafter32(1e-30, 0)
	for _, v := range []float32{1e-30, 1, 0.003, math.MaxFloat32, -1e-30, -1, -math.MaxFloat32} {
		if got := settle(v); got != v {
			t.Errorf("%g is kept as %g", v, got)
		}
	}
	for _, v := range []float32{0, float32(math.Copysign(0, -1)), tiny, -tiny, 1e-38, under, -under, inf, -inf, float32(math.NaN())} {
		if got := settle(v); got != 0 {
			t.Errorf("%g is kept as %g, want none", v, got)
		}
	}
}
