package glyph

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// strike is a cell size and its glyphs, each as rows of . and #
type strike struct {
	w, h   int
	glyphs map[rune][]string
}

// pack writes a font file of strikes, smallest first, that hold the same runes
func pack(name string, strikes ...strike) []byte {
	le := binary.LittleEndian
	runes := slices.Sorted(maps.Keys(strikes[0].glyphs))
	b := le.AppendUint16(le.AppendUint16([]byte(magic), uint16(len(strikes))), uint16(len(name)))
	b = append(le.AppendUint32(b, uint32(len(runes))), name...)
	b = append(b, 0, 0, 0)[:(len(b)+3)&^3]
	for _, r := range runes {
		b = le.AppendUint32(b, uint32(r))
	}
	for _, s := range strikes {
		b = le.AppendUint16(le.AppendUint16(b, uint16(s.w)), uint16(s.h))
		for _, r := range runes {
			for _, row := range s.glyphs[r] {
				for at := 0; at < s.w; at += 8 {
					var bits byte
					for x, c := range row[at:min(at+8, s.w)] {
						bits |= byte(c&1) << (7 - x) // '#' is odd and '.' even
					}
					b = append(b, bits)
				}
			}
		}
	}
	return b
}

// unpack reads a font back as pack takes it
func unpack(f *Font) []strike {
	strikes := make([]strike, len(f.Strikes()))
	for i, a := range f.Strikes() {
		strikes[i] = strike{a.Width, a.Height, map[rune][]string{}}
		for g, r := range f.Runes() {
			rows := make([]string, a.Height)
			for y := range rows {
				row := fmt.Sprintf("%032b", a.bits(a.glyph(g), y))[:a.Width]
				rows[y] = strings.NewReplacer("0", ".", "1", "#").Replace(row)
			}
			strikes[i].glyphs[r] = rows
		}
	}
	return strikes
}

// twoFile is a face of two strikes, the wider one's rows two bytes each; its dot is
// blank in the smaller
var twoFile = pack("two",
	strike{4, 2, map[rune][]string{
		'x': {"#..#", ".##."},
		'"': {"##..", "...."},
		'.': {"....", "...."},
	}},
	strike{9, 3, map[rune][]string{
		'x': {"##......#", "....#....", "#.......#"},
		'"': {"###...#..", "###......", "........."},
		'.': {".........", ".........", "...#....."},
	}})

// family is a face of two strikes, U+FFFD among its runes, with a bold and an italic
// that hold some of them, the italic in the larger strike alone; its glyphs are
// noise, no two alike and none that a mirrored one would pass for
func family(t testing.TB) *Font {
	rng := rand.New(rand.NewPCG(5, 6))
	face := func(runes string, sizes ...[2]int) *Font {
		var strikes []strike
		for _, size := range sizes {
			s := strike{size[0], size[1], map[rune][]string{}}
			for _, r := range runes {
				for range s.h {
					row := []byte(strings.Repeat(".", s.w))
					for x := range row {
						if r != '.' && rng.IntN(3) == 0 {
							row[x] = '#'
						}
					}
					s.glyphs[r] = append(s.glyphs[r], string(row))
				}
			}
			strikes = append(strikes, s)
		}
		return parse(t, pack("noise", strikes...))
	}
	small, large := [2]int{6, 12}, [2]int{9, 18}
	f := face("x\".y\ufffd", small, large)
	f.Bold, f.Italic = face("xy", small, large), face("x\"", [2]int{7, 12}, large)
	return f
}

// faceFunc is a face of a test's own, its Cover alone
type faceFunc func(mask []byte, runes []rune, width, height, baseline int) bool

func (f faceFunc) Cover(mask []byte, runes []rune, width, height, baseline int) bool {
	return f(mask, runes, width, height, baseline)
}

// share is how much of pixel i of a box shaded covers, no two next to each other alike
func share(i int) byte { return byte(i * 37) }

// shaded is a face of 一 and z alone, which covers most pixels in part
var shaded = faceFunc(func(mask []byte, runes []rune, _, _, _ int) bool {
	if len(runes) != 1 || runes[0] != '一' && runes[0] != 'z' {
		return false
	}
	for i := range mask {
		mask[i] = share(i)
	}
	return true
})

