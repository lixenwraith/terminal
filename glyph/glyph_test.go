package glyph

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// art is glyphs as rows of . and #, each a pixel of a cell w by h
type art struct {
	w, h   int
	glyphs map[rune][]string
}

// unit is a pixel of an art's in the units of the font it is packed as
const unit = 100

// pack writes a font file of an art, whose own size that is: each row's runs of # are a box each,
// so a cell of the size has the art's pixels and no other
func pack(name string, a art) []byte {
	le := binary.LittleEndian
	words := func(b []byte, words ...int) []byte {
		for _, w := range words {
			b = le.AppendUint16(b, uint16(w))
		}
		return b
	}
	on := baseline(a.h)
	b := words([]byte(magic), len(name), a.h, a.h, a.w*unit, (on-a.h)*unit, (on-a.h)*unit, unit, on*unit, on*unit, on*unit)
	b = le.AppendUint32(words(b, make([]int, 12)...), uint32(len(a.glyphs)))
	b = append(append(b, name...), 0, 0, 0)[:header+(len(name)+3)&^3]
	runes := slices.Sorted(maps.Keys(a.glyphs))
	for _, r := range runes {
		b = le.AppendUint32(b, uint32(r))
	}
	var outlines []byte
	for _, r := range runes {
		b = le.AppendUint32(b, uint32(len(outlines)))
		var contours [][]point
		for y, row := range a.glyphs[r] {
			top := int32(on-y) * unit
			for x := 0; x < len(row); x++ {
				from := x
				for x < len(row) && row[x] == '#' {
					x++
				}
				if left, right := int32(from)*unit, int32(x)*unit; left < right {
					contours = append(contours, []point{{left, top, true}, {right, top, true}, {right, top - unit, true}, {left, top - unit, true}})
				}
			}
		}
		outlines = append(outlines, outline(contours...)...)
	}
	return append(b, outlines...)
}

// outline is contours as a font file has them
func outline(contours ...[]point) []byte {
	b, x, y := binary.AppendUvarint(nil, uint64(2*len(contours))), int32(0), int32(0)
	signed := func(n int32) uint64 { return uint64(uint32(n<<1 ^ n>>31)) }
	for _, c := range contours {
		b = binary.AppendUvarint(b, uint64(len(c)))
		for _, p := range c {
			on := uint64(0)
			if p.on {
				on = 1
			}
			b = binary.AppendUvarint(binary.AppendUvarint(b, signed(p.x-x)<<1|on), signed(p.y-y))
			x, y = p.x, p.y
		}
	}
	return b
}

// levels is how much of each pixel of a cell w by h a font's own glyph of r covers, in shades
func levels(f *Font, r rune, w, h int) []byte {
	mask, i := make([]byte, w*h), 0
	if at, ok := f.index(r); ok {
		i = at
	}
	new(pen).draw(mask, f.at(w, h), i, w)
	return mask
}

// two is a face whose dot is blank, in a cell of 4 by 2
var two = art{4, 2, map[rune][]string{
	'x': {"#..#", ".##."},
	'"': {"##..", "...."},
	'.': {"....", "...."},
}}

