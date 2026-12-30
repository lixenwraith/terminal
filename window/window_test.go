//go:build linux || freebsd || windows

package window

import (
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/atlas"
	"github.com/lixenwraith/terminal/glyph"
)

// What a Terminal over the window finds on it by assertion, where a method that is
// not as it asks would be passed over without a word
var _ interface {
	terminal.Host
	FlushExtras([]terminal.Cell, [][]terminal.Extra, int, int)
	SetCluster(rune, string)
	SetCursor(terminal.Cursor)
	SetTitle(string)
	Copy(terminal.Selection, string) bool
	Bell()
	Suspend() error
	Close()
} = (*Window)(nil)

// TestAPixelMapsToTheCellDrawnUnderIt: at scale 2 a cell covers twice the pixels of
// the font's own cell each way, Hack's 12 by 24, the frame drawn centered,
// and a pixel in the margin takes the nearest edge cell
func TestAPixelMapsToTheCellDrawnUnderIt(t *testing.T) {
	w := newWindow(Config{Font: atlas.Hack(), Cols: 10, Rows: 5, Scale: 2})
	w.raster.Flush(make([]terminal.Cell, 10*5), 10, 5)
	w.winW, w.winH = 10*24+6, 5*48+4 // a margin of 3 pixels left and right, 2 above and below
	for _, c := range []struct{ px, py, x, y int }{
		{3, 2, 0, 0}, {3 + 24*4 + 23, 2 + 48*2 + 47, 4, 2}, {3 + 24*5, 2 + 48, 5, 1},
		{0, 0, 0, 0}, {w.winW - 1, w.winH - 1, 9, 4},
	} {
		if x, y := w.cellAt(c.px, c.py); x != c.x || y != c.y {
			t.Errorf("pixel %d,%d is cell %d,%d, want %d,%d", c.px, c.py, x, y, c.x, c.y)
		}
	}
}

// TestTheCursorIsDrawnInTheNextFrame: a cursor set asks for a frame, which draws it
// over its cell, a block as the cell's colors swapped and a bar down its left edge
func TestTheCursorIsDrawnInTheNextFrame(t *testing.T) {
	w := newWindow(Config{Font: atlas.Hack(), Cols: 2, Rows: 1, Scale: 1})
	blank := terminal.Cell{Rune: ' ', Fg: color.RGB{R: 0xff}, Bg: color.RGB{B: 0xff}}
	w.Flush([]terminal.Cell{blank, blank}, 2, 1)
	<-w.ready
	w.rasterize()
	w.SetCursor(terminal.Cursor{X: 1, Visible: true})
	select {
	case <-w.ready:
	default:
		t.Fatal("a cursor set asked for no frame")
	}
	cw, _ := w.raster.Cell()
	const red, blue = "\xff\x00\x00\xff", "\x00\x00\xff\xff"
	drawn := func(what, second, last string) {
		t.Helper()
		w.rasterize()
		at := func(x int) string { return string(w.raster.Pix()[4*x:][:4]) }
		if at(0) != blue || at(cw) != second || at(2*cw-1) != last {
			t.Errorf("under %s the cells' first pixels are %x and %x, the last %x", what, at(0), at(cw), at(2*cw-1))
		}
	}
	drawn("a block", red, red)
	w.SetCursor(terminal.Cursor{X: 1, Visible: true, Shape: terminal.CursorBar})
	drawn("a bar", red, blue)
}

