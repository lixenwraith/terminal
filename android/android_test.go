package android

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/atlas"
	"github.com/lixenwraith/terminal/glyph"
)

// pinch is the range the tests' views zoom in
var pinch = glyph.Zoom{Least: 4, Most: 40, Step: 0.5}

func testView(raster bool, density float32) *View {
	return NewView(Config{Font: atlas.Hack(), Raster: raster, Density: density, Zoom: pinch, BarRows: 2})
}

// TestATapPressesAndReleasesTheCellUnderIt: a 420 dpi phone's cell is 16x32
// pixels, and the grid they fit is stretched over the view, so a pixel maps to the
// cell drawn there in proportion, one past the edge to the edge cell; nothing is
// reported while the program takes no pointer.
func TestATapPressesAndReleasesTheCellUnderIt(t *testing.T) {
	v := testView(false, 2.625)
	v.Resize(10*16+15, 4*32+31) // 10x4 cells, stretched by most of a cell each way
	if cols, rows := v.Size(); cols != 10 || rows != 4 {
		t.Fatalf("the grid is %dx%d, want 10x4", cols, rows)
	}
	if ev, ok := v.touch(30, 30, true); ok {
		t.Fatalf("a touch with the pointer off was reported: %+v", ev)
	}
	v.SetPointerMode(true, false)
	for _, c := range []struct {
		x, y, cx, cy int
		down         bool
	}{
		{0, 0, 0, 0, true}, {17, 31, 0, 0, true}, {18, 32, 1, 0, true}, {174, 158, 9, 3, true},
		{175, 159, 9, 3, false}, {-4, 400, 0, 3, false},
	} {
		want := terminal.Event{Type: terminal.EventMouse, MouseBtn: terminal.MouseBtnLeft,
			MouseAction: terminal.MouseActionRelease, MouseX: c.cx, MouseY: c.cy, Touch: true}
		if c.down {
			want.MouseAction = terminal.MouseActionPress
		}
		if ev, ok := v.touch(c.x, c.y, c.down); !ok || ev != want {
			t.Errorf("touch at %d,%d is %+v %v, want %+v", c.x, c.y, ev, ok, want)
		}
	}
}

// TestAFingerDragsOncePerCell: a pressed finger moving reports a left drag each
// time it enters another cell and nothing within one, past the view's edge on its
// edge cell; a finger not pressed drags nothing.
func TestAFingerDragsOncePerCell(t *testing.T) {
	const w, h = 12, 24
	v := testView(false, 2)
	v.Resize(10*w, 4*h)
	v.SetPointerMode(true, false)
	drag := func(x, y int) terminal.Event {
		return terminal.Event{Type: terminal.EventMouse, MouseBtn: terminal.MouseBtnLeft,
			MouseAction: terminal.MouseActionDrag, MouseX: x, MouseY: y, Touch: true}
	}
	if ev, ok := v.drag(w*2, h); ok {
		t.Fatalf("a finger never pressed dragged: %+v", ev)
	}
	v.touch(w*3+1, h*2+1, true)
	for _, c := range []struct {
		x, y int
		want terminal.Event
		ok   bool
	}{
		{w*3 + 9, h*2 + 20, terminal.Event{}, false},
		{w*4 + 1, h*2 + 1, drag(4, 2), true},
		{w*4 + 11, h * 2, terminal.Event{}, false},
		{w * 4, h*3 + 2, drag(4, 3), true},
		{w*10 + 4, h * 3, drag(9, 3), true},
		{w*10 + 9, h * 3, terminal.Event{}, false},
	} {
		if ev, ok := v.drag(c.x, c.y); ok != c.ok || ev != c.want {
			t.Errorf("drag to %d,%d is %+v %v, want %+v %v", c.x, c.y, ev, ok, c.want, c.ok)
		}
	}
	v.touch(w*9, h*3, false)
	if ev, ok := v.drag(w, h); ok {
		t.Fatalf("a released finger dragged: %+v", ev)
	}
}

