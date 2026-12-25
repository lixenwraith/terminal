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
	"strings"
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
	// the font itself, whose strikes a copy still draws with, before a window, a view, a raster
	// or a texture is made of it; a styled cell asks its own face's, then the regular's.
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

// Face is a face read at run time, lixenwraith/font's for one. A raster and a texture ask it
// for a glyph once and keep what it drew; two on different goroutines may ask one at once.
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

// fallbacks is the faces a cell asks for a rune no strike holds, by its bold and twice its
// italic: its own face's and then the regular's, as which a style with none of its own goes
func (f *Font) fallbacks() (faces [4][]Face, as [4]int) {
	faces[0] = f.Fallback
	for i, own := range [...]*Font{f.Bold, f.Italic, f.BoldItalic} {
		if own != nil && len(own.Fallback) > 0 {
			faces[i+1], as[i+1] = slices.Concat(own.Fallback, f.Fallback), i+1
		}
	}
	return faces, as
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

// keptMost is the bytes of its faces' glyphs a texture keeps, and a raster at its strike's size
// and again at its cell's: at any strike a slot for each cell of a 3840x2160 screen
const keptMost = 8 << 20

// glyphs is what draws a strike's cells: its own glyphs in each face of its font, and what the
// faces of a Fallback drew, each glyph asked for once and kept, a slot a column. At their most
// those no cell of the frame being drawn holds are given up.
type glyphs struct {
	atlas    *Atlas
	faces    [4]*Atlas        // the strike in each of its font's faces
	missing  int              // the glyph of a rune no face has, -1 for none
	clusters map[rune]cluster // by the number a cell holds
	fallback [4][]Face        // the faces asked for a rune no strike holds, by a cell's bold and twice its italic
	as       [4]int           // the style as which each asks them
	baseline int              // the strike's, as a face is told it
	texels   bool             // the slots are a texture's, in shares of 255, and not in shades

	kept   []byte   // the slots, the strike's size each, a byte a pixel
	free   []int32  // those given up, the lowest last
	fresh  []uint64 // those written since what draws from them last looked, a bit each
	held   index    // where each glyph asked for is
	live   *index   // what of that stays, while the rest is given up
	most   int      // the most that held holds, 0 with no face to ask
	shares []byte   // what a face is asked to draw
	runes  []rune   // and of what, here so that no call allocates

	frame []terminal.Cell // the frame being drawn, width cells a row
	width int
	swept bool // what it does not hold was given up
}

// cluster is the runes a face is asked for in two columns and in one, which has no
// U+FE0F: it asks for an emoji, two columns wide
type cluster struct{ two, one string }

// want is a glyph as faces are asked for it, and what of it a cell shows
type want struct {
	r     rune
	whole string // a cluster's runes, r the first of them, or "" for r alone
	style int    // whose faces are asked
	part  int    // 0 for a glyph of one column, 1 for the left half of a pair's and 2 for the right
}

// both is the parts of w a face draws at once
func (w want) both() []int {
	if w.part == 0 {
		return column
	}
	return pair
}

var column, pair = []int{0}, []int{1, 2}

// index is where each part of a glyph asked for is: 1 past its slot, -1 for one no face has
// and 0 for one not asked for. A key is a want's style and part.
type index struct {
	runes map[uint32]int32 // by the rune, the key above it
	texts map[text]int32
}

type text struct {
	runes string
	key   uint32
}

func (x *index) at(w want) int32 {
	key := uint32(w.style | w.part<<2)
	if w.whole != "" {
		return x.texts[text{w.whole, key}]
	}
	return x.runes[uint32(w.r)|key<<21]
}

func (x *index) put(w want, at int32) {
	if x.runes == nil {
		x.runes, x.texts = map[uint32]int32{}, map[text]int32{}
	}
	if key := uint32(w.style | w.part<<2); w.whole != "" {
		x.texts[text{w.whole, key}] = at
	} else {
		x.runes[uint32(w.r)|key<<21] = at
	}
}

func (x *index) len() int { return len(x.runes) + len(x.texts) }

func newGlyphs(a *Atlas) glyphs {
	g := glyphs{atlas: a, faces: a.faces(), missing: a.missing(), baseline: a.baseline()}
	g.fallback, g.as = a.font.fallbacks()
	if slices.ContainsFunc(g.fallback[:], func(faces []Face) bool { return len(faces) > 0 }) {
		g.most = keptMost / g.size()
	}
	return g
}

// size is the bytes of a slot
func (g *glyphs) size() int { return g.atlas.Width * g.atlas.Height }

// name has n draw runes, "" for none
func (g *glyphs) name(n rune, runes string) {
	if runes == "" {
		delete(g.clusters, n)
		return
	}
	if g.clusters == nil {
		g.clusters = map[rune]cluster{}
	}
	g.clusters[n] = cluster{runes, strings.ReplaceAll(runes, "\ufe0f", "")}
}

// What ink gives past the strike's glyphs in the four styles
const (
	inkKept   = 4 + iota // a slot of what faces drew
	inkAcross            // the missing glyph across a pair, its left half 0 or its right 1
	inkNone              // the background alone
)

// What given gives in a slot's place
const (
	noFace  = -1 - iota // no face has the glyph
	unasked             // none was asked for it, as with no room for what it drew
	unkept              // a raster has it in shares, there being no room
)

// ink is what a cell of ch under attrs, as terminal.CellGlyph gives the two, is painted with:
// glyph i of the strike in a style, or i of a kind above. A cluster no face has whole is its
// first rune, one of one column alone in a pair's left half; one of no name, or a wide one in
// one column, is U+FFFD there. A face is asked for what is not held where ask says so.
func (g *glyphs) ink(ch rune, attrs terminal.Attr, ask bool) (style, i int) {
	w, slot := want{r: ch, style: g.as[styled(attrs)]}, noFace
	if w.part = min(int(attrs&(terminal.AttrWide|terminal.AttrSpacer)/terminal.AttrWide), 2); w.part == 0 {
		if style, i, ok := find(&g.faces, ch, attrs); ok {
			return style, i
		}
	}
	if ch >= terminal.ClusterFirst {
		if w.whole = g.clusters[ch].two; w.part == 0 {
			w.whole = g.clusters[ch].one
		}
		first, n := utf8.DecodeRuneInString(w.whole) // U+FFFD of none
		wide := w.part > 0 && terminal.RuneWidth(first) == 2
		if !wide && terminal.RuneWidth(first) != 1 {
			first, n = utf8.RuneError, len(w.whole)
		}
		if w.r = first; n < len(w.whole) {
			slot = g.given(w, ask)
		}
		if slot == noFace && !wide {
			if w.part == 2 {
				return inkNone, 0
			}
			return g.ink(first, attrs&^terminal.AttrWide, ask)
		}
		w.whole = ""
	}
	if slot == noFace {
		slot = g.given(w, ask)
	}
	switch {
	case slot >= 0 || slot == unkept:
		return inkKept, slot
	case g.missing < 0 || inkless(w.r):
		return inkNone, 0
	case w.part == 0:
		return 0, g.missing
	}
	return inkAcross, w.part - 1
}

// given is w's slot, of what the faces of its style drew
func (g *glyphs) given(w want, ask bool) int {
	if len(g.fallback[w.style]) == 0 {
		return noFace
	}
	at := g.held.at(w)
	switch {
	case at == 0 && ask:
		return g.ask(w)
	case at == 0:
		return unasked
	case g.live != nil:
		for _, w.part = range w.both() {
			g.live.put(w, g.held.at(w))
		}
	}
	return max(int(at)-1, noFace)
}

// ask is given for what is not held yet: it keeps every part of what a face draws, or that none
// has it, where there is room
func (g *glyphs) ask(w want) int {
	both := w.both()
	room := g.room(len(both))
	if !room && g.texels {
		return unasked
	}
	drawn := g.draw(w)
	if !room {
		if !drawn {
			return noFace
		}
		g.cut(g.shares, w.part)
		return unkept
	}
	for _, part := range both {
		at := int32(-1)
		if drawn {
			slot := g.slot()
			g.cut(g.kept[slot*g.size():], part)
			at = int32(slot + 1)
		}
		g.held.put(want{w.r, w.whole, w.style, part}, at)
	}
	return max(int(g.held.at(w))-1, noFace)
}

// draw has the first of w's faces that has it draw it whole into shares, as the slots have it,
// and reports whether one does
func (g *glyphs) draw(w want) bool {
	g.runes = g.runes[:0]
	for _, r := range w.whole {
		g.runes = append(g.runes, r)
	}
	if w.whole == "" {
		g.runes = append(g.runes, w.r)
	}
	width, height := len(w.both())*g.atlas.Width, g.atlas.Height
	g.shares = slices.Grow(g.shares[:0], width*height)[:width*height]
	for _, face := range g.fallback[w.style] {
		if !face.Cover(g.shares, g.runes, width, height, g.baseline) {
			continue
		}
		for i, share := range g.shares {
			shade := (int(share)*shades + 127) / 255
			if g.texels {
				shade = (shade*255 + shades/2) / shades
			}
			g.shares[i] = byte(shade)
		}
		return true
	}
	return false
}

// cut copies a part of the glyph in shares to dst, which may be shares
func (g *glyphs) cut(dst []byte, part int) {
	w := g.atlas.Width
	stride := len(g.shares) / g.atlas.Height
	for y := range g.atlas.Height {
		copy(dst[y*w:][:w], g.shares[y*stride+part/2*w:])
	}
}

// slot is one for another glyph: the lowest given up, or else one more
func (g *glyphs) slot() int {
	slot, n := len(g.kept)/g.size(), len(g.free)-1
	if n >= 0 {
		slot, g.free = int(g.free[n]), g.free[:n]
	} else {
		g.kept = longer(g.kept, g.size(), g.most*g.size())
	}
	if slot>>6 == len(g.fresh) {
		g.fresh = append(g.fresh, 0)
	}
	g.fresh[slot>>6] |= 1 << (slot & 63)
	return slot
}

// room reports whether n glyphs more can be held, once what the frame does not hold was given
// up where that takes it
func (g *glyphs) room(n int) bool {
	if g.held.len()+n > g.most && !g.swept {
		g.sweep()
	}
	return g.held.len()+n <= g.most
}

// sweep gives up what no cell of the frame holds, by one walk of it, and frees the slots of that
func (g *glyphs) sweep() {
	g.swept, g.live = true, &index{}
	for i := 0; g.width > 0 && i+g.width <= len(g.frame); i += g.width {
		row := g.frame[i:][:g.width]
		for x := range row {
			ch, attrs := terminal.CellGlyph(row, x)
			g.ink(ch, attrs, false)
		}
	}
	g.held, g.live = *g.live, nil
	stay := make([]uint64, len(g.fresh))
	mark := func(at int32) {
		if at > 0 {
			stay[(at-1)>>6] |= 1 << ((at - 1) & 63)
		}
	}
	for _, at := range g.held.runes {
		mark(at)
	}
	for _, at := range g.held.texts {
		mark(at)
	}
	g.free = g.free[:0]
	for slot := len(g.kept)/g.size() - 1; slot >= 0; slot-- {
		if !marked(stay, slot) {
			g.free = append(g.free, int32(slot))
		}
	}
}

// longer is b with n bytes more, its room doubled where it is full, from 64 times n and to most
func longer(b []byte, n, most int) []byte {
	if room := len(b) + n; room > cap(b) {
		b = append(make([]byte, 0, max(room, min(max(2*cap(b), 64*n), most))), b...)
	}
	return b[:len(b)+n]
}

// Texture is a strike as a cell drawer takes it: slots of a mask, one byte a pixel, the kinds
// of line over a cell, then every glyph with a set bit in each face the strike's font has, and ▯
// across a pair. A blank glyph has no slot and is painted as background. What a Fallback's faces
// draw takes a slot behind those as a frame brings it. One goroutine at a time calls a texture.
type Texture struct {
	glyphs
	bytes  []byte     // the strike's own part
	slots  [4][]int32 // by face and glyph, -1 for a blank one
	own    int32      // how many slots that part has
	across int32      // the first of the two across a pair, -1 for none
	paired bool       // the frame has half a pair
}

// NewTexture encodes a, with the faces of its font at its size, as little-endian
// words and bytes: cell width, height and slot count, then each slot's rows one
// below the last with 255 where it is set, an underline single, double, curly and
// dotted, a strikethrough and the cursor's underline and bar first
func NewTexture(a *Atlas) *Texture {
	t := &Texture{glyphs: newGlyphs(a), across: -1}
	t.texels = true
	t.bytes = appendWords(t.bytes, uint32(a.Width), uint32(a.Height), 0)
	n, size := int32(lineKinds), a.Width*a.Height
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
			t.slots[style][i] = n
			n++
			t.bytes = face.pixels(t.bytes, glyph, 0xff)
		}
	}
	if t.missing >= 0 && t.slots[0][t.missing] >= 0 {
		glyph := a.pixels(nil, a.glyph(t.missing), 0xff)
		for i := range 2 * size { // each half in turn, a column of the glyph twice as wide
			x := i/size*a.Width + i%a.Width
			t.bytes = append(t.bytes, glyph[i%size/a.Width*a.Width+x/2])
		}
		t.across, n = n, n+2
	}
	t.own = n
	binary.LittleEndian.PutUint32(t.bytes[8:], uint32(n))
	return t
}

