package tui

import "cmp"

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

// ToastOpts configures toast rendering
type ToastOpts struct {
	Message  string
	Severity ToastSeverity
	Position ToastPosition
	Style    ToastStyle
	ShowIcon bool
	MinWidth int // Minimum width for floating toasts, 0 = auto
	MaxWidth int // Maximum width, 0 = region width
	Padding  int // Horizontal padding, default 1
	MarginX  int // Margin from edge for floating positions
	MarginY  int // Margin from edge for floating positions
	Theme    Theme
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

// severity is a toast severity's ink and mark in the theme, an unknown one
// drawn as information
func (th *Theme) severity(s ToastSeverity) (Style, rune) {
	switch s {
	case ToastSuccess:
		return th.Success, th.Glyphs.Success
	case ToastWarning:
		return th.Warning, th.Glyphs.Warning
	case ToastError:
		return th.Error, th.Glyphs.Failure
	}
	return th.Accent, th.Glyphs.Info
}

// toastFrame is a toast's background bar, or its border and shadow, the
// border the theme's line where it names none
type toastFrame struct {
	fill, boxed, shadow bool
	line                LineType
}

// toastFrames are each ToastStyle's frame
var toastFrames = [...]toastFrame{
	ToastStyleMinimal: {},
	ToastStyleBar:     {fill: true},
	ToastStyleBox:     {boxed: true},
	ToastStyleRounded: {boxed: true, line: LineRounded},
	ToastStyleDouble:  {boxed: true, line: LineDouble},
	ToastStyleShadow:  {boxed: true, shadow: true},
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

// Toast renders a toast message overlay on its theme's Raised, its mark and
// border in the severity's ink, and returns the region it occupies for hit
// testing
func (r Region) Toast(opts ToastOpts) Region {
	if r.W < 5 || r.H < 1 || opts.Message == "" {
		return Region{}
	}
	th := opts.Theme.Full()
	ink, icon := th.severity(opts.Severity)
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

	content, body := toast, th.On(th.Raised)
	switch {
	case frame.shadow:
		r.Shadow(toast, th.Shadow)
		fallthrough
	case frame.boxed:
		toast.FillStyle(body)
		toast.BoxStyle(frame.line.or(th.Glyphs.Line), th.Ink(ink.colors(), th.Raised))
		content = toast.Inset(1)
	case frame.fill:
		toast.FillStyle(body)
	}

	x := opts.Padding
	if opts.ShowIcon {
		content.CellStyled(x, 0, icon, th.Ink(ink, th.Raised))
	}
	x += 2 * boolToInt(opts.ShowIcon)
	content.textCut(x, 0, content.W-x-opts.Padding, opts.Message, body, th.Glyphs.Cut)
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