func parse(t testing.TB, file []byte) *Font {
	t.Helper()
	f, err := Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestARasterDrawsTheAtlasInTheCellsColors: a glyph's set bits take the cell's
// foreground and the rest its background, a row wider than a byte running on into
// the next; reverse swaps them and a palette index resolves to xterm's color; a
// cell unchanged since the last frame is not drawn again, until a frame of another
// shape, a Sync or a raster frame of every cell draws them all.
func TestARasterDrawsTheAtlasInTheCellsColors(t *testing.T) {
	f := parse(t, twoFile)
	a := f.Strike(2)
	if f.Len() != 3 || a.Width != 4 || a.Height != 2 || a.Aspect() != 2 || !a.Has('.') || a.Has('y') {
		t.Fatalf("strike %dx%d of a font of %d glyphs", a.Width, a.Height, f.Len())
	}
	r := NewRaster(a)
	fg, bg := color.RGB{R: 255}, color.RGB{B: 255}
	frame := []terminal.Cell{
		{Rune: 'x', Fg: fg, Bg: bg},
		{Rune: 'x', Fg: fg, Bg: bg, Attrs: terminal.AttrReverse},
		{Rune: ' ', Fg: color.RGB{R: 196}, Attrs: terminal.AttrFg256 | terminal.AttrBg256}, // index 196 is pure red; bg index 0 is black
	}
	r.Flush(frame, 3, 1)
	if w, h := r.Bounds(); w != 12 || h != 2 {
		t.Fatalf("bounds %dx%d, want 12x2", w, h)
	}
	at := func(x, y int) color.RGB {
		w, _ := r.Bounds()
		i := (y*w + x) * 4
		return color.RGB{R: r.pix[i], G: r.pix[i+1], B: r.pix[i+2]}
	}
	if at(0, 0) != fg || at(1, 0) != bg || at(1, 1) != fg || at(0, 1) != bg {
		t.Fatalf("cell 0 drew %v %v / %v %v", at(0, 0), at(1, 0), at(0, 1), at(1, 1))
	}
	if at(4, 0) != bg || at(5, 0) != fg {
		t.Fatalf("reversed cell drew %v %v", at(4, 0), at(5, 0))
	}
	if got := at(8, 0); got != (color.RGB{}) {
		t.Fatalf("palette background drew %v, want black", got)
	}

	// The second frame changes one cell; the raster must keep the others as drawn
	frame[2] = terminal.Cell{Rune: '"', Fg: color.RGB{R: 196}, Attrs: terminal.AttrFg256}
	mark := color.RGB{R: 1} // on cell 0, where only drawing the cell again clears it
	r.pix[0] = mark.R
	r.Flush(frame, 3, 1)
	if at(8, 0) != (color.RGB{R: 0xff}) || at(0, 0) != mark {
		t.Fatalf("second frame drew %v and kept %v", at(8, 0), at(0, 0))
	}
	r.Flush(frame, 1, 3)
	if w, h := r.Bounds(); w != 4 || h != 6 || at(0, 0) != fg || at(0, 4) != (color.RGB{R: 0xff}) {
		t.Fatalf("the frame stood on end is %dx%d and drew %v and %v", w, h, at(0, 0), at(0, 4))
	}
	r.pix[0] = mark.R
	r.Sync()
	if r.Flush(frame, 1, 3); at(0, 0) != fg {
		t.Fatal("the frame after a Sync kept a cell as drawn")
	}
	r.pix[0] = mark.R
	if out := r.Frame([]byte{9}, frame, 1, 3, []uint64{0}); at(0, 0) != mark || len(out) != 9+len(r.pix) {
		t.Fatalf("a raster frame of no change is %d bytes and drew %v", len(out), at(0, 0))
	}
	out := r.Frame([]byte{9}, frame, 1, 3, nil)
	if at(0, 0) != fg || !bytes.Equal(out[:9], []byte{9, 1, 0, 0, 0, 3, 0, 0, 0}) || !bytes.Equal(out[9:], r.pix) {
		t.Fatalf("a raster frame of every cell starts % x and drew %v", out[:9], at(0, 0))
	}

	r = NewRaster(f.Strike(3))
	r.Flush(frame, 1, 1)
	if at(1, 0) != fg || at(7, 0) != bg || at(8, 0) != fg || at(4, 1) != fg || at(8, 1) != bg {
		t.Fatalf("the 9 wide x drew %v %v %v / %v %v", at(1, 0), at(7, 0), at(8, 0), at(4, 1), at(8, 1))
	}
}

// TestABGRARasterLaysAPixelOutBlueFirst: once SetBGRA asked, a pixel's bytes are
// its color's blue, green, red and alpha, the frame after it drawn whole
func TestABGRARasterLaysAPixelOutBlueFirst(t *testing.T) {
	r := NewRaster(parse(t, twoFile).Strike(2)) // x's top row is #..#
	frame := []terminal.Cell{{Rune: 'x', Fg: color.RGB{R: 1, G: 2, B: 3}, Bg: color.RGB{R: 4, G: 5, B: 6}}}
	r.Flush(frame, 1, 1)
	r.SetBGRA(true)
	r.Flush(frame, 1, 1)
	if got := r.Pix()[:8]; !bytes.Equal(got, []byte{3, 2, 1, 0xff, 6, 5, 4, 0xff}) {
		t.Fatalf("a set pixel and a clear one are % x, want the foreground's and the background's blue first", got)
	}
}

// scaledFrame is a frame of the fixture's every glyph, one reversed, a blank and a
// rune the font lacks, in colors no two channels of which blend alike
func scaledFrame() ([]terminal.Cell, int, int) {
	fg, bg := color.RGB{R: 200, G: 100}, color.RGB{G: 100, B: 200}
	return []terminal.Cell{
		{Rune: 'x', Fg: fg, Bg: bg}, {Rune: '"', Fg: fg, Bg: bg, Attrs: terminal.AttrReverse},
		{Rune: '.', Fg: fg, Bg: bg}, {Rune: 'y', Fg: fg, Bg: bg},
		{Rune: '"', Fg: fg, Bg: bg}, {Rune: 'x', Fg: color.RGB{R: 196}, Attrs: terminal.AttrFg256 | terminal.AttrBg256},
	}, 3, 2
}

// TestAWholeMultipleOfTheStrikeIsItsPixelsAsBlocks: a cell a whole number of the
// strike's each way is the strike's frame with each pixel a block of that many, as
// nearest scaling gives it, whatever size the raster drew at before
func TestAWholeMultipleOfTheStrikeIsItsPixelsAsBlocks(t *testing.T) {
	cells, cols, rows := scaledFrame()
	for _, a := range parse(t, twoFile).Strikes() {
		own, scaled := NewRaster(a), NewRaster(a)
		own.Flush(cells, cols, rows)
		scaled.SetCell(a.Width+1, a.Height+2) // glyphs scaled for a size that is left
		scaled.Flush(cells, cols, rows)
		const kx, ky = 2, 3
		scaled.SetCell(kx*a.Width, ky*a.Height)
		if w, h := scaled.Bounds(); w != 0 || h != 0 {
			t.Fatalf("a raster told another cell still holds a frame of %dx%d pixels", w, h)
		}
		scaled.Flush(cells, cols, rows)
		w, h := own.Bounds()
		if sw, sh := scaled.Bounds(); sw != kx*w || sh != ky*h {
			t.Fatalf("the frame of %dx%d cells is %dx%d pixels, want %dx%d", kx*a.Width, ky*a.Height, sw, sh, kx*w, ky*h)
		}
		for y := range ky * h {
			for x := range kx * w {
				if got, want := scaled.pix[(y*kx*w+x)*4:][:4], own.pix[(y/ky*w+x/kx)*4:][:4]; !bytes.Equal(got, want) {
					t.Fatalf("the %dx%d strike: pixel %d,%d is % x, want the strike's %d,%d, % x", a.Width, a.Height, x, y, got, x/kx, y/ky, want)
				}
			}
		}
	}
}

// TestAScaledPixelTakesTheShareOfItTheGlyphCovers: at a cell half as large again
// a pixel lies over one of the strike's or half over each of two, each way, and
// mixes the cell's colors by the share of it the glyph's set pixels cover
func TestAScaledPixelTakesTheShareOfItTheGlyphCovers(t *testing.T) {
	r := NewRaster(parse(t, twoFile).Strike(2)) // x is #..# over .##.
	r.SetCell(6, 3)
	if w, h := r.Cell(); w != 6 || h != 3 {
		t.Fatalf("a raster told a 6x3 cell draws one %dx%d", w, h)
	}
	white := color.RGB{R: 255, G: 255, B: 255}
	r.Flush([]terminal.Cell{{Rune: 'x', Fg: white}}, 1, 1)
	var got [18]byte
	for i := range got {
		got[i] = r.pix[4*i]
	}
	if want := [18]byte{255, 128, 0, 0, 128, 255, 128, 128, 128, 128, 128, 128, 0, 128, 255, 255, 128, 0}; got != want {
		t.Errorf("x covers the 6x3 cell by %v, want %v", got, want)
	}
	r.Flush([]terminal.Cell{{Rune: 'x', Fg: color.RGB{R: 200, G: 100}, Bg: color.RGB{G: 100, B: 200}}}, 1, 1)
	if got, want := r.pix[4:8], []byte{100, 100, 100, 255}; !bytes.Equal(got, want) {
		t.Errorf("a pixel half covered is % x, want the colors half and half, % x", got, want)
	}
}

// TestAScaledFrameDrawsTheCellsThatChangedAlone: after one cell changed, a raster
// that scales paints that cell's pixels as a whole frame would and no other
func TestAScaledFrameDrawsTheCellsThatChangedAlone(t *testing.T) {
	cells, cols, rows := scaledFrame()
	a := parse(t, twoFile).Strike(2)
	r, whole := NewRaster(a), NewRaster(a)
	r.SetCell(6, 3)
	whole.SetCell(6, 3)
	r.Flush(cells, cols, rows)
	for i := range r.pix {
		r.pix[i] ^= 0x55 // every pixel marked: only a cell drawn again loses the mark
	}
	const changed = 4 // the cell at column 1 of row 1
	cells[changed].Rune = 'x'
	r.Flush(cells, cols, rows)
	whole.Flush(cells, cols, rows)
	for i, b := range r.pix {
		x, y := i/4%(cols*6), i/4/(cols*6)
		want := whole.pix[i] ^ 0x55
		if x/6 == changed%cols && y/3 == changed/cols {
			want = whole.pix[i]
		}
		if b != want {
			t.Fatalf("pixel %d,%d holds %#x in byte %d, want %#x", x, y, b, i%4, want)
		}
	}
}

// TestACopyThatFollowsChangedIsThePicture: over random frames, a face's glyphs in them,
// cells changed and rows moved, under a cursor that comes, goes and stays, a raster draws
// what a new one does, and a copy that moves the rows Changed names and takes its runs is
// that picture too. A move saves drawing half its rows, the runs are the rows left to draw
// and those the cursor left or took, and a frame of a size drawn before allocates nothing.
func TestACopyThatFollowsChangedIsThePicture(t *testing.T) {
	f := family(t)
	f.Fallback = []Face{shaded}
	a := f.Strike(12)
	rng := rand.New(rand.NewPCG(3, 4))
	pair := [...]terminal.Attr{0, 0, 0, terminal.AttrWide, terminal.AttrSpacer, terminal.AttrWide | terminal.AttrSpacer}
	draw := func() terminal.Cell { // a glyph, a blank, or either half of a pair, in any style
		c := terminal.Cell{Rune: []rune(`x". 一國z`)[rng.IntN(7)], Fg: color.RGB{R: 60 * uint8(1+rng.IntN(4))},
			Attrs: terminal.Attr(rng.Uint32())&terminal.AttrStyle | pair[rng.IntN(len(pair))]}
		if c.Attrs&terminal.AttrSpacer != 0 {
			c.Rune = 0
		}
		return c
	}
	scrolls, r := 0, NewRaster(a)
	for round := range 300 {
		cols, rows, kinds := 1+rng.IntN(9), 1+rng.IntN(24), 1+rng.IntN(20)
		row := func(cells []terminal.Cell) { // blank half the time where kinds are few, so that rows come alike
			blank := rng.IntN(kinds) < 2
			for i := range cells {
				if cells[i] = draw(); blank {
					cells[i] = terminal.Cell{Rune: ' '}
				}
			}
		}
		cells, shown := make([]terminal.Cell, cols*rows), make([]terminal.Cell, cols*rows)
		for y := range rows {
			row(cells[y*cols:][:cols])
		}
		r.SetCursor(terminal.Cursor{})
		var cursor terminal.Cursor
		var under [3]int // the cells it was drawn over, and as which of the three shapes
		ref := NewRaster(a)
		if r.SetCell(1+rng.IntN(5), 1+rng.IntN(5)); rng.IntN(3) == 0 {
			r.SetCell(a.Width, a.Height) // no pixel mixed
		}
		ref.SetCell(r.Cell())
		r.Sync()
		r.Flush(cells, cols, rows)
		picture := bytes.Clone(r.Pix())
		if moved, drawn := r.Changed(); moved.By != 0 || !slices.Equal(drawn, []Rows{{0, rows}}) {
			t.Fatalf("a first frame of %d rows moved %v and drew %v", rows, moved, drawn)
		}
		line := len(picture) / rows
		for step := range 30 {
			copy(shown, cells)
			if by := rng.IntN(rows); rng.IntN(3) > 0 { // rows first to last move by as many, up or down
				first := rng.IntN(rows - by)
				last := first + by + rng.IntN(rows-by-first+1)
				if part := cells[first*cols : last*cols]; rng.IntN(2) == 0 {
					copy(part, part[by*cols:])
					first = last - by
				} else {
					copy(part[by*cols:], part)
				}
				for y := range by {
					row(cells[(first+y)*cols:][:cols])
				}
			}
			for range rng.IntN(4) {
				cells[rng.IntN(len(cells))] = draw()
			}
			if rng.IntN(3) == 0 {
				cursor = terminal.Cursor{X: rng.IntN(cols), Y: rng.IntN(rows), Visible: rng.IntN(4) > 0, Shape: terminal.CursorShape(rng.IntN(7))}
			}
			r.SetCursor(cursor)
			ref.SetCursor(cursor)
			r.Flush(cells, cols, rows)
			ref.Sync()
			ref.Flush(cells, cols, rows)
			moved, drawn := r.Changed()
			// The rows the cursor left, where a move took it from there, and took
			over, cursored := [3]int{2: int(max((cursor.Shape+1)/2, 1))}, map[int]bool{}
			if over[0], over[1] = cursor.Over(cells, cols, rows); over[0] == over[1] {
				over = [3]int{}
			}
			if over != under || moved.By != 0 {
				for _, c := range [][3]int{under, over} {
					if c[0] < c[1] {
						cursored[c[0]/cols] = true
					}
				}
				if at := under[0]/cols - moved.By; under[0] < under[1] && at >= 0 && at < rows {
					cursored[at] = true
				}
			}
			under = over
			if moved.By != 0 {
				scrolls++
				saved := 0
				for y := moved.First; y < moved.Last; y++ {
					now := cells[y*cols:][:cols]
					if !slices.Equal(now, shown[y*cols:][:cols]) && slices.Equal(now, shown[(y+moved.By)*cols:][:cols]) {
						saved++
					}
				}
				if saved < scrollRows || 2*saved < moved.Last-moved.First {
					t.Fatalf("round %d, step %d: moved %v and saved drawing %d rows", round, step, moved, saved)
				}
				copy(picture[moved.First*line:moved.Last*line], picture[(moved.First+moved.By)*line:])
				copy(shown[moved.First*cols:moved.Last*cols], shown[(moved.First+moved.By)*cols:])
			}
			var differ []Rows
			for y := range rows {
				if slices.Equal(shown[y*cols:][:cols], cells[y*cols:][:cols]) && !cursored[y] {
					continue
				}
				if k := len(differ) - 1; k >= 0 && differ[k].Last == y {
					differ[k].Last++
				} else {
					differ = append(differ, Rows{y, y + 1})
				}
			}
			for _, b := range drawn {
				copy(picture[b.First*line:b.Last*line], r.Pix()[b.First*line:])
			}
			switch where := fmt.Sprintf("round %d, step %d, %dx%d cells, moved %v, drew %v", round, step, cols, rows, moved, drawn); {
			case !bytes.Equal(r.Pix(), ref.Pix()):
				t.Fatalf("%s: the picture is not the frame's", where)
			case !bytes.Equal(picture, r.Pix()):
				t.Fatalf("%s: a copy that followed is not the picture", where)
			case !slices.Equal(drawn, differ):
				t.Fatalf("%s, where rows %v differed or had the cursor", where, differ)
			}
		}
	}
	if scrolls < 500 {
		t.Errorf("%d frames of 9000 moved rows, too few to have tried it", scrolls)
	}

	const cols, rows = 9, 24
	first := make([]terminal.Cell, cols*rows)
	for i := range first {
		first[i] = draw()
	}
	up := slices.Concat(first[cols:], first[:cols]) // a row up, another coming in at the foot
	apart := slices.Clone(first)
	for i := 0; i < len(apart); i += 2 * cols { // every other row changed, the most runs a frame has
		apart[i].Fg.G++
	}
	r = NewRaster(a)
	if r.Flush(first, cols, rows); cap(r.drawn) < rows/2 {
		t.Errorf("a first frame leaves room for %d runs of the %d a later one may have", cap(r.drawn), rows/2)
	}
	cycle := func() {
		for _, cells := range [][]terminal.Cell{apart, first, up} {
			r.Flush(cells, cols, rows)
		}
	}
	if cycle(); r.moved != (Scroll{Rows{0, rows - 1}, 1}) || !slices.Equal(r.drawn, []Rows{{rows - 1, rows}}) {
		t.Errorf("a frame a row up moved %v and drew %v", r.moved, r.drawn)
	}
	if n := testing.AllocsPerRun(20, cycle); n != 0 {
		t.Errorf("frames of a shape drawn before allocate %v times", n)
	}
}

// BenchmarkRasterFlush draws a 120x40 frame of a 12x24 strike of 300 glyphs, at
// the strike's own size and scaled to a cell half as large again, after one that
// differs in none of its cells, in a seventh of them, in all, or by a row
func BenchmarkRasterFlush(b *testing.B) {
	glyphs := map[rune][]string{}
	for r := range rune(300) { // a box each: strokes, as a face's glyphs are, and no two alike
		left, right, top, foot := int(r%5), 6+int(r%6), 2+int(r%7), 12+int(r%11)
		rows := slices.Repeat([]string{"............"}, 24)
		for y := top; y <= foot; y++ {
			rows[y] = rows[y][:left] + "#" + rows[y][left+1:right] + "#" + rows[y][right+1:]
		}
		rows[top] = rows[top][:left] + strings.Repeat("#", right-left) + rows[top][right:]
		rows[foot] = rows[top]
		glyphs[' '+r] = rows
	}
	a := parse(b, pack("bench", strike{12, 24, glyphs})).Strike(24)
	const w, h = 120, 40
	long := make([]terminal.Cell, w*(h+1)) // a row more than a frame
	for i := range long {
		long[i] = terminal.Cell{Rune: 'x', Fg: color.RGB{R: uint8(i), G: uint8(i >> 8)}, Bg: color.RGB{B: 20}}
	}
	other := func(every int) []terminal.Cell { // the frame with one cell of every another glyph
		cells := slices.Clone(long[:w*h])
		for i := 0; i < len(cells); i += every {
			cells[i].Rune = '"'
		}
		return cells
	}
	for _, cell := range [][2]int{{12, 24}, {18, 36}} {
		for _, load := range []struct {
			name string
			next []terminal.Cell
		}{{"changed=0%", long[:w*h]}, {"changed=14%", other(7)}, {"changed=100%", other(1)}, {"scrolled=1", long[w:]}} {
			b.Run(fmt.Sprintf("cell=%dx%d/%s", cell[0], cell[1], load.name), func(b *testing.B) {
				frames := [2][]terminal.Cell{long[:w*h], load.next}
				r := NewRaster(a)
				r.SetCell(cell[0], cell[1])
				r.Flush(frames[0], w, h)
				r.Flush(frames[1], w, h) // both frames' glyphs are scaled before the clock runs
				b.ReportAllocs()
				b.ResetTimer()
				for i := range b.N {
					r.Flush(frames[i%2], w, h)
				}
			})
		}
	}
}

// TestACellFramePaintedFromTheTextureIsTheRastersPixels: painting each record's
// background, its slot in its foreground and the lines it asks for gives the raster's
// pixels for the probe and for a live frame, the cursor over it in every shape. A
// texture holds the lines, then a slot for each glyph a face of the strike's size
// sets a bit of, and no more for a font of one face
func TestACellFramePaintedFromTheTextureIsTheRastersPixels(t *testing.T) {
	f, alone := family(t), family(t)
	alone.Bold, alone.Italic = nil, nil
	for _, c := range []struct {
		a     *Atlas
		slots int
	}{{alone.Strike(12), 7 + 4}, {f.Strike(12), 7 + 4 + 2}, {f.Strike(18), 7 + 4 + 2 + 2}} {
		tex, size := NewTexture(c.a), c.a.Width*c.a.Height
		mask := tex.Bytes()
		if n := int(binary.LittleEndian.Uint32(mask[8:])); n != c.slots || len(mask) != 12+n*size {
			t.Errorf("a texture of %d bytes holds %d slots of %d, want %d", len(mask), n, size, c.slots)
		}
		p := NewProbe(tex, 7)
		c.a.font.Fallback = []Face{shaded} // none of whose glyphs is in a texture, nor so in a probe
		if !bytes.Equal(paint(t, mask, p.Frame()), p.Pixels()) {
			t.Fatalf("%dx%d: the probe painted from the texture differs from the raster", c.a.Width, c.a.Height)
		}
		c.a.font.Fallback = nil
		r := NewRaster(c.a)
		cell, raster := terminal.NewFrames(tex.Frame), terminal.NewFrames(r.Frame)
		for shape := range terminal.CursorBar + 1 {
			for x := range 3 { // a pair's halves among them
				cursor := terminal.Cursor{X: x, Visible: true, Shape: shape}
				r.SetCursor(cursor)
				for _, f := range []*terminal.Frames{cell, raster} {
					f.SetCursor(cursor)
					f.Flush(p.Cells())
					f.Sync()
				}
				frame := raster.Take()
				if got := paint(t, mask, cell.Take()); !bytes.Equal(got, frame[8:]) {
					t.Fatalf("%dx%d: a live cell frame under %+v differs from the raster drawer's", c.a.Width, c.a.Height, cursor)
				}
			}
		}
		// Every other cell with a color for its underline, and clusters, one of no name
		cells, cols, rows := p.Cells()
		cells = slices.Clone(cells)
		plane := make([][]terminal.Extra, rows)
		for i := range cells {
			kind := uint8(i * 5 % 4)
			plane[i/cols] = append(plane[i/cols], terminal.Extra{Under: color.RGB{R: uint8(i), G: uint8(i * 7), B: 9}, Kind: kind})
			if i%9 == 8 && cells[i].Attrs&terminal.AttrSpacer == 0 {
				cells[i].Rune = terminal.ClusterFirst + rune(i%3)
			}
		}
		live := NewRaster(c.a)
		for i, runes := range []string{"x\u0301", "一\u0301"} {
			cell.SetCluster(terminal.ClusterFirst+rune(i), runes)
			live.SetCluster(terminal.ClusterFirst+rune(i), runes)
		}
		cell.SetCursor(terminal.Cursor{})
		cell.FlushExtras(cells, plane, cols, rows)
		cell.Sync()
		live.FlushExtras(cells, plane, cols, rows)
		if !bytes.Equal(paint(t, mask, cell.Take()), live.Pix()) {
			t.Fatalf("%dx%d: a cell frame of clusters and colored underlines differs from the raster", c.a.Width, c.a.Height)
		}
	}
}

// TestAnUnderlineTakesItsOwnColor: each shape is drawn in the color of the plane beside
// it, RGB or a palette index, whatever reverse and dim make of the cell's own, and in the
// text's again once a frame has none; a strikethrough and the cursor's line over it stay
// the text's. A color changed alone draws its row, at any size and in either byte order.
func TestAnUnderlineTakesItsOwnColor(t *testing.T) {
	const under = terminal.AttrUnderline
	fg, bg := color.RGB{R: 250, G: 30}, color.RGB{G: 200, B: 90}
	var cells []terminal.Cell
	for _, attrs := range []terminal.Attr{0, under, terminal.AttrUnderlineDouble, terminal.AttrUnderlineCurly, terminal.AttrUnderlineDotted,
		under | terminal.AttrReverse, under | terminal.AttrDim, under | terminal.AttrStrikethrough, under} {
		cells = append(cells, terminal.Cell{Rune: 'x', Fg: fg, Bg: bg, Attrs: attrs})
	}
	n := len(cells)
	row := make([]terminal.Extra, n)
	for i := range row {
		row[i] = terminal.Extra{Under: color.RGB{B: 255, R: 7}, Kind: terminal.UnderRGB}
	}
	row[2] = terminal.Extra{Under: color.RGB{R: 45, G: 99}, Kind: terminal.UnderIndex}
	a := family(t).Strike(12)
	for _, cell := range [][3]int{{a.Width, a.Height, 0}, {a.Width, a.Height, 1}, {2*a.Width + 1, 3*a.Height - 2, 0}} {
		cw, ch := cell[0], cell[1]
		pixels := func(cells []terminal.Cell, extras [][]terminal.Extra) *Raster {
			r := NewRaster(a)
			r.SetCell(cw, ch)
			r.SetBGRA(cell[2] == 1)
			r.SetCursor(terminal.Cursor{X: n - 1, Visible: true, Shape: terminal.CursorUnderline})
			r.FlushExtras(cells, extras, n, 1)
			return r
		}
		got, want := pixels(cells, [][]terminal.Extra{row}), pixels(cells, nil)
		if bytes.Equal(got.Pix(), want.Pix()) {
			t.Fatal("a color of its own changes no underline")
		}
		plain := bytes.Clone(want.Pix())
		// The lines drawn over the text's own: each shape in its color, then those above it
		for i, c := range cells {
			if c.Attrs&under == 0 {
				continue
			}
			paint := func(kind int, c color.RGB) {
				if cell[2] == 1 {
					c.R, c.B = c.B, c.R
				}
				for _, b := range lineBars(kind, cw, ch) {
					for p := range b.w * b.h {
						binary.LittleEndian.PutUint32(want.Pix()[4*((b.y+p/b.w)*n*cw+i*cw+b.x+p%b.w):], pixel(c))
					}
				}
			}
			own := row[i].Under
			if row[i].Kind == terminal.UnderIndex {
				own = color.Xterm256(own.R)
			}
			paint(int(c.Attrs&terminal.AttrUnderlineShape>>11), own)
			if fore, _ := terminal.CellColors(c); c.Attrs&terminal.AttrStrikethrough != 0 {
				paint(lineStrike, fore)
			} else if i == n-1 {
				paint(lineCursor, fore)
			}
		}
		if !bytes.Equal(got.Pix(), want.Pix()) {
			t.Errorf("at %v an underline is not drawn in its color alone", cell)
		}
		got.Flush(cells, n, 1)
		if _, drawn := got.Changed(); !bytes.Equal(got.Pix(), plain) || !slices.Equal(drawn, []Rows{{0, 1}}) {
			t.Errorf("at %v an underline with no color of its own any more is not in the text's, drawn as %v", cell, drawn)
		}
	}
}

// TestAClusterIsDrawnWholeWhereAFaceHasItElseItsBase: a cluster is the picture of one rune
// the same face draws alike where it has all of its runes, in the columns the cell says and
// with no U+FE0F in one, else its first rune's, on its own in a pair's left half where that
// takes one column. One of no name is U+FFFD there, as is a wide one in one column.
func TestAClusterIsDrawnWholeWhereAFaceHasItElseItsBase(t *testing.T) {
	f := family(t)
	f.Fallback = []Face{shaded, faceFunc(func(mask []byte, runes []rune, width, height, baseline int) bool {
		if len(runes) == 0 || runes[0] == '\u0301' {
			t.Errorf("a face is asked for %q", runes)
		}
		if s := string(runes); s != "x\u0301" && s != "一\u0301" && s != "x\ufe0f" {
			return false
		}
		return shaded(mask, []rune{'z'}, width, height, baseline)
	})}
	const n = terminal.ClusterFirst + 300
	fg, bg := color.RGB{R: 250, G: 30}, color.RGB{G: 200, B: 90}
	one := func(r rune) []terminal.Cell { return []terminal.Cell{{Rune: r, Fg: fg, Bg: bg}, {Rune: 'y', Fg: bg}} }
	two := func(r rune) []terminal.Cell {
		return []terminal.Cell{{Rune: r, Fg: fg, Bg: bg, Attrs: terminal.AttrWide}, {Fg: bg, Bg: fg, Attrs: terminal.AttrSpacer}}
	}
	alone := func(r rune) []terminal.Cell { // in a pair's left half
		cells := two(r)
		cells[0].Attrs, cells[1].Attrs = 0, 0
		return cells
	}
	r, want := NewRaster(f.Strike(12)), NewRaster(f.Strike(12))
	for _, c := range []struct {
		runes      string
		cells, was []terminal.Cell // what holds the cluster, and what it is drawn as
	}{
		{"x\u0301", one(n), one('z')}, {"x\u0302", one(n), one('x')}, {"x\ufe0f", one(n), one('x')}, {"z\u0302", one(n), one('z')},
		{"一\u0301", one(n), one('\ufffd')}, {"", one(n), one('\ufffd')}, {"\u0301", one(n), one('\ufffd')},
		{"一\u0301", two(n), two('一')}, {"一\u0302", two(n), two('一')}, {"國\u0301", two(n), two('國')}, {"", two(n), alone('\ufffd')},
		{"x\ufe0f", two(n), two('一')}, {"x\u0301", two(n), two('一')}, {"x\u0302", two(n), alone('x')},
	} {
		r.SetCluster(n, c.runes)
		for _, size := range [][2]int{{6, 12}, {13, 25}} {
			r.SetCell(size[0], size[1])
			want.SetCell(size[0], size[1])
			r.Flush(c.cells, 2, 1)
			if want.Flush(c.was, 2, 1); !bytes.Equal(r.Pix(), want.Pix()) {
				t.Errorf("%q in %d columns at %v is not drawn as %+v", c.runes, 1+int(c.cells[0].Attrs/terminal.AttrWide), size, c.was)
			}
		}
	}
}

// TestAPictureFollowsItsPlaneAndItsNames: whatever changed or moved, cells, underlines'
// colors and clusters' names alike, the picture is the one a raster new to the frame draws,
// and a copy that follows Changed is it too; a frame the same again changes nothing
func TestAPictureFollowsItsPlaneAndItsNames(t *testing.T) {
	const clusters = 4
	f := family(t)
	f.Fallback = []Face{shaded, faceFunc(func(mask []byte, runes []rune, _, _, _ int) bool {
		for i := range mask {
			mask[i] = share(i) ^ byte(runes[len(runes)-1])
		}
		return len(runes) > 1
	})}
	rng := rand.New(rand.NewPCG(7, 8))
	names := map[rune]string{}
	cell := func() terminal.Cell {
		c := terminal.Cell{Rune: []rune{'x', ' ', 'z', terminal.ClusterFirst + rune(rng.IntN(clusters))}[rng.IntN(4)], Fg: color.RGB{R: 60 * uint8(1+rng.IntN(4))}}
		if c.Attrs = terminal.Attr(rng.Uint32()&rng.Uint32()) & terminal.AttrStyle; c.Rune >= terminal.ClusterFirst && rng.IntN(2) == 0 {
			c.Attrs |= terminal.AttrWide
		} else if rng.IntN(4) == 0 {
			c.Rune, c.Attrs = 0, c.Attrs|terminal.AttrSpacer
		}
		return c
	}
	for round := range 150 {
		cols, rows := 1+rng.IntN(9), 2+rng.IntN(20)
		cells, plane := make([]terminal.Cell, cols*rows), make([][]terminal.Extra, rows)
		for i := range cells {
			cells[i] = cell()
		}
		r := NewRaster(f.Strike(12))
		r.SetCell(1+rng.IntN(9), 1+rng.IntN(9))
		var picture []byte
		for step := range 25 {
			if by := 1 + rng.IntN(rows-1); rng.IntN(3) == 0 { // the plane goes with its rows
				copy(cells, cells[by*cols:])
				copy(plane, plane[by:])
			}
			for range rng.IntN(4) {
				cells[rng.IntN(len(cells))] = cell()
			}
			if rng.IntN(2) == 0 {
				colors := make([]terminal.Extra, 1+rng.IntN(cols+1))
				for i := range colors {
					colors[i] = terminal.Extra{Under: color.RGB{G: uint8(rng.IntN(3))}, Kind: uint8(rng.IntN(4)), Link: rng.Uint32()}
				}
				plane[rng.IntN(rows)] = colors
			}
			if n := terminal.ClusterFirst + rune(rng.IntN(clusters)); rng.IntN(3) == 0 {
				names[n] = []string{"x\u0301", "x\u0302", "一\u0301", "z", ""}[rng.IntN(5)]
				r.SetCluster(n, names[n])
			}
			extras := plane
			if rng.IntN(6) == 0 {
				extras = nil
			}
			fresh := NewRaster(f.Strike(12))
			fresh.SetCell(r.Cell())
			for n, runes := range names {
				if fresh.SetCluster(n, runes); step == 0 {
					r.SetCluster(n, runes)
				}
			}
			fresh.FlushExtras(cells, extras, cols, rows)
			r.FlushExtras(cells, extras, cols, rows)
			moved, drawn := r.Changed()
			if step == 0 {
				picture = make([]byte, len(r.Pix()))
			}
			line := len(picture) / rows
			copy(picture[moved.First*line:moved.Last*line], picture[(moved.First+moved.By)*line:])
			for _, b := range drawn {
				copy(picture[b.First*line:b.Last*line], r.Pix()[b.First*line:])
			}
			switch where := fmt.Sprintf("round %d, step %d, %dx%d cells, moved %v, drew %v", round, step, cols, rows, moved, drawn); {
			case !bytes.Equal(r.Pix(), fresh.Pix()):
				t.Fatalf("%s: the picture is not the frame's", where)
			case !bytes.Equal(picture, r.Pix()):
				t.Fatalf("%s: a copy that followed is not the picture", where)
			}
			r.FlushExtras(cells, extras, cols, rows)
			if moved, drawn := r.Changed(); moved.By != 0 || len(drawn) > 0 {
				t.Fatalf("round %d, step %d: the same frame again moved %v and drew %v", round, step, moved, drawn)
			}
		}
	}
}

// paint is a cell drawer in Go: RGBA from a whole cell frame and the texture
func paint(t *testing.T, mask, frame []byte) []byte {
	t.Helper()
	word := func(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[4*i:]) }
	w, h := int(word(mask, 0)), int(word(mask, 1))
	cols, rows, n := int(word(frame, 0)), int(word(frame, 1)), int(word(frame, 2))
	if n != cols*rows {
		t.Fatalf("frame of %d records for %dx%d cells", n, cols, rows)
	}
	pix, under := make([]byte, cols*w*rows*h*4), map[int]uint32{}
	for at := 3 + 4*n; at < len(frame)/4; at += 2 {
		under[int(word(frame, at))] = word(frame, at+1)
	}
	for r := range n {
		idx, slot, fg, bg := int(word(frame, 3+4*r)), int(int32(word(frame, 4+4*r))), word(frame, 5+4*r), word(frame, 6+4*r)
		attrs := terminal.Attr(fg>>24 | bg>>24<<8)
		// slotted paints what the slot sets of the cell, or all of it for none
		slotted := func(slot int, c uint32, from func(x int) int) {
			for i := range w * h {
				x, y := i%w, i/w
				if slot < 0 || mask[12+(slot*h+y)*w+from(x)] == 0xff {
					at := (((idx/cols)*h+y)*cols*w + (idx%cols)*w + x) * 4
					pix[at], pix[at+1], pix[at+2], pix[at+3] = byte(c>>16), byte(c>>8), byte(c), 0xff
				}
			}
		}
		own := func(x int) int { return x }
		slotted(-1, bg, own)
		if slot >= 0 {
			from := own // a pair's halves are the glyph's, each column twice as wide
			switch {
			case attrs&terminal.AttrWide != 0:
				from = func(x int) int { return x / 2 }
			case attrs&terminal.AttrSpacer != 0:
				from = func(x int) int { return (w + x) / 2 }
			}
			slotted(slot, fg, from)
		}
		if attrs&terminal.AttrUnderline != 0 {
			line, ok := under[idx]
			if !ok {
				line = fg
			}
			slotted(int(attrs&terminal.AttrUnderlineShape>>11), line, own)
		}
		for bit, slot := range map[terminal.Attr]int{terminal.AttrStrikethrough: 4, 0x40: 5, 0x80: 6} { // the cursor's
			if attrs&bit != 0 {
				slotted(slot, fg, own)
			}
		}
	}
	return pix
}