// TestAKeyIsTheKeyInFull: Android's key code, typed character and meta state make
// the key in full: a character's key is its lower case, or with Shift the base
// layout's in its place, the base layout's beneath it by its code, Back is Escape,
// the keypad's key is the one its character says, and a volume key is the system's
func TestAKeyIsTheKeyInFull(t *testing.T) {
	full := func(k terminal.Key, r, shifted, base rune, text string, m terminal.Modifier) terminal.Event {
		return terminal.Event{Type: terminal.EventKey, Key: k, Rune: r, Shifted: shifted, Base: base, Text: text, Modifiers: m}
	}
	const shift, ctrl = terminal.ModShift, terminal.ModCtrl
	for _, c := range []struct {
		name       string
		code, meta int32
		char       rune
		want       terminal.Event
	}{
		{"back", 4, 0, 0, full(terminal.KeyEscape, 0, 0, 0, "", 0)},
		{"ctrl enter", 66, metaCtrl, '\n', full(terminal.KeyEnter, 0, 0, 0, "", ctrl)},
		{"shift tab", 61, metaShift, '\t', full(terminal.KeyTab, 0, 0, 0, "", shift)},
		{"a", 29, 0, 'a', full(terminal.KeyRune, 'a', 0, 0, "a", 0)},
		{"shift a", 29, metaShift, 'A', full(terminal.KeyRune, 'a', 'A', 0, "A", shift)},
		{"ctrl c", 31, metaCtrl, 'c', full(terminal.KeyRune, 'c', 0, 0, "", ctrl)},
		{"shift 1", 8, metaShift, '!', full(terminal.KeyRune, '1', '!', 0, "!", shift)},
		{"a Cyrillic layout's с", 31, metaCtrl, 'с', full(terminal.KeyRune, 'с', 0, 'c', "", ctrl)},
		{"meta and caps lock", 29, metaMeta | metaCapsLock, 'A', full(terminal.KeyRune, 'a', 0, 0, "A", terminal.ModSuper|terminal.ModCapsLock)},
		{"keypad 1", 145, metaNumLock, '1', full(terminal.KeyKP1, 0, 0, 0, "1", terminal.ModNumLock)},
		{"keypad end", 145, 0, 0, full(terminal.KeyKPEnd, 0, 0, 0, "", 0)},
		{"right shift", 60, metaShift, 0, full(terminal.KeyRightShift, 0, 0, 0, "", shift)},
	} {
		if got, ok := keyEvent(c.code, c.char, c.meta); !ok || got != c.want {
			t.Errorf("%s: %+v %v, want %+v", c.name, got, ok, c.want)
		}
	}
	if ev, ok := keyEvent(24, 0, 0); ok { // KEYCODE_VOLUME_UP
		t.Errorf("volume up was taken as %+v", ev)
	}
}

// TestTheBarTakesATapWithThePointerOff: with the program taking no pointer a
// press on the bar's rows is reported with its release, and one anywhere else is
// not; a release with no press taken is nothing.
func TestTheBarTakesATapWithThePointerOff(t *testing.T) {
	v := testView(false, 2)
	v.Resize(10*12, 4*24)
	if _, ok := v.touch(30, 30, true); ok {
		t.Fatal("a press above the bar was taken")
	}
	if _, ok := v.touch(30, 30, false); ok {
		t.Fatal("a release with no press was taken")
	}
	if ev, ok := v.touch(30, 4*24-1, true); !ok || ev.MouseY != 3 {
		t.Fatalf("a press on the bar: %+v %v", ev, ok)
	}
	if ev, ok := v.touch(30, 10, false); !ok || ev.MouseAction != terminal.MouseActionRelease {
		t.Fatalf("its release: %+v %v", ev, ok)
	}
}