// family is a face in a cell of 6 by 12, U+FFFD among its runes, with a bold and an italic
// that hold some of them; its glyphs are noise, no two alike and none that a mirrored one would
// pass for. It is the same less those of lacks.
func family(t testing.TB, lacks ...rune) *Font {
	rng := rand.New(rand.NewPCG(5, 6))
	face := func(runes string) *Font {
		a := art{6, 12, map[rune][]string{}}
		for _, r := range runes {
			for range a.h {
				row := []byte(strings.Repeat(".", a.w))
				for x := range row {
					if r != '.' && rng.IntN(3) == 0 {
						row[x] = '#'
					}
				}
				if !slices.Contains(lacks, r) {
					a.glyphs[r] = append(a.glyphs[r], string(row))
				}
			}
		}
		return parse(t, pack("noise", a))
	}
	f := face("x\".y\ufffd")
	f.Bold, f.Italic = face("xy"), face("x\"")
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

// noise is a face that draws what has says, no two glyphs alike, and counts what it is asked
// for: the runes, and the pixels they are to cover
type noise struct {
	has   func(runes string) bool
	asked map[string]int
}

func (f *noise) Cover(mask []byte, runes []rune, width, height, _ int) bool {
	if f.asked == nil {
		f.asked = map[string]int{}
	}
	f.asked[fmt.Sprintf("%s %dx%d", string(runes), width, height)]++
	if !f.has(string(runes)) {
		return false
	}
	seed := uint64(0)
	for _, r := range runes {
		seed = seed<<21 ^ seed>>43 ^ uint64(r)
	}
	rng := rand.New(rand.NewPCG(seed, 1))
	for i := range mask {
		mask[i] = byte(rng.Uint32())
	}
	return true
}

func parse(t testing.TB, file []byte) *Font {
	t.Helper()
	f, err := Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestARasterDrawsTheAtlasInTheCellsColors: what a glyph covers takes the cell's
// foreground and the rest its background; reverse swaps them and a palette index resolves to xterm's color; a
// cell unchanged since the last frame is not drawn again, until a frame of another
// shape, a Sync or a raster frame of every cell draws them all.
func TestARasterDrawsTheAtlasInTheCellsColors(t *testing.T) {
	f := parse(t, pack("two", two))
	a := f.at(4, 2)
	if f.Len() != 3 || a.Width != 4 || a.Height != 2 || a.Aspect() != 2 || !f.Has('.') || f.Has('y') {
		t.Fatalf("a %dx%d cell of a font of %d glyphs", a.Width, a.Height, f.Len())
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

	r = NewRaster(parse(t, pack("", art{9, 3, map[rune][]string{'x': {"##......#", "....#....", "#.......#"}}})).at(9, 3))
	r.Flush(frame, 1, 1)
	if at(1, 0) != fg || at(7, 0) != bg || at(8, 0) != fg || at(4, 1) != fg || at(8, 1) != bg {
		t.Fatalf("the 9 wide x drew %v %v %v / %v %v", at(1, 0), at(7, 0), at(8, 0), at(4, 1), at(8, 1))
	}
}

// TestABGRARasterLaysAPixelOutBlueFirst: once SetBGRA asked, a pixel's bytes are
// its color's blue, green, red and alpha, the frame after it drawn whole
func TestABGRARasterLaysAPixelOutBlueFirst(t *testing.T) {
	r := NewRaster(parse(t, pack("", two)).at(4, 2)) // x's top row is #..#
	frame := []terminal.Cell{{Rune: 'x', Fg: color.RGB{R: 1, G: 2, B: 3}, Bg: color.RGB{R: 4, G: 5, B: 6}}}
	r.Flush(frame, 1, 1)
	r.SetBGRA(true)
	r.Flush(frame, 1, 1)
	if got := r.Pix()[:8]; !bytes.Equal(got, []byte{3, 2, 1, 0xff, 6, 5, 4, 0xff}) {
		t.Fatalf("a set pixel and a clear one are % x, want the foreground's and the background's blue first", got)
	}
}

// TestAMixIsTheTwoColorsByTheShare: each level mixed is the two colors by that share of the
// shades, a half rounded up, in every channel, whichever is the larger and however many levels
// are left out
func TestAMixIsTheTwoColorsByTheShare(t *testing.T) {
	r, rng := &Raster{}, rand.New(rand.NewPCG(21, 22))
	for range 2000 {
		channel := func() uint8 { return [...]uint8{0, 255, uint8(rng.Uint32()), uint8(rng.Uint32())}[rng.IntN(4)] }
		r.fg, r.bg = color.RGB{R: channel(), G: channel(), B: channel()}, color.RGB{R: channel(), G: channel(), B: channel()}
		for _, step := range []int{coarse, 1} {
			r.blend(step)
			for level := step; level < shades; level += step {
				part := func(fg, bg uint8) uint8 {
					return uint8((int(fg)*level + int(bg)*(shades-level) + shades/2) / shades)
				}
				if want := pixel(color.RGB{R: part(r.fg.R, r.bg.R), G: part(r.fg.G, r.bg.G), B: part(r.fg.B, r.bg.B)}); r.mix[level] != want {
					t.Fatalf("%v over %v at %d of %d is %08x, want %08x", r.fg, r.bg, level, shades, r.mix[level], want)
				}
			}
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
	scrolls := 0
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
		var cursor terminal.Cursor
		var under [4]int // the cells it was drawn over, as which of the four shapes and in a color or not
		size := f.at(1+rng.IntN(5), 1+rng.IntN(5))
		if rng.IntN(3) == 0 {
			size = a
		}
		r, ref := NewRaster(size), NewRaster(size)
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
				cursor = terminal.Cursor{X: rng.IntN(cols), Y: rng.IntN(rows), Visible: rng.IntN(4) > 0, Shape: terminal.CursorShape(rng.IntN(9)),
					Color: color.RGB{B: 200}, Colored: rng.IntN(2) == 0}
			}
			r.SetCursor(cursor)
			ref.SetCursor(cursor)
			r.Flush(cells, cols, rows)
			ref.Sync()
			ref.Flush(cells, cols, rows)
			moved, drawn := r.Changed()
			// The rows the cursor left, where a move took it from there, and took
			over, cursored := [4]int{2: int(max((cursor.Shape+1)/2, 1))}, map[int]bool{}
			if over[0], over[1] = cursor.Over(cells, cols, rows); over[0] == over[1] {
				over = [4]int{}
			} else if cursor.Colored {
				over[3] = 1
			}
			if over != under || moved.By != 0 {
				for _, c := range [][4]int{under, over} {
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
	r := NewRaster(a)
	if r.Flush(first, cols, rows); cap(r.runs) < rows/2 {
		t.Errorf("a first frame leaves room for %d runs of the %d a later one may have", cap(r.runs), rows/2)
	}
	cycle := func() {
		for _, cells := range [][]terminal.Cell{apart, first, up} {
			r.Flush(cells, cols, rows)
		}
	}
	if cycle(); r.moved != (Scroll{Rows{0, rows - 1}, 1}) || !slices.Equal(r.runs, []Rows{{rows - 1, rows}}) {
		t.Errorf("a frame a row up moved %v and drew %v", r.moved, r.runs)
	}
	if n := testing.AllocsPerRun(20, cycle); n != 0 {
		t.Errorf("frames of a shape drawn before allocate %v times", n)
	}
}

// TestARasterDrawsInTheMemoryItIsGiven: over frames that change, move their rows and come in other
// sizes, a raster given a part of a larger picture draws there what one of its own memory does and
// touches no pixel around it; a frame there is no room for changes nothing
func TestARasterDrawsInTheMemoryItIsGiven(t *testing.T) {
	const cols, rows, left, top = 9, 24, 5, 3
	a := family(t).Strike(12)
	rng := rand.New(rand.NewPCG(5, 6))
	stride := (cols*a.Width + 2*left) * 4
	memory := bytes.Repeat([]byte{0xa5}, stride*(rows*a.Height+2*top))
	r, own := NewRaster(a), NewRaster(a)
	r.DrawIn(memory[top*stride+left*4:len(memory)-top*stride-left*4], stride)
	cells, moves := make([]terminal.Cell, cols*rows), 0
	for step := range 400 {
		w, h := cols, rows
		if step%50 >= 45 {
			w, h = 1+rng.IntN(cols), 1+rng.IntN(rows)
		}
		if by := 1 + rng.IntN(3); step%2 == 0 {
			copy(cells, cells[by*cols:])
		} else {
			copy(cells[by*cols:], cells)
		}
		for range 3 * cols {
			cells[rng.IntN(len(cells))] = terminal.Cell{Rune: []rune(`x". z`)[rng.IntN(5)], Fg: color.RGB{R: uint8(rng.Uint32())}, Attrs: terminal.Attr(rng.Uint32()) & terminal.AttrStyle}
			if step%3 > 0 {
				break
			}
		}
		cursor := terminal.Cursor{X: rng.IntN(w), Y: rng.IntN(h), Visible: rng.IntN(2) == 0, Shape: terminal.CursorShape(rng.IntN(9))}
		for _, r := range []*Raster{r, own} {
			r.SetCursor(cursor)
			r.Flush(cells, w, h)
		}
		if moved, _ := r.Changed(); moved.By != 0 {
			moves++
		}
		if step%50 == 49 { // of a grid wider than there is room for, and then taller
			was := bytes.Clone(memory)
			r.Flush(make([]terminal.Cell, (cols+3)*rows), cols+3, rows)
			r.Flush(make([]terminal.Cell, cols*(rows+1)), cols, rows+1)
			if !bytes.Equal(memory, was) {
				t.Fatal("a frame with no room for it was drawn")
			}
		}
		line := w * a.Width * 4
		for y := range len(memory) / stride {
			row, in := memory[y*stride:][:stride], y >= top && y < top+h*a.Height
			if in && !bytes.Equal(row[left*4:][:line], own.Pix()[(y-top)*line:][:line]) {
				t.Fatalf("step %d, %dx%d cells: the row of pixels %d is not the frame's", step, w, h, y-top)
			}
			around := append(bytes.Clone(row[:left*4]), row[len(row)-left*4:]...)
			if y < top || y >= top+rows*a.Height {
				around = row
			}
			if len(bytes.Trim(around, "\xa5")) > 0 {
				t.Fatalf("step %d: pixels around the frame changed in row %d", step, y)
			}
		}
	}
	if moves < 100 {
		t.Errorf("%d frames of 400 moved rows, too few to have tried it", moves)
	}
}

// boxes is a font of 300 glyphs in a cell of 12 by 24, a box each: strokes, as a face's
// glyphs are, and no two alike
func boxes(t testing.TB) *Font {
	glyphs := map[rune][]string{}
	for r := range rune(300) {
		left, right, top, foot := int(r%5), 6+int(r%6), 2+int(r%7), 12+int(r%11)
		rows := slices.Repeat([]string{"............"}, 24)
		for y := top; y <= foot; y++ {
			rows[y] = rows[y][:left] + "#" + rows[y][left+1:right] + "#" + rows[y][right+1:]
		}
		rows[top] = rows[top][:left] + strings.Repeat("#", right-left) + rows[top][right:]
		rows[foot] = rows[top]
		glyphs[' '+r] = rows
	}
	return parse(t, pack("bench", art{12, 24, glyphs}))
}

// BenchmarkRasterFlush draws a 120x40 frame of a font of 300 glyphs, at its own size,
// 12x24, whose pixels are covered whole, and at a cell half as large again, after one that
// differs in none of its cells, in a seventh of them, in all, or by a row
func BenchmarkRasterFlush(b *testing.B) {
	f := boxes(b)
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
				r := NewRaster(f.at(cell[0], cell[1]))
				r.Flush(frames[0], w, h)
				r.Flush(frames[1], w, h) // both frames' glyphs are drawn before the clock runs
				b.ReportAllocs()
				b.ResetTimer()
				for i := range b.N {
					r.Flush(frames[i%2], w, h)
				}
			})
		}
	}
}

// BenchmarkTexture encodes a 240x66 frame for a drawer of cells after one that differs in two
// cells of it, a seventh of them or all: letters, pairs no face has and pairs one drew before.
// A take is Frames' whole work for the letters, with no cluster named and with one, which no
// cell holds.
func BenchmarkTexture(b *testing.B) {
	const w, h = 240, 66
	letters := func(i int) terminal.Cell {
		return terminal.Cell{Rune: rune('!' + i*7%94), Fg: color.RGB{R: uint8(i)}}
	}
	pairs := func(i int) terminal.Cell {
		if i&1 != 0 {
			return terminal.Cell{Fg: color.RGB{R: uint8(i)}, Attrs: terminal.AttrSpacer}
		}
		return terminal.Cell{Rune: '一' + rune(i/2%3000), Fg: color.RGB{R: uint8(i)}, Attrs: terminal.AttrWide}
	}
	for _, load := range []struct {
		name        string
		cell        func(i int) terminal.Cell
		faces       []Face
		take, named bool
	}{{"frame/letters", letters, nil, false, false}, {"frame/pairs", pairs, nil, false, false},
		{"frame/drawn", pairs, []Face{&noise{has: func(string) bool { return true }}}, false, false},
		{"take/letters", letters, nil, true, false}, {"take/named", letters, nil, true, true}} {
		for _, change := range []struct {
			name  string
			every int // two cells side by side of as many twos
		}{{"changed=2", w * h}, {"changed=14%", 7}, {"changed=100%", 1}} {
			b.Run(load.name+"/"+change.name, func(b *testing.B) {
				var frames [2][]terminal.Cell
				for i := range w * h {
					cell := load.cell(i)
					frames[0] = append(frames[0], cell)
					if i/2%change.every == 0 {
						cell.Fg.G++
					}
					frames[1] = append(frames[1], cell)
				}
				f, frame := boxes(b), []byte(nil)
				f.Fallback = load.faces
				tex := NewTexture(f.Strike(24))
				frame = tex.Frame(frame, frames[0], w, h, nil)
				changed := terminal.ChangedCells(nil, frames[0], frames[1])
				takes := terminal.NewFrames(tex.Frame)
				if load.named {
					takes.SetCluster(terminal.ClusterFirst, "e\u0301")
				}
				b.ReportAllocs()
				for i := 0; b.Loop(); i++ {
					if load.take {
						takes.Flush(frames[i%2], w, h)
						takes.Take()
					} else {
						frame = tex.Frame(frame[:0], frames[i%2], w, h, changed)
					}
				}
			})
		}
	}
}

// BenchmarkTextureNew encodes 240x66 cells of pairs no frame still held has, and takes the slots
// made for them: a face's glyph drawn, cut in two, kept and handed over, for each
func BenchmarkTextureNew(b *testing.B) {
	const w, h = 240, 66
	f, frame := boxes(b), []byte(nil)
	f.Fallback = []Face{faceFunc(func(mask []byte, runes []rune, _, _, _ int) bool {
		for i := range mask {
			mask[i] = byte(i*37 + int(runes[0]))
		}
		return true
	})}
	tex := NewTexture(f.Strike(24))
	frames := make([][]terminal.Cell, 2+tex.Atlas().Most()/(w*h))
	for i := range frames {
		for k := range w * h / 2 {
			r := rune(0x20000 + i*w*h/2 + k)
			frames[i] = append(frames[i], terminal.Cell{Rune: r, Attrs: terminal.AttrWide}, terminal.Cell{Attrs: terminal.AttrSpacer})
		}
		tex.Frame(nil, frames[i], w, h, nil)
	}
	tex.Made()
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		frame = tex.Frame(frame[:0], frames[i%len(frames)], w, h, nil)
		if made := tex.Made(); len(made) < w*h*tex.size() {
			b.Fatalf("%d bytes of slots made, want one of %d a cell", len(made), tex.size())
		}
	}
}

// TestACellFramePaintedFromTheTextureIsTheRastersPixels: each record's background, its slot in
// its foreground and the lines it asks for give the raster's pixels for the probe and for a live
// frame, the cursor over it in every shape, with faces and with none, at the art's size and at
// others, and for Hack's probe at every size to its own. A new texture holds the lines, ▯ and it
// across a pair, and one for each glyph that shows once a frame brought them
func TestACellFramePaintedFromTheTextureIsTheRastersPixels(t *testing.T) {
	f, alone, faces := family(t), family(t), family(t)
	alone.Bold, alone.Italic = nil, nil
	family := hack(t, "hack.bin")
	family.Bold, family.Italic, family.BoldItalic = hack(t, "hack-bold.bin"), hack(t, "hack-italic.bin"), hack(t, "hack-bolditalic.bin")
	for h := 7; h <= 24; h++ {
		tex := NewTexture(family.Strike(h))
		p := NewProbe(tex, 80)
		d := newDrawer(t, tex)
		if d.take(nil, p.Frame()); !bytes.Equal(d.pixels(), p.Pixels()) {
			t.Errorf("%dx%d: Hack's probe painted from the texture differs from the raster", tex.atlas.Width, h)
		}
	}
	whole := func(runes string) bool { return runes != "一" && strings.ContainsAny(runes, "一國\u0301") }
	faces.Fallback, faces.Bold.Fallback = []Face{shaded, &noise{has: whole}}, []Face{&noise{has: whole}}
	for _, c := range []struct {
		a     *Atlas
		slots int // those the probe's glyphs take
	}{{alone.Strike(12), 3}, {f.Strike(12), 3 + 2 + 2}, {f.Strike(17), 3 + 2 + 2}, {f.Strike(18), 3 + 2 + 2},
		{faces.Strike(12), 3 + 2 + 2 + 2*2}, {faces.Strike(18), 3 + 2 + 2 + 2*2}} {
		tex, size := NewTexture(c.a), c.a.Width*c.a.Height
		if b := tex.Bytes(); word(b, 2) != lineKinds+3 || len(b) != 12+(lineKinds+3)*size || tex.Made() == nil {
			t.Errorf("a new texture of %d bytes holds %d slots of %d, want %d", len(b), word(b, 2), size, lineKinds+3)
		}
		p := NewProbe(tex, 7)
		if n := int(word(tex.Bytes(), 2)); n != lineKinds+3+c.slots {
			t.Errorf("%dx%d: a probe leaves %d slots, want %d", c.a.Width, c.a.Height, n, lineKinds+3+c.slots)
		}
		d := newDrawer(t, tex)
		if d.take(nil, p.Frame()); !bytes.Equal(d.pixels(), p.Pixels()) {
			t.Fatalf("%dx%d: the probe painted from the texture differs from the raster", c.a.Width, c.a.Height)
		}
		r := NewRaster(c.a)
		cell, raster := terminal.NewFrames(tex.Frame), terminal.NewFrames(r.Frame)
		for shape := range terminal.CursorHollow + 1 {
			for x := range 3 { // a pair's halves among them
				cursor := terminal.Cursor{X: x, Visible: true, Shape: shape}
				r.SetCursor(cursor)
				for _, f := range []*terminal.Frames{cell, raster} {
					f.SetCursor(cursor)
					f.Flush(p.Cells())
				}
				frame := cell.Take()
				d.take(tex.Made(), frame)
				if raster.Take(); !bytes.Equal(d.pixels(), r.Pix()) {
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
			for _, draws := range []interface{ SetCluster(rune, string) }{cell, tex, live} {
				draws.SetCluster(terminal.ClusterFirst+rune(i), runes)
			}
		}
		cell.SetCursor(terminal.Cursor{})
		cell.FlushExtras(cells, plane, cols, rows)
		live.FlushExtras(cells, plane, cols, rows)
		frame := cell.Take()
		if d.take(tex.Made(), frame); !bytes.Equal(d.pixels(), live.Pix()) {
			t.Fatalf("%dx%d: a cell frame of clusters and colored underlines differs from the raster", c.a.Width, c.a.Height)
		}
	}
}

// TestACursorInRecordsIsTheRasters: whatever cells and cursors come and go, cells of one color
// and wide runes among them, the records of a texture's frames painted are the picture of a
// raster that drew the frames before, and of one that drew none
func TestACursorInRecordsIsTheRasters(t *testing.T) {
	const cols, rows = 7, 2
	f := family(t)
	rng := rand.New(rand.NewPCG(5, 6))
	colors := []color.RGB{{}, {R: 9, G: 9, B: 9}, {R: 0xc0, G: 0xc0, B: 0xc0}, {R: 0xff, G: 0xff, B: 0xf0}, {R: 200}, {B: 90}}
	tex := NewTexture(f.Strike(18))
	d, frames, live := newDrawer(t, tex), terminal.NewFrames(tex.Frame), NewRaster(f.Strike(18))
	cells := make([]terminal.Cell, cols*rows)
	for step := range 4000 {
		for range rng.IntN(4) {
			i, c := rng.IntN(len(cells)-1), terminal.Cell{Rune: 'x', Fg: colors[rng.IntN(6)], Bg: colors[rng.IntN(6)], Attrs: terminal.Attr(rng.Uint32()) & terminal.AttrStyle}
			if cells[i] = c; rng.IntN(3) == 0 {
				cells[i].Rune, cells[i].Attrs = '一', c.Attrs|terminal.AttrWide
				cells[i+1] = terminal.Cell{Fg: colors[rng.IntN(6)], Bg: c.Bg, Attrs: terminal.AttrSpacer}
			}
		}
		cursor := terminal.Cursor{X: rng.IntN(cols), Y: rng.IntN(rows), Visible: rng.IntN(5) > 0, Shape: terminal.CursorShape(rng.IntN(9)),
			Color: colors[rng.IntN(6)], Colored: rng.IntN(2) == 0}
		switch rng.IntN(4) {
		case 0:
			cursor = live.cursor
		case 1: // recolored where it stands
			own := cursor
			cursor = live.cursor
			cursor.Color, cursor.Colored = own.Color, own.Colored
		}
		live.SetCursor(cursor)
		frames.SetCursor(cursor)
		live.Flush(cells, cols, rows)
		frames.Flush(cells, cols, rows)
		if frame := frames.Take(); frame != nil {
			d.take(tex.Made(), frame)
		}
		anew := NewRaster(f.Strike(18))
		anew.SetCursor(cursor)
		anew.Flush(cells, cols, rows)
		if !bytes.Equal(live.Pix(), anew.Pix()) || !bytes.Equal(d.pixels(), anew.Pix()) {
			t.Fatalf("step %d: under %+v the raster's picture is a new one's %v, the records' %v", step, cursor,
				bytes.Equal(live.Pix(), anew.Pix()), bytes.Equal(d.pixels(), anew.Pix()))
		}
	}
}

// TestAFrameNamesASlotForEachGlyphItBrings: a texture's frame is byte for byte a
// terminal.CellFrame whose ids are the slots a drawer that knows no other counts: one for each
// glyph with ink as the frames first name it, in the cells' order, behind the fixed ones; Made
// has those a frame brought and no other
func TestAFrameNamesASlotForEachGlyphItBrings(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	f := family(t)
	for _, height := range []int{12, 18} {
		tex, slots := NewTexture(f.Strike(height)), map[string]uint32{"0\ufffd": lineKinds}
		tex.Made()
		n := uint32(lineKinds + 3)
		id := func(r rune, attrs terminal.Attr) uint32 {
			style := attrs&terminal.AttrBold | attrs&terminal.AttrItalic>>1
			if face := []*Font{f, f.Bold, f.Italic, nil}[style]; face == nil || !face.Has(r) {
				style = 0
			}
			switch {
			case r == ' ' || r == '\u00a0' || r == '\u2800' || r == '.':
				return 0xffffffff
			case !f.Has(r):
				r = '\ufffd' // the font has no ▯
			}
			key := fmt.Sprint(style) + string(r)
			if _, ok := slots[key]; !ok {
				slots[key] = n
				n++
			}
			return slots[key]
		}
		for step := range 500 {
			cols, rows := 1+rng.IntN(12), 1+rng.IntN(6)
			cells, was := make([]terminal.Cell, cols*rows), make([]terminal.Cell, cols*rows)
			for i := range cells {
				// A wide rune and a spacer that are no pair's are among them, and a cluster of no name
				cells[i] = terminal.Cell{Rune: []rune{'x', '"', '.', 'y', ' ', '\u00a0', '\u2800', '一', 0x301, 'q', 0, -4, terminal.ClusterFirst}[rng.IntN(13)],
					Fg: color.RGB{R: uint8(rng.Uint32()), G: 7}, Bg: color.RGB{B: uint8(rng.Uint32())}, Attrs: terminal.Attr(rng.Uint32()) &^ terminal.AttrWide}
				if was[i] = cells[i]; rng.IntN(3) > 0 {
					was[i].Fg.G++
				}
			}
			changed := terminal.ChangedCells(nil, cells, was)
			if step%5 == 0 {
				changed = nil
			}
			before := n
			got, want := tex.Frame([]byte("ahead"), cells, cols, rows, changed), terminal.CellFrame([]byte("ahead"), cells, cols, rows, changed, id)
			if !bytes.Equal(got, want) {
				t.Fatalf("%d high, step %d: a frame of %dx%d cells is\n%x, want\n%x", height, step, cols, rows, got, want)
			}
			if made := tex.Made(); (made == nil) != (n == before) || made != nil && (word(made, 0) != n || word(made, 1) != before || word(made, 2) != n-before) {
				t.Fatalf("%d high, step %d: a frame that brought slots %d to %d made % x", height, step, before, n, made[:min(len(made), 12)])
			}
		}
	}
}

// TestAFaceIsAskedForAGlyphOnce: over a screen drawn a hundred times, whole and each time with
// two clusters' names swapped, a raster and a texture ask a face once for a rune or a cluster, a
// size and the faces of a style, one no face has once each; a size a zoom comes back to asks for
// nothing, and another for each again. What a screen keeps is not asked for again
// as so many others come and go that they are given up.
func TestAFaceIsAskedForAGlyphOnce(t *testing.T) {
	any := func(of ...string) *noise { return &noise{has: func(s string) bool { return slices.Contains(of, s) }} }
	const joined = "👩\u200d👩"
	first, second, bold := any("一", "x\u0301", "一\u0301", joined), any("z", "一", "\u2764"), any("一")
	f := family(t)
	f.Fallback, f.Bold.Fallback = []Face{first, second}, []Face{bold}
	names := []string{"x\u0301", "一\u0301", joined, "x\u0302"} // the last whole in no face
	var cells []terminal.Cell
	for _, style := range []terminal.Attr{0, terminal.AttrBold, terminal.AttrItalic, terminal.AttrBold | terminal.AttrItalic} {
		for _, r := range []rune{'一', terminal.ClusterFirst + 1, terminal.ClusterFirst + 2} {
			cells = append(cells, terminal.Cell{Rune: r, Fg: color.RGB{G: 200}, Attrs: style | terminal.AttrWide}, terminal.Cell{Attrs: style | terminal.AttrSpacer})
		}
		for _, r := range []rune{'z', 'q', terminal.ClusterFirst, terminal.ClusterFirst + 3} { // no face has the second
			cells = append(cells, terminal.Cell{Rune: r, Fg: color.RGB{G: 200}, Attrs: style})
		}
	}
	for _, a := range []*Atlas{f.Strike(12), f.Strike(18)} {
		sizes := NewTextures(f)
		r, tex := sizes.At(a).Raster(), NewTexture(a)
		for what, draws := range map[string]interface{ SetCluster(rune, string) }{"raster": r, "texture": tex} {
			for _, face := range []*noise{first, second, bold} {
				clear(face.asked)
			}
			for i := range 100 {
				for n, runes := range names {
					if n < 2 { // each a glyph of one column in a pair, and of two in one, in turn
						runes = names[(n+i/2)%2]
					}
					draws.SetCluster(terminal.ClusterFirst+rune(n), runes)
					sizes.SetCluster(terminal.ClusterFirst+rune(n), runes)
				}
				if what == "texture" {
					tex.Frame(nil, cells, len(cells), 1, nil)
					continue
				}
				if i%10 == 5 { // away, and back
					sizes.At(f.Strike(20+i%3)).Raster().Flush(cells, len(cells), 1)
					r = sizes.At(a).Raster()
				}
				r.Sync()
				r.Flush(cells, len(cells), 1)
			}
			one, two := fmt.Sprintf(" %dx%d", a.Width, a.Height), fmt.Sprintf(" %dx%d", 2*a.Width, a.Height)
			// The regular's faces are asked for the three styles that go by them, and for the bold's
			// behind its own
			want := map[*noise]map[string]int{
				bold:   {"一" + two: 1, "x\u0301" + one: 1, "x\u0301" + two: 1, "一\u0301" + two: 1, joined + two: 1, "z" + one: 1, "q" + one: 1, "x\u0302" + one: 1},
				first:  {"一" + two: 1, "x\u0301" + one: 2, "x\u0301" + two: 2, "一\u0301" + two: 2, joined + two: 2, "z" + one: 2, "q" + one: 2, "x\u0302" + one: 2},
				second: {"z" + one: 2, "q" + one: 2, "x\u0302" + one: 2},
			}
			for i, face := range []*noise{first, second, bold} {
				maps.DeleteFunc(face.asked, func(s string, _ int) bool { return !strings.HasSuffix(s, one) && !strings.HasSuffix(s, two) })
				if !maps.Equal(face.asked, want[face]) {
					t.Errorf("%dx%d: a %s asked face %d for %v, want %v", a.Width, a.Height, what, i, face.asked, want[face])
				}
			}
		}
	}

	every := &noise{has: func(s string) bool { return s != "q" }}
	f.Fallback, f.Bold.Fallback = []Face{every}, nil
	r, tex := NewRaster(f.Strike(12)), NewTexture(f.Strike(12))
	r.most, tex.most = 20, 20
	for what, draw := range map[string]func([]terminal.Cell){
		"raster":  func(cells []terminal.Cell) { r.Sync(); r.Flush(cells, len(cells), 1) },
		"texture": func(cells []terminal.Cell) { tex.Frame(nil, cells, len(cells), 1, nil) },
	} {
		clear(every.asked)
		for k := range 50 {
			screen := []terminal.Cell{{Rune: '一', Attrs: terminal.AttrWide}, {Attrs: terminal.AttrSpacer}, {Rune: 'q'}}
			for i := range 8 {
				screen = append(screen, terminal.Cell{Rune: 0xf0000 + rune(8*k+i)})
			}
			draw(screen)
		}
		if n := len(every.asked); n != 2+8*50 || slices.Max(slices.Collect(maps.Values(every.asked))) != 1 {
			t.Errorf("a %s of 20 glyphs at most asked for %d of %d on 50 screens, one of them %d times", what, n, 2+8*50,
				slices.Max(slices.Collect(maps.Values(every.asked))))
		}
	}
}

// TestWhatNoFaceHadIsAskedForAgain: once AskAgain is called, however often, a raster and a texture ask
// their faces once more for what none had, a rune, a cluster drawn as its first rune and a pair, in each
// style and at a size come back to, and draw what one has now; for nothing that was drawn, and nothing
// where no call came. A call while a face is asked holds for that too. A font with no face to ask is
// drawn as ever, and holds nothing of it.
func TestWhatNoFaceHadIsAskedForAgain(t *testing.T) {
	has := map[string]bool{"一": true}
	late := &noise{has: func(s string) bool { return has[s] }}
	f := family(t)
	f.Fallback = []Face{late}
	var cells []terminal.Cell
	for _, r := range []rune{'一', '國', terminal.ClusterFirst} {
		cells = append(cells, terminal.Cell{Rune: r, Fg: color.RGB{G: 200}, Attrs: terminal.AttrWide}, terminal.Cell{Fg: color.RGB{G: 200}, Attrs: terminal.AttrSpacer})
	}
	cells = append(cells, terminal.Cell{Rune: 'q', Fg: color.RGB{G: 200}}, terminal.Cell{Rune: 'q', Fg: color.RGB{G: 200}, Attrs: terminal.AttrItalic}, terminal.Cell{Rune: 'x', Fg: color.RGB{G: 200}})
	sizes, small, large := NewTextures(f), f.Strike(12), f.Strike(18)
	sizes.SetCluster(terminal.ClusterFirst, "一\u0301")
	draw := func(a *Atlas) []byte {
		r := sizes.At(a).Raster()
		r.Flush(cells, len(cells), 1)
		return r.Pix()
	}
	anew := func(a *Atlas) []byte { // by a raster that has asked for nothing
		asked, r := maps.Clone(late.asked), NewRaster(a)
		r.SetCluster(terminal.ClusterFirst, "一\u0301")
		r.Flush(cells, len(cells), 1)
		late.asked = asked
		return r.Pix()
	}
	counts := func(what string, want ...int) { // of the runes below, at a size
		t.Helper()
		for i, a := range []*Atlas{small, large} {
			for k, runes := range []string{"一", "國", "一\u0301", "q"} {
				size := fmt.Sprintf(" %dx%d", 2*a.Width, a.Height)
				if runes == "q" {
					size = fmt.Sprintf(" %dx%d", a.Width, a.Height)
				}
				if n := late.asked[runes+size]; n != want[2*i+min(k, 1)] {
					t.Errorf("%s: %+q is asked for %d times at%s, want %d", what, runes, n, size, want[2*i+min(k, 1)])
				}
			}
		}
	}
	draw(large)
	before := draw(small)
	draw(large)
	counts("once each", 1, 1, 1, 1)
	has["國"], has["一\u0301"], has["q"] = true, true, true
	if !bytes.Equal(draw(small), before) {
		t.Error("it is drawn with no call")
	}
	for range 3 {
		f.AskAgain()
	}
	if !bytes.Equal(draw(small), anew(small)) {
		t.Error("it is not drawn once a face has it")
	}
	counts("asked again at one size", 1, 2, 1, 1)
	draw(large)
	draw(small)
	if !bytes.Equal(draw(large), anew(large)) {
		t.Error("it is not drawn at the other size")
	}
	counts("and at the other", 1, 2, 1, 2)
	f.AskAgain()
	draw(large)
	counts("with all of it drawn", 1, 2, 1, 2)

	f.Fallback = []Face{faceFunc(func(mask []byte, runes []rune, _, _, _ int) bool {
		if has["z"] {
			return shaded(mask, runes, 0, 0, 0)
		}
		has["z"] = true // by another goroutine, and it calls as this one is about to say no
		f.AskAgain()
		return false
	})}
	tex, r, z := NewTexture(small), NewRaster(small), []terminal.Cell{{Rune: 'z', Fg: color.RGB{G: 200}}}
	first := tex.Frame(nil, z, 1, 1, nil)
	delete(has, "z")
	r.Flush(z, 1, 1)
	box := bytes.Clone(r.Pix())
	r.Sync()
	if r.Flush(z, 1, 1); bytes.Equal(tex.Frame(nil, z, 1, 1, nil), first) || bytes.Equal(r.Pix(), box) {
		t.Error("a call as a face is asked is lost")
	}

	f.Fallback = nil
	alone := NewTexture(small)
	frame, made := alone.Frame(nil, cells, len(cells), 1, nil), alone.Made()
	f.AskAgain()
	if again := alone.Frame(nil, cells, len(cells), 1, nil); !bytes.Equal(again, frame) || made == nil || alone.Made() != nil {
		t.Error("a font with no face to ask is drawn otherwise once they are asked again")
	}
	if alone.held.runes != nil || small.Most() != lineKinds+3+f.Len()+f.Bold.Len()+f.Italic.Len() {
		t.Errorf("a font with no face to ask holds %v of them, and has room for %d", alone.held, small.Most())
	}
}

// TestPastItsMostATextureGivesUpWhatNoCellHolds: over random frames that bring more glyphs than
// its slots hold, changed, moved and their clusters named anew, each cell a texture's drawer
// shows is the raster's, but ▯ where the frame that brought it asked for more by itself. A
// raster held to as many draws every one, at any size. Neither holds more than its most.
func TestPastItsMostATextureGivesUpWhatNoCellHolds(t *testing.T) {
	rng := rand.New(rand.NewPCG(14, 14))
	f := family(t)
	bare := [2]*Raster{NewRaster(f.Strike(12)), NewRaster(f.Strike(12))} // with no face to ask
	f.Fallback = []Face{&noise{has: func(s string) bool { return s[len(s)-1]%5 != 0 }}}
	f.Bold.Fallback = []Face{&noise{has: func(s string) bool { return s[len(s)-1]%3 == 0 }}}
	a := f.Strike(12)
	names := map[rune]string{}
	cell := func() terminal.Cell {
		c := terminal.Cell{Fg: color.RGB{R: uint8(rng.Uint32()), G: 90}, Bg: color.RGB{B: uint8(rng.Uint32())}}
		c.Attrs = terminal.Attr(rng.Uint32()&rng.Uint32()) & (terminal.AttrStyle | terminal.AttrWide | terminal.AttrSpacer)
		switch c.Rune = 'α' + rng.Int32N(25); rng.IntN(4) {
		case 0:
			c.Rune = 'x'
		case 1:
			c.Rune, c.Attrs = '一'+rng.Int32N(90), c.Attrs|terminal.AttrWide
		case 2:
			c.Rune = terminal.ClusterFirst + rng.Int32N(9)
		}
		if c.Attrs&terminal.AttrSpacer != 0 {
			c.Rune = 0
		}
		return c
	}
	short, boxes, full := 0, 0, 0
	for round := range 60 {
		cols, rows, most := 2+rng.IntN(12), 1+rng.IntN(7), 2+rng.IntN(60)
		size := a
		if round%2 == 0 {
			size = f.at(1+rng.IntN(15), 1+rng.IntN(25))
		}
		r, tex := NewRaster(size), NewTexture(a)
		r.most, tex.most = most, most
		cells, takes, d := make([]terminal.Cell, cols*rows), terminal.NewFrames(tex.Frame), newDrawer(t, tex)
		over := make([]bool, cols*rows) // by cell, whether the frame that brought it asked for too many
		for i := range cells {
			if cells[i] = cell(); i > 0 && cells[i-1].Attrs&terminal.AttrWide != 0 {
				cells[i].Rune, cells[i].Attrs = 0, cells[i].Attrs&^terminal.AttrWide|terminal.AttrSpacer
			}
		}
		for n, runes := range names {
			for _, draws := range []interface{ SetCluster(rune, string) }{r, tex, takes} {
				draws.SetCluster(n, runes)
			}
		}
		for step := range 60 {
			if by := rng.IntN(rows); rng.IntN(4) == 0 {
				copy(cells, cells[by*cols:])
			}
			for range rng.IntN(1 + len(cells)/3) {
				i := rng.IntN(len(cells))
				if cells[i] = cell(); cells[i].Attrs&terminal.AttrWide != 0 && i+1 < len(cells) {
					cells[i+1].Rune, cells[i+1].Attrs = 0, terminal.AttrSpacer|cells[i].Attrs&terminal.AttrStyle
				}
			}
			for range rng.IntN(3) {
				n := terminal.ClusterFirst + rng.Int32N(9)
				names[n] = []string{"x", "β", "國", "❤\ufe0f", ""}[rng.IntN(5)] + string('\u0301'+rng.Int32N(9))
				for _, draws := range []interface{ SetCluster(rune, string) }{r, tex, takes} {
					draws.SetCluster(n, names[n])
				}
			}
			// The frame's own picture, how many glyphs it asks for, and it with ▯ in place of those,
			// across a pair and in a column, as where a cluster is its first rune in the left half
			fresh, ample, box := NewRaster(a), NewTexture(a), [2][]terminal.Cell{slices.Clone(cells), slices.Clone(cells)}
			for n, runes := range names {
				fresh.SetCluster(n, runes)
				ample.SetCluster(n, runes)
			}
			ample.Frame(nil, cells, cols, rows, nil)
			for i, c := range cells {
				if c.Rune == 0 {
					continue
				}
				box[0][i].Rune, box[1][i].Rune = 'q', 'q'
				if _, attrs := terminal.CellGlyph(cells[i/cols*cols:][:cols], i%cols); attrs&terminal.AttrWide != 0 {
					box[0][i].Rune = '一'
				}
			}
			takes.Flush(cells, cols, rows)
			frame := takes.Take()
			for _, i := range d.take(tex.Made(), frame) {
				if over[i] = ample.held.len()+ample.drawn > most; over[i] {
					short++
				}
			}
			r.Flush(cells, cols, rows)
			fresh.Flush(cells, cols, rows)
			bare[0].Flush(box[0], cols, rows)
			bare[1].Flush(box[1], cols, rows)
			where := fmt.Sprintf("round %d, step %d: %dx%d cells of %d glyphs, %d at most", round, step, cols, rows, ample.held.len()+ample.drawn, most)
			got, line := d.pixels(), 4*cols*a.Width
			for i := range cells {
				same := func(pix []byte) bool {
					for y := range a.Height {
						at := (i/cols*a.Height+y)*line + i%cols*4*a.Width
						if !bytes.Equal(got[at:][:4*a.Width], pix[at:][:4*a.Width]) {
							return false
						}
					}
					return true
				}
				if same(fresh.Pix()) {
					continue
				}
				if boxes++; !over[i] || !same(bare[0].Pix()) && !same(bare[1].Pix()) {
					t.Fatalf("%s: cell %d, %+v, is neither its glyph nor ▯ for want of room, %v: %+v %q", where, i, cells[i], over[i], cells[i-1], names)
				}
			}
			for what, g := range map[string]*glyphs{"texture": &tex.glyphs, "raster": r.glyphs} {
				if n := g.held.len() + g.drawn; n > most || len(g.kept) > (g.fixed+most)*g.size() {
					t.Fatalf("%s: the %s holds %d in %d bytes", where, what, n, len(g.kept))
				} else if n == most {
					full++
				}
			}
			if size != a {
				fresh = NewRaster(size)
				for n, runes := range names {
					fresh.SetCluster(n, runes)
				}
				fresh.Flush(cells, cols, rows)
			}
			if !bytes.Equal(r.Pix(), fresh.Pix()) {
				t.Fatalf("%s: a raster past its most draws another picture", where)
			}
		}
	}
	if short < 1000 || boxes < 1000 || full < 1000 {
		t.Errorf("%d cells came in a frame of too many, %d were ▯ and %d times all was full: too few to have tried it", short, boxes, full)
	}
}

// TestGlyphsTakeMemoryAsTheyAreKept: a new raster and a new texture hold the fixed slots alone,
// then twice what their glyphs take at most, and 8 MiB however many frames bring others, where
// a raster draws as one new to the frame
func TestGlyphsTakeMemoryAsTheyAreKept(t *testing.T) {
	f := boxes(t)
	a := f.Strike(24)
	if n := a.Most(); n != lineKinds+3+300 {
		t.Errorf("a texture with no face to ask is to have %d slots, want one for each glyph and %d", n, lineKinds+3)
	}
	f.Fallback = []Face{&noise{has: func(string) bool { return true }}}
	const cols, rows, frames, size = 25, 20, 75, 12 * 24
	r, tex, cells := NewRaster(a), NewTexture(a), make([]terminal.Cell, cols*rows)
	longest := [2]int{}
	for k := range frames {
		for i := range cells {
			cells[i] = terminal.Cell{Rune: 0xf0000 + rune(k*len(cells)+i), Fg: color.RGB{R: 200, G: uint8(i)}}
		}
		if k == 0 && (cap(r.kept) > 64*size || cap(tex.kept) > 64*size) {
			t.Error("a new raster or a new texture has room for more than 64 slots")
		}
		tex.Frame(nil, cells, cols, rows, nil)
		r.Flush(cells, cols, rows)
		for i, b := range [][]byte{r.kept, tex.kept} {
			if longest[i] = max(longest[i], len(b)); cap(b) > min(2*longest[i], 8<<20+(lineKinds+3)*size) {
				t.Fatalf("frame %d: glyphs of %d bytes at most, of %d, have room for %d", k, longest[i], i, cap(b))
			}
		}
		if slots := int(word(tex.Bytes(), 2)); slots > a.Most() || slots < min(tex.fixed+(k+1)*len(cells), a.Most()-3) {
			t.Fatalf("frame %d: a texture has %d slots and is to have %d", k, slots, a.Most())
		}
		if k%10 == 9 || k == frames-1 {
			fresh := NewRaster(a)
			if fresh.Flush(cells, cols, rows); !bytes.Equal(r.Pix(), fresh.Pix()) {
				t.Fatalf("frame %d: a raster that kept glyphs of others draws another picture", k)
			}
		}
	}
	if most := 8 << 20 / size; a.Most() != lineKinds+3+most || len(tex.kept) != (tex.fixed+most)*size || len(r.kept) != len(tex.kept) {
		t.Errorf("full, a texture that is to have %d slots keeps %d bytes and a raster %d, want %d glyphs", a.Most(), len(tex.kept), len(r.kept), most)
	}
}

// TestASizeComeBackToHasItsGlyphs: the textures of a font are one for each size, made once, that
// hold what was drawn at it and know every cluster named, whatever size was drawn at then; those
// left take 8 MiB at most, the ones longest ago given up first
func TestASizeComeBackToHasItsGlyphs(t *testing.T) {
	f := family(t)
	f.Fallback = []Face{&noise{has: func(string) bool { return true }}}
	sizes, cells := NewTextures(f), []terminal.Cell{{Rune: 'x'}, {Rune: terminal.ClusterFirst}}
	small := sizes.At(f.Strike(12))
	sizes.SetCluster(terminal.ClusterFirst, "z\u0301")
	small.Frame(nil, cells, 2, 1, nil)
	drawn := len(small.inks)
	large := sizes.At(f.Strike(24))
	if large == small || large.Atlas().Height != 24 || large.names[terminal.ClusterFirst].two != "z\u0301" {
		t.Error("another size has the texture of the one before, or knows no name")
	}
	if sizes.At(f.Strike(12)) != small || small.Made() != nil {
		t.Error("a size come back to has a texture of its own, or slots its bytes have as made")
	}
	if small.Frame(nil, cells, 2, 1, nil); len(small.inks) != drawn || small.Made() != nil {
		t.Error("a size come back to draws its glyphs again")
	}
	for h := range 60 { // each fills a megabyte or so
		tex := sizes.At(f.Strike(30 + h))
		screen := make([]terminal.Cell, 1<<20/tex.size())
		for i := range screen {
			screen[i].Rune = 0xf0000 + rune(i)
		}
		tex.Frame(nil, screen, len(screen), 1, nil)
		others := 0
		for _, t := range sizes.kept[1:] {
			others += len(t.kept)
		}
		if others > keptMost || sizes.kept[0] != tex || h > 0 && sizes.kept[1].atlas.Height != 29+h {
			t.Fatalf("after %d sizes, %d textures besides the last hold %d bytes", h, len(sizes.kept)-1, others)
		}
	}
	if len(sizes.kept) < 6 || sizes.At(f.Strike(12)) == small {
		t.Errorf("%d textures are kept, the one drawn first among them", len(sizes.kept))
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
	f := family(t)
	for _, cell := range [][3]int{{6, 12, 0}, {6, 12, 1}, {13, 34, 0}} {
		cw, ch := cell[0], cell[1]
		pixels := func(cells []terminal.Cell, extras [][]terminal.Extra) *Raster {
			r := NewRaster(f.at(cw, ch))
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
	for _, c := range []struct {
		runes      string
		cells, was []terminal.Cell // what holds the cluster, and what it is drawn as
	}{
		{"x\u0301", one(n), one('z')}, {"x\u0302", one(n), one('x')}, {"x\ufe0f", one(n), one('x')}, {"z\u0302", one(n), one('z')},
		{"一\u0301", one(n), one('\ufffd')}, {"", one(n), one('\ufffd')}, {"\u0301", one(n), one('\ufffd')},
		{"一\u0301", two(n), two('一')}, {"一\u0302", two(n), two('一')}, {"國\u0301", two(n), two('國')}, {"", two(n), alone('\ufffd')},
		{"x\ufe0f", two(n), two('一')}, {"x\u0301", two(n), two('一')}, {"x\u0302", two(n), alone('x')},
	} {
		for _, size := range [][2]int{{6, 12}, {13, 25}} {
			r, want := NewRaster(f.at(size[0], size[1])), NewRaster(f.at(size[0], size[1]))
			r.SetCluster(n, c.runes)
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
		size := f.at(1+rng.IntN(9), 1+rng.IntN(9))
		r := NewRaster(size)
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
			fresh := NewRaster(size)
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

// drawer is a drawer of a texture's frames, as a shader or a view's in Java is one: the slots
// it was handed, and the records of the frame it holds
type drawer struct {
	t          *testing.T
	w, h       int
	mask       []byte // a slot below the last
	handed     []bool
	cols, rows int
	cells      [][3]uint32    // a cell's slot, foreground and background
	under      map[int]uint32 // its underline's color, and at cursorInk that of the cursor's line
}

const cursorInk = 0xfffffffe

func word(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[4*i:]) }

func newDrawer(t *testing.T, tex *Texture) *drawer {
	b := tex.Bytes()
	d := &drawer{t: t, w: int(word(b, 0)), h: int(word(b, 1)), mask: bytes.Clone(b[12:])}
	d.handed = slices.Repeat([]bool{true}, int(word(b, 2)))
	if len(d.mask) != len(d.handed)*d.w*d.h {
		t.Fatalf("a texture of %d bytes counts %d slots of %dx%d", len(b), len(d.handed), d.w, d.h)
	}
	return d
}

// take takes the slots made for a frame and then the frame, and returns the cells it changed
func (d *drawer) take(made, frame []byte) (changed []int) {
	d.t.Helper()
	if size := d.w * d.h; made != nil {
		if n := int(word(made, 0)) - len(d.handed); n > 0 {
			d.handed, d.mask = append(d.handed, make([]bool, n)...), append(d.mask, make([]byte, n*size)...)
		}
		for made = made[4:]; len(made) > 0; {
			first, n := int(word(made, 0)), int(word(made, 1))
			made = made[8+copy(d.mask[first*size:][:n*size], made[8:]):]
			for i := range n {
				d.handed[first+i] = true
			}
		}
	}
	if frame == nil {
		return nil
	}
	cols, rows, n := int(word(frame, 0)), int(word(frame, 1)), int(word(frame, 2))
	if cols != d.cols || rows != d.rows {
		d.cols, d.rows, d.cells, d.under = cols, rows, make([][3]uint32, cols*rows), map[int]uint32{}
		if n != cols*rows {
			d.t.Fatalf("the first frame of %dx%d cells has %d records", cols, rows, n)
		}
	}
	for r := range n {
		i, c := int(word(frame, 3+4*r)), [3]uint32{word(frame, 4+4*r), word(frame, 5+4*r), word(frame, 6+4*r)}
		if attrs := terminal.Attr(c[1]>>24 | c[2]>>24<<8); attrs>>6&3 < 3 && attrs&(terminal.AttrWide|terminal.AttrSpacer) != 0 {
			d.t.Fatalf("cell %d's record has a pair's bits, %#x", i, attrs)
		}
		if slot := int(int32(c[0])); slot >= 0 && (slot >= len(d.handed) || !d.handed[slot]) {
			d.t.Fatalf("cell %d is slot %d, which the drawer was not handed", i, slot)
		}
		d.cells[i], changed = c, append(changed, i)
		delete(d.under, i)
	}
	delete(d.under, cursorInk)
	for at := 3 + 4*n; at < len(frame)/4; at += 2 {
		d.under[int(word(frame, at))] = word(frame, at+1)
	}
	return changed
}

// pixels is the frame held as RGBA, each texel the shade of the raster's that it is nearest to
func (d *drawer) pixels() []byte {
	pix := make([]byte, 4*d.cols*d.w*d.rows*d.h)
	for i, c := range d.cells {
		slot, fg, bg := int(int32(c[0])), c[1], c[2]
		attrs := terminal.Attr(fg>>24 | bg>>24<<8)
		at := 4 * (i/d.cols*d.h*d.cols*d.w + i%d.cols*d.w)
		over := func(slot int, color uint32) { // mixes color over the cell by a slot, or fills it for none
			for p := range d.w * d.h {
				level := shades
				if slot >= 0 {
					level = (int(d.mask[slot*d.w*d.h+p])*shades + 127) / 255
				}
				px := pix[at+4*(p/d.w*d.cols*d.w+p%d.w):][:4]
				for k := range 3 {
					of := int(color >> (16 - 8*k) & 0xff)
					px[k] = byte((of*level + int(px[k])*(shades-level) + shades/2) / shades)
				}
				px[3] = 0xff
			}
		}
		if over(-1, bg); slot >= 0 {
			over(slot, fg)
		}
		if attrs&terminal.AttrUnderline != 0 {
			line, ok := d.under[i]
			if !ok {
				line = fg
			}
			over(int(attrs&terminal.AttrUnderlineShape>>11), line)
		}
		if attrs&terminal.AttrStrikethrough != 0 {
			over(4, fg)
		}
		if line := int(attrs >> 6 & 3); line != 0 { // the cursor's
			if line == 3 {
				line += int(attrs >> 13 & 3)
			}
			ink, ok := d.under[cursorInk]
			if !ok {
				ink = fg
			}
			over(4+line, ink)
		}
	}
	return pix
}

// TestAStyledCellIsDrawnInItsFace: a bold cell takes the bold's glyph and an italic
// one the italic's, a rune that face lacks being drawn regular, as both styles are where the
// font has no face of the two; dim and blink draw none
func TestAStyledCellIsDrawnInItsFace(t *testing.T) {
	f := family(t)
	const bold, italic = terminal.AttrBold, terminal.AttrItalic
	for _, c := range []struct {
		r     rune
		attrs terminal.Attr
		face  *Font
	}{
		{'x', 0, f}, {'x', bold, f.Bold}, {'"', bold, f}, {'x', italic, f.Italic}, {'x', bold | italic, f},
		{'y', italic, f}, {'x', bold | terminal.AttrBlink, f.Bold},
	} {
		for _, height := range []int{12, 18} {
			pixels := func(f *Font, attrs terminal.Attr) []byte {
				r := NewRaster(f.Strike(height))
				r.Flush([]terminal.Cell{{Rune: c.r, Fg: color.RGB{R: 255}, Attrs: attrs}}, 1, 1)
				return r.Pix()
			}
			if !bytes.Equal(pixels(f, c.attrs), pixels(c.face, 0)) {
				t.Errorf("%q under %#x at %d pixels is not drawn as it is in the face it asks for, or in the regular", c.r, c.attrs, height)
			}
		}
	}
}

// TestAFaceDrawsARuneTheFontLacksAsTheFontWould: a font with y taken out of it and a
// face that covers what y does, a bold cell's from the bold, is the picture of the font
// that holds it, at any size, whatever the style, the cursor and the byte order. No face is
// asked for a rune the font holds.
func TestAFaceDrawsARuneTheFontLacksAsTheFontWould(t *testing.T) {
	whole, less := family(t), family(t, 'y')
	draws := func(f, held *Font) { // gives f a face that draws y as held does
		f.Fallback = []Face{shaded, faceFunc(func(mask []byte, runes []rune, width, height, _ int) bool {
			if !slices.Equal(runes, []rune{'y'}) {
				if strings.ContainsRune("x\".\ufffd", runes[0]) {
					t.Errorf("a face is asked for %q, which the font holds", runes)
				}
				return false
			}
			for i, level := range levels(held, 'y', width, height) {
				mask[i] = byte((int(level)*255 + shades/2) / shades)
			}
			return true
		})}
	}
	draws(less, whole)
	draws(less.Bold, whole.Bold)
	var cells []terminal.Cell
	for i, r := range `xyy"y.yxy y` {
		for _, style := range []terminal.Attr{0, terminal.AttrBold, terminal.AttrItalic, terminal.AttrBold | terminal.AttrItalic} {
			cells = append(cells, terminal.Cell{Rune: r, Fg: color.RGB{R: uint8(i * 20)}, Bg: color.RGB{G: 90, B: 200}, Attrs: style})
		}
	}
	for _, size := range [][2]int{{6, 12}, {18, 24}, {7, 17}, {5, 9}} {
		held, asked := NewRaster(whole.at(size[0], size[1])), NewRaster(less.at(size[0], size[1]))
		for _, r := range []*Raster{held, asked} {
			r.SetBGRA(size[0] > 6)
			r.SetCursor(terminal.Cursor{X: 5, Y: 1, Visible: true}) // over a y
			r.Flush(cells, 11, 4)
		}
		if !bytes.Equal(asked.Pix(), held.Pix()) {
			t.Errorf("at %v a face's y is not the picture the font's is", size)
		}
	}
}

// TestAShareIsAShadeAndBack: every share of 255 is the shade nearest it, and every shade the
// share nearest it, wherever in a mask of any length it lies and whatever lies beside it
func TestAShareIsAShadeAndBack(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for n := range 20 {
		src, got := make([]byte, n), make([]byte, n)
		for range 500 {
			for _, c := range []struct {
				name     string
				from, to int
				of       func(uint64) uint64
			}{{"a share", 255, shades, toShades}, {"a shade", shades, 255, toShares}} {
				for i := range src {
					src[i] = byte(rng.IntN(c.from + 1))
				}
				eights(got, src, c.of)
				for i, v := range src {
					if want := (int(v)*c.to + c.from/2) / c.from; int(got[i]) != want {
						t.Fatalf("%s of %d, byte %d of %v, becomes %d, want %d", c.name, v, i, src, got[i], want)
					}
				}
			}
		}
	}
}

// TestAFacesPixelMixesTheColorsByItsShare: a pixel a face covers in part is the cell's two
// colors by that part, next to the font's own glyph in the same two, and each half of a pair
// has its own columns. A rune no face draws is as with none, and a glyph of whole pixels
// mixes no color.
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
	fg.B = 3
	if r.Flush(row("xx  xx    "), len(cells), 1); r.mixed != 0 {
		t.Error("a frame of glyphs of whole pixels mixes the levels between")
	}
}

// TestAFacesGlyphOnceKeptIsDrawnWithNoAllocation: frames of a face's glyphs alone, a pair's
// and a cluster's among them, and of underlines in a color, drawn or encoded once two of their
// size were
func TestAFacesGlyphOnceKeptIsDrawnWithNoAllocation(t *testing.T) {
	f := family(t)
	f.Fallback = []Face{shaded}
	frames := [2][]terminal.Cell{{{Rune: 'z'}, {Rune: 'z'}, {Rune: 'z'}}, {{Rune: 'z', Attrs: terminal.AttrBold}, {Rune: '一', Attrs: terminal.AttrWide}, {Attrs: terminal.AttrSpacer}}}
	r, tex, plane, frame := NewRaster(f.Strike(12)), NewTexture(f.Strike(12)), [][]terminal.Extra{{{Kind: terminal.UnderRGB}}}, []byte(nil)
	r.SetCluster(terminal.ClusterFirst, "z\u0301")
	tex.SetCluster(terminal.ClusterFirst, "z\u0301")
	frames[0][1].Rune, frames[0][0].Attrs = terminal.ClusterFirst, terminal.AttrUnderline
	cycle := func() {
		r.FlushExtras(frames[0], plane, 3, 1)
		r.Flush(frames[1], 3, 1)
		for _, cells := range frames {
			frame = tex.Frame(frame[:0], cells, 3, 1, nil)
			tex.Made()
		}
	}
	cycle()
	if n := testing.AllocsPerRun(20, cycle); n != 0 {
		t.Errorf("two frames of a face's glyphs allocate %v times", n)
	}
}

// TestARuneNoFaceHasIsARectangle: alone or first in a cluster, a rune no face has is the
// font's ▯, a wide one across both its cells, and U+FFFD in a font with no ▯; a space,
// or braille of no dot, that the font lacks is blank, as all are in a font with neither. A
// drawer of the texture's paints the same.
func TestARuneNoFaceHasIsARectangle(t *testing.T) {
	box, other := []string{"######", "#....#", "######"}, []string{"#.....", ".#....", "..#..."}
	const blank = "............ ............ ............"
	const one, two = "######...... #....#...... ######......", "############ ##........## ############"
	for name, c := range map[string]struct {
		glyphs   map[rune][]string
		one, two string // what a rune of one column and one of two are drawn as
	}{
		"a font with ▯":     {map[rune][]string{'x': other, '▯': box, '\ufffd': other}, one, two},
		"with U+FFFD alone": {map[rune][]string{'x': other, '\ufffd': box}, one, two},
		"with neither":      {map[rune][]string{'x': other}, blank, blank},
	} {
		tex := NewTexture(parse(t, pack("", art{6, 3, c.glyphs})).at(6, 3))
		r, cells, paints := NewRaster(tex.Atlas()), terminal.NewFrames(tex.Frame), newDrawer(t, tex)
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
				for _, draws := range []interface{ SetCluster(rune, string) }{r, cells, tex} {
					draws.SetCluster(d.rune, d.cluster)
				}
			}
			r.Flush(row, 2, 1)
			cells.Flush(row, 2, 1)
			var got strings.Builder
			for i := range 3 * 12 {
				if i > 0 && i%12 == 0 {
					got.WriteByte(' ')
				}
				got.WriteByte(".#"[r.Pix()[4*i]>>7])
			}
			if got.String() != d.want {
				t.Errorf("%s, %s: drawn %s, want %s", name, d.what, got.String(), d.want)
			}
			frame := cells.Take()
			if paints.take(tex.Made(), frame); !bytes.Equal(paints.pixels(), r.Pix()) {
				t.Errorf("%s, %s: painted from the texture it is another picture", name, d.what)
			}
		}
	}
}

// TestAFaceIsToldTheLineTheFontsLettersStandOn: four fifths of the cell and a half down, and
// the size of what it is to cover, a cell or a pair's two
func TestAFaceIsToldTheLineTheFontsLettersStandOn(t *testing.T) {
	f := family(t)
	for _, c := range [][3]int{{1, 12, 10}, {2, 12, 10}, {1, 16, 13}, {2, 17, 14}, {1, 24, 19}} { // columns, a height and its line
		var told []int
		f.Fallback = []Face{faceFunc(func(mask []byte, _ []rune, width, height, baseline int) bool {
			told = []int{len(mask), width, height, baseline}
			return true
		})}
		cells := []terminal.Cell{{Rune: '一', Attrs: terminal.AttrWide}, {Attrs: terminal.AttrSpacer}}
		if c[0] == 1 {
			cells = []terminal.Cell{{Rune: 'z'}}
		}
		width := c[0] * (c[1] / 2)
		if NewRaster(f.Strike(c[1])).Flush(cells, c[0], 1); !slices.Equal(told, []int{width * c[1], width, c[1], c[2]}) {
			t.Errorf("in %d columns %d high a face is told %v", c[0], c[1], told)
		}
	}
}

// TestALineLiesInItsCellAndJoinsTheNext: at any size a line's bars lie in the cell; a
// single and a double underline, a strikethrough and the cursor's underline reach
// both its edges, the cursor's bar its head and foot from the left one, its hollow block
// all four, less the one between a pair's halves, a wave has a bar in each column, no more than its thickness from the next one's, the next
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
					case kind >= lineHollow:
						thick := min(max(1, (h+8)/16), w, h)
						left, right := kind != lineHollowRight, kind != lineHollowLeft
						if want := 2 + map[bool]int{true: 1}[left] + map[bool]int{true: 1}[right]; len(bars) != want ||
							left && !slices.Contains(bars, bar{0, 0, thick, h}) || right && !slices.Contains(bars, bar{w - thick, 0, thick, h}) {
							t.Fatalf("%dx%d: the hollow block, line %d, is %+v", w, h, kind, bars)
						}
					case kind != lineCurly && kind != lineDotted && (b.x != 0 || b.w != w):
						t.Fatalf("%dx%d: line %d stops short of an edge: %+v", w, h, kind, b)
					}
				}
			}
		}
	}
}

