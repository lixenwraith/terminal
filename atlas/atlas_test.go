package atlas

import (
	"encoding/binary"
	"reflect"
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
		if !Hack().Strikes()[0].Has(r) {
			t.Errorf("%q is not in the face", r)
		}
	}
	for _, r := range "❤♡☀☎✔➜⌘" {
		if !Hack().Strikes()[0].Has(r) {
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

// Hack is the regular face alone, and its family that face with three more: each
// at its sizes, its letters among the runes, and every rune one the regular holds
// and draws otherwise at some size
func TestAStyledFaceHoldsWhatItDrawsOtherwiseThanTheRegular(t *testing.T) {
	if f := Hack(); f.Bold != nil || f.Italic != nil || f.BoldItalic != nil {
		t.Error("Hack has a face besides the regular")
	}
	family := HackFamily()
	draw := func(font *glyph.Font, height int, r rune) string {
		return string(glyph.NewRaster(font.Strike(height)).Frame(nil, []terminal.Cell{{Rune: r, Attrs: terminal.AttrFgDefault}}, 1, 1, nil))
	}
	for name, face := range map[string]*glyph.Font{"bold": family.Bold, "italic": family.Italic, "bold italic": family.BoldItalic} {
		holds := map[rune]bool{}
		for _, r := range face.Runes() {
			holds[r] = true
			otherwise := false
			for _, a := range Hack().Strikes() {
				if s := face.Strike(a.Height); s.Width != a.Width || s.Height != a.Height {
					t.Fatalf("%s: no strike of %dx%d", name, a.Width, a.Height)
				}
				otherwise = otherwise || draw(face, a.Height, r) != draw(Hack(), a.Height, r)
			}
			if !Hack().Strikes()[0].Has(r) || !otherwise {
				t.Errorf("%s: %U is not in the regular, or drawn as it is there", name, r)
			}
		}
		for r := 'A'; r <= 'z'; r++ {
			if unicode.IsLetter(r) && !holds[r] {
				t.Errorf("%s: %q is not in the face", name, r)
			}
		}
	}
}

// A window shows a widget as a terminal does: the face holds every rune of
// tui's Unicode set and every braille pattern, its spinners' and a canvas's, the
// tool drawing those Hack lacks
func TestTheFaceHoldsEveryRuneOfTheUnicodeSet(t *testing.T) {
	set := reflect.ValueOf(tui.GlyphsUnicode)
	for i := range set.NumField() {
		if f := set.Field(i); f.Kind() == reflect.Int32 && !Hack().Strikes()[0].Has(rune(f.Int())) {
			t.Errorf("%s: %U is not in the face", set.Type().Field(i).Name, f.Int())
		}
	}
	for r := rune(0x2800); r <= 0x28ff; r++ {
		if !Hack().Strikes()[0].Has(r) {
			t.Errorf("the braille pattern %U is not in the face", r)
		}
	}
}

// A raster and a texture draw a cell as a terminal's Flush does: a rune it
// draws as U+FFFD (a combining mark, a wide or emoji rune alone) as the face's
// U+FFFD, one cell wide
func TestACellDrawsTheRuneFlushWould(t *testing.T) {
	for _, a := range Hack().Strikes() {
		tex := glyph.NewTexture(a)
		fffd := tex.Slot(0xfffd, 0)
		frame := func(r rune) []byte {
			return glyph.NewRaster(a).Frame(nil, []terminal.Cell{{Rune: r}}, 1, 1, nil)
		}
		for _, r := range "\u0301漢😀" {
			if tex.Slot(r, 0) != fffd || fffd < 0 || string(frame(r)) != string(frame(0xfffd)) {
				t.Errorf("%dx%d: %U is drawn otherwise than U+FFFD, slot %d of %d", a.Width, a.Height, r, tex.Slot(r, 0), fffd)
			}
		}
	}
}

// Lines join from cell to cell at every size: a line sets pixels on the edges of
// the cell its shape reaches and on no other, the ones its crossing sets there,
// and the full block sets all
func TestLinesReachTheirCellEdgesAndTheFullBlockIsSolid(t *testing.T) {
	lines := []struct {
		r, cross rune
		edges    string // those of left, right, top, bottom the line reaches
	}{{'─', '┼', "lr"}, {'│', '┼', "tb"}, {'═', '╬', "lr"}, {'║', '╬', "tb"}}
	for _, a := range Hack().Strikes() {
		tex, w, h := glyph.NewTexture(a), a.Width, a.Height
		// bits is the pixels of r's glyph in a box of the cell, row by row
		bits := func(r rune, x0, y0, x1, y1 int) (bits uint64) {
			slot := int(tex.Slot(r, 0))
			if slot < 0 {
				t.Fatalf("%dx%d: %c is blank", w, h, r)
			}
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					bits = bits<<1 | uint64(tex.Bytes()[12+(slot*h+y)*w+x]&1)
				}
			}
			return bits
		}
		edge := func(r, e rune) uint64 {
			x0, y0, x1, y1 := 0, 0, w, h
			switch e {
			case 'l':
				x1 = 1
			case 'r':
				x0 = w - 1
			case 't':
				y1 = 1
			case 'b':
				y0 = h - 1
			}
			return bits(r, x0, y0, x1, y1)
		}
		for _, l := range lines {
			for _, e := range "lrtb" {
				got, cross := edge(l.r, e), edge(l.cross, e)
				if want := strings.ContainsRune(l.edges, e); cross == 0 || (got != 0) != want || want && got != cross {
					t.Errorf("%dx%d: on edge %c, %c sets %b and %c sets %b", w, h, e, l.r, got, l.cross, cross)
				}
			}
		}
		for y := range h {
			if row := bits('█', 0, y, w, y+1); row != 1<<w-1 {
				t.Errorf("%dx%d: row %d of the full block is %b", w, h, y, row)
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
