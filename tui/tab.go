package tui

import "cmp"

// TabBounds stores position and size of a rendered tab
type TabBounds struct {
	X, W int
}

// TabBarOpts configures tab bar rendering
type TabBarOpts struct {
	ActiveStyle   Style  // Unset, the theme's Accent on its Selected
	InactiveStyle Style  // Unset, the theme's Muted
	Separator     string // Between tabs; "", the theme's upright line between two spaces
	Padding       int    // Horizontal padding inside each tab; DefaultTabBarOpts sets 1
	Theme         Theme
}

// DefaultTabBarOpts returns sensible defaults
func DefaultTabBarOpts() TabBarOpts {
	return TabBarOpts{Padding: 1}
}

// sepWidth is the cells a separator takes, the theme's three
func sepWidth(sep string) int {
	return cmp.Or(RuneLen(sep), 3)
}

// separator draws sep in st from column x of row y: "", the line's upright
// between two spaces
func (r Region) separator(x, y int, sep string, line LineType, st Style) {
	if sep != "" {
		r.text(x, y, sep, st)
		return
	}
	r.run(x, y, 3, ' ', st)
	r.CellStyled(x+1, y, line.runes()[boxV], st)
}

// TabBar renders horizontal tab strip at row y
// Returns bounds of each tab for hit testing / navigation
func (r Region) TabBar(y int, titles []string, active int, opts TabBarOpts) []TabBounds {
	if y < 0 || y >= r.H || len(titles) == 0 {
		return nil
	}
	th := opts.Theme.Full()
	sepW := sepWidth(opts.Separator)
	on, off := opts.ActiveStyle.or(th.Ink(th.Accent, th.Selected)), opts.InactiveStyle.or(th.Muted)

	bounds := make([]TabBounds, len(titles))
	x := 0
	for i, title := range titles {
		if x >= r.W {
			break
		}
		w := min(RuneLen(title)+opts.Padding*2, r.W-x)
		bounds[i] = TabBounds{X: x, W: w}
		st := off
		if i == active {
			st = on
		}
		r.run(x, y, opts.Padding, ' ', st)
		r.text(x+opts.Padding, y, title, st)
		r.run(x+opts.Padding+RuneLen(title), y, opts.Padding, ' ', st)
		x += w
		if i < len(titles)-1 && x+sepW <= r.W {
			r.separator(x, y, opts.Separator, th.Glyphs.Line, th.Border)
			x += sepW
		}
	}
	return bounds
}

// TabBarCentered renders tab bar centered horizontally
func (r Region) TabBarCentered(y int, titles []string, active int, opts TabBarOpts) []TabBounds {
	if len(titles) == 0 {
		return nil
	}
	w := (len(titles) - 1) * sepWidth(opts.Separator)
	for _, title := range titles {
		w += RuneLen(title) + opts.Padding*2
	}
	x := max((r.W-w)/2, 0)
	bounds := r.Sub(x, y, w, 1).TabBar(0, titles, active, opts)
	for i := range bounds {
		bounds[i].X += x
	}
	return bounds
}