// TestTheKeyboardHidesTheRowsUnderItAndTheStrip: the rows a program keeps clear
// are those reaching into the keyboard's pixels or the strip over them, the grid
// stretched over the view; no keyboard hides none and a whole one every row.
func TestTheKeyboardHidesTheRowsUnderItAndTheStrip(t *testing.T) {
	v := testView(false, 2.625)
	v.Resize(1008, 2244)
	_, rows := v.Size()
	row := 2244 / float64(rows)
	for _, px := range []int{0, 1, 900, 1300, 2244} {
		v.SetCovered(px)
		hidden := v.Covered()
		top := 2244 - float64(px) - stripRows*row // the strip's top edge
		switch {
		case px == 0 && hidden != 0, px == 2244 && hidden != rows:
			t.Fatalf("a keyboard of %d px hides %d of %d rows", px, hidden, rows)
		case px > 0 && px < 2244 && (float64(rows-hidden)*row > top+1e-9 || float64(rows-hidden+1)*row <= top):
			t.Fatalf("a keyboard of %d px hides %d of %d rows, the strip starting at %.1f px", px, hidden, rows, top)
		}
	}
}

// TestAPinchZoomsTheCellWithinBounds: a pinch scales the cell in the range's
// steps, and the grid the same pixels hold follows, posted as a resize where the
// view's first grid was not; it stops at Most and at Least, or short of that at the
// font's smallest cell, which a screen of 160 dpi reaches at 8 dp.
func TestAPinchZoomsTheCellWithinBounds(t *testing.T) {
	v := testView(false, 2.625)
	v.Resize(1008, 2244)
	cols, rows := v.Size()
	v.Zoom(2)
	c, r := v.Size()
	if v.Cell() != 2*DefaultCell || c*2 != cols && c*2 != cols-1 || r >= rows {
		t.Fatalf("at %g dp the grid is %dx%d, was %dx%d at %d", v.Cell(), c, r, cols, rows, DefaultCell)
	}
	if n := len(v.events); n != 1 || <-v.events != (terminal.Event{Type: terminal.EventResize, Width: c, Height: r}) {
		t.Fatalf("the first grid and the zoom posted %d events, want the zoom's resize to %dx%d alone", n, c, r)
	}
	if v.Zoom(10); v.Cell() != pinch.Most {
		t.Fatalf("zoomed in past the bound to %g dp", v.Cell())
	}
	if v.Zoom(0.01); v.Cell() != pinch.Least || v.size.Width != 5 || v.size.Height != 10 || v.Aspect() != 0.5 {
		t.Fatalf("zoomed out to %g dp, a %dx%d cell, want %g and 5x10", v.Cell(), v.size.Width, v.size.Height, pinch.Least)
	}
	v = testView(false, 1)
	if v.Zoom(0.01); v.Cell() != 8 || v.size.Width != 4 || v.size.Height != 8 {
		t.Fatalf("zoomed out to %g dp, a %dx%d cell, want 8 and 4x8", v.Cell(), v.size.Width, v.size.Height)
	}
}

