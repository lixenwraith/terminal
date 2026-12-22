package terminal

import (
	"encoding/binary"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/lixenwraith/color"
)

// TestTheDrawerTakesTheNewestFrameAsChangesFromTheOneItHolds: a frame not taken is
// replaced by the next, the take carries every cell that differs from what the
// drawer holds and nothing when none does, a resize or a Sync makes it whole, a new
// encoder hands over whole the frame it holds, and Blocked counts from the oldest
// frame waiting.
func TestTheDrawerTakesTheNewestFrameAsChangesFromTheOneItHolds(t *testing.T) {
	f := NewFrames(nil)
	if f.Take() != nil || f.Blocked() != 0 {
		t.Fatal("frames nothing was flushed to hold one")
	}
	cells := make([]Cell, 4*2)
	for i := range cells {
		cells[i] = Cell{Rune: 'x', Fg: color.RGB{R: 200}}
	}
	f.Flush(cells, 4, 2)
	if n := records(t, f.Take()); n != 8 {
		t.Fatalf("the first frame carried %d cells, want all 8", n)
	}

	cells[1].Rune = '"'
	f.Flush(cells, 4, 2)
	time.Sleep(5 * time.Millisecond)
	cells[1].Rune, cells[6].Rune = 'x', ' ' // the drawer never saw the quote
	f.Flush(cells, 4, 2)
	if f.Blocked() < 5*time.Millisecond {
		t.Fatalf("blocked %v counts from the newest frame, not the oldest waiting", f.Blocked())
	}
	if n := records(t, f.Take()); n != 1 {
		t.Fatalf("the take carried %d cells, want the one that differs from the drawer's", n)
	}
	if f.Take() != nil || f.Blocked() != 0 {
		t.Fatal("a frame was taken twice")
	}

	f.Flush(cells, 4, 2)
	cells[0].Rune = 'y'      // the caller's own again, no part of the frame flushed
	f.Flush(cells[:7], 4, 2) // short of its size: dropped
	if fr := f.Take(); fr != nil {
		t.Fatalf("a frame the drawer already holds was handed over again: %d cells", records(t, fr))
	}
	f.Flush(cells, 4, 2)
	f.Sync()
	if n := records(t, f.Take()); n != 8 {
		t.Fatalf("after Sync the take carried %d cells, want all 8", n)
	}
	f.SetEncoder(func(dst []byte, cells []Cell, cols, rows int, changed []uint64) []byte {
		return CellFrame(dst, cells, cols, rows, changed, func(rune, Attr) uint32 { return 7 })
	})
	if fr := f.Take(); records(t, fr) != 8 || binary.LittleEndian.Uint32(fr[16:]) != 7 {
		t.Fatal("after a new encoder the take is not the drawer's frame whole, as that encoder writes it")
	}
	f.Flush(cells, 2, 4)
	if n := records(t, f.Take()); n != 8 {
		t.Fatalf("after a resize the take carried %d cells, want all 8", n)
	}
}

// TestTheCursorIsItsCellInReverseVideo: a visible cursor's cell is taken with its
// colors swapped, as the program's frame and every frame after it; a move alone
// makes a take of the cell it leaves and the one it lands on, and a cursor hidden
// or outside the frame draws none
func TestTheCursorIsItsCellInReverseVideo(t *testing.T) {
	red, blue := color.RGB{R: 0xff}, color.RGB{B: 0xff}
	f := NewFrames(nil)
	f.Flush(slices.Repeat([]Cell{{Rune: 'x', Fg: red, Bg: blue}}, 3*2), 3, 2)
	f.Take()
	// cells is a take's records as index and foreground
	cells := func(frame []byte) (got [][2]uint32) {
		for i := range records(t, frame) {
			got = append(got, [2]uint32{binary.LittleEndian.Uint32(frame[12+16*i:]), binary.LittleEndian.Uint32(frame[20+16*i:])})
		}
		return got
	}
	const fg, swapped = 0xff0000, 0x0000ff
	for _, c := range []struct {
		name   string
		cursor Cursor
		want   [][2]uint32
	}{
		{"shown", Cursor{X: 1, Y: 1, Visible: true}, [][2]uint32{{4, swapped}}},
		{"moved", Cursor{X: 2, Y: 0, Visible: true}, [][2]uint32{{2, swapped}, {4, fg}}},
		{"hidden", Cursor{X: 2, Y: 0}, [][2]uint32{{2, fg}}},
		{"outside the frame", Cursor{X: 3, Y: 0, Visible: true}, nil},
	} {
		f.SetCursor(c.cursor)
		if got := f.Take(); c.want == nil && got != nil || c.want != nil && !slices.Equal(cells(got), c.want) {
			t.Fatalf("%s: took %v, want %v", c.name, cells(got), c.want)
		}
	}
	f.SetCursor(Cursor{X: 0, Y: 0, Visible: true})
	f.Flush(slices.Repeat([]Cell{{Rune: 'y', Fg: red, Bg: blue}}, 3*2), 3, 2)
	if got := cells(f.Take()); len(got) != 6 || got[0] != [2]uint32{0, swapped} || got[1] != [2]uint32{1, fg} {
		t.Fatalf("a new frame under the cursor took %v, want every cell, the first swapped", got)
	}
}

