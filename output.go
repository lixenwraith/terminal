package terminal

import (
	"math/bits"
	"runtime"
	"slices"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal/internal/sixteen"
)

// outputBuffer renders double-buffered terminal output with diffing. It only
// encodes: what an operation renders collects in buf, and termImpl hands it to
// the goroutine that writes it.
type outputBuffer struct {
	front     []Cell
	width     int
	height    int
	colorMode ColorMode
	buf       []byte

	cursorX     int
	cursorY     int
	cursorValid bool
	cursor      Cursor      // the caller's, where a frame ends while it is shown
	cursorShown bool        // the terminal shows it
	cursorShape CursorShape // the shape the terminal has it in
	cursorColor uint32      // and the color, as Cursor.color has it
	clearNext   bool        // the next frame clears the screen first, inside its synchronized update
	rep         bool        // the terminal repeats the last character (REP), as Init's probe found

	diff []uint64 // a row's cells to draw, as ChangedCells marks them
	rows []uint8  // what each row of the front holds past a rune a column: rowWide and the bits beside it

	// The rows the screen is not known to show the front's cells in, from the
	// first up to the second: a new size's, and those a scroll brought in
	unknown [2]int
	care    [2]int // the rows rowDiff looks at past their cells, those unknown among them
	limit   int    // the column a span draws up to

	// Style state for coalescing, the pen, and lastKey, the styleKey of a cell
	// in the pen's style: such a cell needs no SGR
	lastFg    color.RGB
	lastBg    color.RGB
	lastAttr  Attr
	lastKey   uint64
	lastValid bool

	extras [][]Extra // the plane of the frame being drawn, nil for none
	plane  []Extra   // the front's, width a row, of the rows rowExtra marks
	planed bool      // one of them does
	drawn  uint8     // rowExtra and rowLink as the row being drawn has them
	link   uint32    // the link open, and the underline's color set: a row ends with neither
	under  Extra
	names

	inks []Cell // the row being drawn, as 16 colors show it
}

// writerAdapter adapts Backend to io.Writer
type writerAdapter struct {
	b Backend
}

func (wa writerAdapter) Write(p []byte) (int, error) {
	err := wa.b.Write(p)
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func newOutputBuffer(colorMode ColorMode) *outputBuffer {
	return &outputBuffer{colorMode: colorMode}
}

func (o *outputBuffer) resize(width, height int) {
	size := width * height
	if cap(o.front) < size {
		o.front = make([]Cell, size)
	} else {
		o.front = o.front[:size]
	}
	if len(o.rows) < height {
		o.rows = make([]uint8, height)
	}
	clear(o.rows)
	o.width = width
	o.height = height
	o.limit = width
	o.unknown = [2]int{0, height}
	o.settled()
	o.lastValid = false
	o.cursorValid = false
}

// Cell has no padding: it is the three words cellWords and the ChangedCells
// kernels read, and the assertion fails to compile should that change
var _ [0]struct{} = [unsafe.Sizeof(Cell{}) - unsafe.Sizeof(rune(0)) - 2*unsafe.Sizeof(color.RGB{}) - unsafe.Sizeof(Attr(0))]struct{}{}

// cellWords is cells as the three words each holds, the rune, then its colors
// and attributes: two cells compare in one branch, and two styles in one compare
func cellWords(c []Cell) []uint32 {
	return unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(c))), 3*len(c))
}

// styleKey is cell i's colors and attributes, of cellWords, as one word
func styleKey(w []uint32, i int) uint64 {
	w = w[3*i+1 : 3*i+3]
	return uint64(w[0]) | uint64(w[1])<<32
}

// ChangedCells returns, in dst's storage, a bit for each cell where a and b
// differ: bit i&63 of word i>>6 for cell i of the first min(len(a), len(b)),
// the bits past them clear. A frame's changed cells are the bits set against
// the frame before; built with GOEXPERIMENT=simd, cells compare as vectors.
func ChangedCells(dst []uint64, a, b []Cell) []uint64 {
	n := min(len(a), len(b))
	words := (n + 63) >> 6
	if cap(dst) < words {
		dst = make([]uint64, words)
	}
	dst = dst[:words]
	changedBits(dst, cellWords(a[:n]), cellWords(b[:n]), n)
	return dst
}

// skipEqual is whether a block that one memcmp finds unchanged is skipped:
// everywhere but wasm, whose memcmp goes a byte at a time
const skipEqual = runtime.GOARCH != "wasm"

// changedWords sets m's words from w on as changedBits does, in plain Go: a
// block of 64 cells, then of 16, that one memcmp finds unchanged is skipped
func changedWords(m []uint64, a, b []uint32, n, w int) {
	for ; w < len(m); w++ {
		lo, hi := w<<6, min(w<<6+64, n)
		if skipEqual && hi-lo == 64 && *(*[192]uint32)(a[3*lo:]) == *(*[192]uint32)(b[3*lo:]) {
			m[w] = 0
			continue
		}
		var bits uint64
		s := lo
		for ; s+16 <= hi; s += 16 {
			if p, q := (*[48]uint32)(a[3*s:]), (*[48]uint32)(b[3*s:]); !skipEqual || *p != *q {
				bits |= uint64(cellBits16(p, q)) << (s - lo)
			}
		}
		for i := s; i < hi; i++ {
			p, q := a[3*i:3*i+3:3*i+3], b[3*i:3*i+3:3*i+3]
			d := (p[0] ^ q[0]) | (p[1] ^ q[1]) | (p[2] ^ q[2])
			bits |= uint64((d|-d)>>31) << (i - lo)
		}
		m[w] = bits
	}
}

// cellBits16 is a bit for each of 16 cells, as cellWords, that differs
func cellBits16(p, q *[48]uint32) uint16 {
	var bits uint16
	for i := range 16 {
		d := (p[3*i] ^ q[3*i]) | (p[3*i+1] ^ q[3*i+1]) | (p[3*i+2] ^ q[3*i+2])
		bits |= uint16((d|-d)>>31) << i
	}
	return bits
}

