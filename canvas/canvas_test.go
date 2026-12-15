package canvas

import (
	"math"
	"testing"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/tui"
)

var (
	red  = color.RGB{R: 255}
	blue = color.RGB{B: 255}
)

// frame is a region over a buffer of w by h cells of its own
func frame(w, h int) tui.Region {
	return tui.NewRegion(make([]terminal.Cell, w*h), w, 0, 0, w, h)
}

// A canvas larger than its region lands at the region's corner and on no
// cell outside it
func TestACanvasIsClippedToItsRegion(t *testing.T) {
	var p Pixels
	p.Fit(5, 5)
	p.Clear(red)
	var b Braille
	b.Fit(5, 5)
	b.Line(0, 0, b.W-1, b.H-1, red)
	b.Line(0, b.H-1, b.W-1, 0, red)
	var l Light
	l.Fit(5, 5)
	l.Glow(2, 4, 9, red, 1)

	draws := map[string]func(tui.Region){
		"pixels":  p.Draw,
		"braille": b.Draw,
		"light":   func(r tui.Region) { l.Draw(r, nil) },
		"scene":   func(r tui.Region) { l.Draw(r, &p) },
		"shine":   l.Shine,
	}
	for name, draw := range draws {
		root := frame(6, 4)
		draw(root.Sub(2, 1, 2, 2))
		for i, c := range root.Cells {
			x, y := i%6, i/6
			// Braille leaves the cells its lines miss
			if in := x >= 2 && x < 4 && y >= 1 && y < 3; in != (c != terminal.Cell{}) && (!in || name != "braille") {
				t.Errorf("%s: cell %d,%d drawn %v, in the region %v", name, x, y, c != terminal.Cell{}, in)
			}
		}
	}
	draws["pixels"](tui.Region{Cells: make([]terminal.Cell, 3), TotalW: 2, W: 9, H: 9})
}

// A half block's foreground is its upper pixel and its background its lower
func TestPixelsAreTwoToACellTheUpperItsForeground(t *testing.T) {
	var p Pixels
	p.Fit(2, 1)
	p.Set(1, 0, red)
	p.Set(1, 1, blue)
	p.Set(2, 0, red)
	r := frame(2, 1)
	p.Draw(r)
	if got, want := r.Cells[1], (terminal.Cell{Rune: '▀', Fg: red, Bg: blue}); got != want {
		t.Errorf("cell %+v, want %+v", got, want)
	}
	if got, want := r.Cells[0], (terminal.Cell{Rune: '▀'}); got != want {
		t.Errorf("a cell of no pixels set %+v, want %+v", got, want)
	}
}

// Braille lies over what its region shows: a cell with a dot takes the
// pattern in the last dot's color and keeps its background, and a cell
// without one is not touched
func TestBrailleLiesOverWhatItsRegionShows(t *testing.T) {
	under := terminal.Cell{Rune: 'x', Fg: blue, Bg: blue, Attrs: terminal.AttrBold | terminal.AttrFg256}
	r := frame(2, 1)
	r.Cells[0], r.Cells[1] = under, under
	var b Braille
	b.Fit(2, 1)
	b.Dot(0, 0, blue)
	b.Dot(1, 3, red)
	b.Dot(4, 0, red)
	b.Draw(r)
	if got, want := r.Cells[0], (terminal.Cell{Rune: '⢁', Fg: red, Bg: blue, Attrs: terminal.AttrBold}); got != want {
		t.Errorf("a cell with dots %+v, want %+v", got, want)
	}
	if r.Cells[1] != under {
		t.Errorf("a cell without a dot %+v, want it as it was", r.Cells[1])
	}
	b.Clear()
	r.Cells[0] = under
	b.Draw(r)
	if r.Cells[0] != under {
		t.Errorf("a cleared canvas drew %+v", r.Cells[0])
	}
}

// A line sets its two ends and a dot in every row or column between, and one
// with an end gone wild draws nothing
func TestABrailleLineReachesBothItsEnds(t *testing.T) {
	var b Braille
	b.Fit(4, 2)
	b.Line(7, 1, 0, 6, red)
	cols := map[int]bool{}
	for y := range b.H {
		for x := range b.W {
			if b.bits[(y/4)*(b.W/2)+x/2]&dotBit[y%4][x%2] != 0 {
				cols[x] = true
			}
		}
	}
	if b.bits[3]&dotBit[1][1] == 0 || b.bits[4]&dotBit[2][0] == 0 || len(cols) != 8 {
		t.Errorf("ends or columns missing: bits %08b, columns %v", b.bits, cols)
	}
	b.Clear()
	b.Line(0, 0, math.MaxInt32, 3, red)
	for _, m := range b.bits {
		if m != 0 {
			t.Fatalf("a line past any screen drew %08b", b.bits)
		}
	}
}