func records(t *testing.T, frame []byte) int {
	t.Helper()
	if len(frame) < 12 {
		t.Fatalf("frame of %d bytes has no header", len(frame))
	}
	n := int(binary.LittleEndian.Uint32(frame[8:]))
	if len(frame) != 12+16*n {
		t.Fatalf("frame of %d bytes holds %d records", len(frame), n)
	}
	return n
}

// TestARuneFrameCarriesEachCellAsADrawerPaintsIt: a record is the cell's index, the
// rune Flush would draw for it, and its colors resolved, under the attributes left
// to draw: reverse swaps them, dim then halves the foreground, a palette index is
// xterm's color and the terminal's own are light gray on black; a frame of changes
// carries the marked cells alone
func TestARuneFrameCarriesEachCellAsADrawerPaintsIt(t *testing.T) {
	red, blue := color.RGB{R: 0xff}, color.RGB{B: 0xff}
	cells := []Cell{
		{Rune: 'x', Fg: red, Bg: blue},
		{Rune: '一', Fg: red, Bg: color.RGB{G: 0x64}, Attrs: AttrReverse | AttrDim},
		{Fg: color.RGB{R: 0xc8, G: 0x64, B: 0x0a}, Bg: blue, Attrs: AttrDim | AttrBold | AttrStrikethrough},
		{Rune: '─', Fg: color.RGB{R: 196}, Bg: blue, Attrs: AttrFg256 | AttrBgDefault | AttrItalic | AttrBlink},
		{Rune: 'y', Fg: red, Bg: color.RGB{R: 21}, Attrs: AttrFgDefault | AttrBg256 | AttrUnderlineCurly},
	}
	want := []uint32{5, 1, 5,
		0, 'x', 0x00ff0000, 0x000000ff,
		1, 0xfffd, 0x00003200, 0x00ff0000,
		2, ' ', 0x01643205, 0x040000ff,
		3, '─', 0x14ff0000, 0x00000000,
		4, 'y', 0x08c0c0c0, 0x100000ff,
	}
	words := func(frame []byte) []uint32 {
		w := make([]uint32, len(frame)/4)
		for i := range w {
			w[i] = binary.LittleEndian.Uint32(frame[4*i:])
		}
		return w
	}
	if got := words(RuneFrame(nil, cells, 5, 1, nil)); !slices.Equal(got, want) {
		t.Fatalf("a whole frame is %#x, want %#x", got, want)
	}
	wide := slices.Concat(cells[:2], make([]Cell, 63), cells[4:]) // y is cell 65, in the second word of marks
	want = slices.Concat([]uint32{66, 1, 2}, want[7:11], []uint32{65}, want[20:])
	if got := words(RuneFrame(nil, wide, 66, 1, []uint64{1 << 1, 1 << 1})); !slices.Equal(got, want) {
		t.Fatalf("a frame of cells 1 and 65 is %#x, want %#x", got, want)
	}
}

