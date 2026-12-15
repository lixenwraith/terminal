package tui

// PaneOpts configures pane rendering
type PaneOpts struct {
	Title   string
	Border  LineType // LineNone, the theme's
	Focused bool     // the border is drawn in the theme's Focus
	Theme   Theme
}

// Pane fills the region in its theme's Text and draws its border, the title
// on the top edge, and returns the region inside the border
func (r Region) Pane(opts PaneOpts) Region {
	if r.W < 3 || r.H < 3 {
		return r.Sub(1, 1, 0, 0)
	}
	th := opts.Theme.Full()
	border := th.Border
	if opts.Focused {
		border = th.Focus
	}
	r.FillStyle(th.Text)
	r.BoxStyle(opts.Border.or(th.Glyphs.Line), border)
	if opts.Title != "" {
		r.title(2, 0, r.W-4, opts.Title, th.Accent, th.Glyphs.Cut)
	}
	// The title sits on the border, so the content is all the inside
	return r.Inset(1)
}

// TitledPane fills the region in the theme's Text under a title row, the
// title centered on it, and returns the rows below. In focus the title row
// is drawn as a selected one, which shows in every color tier.
func (r Region) TitledPane(title string, focused bool, th Theme) Region {
	th = th.Full()
	r.FillStyle(th.Text)
	head, st := r.Sub(0, 0, r.W, 1), th.Muted
	if focused {
		st = th.Ink(th.Accent, th.Selected)
		head.rect(' ', th.On(th.Selected))
	}
	head.textCut(max((r.W-RuneLen(title))/2, 0), 0, r.W, title, st, th.Glyphs.Cut)
	return r.Sub(0, 1, r.W, r.H-1)
}
