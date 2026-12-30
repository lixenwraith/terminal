// Package glyph is a font of outlines, drawn in a cell of any size with its strokes on whole
// pixels and its edges in shades; the software raster that draws a cell grid with one, which a
// host shows as it is or checks a cell drawer of its own against; and what a drawer in another
// runtime paints from, a font at a size as one texture and frames encoded for it, as README.md
// lays out.
package glyph

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/bits"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/lixenwraith/terminal"
)

// Font is one face, its outlines read where a font file's bytes lie: the README lays the file
// out
type Font struct {
	Name string
	// The face in bold, in italic and in both, nil for none, which a program sets: a
	// styled cell of a rune one lacks is drawn regular
	Bold, Italic, BoldItalic *Font
	// Fallback draws a rune the font lacks, the first that has it. A program sets it on
	// the font itself, with which a copy still draws, before a window, a view, a raster
	// or a texture is made of it; a styled cell asks its own face's, then the regular's.
	Fallback []Face

	measures
	least, own int     // how many pixels tall the smallest cell is, and the font's own
	runes      []byte  // a little-endian word a glyph, ascending
	where      []byte  // and one for the byte of outlines its outline starts at
	blocks     []block // where each is among the runes, by 64 code points up to the last one's
	outlines   []byte

	asks uint32 // AskAgain's calls, atomic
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

// Atlas is a Font at one size of cell, in pixels
type Atlas struct {
	Width, Height int
	font          *Font
	lay           layout
}

const (
	magic  = "TGF2"
	header = 52 // the bytes ahead of a font file's name
)

// Parse reads a font file, as tool/font-atlas writes it. The font keeps data and
// reads its glyphs from it, so the caller leaves it as it is.
func Parse(data []byte) (*Font, error) {
	le := binary.LittleEndian
	if len(data) < header || string(data[:4]) != magic {
		return nil, errors.New("font file: no " + magic + " header")
	}
	f := &Font{least: int(le.Uint16(data[6:])), own: int(le.Uint16(data[8:]))}
	f.wide = int32(le.Uint16(data[10:]))
	for i := range f.heights {
		f.heights[i] = int32(int16(le.Uint16(data[12+2*i:])))
	}
	for i := range 12 {
		f.lines[i/6][i%6] = int32(int16(le.Uint16(data[24+2*i:])))
	}
	if f.least < 2 || f.own < f.least || f.wide < 1 || f.wide > 1<<14 || f.heights[1] > 0 || f.heights[2] < 1 ||
		!slices.IsSorted(f.heights[:]) || !slices.IsSorted(f.lines[0][:]) || !slices.IsSorted(f.lines[1][:]) {
		return nil, errors.New("font file: its measures are no face's")
	}
	l, g := int(le.Uint16(data[4:])), int64(le.Uint32(data[48:]))
	rest, named := data[header:], (l+3)&^3
	if int64(len(rest)) < int64(named)+8*g { // 64 bits wide, so a count a file made up cannot wrap
		return nil, fmt.Errorf("font file: %d bytes do not hold the %d glyphs it counts", len(data), g)
	}
	name := rest[:named]
	if !utf8.Valid(name[:l]) || string(name[l:]) != "\x00\x00\x00"[:named-l] {
		return nil, errors.New("font file: the name is not UTF-8 padded with zero bytes")
	}
	f.Name, rest = string(name[:l]), rest[named:]
	f.runes, f.where, f.outlines = rest[:4*g], rest[4*g:8*g], rest[8*g:]
	for i := range f.Len() {
		r := le.Uint32(f.runes[4*i:])
		if r > utf8.MaxRune || i > 0 && r <= le.Uint32(f.runes[4*i-4:]) {
			return nil, fmt.Errorf("font file: glyph %d is %#x, not a code point above the one before", i, r)
		}
		if at := le.Uint32(f.where[4*i:]); int64(at) >= int64(len(f.outlines)) {
			return nil, fmt.Errorf("font file: glyph %d lies at byte %d of %d", i, at, len(f.outlines))
		}
	}
	if g > 0 {
		f.blocks = make([]block, f.rune(f.Len()-1)>>6+1)
	}
	for i := range f.Len() {
		r := f.rune(i)
		b := &f.blocks[r>>6]
		if b.held == 0 {
			b.before = i
		}
		b.held |= 1 << (r & 63)
	}
	return f, nil
}

// Sizes is how many pixels tall the font's smallest cell is, and its own, which a host that is
// asked for no other draws
func (f *Font) Sizes() (least, own int) { return f.least, f.own }

// Strike is the font in a cell height pixels tall, or as tall as its smallest, and half as
// wide: of an odd height the row more is left between lines, as in a cell of 8 by 17, and under
// 12 there is a row less, as in one of 5 by 9
func (f *Font) Strike(height int) *Atlas {
	height = max(height, f.least)
	if height < 2*narrow {
		return f.at((height+1)/2, height)
	}
	return f.at(height/2, height)
}

// at is the font in a cell of width by height pixels
func (f *Font) at(width, height int) *Atlas {
	return &Atlas{width, height, f, f.layout(width, height)}
}

// Cell is the font in the cell dp tall on a screen of density pixels to a dp: whole pixels,
// twice as many high as wide, and never under the smallest that is
func (f *Font) Cell(density, dp float64) *Atlas {
	return f.Strike(2 * max(int(math.Round(density*dp/2)), (f.least+1)/2))
}

// Len is how many glyphs the font holds
func (f *Font) Len() int { return len(f.runes) / 4 }

// rune is what the font's glyph i draws
func (f *Font) rune(i int) rune { return rune(binary.LittleEndian.Uint32(f.runes[4*i:])) }

// Runes lists the glyphs the font holds in code point order
func (f *Font) Runes() []rune {
	runes := make([]rune, f.Len())
	for i := range runes {
		runes[i] = f.rune(i)
	}
	return runes
}

// Has is whether the font holds a glyph for r, blank or not
func (f *Font) Has(r rune) bool {
	_, ok := f.index(r)
	return ok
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

// Aspect is the cell's width over its height: what a host drawing with it reports as its
// cell aspect
func (a *Atlas) Aspect() float64 { return float64(a.Width) / float64(a.Height) }

// AskAgain has the faces of a Fallback asked once more for each rune and cluster that none of them
// had, by the next frame that a raster or a texture draws whole, as its drawer's Sync has it: for a
// face that has more than it had. What one drew is kept, and none is asked for it. Any goroutine may
// call it, and calls with no frame between them are one.
func (f *Font) AskAgain() { atomic.AddUint32(&f.asks, 1) }

// missing is the glyph drawn for a rune no face has: a rectangle, as a terminal shows for
// one its font lacks, else U+FFFD, or -1 in a font with neither
func (f *Font) missing() int {
	for _, r := range [...]rune{'▯', utf8.RuneError} {
		if i, ok := f.index(r); ok {
			return i
		}
	}
	return -1
}

// inkless reports a rune that shows nothing in any font: a space, or braille of no dot
func inkless(r rune) bool { return unicode.Is(unicode.Zs, r) || r == '\u2800' }

// fallbacks is the faces a cell asks for a rune the font lacks, by its bold and twice its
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

// Zoom is the range a host keeps a cell's height to as its player zooms, in dp:
// Least to Most in steps of Step
type Zoom struct{ Least, Most, Step float64 }

// Scale is a cell dp tall scaled by a zoom's factor: a step of the range, within it
// and never under the smallest that f's Cell is at the density; a range of no step keeps
// the cell
func (z Zoom) Scale(f *Font, density, dp, by float64) float64 {
	if z.Step <= 0 {
		return dp
	}
	least := max(z.Least, math.Ceil(float64(f.Cell(density, 0).Height)/density/z.Step)*z.Step)
	return min(max(math.Round(dp*by/z.Step)*z.Step, least), z.Most)
}

// keptMost is the bytes of glyphs kept at one size: for any cell a slot for each of a
// 3840x2160 screen
const keptMost = 8 << 20

// shades is the levels a glyph's coverage of a pixel is kept in, from 0 for none of it to shades
// for all: a power of two, so a mix is a shift. A font's own glyphs take one in coarse, which
// costs a cell the least and shows as well; what a Face draws takes any.
const shades, coarse = 64, 4

// glyphs is what draws the cells of one size: the glyphs of a font in each of its faces and those
// the faces of a Fallback draw, each drawn once, when a cell first asks for it, and kept, a slot
// a column. At their most those no cell of the frame being drawn holds are given up.
type glyphs struct {
	atlas    *Atlas
	faces    [4]*Atlas // the font's own faces at the size, by a cell's bold and twice its italic, nil for none
	missing  int       // the glyph of a rune no face has, -1 for none
	box      int       // the slot that is in, and in the two behind it that across a pair, 0 for none
	names    names     // of the clusters
	fallback [4][]Face // the faces asked for a rune the font lacks, as faces has them
	as       [4]int    // the style as which each asks them

	pen   pen
	kept  []byte     // the slots, the cell's size each, a byte a pixel in shades
	inks  []inked    // by slot
	fixed int        // the first of those, which stay
	free  []int32    // those given up, the lowest last
	fresh []uint64   // those written since what draws from them last looked, a bit each
	own   [4][]int32 // by face and glyph, 1 past its slot: 0 until drawn, -1 for a blank one
	drawn int        // how many of the own are in a slot
	held  index      // where what a face was asked for is
	live  *index     // what of that stays, while the rest is given up
	stay  []uint64   // and of the slots, a bit each
	most  int        // the most that all come to have, but the fixed
	again bool       // a glyph there is no room for is drawn for each cell anew, into mask
	mask  []byte     // what is being drawn
	runes []rune     // and of what, here so that no call allocates

	frame []terminal.Cell // the frame being drawn, width cells a row
	width int
	swept bool // what it does not hold was given up

	asks uint32 // the font's, as what no face had was last forgotten
}

// inked is what of a slot is not clear: the rows from top up to foot, by levels of so many
// shades, 0 where each pixel there is clear or covered whole
type inked struct{ top, foot, step int }

// cluster is the runes a face is asked for in two columns and in one, which has no
// U+FE0F: it asks for an emoji, two columns wide
type cluster struct{ two, one string }

// names is the clusters by the number a cell holds
type names map[rune]cluster

// set has n draw runes, "" for none
func (m names) set(n rune, runes string) {
	if m[n] = (cluster{runes, strings.ReplaceAll(runes, "\ufe0f", "")}); runes == "" {
		delete(m, n)
	}
}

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
	g := glyphs{atlas: a, missing: a.font.missing(), names: names{}, most: a.font.most(a.Width * a.Height)}
	for i, f := range [...]*Font{a.font, a.font.Bold, a.font.Italic, a.font.BoldItalic} {
		if f != nil {
			if g.faces[i], g.own[i] = a, make([]int32, f.Len()); i > 0 {
				g.faces[i] = f.at(a.Width, a.Height)
			}
		}
	}
	g.fallback, g.as = a.font.fallbacks()
	return g
}

// size is the bytes of a slot
func (g *glyphs) size() int { return g.atlas.Width * g.atlas.Height }

// What ink gives in a slot's place
const (
	blank   = -1 - iota // the background alone
	noFace              // no face has the glyph
	unasked             // it was not drawn yet, or there is no room for it
	loose               // it is in mask, there being no room
)

// ink is the slot a cell of ch under attrs, as terminal.CellGlyph gives the two, is painted
// with. A cluster no face has whole is its first rune, one of one column alone in a pair's left
// half; one of no name, or a wide one in one column, is U+FFFD there. What is not drawn yet is
// where ask says so.
func (g *glyphs) ink(ch rune, attrs terminal.Attr, ask bool) int {
	if attrs&(terminal.AttrWide|terminal.AttrSpacer) == 0 {
		if style := styled(attrs); style != 0 && g.faces[style] != nil {
			if i, ok := g.faces[style].font.index(ch); ok {
				return g.glyph(style, i, ask)
			}
		}
		if i, ok := g.atlas.font.index(ch); ok {
			return g.glyph(0, i, ask)
		}
	}
	w, slot := want{r: ch, style: g.as[styled(attrs)]}, noFace
	w.part = min(int(attrs&(terminal.AttrWide|terminal.AttrSpacer)/terminal.AttrWide), 2)
	if ch >= terminal.ClusterFirst {
		if w.whole = g.names[ch].two; w.part == 0 {
			w.whole = g.names[ch].one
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
				return blank
			}
			return g.ink(first, attrs&^terminal.AttrWide, ask)
		}
		w.whole = ""
	}
	if slot == noFace {
		slot = g.given(w, ask)
	}
	switch {
	case slot >= 0 || slot == loose:
		return slot
	case inkless(w.r) || slot == noFace && g.box == 0:
		return blank
	case slot == noFace:
		return g.box + w.part
	}
	return slot
}