// TestAPairIsItsRuneInBothHalves: a wide rune and its spacer are the rune twice, its
// halves told apart, each in its own cell's colors; a change to one carries both,
// and half a pair is a cell of one column: U+FFFD, or a space
func TestAPairIsItsRuneInBothHalves(t *testing.T) {
	const wide, spacer = uint32(AttrWide) << 16, uint32(AttrSpacer) << 16
	pair := []Cell{{Rune: '一', Attrs: AttrWide}, {Attrs: AttrSpacer}}
	x := Cell{Rune: 'x'}
	cells := slices.Concat([]Cell{x}, pair, []Cell{x, pair[0]}, pair[1:], []Cell{x, pair[1], pair[0], x}) // 5 by 2, a pair cut by the row's end
	for _, c := range []struct {
		name    string
		changed []uint64
		want    [][3]uint32 // each record's index, rune and halves
	}{
		{"every cell", nil, [][3]uint32{{0, 'x', 0}, {1, '一', wide}, {2, '一', spacer}, {3, 'x', 0}, {4, 0xfffd, 0},
			{5, ' ', 0}, {6, 'x', 0}, {7, ' ', 0}, {8, 0xfffd, 0}, {9, 'x', 0}}},
		{"the wide rune", []uint64{1 << 1}, [][3]uint32{{1, '一', wide}, {2, '一', spacer}}},
		{"its spacer", []uint64{1 << 2}, [][3]uint32{{1, '一', wide}, {2, '一', spacer}}},
		{"both", []uint64{3 << 1}, [][3]uint32{{1, '一', wide}, {2, '一', spacer}}},
		{"the cells about them", []uint64{1<<0 | 1<<3}, [][3]uint32{{0, 'x', 0}, {3, 'x', 0}}},
		{"a spacer turned into x", []uint64{1 << 9}, [][3]uint32{{8, 0xfffd, 0}, {9, 'x', 0}}},
		{"a wide rune turned into x", []uint64{1 << 6}, [][3]uint32{{6, 'x', 0}, {7, ' ', 0}}},
		{"a row's last cell, its next a spacer", []uint64{1 << 4}, [][3]uint32{{4, 0xfffd, 0}}},
	} {
		frame := RuneFrame(nil, cells, 5, 2, c.changed)
		var got [][3]uint32
		for i := range records(t, frame) {
			word := func(k int) uint32 { return binary.LittleEndian.Uint32(frame[12+16*i+4*k:]) }
			got = append(got, [3]uint32{word(0), word(1), word(3) >> 24 << 24})
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s changed: %#x, want %#x", c.name, got, c.want)
		}
	}
}

// pageTables is the block of web/frame.js written from this package: the code
// points a cell draws as a space and as U+FFFD, those of two columns apart, a range
// its first and last, the palette, and the attributes and colors CellColors and
// CellGlyph read
func pageTables() string {
	var b strings.Builder
	b.WriteString("/* BEGIN GENERATED: go test -run TestThePagesEncoderIsWrittenFromGo -update; do not edit */\n")
	ranges := func(name string, as rune, width int) {
		in := func(r rune) bool { return r != as && CellRune(r) == as && RuneWidth(r) == width }
		fmt.Fprintf(&b, "    const %s = [", name)
		for r, n := rune(0), 0; r <= unicode.MaxRune; r++ {
			if !in(r) {
				continue
			}
			first := r
			for r < unicode.MaxRune && in(r+1) {
				r++
			}
			if n%6 == 0 {
				b.WriteString("\n       ")
			}
			fmt.Fprintf(&b, " 0x%x, 0x%x,", first, r)
			n++
		}
		b.WriteString("\n    ];\n")
	}
	ranges("SPACE", ' ', 0)
	ranges("REPLACED", unicode.ReplacementChar, 0)
	ranges("WIDE", unicode.ReplacementChar, 2)
	b.WriteString("    const XTERM =")
	for i := range 256 {
		if i%16 == 0 {
			b.WriteString(map[bool]string{true: "\n        '", false: "' +\n        '"}[i == 0])
		}
		fmt.Fprintf(&b, "%06x", rgb(color.Xterm256(uint8(i))))
	}
	fmt.Fprintf(&b, "';\n    const ATTR_DIM = %#x, ATTR_REVERSE = %#x, ATTR_FG256 = %#x, ATTR_BG256 = %#x,\n"+
		"        ATTR_FG_DEFAULT = %#x, ATTR_BG_DEFAULT = %#x, DEFAULT_FG = %#x, DEFAULT_BG = %#x,\n"+
		"        ATTR_DRAWN = %#x, ATTR_WIDE = %#x, ATTR_SPACER = %#x;\n",
		AttrDim, AttrReverse, AttrFg256, AttrBg256, AttrFgDefault, AttrBgDefault, rgb(defaultFg), rgb(defaultBg),
		drawnAttrs, AttrWide, AttrSpacer)
	b.WriteString("    /* END GENERATED */")
	return b.String()
}

// web/frame.js, which encodes where no Go runs, holds this package's tables as
// they are: -update writes them
func TestThePagesEncoderIsWrittenFromGo(t *testing.T) {
	src, err := os.ReadFile("web/frame.js")
	if err != nil {
		t.Fatal(err)
	}
	want := regexp.MustCompile(`(?s)/\* BEGIN GENERATED.*?/\* END GENERATED \*/`).ReplaceAllLiteralString(string(src), pageTables())
	switch {
	case *update:
		if err := os.WriteFile("web/frame.js", []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	case string(src) != want:
		t.Fatal("web/frame.js is not what the package makes it: run go test -run TestThePagesEncoderIsWrittenFromGo -update")
	}
}
