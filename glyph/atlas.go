// Package glyph is a bitmap font of several cell sizes, its strikes; the software
// raster that draws a cell grid with one, which a host shows as it is or checks a
// cell drawer of its own against; and what a drawer in another runtime paints
// from, a strike as one texture and frames encoded for it, as README.md lays out.
package glyph

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/lixenwraith/terminal"
)

// Font is one face at several cell sizes, its strikes, read where a font file's
// bytes lie: the README lays the file out
type Font struct {
	Name string
	// The face in bold, in italic and in both, nil for none, which a program sets: a
	// styled cell of a rune one lacks, or at a size it lacks, is drawn regular
	Bold, Italic, BoldItalic *Font
	// Fallback draws a rune no strike holds, the first that has it. A program sets it on
	// the font itself, whose strikes a copy still draws with, before a window, a view or a
	// raster is made of it; a styled cell asks its own face's, then the regular's.
	Fallback []Face

	runes   []byte   // a little-endian word a glyph, ascending
	blocks  []block  // where each is among them, by 64 code points up to the last one's
	strikes []*Atlas // smallest first
}

// block is which of 64 code points in a row a font holds, a bit each from the first, and
// how many glyphs it holds before them
type block struct {
	held   uint64
	before int
}

// Face is a face read at run time, lixenwraith/font's for one. A raster keeps nothing a
// face drew and asks it at each draw; rasters on different goroutines may ask one at once.
type Face interface {
	// Cover lays a cell's runes out together, a base and its marks, and writes over whatever
	// mask held how much of each pixel they cover, 0 to 255, a byte a pixel in rows of width,
	// the top one first; a wide rune's width is its two columns. Letters stand on the line
	// under the first baseline rows, and what would pass the cell is drawn smaller. It reports
	// whether the face draws them all, mask left as it was where not, and keeps neither slice.
	Cover(mask []byte, runes []rune, width, height, baseline int) bool
}

// Atlas is one strike of a Font. A glyph's rows are whole bytes each, the leftmost
// column the first one's highest bit, so a cell is at most 32 pixels wide.
type Atlas struct {
	Width, Height int
	font          *Font
	stride        int    // bytes a row
	rows          []byte // every glyph's rows, in the order of the font's runes
}

const magic = "TGF1"

// Parse reads a font file, as tool/font-atlas writes it. The font keeps data and
// reads its glyphs from it, so the caller leaves it as it is.
func Parse(data []byte) (*Font, error) {
	le := binary.LittleEndian
	if len(data) < 12 || string(data[:4]) != magic {
		return nil, errors.New("font file: no " + magic + " header")
	}
	n, l, g := int(le.Uint16(data[4:])), int(le.Uint16(data[6:])), int64(le.Uint32(data[8:]))
	rest, named := data[12:], (l+3)&^3
	sized := func() error {
		return fmt.Errorf("font file: %d bytes are not the %d strikes of %d glyphs it counts", len(data), n, g)
	}
	// 64 bits wide, so counts a file made up cannot wrap
	if n < 1 || int64(len(rest)) < int64(named)+4*g+4*int64(n) {
		return nil, sized()
	}
	name, runes := rest[:named], rest[named:named+4*int(g)]
	rest = rest[len(name)+len(runes):]
	if !utf8.Valid(name[:l]) || string(name[l:]) != "\x00\x00\x00"[:named-l] {
		return nil, errors.New("font file: the name is not UTF-8 padded with zero bytes")
	}
	for i := 0; i < len(runes); i += 4 {
		if r := le.Uint32(runes[i:]); r > utf8.MaxRune || i > 0 && r <= le.Uint32(runes[i-4:]) {
			return nil, fmt.Errorf("font file: glyph %d is %#x, not a code point above the one before", i/4, r)
		}
	}
	f := &Font{Name: string(name[:l]), runes: runes, strikes: make([]*Atlas, 0, n)}
	if g > 0 {
		f.blocks = make([]block, le.Uint32(runes[len(runes)-4:])>>6+1)
	}
	for i := range f.Len() {
		r := le.Uint32(runes[4*i:])
		b := &f.blocks[r>>6]
		if b.held == 0 {
			b.before = i
		}
		b.held |= 1 << (r & 63)
	}
	for i := range n {
		if len(rest) < 4 {
			return nil, sized()
		}
		w, h := int(le.Uint16(rest)), int(le.Uint16(rest[2:]))
		if w < 1 || w > 32 || h < 1 || i > 0 && h <= f.strikes[i-1].Height {
			return nil, fmt.Errorf("font file: strike %d is %dx%d, not 1-32 wide and taller than the one before", i, w, h)
		}
		a := &Atlas{Width: w, Height: h, font: f, stride: (w + 7) / 8}
		size := g * int64(h*a.stride)
		if int64(len(rest)-4) < size {
			return nil, sized()
		}
		a.rows, rest = rest[4:4+int(size)], rest[4+int(size):]
		if spare := byte(0xff) >> (w & 7); w&7 != 0 {
			for at := a.stride - 1; at < len(a.rows); at += a.stride {
				if a.rows[at]&spare != 0 {
					return nil, fmt.Errorf("font file: strike %d sets a bit past its width in glyph %d", i, at/(h*a.stride))
				}
			}
		}
		f.strikes = append(f.strikes, a)
	}
	if len(rest) != 0 {
		return nil, sized()
	}
	return f, nil
}