// TestAStyledCellIsDrawnInItsFace: a bold cell takes the bold's glyph and an italic
// one the italic's, a rune that face lacks or a size it has not being drawn regular,
// as both styles are where the font has no face of the two; dim and blink draw none
func TestAStyledCellIsDrawnInItsFace(t *testing.T) {
	f := family(t)
	const bold, italic = terminal.AttrBold, terminal.AttrItalic
	for _, c := range []struct {
		height int
		r      rune
		attrs  terminal.Attr
		face   *Font
	}{
		{12, 'x', 0, f}, {12, 'x', bold, f.Bold}, {12, '"', bold, f}, {12, 'x', italic, f}, {12, 'x', bold | italic, f},
		{18, 'x', italic, f.Italic}, {18, 'y', italic, f}, {18, 'x', bold | terminal.AttrBlink, f.Bold},
	} {
		pixels := func(a *Atlas, attrs terminal.Attr) []byte {
			r := NewRaster(a)
			r.Flush([]terminal.Cell{{Rune: c.r, Fg: color.RGB{R: 255}, Attrs: attrs}}, 1, 1)
			return r.Pix()
		}
		if !bytes.Equal(pixels(f.Strike(c.height), c.attrs), pixels(c.face.Strike(c.height), 0)) {
			t.Errorf("%q under %#x at %d pixels is not drawn as it is in the face it asks for, or in the regular", c.r, c.attrs, c.height)
		}
	}
}