// broken is a font file off its layout in each way Parse refuses
func broken() map[string][]byte {
	good := pack("two", two)
	edit := func(at int, b ...byte) []byte {
		file := bytes.Clone(good)
		copy(file[at:], b)
		return file
	}
	return map[string][]byte{
		"another magic":                       edit(3, '1'),
		"no header":                           good[:header-1],
		"its runes cut short":                 good[:header+4+12+11],
		"more glyphs than it holds":           edit(48, 0xff, 0xff, 0xff, 0xff),
		"a name that is not UTF-8":            edit(header, 0xff),
		"a set byte after the name":           edit(header+3, 1),
		"a rune twice":                        edit(header+8, '"'),
		"a rune past the last code point":     edit(header+14, 0x11),
		"an outline past its end":             edit(header+4+12+8, 0xff, 0xff),
		"no outline":                          good[:header+4+24],
		"a smallest cell a pixel high":        edit(6, 1, 0),
		"a size of its own under the least":   edit(8, 1, 0),
		"a column no unit wide":               edit(10, 0, 0),
		"a column too wide":                   edit(10, 0xff, 0xff),
		"small letters of no height":          edit(16, 0, 0),
		"capitals under small letters":        edit(18, 1, 0),
		"a line of box drawing before itself": edit(24, 1, 0),
	}
}