// Atlas is the strike the texture encodes
func (t *Texture) Atlas() *Atlas { return t.atlas }

// Bytes is the encoded texture, as NewTexture lays it out, with the slots made since behind it,
// counted too: a copy where there are any
func (t *Texture) Bytes() []byte {
	if len(t.kept) == 0 {
		return t.bytes
	}
	b := slices.Concat(t.bytes, t.kept)
	binary.LittleEndian.PutUint32(b[8:], uint32(int(t.own)+len(t.kept)/t.size()))
	return b
}

// Most is how many slots the texture comes to have at most, those made at NewTexture among them
func (t *Texture) Most() int { return int(t.own) + t.most }

// SetCluster has n draw runes, "" for none, in the frames from here on: all of them where one
// face has them all, else the first alone. A texture made at a zoom knows no names: who makes
// it keeps them, and tells it every one.
func (t *Texture) SetCluster(n rune, runes string) { t.name(n, runes) }

// Slot is the slot of the glyph a drawer paints for r under attrs, as CellGlyph has the two,
// with no face asked: ▯'s for a rune no strike holds and no frame brought a slot for, and -1
// for a glyph painted as background only
func (t *Texture) Slot(r rune, attrs terminal.Attr) int32 {
	if attrs&(terminal.AttrWide|terminal.AttrSpacer) == 0 && r < terminal.ClusterFirst {
		r = terminal.CellRune(r)
	}
	return t.slot(r, attrs, false)
}