// TestAFaceDrawsARuneNoStrikeHoldsAsAStrikeWould: a font with y taken out of it and a
// face that sets y's own pixels, a bold cell's from the bold, is the picture of the font
// that holds it, at the strike's size and scaled, whatever the style, the cursor and the
// byte order. No face is asked for a rune a strike holds.
func TestAFaceDrawsARuneNoStrikeHoldsAsAStrikeWould(t *testing.T) {
	whole, less := family(t), family(t)
	lacks := func(f, held *Font) *Font { // f without y, and with a face that draws it as held does
		strikes := unpack(f)
		for _, s := range strikes {
			delete(s.glyphs, 'y')
		}
		f = parse(t, pack(f.Name, strikes...))
		f.Fallback = []Face{shaded, faceFunc(func(mask []byte, runes []rune, width, height, _ int) bool {
			if !slices.Equal(runes, []rune{'y'}) {
				if strings.ContainsRune("x\".\ufffd", runes[0]) {
					t.Errorf("a face is asked for %q, which a strike holds", runes)
				}
				return false
			}
			glyphs := unpack(held)
			i := slices.IndexFunc(glyphs, func(s strike) bool { return s.w == width && s.h == height })
			for at, c := range strings.Join(glyphs[i].glyphs['y'], "") {
				mask[at] = 0xff * byte(c&1)
			}
			return true
		})}
		return f
	}
	bold, italic := lacks(less.Bold, whole.Bold), less.Italic
	less = lacks(less, whole)
	less.Bold, less.Italic = bold, italic
	var cells []terminal.Cell
	for i, r := range `xyy"y.yxy y` {
		for _, style := range []terminal.Attr{0, terminal.AttrBold, terminal.AttrItalic, terminal.AttrBold | terminal.AttrItalic} {
			cells = append(cells, terminal.Cell{Rune: r, Fg: color.RGB{R: uint8(i * 20)}, Bg: color.RGB{G: 90, B: 200}, Attrs: style})
		}
	}
	for i, a := range whole.Strikes() {
		held, asked := NewRaster(a), NewRaster(less.Strikes()[i])
		for _, cell := range [][2]int{{a.Width, a.Height}, {3 * a.Width, 2 * a.Height}, {a.Width + 1, a.Height + 5}, {a.Width - 1, a.Height - 3}} {
			for _, r := range []*Raster{held, asked} {
				r.SetCell(cell[0], cell[1])
				r.SetBGRA(cell[0] > a.Width)
				r.SetCursor(terminal.Cursor{X: 5, Y: 1, Visible: true}) // over a y
				r.Flush(cells, 11, 4)
			}
			if !bytes.Equal(asked.Pix(), held.Pix()) {
				t.Errorf("the %dx%d strike at %dx%d: a face's y is not the picture a strike's is", a.Width, a.Height, cell[0], cell[1])
			}
		}
	}
}

