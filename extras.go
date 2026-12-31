package terminal

import (
	"container/list"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/lixenwraith/color"
)

// Extra is what a cell holds past its twelve bytes, in the plane FlushExtras takes: the
// link it is part of and its underline's color. Zero is nothing.
type Extra struct {
	Link  uint32    // the link's number, which SetLink names, 0 for none
	Under color.RGB // the underline's color, as Kind reads it
	Kind  uint8     // UnderText, UnderRGB or UnderIndex
}

// How an Extra's Under is read; any other Kind is UnderText
const (
	UnderText  uint8 = iota // the underline takes the text's color
	UnderRGB                // Under is the color
	UnderIndex              // Under.R is a palette index
)

// A cell's Rune from ClusterFirst on is a cluster's number, one of ClusterMost, which
// SetCluster names
const (
	ClusterFirst rune = utf8.MaxRune + 1
	ClusterMost       = 1 << 16
)

// runesMost bounds a cluster's runes, uriMost a link's URI, in bytes, and linksMost the
// links a Terminal holds
const runesMost, uriMost, linksMost = 32, 2048, 4096

// styled is the variation selector that asks for a rune as an emoji, in two columns
const styled = '\ufe0f'

// clusterText is runes as a cluster keeps them: the first runesMost less the controls,
// the line separators, the bidi controls and a joiner with nothing after it; "" where no
// rune a cell can draw is first among them
func clusterText(runes string) string {
	n := 0
	text := strings.Map(func(r rune) rune {
		if n == runesMost || unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp, unicode.Bidi_Control) {
			return -1
		}
		n++
		return r
	}, runes)
	text = strings.TrimRight(text, "\u200d")
	if first, _ := utf8.DecodeRuneInString(text); text == "" || RuneWidth(first) == 0 {
		return ""
	}
	return text
}

// uriText is uri as OSC 8 carries one, printable ASCII alone, so none ends the sequence
// or begins another: a control, of eight bits too, is left out and any other byte past
// ASCII percent-encoded. One past uriMost is "", as a part of it would lead elsewhere.
func uriText(uri string) string {
	if len(uri) > uriMost {
		return ""
	}
	if !strings.ContainsFunc(uri, func(r rune) bool { return r < ' ' || r > '~' }) {
		return uri
	}
	const digits = "0123456789ABCDEF"
	b := make([]byte, 0, len(uri))
	for len(uri) > 0 {
		r, n := utf8.DecodeRuneInString(uri)
		if r == utf8.RuneError && n == 1 { // a byte that is no UTF-8, as an 8-bit control is
			r = rune(uri[0])
		}
		for _, c := range []byte(uri[:n]) {
			switch {
			case !printable(r):
			case r <= '~':
				b = append(b, c)
			default:
				b = append(b, '%', digits[c>>4], digits[c&15])
			}
		}
		uri = uri[n:]
	}
	if len(b) > uriMost {
		return ""
	}
	return string(b)
}

// cluster is what a cluster's number names
type cluster struct {
	text   string // its runes, "" for none
	wide   bool   // the first takes two columns
	marked bool   // the others are marks no terminal gives a column, U+FE0F not among them
	styled bool   // U+FE0F is among them
	most   uint8  // the columns they take in a terminal that joins none of them
	at     uint64 // names.set as it was named with its number on the screen, else 0
}

// link is what a link's number names
type link struct {
	n     uint32
	uri   string
	drawn bool   // a cell was drawn with its number, whatever that named
	at    uint64 // as a cluster's
}

// clusterPage is the clusters made room for at once, so a number far from the rest costs
// a page and not all before it
const clusterPage = 256

// names are what the numbers in a frame's cells and extras stand for. One named while the
// screen holds its number has the next frame draw those cells again: one whose at is past
// shown, and a link that has no name any more, where lost is set.
type names struct {
	links      map[uint32]*list.Element // of a *link
	order      list.List                // the links as they were named, the last at the back
	set, shown uint64                   // the names set with their number on the screen, and those of them it shows
	lost       bool
	clusters   [ClusterMost / clusterPage]*[clusterPage]cluster
}