// nextSet is the first cell from p before end that m marks, end when none is
func nextSet(m []uint64, p, end int) int {
	for p < end {
		if w := m[p>>6] >> (p & 63); w != 0 {
			return min(p+bits.TrailingZeros64(w), end)
		}
		p = (p | 63) + 1
	}
	return end
}

// nextClear is the first cell from p before end that m leaves clear, end when
// none is
func nextClear(m []uint64, p, end int) int {
	for p < end {
		if w := ^m[p>>6] >> (p & 63); w != 0 {
			return min(p+bits.TrailingZeros64(w), end)
		}
		p = (p | 63) + 1
	}
	return end
}

// lastSet is one past the last cell m marks, 0 when it marks none
func lastSet(m []uint64) int {
	for k := len(m) - 1; k >= 0; k-- {
		if m[k] != 0 {
			return k<<6 + 64 - bits.LeadingZeros64(m[k])
		}
	}
	return 0
}

// lastBefore is one past the last cell before end that m marks, 0 when it marks none
func lastBefore(m []uint64, end int) int {
	k := (end - 1) >> 6
	if w := m[k] << (63 - (end-1)&63); w != 0 {
		return end - bits.LeadingZeros64(w)
	}
	return lastSet(m[:k])
}

// flush renders the back buffer into buf, diffing against front buffer
func (o *outputBuffer) flush(cells []Cell, width, height int) {
	if width != o.width || height != o.height {
		o.resize(width, height)
	}

	expectedSize := width * height
	if len(cells) < expectedSize {
		return
	}

	b := o.buf
	start := len(b)
	b = append(b, csiSyncBegin...)
	// A host that shows the cursor on its own (a console host repainting, a resize)
	// would show it where the last cell went: a hidden one is hidden again at each end
	if !o.cursor.Visible {
		b = append(b, csiCursorHide...)
	}
	body := len(b)
	// Inside the update, so a host that holds it never shows the screen blank
	tries := scrollTries
	if o.clearNext || o.unknown[1] > 0 || height < scrollRows {
		tries = 0
	}
	if o.clearNext {
		b = append(append(b, csiSGR0...), csiClear...)
		o.clearNext = false
		o.cleared(color.RGB{}, AttrBgDefault)
	}

	changed := 0
	for y := 0; y < height; y++ {
		// The row's changed cells as bits: those between the first and the last
		// are drawn, and the front buffer takes them as one run
		row, front := cells[y*width:(y+1)*width], o.front[y*width:(y+1)*width]
		o.rowDiff(row, front, y)
		x := nextSet(o.diff, 0, width)
		if x == width {
			continue
		}
		if tries > 0 {
			tries--
			var moved bool
			if b, moved, tries = o.scroll(b, cells, y, x, lastSet(o.diff)-1, changed, width, height, tries); moved {
				o.rowDiff(row, front, y)
				if x = nextSet(o.diff, 0, width); x == width {
					continue
				}
			}
		}
		changed++
		if o.rows[y] != 0 || o.colorMode == ColorMode16 {
			b = o.apart(b, row, front, y)
			continue
		}
		end := lastSet(o.diff)
		b = o.span(b, row, o.diff, x, end, y)
		copy(front[x:end], row[x:end])
	}
	if o.unknown = [2]int{}; o.care[1] != 0 {
		o.settled()
	}

	// A frame that changed no cell writes nothing, the reset and markers included,
	// but what its cursor changed
	if len(b) == body {
		b = o.appendCursor(b[:start])
	} else {
		b = append(b, csiSGR0...)
		if o.cursor.Visible {
			b = o.appendCursor(b)
		} else {
			// Home, so a terminal losing rows cuts the bottom ones rather than
			// scrolling the screen up to keep the cursor in view
			b, o.cursorShown = append(o.moveCursorTo(b, 0, 0), csiCursorHide...), false
		}
		b = append(b, csiSyncEnd...)
	}
	o.buf = b
	o.lastValid = false
}

// appendCursor brings the terminal's cursor to the caller's: hidden, or in its shape
// and color, at its cell, kept within the screen, and shown
func (o *outputBuffer) appendCursor(b []byte) []byte {
	c := &o.cursor
	if c.Visible {
		if shape := c.Shape.nested(); shape != o.cursorShape {
			b, o.cursorShape = appendCursorShape(b, shape), shape
		}
		if ink := c.color(); ink != o.cursorColor {
			b, o.cursorColor = appendCursorColor(b, ink), ink
		}
		b = o.moveCursorTo(b, max(min(c.X, o.width-1), 0), max(min(c.Y, o.height-1), 0))
	}
	if c.Visible != o.cursorShown {
		if o.cursorShown = c.Visible; c.Visible {
			b = append(b, csiCursorShow...)
		} else {
			b = append(b, csiCursorHide...)
		}
	}
	return b
}

// giveBack appends what leaves the screen to whoever had it before: the cursor
// shown, in the terminal's own shape and color where it took others, the main
// screen, auto-wrap on and no attribute
func (o *outputBuffer) giveBack() {
	b := o.buf
	if o.cursorShape != CursorDefault {
		b, o.cursorShape = appendCursorShape(b, CursorDefault), CursorDefault
	}
	if o.cursorColor != 0 {
		b, o.cursorColor = appendCursorColor(b, 0), 0
	}
	b = append(append(b, csiCursorShow...), csiAltScreenExit...)
	o.buf = append(append(b, csiAutoWrapOn...), csiSGR0...)
	o.cursorShown, o.cursorValid = true, false
}