// TestAFacesPixelMixesTheColorsByItsShare: a pixel a face covers in part is the cell's two
// colors by that part, next to a strike's glyph in the same two, and each half of a pair
// has its own columns, at the strike's size and scaled. A rune no face draws is as with none,
// and the next frame mixes no color it needs not.
func TestAFacesPixelMixesTheColorsByItsShare(t *testing.T) {
	f := family(t)
	bare := NewRaster(f.Strike(12))
	f.Fallback = []Face{shaded}
	f.Bold.Fallback = []Face{faceFunc(func(mask []byte, _ []rune, _, _, _ int) bool { clear(mask); return true })}
	fg, bg := color.RGB{R: 250, G: 30}, color.RGB{G: 200, B: 90}
	row := func(runes string) (cells []terminal.Cell) {
		for _, r := range runes {
			switch cell := (terminal.Cell{Rune: r, Fg: fg, Bg: bg}); terminal.RuneWidth(r) {
			case 2:
				cell.Attrs = terminal.AttrWide
				cells = append(cells, cell, terminal.Cell{Fg: fg, Bg: bg, Attrs: terminal.AttrSpacer})
			default:
				cells = append(cells, cell)
			}
		}
		return cells
	}
	shade := func(i int) int { return (int(share(i))*shades + 127) / 255 }
	mixed := func(level int) (c [3]byte) {
		for i, of := range [3][2]uint8{{fg.R, bg.R}, {fg.G, bg.G}, {fg.B, bg.B}} {
			c[i] = byte((int(of[0])*level + int(of[1])*(shades-level) + shades/2) / shades)
		}
		return c
	}
	const w, h = 6, 12
	r, cells := NewRaster(f.Strike(12)), row("xz一x國q一")
	cells[8].Attrs |= terminal.AttrBold
	cells[9].Attrs |= terminal.AttrBold
	r.Flush(cells, len(cells), 1)
	bare.Flush(cells, len(cells), 1)
	for y := range h {
		for x := range len(cells) * w {
			at := 4 * (y*len(cells)*w + x)
			got, want := [3]byte(r.Pix()[at:]), [3]byte(bare.Pix()[at:]) // as with no face, but for z and 一
			switch cell := x / w; {
			case cell == 1:
				want = mixed(shade(y*w + x - w))
			case cell == 2 || cell == 3:
				want = mixed(shade(y*2*w + x - 2*w))
			case cell >= 8: // the bold's own face, which has it and covers nothing
				want = mixed(0)
			}
			if got != want {
				t.Fatalf("pixel %d,%d of cell %d is %v, want %v", x%w, y, x/w, got, want)
			}
		}
	}
	if r.exact {
		t.Error("levels mixed for a face are not known to be")
	}
	if r.Flush(row("xx  xx    "), len(cells), 1); !r.exact {
		t.Error("a frame of strikes' glyphs alone at their own size mixes every level")
	}

	// Scaled, a pixel is the mean of the shades it lies over: cut into w by h squares, each
	// in a pixel of the glyph's cut into cw by ch
	const cw, ch = 7, 17
	r.SetCell(cw, ch)
	r.Flush(row("z一"), 3, 1)
	for i := range 3 * cw * ch {
		x, y, left, wide := i%(3*cw), i/(3*cw), 0, w // the glyph's left cell and its columns
		if x >= cw {
			left, wide = cw, 2*w
		}
		sum := 0
		for sq := range w * h {
			gx, gy := ((x-left)*w+sq%w)/cw, (y*h+sq/w)/ch
			sum += shade(gy*wide + gx)
		}
		if got, want := [3]byte(r.Pix()[4*i:]), mixed((sum+w*h/2)/(w*h)); got != want {
			t.Fatalf("scaled, pixel %d,%d is %v, want %v", x, y, got, want)
		}
	}
}