// clusterOf is the cluster n names, nil for none
func (t *names) clusterOf(n rune) *cluster {
	i := uint(n - ClusterFirst)
	if i >= ClusterMost || t.clusters[i/clusterPage] == nil {
		return nil
	}
	if c := &t.clusters[i/clusterPage][i%clusterPage]; c.text != "" {
		return c
	}
	return nil
}

// linkOf is the link n names, nil for none
func (t *names) linkOf(n uint32) *link {
	if e := t.links[n]; e != nil {
		return e.Value.(*link)
	}
	return nil
}

// What a row of the front holds past a rune a column, a bit each
const (
	rowWide    = 1 << iota // it may hold a rune under AttrWide
	rowCluster             // a cluster's number, named or not
	rowExtra               // an extra: the plane has the row's
	rowLink                // a link's number among them
)

// holds reports whether a row of the front holds what kind says
func (o *outputBuffer) holds(kind uint8) bool {
	return slices.ContainsFunc(o.rows[:o.height], func(row uint8) bool { return row&kind != 0 })
}

// setCluster has n, one of ClusterMost, name runes, as clusterText has them, and reports
// whether it names a cluster now
func (o *outputBuffer) setCluster(n rune, runes string) bool {
	i := uint(n - ClusterFirst)
	if i >= ClusterMost {
		return false
	}
	page := &o.clusters[i/clusterPage]
	if *page != nil && (*page)[i%clusterPage].text == runes {
		return runes != ""
	}
	runes = clusterText(runes)
	if *page == nil {
		if runes == "" {
			return false
		}
		*page = new([clusterPage]cluster)
	}
	c := &(*page)[i%clusterPage]
	if c.text == runes {
		return runes != ""
	}
	*c = cluster{text: runes, marked: true, at: o.renamed(rowCluster)}
	for at, r := range runes {
		width := RuneWidth(r)
		c.most += uint8(max(width, 1))
		switch {
		case at == 0:
			c.wide = width == 2
		case r == styled:
			c.styled, c.marked = true, false
			c.most++ // tmux 3.4 pads the column past the second one it widens a rune to
		default:
			c.marked = c.marked && unicode.In(r, unicode.Mn, unicode.Me)
		}
	}
	return runes != ""
}

// setLink has n name uri, as uriText has it, the last link named, and reports whether it
// names one now. Past linksMost the first named is dropped.
func (o *outputBuffer) setLink(n uint32, uri string) bool {
	if uri = uriText(uri); n == 0 {
		return false
	}
	e := o.links[n]
	switch {
	case uri == "":
		if e != nil {
			o.unnamed(o.order.Remove(e).(*link))
		}
		return false
	case e != nil && e.Value.(*link).uri == uri:
		o.order.MoveToBack(e)
		return true
	case e == nil && o.order.Len() == linksMost:
		e = o.order.Front()
		o.unnamed(e.Value.(*link))
	case e == nil:
		e = o.order.PushBack(new(link))
	}
	if o.links == nil {
		o.links = make(map[uint32]*list.Element)
	}
	o.links[n] = e
	o.order.MoveToBack(e)
	l := e.Value.(*link)
	*l = link{n: n, uri: uri, drawn: l.drawn && l.n == n, at: o.renamed(rowLink)}
	return true
}

// unnamed takes l's number its name, which the cells drawn with it are to lose
func (o *outputBuffer) unnamed(l *link) {
	delete(o.links, l.n)
	if l.drawn && o.renamed(rowLink) > 0 {
		o.lost = true
	}
}

// renamed counts a name set for the next frame to draw the cells of its number again,
// where a row on the screen holds a number of its kind, and is 0 where none does
func (o *outputBuffer) renamed(kind uint8) uint64 {
	if !o.holds(kind) {
		return 0
	}
	o.set++
	o.settle()
	return o.set
}

