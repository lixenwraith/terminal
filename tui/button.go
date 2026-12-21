package tui

import "github.com/lixenwraith/terminal"

// ButtonOpts configures a button
type ButtonOpts struct {
	Focused  bool // Drawn in the theme's ButtonFocus behind its Pointer
	Disabled bool // Drawn in the theme's ButtonOff, whatever its focus
	Danger   bool // A destructive choice: in focus, the theme's Error reversed
	Theme    Theme
}

// Button draws label as a button from column x of row y, a cell of padding
// each side, and returns the region it covers: a mouse press is the
// button's where the region Contains it. In focus its left cell holds the
// theme's Pointer, so the choice reads without color.
func (r Region) Button(x, y int, label string, opts ButtonOpts) Region {
	th := opts.Theme.Full()
	st, mark := th.On(th.Button), ' '
	switch {
	case opts.Disabled:
		st = th.On(th.ButtonOff)
	case opts.Focused && opts.Danger:
		st, mark = Style{Fg: th.Error.Fg, Attr: th.Error.Attr&^terminal.AttrBgColor | terminal.AttrReverse, marks: markFg}, th.Glyphs.Pointer
	case opts.Focused:
		st, mark = th.On(th.ButtonFocus), th.Glyphs.Pointer
	}
	b := r.Sub(x, y, RuneLen(label)+2, 1)
	b.CellStyled(0, 0, mark, st)
	b.text(1, 0, label, st)
	b.CellStyled(b.W-1, 0, ' ', st)
	return b
}
