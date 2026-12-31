package sixteen

import (
	"math"
	"testing"

	"github.com/lixenwraith/color"
)

const styles = Bold | Dim | Italic | Underline | Reverse

// console is what a Linux console draws of f on b under style, sent as a reset, the
// styles and the two colors: build_attr of its vt.c, as /dev/vcsa was read to hold it
func console(f, b, style uint8) (text, ground uint8) {
	bold := f >= 8 || style&Bold != 0
	text, ground = f&7, b&7
	switch {
	case style&Italic != 0:
		text = color.ANSIGreen
	case style&Underline != 0:
		text = color.ANSICyan
	case style&Dim != 0 && f < 8:
		text, bold = color.ANSIBrightBlack, false
	}
	if style&Reverse != 0 {
		text, ground = text&8|ground, text&7
	}
	if bold {
		text ^= 8
	}
	return text, ground
}

// contrast is WCAG's of two of the sixteen, in the shades a Linux console starts with
func contrast(a, b uint8) float64 {
	light := func(i uint8) float64 {
		c := [16]uint32{0, 0xaa0000, 0xaa00, 0xaa5500, 0xaa, 0xaa00aa, 0xaaaa, 0xaaaaaa,
			0x555555, 0xff5555, 0x55ff55, 0xffff55, 0x5555ff, 0xff55ff, 0x55ffff, 0xffffff}[i]
		sum := 0.05
		for k, part := range [3]float64{0.0722, 0.7152, 0.2126} {
			sum += part * math.Pow((float64(c>>(8*k)&255)/255+0.055)/1.055, 2.4)
		}
		return sum
	}
	return max(light(a), light(b)) / min(light(a), light(b))
}

// Whatever the colors a program names of the 256, and the styles, its text has a contrast
// of 3 on a console's framebuffer, and of 1.5 where the console has no bright color, as in
// VGA's text mode with a font of 512 glyphs; so has one in the terminal's own color
func TestATextIsReadOnAConsole(t *testing.T) {
	inks := []Ink{Own(color.ANSIWhite)}
	for i := 16; i < 256; i++ {
		inks = append(inks, Palette(uint8(i)))
	}
	var full, dark [16][16]float64
	for a := range uint8(16) {
		for b := range uint8(16) {
			full[a][b], dark[a][b] = contrast(a, b), contrast(a&7, b)
		}
	}
	for style := range styles + 1 {
		if style&^styles != 0 {
			continue
		}
		for i, fg := range inks {
			for k, bg := range inks {
				if k == 0 {
					bg = Own(color.ANSIBlack)
				}
				if i == k && i != 0 {
					continue // what is to be unseen
				}
				f, b, s := Show('a', fg, bg, style)
				if text, ground := console(f, b, s); full[text][ground] < 3 || dark[text][ground] < 1.5 {
					t.Fatalf("%+v on %+v under %#x goes as %d on %d under %#x: a console draws %d on %d", fg, bg, style, f, b, s, text, ground)
				}
			}
		}
	}
}

// Each kind of cell goes as said: a text by its hue, a color its program named as that
// but dimmed, a hidden text hidden, a picture's colors as they are but a pixel's bright
// one, and a style where the console's color for it is read
func TestWhatACellGoesAs(t *testing.T) {
	hex := func(v uint32) Ink { return RGB(color.RGB{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v)}) }
	white, black := Own(color.ANSIWhite), Own(color.ANSIBlack)
	for _, c := range []struct {
		what        string
		r           rune
		fg, bg      Ink
		style       uint8
		f, b, shown uint8
	}{
		{"a soft color", 'a', hex(0x87d7d7), hex(0x262626), 0, 14, 0, 0},
		{"a bold one", 'a', hex(0xff8787), hex(0x262626), Bold, 9, 0, Bold},
		{"black on a bright color", 'a', hex(0), hex(0x87d787), 0, 0, 2, 0},
		{"a gray", '|', hex(0x808080), hex(0x262626), 0, 7, 0, 0},
		{"a gray of the 256", 'a', Palette(240), black, 0, 7, 0, 0},
		{"a comment", 'a', hex(0x565f89), black, 0, 12, 0, 0},
		{"white on a bright yellow", 'a', hex(0xffffff), hex(0xffd700), 0, 15, 3, 0},
		{"the terminal's own on a yellow", 'a', white, hex(0xffd700), 0, 15, 3, 0},
		{"reversed", 'a', hex(0x262626), hex(0x808080), Reverse, 0, 7, Reverse},
		{"the terminal's own two", 'a', white, black, 0, 7, 0, 0},
		{"named colors", 'a', Palette(8), Palette(1), 0, 8, 1, 0},
		{"named ones that are the same", 'a', Palette(9), Palette(9), 0, 9, 9, 0},
		{"what is to be unseen", 'a', hex(0x808080), hex(0x808080), Bold | Underline, 0, 0, 0},

		{"dim", 'a', hex(0x87d7d7), black, Dim, 6, 0, 0},
		{"dim, the darker blue not read", 'a', hex(0x7aa2f7), black, Dim, 12, 0, 0},
		{"dim and bold", 'a', hex(0x87d7d7), black, Dim | Bold, 6, 0, 0},
		{"a named color dimmed", 'a', Palette(15), black, Dim, 7, 0, 0},
		{"a named white dimmed on a gray", 'a', Palette(15), Palette(7), Dim, 15, 7, 0},
		{"a named dark gray dimmed", 'a', Palette(8), black, Dim, 8, 0, 0},
		{"a named blue dimmed", 'a', Palette(12), black, Dim, 12, 0, 0},
		{"the terminal's own dimmed", 'a', white, black, Dim, 7, 0, 0},

		{"bold red on a gray", 'a', hex(0xc53b53), hex(0xd5d6db), Bold, 1, 7, 0},
		{"bold black on a gray", 'a', white, black, Bold | Reverse, 7, 0, Reverse},
		{"the bold black that is dark gray", 'a', Palette(0), Palette(0), Bold, 0, 0, Bold},
		{"underlined on black", 'a', hex(0xc0caf5), black, Underline, 15, 0, Underline},
		{"underlined on a cyan", 'a', hex(0x1a1b26), hex(0x7dcfff), Underline, 0, 6, 0},
		{"italic on a green", 'a', hex(0x1a1b26), hex(0x9ece6a), Italic, 0, 2, 0},
		{"a named bright color reversed", 'a', Palette(9), black, Reverse, 1, 15, Bold | Reverse},

		{"a block", '█', hex(0xffd75f), hex(0x262626), Underline, 11, 0, 0},
		{"a dot", '⠿', hex(0x808080), hex(0x262626), 0, 8, 0, 0},
		{"two pixels", '▀', hex(0xffd75f), hex(0xffd75f), Bold, 3, 3, 0},
		{"two pixels, the lower black", '▀', hex(0xffd75f), hex(0), 0, 3, 0, 0},
		{"two pixels the other way", '▄', hex(0xffd75f), hex(0x5fd7ff), 0, 3, 6, 0},
		{"a level", '▄', hex(0xffd75f), black, 0, 11, 0, 0},
		{"a level on a black", '▄', hex(0xffd75f), hex(0x1a1b26), 0, 11, 0, 0},
		{"named pixels", '▀', Palette(11), Palette(11), 0, 11, 11, 0},
	} {
		if f, b, s := Show(c.r, c.fg, c.bg, c.style); f != c.f || b != c.b || s != c.shown {
			t.Errorf("%s goes as %d on %d under %#x, want %d on %d under %#x", c.what, f, b, s, c.f, c.b, c.shown)
		}
	}
}