// settle sets the rows rowDiff looks at past their cells: every one while the frame being
// drawn or the screen holds extras, or a name waits to be shown, else those unknown
func (o *outputBuffer) settle() {
	if o.care = o.unknown; o.extras != nil || o.planed || o.set != o.shown {
		o.care = [2]int{0, o.height}
	}
}

// settled notes that the screen shows its frame, and every name as it is set
func (o *outputBuffer) settled() {
	o.shown, o.lost, o.planed = o.set, false, o.planed && o.holds(rowExtra)
	o.settle()
}

// flushExtras is flush with a plane beside the cells, as FlushExtras takes one
func (o *outputBuffer) flushExtras(cells []Cell, extras [][]Extra, width, height int) {
	if len(extras) == 0 {
		o.flush(cells, width, height)
		return
	}
	o.extras = extras
	o.settle()
	o.flush(cells, width, height)
	o.extras = nil
	o.settle()
}

// given is row y of the frame's plane, no longer than the frame's row
func (o *outputBuffer) given(y int) []Extra {
	if y >= len(o.extras) {
		return nil
	}
	return o.extras[y][:min(len(o.extras[y]), o.width)]
}

// extraWords is extras as a word each: two compare in one branch, and none is 0
func extraWords(extras []Extra) []uint64 {
	return unsafe.Slice((*uint64)(unsafe.Pointer(unsafe.SliceData(extras))), len(extras))
}

// wordsEqual compares a and b, of one length, as memory
func wordsEqual(a, b []uint64) bool {
	bytes := func(w []uint64) string { return unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(w))), 8*len(w)) }
	return bytes(a) == bytes(b)
}

// An Extra has no padding: it is the word extraWords reads
var _ [8]byte = [unsafe.Sizeof(Extra{})]byte{}

// markNamed marks in diff the cells of the front's row y whose cluster or link was named
// since they were drawn, or lost its name
func (o *outputBuffer) markNamed(front []Cell, y int) {
	if o.set == o.shown {
		return
	}
	if o.rows[y]&rowCluster != 0 {
		for x := range front {
			if r := front[x].Rune; r >= ClusterFirst && r-ClusterFirst < ClusterMost {
				if page := o.clusters[(r-ClusterFirst)/clusterPage]; page != nil && page[(r-ClusterFirst)%clusterPage].at > o.shown {
					o.diff[x>>6] |= 1 << (x & 63)
				}
			}
		}
	}
	if o.rows[y]&rowLink != 0 {
		last, named := uint32(0), false // a run's cells hold one number
		for x, e := range o.plane[y*o.width : (y+1)*o.width] {
			if e.Link != last {
				l := o.linkOf(e.Link)
				last, named = e.Link, e.Link != 0 && (l == nil && o.lost || l != nil && l.at > o.shown)
			}
			if named {
				o.diff[x>>6] |= 1 << (x & 63)
			}
		}
	}
}

// markExtras marks in diff the cells of row y whose extra the frame changes, and keeps in
// drawn what the front's row holds once it is drawn
func (o *outputBuffer) markExtras(y int) {
	now, w := extraWords(o.given(y)), o.width
	if o.rows[y]&rowExtra == 0 && len(now) == 0 {
		return
	}
	if len(o.plane) < w*o.height {
		o.plane = make([]Extra, w*o.height)
	}
	was := extraWords(o.plane[y*w : (y+1)*w])
	if o.rows[y]&rowExtra == 0 {
		clear(was)
	}
	rest := was[len(now):] // past the frame's extras, which none may be left in
	if wordsEqual(now, was[:len(now)]) && !slices.ContainsFunc(rest, func(e uint64) bool { return e != 0 }) {
		o.drawn = o.rows[y] & (rowExtra | rowLink)
		return
	}
	any := uint64(0)
	for x, e := range now {
		if any |= e; e != was[x] {
			o.diff[x>>6] |= 1 << (x & 63)
		}
	}
	for x, e := range rest {
		if x += len(now); e != 0 {
			o.diff[x>>6] |= 1 << (x & 63)
		}
	}
	o.rows[y] |= rowExtra
	o.planed = true
	if o.drawn = 0; any != 0 {
		if o.drawn = rowExtra; (*Extra)(unsafe.Pointer(&any)).Link != 0 {
			o.drawn |= rowLink
		}
	}
}

