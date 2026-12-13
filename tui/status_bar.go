package tui

import (
	"cmp"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// BarSection represents one segment of a status bar
type BarSection struct {
	Label      string
	Value      string
	LabelStyle Style
	ValueStyle Style
	Spans      []Span // Where set, the value in place of Value, each span in its own style
	Priority   int    // Higher = survives truncation
}

// width is the cells the section takes: its label, and its spans or its value
func (s BarSection) width() int {
	if len(s.Spans) == 0 {
		return RuneLen(s.Label) + RuneLen(s.Value)
	}
	w := RuneLen(s.Label)
	for _, sp := range s.Spans {
		w += RuneLen(sp.Text)
	}
	return w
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
	Separator string // Between sections, default " │ "
	SepStyle  Style  // Separator styling
	Bg        color.RGB
	Align     BarAlign
	Padding   int // Left/right padding, default 1
}

// DefaultBarOpts returns sensible defaults
func DefaultBarOpts() BarOpts {
	return BarOpts{
		Separator: " │ ",
		SepStyle:  Style{Fg: color.RGB{R: 80, G: 80, B: 100}},
		Padding:   1,
		Align:     BarAlignRight,
	}
}

// StatusBar renders horizontal status bar on row y
func (r Region) StatusBar(y int, sections []BarSection, opts BarOpts) {
	if y < 0 || y >= r.H || len(sections) == 0 {
		return
	}
	opts.Separator = cmp.Or(opts.Separator, " │ ")
	opts.Padding = cmp.Or(opts.Padding, 1)
	r.run(0, y, r.W, ' ', Style{Bg: opts.Bg})

	// Sections drop, the lowest priority first, until the rest fit
	dropped := make([]bool, len(sections))
	sepW := RuneLen(opts.Separator)
	total := -sepW
	for _, sec := range sections {
		total += sec.width() + sepW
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
		total -= sections[low].width() + sepW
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
				bar.text(x, 0, opts.Separator, onBar(opts.SepStyle))
			}
			x += gap
		}
		first = false
		x = bar.text(x, 0, sec.Label, onBar(sec.LabelStyle))
		if len(sec.Spans) == 0 {
			x = bar.text(x, 0, sec.Value, onBar(sec.ValueStyle))
			continue
		}
		for _, sp := range sec.Spans {
			x = bar.text(x, 0, sp.Text, onBar(sp.Style))
		}
	}
}

// onBar is s drawn on the bar's background, whatever its own
func onBar(s Style) Style {
	return Style{Fg: s.Fg, Attr: s.Attr &^ terminal.AttrBgColor}
}

// QuickStatusBar renders simple label:value pairs right-aligned
func (r Region) QuickStatusBar(y int, pairs [][2]string, labelFg, valueFg, bg color.RGB) {
	sections := make([]BarSection, len(pairs))
	for i, p := range pairs {
		sections[i] = BarSection{
			Label:      p[0],
			Value:      p[1],
			LabelStyle: Style{Fg: labelFg},
			ValueStyle: Style{Fg: valueFg},
		}
	}
	r.StatusBar(y, sections, BarOpts{
		Bg:    bg,
		Align: BarAlignRight,
	})
}
