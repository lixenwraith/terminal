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

// TestAPageDrawsALineOnTheRastersPixels: at any size of cell web/page.js draws each
// underline, a strikethrough and the cursor's underline, bar and hollow block on the pixels glyph's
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
	for cw := 6; cw <= 40; cw++ {
		for _, ch := range []int{2 * cw, 2*cw + 1} {
			raster := glyph.NewRaster(atlas.Hack().Strike(ch))
			for kind, line := range []struct {
				attrs  terminal.Attr
				cursor terminal.CursorShape
				half   int // the cell of a pair compared
			}{{attrs: terminal.AttrUnderline}, {attrs: terminal.AttrUnderlineDouble}, {attrs: terminal.AttrUnderlineCurly},
				{attrs: terminal.AttrUnderlineDotted}, {attrs: terminal.AttrStrikethrough},
				{cursor: terminal.CursorUnderline}, {cursor: terminal.CursorBar}, {cursor: terminal.CursorHollow},
				{cursor: terminal.CursorHollow}, {cursor: terminal.CursorHollow, half: 1}} {
				raster.SetCursor(terminal.Cursor{Visible: line.cursor != 0, Shape: line.cursor})
				cells := []terminal.Cell{{Rune: ' ', Fg: color.RGB{R: 255}, Attrs: line.attrs}}
				if kind > 7 { // black on black, where the cursor alone shows
					cells = []terminal.Cell{{Rune: '一', Attrs: terminal.AttrWide}, {Attrs: terminal.AttrSpacer}}
				}
				raster.Flush(cells, len(cells), 1)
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
					if has := raster.Pix()[4*(i/cw*len(cells)*cw+line.half*cw+i%cw)]; has != set {
						t.Fatalf("a %dx%d cell's line %d: the page has pixel %d,%d at %d, the raster at %d", cw, ch, kind, i%cw, i/cw, set, has)
					}
				}
			}
		}
	}
}
