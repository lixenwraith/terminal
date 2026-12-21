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
		return CellFrame(dst, cells, cols, rows, changed, func(rune) uint32 { return 7 })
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
	const fg, swapped = 0xffff0000, 0xff0000ff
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
// rune Flush would draw for it, and its colors resolved: reverse swaps them, dim
// then halves the foreground, a palette index is xterm's color and the terminal's
// own are light gray on black; a frame of changes carries the marked cells alone
func TestARuneFrameCarriesEachCellAsADrawerPaintsIt(t *testing.T) {
	red, blue := color.RGB{R: 0xff}, color.RGB{B: 0xff}
	cells := []Cell{
		{Rune: 'x', Fg: red, Bg: blue},
		{Rune: '一', Fg: red, Bg: color.RGB{G: 0x64}, Attrs: AttrReverse | AttrDim},
		{Fg: color.RGB{R: 0xc8, G: 0x64, B: 0x0a}, Bg: blue, Attrs: AttrDim | AttrBold},
		{Rune: '─', Fg: color.RGB{R: 196}, Bg: blue, Attrs: AttrFg256 | AttrBgDefault},
		{Rune: 'y', Fg: red, Bg: color.RGB{R: 21}, Attrs: AttrFgDefault | AttrBg256},
	}
	want := []uint32{5, 1, 5,
		0, 'x', 0xffff0000, 0xff0000ff,
		1, 0xfffd, 0xff003200, 0xffff0000,
		2, ' ', 0xff643205, 0xff0000ff,
		3, '─', 0xffff0000, 0xff000000,
		4, 'y', 0xffc0c0c0, 0xff0000ff,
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

// pageTables is the block of web/frame.js written from this package: the code
// points a cell draws as a space and as U+FFFD, a range its first and last, the
// palette, and the attributes and colors CellColors reads
func pageTables() string {
	var b strings.Builder
	b.WriteString("/* BEGIN GENERATED: go test -run TestThePagesEncoderIsWrittenFromGo -update; do not edit */\n")
	ranges := func(name string, as rune) {
		fmt.Fprintf(&b, "    const %s = [", name)
		for r, n := rune(0), 0; r <= unicode.MaxRune; r++ {
			if r == as || CellRune(r) != as {
				continue
			}
			first := r
			for r < unicode.MaxRune && r+1 != as && CellRune(r+1) == as {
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
	ranges("SPACE", ' ')
	ranges("REPLACED", unicode.ReplacementChar)
	rgb := func(c color.RGB) uint32 { return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B) }
	b.WriteString("    const XTERM =")
	for i := range 256 {
		if i%16 == 0 {
			b.WriteString(map[bool]string{true: "\n        '", false: "' +\n        '"}[i == 0])
		}
		fmt.Fprintf(&b, "%06x", rgb(color.Xterm256(uint8(i))))
	}
	fmt.Fprintf(&b, "';\n    const ATTR_DIM = %#x, ATTR_REVERSE = %#x, ATTR_FG256 = %#x, ATTR_BG256 = %#x,\n"+
		"        ATTR_FG_DEFAULT = %#x, ATTR_BG_DEFAULT = %#x, DEFAULT_FG = %#x, DEFAULT_BG = %#x;\n",
		AttrDim, AttrReverse, AttrFg256, AttrBg256, AttrFgDefault, AttrBgDefault, rgb(defaultFg), rgb(defaultBg))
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
