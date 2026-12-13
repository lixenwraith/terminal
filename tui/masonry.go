package tui

// MasonryItem represents a single item in masonry layout
type MasonryItem struct {
	Key    string
	Height int
	Data   any
}

// MasonryLayout holds calculated position for an item
type MasonryLayout struct {
	X, Y, W, H int
	Item       MasonryItem
}

// MasonryOpts configures masonry layout
type MasonryOpts struct {
	Columns     int
	GapX        int // Columns between masonry columns
	GapY        int // Rows between stacked items
	MinColW     int
	Breakpoints map[int]int
}

// DefaultMasonryOpts returns sensible defaults
func DefaultMasonryOpts() MasonryOpts {
	return MasonryOpts{
		GapX:    2,
		GapY:    1,
		MinColW: 30,
		Breakpoints: map[int]int{
			140: 4,
			100: 3,
			60:  2,
		},
	}
}

// MasonryState manages masonry layout with viewport scroll
type MasonryState struct {
	Viewport *ViewportScroll
	Layouts  []MasonryLayout
}

// NewMasonryState creates masonry state
func NewMasonryState() *MasonryState {
	return &MasonryState{
		Viewport: NewViewportScroll(),
	}
}

// CalculateLayout computes item positions
func (m *MasonryState) CalculateLayout(items []MasonryItem, width int, opts MasonryOpts) {
	cols := opts.Columns
	if cols <= 0 {
		cols = m.autoColumns(width, opts)
	}

	gapX := max(opts.GapX, 0)
	gapY := max(opts.GapY, 0)

	colW := max((width-(cols-1)*gapX)/cols, 1)

	m.Layouts = m.Layouts[:0]
	var buf [8]int
	colHeights := buf[:0]
	if cols > len(buf) {
		colHeights = make([]int, 0, cols)
	}
	colHeights = colHeights[:cols]
	clear(colHeights)

	for _, item := range items {
		minCol := 0
		minH := colHeights[0]
		for i := 1; i < cols; i++ {
			if colHeights[i] < minH {
				minH = colHeights[i]
				minCol = i
			}
		}

		x := minCol * (colW + gapX)
		y := colHeights[minCol]

		m.Layouts = append(m.Layouts, MasonryLayout{
			X: x, Y: y, W: colW, H: item.Height,
			Item: item,
		})

		colHeights[minCol] += item.Height + gapY
	}

	totalH := 0
	for _, h := range colHeights {
		if h > totalH {
			totalH = h
		}
	}
	if totalH > 0 {
		totalH -= gapY
	}

	m.Viewport.ContentH = totalH
	clear(m.Layouts[len(m.Layouts):cap(m.Layouts)]) // no stale item's Data kept alive
}

func (m *MasonryState) autoColumns(width int, opts MasonryOpts) int {
	if opts.Breakpoints != nil {
		best := 1
		bestThresh := 0
		for thresh, cols := range opts.Breakpoints {
			if width >= thresh && thresh > bestThresh {
				best = cols
				bestThresh = thresh
			}
		}
		return best
	}

	if opts.MinColW <= 0 {
		return 1 // no width to fit columns by
	}
	return max(width/opts.MinColW, 1)
}

// SetViewport updates viewport height
func (m *MasonryState) SetViewport(h int) {
	m.Viewport.ViewportH = h
	m.Viewport.clamp()
}

// MasonryRenderFunc renders a single item
type MasonryRenderFunc func(region Region, layout MasonryLayout, contentOffset int)

// Masonry renders visible items via callback
func (r Region) Masonry(state *MasonryState, render MasonryRenderFunc) {
	state.SetViewport(r.H)

	for _, l := range state.Layouts {
		viewY, viewH, offset, visible := state.Viewport.ClipToViewport(l.Y, l.H)
		if !visible {
			continue
		}

		itemRegion := r.Sub(l.X, viewY, l.W, viewH)
		render(itemRegion, l, offset)
	}
}