// TestAZoomHandsTheDrawerItsTextureWithTheZoomedGrid: frames stay encoded for the texture
// the drawer holds until the program drew the zoomed grid; AtlasChanged then hands the new
// size's over, once, and the next take is that grid's every cell as its drawer reads them,
// the raster's pixels too, so the grid is repainted once. A zoom that leaves the cell as many
// pixels hands nothing, and one back to a size drawn before has no glyph to bring.
func TestAZoomHandsTheDrawerItsTextureWithTheZoomedGrid(t *testing.T) {
	const small, large = 12, 24
	cells := make([]terminal.Cell, 4*2)
	for i := range cells {
		cells[i] = terminal.Cell{Rune: rune('a' + i), Fg: color.RGB{R: 0xff}}
	}
	for _, raster := range []bool{false, true} {
		v, d := testView(raster, 1), &phone{t: t} // 12 dp is 12 pixels
		v.Resize(4*small/2, 2*small)
		d.hold(v.Atlas())
		// taken is how many slots a take brings, whose cells are to be the grid's at a height
		taken := func(what string, height, cols, rows int) (slots int) {
			t.Helper()
			frame, got := v.Take(), []byte(nil)
			if raster {
				got = frame[8:]
			} else {
				_, slots = d.take(frame)
				got = d.pixels()
			}
			want := glyph.NewRaster(atlas.Hack().Strike(height))
			if want.Flush(cells[:cols*rows], cols, rows); d.h != height || !bytes.Equal(got, want.Pix()) || v.Take() != nil {
				t.Fatalf("raster %v: %s, a take is not the grid's every cell %d pixels high, once, but of %d", raster, what, height, d.h)
			}
			return slots
		}
		v.Flush(cells, 4, 2)
		if v.AtlasChanged() != nil || taken("opened", small, 4, 2) != 8 && !raster {
			t.Fatalf("raster %v: a view of %d px cells does not open on that size, its glyphs brought", raster, small)
		}
		for _, again := range []bool{false, true} {
			v.Zoom(2) // the pixels now hold 2x1 cells twice as large
			v.Sync()
			v.Flush(cells, 4, 2)
			if v.AtlasChanged() != nil {
				t.Fatalf("raster %v: the new size was handed over before the program drew the zoomed grid", raster)
			}
			taken("the grid a zoom left", small, 4, 2)
			v.Flush(cells, 2, 1)
			got := v.AtlasChanged()
			if got == nil || !bytes.Equal(got, v.Atlas()) || v.AtlasChanged() != nil {
				t.Fatalf("raster %v: a zoom to %d px cells did not hand over that size once", raster, large)
			}
			d.hold(got)
			if n := taken("zoomed", large, 2, 1); !raster && n != map[bool]int{false: 2, true: 0}[again] {
				t.Fatalf("a zoom to %d px cells, there before %v, brings %d slots", large, again, n)
			}
			if v.Zoom(1.01); v.AtlasChanged() != nil || v.Take() != nil {
				t.Fatalf("raster %v: a zoom that left %d px cells changed the drawer's texture", raster, large)
			}
			v.Zoom(0.5)
			v.Flush(cells, 4, 2)
			d.hold(v.AtlasChanged())
			if n := taken("zoomed back", small, 4, 2); n != 0 {
				t.Fatalf("a zoom back brings %d slots", n)
			}
		}
	}
}

// TestAViewShowsTheCursorAsItsDrawerReadsFrames: a cursor set is in the next take in
// its shape, over cells and in the raster's pixels alike, and the take after it moves
// is without it where it was
func TestAViewShowsTheCursorAsItsDrawerReadsFrames(t *testing.T) {
	cells := slices.Repeat([]terminal.Cell{{Rune: 'x', Fg: color.RGB{R: 0xff}}}, 4*2)
	for _, raster := range []bool{false, true} {
		v := testView(raster, 1)
		r := glyph.NewRaster(atlas.Hack().Strike(12))
		v.Resize(4*6, 2*12)
		v.Flush(cells, 4, 2)
		v.Take()
		for x, shape := range []terminal.CursorShape{terminal.CursorBar, terminal.CursorUnderline, terminal.CursorBlock} {
			c := terminal.Cursor{X: x, Y: 1, Visible: true, Shape: shape}
			v.SetCursor(c)
			got := v.Take()
			if raster {
				r.SetCursor(c)
				if want := r.Frame(nil, cells, 4, 2, nil); !bytes.Equal(got, want) {
					t.Errorf("the raster's picture is without %+v", c)
				}
				continue
			}
			// The cell it left, but for the first, and the one it is over
			n, last := binary.LittleEndian.Uint32(got[8:]), binary.LittleEndian.Uint32(got[len(got)-16:])
			if n != min(uint32(x)+1, 2) || last != uint32(4+x) {
				t.Errorf("under %+v a take has %d records, the last of cell %d", c, n, last)
			}
		}
	}
}