// TestAZoomStepScalesTheWindowsCell: a zoom step scales the cell within the range
// and never under the font's smallest, the grid the window's pixels hold following and
// the raster drawing it; a step of 0 puts the font's own cell back
func TestAZoomStepScalesTheWindowsCell(t *testing.T) {
	const in, out = zoomStep, 1 / zoomStep
	w := newWindow(Config{Font: atlas.Hack(), Cols: 40, Rows: 20, Scale: 2, Zoom: glyph.Zoom{Least: 4, Most: 40, Step: 0.5}})
	w.winW, w.winH = 40*24, 20*48
	for _, c := range []struct {
		by         float64
		moved      bool
		dp         float64
		cw, ch     int
		cols, rows int
	}{
		{in, true, 26.5, 27, 54, 35, 17}, // from the font's own, 24 dp
		{100, true, 40, 40, 80, 24, 12},  // to the most
		{in, false, 40, 40, 80, 24, 12},  // and no further
		{0.25, true, 10, 10, 20, 96, 48}, // under the font's own
		{0.01, true, 4, 4, 8, 240, 120},  // to the smallest cell's pixels, the least
		{out, false, 4, 4, 8, 240, 120},  // and never under them
		{0, true, 0, 24, 48, 40, 20},     // back to the font's own
		{0, false, 0, 24, 48, 40, 20},    // where it already is
		{out, true, 22, 22, 44, 43, 21},  // a step out
	} {
		moved := w.rescale(c.by)
		w.regrid()
		cols, rows := w.Size()
		w.raster.Flush(make([]terminal.Cell, 1), 1, 1)
		pw, ph := w.raster.Bounds()
		if moved != c.moved || w.Cell() != c.dp || w.cw != c.cw || w.ch != c.ch || pw != c.cw || ph != c.ch || cols != c.cols || rows != c.rows {
			t.Fatalf("a step of %v: moved %v to %v dp, a %dx%d cell drawn %dx%d, a %dx%d grid; want %v, %v dp, %dx%d, %dx%d",
				c.by, moved, w.Cell(), w.cw, w.ch, pw, ph, cols, rows, c.moved, c.dp, c.cw, c.ch, c.cols, c.rows)
		}
	}
}

// TestSetCellKeepsToTheFontsRange: a cell a program names holds from the font's
// smallest to four times its own, with no range of the player's, and Cell
// reads it at once, the last of several; the grid follows and has one cell at least.
// The smallest has a pixel less with OddLines
func TestSetCellKeepsToTheFontsRange(t *testing.T) {
	odd := newWindow(Config{Font: atlas.Hack(), Cols: 40, Rows: 20, Scale: 2, OddLines: true})
	odd.SetCell(1)
	if odd.setCell(odd.Cell()); odd.Cell() != 3.5 || odd.cw != 4 || odd.ch != 7 {
		t.Errorf("with OddLines the smallest is %v dp, a %dx%d cell, want 3.5 and 4x7", odd.Cell(), odd.cw, odd.ch)
	}
	w := newWindow(Config{Font: atlas.Hack(), Cols: 40, Rows: 20, Scale: 2})
	for _, c := range []struct {
		ask        float64
		winW, winH int
		dp         float64
		cw, ch     int
		cols, rows int
	}{
		{30, 960, 960, 30, 30, 60, 32, 16},
		{9, 960, 960, 9, 9, 18, 106, 53},
		{1, 960, 960, 4, 4, 8, 240, 120}, // under the smallest cell's pixels
		{math.Inf(-1), 960, 960, 4, 4, 8, 240, 120},
		{97, 960, 960, 96, 96, 192, 10, 5}, // past four of the font's own
		{math.Inf(1), 960, 960, 96, 96, 192, 10, 5},
		{96, 95, 400, 96, 96, 192, 1, 2}, // wider than the window
		{96, 60, 60, 96, 96, 192, 1, 1},
		{0, 960, 960, 0, 24, 48, 40, 20}, // the font's own
		{math.NaN(), 960, 960, 0, 24, 48, 40, 20},
	} {
		w.winW, w.winH = c.winW, c.winH
		w.SetCell(12)
		if w.SetCell(c.ask); w.Cell() != c.dp {
			t.Errorf("a cell of %v dp asked for reads %v, want %v", c.ask, w.Cell(), c.dp)
		}
		<-w.told
		if len(w.told) != 0 || !w.sized {
			t.Fatal("two sizes ahead of a frame told the window's thread more than once, or nothing")
		}
		w.sized = false
		w.setCell(w.Cell())
		w.regrid()
		if cols, rows := w.Size(); w.cw != c.cw || w.ch != c.ch || cols != c.cols || rows != c.rows {
			t.Errorf("%v dp in %dx%d: a %dx%d cell, a %dx%d grid; want %dx%d, %dx%d",
				c.ask, c.winW, c.winH, w.cw, w.ch, cols, rows, c.cw, c.ch, c.cols, c.rows)
		}
	}
}