// TestAFileOffTheLayoutIsRefused: Parse takes a font file and nothing that differs from one in
// its magic, its measures, its name, the order of its runes or where its outlines lie
func TestAFileOffTheLayoutIsRefused(t *testing.T) {
	parse(t, pack("two", two))
	for what, file := range broken() {
		if _, err := Parse(file); err == nil {
			t.Errorf("a file with %s was taken", what)
		}
	}
}

// FuzzParse: Parse returns whatever the bytes, and of a file it takes each rune is found at its
// place and none beside it, and each glyph is drawn in its cell or as nothing, however its
// outline is broken
func FuzzParse(f *testing.F) {
	f.Add(pack("two", two))
	for _, file := range broken() {
		f.Add(file)
	}
	for _, parts := range [][]byte{{5, 5, 0, 0, 5, 200, 3, 7}, {3, 1, 0, 0}, {0x81, 0x80, 0x80, 0x80, 0x7f}, {0xfe, 0xff, 0xff, 0xff, 0x07}, {2, 3, 1, 2, 0, 9, 4, 4}} {
		file := pack("", art{4, 2, map[rune][]string{'x': two.glyphs['x'], 'y': nil}})
		f.Add(append(file[:len(file)-1], parts...)) // y's outline
	}
	f.Fuzz(func(t *testing.T, file []byte) {
		font, err := Parse(file)
		if err != nil {
			return
		}
		runes, pen := font.Runes(), pen{}
		for i, r := range runes {
			at, held := font.index(r)
			if _, next := font.index(r + 1); !held || at != i || next != (i+1 < len(runes) && runes[i+1] == r+1) {
				t.Fatalf("%U is glyph %d and found at %d, held %v, the one past it held %v", r, i, at, held, next)
			}
			for _, size := range [][2]int{{1, 1}, {4, 7}, {5, 9}, {6, 12}, {9, 19}} {
				mask := make([]byte, size[0]*size[1])
				inked := pen.draw(mask, font.at(size[0], size[1]), i, size[0])
				if slices.Max(mask) > shades || inked != (slices.Max(mask) > 0) {
					t.Fatalf("%U at %v covers up to %d, inked %v", r, size, slices.Max(mask), inked)
				}
			}
		}
	})
}

