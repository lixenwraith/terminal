package tui

import (
	"cmp"

	"github.com/lixenwraith/terminal"
)

// TabBounds stores position and size of a rendered tab
type TabBounds struct {
	X, W int
}

// TabBarOpts configures tab bar rendering
type TabBarOpts struct {
	ActiveStyle   Style
	InactiveStyle Style
	Separator     string // Between tabs, default " │ "
	Padding       int    // Horizontal padding inside each tab; DefaultTabBarOpts sets 1
}

// DefaultTabBarOpts returns sensible defaults
func DefaultTabBarOpts() TabBarOpts {
	return TabBarOpts{
		ActiveStyle:   Style{Attr: terminal.AttrBold | terminal.AttrReverse},
		InactiveStyle: Style{Attr: terminal.AttrNone},
		Separator:     " │ ",
		Padding:       1,
	}
}

// TabBar renders horizontal tab strip at row y
// Returns bounds of each tab for hit testing / navigation
func (r Region) TabBar(y int, titles []string, active int, opts TabBarOpts) []TabBounds {
	if y < 0 || y >= r.H || len(titles) == 0 {
		return nil
	}
	opts.Separator = cmp.Or(opts.Separator, " │ ")
	sepW := RuneLen(opts.Separator)
	sep := opts.InactiveStyle.dim()

	bounds := make([]TabBounds, len(titles))
	x := 0
	for i, title := range titles {
		if x >= r.W {
			break
		}
		w := min(RuneLen(title)+opts.Padding*2, r.W-x)
		bounds[i] = TabBounds{X: x, W: w}
		st := opts.InactiveStyle
		if i == active {
			st = opts.ActiveStyle
		}
		r.run(x, y, opts.Padding, ' ', st)
		r.text(x+opts.Padding, y, title, st)
		r.run(x+opts.Padding+RuneLen(title), y, opts.Padding, ' ', st)
		x += w
		if i < len(titles)-1 && x+sepW <= r.W {
			r.text(x, y, opts.Separator, sep)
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
	opts.Separator = cmp.Or(opts.Separator, " │ ")
	w := (len(titles) - 1) * RuneLen(opts.Separator)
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
