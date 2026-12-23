package glyph

import (
	"encoding/binary"
	"math/bits"
	"slices"
	"unicode/utf8"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// Raster draws a cell grid into an RGBA framebuffer with a strike. It is a
// terminal.Surface: Flush takes a whole frame and draws the cells that changed
// since the last one.
type Raster struct {
	atlas      *Atlas
	cols, rows int
	pix        []byte           // RGBA, cols*cw by rows*ch
	prev       []terminal.Cell  // the frame drawn, so an unchanged cell is skipped
	under      []uint32         // its underlines' colors, as underlines has them
	next       []uint32         // the frame's being drawn, until it draws
	diff       []uint64         // the cells a frame changes from prev
	moved      Scroll           // the rows the last Flush moved
	drawn      []Rows           // the runs of rows it drew then, in room for as many as a frame can have
	cw, ch     int              // a cell's pixels: the strike's own until SetCell names others
	faces      [4]*Atlas        // the strike in each of its font's faces
	masks      []byte           // the glyphs drawn so far, each's coverage of its cell, cw*ch bytes, or of a pair's two
	placed     [4][]int32       // by face and glyph, 1 past where masks holds it: 0 until drawn, -1 when blank
	missing    int              // the glyph of a rune no face has, -1 for none
	pair       int32            // where masks holds that across a pair, as placed has it
	fallback   [4][]Face        // the faces asked for a rune no strike holds, by a cell's bold and twice its italic
	runes      [1]rune          // what a face is asked for, here so that no call allocates
	clusters   map[rune]cluster // by the number a cell holds
	renamed    map[rune]bool    // those named since the last Flush
	glyph      []byte           // the glyph being scaled, at the strike's size, a byte a pixel in shades
	row        []int            // a row of what it covers, scaled
	lines      [lineKinds][]bar // each line in the cell, nil until drawn
	fg, bg     color.RGB        // the colors mix holds, the last cell's that mixed any
	mix        [256]uint32      // a pixel of bg and fg at each level of coverage, indexed by a byte unchecked
	whole      bool             // a cell is a whole multiple of the strike's: its glyphs cover no pixel in part
	exact      bool             // nor has any drawn since the last Flush began, so mix's ends alone are mixed
	bgra       bool             // a pixel's bytes are B, G, R, A
	cursor     terminal.Cursor  // drawn over its cells from the next Flush on
	over       overlay          // the cursor in the picture
}

// cluster is the runes a face is asked for in two columns and in one, which has no
// U+FE0F: it asks for an emoji, two columns wide
type cluster struct{ two, one []rune }

// overlay is the cursor as a picture has it: over the cells from the first up to
// the second, none where they are one, as a kind of line or a block
type overlay struct{ from, to, kind int }

// mark adds the cells, by cells further on, to those of n that m marks
func (o overlay) mark(m []uint64, by, n int) {
	for i := max(o.from+by, 0); i < min(o.to+by, n); i++ {
		m[i>>6] |= 1 << (i & 63)
	}
}

// NewRaster draws with a, and with the faces of its font at its size, a cell
// a.Width by a.Height pixels
func NewRaster(a *Atlas) *Raster {
	r := &Raster{atlas: a, cw: a.Width, ch: a.Height, faces: a.faces(), fallback: a.font.fallbacks(), missing: a.missing(), whole: true}
	for i, face := range r.faces {
		if face != nil {
			r.placed[i] = make([]int32, face.font.Len())
		}
	}
	return r
}

// SetCell draws a cell width by height pixels from the next frame on, drawn whole.
// A strike's glyph is scaled once to its coverage of the cell, a face's at each draw, a
// pixel taking the share of its area the glyph's set pixels lie over: the strike's own
// size is its pixels, a whole multiple exact blocks, and a stem keeps one weight wherever
// it falls. The glyphs scaled for the size before are dropped.
func (r *Raster) SetCell(width, height int) {
	if width, height = max(width, 1), max(height, 1); width == r.cw && height == r.ch {
		return
	}
	r.cw, r.ch, r.whole = width, height, width%r.atlas.Width == 0 && height%r.atlas.Height == 0
	r.masks, r.pair, r.lines, r.mix[shades] = r.masks[:0], 0, [lineKinds][]bar{}, 0
	for _, face := range r.placed {
		clear(face)
	}
	r.cols, r.rows, r.pix, r.prev = 0, 0, nil, r.prev[:0]
}

// SetBGRA lays each pixel out B, G, R, A from the next frame on, drawn whole, as a
// Windows bitmap is, so a copy to one converts nothing; false is R, G, B, A
func (r *Raster) SetBGRA(on bool) {
	if on != r.bgra {
		r.bgra, r.prev = on, r.prev[:0]
	}
}

// Cell is the pixels a cell is drawn at
func (r *Raster) Cell() (width, height int) { return r.cw, r.ch }

// ColorMode is truecolor: the raster paints RGB
func (r *Raster) ColorMode() terminal.ColorMode { return terminal.ColorModeTrueColor }

// SetCursor draws c over its cells from the next Flush on, whatever the frame: in
// its shape, a blinking one steady. It is no part of the frame's cells, and the
// cells it leaves are drawn again with those the frame changes.
func (r *Raster) SetCursor(c terminal.Cursor) { r.cursor = c }

// SetCluster has n draw runes, "" for none, from the next Flush on, which draws anew the
// cells that hold it: all of them where one face has them all, else the first alone
func (r *Raster) SetCluster(n rune, runes string) {
	if r.clusters == nil {
		r.clusters, r.renamed = map[rune]cluster{}, map[rune]bool{}
	}
	two := []rune(runes)
	r.clusters[n] = cluster{two, slices.DeleteFunc(slices.Clone(two), func(r rune) bool { return r == '\ufe0f' })}
	r.renamed[n] = true
}

// Sync forgets the frame drawn, so the next one is drawn whole
func (r *Raster) Sync() { r.prev = r.prev[:0] }

// Pix is the framebuffer: RGBA rows of Bounds' width, top row first, BGRA once
// SetBGRA asked
func (r *Raster) Pix() []byte { return r.pix }

// Bounds is the framebuffer size in pixels
func (r *Raster) Bounds() (width, height int) { return r.cols * r.cw, r.rows * r.ch }

// underlines is the pixel each cell's underline is drawn in where it has a color of its
// own, else 0: empty where every cell's is
func (r *Raster) underlines(dst []uint32, cells []terminal.Cell, extras [][]terminal.Extra) []uint32 {
	dst = dst[:0]
	for y, row := range extras[:min(len(extras), r.rows)] {
		for x, e := range row[:min(len(row), r.cols)] {
			if cells[y*r.cols+x].Attrs&terminal.AttrUnderline == 0 {
				continue
			}
			c := e.Under
			switch e.Kind {
			case terminal.UnderRGB:
			case terminal.UnderIndex:
				c = color.Xterm256(c.R)
			default:
				continue
			}
			if len(dst) == 0 {
				dst = slices.Grow(dst, len(cells))[:len(cells)]
				clear(dst)
			}
			if r.bgra {
				c.R, c.B = c.B, c.R
			}
			dst[y*r.cols+x] = pixel(c)
		}
	}
	return dst
}

// at is cell i's of the colors underlines gives
func at(colors []uint32, i int) uint32 {
	if len(colors) == 0 {
		return 0
	}
	return colors[i]
}

// differ marks in diff the cells to draw: those that differ from the picture's, in their
// underline's color too, and those of a cluster named since
func (r *Raster) differ(cells []terminal.Cell) {
	r.diff = terminal.ChangedCells(r.diff, cells, r.prev)
	for i := range max(len(r.next), len(r.under)) {
		if at(r.next, i) != at(r.under, i) {
			r.diff[i>>6] |= 1 << (i & 63)
		}
	}
	if len(r.renamed) > 0 {
		for i, c := range cells {
			if c.Rune >= terminal.ClusterFirst && r.renamed[c.Rune] {
				r.diff[i>>6] |= 1 << (i & 63)
			}
		}
	}
}

// Flush is FlushExtras with no plane
func (r *Raster) Flush(cells []terminal.Cell, width, height int) {
	r.FlushExtras(cells, nil, width, height)
}

// FlushExtras draws a frame of width by height cells, row-major, and the underlines in the
// colors of the plane beside it, which no reverse nor dim changes; a frame short of its own
// size is dropped, as a terminal drops one
func (r *Raster) FlushExtras(cells []terminal.Cell, extras [][]terminal.Extra, width, height int) {
	r.moved, r.drawn = Scroll{}, r.drawn[:0]
	n := width * height
	if width < 0 || height < 0 || len(cells) < n {
		return
	}
	if width != r.cols || height != r.rows {
		r.cols, r.rows = width, height
		r.pix, r.drawn = make([]byte, n*r.cw*r.ch*4), make([]Rows, 0, (height+1)/2)
		r.prev = r.prev[:0]
	}
	cells = cells[:n]
	was, over := r.over, r.overlay(cells)
	r.over, r.exact = over, r.whole
	r.next = r.underlines(r.next, cells, extras)
	defer clear(r.renamed)
	if len(r.prev) != n {
		r.under, r.next = r.next, r.under
		for y := range height {
			for x := range width {
				r.draw(cells[y*width:(y+1)*width], x, y)
			}
		}
		r.drawCursor(cells)
		r.drawn = append(r.drawn, Rows{0, height})
		r.prev = append(r.prev[:0], cells...)
		return
	}
	r.differ(cells)
	i := nextSet(r.diff, 0)
	if i >= n && over == was {
		return
	}
	// A scroll is the cells' alone, and takes along the cursor drawn over them, or
	// covers it
	moved := i < n && r.scroll(cells, i/width)
	if moved {
		r.differ(cells)
		was.mark(r.diff, -r.moved.By*width, n)
	}
	if moved || over != was {
		was.mark(r.diff, 0, n)
		over.mark(r.diff, 0, n)
	}
	r.under, r.next = r.next, r.under
	y, end := 0, 0 // the row being drawn, and the cell past it
	var row []terminal.Cell
	for w, word := range r.diff {
		for ; word != 0; word &= word - 1 {
			i := w<<6 | bits.TrailingZeros64(word)
			if i >= end {
				y = i / width
				end = (y + 1) * width
				if k := len(r.drawn) - 1; k >= 0 && r.drawn[k].Last == y {
					r.drawn[k].Last++
				} else {
					r.drawn = append(r.drawn, Rows{y, y + 1})
				}
				row = cells[y*width : end]
				copy(r.prev[y*width:], row)
			}
			x := i - y*width
			r.draw(row, x, y)
			// A wide rune is one with its spacer alone, and a spacer draws the rune before it
			if x > 0 && row[x-1].Attrs&terminal.AttrWide != 0 && !marked(r.diff, i-1) {
				r.draw(row, x-1, y)
			}
			if x+1 < width && row[x+1].Attrs&terminal.AttrSpacer != 0 && !marked(r.diff, i+1) {
				r.draw(row, x+1, y)
			}
		}
	}
	r.drawCursor(cells)
}

// overlay is where the cursor lies in a frame of cells, and what it is drawn as
func (r *Raster) overlay(cells []terminal.Cell) overlay {
	from, to := r.cursor.Over(cells, r.cols, r.rows)
	if from == to {
		return overlay{}
	}
	switch r.cursor.Shape {
	case terminal.CursorUnderline, terminal.CursorUnderlineBlink:
		return overlay{from, to, lineCursor}
	case terminal.CursorBar, terminal.CursorBarBlink:
		return overlay{from, to, lineBar}
	}
	return overlay{from, to, cursorBlock}
}

// drawCursor draws the cursor over its cells, which a row drawn may have drawn
// over: the same pixels again where it did not
func (r *Raster) drawCursor(cells []terminal.Cell) {
	for i := r.over.from; i < r.over.to; i++ {
		x, y := i%r.cols, i/r.cols
		fg, bg := terminal.CellColors(cells[i])
		if r.over.kind == cursorBlock {
			r.paint(cells[y*r.cols:(y+1)*r.cols], x, y, bg, fg)
			continue
		}
		if r.bgra {
			fg.R, fg.B = fg.B, fg.R
		}
		stride := r.cols * r.cw * 4
		r.line(r.pix[y*r.ch*stride+x*r.cw*4:], stride, r.over.kind, pixel(fg))
	}
}

// marked reports whether m marks cell i
func marked(m []uint64, i int) bool { return m[i>>6]>>(i&63)&1 != 0 }

// nextSet is the first cell from i on that m marks, past them all when none is
func nextSet(m []uint64, i int) int {
	w := i >> 6
	if w < len(m) {
		if word := m[w] >> (i & 63); word != 0 {
			return i + bits.TrailingZeros64(word)
		}
	}
	for w++; w < len(m); w++ {
		if m[w] != 0 {
			return w<<6 + bits.TrailingZeros64(m[w])
		}
	}
	return w << 6
}

// Rows is a run of a frame's rows of cells, from First up to Last
type Rows struct{ First, Last int }

// Scroll is rows a Flush moved: these took the pixels of the rows By below them,
// above them where By is negative; none where it is 0
type Scroll struct {
	Rows
	By int
}

// Changed is what the last Flush changed, in the order a copy of the picture takes
// it: the rows that moved, which a copy that moves none takes as drawn, then the
// runs of rows drawn, top first and an unchanged row between any two. They are the
// raster's own, valid until the next Flush.
func (r *Raster) Changed() (moved Scroll, drawn []Rows) { return r.moved, r.drawn }

// A scroll is worth finding from scrollRows rows on, and rows that moved are one
// run with no more than scrollGap in a row among them that changed besides
const scrollRows, scrollGap = 3, 2

// scroll moves the rows a frame moved, by however many, where drawing would redo
// half of them or more; top is the first row that changed. A changed row from the
// middle on is looked for among the last frame's, the nearest first, and tells the
// distance. No search compares more rows than four frames have.
func (r *Raster) scroll(cells []terminal.Cell, top int) bool {
	w, foot, left := r.cols, r.rows, 4*r.rows
	changed := func(y int) bool { return nextSet(r.diff, y*w) < (y+1)*w }
	for !changed(foot - 1) {
		foot--
	}
	// from reports whether row y is the last frame's row by below it: first by the
	// cell row y changed, as rows alike but for a border or a bar differ there
	from := func(y, by int) bool {
		p := y + by
		if p < top || p >= foot || left == 0 {
			return false
		}
		left--
		row, was := cells[y*w:(y+1)*w], r.prev[p*w:(p+1)*w]
		x := nextSet(r.diff, y*w) - y*w
		return (x >= w || row[x] == was[x]) && slices.Equal(row, was)
	}
	for y := (top + foot) / 2; y < foot && left > 0; y++ {
		if !changed(y) {
			continue
		}
		for d := 2; d < 2*(foot-top); d++ {
			by := d / 2 // 1, -1, 2, -2, ...
			if d&1 != 0 {
				by = -by
			}
			if !from(y, by) {
				continue
			}
			run, saved := Rows{y, y + 1}, 1
			for _, next := range [...]int{-1, 1} {
				for q, gap := y+next, 0; q >= top && q < foot && gap <= scrollGap; q += next {
					if gap++; from(q, by) {
						run, gap = Rows{min(run.First, q), max(run.Last, q+1)}, 0
						if changed(q) {
							saved++
						}
					}
				}
			}
			if saved < scrollRows || 2*saved < run.Last-run.First {
				continue
			}
			line := w * r.cw * r.ch * 4
			copy(r.pix[run.First*line:run.Last*line], r.pix[(run.First+by)*line:])
			copy(r.prev[run.First*w:run.Last*w], r.prev[(run.First+by)*w:])
			if len(r.under) > 0 {
				copy(r.under[run.First*w:run.Last*w], r.under[(run.First+by)*w:])
			}
			r.moved = Scroll{run, by}
			return true
		}
	}
	return false
}

// Frame is the terminal.FrameEncoder of a drawer that shows the raster's pixels:
// little-endian words cols and rows, then Pix. It draws the cells that differ from
// its own last frame, every one for a nil changed.
func (r *Raster) Frame(dst []byte, cells []terminal.Cell, cols, rows int, changed []uint64) []byte {
	if changed == nil {
		r.Sync()
	}
	r.Flush(cells, cols, rows)
	return append(appendWords(dst, uint32(cols), uint32(rows)), r.pix...)
}

// shades is the levels a glyph's coverage of a pixel is kept in, from 0 for none
// of it to shades for all: a power of two, so a mix is a shift
const shades = 64

// draw paints cell x of a row, the frame's row y, in its own colors
func (r *Raster) draw(row []terminal.Cell, x, y int) {
	fg, bg := terminal.CellColors(row[x])
	r.paint(row, x, y, fg, bg)
}

// paint paints cell x of a row, the frame's row y: each pixel the two colors mixed
// by the coverage of the glyph it draws, the background alone where no face has the
// glyph or it is blank, and the lines its attributes ask for over it
func (r *Raster) paint(row []terminal.Cell, x, y int, fg, bg color.RGB) {
	ch, attrs := terminal.CellGlyph(row, x)
	if r.bgra { // written as R, G, B from here, which lays them out B, G, R
		fg.R, fg.B, bg.R, bg.B = fg.B, fg.R, bg.B, bg.R
	}
	stride := r.cols * r.cw * 4
	pix := r.pix[y*r.ch*stride+x*r.cw*4:]
	fore, back := pixel(fg), pixel(bg)
	if mask, wide := r.mask(ch, attrs); mask == nil {
		top := pix[:r.cw*4]
		for i := 0; i < len(top); i += 4 {
			binary.LittleEndian.PutUint32(top[i:], back)
		}
		for line := 1; line < r.ch; line++ {
			copy(pix[line*stride:], top)
		}
	} else {
		if fg != r.fg || bg != r.bg || r.mix[shades] == 0 { // other colors, or none mixed yet: a mix has alpha
			r.fg, r.bg = fg, bg
			if r.mix[0], r.mix[shades] = back, fore; !r.exact {
				r.blend()
			}
		}
		stamp(pix, mask, &r.mix, r.cw, r.ch, stride, wide)
	}
	if attrs&terminal.AttrUnderline != 0 {
		under := at(r.under, y*r.cols+x)
		if under == 0 {
			under = fore
		}
		r.line(pix, stride, int(attrs&terminal.AttrUnderlineShape>>11), under)
	}
	if attrs&terminal.AttrStrikethrough != 0 {
		r.line(pix, stride, lineStrike, fore)
	}
}

// pixel is c as a pixel's word, its R in the first byte
func pixel(c color.RGB) uint32 {
	return uint32(c.R) | uint32(c.G)<<8 | uint32(c.B)<<16 | 0xff<<24
}

// blend mixes the levels between a clear pixel and a covered one
func (r *Raster) blend() {
	// Each channel times shades, a half added so the shift rounds
	fg, bg := r.fg, r.bg
	red, green, blue := shades*int32(bg.R)+shades/2, shades*int32(bg.G)+shades/2, shades*int32(bg.B)+shades/2
	for level := range r.mix[:shades] {
		r.mix[level] = uint32(red)/shades | uint32(green)/shades<<8 | uint32(blue)/shades<<16 | 0xff<<24
		red, green, blue = red+int32(fg.R)-int32(bg.R), green+int32(fg.G)-int32(bg.G), blue+int32(fg.B)-int32(bg.B)
	}
}

// stamp writes a cell of cw by ch pixels at the start of pix, its rows stride bytes
// apart, from the levels of mask, its rows wide apart: four pixels at a time, those
// the glyph leaves clear with no look at their levels, as most of a glyph's are
func stamp(pix, mask []byte, mix *[256]uint32, cw, ch, stride, wide int) {
	back := uint64(mix[0]) | uint64(mix[0])<<32
	for y := range ch {
		m, row := mask[y*wide:][:cw], pix[y*stride:][:4*cw]
		for len(m) >= 4 && len(row) >= 16 {
			if binary.LittleEndian.Uint32(m) == 0 {
				binary.LittleEndian.PutUint64(row, back)
				binary.LittleEndian.PutUint64(row[8:], back)
			} else {
				binary.LittleEndian.PutUint64(row, uint64(mix[m[0]])|uint64(mix[m[1]])<<32)
				binary.LittleEndian.PutUint64(row[8:], uint64(mix[m[2]])|uint64(mix[m[3]])<<32)
			}
			m, row = m[4:], row[16:]
		}
		for len(m) > 0 && len(row) >= 4 {
			binary.LittleEndian.PutUint32(row, mix[m[0]])
			m, row = m[1:], row[4:]
		}
	}
}

// mask is the coverage of a cell's pixels by the glyph CellGlyph gives it, a row
// every wide bytes, nil for a blank glyph. A rune no face has is ▯, in a pair, which no
// strike holds, across it, each half from its own column on.
func (r *Raster) mask(ch rune, attrs terminal.Attr) (mask []byte, wide int) {
	if attrs&(terminal.AttrWide|terminal.AttrSpacer) == 0 {
		if style, i, ok := find(&r.faces, ch, attrs); ok {
			return r.covered(&r.placed[style][i], r.faces[style], i, r.cw), r.cw
		}
		if ch >= terminal.ClusterFirst {
			return r.narrow(r.clusters[ch].one, attrs)
		}
		r.runes[0] = ch
		if mask = r.asked(r.runes[:], attrs, 1); mask == nil && r.missing >= 0 && !inkless(ch) {
			mask = r.covered(&r.placed[0][r.missing], r.atlas, r.missing, r.cw)
		}
		return mask, r.cw
	}
	r.runes[0] = ch
	runes := r.runes[:]
	if ch >= terminal.ClusterFirst {
		if runes = r.clusters[ch].two; len(runes) == 0 || terminal.RuneWidth(runes[0]) != 2 {
			return r.narrow(runes, attrs)
		}
	}
	if len(runes) > 1 { // a cluster that is not drawn whole is its first rune
		mask = r.asked(runes, attrs, 2)
	}
	if mask == nil {
		mask = r.asked(runes[:1], attrs, 2)
	}
	if mask == nil && r.missing >= 0 && !inkless(runes[0]) {
		mask = r.covered(&r.pair, r.atlas, r.missing, 2*r.cw)
	}
	if mask != nil && attrs&terminal.AttrSpacer != 0 {
		mask = mask[r.cw:]
	}
	return mask, 2 * r.cw
}

// narrow is mask for a cluster in one column, or in a pair its first rune fills half of:
// what a face that has all its runes gives them, else the first's own glyph in the left
// half. One of no rune, or a wide one in one column, is U+FFFD there.
func (r *Raster) narrow(runes []rune, attrs terminal.Attr) (mask []byte, wide int) {
	columns, side, first := 1, attrs&(terminal.AttrWide|terminal.AttrSpacer), utf8.RuneError
	if side != 0 {
		columns = 2
	}
	if len(runes) > 0 && terminal.RuneWidth(runes[0]) == 1 {
		if first = terminal.CellRune(runes[0]); len(runes) > 1 {
			mask = r.asked(runes, attrs, columns)
		}
	}
	switch {
	case mask == nil && side != terminal.AttrSpacer:
		return r.mask(first, attrs&^terminal.AttrWide)
	case mask != nil && side == terminal.AttrSpacer:
		mask = mask[r.cw:]
	}
	return mask, columns * r.cw
}

// asked is the coverage of so many columns' pixels by what the first face that has runes
// gives them, at the strike's size and scaled as a strike's is, nil where none has. It
// lies past the masks until the next is scaled, kept for no later draw. A pixel covered
// in part needs the levels an exact raster has not mixed, so its colors are mixed again.
func (r *Raster) asked(runes []rune, attrs terminal.Attr, columns int) []byte {
	width, height := columns*r.atlas.Width, r.atlas.Height
	for _, face := range r.fallback[styled(attrs)] {
		r.glyph = slices.Grow(r.glyph[:0], width*height)[:width*height]
		if !face.Cover(r.glyph, runes, width, height, r.atlas.baseline()) {
			continue
		}
		for i, share := range r.glyph {
			r.glyph[i] = byte((int(share)*shades + 127) / 255)
		}
		if r.exact {
			r.exact, r.mix[shades] = false, 0
		}
		n := len(r.masks)
		mask := r.scale(r.masks, width, columns*r.cw)
		r.masks = mask[:n]
		return mask[n:]
	}
	return nil
}

// covered is glyph i of a over a box cw wide, where place says masks holds it,
// placed there the first time; nil for a blank one
func (r *Raster) covered(place *int32, a *Atlas, i, cw int) []byte {
	if *place == 0 {
		*place = r.cover(a, i, cw)
	}
	if *place < 0 {
		return nil
	}
	return r.masks[*place-1:][:cw*r.ch]
}

// cover adds glyph i of a, scaled over a box cw wide, to masks and returns where it
// placed it, -1 for a blank glyph
func (r *Raster) cover(a *Atlas, i, cw int) int32 {
	glyph := a.glyph(i)
	if blank(glyph) {
		return -1
	}
	at := len(r.masks)
	r.glyph = a.pixels(r.glyph[:0], glyph, shades)
	r.masks = r.scale(r.masks, a.Width, cw)
	return int32(at + 1)
}

// scale appends to dst the coverage of each pixel of a box cw wide and a cell high by
// r.glyph, whose rows are width pixels of the strike's, in shades. Those pixels are
// squares stretched over the box; lengths are whole numbers in units one of them is cw or
// r.ch of and a box's pixel width or the strike's height.
func (r *Raster) scale(dst []byte, width, cw int) []byte {
	at, height := len(dst), r.atlas.Height
	dst = slices.Grow(dst, cw*r.ch)[:at+cw*r.ch]
	r.row = slices.Grow(r.row[:0], cw)[:cw]
	mask, area := dst[at:], width*height
	for y := range r.ch {
		clear(r.row)
		for sy := y * height / r.ch; sy*r.ch < (y+1)*height; sy++ {
			tall := min((y+1)*height, (sy+1)*r.ch) - max(y*height, sy*r.ch)
			for sx, level := range r.glyph[sy*width:][:width] {
				if level == 0 {
					continue
				}
				for x := sx * cw / width; x*width < (sx+1)*cw; x++ {
					r.row[x] += int(level) * tall * (min((x+1)*width, (sx+1)*cw) - max(x*width, sx*cw))
				}
			}
		}
		for x, covered := range r.row {
			mask[y*cw+x] = byte((covered + area/2) / area)
		}
	}
	return dst
}

// The kinds of line over a cell: those its attributes ask for, an underline by the
// two bits of its shape and a strikethrough, and the cursor's, an underline and a
// bar; cursorBlock is no line, but the cell with its colors swapped
const (
	lineSingle = iota
	lineDouble
	lineCurly
	lineDotted
	lineStrike
	lineCursor
	lineBar
	lineKinds
	cursorBlock = lineKinds
)

// bar is a rectangle of a cell's pixels
type bar struct{ x, y, w, h int }

// line draws a kind of line in the color fore over the cell at the start of pix
func (r *Raster) line(pix []byte, stride, kind int, fore uint32) {
	if r.lines[kind] == nil {
		r.lines[kind] = lineBars(kind, r.cw, r.ch)
	}
	for _, b := range r.lines[kind] {
		for y := b.y; y < b.y+b.h; y++ {
			for row := pix[y*stride+b.x*4:][:b.w*4]; len(row) >= 4; row = row[4:] {
				binary.LittleEndian.PutUint32(row, fore)
			}
		}
	}
}

// lineBars is a kind of line in a cell of w by h pixels, on whole ones, joining the
// next cell's: README.md gives the rule, and web/page.js draws by it too. An
// underline lies in the rows under the letters, a wave one period to a cell; the
// cursor's lines are an eighth of the cell, at its foot and down its left edge.
func lineBars(kind, w, h int) (bars []bar) {
	thick, under := max(1, (h+8)/16), max(2, h/5)
	thin, y := max(1, under/3), h-under+(under-thick+1)/2
	add := func(x, y, wide, tall int) { // what of it lies in the cell, which a tiny one cuts
		if top, foot := max(y, 0), min(y+tall, h); top < foot {
			bars = append(bars, bar{x, top, wide, foot - top})
		}
	}
	switch kind {
	case lineSingle:
		add(0, y, w, thick)
	case lineDouble:
		top := h - max(under, 3*thin)
		add(0, top, w, thin)
		add(0, top+2*thin, w, thin)
	case lineCurly:
		// Down from the cell's edges to its middle and up again, two parabolas a side,
		// no steeper than keeps a column's bar touching the next one's
		for x, rise := 0, max(min(under-thin, w*thin/4), 1); x < w; x++ {
			off := max(2*x+1-w, w-2*x-1) // from the middle, of w
			fall := w*w - 2*off*off      // of the rise, in w*w
			if 2*off > w {
				fall = 2 * (w - off) * (w - off)
			}
			add(x, h-under+(2*rise*fall+w*w)/(2*w*w), 1, thin)
		}
	case lineDotted:
		for i, n := 0, max(1, w/(2*thick)); i < n; i++ {
			add(i*w/n, y, min(thick, w), thick)
		}
	case lineStrike:
		add(0, (h*11/10-thick)/2, w, thick)
	case lineCursor:
		foot := max(1, (h+4)/8)
		add(0, h-foot, w, foot)
	case lineBar:
		add(0, 0, max(1, (w+4)/8), h)
	}
	return bars
}

// Probe is a frame of every glyph the strike's font has in every face, the color
// rules and the styles the raster applies taken in turn, a pair in each, with the
// raster's pixels for it: the oracle a drawer is checked against, same frame, same
// pixels
type Probe struct {
	tex        *Texture
	cols, rows int
	cells      []terminal.Cell
}

// NewProbe lays the probe out cols cells wide
func NewProbe(tex *Texture, cols int) *Probe {
	styles := [...]terminal.Attr{0, terminal.AttrReverse, terminal.AttrDim, terminal.AttrUnderline,
		terminal.AttrFg256 | terminal.AttrBg256, terminal.AttrUnderlineDouble, terminal.AttrUnderlineCurly,
		terminal.AttrFgDefault | terminal.AttrBgDefault, terminal.AttrUnderlineDotted, terminal.AttrStrikethrough,
		terminal.AttrStrikethrough | terminal.AttrUnderlineCurly | terminal.AttrReverse}
	p := &Probe{tex: tex, cols: max(1, cols)}
	add := func(r rune, attrs terminal.Attr) {
		i := len(p.cells)
		p.cells = append(p.cells, terminal.Cell{
			Rune:  r,
			Fg:    color.RGB{R: uint8(i * 37), G: uint8(i * 91), B: uint8(255 - i)},
			Bg:    color.RGB{R: uint8(i * 13), G: 40, B: uint8(i * 7)},
			Attrs: attrs,
		})
	}
	for _, style := range styles {
		if len(p.cells)%p.cols == p.cols-1 { // its two halves in one row
			add(' ', style)
		}
		add('一', style|terminal.AttrWide)
		add(0, style|terminal.AttrSpacer)
	}
	for face, strike := range tex.faces {
		if strike == nil {
			continue
		}
		bold, italic := terminal.Attr(face&1)*terminal.AttrBold, terminal.Attr(face>>1)*terminal.AttrItalic
		// Blank, a wide rune on its own, which is U+FFFD, and one no strike holds come last
		for i, r := range append(strike.font.Runes(), ' ', '一', '\U000f0000') {
			add(r, styles[i%len(styles)]|bold|italic)
		}
	}
	p.rows = (len(p.cells) + p.cols - 1) / p.cols
	p.cells = append(p.cells, make([]terminal.Cell, p.cols*p.rows-len(p.cells))...)
	return p
}

// Cells is the probe's frame and its size, to Flush to a Surface
func (p *Probe) Cells() (cells []terminal.Cell, cols, rows int) { return p.cells, p.cols, p.rows }

// Frame is the probe as a whole cell frame, as the texture's Frame encodes one
func (p *Probe) Frame() []byte {
	return p.tex.Frame(nil, p.cells, p.cols, p.rows, nil)
}

// Pixels is the frame as Raster draws it, RGBA rows top first, but for a Fallback's
// glyphs, which no texture holds
func (p *Probe) Pixels() []byte {
	r := NewRaster(p.tex.atlas)
	r.fallback = [4][]Face{}
	r.Flush(p.cells, p.cols, p.rows)
	return r.Pix()
}