// rowDiff marks in diff the cells of row y to draw: those that differ from the
// front's, in their extras too or in what those or their numbers stand for, and every
// cell where the screen is not known to show the front's
func (o *outputBuffer) rowDiff(row, front []Cell, y int) {
	o.diff = ChangedCells(o.diff, row, front)
	if y < o.care[0] || y >= o.care[1] {
		return
	}
	if y >= o.unknown[0] && y < o.unknown[1] {
		o.rows[y] = 0 // drawn whole, the row sets it again
		for i := range o.diff {
			o.diff[i] = ^uint64(0)
		}
		if n := len(row) & 63; n != 0 {
			o.diff[len(o.diff)-1] = 1<<n - 1
		}
	}
	o.markNamed(front, y)
	o.markExtras(y)
}

// widen marks the rest of each pair, of the front or of row, that a marked cell
// is half of: a terminal that writes one half of a pair erases the other, and a
// pair is drawn whole. A chain of pairs, the front's overlapping row's, is
// followed to its end either way.
func (o *outputBuffer) widen(row, front []Cell) {
	m, w := o.diff, len(row)
	pair := func(x int) bool { return pairs(front, x) || pairs(row, x) }
	for x := nextSet(m, 0, w); x+1 < w; x = nextSet(m, x+1, w) {
		if pair(x) {
			m[(x+1)>>6] |= 1 << ((x + 1) & 63)
		}
	}
	for y := nextSet(m, 1, w); y < w; y = nextSet(m, y+1, w) {
		for x := y - 1; x >= 0 && m[x>>6]>>(x&63)&1 == 0 && pair(x); x-- {
			m[x>>6] |= 1 << (x & 63)
		}
	}
}

// scrollRows is the fewest rows a scroll spans: a margin, its move and its reset
// cost some 20 bytes, about a short row's. A frame asks its first scrollTries
// changed rows whether rows moved from there.
const scrollRows, scrollTries = 5, 3

// scroll moves the front's rows as the frame moved them, 1 to 3 up or down, from top,
// a changed row not yet drawn, to the last changed, where half the rows changed (above
// those above top) and most from top on are the front's moved: a margin, line feeds at
// its foot or reverse indexes at its head, its reset, and the rows that came in unknown.
// Row top tells first whether any moved, by x0 and x1, the first and last it changed.
func (o *outputBuffer) scroll(b []byte, cells []Cell, top, x0, x1, above, w, h, tries int) ([]byte, bool, int) {
	up, down, f := 0, 0, o.front
	for k := 1; k <= 3 && top+k < h; k++ {
		at, from := top*w, (top+k)*w
		if up == 0 && cells[at+x0] == f[from+x0] && cells[at+x1] == f[from+x1] && o.frontRow(cells[at:at+w], top+k) {
			up = k
		}
		if down == 0 && cells[from+x0] == f[at+x0] && cells[from+x1] == f[at+x1] && o.frontRow(cells[from:from+w], top) {
			down = k
		}
	}
	if up == 0 && down == 0 {
		return b, false, tries
	}
	last, changed := top, above+1
	for y := top + 1; y < h && 2*(changed+h-y) >= h; y++ {
		if !o.frontRow(cells[y*w:(y+1)*w], y) {
			changed, last = changed+1, y
		}
	}
	span := last - top + 1
	if 2*changed < h || span < scrollRows {
		return b, false, 0
	}
	for _, k := range [...]int{up, -down} {
		// Up, row y shows the front's row y+k; down, row y-k its row y
		match := 0
		for y := top; k != 0 && y+max(k, -k) <= last; y++ {
			if k > 0 && o.frontRow(cells[y*w:(y+1)*w], y+k) || k < 0 && o.frontRow(cells[(y-k)*w:(y-k+1)*w], y) {
				match++
			}
		}
		if 2*match <= span {
			continue
		}
		b = append(appendInt(append(appendInt(append(b, csi...), top+1), ';'), last+1), 'r')
		n, from, to, in := k, top+k, top, last+1-k
		if k > 0 {
			b = appendCursorPos(b, 0, last)
			for range n {
				b = append(b, '\n')
			}
		} else {
			n, from, to, in = -k, top, top-k, top
			b = appendCursorPos(b, 0, top)
			for range n {
				b = append(b, csiReverseIndex...)
			}
		}
		copy(o.front[to*w:(to+span-n)*w], o.front[from*w:(from+span-n)*w])
		copy(o.rows[to:to+span-n], o.rows[from:from+span-n])
		if o.planed {
			copy(o.plane[to*w:(to+span-n)*w], o.plane[from*w:(from+span-n)*w])
		}
		o.unknown = [2]int{in, in + n}
		o.settle()
		o.cursorValid = false
		return append(b, csiMarginReset...), true, 0
	}
	return b, false, 0
}

// frontRow reports whether row is the front's row y, by its bytes
func (o *outputBuffer) frontRow(row []Cell, y int) bool {
	w := len(row)
	return string(cellBytes(row)) == string(cellBytes(o.front[y*w:(y+1)*w]))
}

// cellBytes is cells as their bytes
func cellBytes(c []Cell) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(c))), len(c)*int(unsafe.Sizeof(Cell{})))
}

// span draws row y's changed cells, the ones m marks, from x to end, x and end-1
// among them. A gap of up to 3 unchanged cells in the style before it is drawn again,
// about the bytes of a cursor move; a longer one, or one an SGR would interrupt, is moved
// over. Where the terminal repeats, a run of cells that draw alike goes as its first and
// CSI n b. A wide rune goes once for its pair, and a cluster ends its segment.
func (o *outputBuffer) span(b []byte, row []Cell, m []uint64, x, end, y int) []byte {
	rw, stride := cellWords(row), runFar
segments:
	for x < end {
		segEnd, next := end, end
		for p := x; ; {
			run := nextClear(m, p, end)
			if run == end {
				break
			}
			g := nextSet(m, run, end)
			if g-run > 3 || !sameStyle(rw, run-1, g) {
				segEnd, next = run, g
				break
			}
			p = g
		}

		b = o.moveCursorTo(b, x, y)
		for x < segEnd {
			// Cells are drawn to the end, or through a run's first and the rest repeated
			stop, reps := segEnd, 0
			if o.rep && segEnd-x > stride {
				if s, e := nextRun(row, rw, x, segEnd, stride); s < segEnd {
					stop, reps = s+1, e-s-1
				}
			}
			for ; x < stop; x++ {
				if k := styleKey(rw, x); !o.lastValid || k != o.lastKey {
					c := &row[x]
					if o.lastValid && blank(c) && o.lastAttr&blankMarks == 0 {
						b = o.appendBackground(b, c.Bg, c.Attrs)
					} else {
						b = o.appendStyle(b, c.Fg, c.Bg, c.Attrs)
						o.lastKey = k
					}
				}
				if r := row[x].Rune; r >= ' ' && r < 0x7f {
					b = append(b, byte(r))
				} else if c := CellRune(r); c != utf8.RuneError {
					b = utf8.AppendRune(b, c)
				} else if b, x = o.glyph(b, row, x, y); x < 0 {
					x, end = ^x, lastBefore(m, o.limit)
					continue segments
				}
			}
			if reps > 0 {
				b = append(appendInt(append(b, csi...), reps), 'b')
				x, stride = x+reps, runNear
			}
		}
		o.cursorX = x
		x = next
	}
	return b
}

