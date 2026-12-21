package glyph

import (
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// Raster draws a cell grid into an RGBA framebuffer with a strike. It is a
// terminal.Surface: Flush takes a whole frame and draws the cells that changed
// since the last one.
type Raster struct {
	atlas      *Atlas
	cols, rows int
	pix        []byte          // RGBA, cols*cw by rows*ch
	prev       []terminal.Cell // the frame drawn, so an unchanged cell is skipped
	diff       []uint64        // the cells a frame changes from prev
	moved      Scroll          // the rows the last Flush moved
	drawn      []Rows          // the runs of rows it drew then, in room for as many as a frame can have
	cw, ch     int             // a cell's pixels: the strike's own until SetCell names others
	masks      []byte          // the glyphs drawn so far, each's coverage of the cell, cw*ch bytes
	placed     []int32         // by glyph, 1 past where masks holds it: 0 until drawn, -1 when blank
	fg, bg     color.RGB       // the colors mix holds, the last cell's that mixed any
	mix        [256]uint32     // a pixel of bg and fg at each level of coverage, indexed by a byte unchecked
	bgra       bool            // a pixel's bytes are B, G, R, A
}

// NewRaster draws with a at its own size, a cell a.Width by a.Height pixels
func NewRaster(a *Atlas) *Raster {
	return &Raster{atlas: a, cw: a.Width, ch: a.Height, placed: make([]int32, a.font.Len())}
}

// SetCell draws a cell width by height pixels from the next frame on, drawn whole.
// Each glyph is scaled once to its coverage of the cell, a pixel taking the share
// of its area the glyph's set pixels lie over: the strike's own size is its pixels,
// a whole multiple exact blocks, and a stem keeps one weight wherever it falls. The
// glyphs scaled for the size before are dropped.
func (r *Raster) SetCell(width, height int) {
	if width, height = max(width, 1), max(height, 1); width == r.cw && height == r.ch {
		return
	}
	r.cw, r.ch, r.masks = width, height, r.masks[:0]
	clear(r.placed)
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

// Sync forgets the frame drawn, so the next one is drawn whole
func (r *Raster) Sync() { r.prev = r.prev[:0] }

// Pix is the framebuffer: RGBA rows of Bounds' width, top row first, BGRA once
// SetBGRA asked
func (r *Raster) Pix() []byte { return r.pix }

// Bounds is the framebuffer size in pixels
func (r *Raster) Bounds() (width, height int) { return r.cols * r.cw, r.rows * r.ch }

// Flush draws a frame of width by height cells, row-major; a frame short of its
// own size is dropped, as a terminal drops one
func (r *Raster) Flush(cells []terminal.Cell, width, height int) {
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
	if len(r.prev) != n {
		for i, c := range cells {
			r.draw(i%width, i/width, c)
		}
		r.drawn = append(r.drawn, Rows{0, height})
		r.prev = append(r.prev[:0], cells...)
		return
	}
	r.diff = terminal.ChangedCells(r.diff, cells, r.prev)
	i := nextSet(r.diff, 0)
	if i >= n {
		return
	}
	if r.scroll(cells, i/width) {
		r.diff = terminal.ChangedCells(r.diff, cells, r.prev)
	}
	y, end := 0, 0 // the row being drawn, and the cell past it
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
				copy(r.prev[y*width:end], cells[y*width:end])
			}
			r.draw(i-y*width, y, cells[i])
		}
	}
}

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
	// from reports whether row y is the last frame's row by below it
	from := func(y, by int) bool {
		p := y + by
		if p < top || p >= foot || left == 0 {
			return false
		}
		left--
		return slices.Equal(cells[y*w:(y+1)*w], r.prev[p*w:(p+1)*w])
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

// draw paints one cell: each pixel the cell's two colors mixed by the coverage of
// the glyph a terminal's cell draws, the background alone where the font has no
// glyph or a blank one
func (r *Raster) draw(cx, cy int, c terminal.Cell) {
	fg, bg := terminal.CellColors(c)
	if r.bgra { // written as R, G, B from here, which lays them out B, G, R
		fg.R, fg.B, bg.R, bg.B = fg.B, fg.R, bg.B, bg.R
	}
	var mask []byte
	if i, ok := r.atlas.font.index(terminal.CellRune(c.Rune)); ok {
		place := r.placed[i]
		if place == 0 {
			place = r.cover(i)
		}
		if place > 0 {
			mask = r.masks[place-1:][:r.cw*r.ch]
		}
	}
	stride := r.cols * r.cw * 4
	at := cy*r.ch*stride + cx*r.cw*4
	if mask == nil {
		top := r.pix[at:][:r.cw*4]
		back := uint32(bg.R) | uint32(bg.G)<<8 | uint32(bg.B)<<16 | 0xff<<24
		for x := 0; x < len(top); x += 4 {
			binary.LittleEndian.PutUint32(top[x:], back)
		}
		for y := 1; y < r.ch; y++ {
			copy(r.pix[at+y*stride:], top)
		}
		return
	}
	if fg != r.fg || bg != r.bg || r.mix[shades] == 0 { // other colors, or none mixed yet: a mix has alpha
		r.fg, r.bg = fg, bg
		// Each channel times shades, a half added so the shift rounds
		red, green, blue := shades*int32(bg.R)+shades/2, shades*int32(bg.G)+shades/2, shades*int32(bg.B)+shades/2
		for level := range r.mix[:shades+1] {
			r.mix[level] = uint32(red)/shades | uint32(green)/shades<<8 | uint32(blue)/shades<<16 | 0xff<<24
			red, green, blue = red+int32(fg.R)-int32(bg.R), green+int32(fg.G)-int32(bg.G), blue+int32(fg.B)-int32(bg.B)
		}
	}
	mix := &r.mix
	for ; len(mask) > 0; at += stride {
		row := r.pix[at:][:r.cw*4]
		for x := 0; x+4 <= len(row); x += 4 {
			binary.LittleEndian.PutUint32(row[x:x+4], mix[mask[x/4]])
		}
		mask = mask[r.cw:]
	}
}

// cover adds glyph i's coverage of each of the cell's pixels, in shades, to masks
// and returns where it placed it, -1 for a blank glyph. The strike's pixels are
// squares stretched over the cell; lengths are whole numbers in units a strike's
// pixel is r.cw or r.ch of and a cell's pixel a.Width or a.Height.
func (r *Raster) cover(i int) int32 {
	a := r.atlas
	glyph := a.glyph(i)
	var set byte
	for _, b := range glyph {
		set |= b
	}
	if set == 0 {
		r.placed[i] = -1
		return -1
	}
	at := len(r.masks)
	r.masks = slices.Grow(r.masks, r.cw*r.ch)[:at+r.cw*r.ch]
	mask, row, area := r.masks[at:], make([]int, r.cw), a.Width*a.Height
	for y := range r.ch {
		clear(row)
		for sy := y * a.Height / r.ch; sy*r.ch < (y+1)*a.Height; sy++ {
			tall, bits := min((y+1)*a.Height, (sy+1)*r.ch)-max(y*a.Height, sy*r.ch), a.bits(glyph, sy)
			for x := range row {
				for sx := x * a.Width / r.cw; sx*r.cw < (x+1)*a.Width; sx++ {
					if bits&(1<<(31-sx)) != 0 {
						row[x] += tall * (min((x+1)*a.Width, (sx+1)*r.cw) - max(x*a.Width, sx*r.cw))
					}
				}
			}
		}
		for x, covered := range row {
			mask[y*r.cw+x] = byte((covered*shades + area/2) / area)
		}
	}
	r.placed[i] = int32(at + 1)
	return r.placed[i]
}

// Probe is a frame of every glyph in the font, the color rules the raster applies
// taken in turn, with the raster's pixels for it: the oracle a drawer is checked
// against, same frame, same pixels
type Probe struct {
	tex        *Texture
	cols, rows int
	cells      []terminal.Cell
}

// NewProbe lays the probe out cols cells wide
func NewProbe(tex *Texture, cols int) *Probe {
	attrs := [...]terminal.Attr{0, terminal.AttrReverse, terminal.AttrDim,
		terminal.AttrFg256 | terminal.AttrBg256, terminal.AttrFgDefault | terminal.AttrBgDefault}
	runes := append(tex.atlas.font.Runes(), ' ', '一') // blank, and a wide rune: U+FFFD's glyph, if any
	p := &Probe{tex: tex, cols: max(1, cols)}
	p.rows = (len(runes) + p.cols - 1) / p.cols
	p.cells = make([]terminal.Cell, p.cols*p.rows)
	for i, r := range runes {
		p.cells[i] = terminal.Cell{
			Rune:  r,
			Fg:    color.RGB{R: uint8(i * 37), G: uint8(i * 91), B: uint8(255 - i)},
			Bg:    color.RGB{R: uint8(i * 13), G: 40, B: uint8(i * 7)},
			Attrs: attrs[i%len(attrs)],
		}
	}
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
