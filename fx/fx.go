// Package fx is a picture in light: a frame cast a pixel at a time, drawn over
// by depth with lines, flares, smoke and spheres, then finished and toned to
// cells of half blocks. A pixel is a cell's column wide and half its row high.
// What there is to draw is its caller's to say.
package fx

import (
	"runtime"
	"sync"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// Picture is a frame in light with its depths: set whole, drawn over by depth,
// presented. It is one goroutine's to use, and not to copy once it has cast.
type Picture struct {
	W, H  int     // in pixels: a cell's column wide, half its row high
	Focal float64 // the pixels a unit spans at depth one
	Fog   float64 // the depth over which a drawn light falls to 1/e; 0 is none
	Time  float64 // seconds, for what drifts

	Light []color.Light // each pixel's light, row by row from the top: Light[y*W+x]
	Depth []float32     // how far off what it shows stands, along the view
	Mark  []uint8       // what that is, as its program numbers it

	shown  []color.Light // the picture presented
	last   []color.Light // and the one before it, which blur keeps part of
	lit    []color.Light // a glow's light
	spread []color.Light // and its room to spread
	veils  []veil        // the frame's smoke, then that of each Bare under way, one within the other
	bare   int           // how many Bares deep what is drawn now is

	crew  chan band      // the workers' bands: as many workers as it holds
	wait  sync.WaitGroup // for the bands they have
	guard sync.Mutex     // of fault, which bands may set at once
	fault any            // a band's panic, kept for the caller

	cast  func(y0, y1 int) // what Rows runs
	grade Grade            // what Present finishes by,
	cells []terminal.Cell  // into,
	todo  [7]stage         // in these stages,
	run   []stage          // these of them under way
}

// Fit sizes the picture to a screen of cells, and reports whether it has a pixel.
func (p *Picture) Fit(cols, rows int) bool {
	cols, rows = max(cols, 0), max(rows, 0)
	if n := cols * 2 * rows; p.W != cols || p.H != 2*rows {
		p.W, p.H = cols, 2*rows
		p.Light, p.shown, p.last, p.lit, p.spread = make([]color.Light, n), make([]color.Light, n), make([]color.Light, n), make([]color.Light, n), make([]color.Light, n)
		p.Depth, p.Mark = make([]float32, n), make([]uint8, n)
		p.veils = append(p.veils[:0], veil{part: make([]float32, n), at: make([]float32, n)})
	}
	return len(p.Light) > 0
}

// Rows runs cast over all the rows in bands, a processor each, and returns when
// every band has: a band's panic is raised here then. A frame begins with it:
// the smoke of the last hangs no more. cast goes to other goroutines, so a
// closure made for each call is an allocation: keep one from frame to frame.
func (p *Picture) Rows(cast func(y0, y1 int)) {
	p.cast = cast
	p.bands(p.H, (*Picture).casts)
	p.cast = nil
	if len(p.veils) > 0 {
		p.veils[0].hung = false
	}
}

func (p *Picture) casts(y0, y1 int) { p.cast(y0, y1) }

// Close ends the picture's workers. One not closed leaks them, parked, until
// the process ends.
func (p *Picture) Close() {
	if p.crew != nil {
		close(p.crew)
		p.crew = nil
	}
}

// band is a run of rows and the pass a worker is to make over them.
type band struct {
	p      *Picture
	pass   func(p *Picture, y0, y1 int)
	y0, y1 int
}

// bands makes a pass over the rows from 0 to n in bands of equal rows, each on
// a worker kept parked between passes, and waits: the caller's processor then
// takes the band handed over last at once, which a caller busy with a band of
// its own would leave to be stolen late. One band alone runs here and starts
// no worker. A band's panic is raised here once all have ended.
func (p *Picture) bands(n int, pass func(p *Picture, y0, y1 int)) {
	k := min(runtime.GOMAXPROCS(0), n)
	if k <= 1 {
		if k == 1 {
			pass(p, 0, n)
		}
		return
	}
	if cap(p.crew) < k {
		// Each band has a place in the channel, so that handing it over never waits.
		p.Close()
		p.crew = make(chan band, k)
		for range k {
			go work(p.crew)
		}
	}
	p.wait.Add(k)
	for b := range k {
		p.crew <- band{p, pass, b * n / k, (b + 1) * n / k}
	}
	p.wait.Wait()
	if v := p.fault; v != nil {
		p.fault = nil
		panic(v)
	}
}

// work makes the passes handed to it. It holds no picture between them, so one
// dropped unclosed leaves only its parked workers behind.
func work(crew <-chan band) {
	for b := range crew {
		b.run()
	}
}

// run makes the band's pass, and keeps the first panic of a pass's bands: past
// a worker's goroutine it would end the program with the terminal not given back.
// The band is told done as it unwinds, so one that ends its goroutine is too.
func (b band) run() {
	defer b.p.wait.Done()
	defer func() {
		if v := recover(); v != nil {
			b.p.guard.Lock()
			if b.p.fault == nil {
				b.p.fault = v
			}
			b.p.guard.Unlock()
		}
	}()
	b.pass(b.p, b.y0, b.y1)
}