// phone is a view's drawer in another runtime: the texture it was handed, whether each slot
// was, and the cells of the frame it holds
type phone struct {
	t          *testing.T
	w, h       int
	mask       []byte
	handed     []bool
	cols, rows int
	cells      [][3]uint32    // a cell's slot, foreground and background
	under      map[int]uint32 // its underline's color, and at cursorInk that of the cursor's line
}

const cursorInk = 0xfffffffe

func word(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[4*i:]) }

// hold has p hold a texture, and no frame
func (p *phone) hold(atlas []byte) {
	*p = phone{t: p.t, w: int(word(atlas, 0)), h: int(word(atlas, 1)), mask: bytes.Clone(atlas[12:]),
		handed: slices.Repeat([]bool{true}, int(word(atlas, 2)))}
}

// take takes what a View's Take gave, and reports how many cells it changed and how many slots
// it brought
func (p *phone) take(frame []byte) (changed, slots int) {
	p.t.Helper()
	if frame == nil {
		return 0, 0
	}
	cols, rows, n := int(word(frame, 0)), int(word(frame, 1)), int(word(frame, 2))
	if cols != p.cols || rows != p.rows {
		p.cols, p.rows, p.cells, p.under = cols, rows, make([][3]uint32, cols*rows), map[int]uint32{}
	}
	at, own := 3+4*n, map[int]uint32{}
	for ; 4*at < len(frame) && word(frame, at) != 0xffffffff; at += 2 {
		own[int(word(frame, at))] = word(frame, at+1)
	}
	if 4*at < len(frame) { // the slots it made, ahead of the cells that name them
		size := p.w * p.h
		if more := int(word(frame, at+1)) - len(p.handed); more > 0 {
			p.handed, p.mask = append(p.handed, make([]bool, more)...), append(p.mask, make([]byte, more*size)...)
		}
		for runs := frame[4*at+8:]; len(runs) > 0; {
			first, n := int(word(runs, 0)), int(word(runs, 1))
			runs = runs[8+copy(p.mask[first*size:][:n*size], runs[8:]):]
			for i := range n {
				p.handed[first+i] = true
			}
			slots += n
		}
	}
	for r := range n {
		i, c := int(word(frame, 3+4*r)), [3]uint32{word(frame, 4+4*r), word(frame, 5+4*r), word(frame, 6+4*r)}
		if slot := int(int32(c[0])); slot >= 0 && (slot >= len(p.handed) || !p.handed[slot]) {
			p.t.Fatalf("cell %d is slot %d, which the drawer was not handed", i, slot)
		}
		if p.cells[i] = c; own[i] != 0 {
			p.under[i] = own[i]
		} else {
			delete(p.under, i)
		}
	}
	delete(p.under, cursorInk)
	if ink, ok := own[cursorInk]; ok {
		p.under[cursorInk] = ink
	}
	return n, slots
}

// pixels is the frame held as glyph.Raster has it, a texel the share of 255 nearest to one of
// its 64 shades
func (p *phone) pixels() []byte {
	pix := make([]byte, 4*p.cols*p.w*p.rows*p.h)
	for i, c := range p.cells {
		slot, fg, bg := int(int32(c[0])), c[1], c[2]
		over := func(slot int, color uint32) {
			for px := range p.w * p.h {
				shade := 64
				if slot >= 0 {
					shade = (int(p.mask[slot*p.w*p.h+px])*64 + 127) / 255
				}
				to := pix[4*((i/p.cols*p.h+px/p.w)*p.cols*p.w+i%p.cols*p.w+px%p.w):][:4]
				for k := range 3 {
					to[k] = byte((int(color>>(16-8*k)&0xff)*shade + int(to[k])*(64-shade) + 32) / 64)
				}
				to[3] = 0xff
			}
		}
		if over(-1, bg); slot >= 0 {
			over(slot, fg)
		}
		if fg>>24&0x08 != 0 { // underlined, by its shape
			line, ok := p.under[i]
			if !ok {
				line = fg
			}
			over(int(bg>>27&3), line)
		}
		if bg>>24&0x04 != 0 {
			over(4, fg)
		}
		if line := int(fg >> 30); line != 0 { // the cursor's
			if line == 3 {
				line += int(bg >> 29 & 3)
			}
			ink, ok := p.under[cursorInk]
			if !ok {
				ink = fg
			}
			over(4+line, ink)
		}
	}
	return pix
}