// TestACellOfTheDisplaysPixelsIsAsManyHigh: a cell n pixels over Density high is n high, at
// every scale a display has, and twice its width; with OddLines an odd n is too, as wide as one
// a pixel less, or under 12 a pixel more
func TestACellOfTheDisplaysPixelsIsAsManyHigh(t *testing.T) {
	for _, density := range []float64{1, 1.25, 1.5, 1.75, 2, 2.25, 2.5, 3, 3.5} {
		for _, odd := range []bool{false, true} {
			w := newWindow(Config{Font: atlas.Hack(), Cols: 40, Rows: 20, OddLines: odd})
			w.density = density // as a display's scale leaves it
			for n := 7; n <= 96; n++ {
				if n%2 > 0 && !odd {
					continue
				}
				wide := n / 2
				if n < 12 {
					wide = (n + 1) / 2
				}
				w.SetCell(float64(n) / w.Density())
				w.setCell(w.Cell())
				if w.ch != n || w.cw != wide {
					t.Errorf("%d pixels at %v to a dp, odd lines %v: a %dx%d cell", n, density, odd, w.cw, w.ch)
				}
			}
		}
	}
}

// player is a program's frames for a test: random cells that each step changes in
// another way
type player struct {
	rng   *rand.Rand
	cells []terminal.Cell
	cols  int
}

func newPlayer(cfg Config) *player {
	p := &player{rand.New(rand.NewPCG(1, 2)), make([]terminal.Cell, cfg.Cols*cfg.Rows), cfg.Cols}
	p.paint(p.cells)
	return p
}

func (p *player) paint(cells []terminal.Cell) {
	for i := range cells {
		cells[i] = terminal.Cell{Rune: 'a' + p.rng.Int32N(26), Fg: color.RGB{R: uint8(p.rng.Uint32()), G: 200},
			Bg: color.RGB{B: uint8(p.rng.Uint32())}}
	}
}

// step changes nothing, a cell, three wherever they fall or every one, moves the
// rows up by one, a new one coming in, or all but the last down by two and changes
// a cell of those besides
func (p *player) step(k int) {
	switch n := len(p.cells); k % 6 {
	case 1, 2:
		for range 2*(k%6) - 1 {
			i := p.rng.IntN(n)
			p.paint(p.cells[i : i+1])
		}
	case 3:
		p.paint(p.cells)
	case 4:
		copy(p.cells, p.cells[p.cols:])
		p.paint(p.cells[n-p.cols:])
	case 5:
		copy(p.cells[2*p.cols:n-p.cols], p.cells)
		p.paint(p.cells[:2*p.cols])
		p.paint(p.cells[3*p.cols:][:1])
	}
}

// marked is a face that draws every rune and cluster but one, each its own pixels
type marked struct{}

const unmarked = '\U000f0000'

func (marked) Cover(mask []byte, runes []rune, _, _, _ int) bool {
	seed := uint64(1)
	for _, r := range runes {
		seed = (seed ^ uint64(r)) * 0x9e3779b97f4a7c15
	}
	for i := range mask {
		mask[i] = byte((seed ^ uint64(i)) * 0xd6e8feb86659fd93 >> 56)
	}
	return runes[0] != unmarked
}

// BenchmarkPresent times a frame through the window: copy, raster or records and the host's
// present, by each presenter it has, finished before the next frame, which changes none of its
// cells, a seventh, every one, or moves them a row, or is all wide runes, each drawn before or
// none. Its shapes are a window's pixels and its cell, the font's own 12x24, twice that, half as
// large again, half as large and the smallest. swap-ns/op is the part GL's swaps took.
func BenchmarkPresent(b *testing.B) {
	for _, shape := range []struct {
		name string
		cfg  Config
	}{
		{"1920x1080/cell=12x24", Config{Cols: 160, Rows: 45}},
		{"3840x2160/cell=12x24", Config{Cols: 320, Rows: 90}},
		{"3840x2160/cell=24x48", Config{Cols: 160, Rows: 45, Scale: 2}},
		{"1908x1080/cell=18x36", Config{Cols: 106, Rows: 30, Cell: 36}},
		{"3834x2160/cell=18x36", Config{Cols: 213, Rows: 60, Cell: 36}},
		{"1920x1080/cell=6x12", Config{Cols: 320, Rows: 90, Cell: 12}},
		{"1920x1078/cell=4x7", Config{Cols: 480, Rows: 154, Cell: 7, OddLines: true}},
	} {
		for _, load := range []struct {
			name  string
			every int // one cell of as many changes, none for 0, or one of those below
		}{{"changed=0%", 0}, {"changed=14%", 7}, {"changed=100%", 1}, {"scrolled=1", rowsMove}, {"wide=kept", wideKept}, {"wide=new", wideNew}} {
			for _, with := range presenters {
				wide := load.every == wideKept || load.every == wideNew
				if wide && (shape.cfg.Cell != 0 || shape.cfg.Scale != 0) {
					continue
				}
				b.Run(fmt.Sprintf("%s/%s/presenter=%s", shape.name, load.name, with), func(b *testing.B) {
					runtime.LockOSThread()
					defer runtime.UnlockOSThread()
					cfg := shape.cfg
					cfg.Title, cfg.Font = "bench", atlas.Hack()
					frames := gameFrames(cfg.Cols*cfg.Rows, max(load.every, 0))
					if wide {
						cfg.Font.Fallback = []glyph.Face{marked{}}
						defer func() { cfg.Font.Fallback = nil }()
						frames = wideFrames(cfg.Cols*cfg.Rows, load.every == wideNew)
					} else if load.every == rowsMove {
						frames[1] = slices.Concat(frames[0][cfg.Cols:], frames[0][:cfg.Cols])
					}
					w, finish := benchWindow(b, cfg, with)
					defer w.release()
					for _, frame := range frames {
						w.Flush(frame, cfg.Cols, cfg.Rows)
						w.present()
					}
					finish() // or the first frame timed waits for these too
					b.ResetTimer()
					swapWait = 0
					for i := range b.N {
						w.Flush(frames[i%len(frames)], cfg.Cols, cfg.Rows)
						w.present()
						finish()
					}
					if swapWait > 0 {
						b.ReportMetric(float64(swapWait)/float64(b.N), "swap-ns/op")
					}
				})
			}
		}
	}
}

