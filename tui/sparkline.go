package tui

import "github.com/lixenwraith/terminal"

// SparklineChars provides 8-level vertical resolution
var SparklineChars = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// SparklineOpts configures sparkline rendering
type SparklineOpts struct {
	Min, Max float64 // Range bounds, auto-scale if both 0
	Style    Style
	Gaps     bool // A value at or under Min is blank, so a histogram's empty bin stands apart from its least
}

// sparkRange is the floor values are drawn from and the span over it: opts'
// bounds, or the values' least and greatest where both are 0
func sparkRange(values []float64, opts SparklineOpts) (lo, span float64) {
	lo, hi := opts.Min, opts.Max
	if lo == 0 && hi == 0 {
		lo, hi = values[0], values[0]
		for _, v := range values {
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	if span = hi - lo; span == 0 {
		span = 1
	}
	return lo, span
}

// sparkRune is v's block over the range, clamped to it; with gaps, a value at
// or under the floor is a space
func sparkRune(v, lo, span float64, gaps bool) rune {
	if gaps && v <= lo {
		return ' '
	}
	return SparklineChars[min(int(max(0, min(1, (v-lo)/span))*7.99), 7)]
}

// Sparkline renders an inline graph of values, values are mapped to 8-level block characters
func (r Region) Sparkline(x, y, width int, values []float64, opts SparklineOpts) {
	if y < 0 || y >= r.H || width <= 0 || len(values) == 0 {
		return
	}
	lo, span := sparkRange(values, opts)
	// The last width values where there are more
	sampled := values[max(0, len(values)-width):]
	for i, v := range sampled {
		if x+i >= r.W {
			break
		}
		r.Cell(x+i, y, sparkRune(v, lo, span, opts.Gaps), opts.Style.Fg, opts.Style.Bg, opts.Style.Attr)
	}
	// Pad remaining width as the floor if values shorter than width
	for i := len(sampled); i < width && x+i < r.W; i++ {
		r.Cell(x+i, y, sparkRune(lo, lo, span, opts.Gaps), opts.Style.Fg, opts.Style.Bg, terminal.AttrDim)
	}
}

// SparklineV renders vertical sparkline (bottom to top)
func (r Region) SparklineV(x, y, height int, values []float64, opts SparklineOpts) {
	if x < 0 || x >= r.W || height <= 0 || len(values) == 0 {
		return
	}
	lo, span := sparkRange(values, opts)
	sampled := values[max(0, len(values)-height):]
	// Render bottom-up
	for i, v := range sampled {
		yPos := y + height - 1 - i
		if yPos < y || yPos >= r.H {
			continue
		}
		r.Cell(x, yPos, sparkRune(v, lo, span, opts.Gaps), opts.Style.Fg, opts.Style.Bg, opts.Style.Attr)
	}
}
