package tui

// ListItem represents a single row in a scrollable list
type ListItem struct {
	Indent     int        // Left padding in cells
	Icon       rune       // Expand indicator or bullet, 0 = none
	IconStyle  Style      // Unset, the theme's Muted
	Check      CheckState // CheckHidden draws no box
	CheckStyle Style      // Unset, the row's text style
	Text       string
	TextStyle  Style  // Unset, the theme's Text
	Spans      []Span // Where set, the row's text in place of Text, each span in its own style, cut at the row's end
	RowStyle   Style  // The row's own surface, unset for none; the cursor's covers it
}

// ListOpts configures list rendering
type ListOpts struct {
	IconWidth int  // Width reserved for icon, default 2
	Idle      bool // The list is out of focus: its cursor row is the theme's Idle
	Theme     Theme
}

// List renders scrollable list items within region, the cursor's row on the
// theme's Selected, and returns the number of rows rendered. A row with no
// surface of its own keeps the background beneath it.
func (r Region) List(items []ListItem, cursor, scroll int, opts ListOpts) int {
	th := opts.Theme.Full()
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
		surface := th.row(item.RowStyle, scroll+y == cursor, opts.Idle)
		text := th.On(surface)
		r.run(0, y, r.W, ' ', text)

		x := item.Indent
		if item.Icon != 0 {
			r.CellStyled(x, y, item.Icon, item.IconStyle.or(th.Ink(th.Muted, surface)).over(surface))
		}
		x += iconW
		if item.Check != CheckHidden {
			r.check(x, y, item.Check, item.CheckStyle.or(text).over(surface))
			x += 4
		}

		if len(item.Spans) > 0 {
			for _, s := range item.Spans {
				x = r.text(x, y, s.Text, s.Style.over(surface))
			}
			continue
		}
		r.textCut(x, y, r.W-x, item.Text, item.TextStyle.or(text).over(surface), th.Glyphs.Cut)
	}
	return y
}

// row is the surface of a list's or a tree's row: its own, or under the
// cursor the theme's Selected, Idle while the widget is out of focus
func (th *Theme) row(own Style, cursor, idle bool) Style {
	switch {
	case cursor && idle:
		return th.Idle
	case cursor:
		return th.Selected
	}
	return own
}

// CheckState is a checkbox's state; its zero draws no box
type CheckState uint8

const (
	CheckHidden  CheckState = iota // no box
	CheckNone                      // [ ]
	CheckPartial                   // [o]
	CheckFull                      // [x]
	CheckPlus                      // [+]
)

// checkRunes are each CheckState's mark between its brackets
var checkRunes = [...]rune{CheckNone: ' ', CheckPartial: 'o', CheckFull: 'x', CheckPlus: '+'}

// Checkbox draws a checkbox indicator in the theme's Text
func (r Region) Checkbox(x, y int, state CheckState, th Theme) {
	r.check(x, y, state, th.Full().Text.ink())
}

// check draws state's box from column x of row y where all three cells fit
func (r Region) check(x, y int, state CheckState, s Style) {
	cells, at := r.span(y, x, x+3)
	if at != x || len(cells) < 3 || state == CheckHidden {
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