// TestACellIsAsLargeAsIsAsked: a font's cell is as tall as asked, none under its smallest, and
// half as wide, an odd one as the even one below it, or under 12 above it; one by a screen's
// density is twice as high as wide, and a zoom stops at the height of the smallest that is, fewer
// dp on a denser screen
func TestACellIsAsLargeAsIsAsked(t *testing.T) {
	f, small := family(t), hack(t, "hack.bin")
	if least, own := f.Sizes(); least != 12 || own != 12 {
		t.Errorf("the font is from %d pixels a line, %d its own", least, own)
	}
	for height, want := range map[int][2]int{0: {6, 12}, 12: {6, 12}, 13: {6, 13}, 17: {8, 17}, 24: {12, 24}, 99: {49, 99}} {
		if a := f.Strike(height); a.Width != want[0] || a.Height != want[1] {
			t.Errorf("%d pixels are a cell of %dx%d, want %v", height, a.Width, a.Height, want)
		}
	}
	for height, want := range map[int][2]int{0: {4, 7}, 7: {4, 7}, 8: {4, 8}, 9: {5, 9}, 10: {5, 10}, 11: {6, 11}, 12: {6, 12}, 13: {6, 13}} {
		if a := small.Strike(height); a.Width != want[0] || a.Height != want[1] {
			t.Errorf("Hack's %d pixels are a cell of %dx%d, want %v", height, a.Width, a.Height, want)
		}
	}
	for dp, want := range map[float64]int{0: 8, 7: 8, 8.9: 8, 9: 10, 11: 12} {
		if a := small.Cell(1, dp); a.Height != want || a.Width != want/2 {
			t.Errorf("Hack at %g dp is a cell of %dx%d, want it %d high", dp, a.Width, a.Height, want)
		}
	}
	if got := (Zoom{Least: 4, Most: 40, Step: 0.5}).Scale(small, 1, 24, 0.01); got != 8 {
		t.Errorf("a zoom of Hack stops at %g dp, want 8", got)
	}
	for _, c := range []struct {
		density, dp float64
		h           int
	}{{1, 24, 24}, {1, 20, 20}, {1, 13, 14}, {1, 4, 12}, {2.5, 7, 18}, {3, 12, 36}, {1.5, 96, 144}} {
		if a := f.Cell(c.density, c.dp); a.Height != c.h || a.Width != c.h/2 {
			t.Errorf("%g dp at density %g: a %dx%d cell, want it %d high", c.dp, c.density, a.Width, a.Height, c.h)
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

// TestAPixelIsCoveredByItsShare: of random triangles, some of them past the box, the fill gives
// each pixel the share of it they lie over to the nearest shade it keeps, as counted at points
func TestAPixelIsCoveredByItsShare(t *testing.T) {
	const w, h, fine = 5, 6, 32
	rng := rand.New(rand.NewPCG(23, 24))
	for range 400 {
		var c [3]point
		for i := range c {
			c[i] = point{rng.Int32N((w+4)*one) - 2*one, rng.Int32N((h+4)*one) - 2*one, true}
		}
		p := pen{points: c[:], ends: []int{3}}
		mask := make([]byte, w*h)
		p.fill(mask, w, h)
		for i, level := range mask {
			n := 0
			for k := range fine * fine {
				x, y := (int32(i%w*fine+k%fine)*2+1)*one/(2*fine), (int32(i/w*fine+k/fine)*2+1)*one/(2*fine)
				side := 0
				for j, a := range c {
					b := c[(j+1)%3]
					if (int64(b.x-a.x)*int64(y-a.y))-(int64(b.y-a.y)*int64(x-a.x)) > 0 {
						side++
					}
				}
				if side == 0 || side == 3 {
					n++
				}
			}
			// Half a step kept, and what so many points can tell
			if share := float64(n) / (fine * fine) * shades; max(share-float64(level), float64(level)-share) > coarse/2+0.75 {
				t.Fatalf("%v cover %.2f of pixel %d,%d in %d shades, filled as %d", c, share, i%w, i/w, shades, level)
			}
		}
	}
}

// hack is a face of package atlas, which a test here cannot import
func hack(t *testing.T, file string) *Font {
	data, err := os.ReadFile("../atlas/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, data)
}

// TestEveryGlyphLiesInItsCellAtEverySize: at any size a glyph of Hack's faces has ink where it
// has any in a large cell, and no point of its outline is past the cell, but for what joins the
// next cell's, which reaches it there
func TestEveryGlyphLiesInItsCellAtEverySize(t *testing.T) {
	for _, file := range []string{"hack.bin", "hack-bold.bin", "hack-italic.bin", "hack-bolditalic.bin"} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			f, p, inked := hack(t, file), pen{}, map[int]bool{}
			for _, h := range []int{96, 48, 37, 30, 26, 24, 22, 20, 19, 18, 17, 16, 15, 14, 13, 12, 11, 10, 9, 8, 7} {
				a := f.Strike(h)
				mask := make([]byte, a.Width*h)
				for i := range f.Len() {
					r := f.rune(i)
					p.points = p.points[:0]
					if ink := p.draw(mask, a, i, a.Width); h == 96 {
						inked[i] = ink
					} else if ink != inked[i] {
						t.Errorf("%dx%d: %U has ink %v", a.Width, h, r, ink)
					}
					if r >= 0x2500 && r < 0x25a0 || r >= 0xe0b0 && r < 0xe0b4 {
						continue
					}
					for _, q := range p.points {
						if q.x < 0 || q.x > int32(a.Width)*one || q.y < 0 || q.y > int32(h)*one {
							t.Errorf("%dx%d: %U has a point at %d,%d of 256ths", a.Width, h, r, q.x, q.y)
							break
						}
					}
				}
			}
			if n := len(slices.Collect(maps.Keys(inked))); n != f.Len() || !inked[f.Len()-1] {
				t.Errorf("%d of %d glyphs were tried", n, f.Len())
			}
		})
	}
}

// TestAStrokeStartsOnAWholePixel: at every size a letter's upright strokes and level ones cover
// a whole column or row, with no more than one beside it in part, which keeps the weight; in a
// cell of under six columns it is one column or row, three quarters of it at least, with less beside it
func TestAStrokeStartsOnAWholePixel(t *testing.T) {
	for _, file := range []string{"hack.bin", "hack-bold.bin"} {
		f := hack(t, file)
		for h := 7; h <= 96; h++ {
			w := f.Strike(h).Width
			middle := w / 2
			if spares(w) { // of the columns a letter has
				middle = (w - 1) / 2
			}
			across := baseline(h) - int(f.Strike(h).lay[1].scale.of(1000)/one) // a row where none of these bends
			for _, c := range []struct {
				runes string
				down  bool // down the middle of level strokes, not across upright ones
			}{{"UlI[]|", false}, {"EF=-_", true}} {
				for _, r := range c.runes {
					mask, line := levels(f, r, w, h), []byte(nil)
					if c.down {
						for y := range h {
							line = append(line, mask[y*w+middle])
						}
					} else {
						line = mask[across*w:][:w]
					}
					for x := 0; x < len(line); x++ {
						full, part, most := 0, 0, 0
						for ; x < len(line) && line[x] > 0; x++ {
							if line[x] >= shades*3/4 {
								most++
							}
							if line[x] == shades {
								full++
							} else {
								part++
							}
						}
						if w >= narrow && (part > 1 || part > 0 && full == 0) || w < narrow && (most == 0 && part > 0 || most > (full+part+1)/2) {
							t.Errorf("%s, %dx%d: a stroke of %c covers %d whole and %d in part: %v", file, w, h, r, full, part, line)
						}
					}
				}
			}
		}
	}
}

// TestNoLetterLosesAStrokeOrClosesUp: at every size two strokes over each other or side by side in
// a letter, or a digit but a zero, whose dot goes where it can, have a lighter pixel between them,
// wherever its rows or columns are enough for all it has with one between any two; and in under six
// columns one with fewer than three strokes across leaves the last clear, but in five one that has
// none at either side
func TestNoLetterLosesAStrokeOrClosesUp(t *testing.T) {
	for _, file := range []string{"hack.bin", "hack-bold.bin"} {
		f, told := hack(t, file), 0
		for h := 7; h <= 24; h++ {
			a := f.Strike(h)
			for r := '1'; r <= 'z'; r++ {
				i, _ := f.index(r)
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					continue
				}
				var p pen
				p.load(f.outlines, int(binary.LittleEndian.Uint32(f.where[4*i:])), 0, 0, true)
				across, stems, beside := p.across(), [2][]stem{}, [2][]bool{} // by the stem and the next
				for way := range stems {
					p.stroke(way, f.wide)
					stems[way] = slices.Clone(p.stems)
					for k := range max(len(p.stems)-1, 0) {
						beside[way] = append(beside[way], p.beside(p.stems[k], p.stems[k+1]))
					}
				}
				mask := make([]byte, a.Width*h)
				p.points, p.ends = p.points[:0], p.ends[:0]
				p.draw(mask, a, i, a.Width)
				for way, stems := range stems {
					axis := &a.lay[way]
					at := func(s stem) int { // the column or row its middle is in
						at := (s.from + s.to) / 2
						if !slices.ContainsFunc(p.nodes[way], func(n node) bool { return n.from == s.from }) && way == 0 && spares(a.Width) {
							at -= f.wide / int32(2*a.Width) // the glyph is moved
						}
						n := int(laid(p.nodes[way], axis.scale, at) >> 8)
						if way == 1 {
							n = int(axis.edges[1].to/one) - 1 - n
						}
						return n
					}
					n := len(stems)
					if n < 2 {
						continue
					}
					if low, high := at(stems[0]), at(stems[n-1]); max(high-low, low-high) < 2*(n-1) {
						continue // no room for one between any two
					}
					for k, s := range stems[1:] {
						if beside[way][k] {
							continue
						}
						from, to := min(at(stems[k]), at(s)), max(at(stems[k]), at(s))
						apart := false
						for line := 0; line < len(mask)/[2]int{a.Width, h}[way] && !apart; line++ {
							pixel := func(n int) byte {
								if way == 0 {
									return mask[line*a.Width+n]
								}
								return mask[n*a.Width+line]
							}
							ends := min(pixel(from), pixel(to))
							for n := from + 1; n < to; n++ {
								apart = apart || pixel(n) < ends && ends-pixel(n) >= ends/4
							}
						}
						if told++; !apart {
							t.Errorf("%s, %dx%d: %c has nothing clear between two strokes, way %d", file, a.Width, h, r, way)
						}
					}
				}
				if across < 3 && (a.Width == 4 || a.Width == 5 && len(stems[0]) > 1) {
					for y := range h {
						if mask[y*a.Width+a.Width-1] > 0 {
							t.Errorf("%s, %dx%d: %c reaches the next letter", file, a.Width, h, r)
							break
						}
					}
				}
			}
		}
		if told < 1000 {
			t.Errorf("%s: %d pairs of strokes were looked at", file, told)
		}
	}
}