// inked is a face that draws each rune and cluster but one as pixels of its own
type inked struct{}

const uninked = '\U000f0000'

func (inked) Cover(mask []byte, runes []rune, _, _, _ int) bool {
	seed := uint64(1)
	for _, r := range runes {
		seed = (seed ^ uint64(r)) * 0x9e3779b97f4a7c15
	}
	for i := range mask {
		mask[i] = byte((seed ^ uint64(i)) * 0xd6e8feb86659fd93 >> 56)
	}
	return runes[0] != uninked
}

// player flushes frames to a view as its program does: letters, wide runes, clusters and one no
// face has, in every style, of which each step changes some, moves the rows or gives a cluster
// another name
type player struct {
	v          *View
	rng        *rand.Rand
	cols, rows int
	cells      []terminal.Cell
	plane      [][]terminal.Extra
	names      map[rune]string
	cursor     terminal.Cursor
}

func (p *player) change(i int) {
	c := terminal.Cell{Rune: 'a' + p.rng.Int32N(26), Fg: color.RGB{R: uint8(p.rng.Uint32()), G: 180}, Bg: color.RGB{B: uint8(p.rng.Uint32())},
		Attrs: terminal.Attr(p.rng.Uint32()&p.rng.Uint32()) & terminal.AttrStyle}
	if p.rng.IntN(4) == 0 { // of one color, where a cursor is in another
		c.Fg = c.Bg
	}
	switch kind := p.rng.IntN(5); {
	case kind == 0:
		c.Rune = []rune{uninked, 'ꙮ', uninked + 1 + p.rng.Int32N(60000)}[p.rng.IntN(3)]
	case kind < 4:
		if c.Rune = 0x20000 + p.rng.Int32N(100000); kind == 3 { // Han of the second plane
			c.Rune = terminal.ClusterFirst + p.rng.Int32N(12)
		}
		if i%p.cols < p.cols-1 && p.rng.IntN(4) > 0 {
			c.Attrs |= terminal.AttrWide
			p.cells[i+1] = terminal.Cell{Fg: c.Fg, Bg: c.Bg, Attrs: c.Attrs&^terminal.AttrWide | terminal.AttrSpacer}
		}
	}
	p.cells[i] = c
}

func (p *player) step() {
	if cols, rows := p.v.Size(); cols != p.cols || rows != p.rows {
		p.cols, p.rows, p.cells, p.plane = cols, rows, make([]terminal.Cell, cols*rows), make([][]terminal.Extra, rows)
		for i := range p.cells {
			p.change(i)
		}
	}
	for range p.rng.IntN(1 + len(p.cells)/3) {
		p.change(p.rng.IntN(len(p.cells)))
	}
	if by := p.rng.IntN(p.rows); p.rng.IntN(4) == 0 {
		copy(p.cells, p.cells[by*p.cols:])
	}
	if y := p.rng.IntN(p.rows); p.rng.IntN(3) == 0 && !p.v.raster { // whose encoder is handed no plane
		p.plane[y] = slices.Repeat([]terminal.Extra{{Under: color.RGB{G: uint8(y), B: 99}, Kind: terminal.UnderRGB}}, p.rng.IntN(p.cols+1))
	}
	for range p.rng.IntN(3) {
		n := terminal.ClusterFirst + p.rng.Int32N(12)
		p.names[n] = []string{"e\u0301", "漢\u0301", "👩\u200d👩\u200d👧", "❤\ufe0f", "", string(uninked) + "\u0301"}[p.rng.IntN(6)]
		p.v.SetCluster(n, p.names[n])
	}
	if p.rng.IntN(3) == 0 {
		p.cursor = terminal.Cursor{X: p.rng.IntN(p.cols), Y: p.rng.IntN(p.rows), Visible: true, Shape: terminal.CursorShape(p.rng.IntN(9)),
			Color: color.RGB{G: uint8(p.rng.Uint32())}, Colored: p.rng.IntN(2) == 0}
		p.v.SetCursor(p.cursor)
	}
	p.v.FlushExtras(p.cells, p.plane, p.cols, p.rows)
}

