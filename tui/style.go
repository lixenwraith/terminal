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
	Fg    color.RGB
	Bg    color.RGB
	Attr  terminal.Attr
	marks colorMark // the colors set though zero, which no cell has a bit for
}

// colorMark is a color of a Style that is set though zero: black
type colorMark uint8

const (
	markFg colorMark = 1 << iota // Fg is a color, though zero
	markBg                       // Bg is a color, though zero
)

// colorBits are the bits of Attr that say how to read Fg and Bg
const colorBits = terminal.AttrFgColor | terminal.AttrBgColor

// Span is a run of text in a style of its own, as a line drawn in several
// colors is a list of them
type Span struct {
	Text  string
	Style Style
}

// Opaque is s with its background drawn as it reads, a zero Bg black
func (s Style) Opaque() Style {
	s.marks |= markBg
	return s
}

// Inked is s with its foreground drawn as it reads, a zero Fg black: a
// surface whose own text is black
func (s Style) Inked() Style {
	s.marks |= markFg
	return s
}

// Transparent is s with no background, set even where nothing else of it is:
// black text on whatever is beneath
func (s Style) Transparent() Style {
	return Style{Fg: s.Fg, Attr: s.Attr &^ terminal.AttrBgColor, marks: markFg}
}

// ANSI is a foreground of the ANSI 16, in the terminal's shade of it
func ANSI(i uint8, attr terminal.Attr) Style {
	return Style{Fg: color.RGB{R: i}, Attr: terminal.AttrFg256 | attr}
}

// OnANSI is s on a background of the ANSI 16
func (s Style) OnANSI(i uint8) Style {
	s.Bg, s.Attr, s.marks = color.RGB{R: i}, s.Attr&^terminal.AttrBgColor|terminal.AttrBg256, s.marks&^markBg
	return s
}

// hasBg reports whether s draws a background of its own
func (s Style) hasBg() bool {
	return s.Bg != (color.RGB{}) || s.Attr&terminal.AttrBgColor != 0 || s.marks&markBg != 0
}

// hasFg reports whether s names a foreground of its own
func (s Style) hasFg() bool {
	return s.Fg != (color.RGB{}) || s.Attr&terminal.AttrFgColor != 0 || s.marks&markFg != 0
}

// put writes ch in s to c; with no background of its own s keeps c's, bits
// and all
func (s Style) put(c *terminal.Cell, ch rune) {
	if !s.hasBg() {
		c.Rune, c.Fg, c.Attrs = ch, s.Fg, s.Attr|c.Attrs&terminal.AttrBgColor
		return
	}
	*c = terminal.Cell{Rune: ch, Fg: s.Fg, Bg: s.Bg, Attrs: s.Attr}
}

// dim is s's colors, color bits and all, dimmed: a separator beside text in s
func (s Style) dim() Style {
	return Style{Fg: s.Fg, Bg: s.Bg, Attr: s.Attr&colorBits | terminal.AttrDim, marks: s.marks}
}

// colors is s's colors, color bits and all, without its other attributes
func (s Style) colors() Style {
	return Style{Fg: s.Fg, Bg: s.Bg, Attr: s.Attr & colorBits, marks: s.marks}
}

// ink is s's foreground and attributes with no background: s drawn on
// whatever is beneath
func (s Style) ink() Style {
	return Style{Fg: s.Fg, Attr: s.Attr &^ terminal.AttrBgColor, marks: s.marks &^ markBg}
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
	out := Style{Fg: s.Fg, Bg: s.Bg, Attr: s.Attr | bg.Attr&terminal.AttrStyle, marks: s.marks}
	if bg.hasBg() {
		out.Bg, out.Attr = bg.Bg, out.Attr&^terminal.AttrBgColor|bg.Attr&terminal.AttrBgColor
		out.marks = out.marks&^markBg | bg.marks&markBg
	}
	if bg.Attr&terminal.AttrReverse != 0 && bg.Bg == (color.RGB{}) && bg.Attr&terminal.AttrBg256 == 0 && bg.marks&markBg == 0 {
		out.Fg, out.Attr = bg.Fg, bg.Attr&terminal.AttrFgColor|out.Attr&terminal.AttrBgColor|bg.Attr&terminal.AttrStyle
		out.marks = bg.marks&markFg | out.marks&markBg
		if !bg.hasFg() {
			out.Attr |= terminal.AttrFgDefault
		}
	}
	return out
}
