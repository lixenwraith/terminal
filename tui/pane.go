package tui

import (
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// PaneOpts configures pane rendering
type PaneOpts struct {
	Title    string
	Border   LineType
	BorderFg color.RGB
	Bg       color.RGB
	TitleFg  color.RGB
}

// Pane draws bordered pane with optional title on its top edge, and returns
// the region inside the border
func (r Region) Pane(opts PaneOpts) Region {
	if r.W < 3 || r.H < 3 {
		return r.Sub(1, 1, 0, 0)
	}

	r.Fill(opts.Bg)
	r.Box(opts.Border, opts.BorderFg)
	if opts.Title != "" {
		r.title(2, 0, r.W-4, opts.Title, Style{Fg: opts.TitleFg, Bg: opts.Bg, Attr: terminal.AttrBold})
	}
	// The title sits on the border, so the content is all the inside
	return r.Inset(1)
}

// TitledPane fills region with background, draws centered title at top, returns content region
// Content region starts at row 1 with full width
func (r Region) TitledPane(title string, titleFg, bg color.RGB) Region {
	r.Fill(bg)
	if title != "" && r.H > 0 {
		r.TextCenter(0, title, titleFg, bg, terminal.AttrBold)
	}
	if r.H <= 1 {
		return r.Sub(0, 0, r.W, 0)
	}
	return r.Sub(0, 1, r.W, r.H-1)
}

// TitledPaneFocused is TitledPane with focus-dependent background
func (r Region) TitledPaneFocused(title string, titleFg, bg, focusBg color.RGB, focused bool) Region {
	if focused {
		bg = focusBg
	}
	return r.TitledPane(title, titleFg, bg)
}