// picture is the frame flushed last as a raster draws it
func (p *player) picture(a *glyph.Atlas) []byte {
	r := glyph.NewRaster(a)
	for n, runes := range p.names {
		r.SetCluster(n, runes)
	}
	r.SetCursor(p.cursor)
	r.FlushExtras(p.cells, p.plane, p.cols, p.rows)
	return r.Pix()
}

// inkedView is a view over Hack with a face for what it lacks, and one that turns the bold's
func inkedView(t *testing.T, raster bool) (*View, *phone, *player) {
	font := atlas.HackFamily()
	font.Fallback, font.Bold.Fallback = []glyph.Face{inked{}}, []glyph.Face{turned{}}
	t.Cleanup(func() { font.Fallback, font.Bold.Fallback = nil, nil })
	v := NewView(Config{Font: font, Raster: raster, Density: 1, Zoom: pinch})
	v.Resize(150, 100)
	d := &phone{t: t}
	d.hold(v.Atlas())
	return v, d, &player{v: v, rng: rand.New(rand.NewPCG(17, 18)), names: map[rune]string{}}
}

type turned struct{}

func (turned) Cover(mask []byte, runes []rune, width, height, baseline int) bool {
	drawn := inked{}.Cover(mask, runes, width, height, baseline)
	slices.Reverse(mask)
	return drawn
}

// TestATakeBringsTheSlotsItsCellsName: whatever a program flushes, names and points at and
// however its player zooms and sizes the view between any two of the drawer's calls, in every
// order of those, each frame taken names slots the drawer was handed by then alone and is the
// raster's pixels, as a view of those hands them: wide runes, clusters in a column and in a
// pair, in each style. One that made no slot ends with its records and the underlines' colors.
func TestATakeBringsTheSlotsItsCellsName(t *testing.T) {
	for _, raster := range []bool{false, true} {
		v, d, p := inkedView(t, raster)
		taken, bare, crossed := 0, 0, 0
		for step := range 1500 {
			switch p.rng.IntN(12) {
			case 0:
				v.Zoom([]float64{0.5, 0.7, 1.4, 2}[p.rng.IntN(4)])
			case 1:
				v.Resize(60+p.rng.IntN(160), 30+p.rng.IntN(100))
			case 2:
				d.hold(v.Atlas()) // as a drawer made anew does, for which the program draws whole
				v.Sync()
				p.step()
			case 3, 4:
				if atlas := v.AtlasChanged(); atlas != nil {
					d.hold(atlas)
					crossed++
				}
			case 5, 6, 7:
				p.step()
			default:
				frame := v.Take()
				if frame == nil {
					continue
				}
				taken++
				got, slots := []byte(nil), 0
				if raster {
					got = frame[8:]
				} else {
					_, slots = d.take(frame)
					got = d.pixels()
				}
				if slots == 0 {
					bare++
				}
				if !bytes.Equal(got, p.picture(atlas.HackFamily().Strike(d.h))) {
					t.Fatalf("raster %v, step %d: a frame of %dx%d cells %d pixels high, %d slots brought, is not the raster's",
						raster, step, p.cols, p.rows, d.h, slots)
				}
			}
		}
		if taken < 200 || bare < 20 || crossed < 20 {
			t.Errorf("%d frames taken, %d with no slot, over %d sizes: too few to have tried it", taken, bare, crossed)
		}
	}
}