func (t *Texture) slot(r rune, attrs terminal.Attr, ask bool) int32 {
	if attrs&(terminal.AttrWide|terminal.AttrSpacer) != 0 {
		t.paired = true
	} else if style, i, ok := find(&t.faces, r, attrs); ok {
		return t.slots[style][i]
	}
	style, i := t.ink(r, attrs, ask)
	switch {
	case style < inkKept:
		return t.slots[style][i]
	case style == inkKept:
		return t.own + int32(i)
	case style == inkAcross && t.across >= 0:
		return t.across + int32(i)
	}
	return -1
}

// Frame is the terminal.FrameEncoder of the texture's drawer: a terminal.CellFrame
// whose ids are slots, one made for each glyph of a Fallback's that the frame brings. The
// drawer takes what Made has ahead of the frame's cells.
func (t *Texture) Frame(dst []byte, cells []terminal.Cell, cols, rows int, changed []uint64) []byte {
	at := len(dst)
	t.frame, t.width, t.swept, t.paired = cells, cols, false, false
	dst = terminal.CellFrame(dst, cells, cols, rows, changed, func(r rune, attrs terminal.Attr) uint32 { return uint32(t.slot(r, attrs, true)) })
	if t.frame = nil; t.paired {
		// Half a pair has a slot of its own, painted as any cell's: the last byte of its record,
		// the high one of its attributes, loses the pair's bits
		for i := at + 12 + 15; i < len(dst); i += 16 {
			dst[i] &^= byte((terminal.AttrWide | terminal.AttrSpacer) >> 8)
		}
	}
	return dst
}

// Made is the slots Frame made since the last call, nil for none, as words and bytes: how many
// slots the texture has now, then for each run of those made its first slot, how many it has and
// their rows, laid out as in Bytes
func (t *Texture) Made() (made []byte) {
	size := t.size()
	for slot := nextSet(t.fresh, 0); slot < len(t.fresh)<<6; {
		if made == nil {
			made = appendWords(made, uint32(int(t.own)+len(t.kept)/size))
		}
		first := slot
		for slot < len(t.fresh)<<6 && marked(t.fresh, slot) {
			slot++
		}
		made = append(appendWords(made, uint32(int(t.own)+first), uint32(slot-first)), t.kept[first*size:slot*size]...)
		slot = nextSet(t.fresh, slot)
	}
	clear(t.fresh)
	return made
}

func appendWords(dst []byte, words ...uint32) []byte {
	for _, w := range words {
		dst = binary.LittleEndian.AppendUint32(dst, w)
	}
	return dst
}