// glyph draws row[x], whose rune a cell draws as U+FFFD alone: under AttrWide with
// its spacer after it, the rune in both and the next cell to draw past the spacer; a
// cluster's number as cluster does
func (o *outputBuffer) glyph(b []byte, row []Cell, x, y int) ([]byte, int) {
	if row[x].Attrs&AttrWide != 0 {
		o.rows[y] |= rowWide
	}
	switch {
	case row[x].Rune >= ClusterFirst:
		return o.cluster(b, row, x, y)
	case pairs(row, x):
		return utf8.AppendRune(b, row[x].Rune), x + 1
	}
	return utf8.AppendRune(b, utf8.RuneError), x
}

// pairs reports whether row[x] and row[x+1] are a pair: a rune two columns wide, or a
// cluster's number, under AttrWide and not AttrSpacer, then its spacer, under AttrSpacer
// with no rune
func pairs(row []Cell, x int) bool {
	return row[x].Attrs&(AttrWide|AttrSpacer) == AttrWide && x+1 < len(row) &&
		row[x+1].Attrs&AttrSpacer != 0 && row[x+1].Rune == 0 && (row[x].Rune >= ClusterFirst || RuneWidth(row[x].Rune) == 2)
}

// runFar and runNear are how far apart nextRun compares cells, in a row before a
// run was found in it and after: a run of twice as many is found wherever it
// lies, and the search costs a compare every so many cells. A row with one run
// has more, as a flash or a fill draws them.
const runFar, runNear = 16, 4

// nextRun is the first run from x on, before end, of cells that draw alike once
// its first is drawn, which CSI n b sends shorter than their characters: its
// first cell and the one past it, or end and end. A run is found where two cells
// stride apart are the same, or blank on one background whatever their
// foregrounds, and followed both ways from there.
func nextRun(row []Cell, rw []uint32, x, end, stride int) (int, int) {
	for i := x; i+stride < end; i += stride {
		j := i + stride
		w, v := rw[3*i:3*i+3:3*i+3], rw[3*j:3*j+3:3*j+3]
		// Almost always the cells differ and are not both blank: a branch each
		if (w[0]^v[0])|(w[1]^v[1])|(w[2]^v[2]) != 0 && ((w[0]|v[0])&^' ' != 0 || !blankOn(&row[j], &row[i])) {
			continue
		}
		c, s, e := &row[i], i, i+1
		if c.Attrs&(AttrWide|AttrSpacer) != 0 || c.Rune >= ClusterFirst {
			continue // the half of a pair, or a cell that may be one, draws apart, as a cluster does
		}
		if blank(c) {
			for s > x && blankOn(&row[s-1], c) {
				s--
			}
			for e < end && blankOn(&row[e], c) {
				e++
			}
		} else {
			for s > x && rw[3*s-3] == w[0] && rw[3*s-2] == w[1] && rw[3*s-1] == w[2] {
				s--
			}
			for e < end && rw[3*e] == w[0] && rw[3*e+1] == w[1] && rw[3*e+2] == w[2] {
				e++
			}
		}
		if n := e - s - 1; 3+digitCount(n) < n*utf8.RuneLen(CellRune(c.Rune)) {
			return s, e
		}
		i = max(i, e-stride)
	}
	return end, end
}

// blankOn reports whether d is a blank on blank c's background, and no half of
// a pair
func blankOn(d, c *Cell) bool {
	return blank(d) && d.Bg == c.Bg && d.Attrs&(AttrBgColor|AttrWide|AttrSpacer) == c.Attrs&AttrBgColor
}

// sameStyle reports whether the cells after ref and before j, of cellWords w,
// are in cell ref's style
func sameStyle(w []uint32, ref, j int) bool {
	k := styleKey(w, ref)
	for i := ref + 1; i < j; i++ {
		if styleKey(w, i) != k {
			return false
		}
	}
	return true
}

// OneColumn reports whether a cell draws r as itself, in one column
func OneColumn(r rune) bool { return CellRune(r) == r }

// CellRune is the rune a cell draws for r, one glyph in one column where the
// terminal draws ambiguous-width runes (box drawing, U+FFFD) narrow: r itself, or
// a space or U+FFFD in place of a rune that would not take one column. A pair, a
// wide rune under AttrWide and its spacer, draws the rune itself in two. A cluster's
// number is U+FFFD, for whoever draws it without its name.
func CellRune(r rune) rune {
	if uint32(r) < 0x10000 && plain[r>>6]&(1<<(r&63)) != 0 {
		return r
	}
	if !utf8.ValidRune(r) {
		if r >= ClusterFirst {
			return utf8.RuneError
		}
		return ' '
	}
	for _, k := range &drawnAs {
		if unicode.In(r, k.runes...) {
			return k.as
		}
	}
	return r
}

