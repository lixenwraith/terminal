package atlas

import (
	"encoding/binary"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/glyph"
	"github.com/lixenwraith/terminal/tui"
)

// A frame never asks for a rune no cell draws as itself, so the face holds none,
// and it holds all of printable ASCII, and signs that DejaVu Sans Mono has and Hack not
func TestEveryRuneIsOneColumnAndPrintableASCIIIsThere(t *testing.T) {
	for _, r := range Hack().Runes() {
		if !terminal.OneColumn(r) {
			t.Errorf("%U is in the face and no cell draws it as itself", r)
		}
	}
	for r := ' '; r <= '~'; r++ {
		if !Hack().Has(r) {
			t.Errorf("%q is not in the face", r)
		}
	}
	for _, r := range "❤♡☀☎✔➜⌘" {
		if !Hack().Has(r) {
			t.Errorf("%q is not in the face", r)
		}
	}
}

// BenchmarkTextureFrame: a 240x66 frame whose every cell changed, its runes out of order,
// encoded on Hack for a drawer of cells
func BenchmarkTextureFrame(b *testing.B) {
	tex, cells := glyph.NewTexture(Hack().Strike(24)), make([]terminal.Cell, 240*66)
	for i := range cells {
		cells[i] = terminal.Cell{Rune: rune('!' + i*7%94), Fg: color.RGB{R: uint8(i)}}
	}
	var frame []byte
	for b.Loop() {
		frame = tex.Frame(frame[:0], cells, 240, 66, nil)
	}
}

// Hack is the regular face alone, and its family that face with three more: each of its
// smallest cell and its own, its letters among the runes, and every rune one the regular holds
// and draws otherwise
func TestAStyledFaceHoldsWhatItDrawsOtherwiseThanTheRegular(t *testing.T) {
	if f := Hack(); f.Bold != nil || f.Italic != nil || f.BoldItalic != nil {
		t.Error("Hack has a face besides the regular")
	}
	least, own := Hack().Sizes()
	if least != 7 || own != 24 {
		t.Errorf("Hack is from %d pixels a line, %d its own, want 7 and 24", least, own)
	}
	family := HackFamily()
	for name, face := range map[string]*glyph.Font{"bold": family.Bold, "italic": family.Italic, "bold italic": family.BoldItalic} {
		if a, b := face.Sizes(); a != least || b != own {
			t.Errorf("%s: from %d pixels a line, %d its own", name, a, b)
		}
		alike := func(r rune, height int) bool {
			return string(drawn(glyph.NewRaster(face.Strike(height)), r)) == string(drawn(glyph.NewRaster(Hack().Strike(height)), r))
		}
		for _, r := range face.Runes() {
			if !Hack().Has(r) || alike(r, 48) && alike(r, 480) {
				t.Errorf("%s: %U is not in the regular, or drawn as it is there", name, r)
			}
		}
		for r := 'A'; r <= 'z'; r++ {
			if unicode.IsLetter(r) && !face.Has(r) {
				t.Errorf("%s: %q is not in the face", name, r)
			}
		}
	}
}

// drawn is how much of each pixel of a cell r covers, of 255: white on black, one channel of it
func drawn(raster *glyph.Raster, r rune) []byte {
	raster.Flush([]terminal.Cell{{Rune: r, Fg: color.RGB{R: 255, G: 255, B: 255}}}, 1, 1)
	pix := make([]byte, 0, len(raster.Pix())/4)
	for i := 0; i < len(raster.Pix()); i += 4 {
		pix = append(pix, raster.Pix()[i])
	}
	return pix
}

// A window shows a widget as a terminal does: the face holds every rune of
// tui's Unicode set and every braille pattern, its spinners' and a canvas's, the
// tool drawing those Hack lacks
func TestTheFaceHoldsEveryRuneOfTheUnicodeSet(t *testing.T) {
	set := reflect.ValueOf(tui.GlyphsUnicode)
	for i := range set.NumField() {
		if f := set.Field(i); f.Kind() == reflect.Int32 && !Hack().Has(rune(f.Int())) {
			t.Errorf("%s: %U is not in the face", set.Type().Field(i).Name, f.Int())
		}
	}
	for r := rune(0x2800); r <= 0x28ff; r++ {
		if !Hack().Has(r) {
			t.Errorf("the braille pattern %U is not in the face", r)
		}
	}
}

// A raster draws a cell as a terminal's Flush does: a rune it draws as U+FFFD (a combining mark,
// a wide or emoji rune alone) as the face's U+FFFD, one cell wide
func TestACellDrawsTheRuneFlushWould(t *testing.T) {
	r := glyph.NewRaster(Hack().Strike(16))
	want := drawn(r, 0xfffd)
	for _, c := range "\u0301漢😀" {
		if got := drawn(r, c); string(got) != string(want) || !slices.ContainsFunc(got, func(b byte) bool { return b > 0 }) {
			t.Errorf("%U is drawn otherwise than U+FFFD", c)
		}
	}
}

