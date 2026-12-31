package tui

import (
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// ButtonOpts configures a button
type ButtonOpts struct {
	Focused  bool // Drawn in the theme's ButtonFocus behind its Pointer
	Disabled bool // Drawn in the theme's ButtonOff, whatever its focus
	Danger   bool // A destructive choice: in focus, on the color of the theme's Error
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
		st, mark = th.danger(), th.Glyphs.Pointer
	case opts.Focused:
		st, mark = th.On(th.ButtonFocus), th.Glyphs.Pointer
	}
	b := r.Sub(x, y, RuneLen(label)+2, 1)
	b.CellStyled(0, 0, mark, st)
	b.text(1, 0, label, st)
	b.CellStyled(b.W-1, 0, ' ', st)
	return b
}

// danger is a destructive button in focus: Error reversed, or on one of the ANSI 16
// the white or black read there, as a terminal's own black is not on red
func (th *Theme) danger() Style {
	if e := th.Error; e.Attr&terminal.AttrFg256 != 0 && e.Fg.R < 16 {
		return ANSI(color.Legible16(color.ANSIBrightWhite, e.Fg.R), e.Attr&terminal.AttrStyle).OnANSI(e.Fg.R)
	}
	return Style{Fg: th.Error.Fg, Attr: th.Error.Attr&^terminal.AttrBgColor | terminal.AttrReverse, marks: markFg}
}
