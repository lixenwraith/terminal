package tui

import "cmp"

// BarSection represents one segment of a status bar
type BarSection struct {
	Label      string
	Value      string
	LabelStyle Style  // Unset, the theme's Muted
	ValueStyle Style  // Unset, the bar's text
	Spans      []Span // Where set, the value in place of Value, each span in its own style
	Priority   int    // Higher = survives truncation
}

// width is the cells the section takes: its label, gap cells where a value
// follows it, and its spans or its value
func (s BarSection) width(gap int) int {
	w := RuneLen(s.Value)
	if len(s.Spans) > 0 {
		w = 0
		for _, sp := range s.Spans {
			w += RuneLen(sp.Text)
		}
	}
	if s.Label == "" || w == 0 {
		gap = 0
	}
	return RuneLen(s.Label) + gap + w
}

// BarAlign specifies status bar alignment mode
type BarAlign uint8

const (
	BarAlignRight      BarAlign = iota // Pack sections from right
	BarAlignLeft                       // Pack sections from left
	BarAlignDistribute                 // Evenly space sections
	BarAlignCenter                     // Center all sections as a group
)

// BarOpts configures status bar rendering
type BarOpts struct {
	Separator string // Between sections; "", the theme's upright line between two spaces
	SepStyle  Style  // Unset, the theme's Border
	Align     BarAlign
	Padding   int // Left/right padding, default 1
	LabelGap  int // Cells between a section's label and its value
	Theme     Theme
}

// StatusBar renders a horizontal status bar on row y, on its theme's Bar
func (r Region) StatusBar(y int, sections []BarSection, opts BarOpts) {
	if y < 0 || y >= r.H || len(sections) == 0 {
		return
	}
	th := opts.Theme.Full()
	opts.Padding = cmp.Or(opts.Padding, 1)
	body := th.On(th.Bar)
	onBar := func(s, def Style) Style { return s.or(def).ink().On(th.Bar) }
	sep, label := th.Ink(th.Border, th.Bar), th.Faint(th.Muted, th.Bar)
	r.run(0, y, r.W, ' ', body)

	// Sections drop, the lowest priority first, until the rest fit
	dropped := make([]bool, len(sections))
	sepW := sepWidth(opts.Separator)
	total := -sepW
	for _, sec := range sections {
		total += sec.width(opts.LabelGap) + sepW
	}
	availW := r.W - opts.Padding*2
	kept := len(sections)
	for ; total > availW && kept > 1; kept-- {
		low := -1
		for i := range sections {
			if !dropped[i] && (low < 0 || sections[i].Priority < sections[low].Priority) {
				low = i
			}
		}
		dropped[low] = true
		total -= sections[low].width(opts.LabelGap) + sepW
	}

	x, gap := 0, sepW
	switch opts.Align {
	case BarAlignLeft:
		x = opts.Padding
	case BarAlignRight:
		x = max(r.W-opts.Padding-total, opts.Padding)
	case BarAlignDistribute:
		// The sections spread across the row, the space between them even
		x, gap = opts.Padding, 0
		if kept > 1 {
			gap = max((availW-total)/(kept-1)+sepW, 0)
		}
	case BarAlignCenter:
		x = max((r.W-total)/2, opts.Padding)
	}

	// Drawn in a row that ends at the padding, which cuts what overflows
	bar := r.Sub(0, y, r.W-opts.Padding, 1)
	first := true
	for i, sec := range sections {
		if dropped[i] {
			continue
		}
		if !first {
			if opts.Align != BarAlignDistribute {
				bar.separator(x, 0, opts.Separator, th.Glyphs.Line, onBar(opts.SepStyle, sep))
			}
			x += gap
		}
		first = false
		if at := bar.text(x, 0, sec.Label, onBar(sec.LabelStyle, label)); at > x {
			x = at + sec.width(opts.LabelGap) - sec.width(0)
		}
		if len(sec.Spans) == 0 {
			x = bar.text(x, 0, sec.Value, onBar(sec.ValueStyle, body))
			continue
		}
		for _, sp := range sec.Spans {
			x = bar.text(x, 0, sp.Text, onBar(sp.Style, body))
		}
	}
}

// QuickStatusBar renders simple label and value pairs right-aligned, a
// cell between each label and its value
func (r Region) QuickStatusBar(y int, pairs [][2]string, th Theme) {
	sections := make([]BarSection, len(pairs))
	for i, p := range pairs {
		sections[i] = BarSection{Label: p[0], Value: p[1]}
	}
	r.StatusBar(y, sections, BarOpts{LabelGap: 1, Theme: th})
}