// look is ink as a frame asks: what most of its cells are, the font's own glyph in a slot already
// or a blank, by the shortest way there
func (g *glyphs) look(ch rune, attrs terminal.Attr) int {
	if attrs&(terminal.AttrWide|terminal.AttrSpacer) == 0 {
		style := styled(attrs)
		if g.faces[style] == nil {
			style = 0
		}
		if i, ok := g.faces[style].font.index(ch); ok {
			if at := g.own[style][i]; at != 0 {
				return max(int(at)-1, blank)
			}
		}
	}
	return g.ink(ch, attrs, true)
}

// glyph is the slot of the font's own glyph i in a style
func (g *glyphs) glyph(style, i int, ask bool) int {
	at := g.own[style][i]
	switch {
	case at < 0:
		return blank
	case at == 0 && ask:
		return g.fill(style, i)
	case at == 0:
		return unasked
	case g.stay != nil:
		g.stay[(at-1)>>6] |= 1 << ((at - 1) & 63)
	}
	return int(at) - 1
}

// fill is glyph for one not drawn yet
func (g *glyphs) fill(style, i int) int {
	if inkless(g.faces[style].font.rune(i)) {
		g.own[style][i] = -1
		return blank
	}
	room := g.room(1)
	if !room && !g.again {
		return unasked
	}
	g.mask = slices.Grow(g.mask[:0], g.size())[:g.size()]
	switch {
	case !g.pen.draw(g.mask, g.faces[style], i, g.atlas.Width):
		g.own[style][i] = -1
		return blank
	case !room:
		return loose
	}
	slot := g.slot(0, coarse)
	g.own[style][i] = int32(slot + 1)
	g.drawn++
	return slot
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
	if at < 0 {
		return noFace
	}
	return int(at) - 1
}

