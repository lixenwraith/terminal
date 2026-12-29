//go:build linux || freebsd

package window

import (
	"strings"
	"unicode/utf8"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// method is a user's input method, ibus or fcitx, as a compositor passes it on: the text it ends
// with is posted as typed, the text it is still composing lies over the cells at the program's
// cursor, on a surface of its own that no frame waits for, and it is told where that is, for
// the candidates it shows.
type method struct {
	text     uintptr // the seat's text input, 0 for a compositor that has none
	on       bool    // it has the window
	next     said    // what it said since it last said that this was all
	composed composed
	spot     spot
	told     [4]int // the cursor's cell as it knows it: left, top, width and height, in logical pixels
	over     patch
	drawn    composition // what lies there now
}

// said is what an input method says at once: text to type, and the text it goes on composing
type said struct {
	typed string
	composed
}

// composed is a text being composed, and the part of it marked, from a byte on up to another:
// none where they are one, which is then where its cursor stands, and -1 for no cursor either
type composed struct {
	text     string
	from, to int
}

// spot is the program's cursor in the frame shown last: the pixel its cell begins at on the
// cells' surface, that cell's colors, and the row's first pixel and how many cells that has
type spot struct {
	x, y, left, cols int
	ink, ground      color.RGB
}

// composition is all that a composed text is drawn from
type composition struct {
	composed
	spot
	cw, ch int
	scale  ratio
	offset [2]int // of the cells' surface in the window
}

// composes takes what the compositor passes on of the input method
func (y *wayland) composes(event uint32, a *wlArgs) {
	m := &y.method
	switch event {
	case 0:
		const terminalText = 13
		m.on = true
		y.send(m.text, 1)
		y.send(m.text, 5, 0, terminalText)
		y.tellSpot(y.spotted())
	case 1:
		m.on, m.next, m.composed = false, said{}, composed{}
		y.send(m.text, 2)
		y.send(m.text, 7)
	case 2:
		m.next.composed = composed{a.text(0), a.int(1), a.int(2)}.sound()
	case 3:
		m.next.typed = a.text(0)
	case 5: // that was all, and what it left out is none
		if m.next.typed != "" || m.next.text != "" {
			y.halt() // the key held is the method's
		}
		y.spell(typeable(m.next.typed), terminal.Event{}, 0)
		m.composed, m.next = m.next.composed, said{}
	}
}

// sound is c with a mark that is within its text and cuts no character of it
func (c composed) sound() composed {
	c.text = strings.ToValidUTF8(c.text, "\ufffd")
	if c.from < 0 || c.to < 0 {
		c.from, c.to = -1, -1
		return c
	}
	whole := func(at int) int {
		at = min(at, len(c.text))
		for at < len(c.text) && !utf8.RuneStart(c.text[at]) {
			at--
		}
		return at
	}
	c.from, c.to = whole(min(c.from, c.to)), whole(max(c.from, c.to))
	return c
}

// tellSpot tells the input method where the program's cursor is
func (y *wayland) tellSpot(at [4]int) {
	y.method.told = at
	y.send(y.method.text, 6, at[0], at[1], at[2], at[3])
	y.send(y.method.text, 7)
}

// spotted is the cell of the program's cursor in the window, in logical pixels
func (y *wayland) spotted() [4]int {
	logical := func(pixels int) int { return pixels * y.scale.to / y.scale.pixels }
	s, offset := y.method.spot, y.inset()
	left, top := logical(s.x), logical(s.y)
	return [4]int{offset[0] + left, offset[1] + top, max(logical(s.x+y.cw)-left, 1), max(logical(s.y+y.ch)-top, 1)}
}

// inset is where the cells' surface begins in the window
func (y *wayland) inset() [2]int {
	return [2]int{(y.width - y.whole(y.width)) / 2, (y.height - y.whole(y.height)) / 2}
}

// attend finds the program's cursor in the frame shown last, tells the input method where it came
// to, and has the text it composes lie there
func (y *wayland) attend() {
	m := &y.method
	if !m.on && m.drawn == (composition{}) {
		return
	}
	y.mu.Lock()
	if y.frameW > 0 && y.frameH > 0 && y.posted.IsZero() { // else it is a frame's that is still to come
		w, h := outside(y.frameW, y.cw, y.winW), outside(y.frameH, y.ch, y.winH)
		cols, rows := y.frameW-2*w, y.frameH-2*h
		col, row := min(max(y.cursor.X-w, 0), cols-1), min(max(y.cursor.Y-h, 0), rows-1)
		under := y.frame[(row+h)*y.frameW+col+w]
		_, ground := terminal.CellColors(under)
		ink, _ := terminal.Cursor{Shape: terminal.CursorBar}.Colors(under, under)
		left, top := max((y.winW-cols*y.cw)/2, 0), max((y.winH-rows*y.ch)/2, 0) // no more than a part of a cell is outside
		m.spot = spot{left + col*y.cw, top + row*y.ch, left, cols, ink, ground}
	}
	y.mu.Unlock()
	if at := y.spotted(); m.on && at != m.told {
		y.tellSpot(at)
	}
	if y.composition() != m.drawn {
		y.due = true
		y.dress()
	}
}

// composition is what lies over the cells now, the zero one while nothing is composed or no frame
// had a cursor to compose it at
func (y *wayland) composition() composition {
	if y.method.composed.text == "" || y.method.spot.cols == 0 {
		return composition{}
	}
	return composition{y.method.composed, y.method.spot, y.cw, y.ch, y.scale, y.inset()}
}

// dressMethod has the text being composed over the cells, or takes the last of it away, with the
// window's own next commit
func (y *wayland) dressMethod() {
	m, now := &y.method, y.composition()
	if now == m.drawn {
		return
	}
	if now.text == "" {
		y.lift(&m.over)
		m.drawn = now
		return
	}
	if m.over.surface == 0 {
		m.over = y.piece()
		y.deafen(m.over)
	}
	// A cell begins at any pixel, and a surface at a logical one: this begins and ends at such as are
	// whole pixels too, and shows nothing around the text's cells
	line, caret := now.line()
	x := now.left + min((now.x-now.left)/now.cw, now.cols-len(line))*now.cw
	span := func(at, size int) (from, long int) { // in logical pixels
		from = y.scale.whole(at*y.scale.to/y.scale.pixels, -1, 0)
		need := at + size - y.scale.of(from)
		return from, y.scale.whole((need*y.scale.to+y.scale.pixels-1)/y.scale.pixels, 1, 1)
	}
	left, width := span(x, len(line)*now.cw)
	top, height := span(now.y, now.ch)
	b, err := y.buffer(y.shm, y.scale.of(width), y.scale.of(height), argb8888)
	if err != nil {
		return
	}
	r := y.letters.At(y.tex.Atlas()).Raster()
	r.SetBGRA(true)
	r.SetCursor(terminal.Cursor{X: caret, Visible: caret >= 0, Shape: terminal.CursorBar})
	r.DrawIn(b.pix[((now.y-y.scale.of(top))*b.width+x-y.scale.of(left))*4:], b.width*4)
	r.Flush(line, len(line), 1)
	y.attach(&m.over, b)
	y.lay(&m.over, now.offset[0]+left, now.offset[1]+top, width, height)
	m.drawn = now
}

// line is the composed text in cells, underlined and what is marked reversed, and the cell its
// cursor stands ahead of, -1 for none: where the row has no room for all of it, the part up to that
func (c composition) line() (cells []terminal.Cell, caret int) {
	plain := terminal.Cell{Rune: ' ', Fg: c.ink, Bg: c.ground, Attrs: terminal.AttrUnderline}
	marked := plain
	marked.Fg, marked.Bg = plain.Bg, plain.Fg
	from, to := max(c.from, 0), max(c.to, 0)
	cells = appendText(nil, c.text[:from], plain)
	caret = -1
	if c.from >= 0 && from == to {
		caret = len(cells)
	}
	cells = appendText(cells, c.text[from:to], marked)
	end := len(cells)
	cells = appendText(cells, c.text[to:], plain)
	if caret == len(cells) || len(cells) == 0 {
		cells = append(cells, plain)
	}
	if over := len(cells) - c.cols; over > 0 {
		first := min(max(max(caret+1, end)-c.cols, 0), over)
		cells = cells[first : first+c.cols]
		caret = max(caret-first, -1)
		if cells[0].Attrs&terminal.AttrSpacer != 0 { // no half of a wide character at either end
			cells[0] = plain
		}
		if last := c.cols - 1; cells[last].Attrs&terminal.AttrWide != 0 {
			cells[last] = plain
		}
	}
	return cells, caret
}

// appendText appends a text's cells to others, each as one is but for its character: a wide one has
// two, and what has no width of its own none
func appendText(cells []terminal.Cell, text string, as terminal.Cell) []terminal.Cell {
	for _, r := range typeable(text) {
		cell := as
		cell.Rune = r
		switch terminal.RuneWidth(r) {
		case 1:
			cells = append(cells, cell)
		case 2:
			cell.Attrs |= terminal.AttrWide
			spacer := as
			spacer.Rune = 0
			spacer.Attrs |= terminal.AttrSpacer
			cells = append(cells, cell, spacer)
		}
	}
	return cells
}
