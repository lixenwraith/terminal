package tui

import (
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// ModalOpts configures modal overlay rendering
type ModalOpts struct {
	Title    string
	Hint     string // Right-aligned on the top edge, giving way to the title
	Border   LineType
	BorderFg color.RGB
	TitleFg  color.RGB
	HintFg   color.RGB
	Bg       color.RGB
}

// Modal fills region with background, draws border with title/hint, returns content region
func (r Region) Modal(opts ModalOpts) Region {
	if r.W < 5 || r.H < 3 {
		return r.Sub(1, 1, 0, 0)
	}

	r.Fill(opts.Bg)
	r.Box(opts.Border, opts.BorderFg)
	end := 1 // the column after the title
	if opts.Title != "" {
		end = r.title((r.W-min(RuneLen(opts.Title)+2, r.W-4))/2, 0, r.W-4, opts.Title, Style{Fg: opts.TitleFg, Bg: opts.Bg, Attr: terminal.AttrBold})
	}
	// The hint, padded as the title is, ends a line's cell short of the right
	// corner in at most a third of the width; the title keeps its room, and
	// the hint is cut to what is left beside it, or dropped
	if n := RuneLen(opts.Hint); n > 0 {
		// Some of its text shows, or the whole of a one-rune hint
		if w := min(n, r.W/3, r.W-5-end); w >= min(n, 2) {
			w += 2
			r.title(r.W-2-w, 0, w, opts.Hint, Style{Fg: opts.HintFg, Bg: opts.Bg})
		}
	}
	return r.Inset(1)
}