// ask is given for what is not held yet: it keeps every part of what a face draws, or that none
// has it, where there is room
func (g *glyphs) ask(w want) int {
	both := w.both()
	room := g.room(len(both))
	if !room && !g.again {
		return unasked
	}
	drawn := g.draw(w)
	if !room {
		if !drawn {
			return noFace
		}
		g.cut(g.mask, w.part)
		return loose
	}
	slot := noFace
	for _, part := range both {
		at := -1
		if drawn {
			at = g.slot(part, 1)
			if part == w.part {
				slot = at
			}
			at++
		}
		g.held.put(want{w.r, w.whole, w.style, part}, int32(at))
	}
	return slot
}

// draw has the first of w's faces that has it draw it whole into mask, in shades, and reports
// whether one does
func (g *glyphs) draw(w want) bool {
	g.runes = g.runes[:0]
	for _, r := range w.whole {
		g.runes = append(g.runes, r)
	}
	if w.whole == "" {
		g.runes = append(g.runes, w.r)
	}
	width, height := len(w.both())*g.atlas.Width, g.atlas.Height
	g.mask = slices.Grow(g.mask[:0], width*height)[:width*height]
	for _, face := range g.fallback[w.style] {
		if face.Cover(g.mask, g.runes, width, height, baseline(height)) {
			eights(g.mask, g.mask, toShades)
			return true
		}
	}
	return false
}