// TestAFacesGlyphIsDrawnWithNoAllocationAndNotKept: frames of a face's glyphs alone, a
// pair's and a cluster's among them, and of underlines in a color, once two of their size
// were drawn, and no mask of theirs stays
func TestAFacesGlyphIsDrawnWithNoAllocationAndNotKept(t *testing.T) {
	f := family(t)
	f.Fallback = []Face{shaded}
	frames := [2][]terminal.Cell{{{Rune: 'z'}, {Rune: 'z'}, {Rune: 'z'}}, {{Rune: 'z', Attrs: terminal.AttrBold}, {Rune: '一', Attrs: terminal.AttrWide}, {Attrs: terminal.AttrSpacer}}}
	r, plane := NewRaster(f.Strike(12)), [][]terminal.Extra{{{Kind: terminal.UnderRGB}}}
	r.SetCell(8, 15)
	r.SetCluster(terminal.ClusterFirst, "z\u0301")
	frames[0][1].Rune, frames[0][0].Attrs = terminal.ClusterFirst, terminal.AttrUnderline
	cycle := func() {
		r.FlushExtras(frames[0], plane, 3, 1)
		r.Flush(frames[1], 3, 1)
	}
	cycle()
	if n := testing.AllocsPerRun(20, cycle); n != 0 || len(r.masks) != 0 {
		t.Errorf("two frames of a face's glyphs allocate %v times and leave %d bytes of masks", n, len(r.masks))
	}
}