// RuneWidth is the columns a terminal draws r in, by the tables CellRune reads: 2
// for a wide, fullwidth or emoji rune, 0 for one it acts on, hides or draws in
// none or its neighbor's cluster, 1 for any other. A cell under AttrWide holds a
// rune of 2. A cluster's number is 0: its cell says its columns.
func RuneWidth(r rune) int {
	switch {
	case uint32(r) < 0x10000 && plain[r>>6]&(1<<(r&63)) != 0:
		return 1
	case !utf8.ValidRune(r):
		return 0
	}
	for _, k := range &drawnAs {
		if unicode.In(r, k.runes...) {
			return k.width
		}
	}
	return 1
}

// drawnAs is the glyph a cell draws for each kind of rune that would not take
// one column, and the columns a terminal draws it in, the first kind a rune is
// of: a space for one a terminal acts on, hides or reorders text by (a control,
// a format character, a line separator), U+FFFD for one it draws in none or
// joins to a neighbor (a mark, a joining letter) and for a wide or emoji rune
var drawnAs = [...]struct {
	as    rune
	width int
	runes []*unicode.RangeTable
}{
	{' ', 0, []*unicode.RangeTable{unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp}},
	{utf8.RuneError, 0, []*unicode.RangeTable{joining, unicode.Mn, unicode.Me, unicode.Mc}},
	{utf8.RuneError, 2, []*unicode.RangeTable{wide}},
}

// plain, the BMP runes a cell draws as themselves, is written out from drawnAs in
// plain_table.go, so a start builds nothing
//go:generate go test -run ^TestPlainMarksEachRuneACellDrawsAsItself$ -update

// wide is what a terminal draws in two columns, East Asian wide and fullwidth
// and emoji presentation as of Unicode 17, and joining the letters a grapheme
// cluster joins to a neighbor (Hangul's vowel and final jamo, Prepend,
// SpacingMark and Extend ones); a range spans the unassigned code points between
// its runes
var (
	wide = &unicode.RangeTable{
		R16: []unicode.Range16{
			{0x1100, 0x115F, 1}, {0x231A, 0x231B, 1}, {0x2329, 0x232A, 1}, {0x23E9, 0x23EC, 1},
			{0x23F0, 0x23F0, 1}, {0x23F3, 0x23F3, 1}, {0x25FD, 0x25FE, 1}, {0x2614, 0x2615, 1},
			{0x2630, 0x2637, 1}, {0x2648, 0x2653, 1}, {0x267F, 0x267F, 1}, {0x268A, 0x268F, 1},
			{0x2693, 0x2693, 1}, {0x26A1, 0x26A1, 1}, {0x26AA, 0x26AB, 1}, {0x26BD, 0x26BE, 1},
			{0x26C4, 0x26C5, 1}, {0x26CE, 0x26CE, 1}, {0x26D4, 0x26D4, 1}, {0x26EA, 0x26EA, 1},
			{0x26F2, 0x26F3, 1}, {0x26F5, 0x26F5, 1}, {0x26FA, 0x26FA, 1}, {0x26FD, 0x26FD, 1},
			{0x2705, 0x2705, 1}, {0x270A, 0x270B, 1}, {0x2728, 0x2728, 1}, {0x274C, 0x274C, 1},
			{0x274E, 0x274E, 1}, {0x2753, 0x2755, 1}, {0x2757, 0x2757, 1}, {0x2795, 0x2797, 1},
			{0x27B0, 0x27B0, 1}, {0x27BF, 0x27BF, 1}, {0x2B1B, 0x2B1C, 1}, {0x2B50, 0x2B50, 1},
			{0x2B55, 0x2B55, 1}, {0x2E80, 0x303E, 1}, {0x3041, 0x3247, 1}, {0x3250, 0xA4C6, 1},
			{0xA960, 0xA97C, 1}, {0xAC00, 0xD7AF, 1}, {0xF900, 0xFAFF, 1}, {0xFE10, 0xFE19, 1},
			{0xFE30, 0xFE6B, 1}, {0xFF01, 0xFF60, 1}, {0xFFE0, 0xFFE6, 1},
		},
		R32: []unicode.Range32{
			{0x16FE0, 0x1B2FB, 1}, {0x1D300, 0x1D376, 1}, {0x1F004, 0x1F004, 1}, {0x1F0CF, 0x1F0CF, 1},
			{0x1F18E, 0x1F18E, 1}, {0x1F191, 0x1F19A, 1}, {0x1F1E6, 0x1F320, 1}, {0x1F32D, 0x1F335, 1},
			{0x1F337, 0x1F37C, 1}, {0x1F37E, 0x1F393, 1}, {0x1F3A0, 0x1F3CA, 1}, {0x1F3CF, 0x1F3D3, 1},
			{0x1F3E0, 0x1F3F0, 1}, {0x1F3F4, 0x1F3F4, 1}, {0x1F3F8, 0x1F43E, 1}, {0x1F440, 0x1F440, 1},
			{0x1F442, 0x1F4FC, 1}, {0x1F4FF, 0x1F53D, 1}, {0x1F54B, 0x1F54E, 1}, {0x1F550, 0x1F567, 1},
			{0x1F57A, 0x1F57A, 1}, {0x1F595, 0x1F596, 1}, {0x1F5A4, 0x1F5A4, 1}, {0x1F5FB, 0x1F64F, 1},
			{0x1F680, 0x1F6C5, 1}, {0x1F6CC, 0x1F6CC, 1}, {0x1F6D0, 0x1F6D2, 1}, {0x1F6D5, 0x1F6DF, 1},
			{0x1F6EB, 0x1F6EC, 1}, {0x1F6F4, 0x1F6FC, 1}, {0x1F7E0, 0x1F7F0, 1}, {0x1F90C, 0x1F93A, 1},
			{0x1F93C, 0x1F945, 1}, {0x1F947, 0x1F9FF, 1}, {0x1FA70, 0x1FAF8, 1}, {0x20000, 0x3FFFF, 1},
		},
	}
	joining = &unicode.RangeTable{
		R16: []unicode.Range16{
			{0x0D4E, 0x0D4E, 1}, {0x0E33, 0x0E33, 1}, {0x0EB3, 0x0EB3, 1}, {0x1160, 0x11FF, 1},
			{0xD7B0, 0xD7FF, 1}, {0xFF9E, 0xFF9F, 1},
		},
		R32: []unicode.Range32{
			{0x111C2, 0x111C3, 1}, {0x113D1, 0x113D1, 1}, {0x1193F, 0x1193F, 1}, {0x11941, 0x11941, 1},
			{0x11A84, 0x11A89, 1}, {0x11D46, 0x11D46, 1}, {0x11F02, 0x11F02, 1},
		},
	}
)