// cut writes the rows a slot has of a part of the glyph in mask to dst, which may be mask itself
func (g *glyphs) cut(dst []byte, part int) {
	w, stride := g.atlas.Width, len(g.mask)/g.atlas.Height
	for y := range g.atlas.Height {
		copy(dst[y*w:][:w], g.mask[y*stride+part/2*w:])
	}
}

// slot puts a part of the glyph in mask in the lowest slot given up, or else one more
func (g *glyphs) slot(part, step int) int {
	w, size, slot, n := g.atlas.Width, g.size(), len(g.inks), len(g.free)-1
	if n >= 0 {
		slot, g.free = int(g.free[n]), g.free[:n]
	} else {
		g.kept = longer(g.kept, size, (g.fixed+g.most)*size)
		g.inks = append(g.inks, inked{})
	}
	if slot>>6 == len(g.fresh) {
		g.fresh = append(g.fresh, 0)
	}
	g.fresh[slot>>6] |= 1 << (slot & 63)
	rows, ink := g.kept[slot*size:][:size], inked{}
	g.cut(rows, part)
	for y := range g.atlas.Height {
		row, any := rows[y*w:][:w], uint64(0)
		for ; len(row) >= 8; row = row[8:] {
			any |= binary.LittleEndian.Uint64(row)
		}
		for _, shade := range row {
			any |= uint64(shade)
		}
		if any == 0 {
			continue
		}
		if ink.foot == 0 {
			ink.top = y
		}
		if ink.foot = y + 1; any&((shades-1)*ones) != 0 { // one of them neither clear nor whole
			ink.step = step
		}
	}
	g.inks[slot] = ink
	return slot
}