// apart draws a changed row that holds more than a rune a column, or did, and any in
// 16 colors, as they show it
func (o *outputBuffer) apart(b []byte, row, front []Cell, y int) []byte {
	drawn := row
	if o.colorMode == ColorMode16 {
		drawn = o.sixteen(row)
	}
	if o.rows[y]&rowWide != 0 {
		o.widen(row, front)
	}
	if o.rows[y]&rowExtra == 0 {
		b = o.span(b, drawn, o.diff, nextSet(o.diff, 0, len(row)), lastSet(o.diff), y)
	} else {
		b = o.spanExtras(b, drawn, y)
		plane := o.plane[y*o.width : (y+1)*o.width]
		clear(plane[copy(plane, o.given(y)):])
		o.rows[y] = o.rows[y]&^(rowExtra|rowLink) | o.drawn
	}
	if o.rows[y]&rowCluster != 0 && !slices.ContainsFunc(row, func(c Cell) bool { return c.Rune >= ClusterFirst }) {
		o.rows[y] &^= rowCluster
	}
	copy(front, row)
	return b
}

// spanExtras draws row y's changed cells as span does, a run of one extra at a time, and
// of one style where an underline may take its color; a spacer goes with its rune, marked
// yet or not, as a cluster before the two may mark both
func (o *outputBuffer) spanExtras(b []byte, row []Cell, y int) []byte {
	m, w, rw, extras := o.diff, len(row), cellWords(row), o.given(y)
	ws := extraWords(extras)
	for x := nextSet(m, 0, w); x < w; x = nextSet(m, x, w) {
		var e Extra
		end, stop := lastSet(m), x+1
		if x < len(ws) {
			e = extras[x]
			key := styleKey(rw, x)
			for _, next := range ws[stop:min(end, len(ws))] {
				if next != ws[x] || e.Kind != UnderText && styleKey(rw, stop) != key {
					break
				}
				stop++
			}
		}
		if stop >= len(ws) && e == (Extra{}) {
			stop = end
		}
		if stop < w && row[stop].Attrs&AttrSpacer != 0 && pairs(row, stop-1) {
			stop++
		}
		b = o.wear(o.moveCursorTo(b, x, y), &row[x], e)
		o.limit = stop
		b = o.span(b, row, m, x, lastBefore(m, stop), y)
		o.limit, x = w, stop
	}
	return o.wear(b, &Cell{}, Extra{})
}

// wear gives the pen the link of extra e and its underline's color, as cell c shows it:
// in c's own style, set first, as a reset among an SGR's codes takes the color with it
func (o *outputBuffer) wear(b []byte, c *Cell, e Extra) []byte {
	if o.colorMode != ColorMode16 { // a text console's, which has no link
		b = o.linkTo(b, e.Link)
	}
	under := Extra{Under: e.Under, Kind: e.Kind}
	switch {
	case c.Attrs&AttrUnderline == 0 || o.colorMode == ColorMode16 || o.colorMode == ColorModeNone || e.Kind > UnderIndex:
		under = Extra{}
	case e.Kind == UnderIndex:
		under.Under.G, under.Under.B = 0, 0
	case e.Kind == UnderRGB && o.colorMode == ColorMode256:
		under.Under, under.Kind = reduced(e.Under), UnderIndex
	}
	if under.Kind == UnderText {
		if o.under.Kind != UnderText {
			b, o.under = append(b, csiUnderText...), Extra{}
		}
		return b
	}
	n, pen := len(b), [1]Cell{*c}
	if key := styleKey(cellWords(pen[:]), 0); !o.lastValid || key != o.lastKey {
		b = o.appendStyle(b, c.Fg, c.Bg, c.Attrs)
		o.lastKey = key
	}
	if reset := len(b) > n && b[n+2] == '0'; under == o.under && !reset {
		return b
	}
	if o.under = under; under.Kind == UnderIndex {
		b = appendU8(append(b, csiUnderIndex...), under.Under.R)
	} else {
		b = append(appendU8(append(b, csiUnderRGB...), under.Under.R), ':')
		b = appendU8(append(appendU8(b, under.Under.G), ':'), under.Under.B)
	}
	return append(o.appendColor(b, o.lastFg, o.lastAttr, 30, true), 'm') // the text's own again, as appendDelta has it
}

