package terminal

import (
	"encoding/binary"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/lixenwraith/color"
)

// FrameEncoder appends to dst a frame of cols by rows cells as its drawer reads
// one: the cells changed marks, as ChangedCells does, or every cell for a nil
// changed. Frames draws the cursor over a frame laid out as CellFrame lays one
// out; in any other the encoder draws it, as a glyph.Raster does.
type FrameEncoder func(dst []byte, cells []Cell, cols, rows int, changed []uint64) []byte

// Frames hands the frames a Surface receives to a drawer in another runtime, a Java
// view's thread or a browser page: Flush keeps the newest, Take encodes the cells
// changed since the frame the drawer holds, and Blocked is how long the oldest frame
// not taken has waited. Any goroutine may call any method.
type Frames struct {
	mu     sync.Mutex
	encode FrameEncoder
	next   []Cell    // the newest frame flushed
	fw, fh int       // its size
	shown  []Cell    // the frame the drawer holds
	fresh  bool      // next is not taken yet
	whole  bool      // the next take is every cell
	since  time.Time // when the oldest frame not taken was flushed
	out    []byte    // the encoded frame, reused between takes
	diff   []uint64  // the cells next changes from shown, as ChangedCells marks them
	cursor Cursor    // drawn in each frame taken
	over   overlay   // the cursor in the frame the drawer holds
}

// overlay is the cursor as a frame has it: over the cells from the first up to the
// second, none where they are one, in a steady shape
type overlay struct {
	from, to int
	shape    CursorShape
}

// mark adds the cells to those m marks
func (o overlay) mark(m []uint64) {
	for i := o.from; i < o.to; i++ {
		m[i>>6] |= 1 << (i & 63)
	}
}

// The cursor's lines in a CellFrame's record, over its foreground, in bits of the
// attributes that CellColors leaves clear
const cursorUnderline, cursorBar = 0x40 << 24, 0x80 << 24

// draw puts the cursor over its cells in frame, where that is a CellFrame's and
// holds their records: a block swaps a record's colors, a line is a bit of it
func (o overlay) draw(frame []byte) {
	const colors = 0xffffff
	le := binary.LittleEndian
	n := (len(frame) - 12) / 16
	if n < 1 || int64(le.Uint32(frame[8:]))*16+12 != int64(len(frame)) {
		return
	}
	record := func(k int) []byte { return frame[12+16*k:][:16] }
	k := sort.Search(n, func(k int) bool { return int(le.Uint32(record(k))) >= o.from })
	for ; k < n && int(le.Uint32(record(k))) < o.to; k++ {
		rec := record(k)
		fg, bg := le.Uint32(rec[8:]), le.Uint32(rec[12:])
		switch o.shape {
		case CursorBlock:
			fg, bg = fg&^colors|bg&colors, bg&^colors|fg&colors
		case CursorUnderline:
			fg |= cursorUnderline
		case CursorBar:
			fg |= cursorBar
		}
		le.PutUint32(rec[8:], fg)
		le.PutUint32(rec[12:], bg)
	}
}

// NewFrames takes frames for a drawer that reads them as encode writes them, nil
// for RuneFrame
func NewFrames(encode FrameEncoder) *Frames { return &Frames{encode: encode} }

// SetEncoder is for a drawer whose glyphs changed, which voids the frame it holds:
// the newest frame is its to take again, every cell as encode writes it
func (f *Frames) SetEncoder(encode FrameEncoder) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.encode, f.whole = encode, true
	if len(f.shown) > 0 && !f.fresh {
		f.fresh, f.since = true, time.Now()
	}
}

// ColorMode is truecolor: a drawer paints RGB
func (f *Frames) ColorMode() ColorMode { return ColorModeTrueColor }

// Flush keeps a frame of width by height cells as the newest, replacing one not yet
// taken; a frame short of its own size is dropped, as a terminal drops one
func (f *Frames) Flush(cells []Cell, width, height int) {
	n := width * height
	if width < 0 || height < 0 || len(cells) < n {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if width != f.fw || height != f.fh {
		f.fw, f.fh, f.whole = width, height, true
	}
	f.next = append(f.next[:0], cells[:n]...)
	if !f.fresh {
		f.fresh, f.since = true, time.Now()
	}
}

// SetCursor draws c in the frames taken from the next on, the newest frame taken
// again for it
func (f *Frames) SetCursor(c Cursor) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c != f.cursor && !f.fresh {
		f.fresh, f.since = true, time.Now()
	}
	f.cursor = c
}

// Sync makes the next take every cell
func (f *Frames) Sync() {
	f.mu.Lock()
	f.whole = true
	f.mu.Unlock()
}

// Blocked is how long the oldest frame the drawer has not taken has waited
func (f *Frames) Blocked() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.since.IsZero() {
		return 0
	}
	return time.Since(f.since)
}

// Take encodes the newest frame for the drawer, valid until the next take: every
// cell after a resize, a Sync or a SetEncoder, and nil when no cell changed since
// the frame the drawer holds, nor the cursor over them
func (f *Frames) Take() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.fresh {
		return nil
	}
	whole := f.whole || len(f.shown) != len(f.next)
	f.fresh, f.whole, f.since = false, false, time.Time{}
	over := overlay{shape: f.cursor.Shape.steady()}
	if over.from, over.to = f.cursor.Over(f.next, f.fw, f.fh); over.from == over.to {
		over = overlay{}
	}
	var changed []uint64
	if !whole {
		f.diff = ChangedCells(f.diff, f.next, f.shown)
		if over != f.over {
			f.over.mark(f.diff)
			over.mark(f.diff)
		}
		if !slices.ContainsFunc(f.diff, func(w uint64) bool { return w != 0 }) {
			return nil
		}
		changed = f.diff
	}
	encode := f.encode
	if encode == nil {
		encode = RuneFrame
	}
	f.out = encode(f.out[:0], f.next, f.fw, f.fh, changed)
	over.draw(f.out)
	f.shown, f.over = append(f.shown[:0], f.next...), over
	return f.out
}