// ones is 1 in each of eight bytes
const ones = 0x0101010101010101

// toShades is eight shares of 255 as shades, (share*shades + 127) / 255 each
func toShades(x uint64) uint64 { return x>>2&(63*ones) + x>>1&ones }

// toShares is eight shades as shares of 255, (shade*255 + shades/2) / shades each: four times
// one, less 1 past the half
func toShares(x uint64) uint64 { return x<<2 - (x+95*ones)>>7&ones }

// eights writes to dst what each eight bytes of src become, the last of them alone
func eights(dst, src []byte, of func(uint64) uint64) {
	dst = dst[:len(src)]
	for ; len(src) >= 8; dst, src = dst[8:], src[8:] {
		binary.LittleEndian.PutUint64(dst, of(binary.LittleEndian.Uint64(src)))
	}
	for i, b := range src {
		dst[i] = byte(of(uint64(b)))
	}
}

// room reports whether n glyphs more can be held, once what the frame does not hold was given
// up where that takes it
func (g *glyphs) room(n int) bool {
	if g.drawn+g.held.len()+n > g.most && !g.swept {
		g.sweep()
	}
	return g.drawn+g.held.len()+n <= g.most
}

// forget has what no face had asked for again, where AskAgain was called since it last did
func (g *glyphs) forget() {
	asks := atomic.LoadUint32(&g.atlas.font.asks)
	if asks == g.asks {
		return
	}
	g.asks = asks
	maps.DeleteFunc(g.held.runes, func(_ uint32, at int32) bool { return at < 0 })
	maps.DeleteFunc(g.held.texts, func(_ text, at int32) bool { return at < 0 })
}

// sweep gives up what no cell of the frame holds, by one walk of it, and frees the slots of that
func (g *glyphs) sweep() {
	g.swept, g.live, g.stay = true, &index{}, make([]uint64, len(g.fresh))
	for i := 0; g.width > 0 && i+g.width <= len(g.frame); i += g.width {
		row := g.frame[i:][:g.width]
		for x := range row {
			ch, attrs := terminal.CellGlyph(row, x)
			g.ink(ch, attrs, false)
		}
	}
	for slot := range g.fixed {
		g.stay[slot>>6] |= 1 << (slot & 63)
	}
	keep := func(at int32) {
		if at > 0 {
			g.stay[(at-1)>>6] |= 1 << ((at - 1) & 63)
		}
	}
	for _, at := range g.live.runes {
		keep(at)
	}
	for _, at := range g.live.texts {
		keep(at)
	}
	g.drawn = 0
	for _, own := range g.own {
		for i, at := range own {
			switch slot := int(at) - 1; {
			case slot >= g.fixed && marked(g.stay, slot):
				g.drawn++
			case slot >= g.fixed:
				own[i] = 0
			}
		}
	}
	g.free = g.free[:0]
	for slot := len(g.inks) - 1; slot >= 0; slot-- {
		if !marked(g.stay, slot) {
			g.free = append(g.free, int32(slot))
		}
	}
	g.held, g.live, g.stay = *g.live, nil, nil
}