// TestARuneNoFaceHasIsARectangle: alone or first in a cluster, a rune no face has is the
// strike's ▯, a wide one across both its cells, and U+FFFD in a font with no ▯; a space,
// or braille of no dot, that the font lacks is blank, as all are in a font with neither. A
// drawer of the texture's paints the same.
func TestARuneNoFaceHasIsARectangle(t *testing.T) {
	box, other := []string{"####", "#..#", "####"}, []string{"#...", ".#..", "..#."}
	const blank = "........ ........ ........"
	const one, two = "####.... #..#.... ####....", "######## ##....## ########"
	for name, c := range map[string]struct {
		glyphs   map[rune][]string
		one, two string // what a rune of one column and one of two are drawn as
	}{
		"a font with ▯":     {map[rune][]string{'x': other, '▯': box, '\ufffd': other}, one, two},
		"with U+FFFD alone": {map[rune][]string{'x': other, '\ufffd': box}, one, two},
		"with neither":      {map[rune][]string{'x': other}, blank, blank},
	} {
		tex := NewTexture(parse(t, pack("", strike{4, 3, c.glyphs})).Strike(3))
		r, cells := NewRaster(tex.Atlas()), terminal.NewFrames(tex.Frame)
		for _, d := range []struct {
			what    string
			rune    rune
			cluster string
			wide    bool
			want    string
		}{
			{"a rune of one column", '❤', "", false, c.one}, {"a wide one", '國', "", true, c.two},
			{"a cluster of the first in a pair", terminal.ClusterFirst, "❤\ufe0f", true, c.one},
			{"and in one column", terminal.ClusterFirst, "❤\ufe0f", false, c.one},
			{"a cluster of a wide one", terminal.ClusterFirst, "國\u0301", true, c.two},
			{"a space", ' ', "", false, blank}, {"a space that breaks no line", '\u00a0', "", false, blank},
			{"braille of no dot", '\u2800', "", false, blank}, {"a wide space", '\u3000', "", true, blank},
		} {
			white := color.RGB{R: 0xff, G: 0xff, B: 0xff}
			row := []terminal.Cell{{Rune: d.rune, Fg: white}, {Fg: white}}
			if d.wide {
				row[0].Attrs, row[1].Attrs = terminal.AttrWide, terminal.AttrSpacer
			}
			if d.cluster != "" {
				r.SetCluster(d.rune, d.cluster)
				cells.SetCluster(d.rune, d.cluster)
			}
			r.Flush(row, 2, 1)
			cells.Flush(row, 2, 1)
			cells.Sync()
			var got strings.Builder
			for i := range 3 * 8 {
				if i > 0 && i%8 == 0 {
					got.WriteByte(' ')
				}
				got.WriteByte(".#"[r.Pix()[4*i]>>7])
			}
			if got.String() != d.want {
				t.Errorf("%s, %s: drawn %s, want %s", name, d.what, got.String(), d.want)
			}
			if !bytes.Equal(paint(t, tex.Bytes(), cells.Take()), r.Pix()) {
				t.Errorf("%s, %s: painted from the texture it is another picture", name, d.what)
			}
		}
	}
}

// TestAFaceIsToldTheLineTheStrikesLettersStandOn: the rows down to the foot of the
// strike's H, or four fifths of the strike where it has none, and the strike's size,
// whatever the raster's cell
func TestAFaceIsToldTheLineTheStrikesLettersStandOn(t *testing.T) {
	h := func(foot, height int) []string {
		return append(slices.Repeat([]string{"#.#"}, foot), slices.Repeat([]string{"..."}, height-foot)...)
	}
	for _, c := range []struct {
		letter         rune
		foot, height   int
		runes          string
		width, on, all int // what the face is told
	}{{'H', 7, 9, "z", 3, 7, 9}, {'H', 9, 9, "一", 6, 9, 9}, {'x', 7, 24, "z", 3, 19, 24}, {'x', 1, 16, "z", 3, 13, 16}, {'x', 1, 12, "z", 3, 10, 12}} {
		f := parse(t, pack("", strike{3, c.height, map[rune][]string{c.letter: h(c.foot, c.height)}}))
		var told []int
		f.Fallback = []Face{faceFunc(func(mask []byte, runes []rune, width, height, baseline int) bool {
			told = []int{len(mask), width, height, baseline}
			return string(runes) == c.runes
		})}
		cells := []terminal.Cell{{Rune: []rune(c.runes)[0], Attrs: terminal.AttrWide}, {Attrs: terminal.AttrSpacer}}
		r := NewRaster(f.Strike(c.height))
		r.SetCell(5, 40) // asked at the strike's size all the same
		if r.Flush(cells[:c.width/3], c.width/3, 1); !slices.Equal(told, []int{c.width * c.all, c.width, c.all, c.on}) {
			t.Errorf("%q in a strike %d high whose %c stands on %d: told %v", c.runes, c.height, c.letter, c.foot, told)
		}
	}
}