// linkTo opens link n around what is drawn next, by an id that makes one link of its
// runs, or closes the one open where n names none
func (o *outputBuffer) linkTo(b []byte, n uint32) []byte {
	l := o.linkOf(n)
	if l == nil {
		n = 0
	}
	if n == o.link {
		return b
	}
	if o.link = n; n == 0 {
		return append(b, oscLinkEnd...)
	}
	if !l.drawn {
		l.drawn = true
		linked.Store(true)
	}
	b = strconv.AppendUint(append(b, oscLink...), uint64(n), 10)
	return append(append(append(b, ';'), l.uri...), st...)
}

// cluster draws row[x], a cluster's number, as the runes it names in the columns the cell
// says, or as U+FFFD. A terminal may take others for them, so each cell it may have drawn
// over is marked, and the cursor is moved from the row's start to the next. It returns ^x
// of the next cell to draw.
func (o *outputBuffer) cluster(b []byte, row []Cell, x, y int) ([]byte, int) {
	o.rows[y] |= rowCluster
	c, pair, next := o.clusterOf(row[x].Rune), pairs(row, x), x+1
	if pair {
		next++
	}
	last := next // past the cells it may have drawn over
	switch o.cursorX = len(row); {
	case c == nil || c.wide && !pair:
		if b = utf8.AppendRune(b, utf8.RuneError); pair {
			b = append(b, ' ')
		}
		o.cursorX = next
	case !pair:
		// U+FE0F has kitty and tmux take two columns: a cluster of one goes without it
		last = x + int(c.most)
		n := 0
		for _, r := range c.text {
			if r != styled {
				b, n = utf8.AppendRune(b, r), n+1
			}
		}
		if next == len(row) && n > 1 {
			b = o.mend(b, row, x, y)
		}
	case c.wide:
		b, last = append(b, c.text...), x+int(c.most)
	default:
		// A terminal may take one column for it: both are blanks in its style ahead of it.
		// tmux 3.4 leaves padding past it, which is erased
		b, last = append(o.moveCursorTo(append(b, "  "...), x, y), c.text...), x+int(c.most)
		if o.cursorX = len(row); c.styled && next < len(row) {
			b = append(o.moveCursorTo(b, next, y), "\x1b[X"...)
		}
	}
	for i := next; i < min(last, len(row)); i++ {
		o.diff[i>>6] |= 1 << (i & 63)
	}
	return b, ^nextSet(o.diff, next, len(row))
}

// mend draws again the glyph before cell x, which ends row y: tmux keeps its cursor in the
// last column, and so gives a mark drawn there to the cell before. A cluster of more than
// marks is left, as it may take the last column in its turn.
func (o *outputBuffer) mend(b []byte, row []Cell, x, y int) []byte {
	at := x - 1
	if at > 0 && pairs(row, at-1) {
		at--
	}
	if at < 0 {
		return b
	}
	if c := o.clusterOf(row[at].Rune); c != nil && !c.marked {
		return b
	}
	if o.rows[y]&rowExtra != 0 {
		var e Extra
		if extras := o.given(y); at < len(extras) {
			e = extras[at]
		}
		b = o.wear(o.moveCursorTo(b, at, y), &row[at], e)
	}
	for i := at; i < x; i++ {
		o.diff[i>>6] |= 1 << (i & 63)
	}
	limit := o.limit
	o.limit = x
	b = o.span(b, row, o.diff, at, x, y)
	o.limit = limit
	return b
}