// TestASmallLettersStrokesAreInColumns: in five columns three strokes across take them all and one
// alone the middle's, in four a letter the first three, a tilde two rows; and dots keep their pitch
func TestASmallLettersStrokesAreInColumns(t *testing.T) {
	f := hack(t, "hack.bin")
	for _, c := range []struct {
		r      rune
		height int
		want   string // the rows, # half of a pixel and more, + less and . next to nothing
	}{
		{'m', 9, "..... ..... ####+ #.#.# #.#.# #.#.# #.#.# ..... ....."},
		{'T', 9, "##### ..#.. ..#.. ..#.. ..#.. ..#.. ..#.. ..... ....."},
		{'n', 9, "..... ..... ###+. #..#. #..#. #..#. #..#. ..... ....."},
		{'c', 9, "..... ..... +##+. #.... #.... #.... +##+. ..... ....."},
		{'n', 8, ".... .... ##+. #.#. #.#. #.#. .... ...."},
		{'T', 8, ".... ###. .#.. .#.. .#.. .#.. .... ...."},
		{'~', 8, ".... .... .... ++.# #+#+ .... .... ...."},
		{'⣿', 7, "#.#. .... #.#. .... #.#. .... #.#."},
	} {
		a, got := f.Strike(c.height), strings.Builder{}
		for i, shade := range levels(f, c.r, a.Width, a.Height) {
			if i > 0 && i%a.Width == 0 {
				got.WriteByte(' ')
			}
			got.WriteByte(".+#"[min(shade/12, 1)+shade/32-shade/64])
		}
		if got.String() != c.want {
			t.Errorf("%dx%d: %c is drawn %s, want %s", a.Width, a.Height, c.r, got.String(), c.want)
		}
	}
}

// TestBoldIsHeavierAtEverySize: letters have a tenth more ink in bold, the smallest among them
func TestBoldIsHeavierAtEverySize(t *testing.T) {
	regular, bold := hack(t, "hack.bin"), hack(t, "hack-bold.bin")
	for h := 7; h <= 24; h++ {
		ink := func(f *Font) (sum int) {
			for r := 'a'; r <= 'z'; r++ {
				for _, shade := range levels(f, r, f.Strike(h).Width, h) {
					sum += int(shade)
				}
			}
			return sum
		}
		if a, b := ink(regular), ink(bold); 10*b < 11*a {
			t.Errorf("a line of %d has %d of ink in bold and %d without", h, b, a)
		}
	}
}