// Strikes is the font's strikes, smallest first
func (f *Font) Strikes() []*Atlas { return f.strikes }

// Strike is the largest strike no taller than height pixels, the smallest when
// none is
func (f *Font) Strike(height int) *Atlas {
	strike := f.strikes[0]
	for _, a := range f.strikes[1:] {
		if a.Height <= height {
			strike = a
		}
	}
	return strike
}

// Len is how many glyphs the font holds, each of them in every strike
func (f *Font) Len() int { return len(f.runes) / 4 }

// Runes lists the glyphs the font holds in code point order
func (f *Font) Runes() []rune {
	runes := make([]rune, f.Len())
	for i := range runes {
		runes[i] = rune(binary.LittleEndian.Uint32(f.runes[4*i:]))
	}
	return runes
}

// index is r's place among the font's runes, where it holds r
func (f *Font) index(r rune) (int, bool) {
	at := uint32(r) >> 6
	if at >= uint32(len(f.blocks)) {
		return 0, false
	}
	b, bit := &f.blocks[at], uint64(1)<<(r&63)
	return b.before + bits.OnesCount64(b.held&(bit-1)), b.held&bit != 0
}

// Cell is the pixels a cell dp tall takes on a screen of density pixels to a dp,
// whole ones at the face's aspect and never under its smallest strike, and the
// strike that draws it: the largest no taller than the cell
func (f *Font) Cell(density, dp float64) (strike *Atlas, width, height int) {
	small, face := f.strikes[0], f.strikes[len(f.strikes)-1]
	// wide enough for the smallest strike's height too, should it be narrower than the face
	least := max(small.Width, (small.Height*face.Width+face.Height-1)/face.Height)
	width = max(least, int(math.Round(density*dp*float64(face.Width)/float64(face.Height))))
	height = width * face.Height / face.Width
	return f.Strike(height), width, height
}

// Has is whether the strikes hold a glyph for r, blank or not
func (a *Atlas) Has(r rune) bool {
	_, ok := a.font.index(r)
	return ok
}

// Aspect is the cell's width over its height: what a host drawing with this strike
// reports as its cell aspect
func (a *Atlas) Aspect() float64 { return float64(a.Width) / float64(a.Height) }

// glyph is the rows of the font's glyph i
func (a *Atlas) glyph(i int) []byte {
	n := a.Height * a.stride
	return a.rows[i*n:][:n]
}

// blank reports whether a glyph sets no pixel
func blank(glyph []byte) bool {
	for _, b := range glyph {
		if b != 0 {
			return false
		}
	}
	return true
}

// missing is the glyph drawn for a rune no face has: a rectangle, as a terminal shows for
// one its font lacks, else U+FFFD, or -1 in a font with neither
func (a *Atlas) missing() int {
	for _, r := range [...]rune{'▯', utf8.RuneError} {
		if i, ok := a.font.index(r); ok {
			return i
		}
	}
	return -1
}

// inkless reports a rune that shows nothing in any font: a space, or braille of no dot
func inkless(r rune) bool { return unicode.Is(unicode.Zs, r) || r == '\u2800' }

// faces is the strike in each face of its font, by a cell's bold and twice its
// italic: nil for a face the font has not, or not at the strike's size
func (a *Atlas) faces() (faces [4]*Atlas) {
	faces[0] = a
	for i, f := range [...]*Font{a.font.Bold, a.font.Italic, a.font.BoldItalic} {
		if f != nil {
			if s := f.Strike(a.Height); s.Width == a.Width && s.Height == a.Height {
				faces[i+1] = s
			}
		}
	}
	return faces
}

// fallbacks is the faces a cell asks for a rune no strike holds, by its bold and twice
// its italic: its own face's and then the regular's
func (f *Font) fallbacks() (faces [4][]Face) {
	faces[0] = f.Fallback
	for i, own := range [...]*Font{f.Bold, f.Italic, f.BoldItalic} {
		if faces[i+1] = f.Fallback; own != nil {
			faces[i+1] = slices.Concat(own.Fallback, f.Fallback)
		}
	}
	return faces
}

// styled is the face a cell asks for: its bold and twice its italic
func styled(attrs terminal.Attr) int {
	return int(attrs&terminal.AttrBold | attrs&terminal.AttrItalic>>1)
}

// find is where the glyph of r is, in the face attrs asks for or, where that has
// none, in the regular one
func find(faces *[4]*Atlas, r rune, attrs terminal.Attr) (style, i int, ok bool) {
	style = styled(attrs)
	if style != 0 && faces[style] != nil {
		if i, ok = faces[style].font.index(r); ok {
			return style, i, true
		}
	}
	i, ok = faces[0].font.index(r)
	return 0, i, ok
}