// longer is b with n bytes more, its room doubled where it is full, from 64 times n and to most
func longer(b []byte, n, most int) []byte {
	if room := len(b) + n; room > cap(b) {
		b = append(make([]byte, 0, max(room, min(max(2*cap(b), 64*n), most))), b...)
	}
	return b[:len(b)+n]
}

// Texture is a font at a size as a cell drawer takes it: slots of a mask, one byte a pixel, the
// kinds of line over a cell and ▯, then a glyph each as frames bring them. A blank glyph has no
// slot and is painted as background. One goroutine at a time calls a texture, and what draws
// with it.
type Texture struct {
	glyphs
	paired bool // the frame has half a pair
}

// NewTexture has the slots every drawer needs: an underline single, double, curly and dotted, a
// strikethrough, the cursor's underline, bar and hollow block and a pair's halves of that, then
// the glyph of a rune no face has, and that across a pair
func NewTexture(a *Atlas) *Texture {
	t := &Texture{glyphs: newGlyphs(a)}
	t.mask = make([]byte, 2*t.size())
	for kind := range lineKinds {
		t.mask = t.mask[:t.size()]
		clear(t.mask)
		for _, b := range lineBars(kind, a.Width, a.Height) {
			for i := range b.w * b.h {
				t.mask[(b.y+i/b.w)*a.Width+b.x+i%b.w] = shades
			}
		}
		t.slot(0, coarse)
	}
	if t.missing >= 0 && t.pen.draw(t.mask, a, t.missing, a.Width) {
		t.box = t.slot(0, coarse)
		t.own[0][t.missing] = int32(t.box + 1)
		t.mask = t.mask[:2*t.size()]
		t.pen.draw(t.mask, a, t.missing, 2*a.Width)
		for _, part := range pair {
			t.slot(part, coarse)
		}
	}
	t.fixed = len(t.inks)
	return t
}

// Atlas is the font at the size the texture is of
func (t *Texture) Atlas() *Atlas { return t.atlas }

// Raster draws with the texture's slots, and keeps in it what it draws anew
func (t *Texture) Raster() *Raster { return &Raster{glyphs: &t.glyphs} }

// Bytes is the texture as a drawer uploads it, with the slots there are: little-endian words,
// the cell's width, its height and the count of slots, then each slot's rows one below the last
// with 255 where it covers all of a pixel
func (t *Texture) Bytes() []byte {
	b := make([]byte, 0, 12+len(t.kept))
	return appendShares(appendWords(b, uint32(t.atlas.Width), uint32(t.atlas.Height), uint32(len(t.inks))), t.kept)
}

// appendShares appends a mask in shades as shares of 255
func appendShares(dst, mask []byte) []byte {
	n := len(dst)
	dst = slices.Grow(dst, len(mask))[:n+len(mask)]
	eights(dst[n:], mask, toShares)
	return dst
}

// Most is how many slots a texture of a comes to have at most
func (a *Atlas) Most() int { return lineKinds + 3 + a.font.most(a.Width*a.Height) }

// most is how many glyphs of size bytes are kept at once: every one the font has, where it has
// no face besides to ask, and there is room
func (f *Font) most(size int) int {
	n := 0
	for _, f := range [...]*Font{f, f.Bold, f.Italic, f.BoldItalic} {
		if f != nil {
			if n += f.Len(); len(f.Fallback) > 0 {
				return keptMost / size
			}
		}
	}
	return min(n, keptMost/size)
}

// SetCluster has n draw runes, "" for none, in the frames from here on: all of them where one
// face has them all, else the first alone
func (t *Texture) SetCluster(n rune, runes string) { t.names.set(n, runes) }

