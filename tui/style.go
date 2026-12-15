package tui

import (
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// Style bundles foreground, background, and attributes for text rendering.
// Attr's color bits say how to read Fg and Bg: a palette index in R, or the
// terminal's own color. A zero Fg or Bg is unset, which for Bg keeps the
// cell's, until Inked or Opaque says it is black. The zero Style is unset: a
// widget draws its theme's role in its place.
type Style struct {
	Fg   color.RGB
	Bg   color.RGB
	Attr terminal.Attr
}

// Marks in a Style's Attr that no cell holds: put drops them
const (
	markFg terminal.Attr = 1 << 14 // Fg is a color, though zero
	markBg terminal.Attr = 1 << 15 // Bg is a color, though zero

	marks     = markFg | markBg
	fgBits    = terminal.AttrFgColor | markFg
	bgBits    = terminal.AttrBgColor | markBg
	colorBits = fgBits | bgBits
)

// Span is a run of text in a style of its own, as a line drawn in several
// colors is a list of them
type Span struct {
	Text  string
	Style Style
}

// Opaque is s with its background drawn as it reads, a zero Bg black
func (s Style) Opaque() Style {
	s.Attr |= markBg
	return s
}

// Inked is s with its foreground drawn as it reads, a zero Fg black: a
// surface whose own text is black
func (s Style) Inked() Style {
	s.Attr |= markFg
	return s
}

// Transparent is s with no background, set even where nothing else of it is:
// black text on whatever is beneath
func (s Style) Transparent() Style {
	return Style{Fg: s.Fg, Attr: s.Attr&^bgBits | markFg}
}

// ANSI is a foreground of the ANSI 16, in the terminal's shade of it
func ANSI(i uint8, attr terminal.Attr) Style {
	return Style{Fg: color.RGB{R: i}, Attr: terminal.AttrFg256 | attr}
}

// OnANSI is s on a background of the ANSI 16
func (s Style) OnANSI(i uint8) Style {
	s.Bg, s.Attr = color.RGB{R: i}, s.Attr&^bgBits|terminal.AttrBg256
	return s
}

// hasBg reports whether s draws a background of its own
func (s Style) hasBg() bool {
	return s.Bg != (color.RGB{}) || s.Attr&bgBits != 0
}

// hasFg reports whether s names a foreground of its own
func (s Style) hasFg() bool {
	return s.Fg != (color.RGB{}) || s.Attr&fgBits != 0
}

// put writes ch in s to c; with no background of its own s keeps c's, bits
// and all
func (s Style) put(c *terminal.Cell, ch rune) {
	if !s.hasBg() {
		c.Rune, c.Fg, c.Attrs = ch, s.Fg, s.Attr&^marks|c.Attrs&terminal.AttrBgColor
		return
	}
	*c = terminal.Cell{Rune: ch, Fg: s.Fg, Bg: s.Bg, Attrs: s.Attr &^ marks}
}

// dim is s's colors, color bits and all, dimmed: a separator beside text in s
func (s Style) dim() Style {
	return Style{Fg: s.Fg, Bg: s.Bg, Attr: s.Attr&colorBits | terminal.AttrDim}
}

// colors is s's colors, color bits and all, without its other attributes
func (s Style) colors() Style {
	return Style{Fg: s.Fg, Bg: s.Bg, Attr: s.Attr & colorBits}
}

// ink is s's foreground and attributes with no background: s drawn on
// whatever is beneath
func (s Style) ink() Style {
	return Style{Fg: s.Fg, Attr: s.Attr &^ bgBits}
}

// over is s drawn over a surface already filled: s as it reads where it has
// a background of its own, else on the surface's
func (s Style) over(surface Style) Style {
	if s.hasBg() {
		return s
	}
	return s.On(surface)
}

// or is s, or def where s is unset
func (s Style) or(def Style) Style {
	if s == (Style{}) {
		return def
	}
	return s
}

// IsZero reports whether s is unset
func (s Style) IsZero() bool {
	return s == Style{}
}

// On returns s drawn on bg: s's foreground, bg's background (s's own where
// bg has none), and the attributes of both. On a reverse bg with no
// background color, s keeps only its background, with bg's foreground (the
// terminal's own where bg names none) and bg's styles: a reversed cell's
// background is its foreground (a console's keeps its intensity), so mixed
// styles would break the bar.
func (s Style) On(bg Style) Style {
	out := Style{Fg: s.Fg, Bg: s.Bg, Attr: s.Attr | bg.Attr&terminal.AttrStyle}
	if bg.hasBg() {
		out.Bg, out.Attr = bg.Bg, out.Attr&^bgBits|bg.Attr&bgBits
	}
	if bg.Attr&terminal.AttrReverse != 0 && bg.Bg == (color.RGB{}) && bg.Attr&(terminal.AttrBg256|markBg) == 0 {
		out.Fg, out.Attr = bg.Fg, bg.Attr&fgBits|out.Attr&bgBits|bg.Attr&terminal.AttrStyle
		if !bg.hasFg() {
			out.Attr |= terminal.AttrFgDefault
		}
	}
	return out
}