// TestALineLiesInItsCellAndJoinsTheNext: at any size a line's bars lie in the cell; a
// single and a double underline, a strikethrough and the cursor's underline reach
// both its edges, the cursor's bar its head and foot from the left one, a wave has
// a bar in each column, no more than its thickness from the next one's, the next
// cell's first among them, and dots keep a gap to the next cell's
func TestALineLiesInItsCellAndJoinsTheNext(t *testing.T) {
	for w := 1; w <= 40; w++ {
		for _, h := range []int{1, 2, w, 2 * w, 2*w + 1, 3 * w} {
			for kind := range lineKinds {
				bars := lineBars(kind, w, h)
				if len(bars) == 0 {
					t.Fatalf("%dx%d: line %d draws nothing", w, h, kind)
				}
				for i, b := range bars {
					if b.x < 0 || b.y < 0 || b.w < 1 || b.h < 1 || b.x+b.w > w || b.y+b.h > h {
						t.Fatalf("%dx%d: line %d has a bar at %+v", w, h, kind, b)
					}
					next := bars[(i+1)%len(bars)]
					switch {
					case kind == lineCurly && h >= 6:
						if b.x != i || len(bars) != w || max(next.y-b.y, b.y-next.y) > b.h {
							t.Fatalf("%dx%d: the wave breaks between %+v and %+v", w, h, b, next)
						}
					case kind == lineDotted && w >= 2*b.w:
						if gap := (next.x - b.x - b.w + w) % w; gap < 1 {
							t.Fatalf("%dx%d: dots %+v and %+v touch", w, h, b, next)
						}
					case kind == lineBar:
						if b.x != 0 || b.y != 0 || b.h != h || len(bars) != 1 {
							t.Fatalf("%dx%d: the cursor's bar is at %+v", w, h, bars)
						}
					case kind != lineCurly && kind != lineDotted && (b.x != 0 || b.w != w):
						t.Fatalf("%dx%d: line %d stops short of an edge: %+v", w, h, kind, b)
					}
				}
			}
		}
	}
}

// broken is twoFile off its layout in each way Parse refuses
func broken() map[string][]byte {
	edit := func(file []byte, at int, b byte) []byte {
		file = bytes.Clone(file)
		file[at] = b
		return file
	}
	return map[string][]byte{
		"another magic":                          edit(twoFile, 3, '2'),
		"no strike":                              edit(twoFile[:28], 4, 0),
		"its runes cut short":                    twoFile[:20],
		"a strike fewer than it counts":          edit(twoFile, 4, 3),
		"a byte short":                           twoFile[:len(twoFile)-1],
		"a byte over":                            append(bytes.Clone(twoFile), 0),
		"a name that is not UTF-8":               edit(twoFile, 12, 0xff),
		"a set byte after the name":              edit(twoFile, 15, 1),
		"a rune twice":                           edit(twoFile, 20, '"'),
		"a rune past the last code point":        edit(twoFile, 26, 0x11),
		"a strike no pixel wide":                 pack("", strike{0, 1, nil}),
		"a strike 33 pixels wide":                pack("", strike{33, 1, nil}),
		"a strike no pixel high":                 pack("", strike{1, 0, nil}),
		"a strike no taller than the one before": pack("", strike{4, 2, nil}, strike{5, 2, nil}),
		"a bit set past a row's width":           edit(twoFile, 32, 0xc1),
		"a bit set past a two byte row's width":  edit(twoFile, 43, 0x40),
	}
}

// TestAFileOffTheLayoutIsRefused: Parse takes a font file and nothing that
// differs from one in its magic, its sizes, its name, the order of its runes, a
// strike's size or order, or a bit past a row's width.
func TestAFileOffTheLayoutIsRefused(t *testing.T) {
	parse(t, twoFile)
	for what, file := range broken() {
		if _, err := Parse(file); err == nil {
			t.Errorf("a file with %s was taken", what)
		}
	}
}

// FuzzParse: Parse returns whatever the bytes, and a file it takes is one pack
// writes, read back without leaving it, each rune found at its place and none beside it
func FuzzParse(f *testing.F) {
	f.Add(twoFile)
	for _, file := range broken() {
		f.Add(file)
	}
	f.Fuzz(func(t *testing.T, file []byte) {
		font, err := Parse(file)
		if err != nil {
			return
		}
		if again := pack(font.Name, unpack(font)...); !bytes.Equal(again, file) {
			t.Fatalf("a file was taken that packs again as another:\n%x\n%x", file, again)
		}
		runes := font.Runes()
		for i, r := range runes {
			at, held := font.index(r)
			if _, next := font.index(r + 1); !held || at != i || next != (i+1 < len(runes) && runes[i+1] == r+1) {
				t.Fatalf("%U is glyph %d and found at %d, held %v, the one past it held %v", r, i, at, held, next)
			}
		}
	})
}

// TestACellIsDrawnByTheLargestStrikeItHolds: a strike is picked by height, the
// smallest under them all; a cell is whole pixels at the face's aspect and holds
// the smallest strike, one off that aspect too; a zoom stops at that strike's
// height, fewer dp on a denser screen.
func TestACellIsDrawnByTheLargestStrikeItHolds(t *testing.T) {
	sizes := func(wh ...int) *Font {
		var strikes []strike
		for i := 0; i < len(wh); i += 2 {
			strikes = append(strikes, strike{w: wh[i], h: wh[i+1]})
		}
		return parse(t, pack("", strikes...))
	}
	f := sizes(6, 12, 8, 16, 12, 24)
	for height, want := range map[int]int{0: 12, 12: 12, 15: 12, 16: 16, 23: 16, 24: 24, 99: 24} {
		if got := f.Strike(height).Height; got != want {
			t.Errorf("%d pixels are drawn by the strike %d high, want %d", height, got, want)
		}
	}
	for _, c := range []struct {
		f           *Font
		density, dp float64
		strike      int
		w, h        int
	}{
		{f, 1, 24, 24, 12, 24},
		{f, 1, 20, 16, 10, 20},
		{f, 1, 13, 12, 7, 14},
		{f, 1, 4, 12, 6, 12},
		{f, 2.5, 7, 16, 9, 18},
		{f, 3, 12, 24, 18, 36},
		{sizes(12, 24), 1, 4, 24, 12, 24},
		{sizes(5, 12, 12, 20), 1, 4, 12, 8, 13},
	} {
		if a, w, h := c.f.Cell(c.density, c.dp); a.Height != c.strike || w != c.w || h != c.h {
			t.Errorf("%g dp at density %g: a %dx%d cell of the strike %d high, want %dx%d of %d",
				c.dp, c.density, w, h, a.Height, c.w, c.h, c.strike)
		}
	}
	z := Zoom{Least: 4, Most: 40, Step: 0.5}
	for _, c := range []struct{ density, dp, by, want float64 }{
		{1, 24, 1.26, 30},
		{1, 24, 0.5, 12},
		{1, 12, 0.5, 12},
		{2, 12, 0.25, 6},
		{4, 12, 0.1, 4},
		{1, 24, 10, 40},
	} {
		if got := z.Scale(f, c.density, c.dp, c.by); got != c.want {
			t.Errorf("%g dp scaled by %g at density %g is %g, want %g", c.dp, c.by, c.density, got, c.want)
		}
	}
	if got := (Zoom{}).Scale(f, 1, 17, 3); got != 17 {
		t.Errorf("a range of no step scaled 17 dp to %g", got)
	}
}