// pixels appends a glyph a byte a pixel, set where it sets one and 0 elsewhere
func (a *Atlas) pixels(dst, glyph []byte, set byte) []byte {
	for y := range a.Height {
		bits := a.bits(glyph, y)
		for shift := 31; shift > 31-a.Width; shift-- {
			dst = append(dst, set*byte(bits>>shift&1))
		}
	}
	return dst
}

// baseline is the rows above the line the strike's letters stand on: down to the foot of
// its H, or four fifths of the cell where it has none
func (a *Atlas) baseline() int {
	if i, ok := a.font.index('H'); ok {
		for y := a.Height; y > 0; y-- {
			if a.bits(a.glyph(i), y-1) != 0 {
				return y
			}
		}
	}
	return (8*a.Height + 5) / 10
}

// bits is row y of a glyph as a word, its leftmost column the highest bit
func (a *Atlas) bits(glyph []byte, y int) (bits uint32) {
	for i, b := range glyph[y*a.stride:][:a.stride] {
		bits |= uint32(b) << (24 - 8*i)
	}
	return bits
}

// Zoom is the range a host keeps a cell's height to as its player zooms, in dp:
// Least to Most in steps of Step
type Zoom struct{ Least, Most, Step float64 }

// Scale is a cell dp tall scaled by a zoom's factor: a step of the range, within it
// and never under f's smallest strike at the density; a range of no step keeps the
// cell
func (z Zoom) Scale(f *Font, density, dp, by float64) float64 {
	if z.Step <= 0 {
		return dp
	}
	least := max(z.Least, math.Ceil(float64(f.strikes[0].Height)/density/z.Step)*z.Step)
	return min(max(math.Round(dp*by/z.Step)*z.Step, least), z.Most)
}

// Texture is a strike as a cell drawer takes it: slots of a mask, one byte a pixel,
// the kinds of line over a cell and then every glyph with a set bit, in each face
// the strike's font has. A blank glyph has no slot and is painted as background, and
// none is taken from the font's Fallback.
type Texture struct {
	atlas   *Atlas
	faces   [4]*Atlas // the strike in each of its font's faces
	bytes   []byte
	slots   [4][]int32 // by face and glyph, -1 for a blank one
	missing int32      // the slot of a rune no strike holds, -1 in a font with no mark for one
}

// NewTexture encodes a, with the faces of its font at its size, as little-endian
// words and bytes: cell width, height and slot count, then each slot's rows one
// below the last with 255 where it is set, an underline single, double, curly and
// dotted, a strikethrough and the cursor's underline and bar first
func NewTexture(a *Atlas) *Texture {
	t := &Texture{atlas: a, faces: a.faces(), missing: -1}
	t.bytes = appendWords(t.bytes, uint32(a.Width), uint32(a.Height), 0)
	n, size := lineKinds, a.Width*a.Height
	for kind := range lineKinds {
		slot := make([]byte, size)
		for _, b := range lineBars(kind, a.Width, a.Height) {
			for i := range b.w * b.h {
				slot[(b.y+i/b.w)*a.Width+b.x+i%b.w] = 0xff
			}
		}
		t.bytes = append(t.bytes, slot...)
	}
	for style, face := range t.faces {
		if face == nil {
			continue
		}
		t.slots[style] = make([]int32, face.font.Len())
		for i := range t.slots[style] {
			glyph := face.glyph(i)
			if blank(glyph) {
				t.slots[style][i] = -1
				continue
			}
			t.slots[style][i] = int32(n)
			n++
			t.bytes = face.pixels(t.bytes, glyph, 0xff)
		}
	}
	if i := a.missing(); i >= 0 {
		t.missing = t.slots[0][i]
	}
	binary.LittleEndian.PutUint32(t.bytes[8:], uint32(n))
	return t
}

// Atlas is the strike the texture encodes
func (t *Texture) Atlas() *Atlas { return t.atlas }

// Bytes is the encoded texture, as NewTexture lays it out
func (t *Texture) Bytes() []byte { return t.bytes }

// Slot is the slot of the glyph a drawer paints for r under attrs, as CellGlyph has
// the two: ▯'s for a rune no strike holds, either half of a pair among them, its half
// the drawer's to take, and -1 for a glyph painted as background only
func (t *Texture) Slot(r rune, attrs terminal.Attr) int32 {
	if attrs&(terminal.AttrWide|terminal.AttrSpacer) == 0 {
		r = terminal.CellRune(r)
		if style, i, ok := find(&t.faces, r, attrs); ok {
			return t.slots[style][i]
		}
	}
	if inkless(r) {
		return -1
	}
	return t.missing
}

// Frame is the terminal.FrameEncoder of the texture's drawer: a terminal.CellFrame
// whose ids are slots
func (t *Texture) Frame(dst []byte, cells []terminal.Cell, cols, rows int, changed []uint64) []byte {
	return terminal.CellFrame(dst, cells, cols, rows, changed, func(r rune, attrs terminal.Attr) uint32 { return uint32(t.Slot(r, attrs)) })
}

func appendWords(dst []byte, words ...uint32) []byte {
	for _, w := range words {
		dst = binary.LittleEndian.AppendUint32(dst, w)
	}
	return dst
}