func cursorForwardCost(n int) int {
	if n == 1 {
		return 3 // \x1b[C
	}
	return 3 + digitCount(n) // \x1b[nC
}

// cursorAbsoluteCost is appendCursorPos's bytes: \x1b[row;colH, \x1b[rowH in the
// first column and \x1b[H at home
func cursorAbsoluteCost(x, y int) int {
	switch {
	case x > 0:
		return 4 + digitCount(y+1) + digitCount(x+1)
	case y > 0:
		return 3 + digitCount(y+1)
	}
	return 3
}

// digitCount caps at 4: no terminal is 10000 cells across
func digitCount(n int) int {
	if n < 10 {
		return 1
	}
	if n < 100 {
		return 2
	}
	if n < 1000 {
		return 3
	}
	return 4
}

// moveCursorTo moves the cursor by the shortest of a cursor position, a cursor
// forward, and a carriage return, then a line feed from the row above, then a
// forward from the first column. Along a row a forward or a carriage return is
// always the shortest. A line feed is never sent from the last row, where it
// scrolls: the row below is the frame's.
func (o *outputBuffer) moveCursorTo(b []byte, x, y int) []byte {
	switch {
	case !o.cursorValid:
		b = appendCursorPos(b, x, y)
	case o.cursorY == y && o.cursorX == x:
		return b
	case o.cursorY == y && x > o.cursorX:
		b = appendCursorForward(b, x-o.cursorX)
	case o.cursorY == y:
		b = appendCursorForward(append(b, '\r'), x)
	case o.cursorY+1 == y && (x == 0 || 2+cursorForwardCost(x) < cursorAbsoluteCost(x, y)):
		b = appendCursorForward(append(b, '\r', '\n'), x)
	default:
		b = appendCursorPos(b, x, y)
	}
	o.cursorX = x
	o.cursorY = y
	o.cursorValid = true
	return b
}

// appendStyle emits a single combined SGR sequence when style changes
func (o *outputBuffer) appendStyle(b []byte, fg, bg color.RGB, attr Attr) []byte {
	if o.colorMode == ColorModeNone {
		fg, bg, attr = color.RGB{}, color.RGB{}, attr&AttrStyle
	} else if o.colorMode != ColorModeTrueColor {
		// An RGB color as the palette entry it is reduced to, so two the
		// terminal draws alike compare equal; 16 colors' cells hold indexes alone
		if attr&AttrFgColor == 0 {
			fg, attr = reduced(fg), attr|AttrFg256
		}
		if attr&AttrBgColor == 0 {
			bg, attr = reduced(bg), attr|AttrBg256
		}
	}
	fgChanged := !o.lastValid || fg != o.lastFg || (attr&AttrFgColor) != (o.lastAttr&AttrFgColor)
	bgChanged := !o.lastValid || bg != o.lastBg || (attr&AttrBgColor) != (o.lastAttr&AttrBgColor)
	attrChanged := !o.lastValid || attr&AttrStyle != o.lastAttr&AttrStyle
	// A text console's bright colors (90-97) set bold, which only a reset
	// clears: 16 colors restate the whole style from one
	if o.colorMode == ColorMode16 && (fgChanged || bgChanged) {
		attrChanged = true
	}
	if attrChanged {
		return o.appendAttrs(b, fg, bg, attr, fgChanged, bgChanged)
	}
	if !fgChanged && !bgChanged {
		return b
	}

	b, p := room(b)
	p = putByte(putByte(p, 0x1b), '[')
	if fgChanged {
		p = o.putColor(p, fg, attr, 30, false)
	}
	if bgChanged {
		p = o.putColor(p, bg, attr, 40, fgChanged)
	}
	o.lastFg = fg
	o.lastBg = bg
	o.lastAttr = attr
	o.lastValid = true
	return upTo(b, putByte(p, 'm'))
}

// sgrRoom is the bytes of the longest SGR of colors: CSI, two RGB colors and m.
// A number is stored four bytes wide, the last one's fourth where m then goes.
const sgrRoom = 36

// room is b with sgrRoom bytes of capacity past its length, and where they
// start: the put functions store there unchecked, one check an SGR where an
// append a piece is a dozen
func room(b []byte) ([]byte, unsafe.Pointer) {
	b = slices.Grow(b, sgrRoom)
	return b, unsafe.Add(unsafe.Pointer(unsafe.SliceData(b)), len(b))
}

// upTo is b through the bytes written up to p
func upTo(b []byte, p unsafe.Pointer) []byte {
	return b[:uintptr(p)-uintptr(unsafe.Pointer(unsafe.SliceData(b)))]
}