// BenchmarkCursor times a frame as BenchmarkPresent does, one under a cursor: standing over a
// letter as each kind and as none, a cell elsewhere changed, and alone changed, moved by a cell
// or in another color where it stands. A row is a line, so a copy for a release that knows no
// color leaves out those that name one.
func BenchmarkCursor(b *testing.B) {
	red, blue := color.RGB{R: 255}, color.RGB{B: 255}
	for _, cfg := range []Config{{Cols: 160, Rows: 45}, {Cols: 320, Rows: 90}} {
		for _, load := range []struct {
			name   string
			is     terminal.Cursor
			or     terminal.Cursor // every other frame's
			cursor bool            // no cell changes
		}{
			{name: "none"},
			{name: "block", is: terminal.Cursor{Visible: true}},
			{name: "underline", is: terminal.Cursor{Visible: true, Shape: terminal.CursorUnderline}},
			{name: "bar", is: terminal.Cursor{Visible: true, Shape: terminal.CursorBar}},
			{name: "bar,color", is: terminal.Cursor{Visible: true, Shape: terminal.CursorBar, Color: red, Colored: true}},
			{name: "hollow", is: terminal.Cursor{Visible: true, Shape: terminal.CursorHollow}},
			{name: "hollow,color", is: terminal.Cursor{Visible: true, Shape: terminal.CursorHollow, Color: red, Colored: true}},
			{name: "block,moved", cursor: true, is: terminal.Cursor{Visible: true}, or: terminal.Cursor{X: 1, Visible: true}},
			{name: "bar,moved", cursor: true, is: terminal.Cursor{Visible: true, Shape: terminal.CursorBar}, or: terminal.Cursor{X: 1, Visible: true, Shape: terminal.CursorBar}},
			{name: "block,recolored", cursor: true, is: terminal.Cursor{Visible: true, Color: red, Colored: true}, or: terminal.Cursor{Visible: true, Color: blue, Colored: true}},
			{name: "bar,recolored", cursor: true, is: terminal.Cursor{Visible: true, Shape: terminal.CursorBar, Color: red, Colored: true}, or: terminal.Cursor{Visible: true, Shape: terminal.CursorBar, Color: blue, Colored: true}},
		} {
			for _, with := range presenters {
				b.Run(fmt.Sprintf("%dx%d/%s/presenter=%s", cfg.Cols*12, cfg.Rows*24, load.name, with), func(b *testing.B) {
					runtime.LockOSThread()
					defer runtime.UnlockOSThread()
					cfg.Title, cfg.Font = "bench", atlas.Hack()
					frames, cursors := gameFrames(cfg.Cols*cfg.Rows, cfg.Cols*cfg.Rows), [2]terminal.Cursor{load.is, load.is}
					if load.cursor {
						frames[1], cursors[1] = frames[0], load.or
					}
					w, finish := benchWindow(b, cfg, with)
					defer w.release()
					show := func(i int) {
						c := cursors[i%2]
						c.X, c.Y = c.X+cfg.Cols/2, cfg.Rows/2
						w.SetCursor(c)
						w.Flush(frames[i%2], cfg.Cols, cfg.Rows)
						w.present()
						finish()
					}
					show(0)
					show(1)
					b.ResetTimer()
					swapWait = 0
					for i := range b.N {
						show(i)
					}
					if swapWait > 0 {
						b.ReportMetric(float64(swapWait)/float64(b.N), "swap-ns/op")
					}
				})
			}
		}
	}
}