// CellFrame appends a frame as little-endian 32-bit words: cols, rows and the count
// of records, then a record for each cell changed marks and a pair's other half, or
// for every cell when changed is nil: its index, the id of the glyph CellGlyph gives
// it (a drawer's name for it), and its foreground and background as RGB, under the
// low byte of its attributes and the high one
func CellFrame(dst []byte, cells []Cell, cols, rows int, changed []uint64, id func(rune, Attr) uint32) []byte {
	at, n := len(dst), len(cells)
	dst = appendWords(dst, uint32(cols), uint32(rows), 0)
	if changed == nil {
		dst = appendCells(dst, cells, cols, 0, 0, n, id)
	} else {
		n = min(n, len(changed)<<6)
		row := 0 // the first cell of the row a run starts in
		for i := nextSet(changed, 0, n); i < n; {
			end := nextClear(changed, i, n)
			for row+cols <= i {
				row += cols
			}
			// A run's ends alone can cut a pair, whose other half then draws otherwise too
			if i > row && cells[i-1].Attrs&(AttrWide|AttrSpacer) == AttrWide {
				i--
			}
			if end < n && cells[end].Attrs&AttrSpacer != 0 && end%cols > 0 {
				end++
			}
			dst = appendCells(dst, cells, cols, row, i, end, id)
			i = nextSet(changed, end, n)
		}
	}
	binary.LittleEndian.PutUint32(dst[at+8:], uint32((len(dst)-at-12)/16))
	return dst
}

// RuneFrame is a CellFrame whose ids are the runes a Terminal's Flush would draw,
// for a drawer that keeps glyphs of its own
func RuneFrame(dst []byte, cells []Cell, cols, rows int, changed []uint64) []byte {
	return CellFrame(dst, cells, cols, rows, changed, func(r rune, _ Attr) uint32 { return uint32(r) })
}

// appendCells appends the records of the cells from i up to end, the row of i
// starting at cell first
func appendCells(dst []byte, cells []Cell, cols, first, i, end int, id func(rune, Attr) uint32) []byte {
	row := cells[first:min(first+cols, len(cells))]
	for x := i - first; i < end; i, x = i+1, x+1 {
		if x == cols {
			x, row = 0, cells[i:i+cols]
		}
		fg, bg := CellColors(row[x])
		r, attrs := CellGlyph(row, x)
		dst = binary.LittleEndian.AppendUint64(dst, uint64(id(r, attrs))<<32|uint64(uint32(i)))
		dst = binary.LittleEndian.AppendUint64(dst, uint64(attrs>>8)<<56|uint64(rgb(bg))<<32|uint64(attrs&0xff)<<24|uint64(rgb(fg)))
	}
	return dst
}

func rgb(c color.RGB) uint32 { return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B) }

func appendWords(dst []byte, words ...uint32) []byte {
	for _, w := range words {
		dst = binary.LittleEndian.AppendUint32(dst, w)
	}
	return dst
}

// Default colors for a cell that asks for the terminal's own
var (
	defaultFg = color.RGB{R: 0xc0, G: 0xc0, B: 0xc0}
	defaultBg = color.RGB{}
)

// CellGlyph is the rune a drawer draws in cell x of a row, and the attributes it
// draws it with: the cell's styles but the two CellColors resolves. A pair is its
// wide rune in both cells, the left half under AttrWide and the right one under
// AttrSpacer; any other cell is what CellRune gives it, one column under neither.
func CellGlyph(row []Cell, x int) (rune, Attr) {
	c := &row[x]
	attrs := c.Attrs & drawnAttrs
	switch {
	case c.Attrs&(AttrWide|AttrSpacer) == 0:
	case pairs(row, x):
		return c.Rune, attrs | AttrWide
	case x > 0 && pairs(row, x-1):
		return row[x-1].Rune, attrs | AttrSpacer
	}
	return CellRune(c.Rune), attrs
}

// drawnAttrs are the styles left to a drawer; the hosts here draw a blink steady
const drawnAttrs = AttrStyle &^ (AttrDim | AttrReverse)

// CellColors is a cell's foreground and background as a drawer paints them: reverse
// swaps the two and dim halves the foreground, and the other styles are CellGlyph's
func CellColors(c Cell) (fg, bg color.RGB) {
	fg, bg = cellColor(c.Fg, c.Attrs&AttrFg256 != 0, c.Attrs&AttrFgDefault != 0, defaultFg),
		cellColor(c.Bg, c.Attrs&AttrBg256 != 0, c.Attrs&AttrBgDefault != 0, defaultBg)
	if c.Attrs&AttrReverse != 0 {
		fg, bg = bg, fg
	}
	if c.Attrs&AttrDim != 0 {
		fg = color.Scale(fg, 0.5)
	}
	return fg, bg
}

// cellColor resolves one channel: the terminal's own, a palette index held in R,
// or the RGB as sent
func cellColor(c color.RGB, palette, own bool, def color.RGB) color.RGB {
	switch {
	case own:
		return def
	case palette:
		return color.Xterm256(c.R)
	}
	return c
}