// Frame is the terminal.FrameEncoder of the texture's drawer: a terminal.CellFrame
// whose ids are slots, one made for each glyph that the frame brings, ▯'s for one there is no
// room for. The drawer takes what Made has ahead of the frame's cells.
func (t *Texture) Frame(dst []byte, cells []terminal.Cell, cols, rows int, changed []uint64) []byte {
	at := len(dst)
	if changed == nil {
		t.forget()
	}
	t.frame, t.width, t.swept, t.paired, t.again = cells, cols, false, false, false
	dst = terminal.CellFrame(dst, cells, cols, rows, changed, func(r rune, attrs terminal.Attr) uint32 {
		part := attrs & (terminal.AttrWide | terminal.AttrSpacer)
		if part != 0 {
			t.paired = true
		}
		slot := t.look(r, attrs)
		if slot == unasked {
			if slot = blank; t.box > 0 {
				slot = t.box + min(int(part/terminal.AttrWide), 2)
			}
		}
		return uint32(slot)
	})
	if t.frame = nil; t.paired {
		// Half a pair has a slot of its own, painted as any cell's: the last byte of its record,
		// the high one of its attributes, loses the pair's bits
		for i := at + 12 + 15; i < len(dst); i += 16 {
			dst[i] &^= byte((terminal.AttrWide | terminal.AttrSpacer) >> 8)
		}
	}
	return dst
}

// Made is the slots made since the last call, nil for none, as words and bytes: how many
// slots the texture has now, then for each run of those made its first slot, how many it has and
// their rows, laid out as in Bytes
func (t *Texture) Made() (made []byte) {
	size := t.size()
	for slot := nextSet(t.fresh, 0); slot < len(t.fresh)<<6; {
		if made == nil {
			n := 0
			for _, word := range t.fresh {
				n += bits.OnesCount64(word)
			}
			made = appendWords(make([]byte, 0, 4+n*(8+size)), uint32(len(t.inks)))
		}
		first := slot
		for slot < len(t.fresh)<<6 && marked(t.fresh, slot) {
			slot++
		}
		made = appendShares(appendWords(made, uint32(first), uint32(slot-first)), t.kept[first*size:slot*size])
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

// Textures is a font's at the sizes a host drew, one kept as the host goes to another size, so
// that the glyphs of a size come back to are there. All but the last asked for take 8 MiB at
// most, those longest ago given up first. One goroutine at a time calls it.
type Textures struct {
	font  *Font
	names names      // which all of them share
	kept  []*Texture // the last asked for first
}

// NewTextures has none yet
func NewTextures(f *Font) *Textures { return &Textures{font: f, names: names{}} }

// At is the font's texture at the size of a, one of its atlases, with no slot of it new to a
// drawer that takes its Bytes
func (s *Textures) At(a *Atlas) *Texture {
	i := slices.IndexFunc(s.kept, func(t *Texture) bool { return t.atlas.Width == a.Width && t.atlas.Height == a.Height })
	var t *Texture
	if i >= 0 {
		t = s.kept[i]
		t.forget()
		s.kept = slices.Delete(s.kept, i, i+1)
	} else {
		t = NewTexture(a)
		t.names = s.names
	}
	clear(t.fresh)
	s.kept = slices.Insert(s.kept, 0, t)
	others := 0
	for i, t := range s.kept[1:] {
		if others += len(t.kept); others > keptMost {
			clear(s.kept[i+1:])
			s.kept = s.kept[:i+1]
			break
		}
	}
	return t
}

// Cover is terminal.PageFace's: r as the font itself draws it, no Fallback asked, kept with
// the other glyphs of the size
func (s *Textures) Cover(r rune, attrs terminal.Attr, width, height int) []byte {
	if !s.font.Has(r) {
		return nil
	}
	if len(s.kept) == 0 || s.kept[0].atlas.Width != width || s.kept[0].atlas.Height != height {
		s.At(s.font.at(width, height))
	}
	t := s.kept[0]
	t.frame, t.swept, t.again = nil, false, true
	switch slot := t.look(r, attrs&(terminal.AttrBold|terminal.AttrItalic)); {
	case slot >= 0:
		return appendShares(make([]byte, 0, t.size()), t.kept[slot*t.size():][:t.size()])
	case slot == loose:
		return appendShares(make([]byte, 0, t.size()), t.mask)
	}
	return make([]byte, t.size())
}

// SetCluster is Texture's for the textures of every size
func (s *Textures) SetCluster(n rune, runes string) { s.names.set(n, runes) }
