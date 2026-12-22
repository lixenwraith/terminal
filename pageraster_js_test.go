//go:build js && wasm

package terminal_test

import (
	"os"
	"regexp"
	"syscall/js"
	"testing"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/atlas"
	"github.com/lixenwraith/terminal/glyph"
)

// TestAPageDrawsALineOnTheRastersPixels: at any cell size web/page.js draws each
// underline, a strikethrough and the cursor's underline and bar on the pixels glyph's
// raster has them on
func TestAPageDrawsALineOnTheRastersPixels(t *testing.T) {
	src, err := os.ReadFile("web/page.js")
	if err != nil {
		t.Fatal(err)
	}
	fn := regexp.MustCompile(`(?s)\n    function lineBars\(.*?\n    }\n`).Find(src)
	if fn == nil {
		t.Fatal("web/page.js has no lineBars")
	}
	lineBars := js.Global().Call("eval", "("+string(fn)+")")
	raster := glyph.NewRaster(atlas.Hack().Strike(24))
	for cw := 1; cw <= 40; cw++ {
		for _, ch := range []int{cw, 2 * cw, 2*cw + 1, 3 * cw} {
			raster.SetCell(cw, ch)
			for kind, line := range []struct {
				attrs  terminal.Attr
				cursor terminal.CursorShape
			}{{attrs: terminal.AttrUnderline}, {attrs: terminal.AttrUnderlineDouble}, {attrs: terminal.AttrUnderlineCurly},
				{attrs: terminal.AttrUnderlineDotted}, {attrs: terminal.AttrStrikethrough},
				{cursor: terminal.CursorUnderline}, {cursor: terminal.CursorBar}} {
				raster.SetCursor(terminal.Cursor{Visible: line.cursor != 0, Shape: line.cursor})
				raster.Sync()
				raster.Flush([]terminal.Cell{{Rune: ' ', Fg: color.RGB{R: 255}, Attrs: line.attrs}}, 1, 1)
				got, bars := make([]byte, cw*ch), lineBars.Invoke(kind, cw, ch)
				for i := range bars.Length() {
					at := func(k int) int { return bars.Index(i).Index(k).Int() }
					for y := at(1); y < at(1)+at(3); y++ {
						for x := at(0); x < at(0)+at(2); x++ {
							got[y*cw+x] = 255
						}
					}
				}
				for i, set := range got {
					if raster.Pix()[4*i] != set {
						t.Fatalf("a %dx%d cell's line %d: the page has pixel %d,%d at %d, the raster at %d", cw, ch, kind, i%cw, i/cw, set, raster.Pix()[4*i])
					}
				}
			}
		}
	}
}
