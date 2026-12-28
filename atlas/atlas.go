// Package atlas is the font an application hands its renderer: Hack as outlines, alone or
// with its bold and its italics, which a window, a view or a page draws at any size, and as
// a web font, which a page's browser draws what comes before that with. The application
// imports it and no renderer does, so a binary carries what it names. LICENSE is
// Hack's and DejaVu's, whose glyphs stand in where Hack has none.
package atlas

import (
	_ "embed"
	"sync"

	"github.com/lixenwraith/terminal/glyph"
)

//go:embed hack.bin
var hackBin []byte

//go:embed hack-bold.bin
var hackBoldBin []byte

//go:embed hack-italic.bin
var hackItalicBin []byte

//go:embed hack-bolditalic.bin
var hackBoldItalicBin []byte

//go:embed hack.woff2
var hackWeb []byte

// The fonts, each parsed at its first call: a variable initialized with a parse
// would keep every file in every binary
var (
	hackOnce, familyOnce sync.Once
	hack, family         *glyph.Font
)

// Hack is the regular face, from a cell of 6x12 on and its own 12x24, every rune of the font a
// cell draws as itself and, for those it lacks, DejaVu Sans Mono's: a bold or an italic cell is
// drawn regular
func Hack() *glyph.Font {
	hackOnce.Do(func() { hack = parse(hackBin) })
	return hack
}

// HackFamily is Hack with its Bold, Italic and BoldItalic, each the runes it draws
// otherwise than the regular: some 360 KB more in the binary that calls it
func HackFamily() *glyph.Font {
	familyOnce.Do(func() {
		family = parse(hackBin) // its own, as Hack's has no other face
		family.Bold, family.Italic, family.BoldItalic = parse(hackBoldBin), parse(hackItalicBin), parse(hackBoldItalicBin)
	})
	return family
}

func parse(file []byte) *glyph.Font {
	font, err := glyph.Parse(file)
	if err != nil {
		panic("atlas: " + err.Error())
	}
	return font
}

// HackWeb is Hack's runes as a woff2, what terminal.PageConfig.Font takes, of which
// a page's browser makes the bold and the italics; the caller leaves it as it is
func HackWeb() []byte { return hackWeb }