// appendAttrs is appendStyle where the styles changed, or 16 colors restate them:
// from the pen where that is shorter, else from a reset with both colors. The
// pen's styles are as they show, an underline's shape with one alone and where
// the mode sends one, so a change of a shape that does not show leaves the colors
// to appendStyle.
func (o *outputBuffer) appendAttrs(b []byte, fg, bg color.RGB, attr Attr, fgChanged, bgChanged bool) []byte {
	if attr&AttrUnderline == 0 || o.colorMode == ColorMode16 || o.colorMode == ColorModeNone {
		attr &^= AttrUnderlineShape
	}
	styleAttr := attr & AttrStyle
	if o.lastValid && styleAttr == o.lastAttr&AttrStyle && (o.colorMode != ColorMode16 || !fgChanged && !bgChanged) {
		return o.appendStyle(b, fg, bg, attr)
	}

	b = append(b, csi...)
	delta := false
	if o.lastValid && o.colorMode != ColorMode16 {
		b, delta = o.appendDelta(b, fg, bg, attr, fgChanged, bgChanged)
	}
	if !delta {
		b = append(b, '0')
		for m := styleAttr &^ AttrUnderlineShape; m != 0; m &= m - 1 {
			b = appendCode(append(b, ';'), m, attr)
		}
		b = o.appendColor(o.appendColor(b, fg, attr, 30, true), bg, attr, 40, true)
	}
	o.lastFg = fg
	o.lastBg = bg
	o.lastAttr = attr
	o.lastValid = true
	return append(b, 'm')
}

// appendDelta appends the SGR parameters taking the pen's attributes to attr's and
// the colors that changed, and reports whether they are shorter than a reset with
// both colors, else appends nothing. 22 ends bold and dim both, so the one kept is
// put back, and a palette foreground below 8 is restated as bold comes on, since
// appendColor writes it apart under bold.
func (o *outputBuffer) appendDelta(b []byte, fg, bg color.RGB, attr Attr, fgChanged, bgChanged bool) ([]byte, bool) {
	now, last := attr&AttrStyle, o.lastAttr&AttrStyle
	off, on := last&^now, now&^last
	at := len(b)
	if off&(AttrBold|AttrDim) != 0 {
		b = append(b, "22;"...)
		on |= now & (AttrBold | AttrDim)
	}
	if (now^last)&AttrUnderlineShape != 0 {
		on |= now & AttrUnderline
	}
	for m := off; m != 0; m &= m - 1 {
		b = append(b, attrCodes[bits.TrailingZeros16(uint16(m))].off...)
	}
	for m := on &^ AttrUnderlineShape; m != 0; m &= m - 1 {
		b = append(appendCode(b, m, attr), ';')
	}
	b = b[:len(b)-1]
	if on&AttrBold != 0 && attr&AttrFgColor == AttrFg256 && fg.R < 8 {
		fgChanged = true
	}
	// The colors that changed go in both; those that did not, in the reset alone,
	// which names each style, an underline's shape after it
	delta, reset := len(b)-at, 1+2*bits.OnesCount(uint(now&^AttrUnderlineShape))
	if now&AttrUnderlineShape != 0 {
		// An xterm before 395 takes a sub-parameter it does not know as SGR 30: the text's
		// color goes after a shape
		reset, fgChanged = reset+2, fgChanged || on&AttrUnderline != 0
	}
	var scratch [sgrRoom]byte
	if delta >= reset && !fgChanged {
		reset += len(o.appendColor(scratch[:0], fg, attr, 30, true))
	}
	if delta >= reset && !bgChanged {
		reset += len(o.appendColor(scratch[:0], bg, attr, 40, true))
	}
	if delta >= reset {
		return b[:at], false
	}
	if fgChanged {
		b = o.appendColor(b, fg, attr, 30, true)
	}
	if bgChanged {
		b = o.appendColor(b, bg, attr, 40, true)
	}
	return b, true
}

// blankMarks are the attributes a blank cell shows; with none it shows its
// background alone
const blankMarks = AttrUnderline | AttrReverse | AttrStrikethrough

// blank reports whether c draws its background alone: a space or no rune, and
// no attribute that marks a blank
func blank(c *Cell) bool { return c.Rune&^' ' == 0 && c.Attrs&blankMarks == 0 }

// appendBackground gives the pen a blank cell's background, its foreground and
// attributes kept, as the blank shows neither. Caller has checked that the pen
// is valid and marks no blank.
func (o *outputBuffer) appendBackground(b []byte, bg color.RGB, attr Attr) []byte {
	if o.colorMode == ColorModeNone {
		return b
	}
	if o.colorMode != ColorModeTrueColor && attr&AttrBgColor == 0 {
		bg, attr = reduced(bg), attr|AttrBg256
	}
	if bg != o.lastBg || attr&AttrBgColor != o.lastAttr&AttrBgColor {
		r, p := room(b)
		p = o.putColor(putByte(putByte(p, 0x1b), '['), bg, attr, 40, false)
		b = upTo(r, putByte(p, 'm'))
		o.lastBg, o.lastAttr = bg, o.lastAttr&^AttrBgColor|attr&AttrBgColor
	}
	// The pen as a cell: one in its style needs no SGR
	pen := [1]Cell{{Fg: o.lastFg, Bg: o.lastBg, Attrs: o.lastAttr}}
	o.lastKey = styleKey(cellWords(pen[:]), 0)
	return b
}

// reduced is c as the index 256 colors draw it by, in R
func reduced(c color.RGB) color.RGB { return color.RGB{R: color.RGBTo256(c)} }

// sixteen is row as 16 colors show it, in the one buffer kept for that. The rule
// reads a cell's rune, which the pen does not hold: a letter and half a block of one
// style differ, so the pen is given cells already in the sixteen.
func (o *outputBuffer) sixteen(row []Cell) []Cell {
	o.inks = append(o.inks[:0], row...)
	for i := range o.inks {
		c := &o.inks[i]
		// Most of a text is letters in the style of the one before; no block is one
		if i > 0 && styleKey(cellWords(row), i) == styleKey(cellWords(row), i-1) && max(c.Rune, row[i-1].Rune) < '▀' {
			was := &o.inks[i-1]
			c.Fg, c.Bg, c.Attrs = was.Fg, was.Bg, was.Attrs
			continue
		}
		c.sixteen()
	}
	return o.inks
}

