package glyph

import (
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// Raster draws a cell grid into an RGBA framebuffer with a font at a size. It is a
// terminal.Surface: Flush takes a whole frame and draws the cells that changed
// since the last one.
type Raster struct {
	*glyphs
	cols, rows int
	pix        []byte           // RGBA, cols*cw by rows*ch
	stride     int              // the bytes from a row of pixels to the next
	given      bool             // pix is the caller's, by DrawIn
	prev       []terminal.Cell  // the frame drawn, so an unchanged cell is skipped
	under      []uint32         // its underlines' colors, as underlines has them
	next       []uint32         // the frame's being drawn, until it draws
	diff       []uint64         // the cells a frame changes from prev
	moved      Scroll           // the rows the last Flush moved
	runs       []Rows           // of rows it drew then, in room for as many as a frame can have
	renamed    map[rune]bool    // the clusters named since the last Flush
	lines      [lineKinds][]bar // each line in the cell, nil until drawn
	fg, bg     color.RGB        // the colors mix holds, the last cell's that had a glyph
	mix        [256]uint32      // a pixel of bg and fg at each level of coverage, indexed by a byte unchecked
	mixed      int              // the levels are mixed by so many, 0 for none but the ends
	bgra       bool             // a pixel's bytes are B, G, R, A
	cursor     terminal.Cursor  // drawn over its cells from the next Flush on
	over       overlay          // the cursor in the picture
}

// overlay is the cursor as a picture has it: over the cells from the first up to
// the second, none where they are one, as a kind of line or a block, in the first's ink
type overlay struct {
	from, to, kind int
	ink            color.RGB
}

// mark adds the cells, by cells further on, to those of n that m marks
func (o overlay) mark(m []uint64, by, n int) {
	for i := max(o.from+by, 0); i < min(o.to+by, n); i++ {
		m[i>>6] |= 1 << (i & 63)
	}
}

// NewRaster draws with a in a texture of its own, a cell a.Width by a.Height pixels
func NewRaster(a *Atlas) *Raster { return NewTexture(a).Raster() }

// SetBGRA lays each pixel out B, G, R, A from the next frame on, drawn whole, as a
// Windows bitmap is, so a copy to one converts nothing; false is R, G, B, A
func (r *Raster) SetBGRA(on bool) {
	if on != r.bgra {
		r.bgra, r.prev = on, r.prev[:0]
	}
}

// Cell is the pixels a cell is drawn at
func (r *Raster) Cell() (width, height int) { return r.atlas.Width, r.atlas.Height }

// ColorMode is truecolor: the raster paints RGB
func (r *Raster) ColorMode() terminal.ColorMode { return terminal.ColorModeTrueColor }

// SetCursor draws c over its cells from the next Flush on, whatever the frame: in
// its shape, a blinking one steady. It is no part of the frame's cells, and the
// cells it leaves are drawn again with those the frame changes.
func (r *Raster) SetCursor(c terminal.Cursor) { r.cursor = c }

// SetCluster has n draw runes, "" for none, from the next Flush on, which draws anew the
// cells that hold it: all of them where one face has them all, else the first alone
func (r *Raster) SetCluster(n rune, runes string) {
	if r.renamed == nil {
		r.renamed = map[rune]bool{}
	}
	r.names.set(n, runes)
	r.renamed[n] = true
}

// Sync forgets the frame drawn, so the next one is drawn whole
func (r *Raster) Sync() {
	r.prev = r.prev[:0]
	r.forget()
}

// Pix is the framebuffer: RGBA rows of Bounds' width, top row first, BGRA once
// SetBGRA asked
func (r *Raster) Pix() []byte { return r.pix }

// DrawIn has the raster draw in pix from the next frame on, drawn whole: memory of the caller's,
// which Pix then is, a row of pixels every stride bytes and what lies between two left as it is.
// A frame it has no room for is dropped. Memory shared with who shows it is then copied by none.
func (r *Raster) DrawIn(pix []byte, stride int) {
	r.pix, r.stride, r.given, r.prev = pix, stride, true, r.prev[:0]
}

// Bounds is the framebuffer size in pixels
func (r *Raster) Bounds() (width, height int) { return r.cols * r.atlas.Width, r.rows * r.atlas.Height }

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
	r.moved, r.runs = Scroll{}, r.runs[:0]
	n := width * height
	if width < 0 || height < 0 || len(cells) < n {
		return
	}
	line := width * r.atlas.Width * 4
	if r.given && n > 0 && (line > r.stride || (height*r.atlas.Height-1)*r.stride+line > len(r.pix)) {
		return
	}
	if width != r.cols || height != r.rows {
		r.cols, r.rows = width, height
		if !r.given {
			r.pix, r.stride = make([]byte, n*r.size()*4), line
		}
		r.runs, r.prev = make([]Rows, 0, (height+1)/2), r.prev[:0]
	}
	cells = cells[:n]
	was, over := r.over, r.overlay(cells)
	r.over = over
	r.next = r.underlines(r.next, cells, extras)
	r.frame, r.width, r.swept, r.again = cells, width, false, true
	defer func() {
		clear(r.renamed)
		r.frame = nil
	}()
	if len(r.prev) != n {
		r.under, r.next = r.next, r.under
		for y := range height {
			for x := range width {
				r.draw(cells[y*width:(y+1)*width], x, y)
			}
		}
		r.drawCursor(cells)
		r.runs = append(r.runs, Rows{0, height})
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
				if k := len(r.runs) - 1; k >= 0 && r.runs[k].Last == y {
					r.runs[k].Last++
				} else {
					r.runs = append(r.runs, Rows{y, y + 1})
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
	ink, _ := r.cursor.Colors(cells[from], cells[from])
	switch r.cursor.Shape {
	case terminal.CursorUnderline, terminal.CursorUnderlineBlink:
		return overlay{from, to, lineCursor, ink}
	case terminal.CursorBar, terminal.CursorBarBlink:
		return overlay{from, to, lineBar, ink}
	case terminal.CursorHollow, terminal.CursorHollowBlink:
		return overlay{from, to, lineHollow, ink}
	}
	return overlay{from, to, cursorBlock, ink}
}

// drawCursor draws the cursor over its cells, which a row drawn may have drawn
// over: the same pixels again where it did not
func (r *Raster) drawCursor(cells []terminal.Cell) {
	for i := r.over.from; i < r.over.to; i++ {
		x, y := i%r.cols, i/r.cols
		ink, letter := r.cursor.Colors(cells[r.over.from], cells[i])
		if r.over.kind == cursorBlock {
			r.paint(cells[y*r.cols:(y+1)*r.cols], x, y, letter, ink)
			continue
		}
		if r.bgra {
			ink.R, ink.B = ink.B, ink.R
		}
		stride, kind := r.stride, r.over.kind
		if kind == lineHollow && r.over.to-r.over.from == 2 {
			kind += 1 + i - r.over.from // a half of it
		}
		r.line(r.pix[y*r.atlas.Height*stride+x*r.atlas.Width*4:], stride, kind, pixel(ink))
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
func (r *Raster) Changed() (moved Scroll, drawn []Rows) { return r.moved, r.runs }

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
			line := r.atlas.Height * r.stride
			copy(r.pix[run.First*line:min(run.Last*line, len(r.pix))], r.pix[(run.First+by)*line:])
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
// little-endian words cols and rows, then Pix, its own. It draws the cells that differ
// from its own last frame, every one for a nil changed.
func (r *Raster) Frame(dst []byte, cells []terminal.Cell, cols, rows int, changed []uint64) []byte {
	if changed == nil {
		r.Sync()
	}
	r.Flush(cells, cols, rows)
	return append(appendWords(dst, uint32(cols), uint32(rows)), r.pix...)
}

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
	w, h := r.atlas.Width, r.atlas.Height
	stride := r.stride
	pix := r.pix[y*h*stride+x*w*4:]
	fore, back := pixel(fg), pixel(bg)
	slot := r.look(ch, attrs)
	mask, ink := r.mask, inked{0, h, 1}
	switch {
	case slot >= 0:
		mask, ink = r.kept[slot*w*h:], r.inks[slot]
	case slot != loose:
		ink = inked{}
	}
	if fg != r.fg || bg != r.bg || r.mix[shades] == 0 { // other colors, or none mixed yet: a mix has alpha
		r.fg, r.bg, r.mixed = fg, bg, 0
		r.mix[0], r.mix[shades] = back, fore
	}
	if ink.step > 0 && (r.mixed == 0 || r.mixed > ink.step) {
		r.blend(ink.step)
	}
	stamp(pix, mask, &r.mix, w, h, stride, ink)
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

// blend mixes every step-th level between a clear pixel and a covered one: the channels side by
// side in one word, each times shades and a half added so the shift rounds. No channel's sum
// passes its room nor falls below 0, so a borrow within the step is made up in the sum.
func (r *Raster) blend(step int) {
	lanes := func(c color.RGB) uint64 { return uint64(c.R) | uint64(c.B)<<16 | uint64(c.G)<<40 }
	back := lanes(r.bg)
	sum, by := back*shades+shades/2*(1|1<<16|1<<40), (lanes(r.fg)-back)*uint64(step)
	for level := step; level < shades; level += step { // the ends are mixed
		sum += by
		mixed := sum / shades
		r.mix[uint8(level)] = uint32(mixed&0xff00ff) | uint32(mixed>>32)&0xff00 | 0xff<<24
	}
	r.mixed = step
}

// stamp writes a cell of w by h pixels at the start of pix, its rows stride bytes apart, from
// the levels of mask: four pixels at a time, the rows without ink and those the glyph leaves
// clear with no look at their levels, as most of a glyph's are
func stamp(pix, mask []byte, mix *[256]uint32, w, h, stride int, ink inked) {
	var ground [32]byte
	back := uint64(mix[0]) | uint64(mix[0])<<32
	for i := 0; i < len(ground); i += 8 {
		binary.LittleEndian.PutUint64(ground[i:], back)
	}
	for y := range h {
		row := pix[y*stride:][:4*w]
		if y < ink.top || y >= ink.foot {
			for ; len(row) >= 32; row = row[32:] {
				*(*[32]byte)(row) = ground
			}
			if len(row) >= 16 {
				*(*[16]byte)(row) = [16]byte(ground[:16])
				row = row[16:]
			}
			if len(row) >= 8 {
				binary.LittleEndian.PutUint64(row, back)
				row = row[8:]
			}
			if len(row) >= 4 {
				binary.LittleEndian.PutUint32(row, mix[0])
			}
			continue
		}
		levels := mask[y*w:][:w]
		for ; len(levels) >= 4 && len(row) >= 16; levels, row = levels[4:], row[16:] {
			if four := binary.LittleEndian.Uint32(levels); four == 0 {
				*(*[16]byte)(row) = [16]byte(ground[:16])
			} else {
				binary.LittleEndian.PutUint64(row, uint64(mix[uint8(four)])|uint64(mix[uint8(four>>8)])<<32)
				binary.LittleEndian.PutUint64(row[8:], uint64(mix[uint8(four>>16)])|uint64(mix[four>>24])<<32)
			}
		}
		if len(levels) >= 2 && len(row) >= 8 {
			binary.LittleEndian.PutUint64(row, uint64(mix[levels[0]])|uint64(mix[levels[1]])<<32)
			levels, row = levels[2:], row[8:]
		}
		if len(levels) > 0 && len(row) >= 4 {
			binary.LittleEndian.PutUint32(row, mix[levels[0]])
		}
	}
}

// The kinds of line over a cell: those its attributes ask for, an underline by the
// two bits of its shape and a strikethrough, and the cursor's, an underline, a bar and
// the hollow block, whole or a pair's left or right half of it; cursorBlock is no line,
// but the cell on a ground of the cursor's
const (
	lineSingle = iota
	lineDouble
	lineCurly
	lineDotted
	lineStrike
	lineCursor
	lineBar
	lineHollow
	lineHollowLeft
	lineHollowRight
	lineKinds
	cursorBlock = lineKinds
)

// bar is a rectangle of a cell's pixels
type bar struct{ x, y, w, h int }

// line draws a kind of line in the color fore over the cell at the start of pix
func (r *Raster) line(pix []byte, stride, kind int, fore uint32) {
	if r.lines[kind] == nil {
		r.lines[kind] = lineBars(kind, r.atlas.Width, r.atlas.Height)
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
// cursor's lines are an eighth of the cell, at its foot and down its left edge, but
// around it as thick as an underline.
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
	case lineHollow, lineHollowLeft, lineHollowRight:
		add(0, 0, w, thick)
		add(0, h-thick, w, thick)
		if kind != lineHollowRight {
			add(0, 0, min(thick, w), h)
		}
		if kind != lineHollowLeft {
			add(max(w-thick, 0), 0, min(thick, w), h)
		}
	}
	return bars
}

// Probe is a frame of every glyph the texture's font has in every face, the color
// rules and the styles the raster applies taken in turn, a pair in each and a rune
// the font lacks, with the raster's pixels for it: the oracle a drawer is checked against,
// same frame, same pixels
type Probe struct {
	tex        *Texture
	cols, rows int
	cells      []terminal.Cell
}

// NewProbe lays the probe out cols cells wide, and has tex make the slots its frame names, so
// a drawer that holds its Bytes from here on holds them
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
	for face, own := range tex.faces {
		if own == nil && tex.as[face] != face { // drawn as the regular is
			continue
		}
		bold, italic := terminal.Attr(face&1)*terminal.AttrBold, terminal.Attr(face>>1)*terminal.AttrItalic
		for _, style := range styles {
			if len(p.cells)%p.cols == p.cols-1 { // its two halves in one row
				add(' ', style)
			}
			add('一', style|bold|italic|terminal.AttrWide)
			add(0, style|bold|italic|terminal.AttrSpacer)
		}
		// Blank, a wide rune on its own, which is U+FFFD, and one the font lacks come last
		var runes []rune
		if own != nil {
			runes = own.font.Runes()
		}
		for i, r := range append(runes, ' ', '一', '\U000f0000') {
			add(r, styles[i%len(styles)]|bold|italic)
		}
	}
	p.rows = (len(p.cells) + p.cols - 1) / p.cols
	p.cells = append(p.cells, make([]terminal.Cell, p.cols*p.rows-len(p.cells))...)
	p.Frame()
	return p
}

// Cells is the probe's frame and its size, to Flush to a Surface
func (p *Probe) Cells() (cells []terminal.Cell, cols, rows int) { return p.cells, p.cols, p.rows }

// Frame is the probe as a whole cell frame, as the texture's Frame encodes one
func (p *Probe) Frame() []byte {
	return p.tex.Frame(nil, p.cells, p.cols, p.rows, nil)
}

// Pixels is the frame as Raster draws it, RGBA rows top first
func (p *Probe) Pixels() []byte {
	r := NewRaster(p.tex.atlas)
	r.Flush(p.cells, p.cols, p.rows)
	return r.Pix()
}
