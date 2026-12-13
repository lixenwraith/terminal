package tui

import (
	"cmp"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// ToastPosition specifies where toast renders
type ToastPosition uint8

const (
	ToastBottom      ToastPosition = iota // Full-width bar at bottom
	ToastTop                              // Full-width bar at top
	ToastBottomRight                      // Floating box bottom-right
	ToastBottomLeft                       // Floating box bottom-left
	ToastTopRight                         // Floating box top-right
	ToastTopLeft                          // Floating box top-left
	ToastCenter                           // Centered floating box
)

// ToastSeverity defines message type for styling
type ToastSeverity uint8

const (
	ToastInfo    ToastSeverity = iota // Default, neutral
	ToastSuccess                      // Green, positive
	ToastWarning                      // Yellow, caution
	ToastError                        // Red, failure
)

// ToastStyle defines visual appearance
type ToastStyle uint8

const (
	ToastStyleMinimal ToastStyle = iota // No border, just text
	ToastStyleBar                       // Full-width background bar
	ToastStyleBox                       // Bordered box
	ToastStyleRounded                   // Rounded border box
	ToastStyleDouble                    // Double-line border
	ToastStyleShadow                    // Box with shadow effect
)

// ToastIcons for severity levels
var ToastIcons = [...]rune{
	ToastInfo:    'ℹ',
	ToastSuccess: '✓',
	ToastWarning: '⚠',
	ToastError:   '✗',
}

// ToastColors default colors per severity
var ToastColors = [...]struct{ Fg, Bg, Icon color.RGB }{
	ToastInfo: {
		Fg:   color.RGB{R: 200, G: 200, B: 200},
		Bg:   color.RGB{R: 40, G: 40, B: 50},
		Icon: color.RGB{R: 100, G: 150, B: 255},
	},
	ToastSuccess: {
		Fg:   color.RGB{R: 220, G: 255, B: 220},
		Bg:   color.RGB{R: 30, G: 60, B: 30},
		Icon: color.RGB{R: 80, G: 220, B: 80},
	},
	ToastWarning: {
		Fg:   color.RGB{R: 255, G: 240, B: 200},
		Bg:   color.RGB{R: 60, G: 50, B: 20},
		Icon: color.RGB{R: 255, G: 200, B: 60},
	},
	ToastError: {
		Fg:   color.RGB{R: 255, G: 220, B: 220},
		Bg:   color.RGB{R: 60, G: 25, B: 25},
		Icon: color.RGB{R: 255, G: 80, B: 80},
	},
}

// ToastOpts configures toast rendering
type ToastOpts struct {
	Message    string
	Severity   ToastSeverity
	Position   ToastPosition
	Style      ToastStyle
	ShowIcon   bool
	MinWidth   int // Minimum width for floating toasts, 0 = auto
	MaxWidth   int // Maximum width, 0 = region width
	Padding    int // Horizontal padding, default 1
	MarginX    int // Margin from edge for floating positions
	MarginY    int // Margin from edge for floating positions
	CustomFg   color.RGB
	CustomBg   color.RGB
	CustomIcon color.RGB
}

// DefaultToastOpts returns sensible defaults
func DefaultToastOpts(message string, severity ToastSeverity) ToastOpts {
	return ToastOpts{
		Message:  message,
		Severity: severity,
		Position: ToastBottom,
		Style:    ToastStyleBar,
		ShowIcon: true,
		Padding:  1,
		MarginX:  2,
		MarginY:  1,
	}
}

// toastFrame is a toast's background bar, or its border and shadow
type toastFrame struct {
	fill, boxed, shadow bool
	line                LineType
}

// toastFrames are each ToastStyle's frame
var toastFrames = [...]toastFrame{
	ToastStyleMinimal: {},
	ToastStyleBar:     {fill: true},
	ToastStyleBox:     {boxed: true, line: LineSingle},
	ToastStyleRounded: {boxed: true, line: LineRounded},
	ToastStyleDouble:  {boxed: true, line: LineDouble},
	ToastStyleShadow:  {boxed: true, line: LineSingle, shadow: true},
}

// toastPlaces are where each ToastPosition puts a toast on either axis, its
// start Left and its end Right, and whether it spans the width; a centered
// toast keeps no margin
var toastPlaces = [...]struct {
	h, v Align
	full bool
}{
	ToastBottom:      {v: AlignRight, full: true},
	ToastTop:         {v: AlignLeft, full: true},
	ToastBottomRight: {h: AlignRight, v: AlignRight},
	ToastBottomLeft:  {h: AlignLeft, v: AlignRight},
	ToastTopRight:    {h: AlignRight, v: AlignLeft},
	ToastTopLeft:     {h: AlignLeft, v: AlignLeft},
	ToastCenter:      {h: AlignCenter, v: AlignCenter},
}

// place is the offset of size aligned within outer, margin from the edge it
// is aligned to
func place(a Align, outer, size, margin int) int {
	return (outer-size)*alignShift[a]/2 + margin*(1-alignShift[a])
}

// Toast renders a toast message overlay
// Returns the region occupied by the toast for hit testing
func (r Region) Toast(opts ToastOpts) Region {
	if r.W < 5 || r.H < 1 || opts.Message == "" {
		return Region{}
	}
	var colors struct{ Fg, Bg, Icon color.RGB }
	if int(opts.Severity) < len(ToastColors) {
		colors = ToastColors[opts.Severity]
	}
	fg, bg := cmp.Or(opts.CustomFg, colors.Fg), cmp.Or(opts.CustomBg, colors.Bg)
	iconFg := cmp.Or(opts.CustomIcon, colors.Icon)
	frame := toastFrame{}
	if int(opts.Style) < len(toastFrames) {
		frame = toastFrames[opts.Style]
	}
	pos := toastPlaces[ToastBottom]
	if int(opts.Position) < len(toastPlaces) {
		pos = toastPlaces[opts.Position]
	}
	opts.Padding = cmp.Or(opts.Padding, 1)

	border := 2 * boolToInt(frame.boxed)
	w := 2*boolToInt(opts.ShowIcon) + RuneLen(opts.Message) + opts.Padding*2 + border
	h := 1 + border
	w = min(w, r.W)
	if opts.MaxWidth > 0 {
		w = min(w, opts.MaxWidth)
	}
	w = max(w, opts.MinWidth)
	mx, my := opts.MarginX, opts.MarginY
	if pos.full || pos.h == AlignCenter {
		mx, my = 0, 0
	}
	if pos.full {
		w = r.W
	}
	toast := r.Sub(max(place(pos.h, r.W, w, mx), 0), max(place(pos.v, r.H, h, my), 0), w, h)

	content := toast
	switch {
	case frame.shadow:
		r.shadow(toast, shadowBg)
		fallthrough
	case frame.boxed:
		toast.BoxFilled(frame.line, fg, bg)
		content = toast.Inset(1)
	case frame.fill:
		toast.Fill(bg)
	}

	x := opts.Padding
	if opts.ShowIcon && int(opts.Severity) < len(ToastIcons) {
		content.CellStyled(x, 0, ToastIcons[opts.Severity], Style{Fg: iconFg, Bg: bg, Attr: terminal.AttrBold})
	}
	x += 2 * boolToInt(opts.ShowIcon)
	content.textCut(x, 0, content.W-x-opts.Padding, opts.Message, Style{Fg: fg, Bg: bg})
	return toast
}

// ToastState manages toast lifecycle
type ToastState struct {
	Visible    bool
	Opts       ToastOpts
	FramesLeft int // Countdown to auto-dismiss, -1 = persistent
}

// NewToastState creates a toast that auto-dismisses after frames
// Use frames=-1 for persistent toast
func NewToastState(opts ToastOpts, frames int) *ToastState {
	return &ToastState{
		Visible:    true,
		Opts:       opts,
		FramesLeft: frames,
	}
}

// Tick decrements frame counter, returns true if toast should dismiss
func (t *ToastState) Tick() bool {
	if !t.Visible {
		return false
	}
	if t.FramesLeft < 0 {
		return false // Persistent
	}
	t.FramesLeft--
	if t.FramesLeft <= 0 {
		t.Visible = false
		return true
	}
	return false
}

// Dismiss hides the toast
func (t *ToastState) Dismiss() {
	t.Visible = false
}

// Show displays a new toast
func (t *ToastState) Show(opts ToastOpts, frames int) {
	t.Opts = opts
	t.FramesLeft = frames
	t.Visible = true
}