// Box drawing joins from cell to cell at every size, to the pixel: on each edge of its cell a
// glyph has what it has there in a large one, nothing or a line, light, heavy or double, on the
// same pixels as every other; the lines apart from each other, solid and as thick each way. In four
// columns the first is an upright heavy or double line's too, and an arc bends in it already
func TestABoxsLinesMeetTheirNeighborsAtEverySize(t *testing.T) {
	kinds := [2][4]rune{{' ', '─', '━', '═'}, {' ', '│', '┃', '║'}} // by whether the edge is a row
	at := map[rune][4]int{}                                         // the kind of line at a glyph's left, right, top and foot
	for _, h := range slices.Backward(heights()) {
		raster := glyph.NewRaster(Hack().Strike(h))
		w, _ := raster.Cell()
		edge := func(r rune, e int) string {
			g := drawn(raster, r)
			if e >= 2 {
				return string(g[(e-2)*(h-1)*w:][:w])
			}
			column := make([]byte, h)
			for y := range column {
				column[y] = g[y*w+e*(w-1)]
			}
			return string(column)
		}
		var lines [2][4]string
		for way, runes := range kinds {
			thick := 0
			for k, r := range runes {
				lines[way][k] = edge(r, 2*way)
				switch n := strings.Count(lines[way][k], "\xff"); {
				case strings.Trim(lines[way][k], "\x00\xff") != "":
					t.Errorf("%dx%d: %c has pixels in part at its cell's edge", w, h, r)
				case k == 1:
					thick = n
				case n != 2*thick || k == 0 && n != 0:
					t.Errorf("%dx%d: %c is %d pixels where a light line is %d", w, h, r, n, thick)
				}
				if slices.Contains(lines[way][:k], lines[way][k]) {
					t.Errorf("%dx%d: %c reaches its edge as another line does", w, h, r)
				}
			}
		}
		for r := '─'; r <= '╿'; r++ {
			if r >= '┄' && r <= '┋' || r >= '╌' && r <= '╏' || r >= '╱' && r <= '╳' { // dashes and diagonals
				continue
			}
			var found [4]int
			for e := range found {
				reaches := edge(r, e)
				if found[e] = slices.Index(lines[e/2][:], reaches); found[e] < 0 && w == 4 && e == 0 && covers(reaches, lines[0][at[r][e]]) {
					found[e] = at[r][e]
				}
				if found[e] < 0 {
					t.Errorf("%dx%d: %c is at edge %d as no line is: %x", w, h, r, e, edge(r, e))
				}
			}
			if was, ok := at[r]; ok && was != found {
				t.Errorf("%dx%d: %c has lines %v at its edges, in a larger cell %v", w, h, r, found, was)
			}
			at[r] = found
		}
	}
	if at['╄'] != [4]int{1, 2, 2, 1} || at['╞'] != [4]int{0, 3, 1, 1} || at['╭'] != [4]int{0, 1, 0, 1} {
		t.Errorf("╄ has %v, ╞ %v and ╭ %v at its left, right, top and foot", at['╄'], at['╞'], at['╭'])
	}
}

// covers is whether a has every pixel b has, three quarters of it at least
func covers(a, b string) bool {
	for i := range b {
		if a[i] < b[i]/4*3 {
			return false
		}
	}
	return true
}

// heights is lines from the smallest to four times the font's own, odd ones among them
func heights() (heights []int) {
	for h, _ := Hack().Sizes(); h <= 96; h++ {
		heights = append(heights, h)
	}
	return heights
}

// Blocks tile at every size: halves and quadrants fill the cell and share no pixel, an eighth
// more covers what one less does, and shades are flat
func TestBlocksTileTheirCellAtEverySize(t *testing.T) {
	for _, h := range heights() {
		raster := glyph.NewRaster(Hack().Strike(h))
		w, _ := raster.Cell()
		sum := func(runes string) (sums []int) {
			sums = make([]int, w*h)
			for _, r := range runes {
				for i, share := range drawn(raster, r) {
					sums[i] += int(share)
				}
			}
			return sums
		}
		for _, runes := range []string{"█", "▀▄", "▌▐", "▘▝▖▗", "▙▝", "▛▗", "▜▖", "▟▘", "▚▞"} {
			if i := slices.IndexFunc(sum(runes), func(n int) bool { return n != 255 }); i >= 0 {
				t.Errorf("%dx%d: %s cover pixel %d,%d %d times over 255", w, h, runes, i%w, i/w, sum(runes)[i])
			}
		}
		for _, runes := range []string{" ▁▂▃▄▅▆▇█", " ▏▎▍▌▋▊▉█", "▔█", "▕█"} {
			var less []int
			for _, r := range runes {
				more := sum(string(r))
				for i, n := range less {
					if n > more[i] || more[i] != 0 && more[i] != 255 {
						t.Fatalf("%dx%d: %c does not cover what the one before it in %q does, or in part", w, h, r, runes)
					}
				}
				less = more
			}
		}
		for i, r := range "░▒▓" {
			want := []int{64, 128, 191}[i/len("░")]
			if slices.ContainsFunc(sum(string(r)), func(n int) bool { return n != want }) {
				t.Errorf("%dx%d: %c is not %d of 255 in each pixel", w, h, r, want)
			}
		}
	}
}

// What a page is handed is a whole web font: woff2's signature, the length its
// header gives, and a size a face of some 1,500 glyphs comes to
func TestTheWebFontIsAWoff2(t *testing.T) {
	font := HackWeb()
	if len(font) < 12 || string(font[:4]) != "wOF2" {
		t.Fatalf("%d bytes that do not start wOF2", len(font))
	}
	if n := int(binary.BigEndian.Uint32(font[8:])); n != len(font) || n < 32<<10 || n > 256<<10 {
		t.Errorf("%d bytes, its header says %d: want them equal and between 32 and 256 KiB", len(font), n)
	}
}
