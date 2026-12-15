package tui

// ModalOpts configures modal overlay rendering
type ModalOpts struct {
	Title  string
	Hint   string   // Right-aligned on the top edge, giving way to the title
	Border LineType // LineNone, the theme's
	Theme  Theme
}

// Modal fills the region in its theme's Raised and draws its border with the
// title and the hint on it, and returns the region inside
func (r Region) Modal(opts ModalOpts) Region {
	if r.W < 5 || r.H < 3 {
		return r.Sub(1, 1, 0, 0)
	}
	th := opts.Theme.Full()
	r.FillStyle(th.On(th.Raised))
	r.BoxStyle(opts.Border.or(th.Glyphs.Line), th.Ink(th.Border, th.Raised))
	end := 1 // the column after the title
	if opts.Title != "" {
		end = r.title((r.W-min(RuneLen(opts.Title)+2, r.W-4))/2, 0, r.W-4, opts.Title, th.Ink(th.Accent, th.Raised), th.Glyphs.Cut)
	}
	// The hint, padded as the title is, ends a line's cell short of the right
	// corner in at most a third of the width; the title keeps its room, and
	// the hint is cut to what is left beside it, or dropped
	if n := RuneLen(opts.Hint); n > 0 {
		// Some of its text shows, or the whole of a one-rune hint
		if w := min(n, r.W/3, r.W-5-end); w >= min(n, 2) {
			w += 2
			r.title(r.W-2-w, 0, w, opts.Hint, th.Faint(th.Muted, th.Raised), th.Glyphs.Cut)
		}
	}
	return r.Inset(1)
}
