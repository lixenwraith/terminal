package tui

import "github.com/lixenwraith/color"

// ListItem represents a single row in a scrollable list
type ListItem struct {
	Indent    int  // Left padding in cells
	Icon      rune // Expand indicator or bullet, 0 = none
	IconFg    color.RGB
	Check     CheckState // CheckNone to skip checkbox
	CheckFg   color.RGB
	Text      string
	TextStyle Style
	Spans     []Span    // Where set, the row's text in place of Text, each span in its own style, cut at the row's end
	Bg        color.RGB // The row's own, zero for DefaultBg; the cursor's CursorBg covers it
}

// ListOpts configures list rendering
type ListOpts struct {
	CursorBg  color.RGB
	DefaultBg color.RGB
	IconWidth int // Width reserved for icon, default 2
}

// List renders scrollable list items within region, returns number of rows rendered
func (r Region) List(items []ListItem, cursor, scroll int, opts ListOpts) int {
	iconW := opts.IconWidth
	if iconW == 0 {
		iconW = 2
	}
	if scroll < 0 { // the rows before the first item are blank
		r, scroll = r.Sub(0, -scroll, r.W, r.H+scroll), 0
	}
	y := 0
	for ; y < r.H && scroll+y < len(items); y++ {
		item := &items[scroll+y]
		bg := opts.DefaultBg
		if item.Bg != (color.RGB{}) {
			bg = item.Bg
		}
		if scroll+y == cursor {
			bg = opts.CursorBg
		}
		r.run(0, y, r.W, ' ', Style{Bg: bg})

		x := item.Indent
		if item.Icon != 0 {
			r.CellStyled(x, y, item.Icon, Style{Fg: item.IconFg, Bg: bg})
		}
		x += iconW
		if item.Check != CheckNone || item.CheckFg != (color.RGB{}) {
			r.check(x, y, item.Check, Style{Fg: item.CheckFg, Bg: bg})
			x += 4
		}

		if len(item.Spans) > 0 {
			r.Spans(x, y, item.Spans)
			continue
		}
		r.textCut(x, y, r.W-x, item.Text, item.TextStyle) // with no background of its own, the row's
	}
	return y
}

// CheckState represents checkbox visual state
type CheckState uint8

const (
	CheckNone    CheckState = iota // [ ]
	CheckPartial                   // [o]
	CheckFull                      // [x]
	CheckPlus                      // [+]
)

// checkRunes are each CheckState's mark between its brackets
var checkRunes = [...]rune{CheckNone: ' ', CheckPartial: 'o', CheckFull: 'x', CheckPlus: '+'}

// Checkbox draws a checkbox indicator
func (r Region) Checkbox(x, y int, state CheckState, fg color.RGB) {
	r.check(x, y, state, Style{Fg: fg})
}

// check draws state's box from column x of row y where all three cells fit
func (r Region) check(x, y int, state CheckState, s Style) {
	cells, at := r.span(y, x, x+3)
	if at != x || len(cells) < 3 {
		return
	}
	mark := ' '
	if int(state) < len(checkRunes) {
		mark = checkRunes[state]
	}
	s.put(&cells[0], '[')
	s.put(&cells[1], mark)
	s.put(&cells[2], ']')
}