// sixteen puts c in the sixteen colors, as sixteen.Show has it read: both colors an
// index of them, but the terminal's own where that is read
func (c *Cell) sixteen() {
	const styles = sixteen.Bold | sixteen.Dim | sixteen.Italic | sixteen.Underline | sixteen.Reverse
	fg, bg := inkOf(c.Fg, c.Attrs, color.ANSIWhite), inkOf(c.Bg, c.Attrs/(AttrBgColor/AttrFgColor), color.ANSIBlack)
	f, b, style := sixteen.Show(c.Rune, fg, bg, uint8(c.Attrs)&styles)
	c.Attrs = c.Attrs&^Attr(styles) | Attr(style)
	if !fg.Own || f != fg.Index {
		c.Fg, c.Attrs = color.RGB{R: f}, c.Attrs&^AttrFgColor|AttrFg256
	}
	if !bg.Own || b != bg.Index {
		c.Bg, c.Attrs = color.RGB{R: b}, c.Attrs&^AttrBgColor|AttrBg256
	}
}

// inkOf is c, read as attr's foreground bits say, own the terminal's own
func inkOf(c color.RGB, attr Attr, own uint8) sixteen.Ink {
	switch {
	case attr&AttrFgDefault != 0:
		return sixteen.Own(own)
	case attr&AttrFg256 != 0:
		return sixteen.Palette(c.R)
	}
	return sixteen.RGB(c)
}

// attrCodes are the SGR parameters that set each style bit, by its position, and
// that turn it off, but bold's and dim's, which 22 turns off together; set bits go
// in position order. An underline's two shape bits name its sub-parameter.
var attrCodes = [16]struct {
	on  byte
	off string
}{0: {'1', ""}, 1: {'2', ""}, 2: {'3', "23;"}, 3: {'4', "24;"}, 4: {'5', "25;"}, 5: {'7', "27;"}, 10: {'9', "29;"}}

// shapeCodes are an underline's sub-parameters by the two bits of its shape, a
// single one's none
var shapeCodes = [4]byte{0, '2', '3', '4'}

// appendCode appends the SGR parameter that sets the lowest style bit of m, as
// attr has it: an underline's with the sub-parameter of its shape
func appendCode(b []byte, m, attr Attr) []byte {
	bit := bits.TrailingZeros16(uint16(m))
	if b = append(b, attrCodes[bit].on); 1<<bit == AttrUnderline && attr&AttrUnderlineShape != 0 {
		b = append(b, ':', shapeCodes[(attr&AttrUnderlineShape)>>11])
	}
	return b
}

// appendColor appends one color's SGR parameters, after a ';' when sep, for
// base 30 (foreground) or 40 (background), as attr says to read it: the
// terminal's own, a palette index, or RGB, as the color mode allows.
// ColorModeNone appends nothing.
func (o *outputBuffer) appendColor(b []byte, c color.RGB, attr Attr, base uint8, sep bool) []byte {
	b, p := room(b)
	return upTo(b, o.putColor(p, c, attr, base, sep))
}

// putColor is appendColor into room at p, and returns where its bytes end
func (o *outputBuffer) putColor(p unsafe.Pointer, c color.RGB, attr Attr, base uint8, sep bool) unsafe.Pointer {
	if o.colorMode == ColorModeNone {
		return p
	}
	palette, deflt := attr&AttrFg256 != 0, attr&AttrFgDefault != 0
	if base == 40 {
		palette, deflt = attr&AttrBg256 != 0, attr&AttrBgDefault != 0
	}
	if sep {
		p = putByte(p, ';')
	}
	switch {
	case deflt:
		return putU8(p, base+9)
	case o.colorMode == ColorMode16:
		return putANSI16(p, base, c.R)
	case palette && c.R < 16 && (c.R >= 8 || base == 40 || attr&AttrBold == 0):
		// The theme's sixteen in fewer bytes; a bold foreground below 8 keeps
		// 38;5, as a terminal drawing bold bright may brighten 30-37 alone
		return putANSI16(p, base, c.R)
	case palette:
		return putU8(putKind(putU8(p, base+8), '5'), c.R)
	case o.colorMode == ColorModeTrueColor:
		p = putKind(putU8(p, base+8), '2')
		p = putByte(putU8(p, c.R), ';')
		p = putByte(putU8(p, c.G), ';')
		return putU8(p, c.B)
	}
	return putU8(putKind(putU8(p, base+8), '5'), color.RGBTo256(c))
}

// putKind puts the parameters that say how an extended color's are read: 5 a
// palette index, 2 RGB
func putKind(p unsafe.Pointer, kind byte) unsafe.Pointer {
	*(*[3]byte)(p) = [3]byte{';', kind, ';'}
	return unsafe.Add(p, 3)
}

// putANSI16 puts ANSI 16 index i as its SGR code over base: 30-37 and 90-97, or
// 40-47 and 100-107
func putANSI16(p unsafe.Pointer, base, i uint8) unsafe.Pointer {
	if i >= 8 {
		base += 60 - 8
	}
	return putU8(p, base+i)
}

// clear renders a clear screen with specified background, attr's
// AttrBgDefault or AttrBg256 saying how to read it
func (o *outputBuffer) clear(bg color.RGB, attr Attr) {
	b, c := append(o.buf, csiSGR0...), Cell{Bg: bg, Attrs: attr & AttrBgColor}
	if o.colorMode == ColorMode16 {
		c.sixteen()
	}
	b = o.appendColor(append(b, csi...), c.Bg, c.Attrs, 40, false)
	o.buf = append(append(b, 'm'), csiClear...)
	o.cleared(bg, attr)
}

// cleared notes a screen erased to bg, as attr says to read it: the front is
// blanks on it, and the pen and the cursor are to be set again
func (o *outputBuffer) cleared(bg color.RGB, attr Attr) {
	o.lastValid, o.cursorValid, o.unknown = false, false, [2]int{}
	for i := range o.front {
		o.front[i] = Cell{Rune: ' ', Bg: bg, Attrs: attr & AttrBgColor}
	}
	clear(o.rows)
	o.settled()
}

func (o *outputBuffer) invalidateCursor() {
	o.cursorValid = false
}
