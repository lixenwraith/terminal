package tui

import "math"

// SparklineChars provides 8-level vertical resolution
var SparklineChars = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// SparklineOpts configures sparkline rendering
type SparklineOpts struct {
	Min, Max float64 // Range bounds, auto-scale if both 0
	Style    Style   // Unset, the theme's Accent color
	Gaps     bool    // A value at or under Min is blank, so a histogram's empty bin stands apart from its least
	Theme    Theme
}

// style is the line's: its own, or the theme's Accent color
func (o *SparklineOpts) style() Style {
	if !o.Style.IsZero() {
		return o.Style
	}
	return o.Theme.Full().Accent.colors()
}

// sparkScale maps values to SparklineChars over opts' bounds, or the
// values' least and greatest where both are 0
type sparkScale struct {
	lo, k float64 // the floor, and levels per unit above it
	gaps  bool
}

func newSparkScale(values []float64, opts SparklineOpts) sparkScale {
	lo, hi := opts.Min, opts.Max
	if lo == 0 && hi == 0 {
		// Over the finite values alone, so one NaN or infinity cannot flatten the line
		lo, hi = math.Inf(1), math.Inf(-1)
		for _, v := range values {
			if v-v != 0 { // NaN or infinite
				continue
			}
			if v < lo {
				lo = v
			}
			if v > hi {
				hi = v
			}
		}
		if lo > hi {
			lo, hi = 0, 0
		}
	}
	span := hi - lo
	if span == 0 {
		span = 1
	}
	return sparkScale{lo: lo, k: 7.99 / span, gaps: opts.Gaps}
}

// level is v's block, clamped to the range; with gaps, a value at or under
// the floor is a space
func (s sparkScale) level(v float64) rune {
	if s.gaps && v <= s.lo {
		return ' '
	}
	switch l := (v - s.lo) * s.k; {
	case l >= 7:
		return SparklineChars[7]
	case l > 0:
		return SparklineChars[int(l)]
	}
	return SparklineChars[0] // at or under the floor, or not a number
}

// Sparkline renders an inline graph of values, values are mapped to 8-level block characters
func (r Region) Sparkline(x, y, width int, values []float64, opts SparklineOpts) {
	if width <= 0 || len(values) == 0 {
		return
	}
	scale := newSparkScale(values, opts)
	// The last width values where there are more, the rest of the width the floor
	shown := values[max(0, len(values)-width):]
	cells, at := r.span(y, x, past(x, width))
	st := opts.style()
	floor, floorCh := st.dim(), scale.level(scale.lo)
	for i := range cells {
		if k := at - x + i; k < len(shown) {
			st.put(&cells[i], scale.level(shown[k]))
		} else {
			floor.put(&cells[i], floorCh)
		}
	}
}

// SparklineV renders vertical sparkline (bottom to top)
func (r Region) SparklineV(x, y, height int, values []float64, opts SparklineOpts) {
	if height <= 0 || len(values) == 0 {
		return
	}
	scale, st := newSparkScale(values, opts), opts.style()
	for i, v := range values[max(0, len(values)-height):] {
		r.CellStyled(x, y+height-1-i, scale.level(v), st)
	}
}