// TestThreadsOfItsOwnLeaveADrawerTheLastFrame: with a program, its player and the drawer on a
// goroutine each, every frame taken names slots the drawer was handed by then alone, and once
// the others are done it holds the last frame as the raster draws it
func TestThreadsOfItsOwnLeaveADrawerTheLastFrame(t *testing.T) {
	for round := range 8 {
		v, d, p := inkedView(t, false)
		p.rng = rand.New(rand.NewPCG(uint64(round), 19))
		var others sync.WaitGroup
		others.Go(func() {
			for range 60 {
				p.step()
			}
		})
		others.Go(func() {
			rng := rand.New(rand.NewPCG(uint64(round), 20))
			for range 60 {
				v.Zoom([]float64{0.5, 2}[rng.IntN(2)])
				v.Resize(60+rng.IntN(160), 30+rng.IntN(100))
			}
		})
		done := make(chan struct{})
		go func() { others.Wait(); close(done) }()
		draw := func() (drew bool) {
			atlas := v.AtlasChanged()
			if atlas != nil {
				d.hold(atlas)
			}
			n, _ := d.take(v.Take())
			return n > 0 || atlas != nil
		}
		for running := true; running; draw() {
			select {
			case <-done:
				running = false
			default:
			}
		}
		p.step() // the grid the player left
		for draw() {
		}
		if !bytes.Equal(d.pixels(), p.picture(atlas.HackFamily().Strike(d.h))) {
			t.Fatalf("round %d: the drawer's %dx%d cells %d pixels high are not the last frame", round, d.cols, d.rows, d.h)
		}
	}
}

// TestPastItsMostAViewsDrawerShowsEachCellsOwnGlyph: frames that bring more glyphs than the 8 MiB
// a texture keeps, their cells changed, moved and named anew, are the raster's pixels through
// the drawer; of one that asks for more by itself what comes past that many is ▯
func TestPastItsMostAViewsDrawerShowsEachCellsOwnGlyph(t *testing.T) {
	v, d, p := inkedView(t, false)
	v.Resize(100*12, 40*24)
	v.Zoom(2) // 24 dp at a density of 1
	face := atlas.HackFamily().Strike(24)
	p.step()
	brought := 0
	for step := range 75 {
		if atlas := v.AtlasChanged(); atlas != nil {
			d.hold(atlas)
		}
		_, slots := d.take(v.Take())
		if brought += slots; step%3 == 0 && (d.h != face.Height || !bytes.Equal(d.pixels(), p.picture(face))) {
			t.Fatalf("step %d: a frame of cells %d pixels high that brought %d slots is not the raster's", step, d.h, slots)
		}
		for range 2 * len(p.cells) {
			p.change(p.rng.IntN(len(p.cells)))
		}
		p.step()
	}
	most := 8 << 20 / (face.Width * face.Height)
	if brought < 2*most {
		t.Errorf("%d slots brought are too few to have tried a texture of %d", brought, most)
	}

	v, d, p = inkedView(t, false)
	v.Resize(240*12, 130*24)
	v.Zoom(2)
	p.cols, p.rows, p.cells = 240, 130, make([]terminal.Cell, 240*130)
	for i := range p.cells {
		p.cells[i] = terminal.Cell{Rune: 0x100000 + rune(i), Fg: color.RGB{R: uint8(i), G: 180}}
	}
	v.Flush(p.cells, p.cols, p.rows)
	d.hold(v.AtlasChanged())
	d.take(v.Take())
	for i := most; i < len(p.cells); i++ {
		p.cells[i].Rune = uninked
	}
	if !bytes.Equal(d.pixels(), p.picture(face)) {
		t.Errorf("of a frame of %d glyphs the first %d are not its own and the rest ▯", len(p.cells), most)
	}
}
