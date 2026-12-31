// Package sixteen has a cell be read on a text console, for terminal and inline
// alike. A console shows a background in one of eight colors, and draws a style as a
// color: bold the bright one, dim a dark gray whatever the text's, italic green and
// underline cyan. The bright ones it may lack as well (color.Legible16).
package sixteen

import "github.com/lixenwraith/color"

// The styles Show reads, by the bits that terminal.Attr and inline.Attribute have
// them in; any other passes through it
const (
	Bold      uint8 = 1 << 0
	Dim       uint8 = 1 << 1
	Italic    uint8 = 1 << 2
	Underline uint8 = 1 << 3
	Reverse   uint8 = 1 << 5
)

// Ink is a color as one of the sixteen
type Ink struct {
	Index uint8
	Named bool   // its program's own choice among them, which stays
	Own   bool   // the terminal's own, taken for white on black
	of    uint32 // the color it was, none for those two
}

// Own is the terminal's own color, which a console has as index
func Own(index uint8) Ink { return Ink{Index: index, Own: true} }

// Palette is a color of the 256
func Palette(i uint8) Ink {
	if i < 16 {
		return Ink{Index: i, Named: true}
	}
	return Ink{Index: color.Xterm256To16(i), of: 1<<25 | uint32(i)}
}

// RGB is a 24-bit color
func RGB(c color.RGB) Ink {
	return Ink{Index: color.RGBTo16(c), of: 1<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)}
}

// Show is the colors and the style that show r in fg on bg under style, each color by
// its hue. A text not read on what is behind it takes the color that is, but one its
// program named, or drew in the color behind it to hide it. Dim is the darker color,
// where that is read; another style goes where the color it stands for is read.
func Show(r rune, fg, bg Ink, style uint8) (uint8, uint8, uint8) {
	text, ground := &fg, &bg
	if style&Reverse != 0 {
		text, ground = ground, text
	}
	behind := ground.Index
	// Reversed, a background's brightness would go to the text
	if !ground.Named || style&Reverse != 0 {
		ground.Index &= 7
	}
	if lit := text.Index | style&Bold<<3; style&Dim != 0 && lit > 8 && read(lit-8, ground.Index) {
		text.Index, style = lit-8, style&^Bold
	}
	style &^= Dim
	switch {
	case paints(r):
		style &^= Italic | Underline
		// Two pixels, of which the background has no bright color; '▄' is a bar's level
		// too, beside others of its color, and so a pixel over a color alone
		if !text.Named && (r == '▀' || r == '▄' && !ground.Own && behind != color.ANSIBlack) {
			text.Index, style = text.Index&7, style&^Bold
		}
	case text.of != 0 && text.of == ground.of:
		text.Index, style = ground.Index, style&^(Bold|Italic|Underline)
	default:
		if !text.Named {
			text.Index = color.Legible16(text.Index, ground.Index)
		}
		style = told(text.Index, ground.Index, style)
	}
	if style&Reverse != 0 && text.Index >= 8 { // a background has no brightness, and bold gives it
		style |= Bold
	}
	return fg.Index, bg.Index, style
}

// told is style less what would hide a text: bold where the brighter color is not read
// and the text's own is, black's among them, a dark gray; italic and underline where
// their color is not
func told(text, ground, style uint8) uint8 {
	if text < 8 && read(text, ground) && (text == color.ANSIBlack || !read(text|8, ground)) {
		style &^= Bold
	}
	bright := style & Bold << 3
	for _, k := range [...]struct{ style, as uint8 }{{Italic, color.ANSIGreen}, {Underline, color.ANSICyan}} {
		if reversed := style&Reverse != 0; reversed && !read(text|bright, k.as) || !reversed && !read(k.as|bright, ground) {
			style &^= k.style
		}
	}
	return style
}

func read(text, ground uint8) bool { return color.Legible16(text, ground) == text }

// paints is whether r fills a part of its cell, as the blocks, braille and the symbols
// for legacy computing do: a picture's, whose colors stay beside each other as they are
func paints(r rune) bool {
	return r >= 0x2580 && r <= 0x259f || r >= 0x2800 && r <= 0x28ff || r >= 0x1fb00 && r <= 0x1fbae
}