// Light adds up toward full and never past it, each step brighter, and no
// light shows what is under
func TestLightAddsUpTowardFullAndNeverPast(t *testing.T) {
	var l Light
	l.Fit(1, 1)
	under := color.RGB{R: 10, G: 200, B: 255}
	if got := l.At(0, 0, under); got != under {
		t.Errorf("no light shows %v, want %v", got, under)
	}
	last := under
	for range 40 {
		l.Add(0, 0, color.RGB{R: 255, G: 128}, 0.5)
		got := l.At(0, 0, under)
		if got.R < last.R || got.G < last.G || got.B != 255 {
			t.Fatalf("light went from %v to %v", last, got)
		}
		last = got
	}
	if last.R < 250 || last.G < 250 {
		t.Errorf("forty adds reached %v, want near white", last)
	}
	l.Add(0, 0, red, math.NaN())
	l.Add(0, 0, red, math.Inf(1))
	if got := l.At(0, 0, under); got.R != 255 {
		t.Errorf("light without bound shows %v", got)
	}
}

// Decay fades light and Blur spreads it without making any
func TestDecayFadesAndBlurSpreadsWithoutMakingLight(t *testing.T) {
	var l Light
	l.Fit(3, 2)
	l.Add(1, 1, red, 4)
	sum := func() (s float32) {
		for _, p := range l.P {
			s += p[0] + p[1] + p[2]
		}
		return s
	}
	before := sum()
	l.Blur(0.5)
	if after := sum(); after > before || after < before*0.99 || l.P[1*3+0][0] == 0 {
		t.Errorf("blur took light from %v to %v, a neighbor at %v", before, after, l.P[3][0])
	}
	l.Decay(0.25)
	if after := sum(); math.Abs(float64(after-before*0.75)) > 0.01 {
		t.Errorf("decay by a quarter took light from %v to %v", before, after)
	}
	l.Decay(1)
	if sum() != 0 {
		t.Errorf("decay by all left %v", sum())
	}
}

// Shine lights the cells shown already: a cell keeps its rune, and a color
// that is a palette index or the terminal's own stays as it is
func TestShineKeepsRunesAndTheColorsThatAreNotRGB(t *testing.T) {
	r := frame(3, 1)
	r.Cells[0] = terminal.Cell{Rune: 'a', Fg: color.RGB{R: 100}, Bg: color.RGB{B: 100}}
	r.Cells[1] = terminal.Cell{Rune: 'b', Fg: color.RGB{R: 4}, Attrs: terminal.AttrFg256 | terminal.AttrBgDefault | terminal.AttrBold}
	r.Cells[2] = terminal.Cell{Rune: 'c', Fg: color.RGB{R: 100}}
	var l Light
	l.Fit(2, 1)
	l.Add(0, 0, color.RGB{R: 255, G: 255, B: 255}, 2)
	l.Add(1, 1, color.RGB{R: 255, G: 255, B: 255}, 2)
	l.Shine(r)
	if c := r.Cells[0]; c.Rune != 'a' || c.Fg.R <= 100 || c.Fg.G == 0 || c.Bg.B <= 100 || c.Attrs != 0 {
		t.Errorf("a lit cell is %+v", c)
	}
	if c, want := r.Cells[1], (terminal.Cell{Rune: 'b', Fg: color.RGB{R: 4}, Attrs: terminal.AttrFg256 | terminal.AttrBgDefault | terminal.AttrBold}); c != want {
		t.Errorf("a cell of a palette index on the terminal's own is %+v, want %+v", c, want)
	}
	if c, want := r.Cells[2], (terminal.Cell{Rune: 'c', Fg: color.RGB{R: 100}}); c != want {
		t.Errorf("a cell past the layer is %+v, want %+v", c, want)
	}
}

// Fit keeps what a canvas of the size asked holds, and makes any other anew
func TestFitKeepsACanvasOfTheSizeAsked(t *testing.T) {
	var p Pixels
	var b Braille
	var l Light
	for _, size := range [][2]int{{2, 2}, {2, 2}, {3, 2}, {-1, 2}} {
		kept := p.Get(1, 1) == red && b.bits != nil && b.bits[0] != 0 && l.P[0][0] != 0
		p.Fit(size[0], size[1])
		b.Fit(size[0], size[1])
		l.Fit(size[0], size[1])
		if now := p.Get(1, 1) == red && b.bits[0] != 0 && l.P[0][0] != 0; now != (kept && size == [2]int{2, 2}) {
			t.Errorf("fit to %v kept %v", size, now)
		}
		p.Set(1, 1, red)
		b.Dot(0, 0, red)
		l.Add(0, 0, red, 1)
	}
}

// A frame's drawing allocates nothing once its canvases are sized
func TestDrawingAllocatesNothing(t *testing.T) {
	r := frame(40, 12)
	var p Pixels
	var b Braille
	var l Light
	p.Fit(40, 12)
	b.Fit(40, 12)
	l.Fit(40, 12)
	if n := testing.AllocsPerRun(20, func() {
		p.Fit(40, 12)
		p.Fade(0.1)
		p.Mix(3, 3, red, 0.5)
		b.Clear()
		b.Line(0, 0, 79, 47, red)
		l.Decay(0.2)
		l.Glow(20, 12, 6, red, 1)
		l.Line(0, 0, 39, 23, 3, blue, 1)
		l.Blur(0.3)
		p.Draw(r)
		l.Draw(r, &p)
		l.Draw(r, nil)
		l.Shine(r)
		b.Draw(r)
	}); n != 0 {
		t.Errorf("%v allocations a frame", n)
	}
}