// BenchmarkZoom times the first frame of 240x66 cells at a size: one not drawn before, whose
// glyphs are drawn for it, and one come back to, by each presenter. The frame is of 90 letters,
// or of every glyph of Hack's four faces, the most a zoom can ask for.
func BenchmarkZoom(b *testing.B) {
	const cols, rows = 240, 66
	font := atlas.HackFamily()
	every := gameFrames(cols*rows, 0)[0]
	i := 0
	for style, f := range []*glyph.Font{font, font.Bold, font.Italic, font.BoldItalic} {
		for _, r := range f.Runes() {
			every[i].Rune, every[i].Attrs = r, terminal.Attr(style&1)*terminal.AttrBold|terminal.Attr(style>>1)*terminal.AttrItalic
			i++
		}
	}
	for _, height := range []float64{7, 12, 18, 24} {
		for _, load := range []struct {
			name  string
			frame []terminal.Cell
		}{{"letters", gameFrames(cols*rows, 0)[0]}, {"every", every}} {
			for _, again := range []bool{false, true} {
				for _, with := range presenters {
					b.Run(fmt.Sprintf("line=%v/%s/again=%v/presenter=%s", height, load.name, again, with), func(b *testing.B) {
						runtime.LockOSThread()
						defer runtime.UnlockOSThread()
						w, finish := benchWindow(b, Config{Title: "bench", Font: font, Cols: cols, Rows: rows, Cell: height, OddLines: true}, with)
						defer w.release()
						w.Flush(load.frame, cols, rows)
						w.present()
						for b.Loop() {
							b.StopTimer()
							if w.setCell(96); !again {
								w.sizes = glyph.NewTextures(font)
							}
							b.StartTimer()
							w.setCell(height)
							w.recell()
							w.present()
							finish()
						}
					})
				}
			}
		}
	}
}

// swapWait is how long a benchmark's swaps took, each handing on a frame the GPU
// had finished: what a compositor that takes one when it draws makes a frame wait
var swapWait time.Duration

// The loads of BenchmarkPresent that change no cell of so many: a row more at the foot, and
// wide runes in every cell, held since the frame before last or drawn for this one
const rowsMove, wideKept, wideNew = -1, -2, -3

// wideFrames are frames of n cells of wide runes, no two of one alike: two of the same runes, or
// as many of others as leave none of the first held once they are shown
func wideFrames(n int, others bool) (frames [][]terminal.Cell) {
	count, by := 2, 0
	if others {
		count, by = max(3, 1+2*(8<<20/(12*24))/n), n/2
	}
	for k := range count {
		frame := make([]terminal.Cell, n)
		for i := range frame {
			frame[i] = terminal.Cell{Fg: color.RGB{R: uint8(i / 2), G: uint8(200 + k)}, Bg: color.RGB{B: uint8(i / 7)}, Attrs: terminal.AttrSpacer}
			if i%2 == 0 {
				frame[i].Rune, frame[i].Attrs = 0x20000+rune(k*by+i/2), terminal.AttrWide
			}
		}
		frames = append(frames, frame)
	}
	return frames
}

// gameFrames are two frames where every cell has a glyph and a background, as a
// game frame does, differing in one cell of every, in none for 0
func gameFrames(n, every int) [][]terminal.Cell {
	frames := [][]terminal.Cell{make([]terminal.Cell, n), make([]terminal.Cell, n)}
	for i := range n {
		frames[0][i] = terminal.Cell{Rune: rune('!' + i%90), Fg: color.RGB{R: uint8(i), G: 200}, Bg: color.RGB{B: uint8(i / 7)}}
		frames[1][i] = frames[0][i]
		if every > 0 && i%every == 0 {
			frames[1][i].Rune, frames[1][i].Fg = '#', color.RGB{G: uint8(i)}
		}
	}
	return frames
}
