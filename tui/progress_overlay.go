package tui

import (
	"cmp"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// ProgressType specifies progress indicator variant
type ProgressType uint8

const (
	ProgressSpinner       ProgressType = iota // Animated spinner
	ProgressDeterminate                       // Bar with percentage
	ProgressIndeterminate                     // Marquee animation
	ProgressPulse                             // Pulsing bar
	ProgressDots                              // Animated dots
)

// ProgressStyle defines visual appearance
type ProgressStyle uint8

const (
	ProgressStyleMinimal ProgressStyle = iota // Text only
	ProgressStyleBox                          // Single border
	ProgressStyleDouble                       // Double border
	ProgressStyleRounded                      // Rounded border
	ProgressStyleShadow                       // Box with shadow
	ProgressStyleNeon                         // Bright colors
	ProgressStyleRetro                        // Block characters
)

// SpinnerStyle defines spinner animation type
type SpinnerStyle uint8

const (
	SpinnerTheme   SpinnerStyle = iota // the theme's Glyphs.Spinner; there, SpinnerBraille
	SpinnerBraille                     // ⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏
	SpinnerDots                        // ⣾⣽⣻⢿⡿⣟⣯⣷
	SpinnerLine                        // |/-\
	SpinnerBlock                       // ▖▘▝▗
	SpinnerCircle                      // ◐◓◑◒
	SpinnerArc                         // ◜◠◝◞◡◟
	SpinnerBounce                      // ⠁⠂⠄⠂
	SpinnerGrow                        // ▁▃▄▅▆▇█▇▆▅▄▃
)

// spinnerRunes are each SpinnerStyle's frames
var spinnerRunes = [...][]rune{
	SpinnerTheme:   []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"),
	SpinnerBraille: []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"),
	SpinnerDots:    []rune("⣾⣽⣻⢿⡿⣟⣯⣷"),
	SpinnerLine:    []rune(`|/-\`),
	SpinnerBlock:   []rune("▖▘▝▗"),
	SpinnerCircle:  []rune("◐◓◑◒"),
	SpinnerArc:     []rune("◜◠◝◞◡◟"),
	SpinnerBounce:  []rune("⠁⠂⠄⠂"),
	SpinnerGrow:    []rune("▁▃▄▅▆▇█▇▆▅▄▃"),
}

// frame is the spinner's rune at an animation frame; an unknown style spins
// as SpinnerBraille
func (s SpinnerStyle) frame(n int) rune {
	if int(s) >= len(spinnerRunes) {
		s = SpinnerBraille
	}
	f := spinnerRunes[s]
	n %= len(f)
	if n < 0 {
		n = -n
	}
	return f[n]
}

// BarStyle defines progress bar appearance
type BarStyle uint8

const (
	BarStyleTheme   BarStyle = iota // the theme's Fill and Rest
	BarStyleBlock                   // █░
	BarStyleShade                   // ▓▒░
	BarStyleArrow                   // =>-
	BarStyleDot                     // ●○
	BarStyleBracket                 // [###   ]
	BarStylePipe                    // |===  |
	BarStyleThin                    // ━╺
	BarStyleThick                   // ▰▱
)

// barRunes are each BarStyle's filled, head and empty runes, the head 0
// where the bar ends on a filled cell; BarStyleTheme's are its theme's
var barRunes = [...][3]rune{
	BarStyleBlock:   {'█', 0, '░'},
	BarStyleShade:   {'▓', '▒', '░'},
	BarStyleArrow:   {'=', '>', '-'},
	BarStyleDot:     {'●', '◐', '○'},
	BarStyleBracket: {'#', 0, ' '},
	BarStylePipe:    {'=', 0, ' '},
	BarStyleThin:    {'━', '╸', '╺'},
	BarStyleThick:   {'▰', 0, '▱'},
}

// ProgressOverlayOpts configures progress overlay
type ProgressOverlayOpts struct {
	Title        string
	Message      string
	Type         ProgressType
	Style        ProgressStyle
	SpinnerStyle SpinnerStyle
	BarStyle     BarStyle
	Progress     float64 // 0.0-1.0 for determinate
	Frame        int     // Animation frame counter
	ShowPercent  bool    // Show percentage text
	ShowETA      string  // Optional ETA string
	Width        int     // Overlay width, 0 = auto
	Cancelable   bool    // Show cancel hint
	CancelKey    string  // e.g., "Esc"
	Theme        Theme
}

// DefaultProgressOpts returns sensible defaults
func DefaultProgressOpts(title, message string, ptype ProgressType) ProgressOverlayOpts {
	return ProgressOverlayOpts{
		Title:       title,
		Message:     message,
		Type:        ptype,
		Style:       ProgressStyleBox,
		ShowPercent: true,
		Width:       40,
	}
}

// progressTypes are what each ProgressType draws: a spinner beside the
// message, or a bar under it with its percent or not
var progressTypes = [...]struct{ spins, percent bool }{
	ProgressSpinner:       {spins: true},
	ProgressDeterminate:   {percent: true},
	ProgressIndeterminate: {},
	ProgressPulse:         {percent: true},
	ProgressDots:          {spins: true},
}

// progressFrames are each ProgressStyle's frame: its line, the theme's where
// themed; its shadow; its border in the accent; its bar in BarStyleBlock
var progressFrames = [...]struct {
	line                          LineType
	themed, shadow, bright, block bool
}{
	ProgressStyleMinimal: {},
	ProgressStyleBox:     {themed: true},
	ProgressStyleDouble:  {line: LineDouble},
	ProgressStyleRounded: {line: LineRounded},
	ProgressStyleShadow:  {themed: true, shadow: true},
	ProgressStyleNeon:    {line: LineDouble, bright: true},
	ProgressStyleRetro:   {line: LineHeavy, block: true},
}

// ProgressOverlay renders a centered progress overlay on its theme's
// Raised, its title, spinner and bar in the theme's Accent
func (r Region) ProgressOverlay(opts ProgressOverlayOpts) Region {
	if r.W < 10 || r.H < 5 {
		return Region{}
	}
	th := opts.Theme.Full()
	opts.Theme = th
	frame := progressFrames[ProgressStyleBox]
	if int(opts.Style) < len(progressFrames) {
		frame = progressFrames[opts.Style]
	}
	if frame.themed {
		frame.line = th.Glyphs.Line
	}
	if frame.block {
		opts.BarStyle = BarStyleBlock
	}
	var kind struct{ spins, percent bool }
	if int(opts.Type) < len(progressTypes) {
		kind = progressTypes[opts.Type]
	}
	opts.ShowPercent = opts.ShowPercent && kind.percent

	// The frame around a row for the spinner and the message, or for the
	// message and the bar, and one for the cancel hint; the title is on the frame
	w := min(cmp.Or(opts.Width, 40), r.W-4)
	rows := 1 + boolToInt(!kind.spins && opts.Message != "") + boolToInt(opts.Cancelable)
	overlay := Center(r, w, min(2+rows, r.H-2))
	if frame.shadow {
		r.Shadow(overlay, th.Shadow)
	}
	text, accent, border := th.On(th.Raised), th.Ink(th.Accent, th.Raised), th.Ink(th.Border, th.Raised)
	if frame.bright {
		border = accent
	}
	overlay.FillStyle(text)
	overlay.BoxStyle(frame.line, border)
	if opts.Title != "" {
		overlay.title((w-min(RuneLen(opts.Title)+2, w-4))/2, 0, w-4, opts.Title, accent, th.Glyphs.Cut)
	}

	content := overlay.Inset(1)
	y := 0
	if kind.spins {
		if content.W > 2 {
			spin := opts.SpinnerStyle
			if spin == SpinnerTheme {
				spin = th.Glyphs.Spinner
			}
			content.CellStyled(0, y, spin.frame(opts.Frame), accent)
		}
		content.textCut(2, y, content.W-2, opts.Message, text, th.Glyphs.Cut)
		y++
	} else {
		if opts.Message != "" {
			content.textCut((content.W-min(RuneLen(opts.Message), content.W))/2, y, content.W, opts.Message, text, th.Glyphs.Cut)
			y++
		}
		if y < content.H {
			content.Sub(0, y, content.W, 1).progressBar(opts)
			y++
		}
	}

	if opts.Cancelable && y < content.H {
		hint := cmp.Or(opts.CancelKey, "Esc") + " to cancel"
		content.text((content.W-RuneLen(hint))/2, y, hint, th.Faint(th.Muted, th.Raised))
	}
	return overlay
}

// progressBar draws the bar of a determinate, indeterminate or pulse
// overlay across the region's row, its percent and its ETA after it;
// opts.Theme is full
func (r Region) progressBar(opts ProgressOverlayOpts) {
	if r.W < 3 || r.H < 1 {
		return
	}
	th := &opts.Theme
	barW := r.W - 5*boolToInt(opts.ShowPercent)
	if opts.ShowETA != "" {
		barW -= RuneLen(opts.ShowETA) + 1
	}
	barW = max(barW, 3)

	set := [3]rune{th.Glyphs.Fill, 0, th.Glyphs.Rest}
	if opts.BarStyle != BarStyleTheme && int(opts.BarStyle) < len(barRunes) {
		set = barRunes[opts.BarStyle]
	}
	fill, empty := th.Ink(th.Accent.colors(), th.Raised), th.Track
	if !empty.hasBg() {
		empty = th.Ink(empty, th.Raised)
	}
	pct := unit(opts.Progress)
	switch opts.Type {
	case ProgressDeterminate:
		r.bar(0, 0, barW, pct, set, fill, empty)
	case ProgressIndeterminate:
		// A marquee a quarter of the bar wide, bouncing between its ends
		pos := opts.Frame % (barW * 2)
		if pos >= barW {
			pos = barW*2 - pos - 1
		}
		r.run(0, 0, barW, set[2], empty)
		r.run(pos, 0, min(max(barW/4, 2), barW-pos), set[0], fill)
	case ProgressPulse:
		// The filled cells brighten to full and dim to half over 20 frames: a
		// true color by its shade, a palette's or the terminal's own by Dim
		phase := (opts.Frame%20 + 20) % 20
		level := 1 - float64(max(phase-10, 10-phase))/20
		switch {
		case fill.Attr&terminal.AttrFgColor == 0:
			fill.Fg = color.Scale(fill.Fg, level)
		case level < 0.75:
			fill.Attr |= terminal.AttrDim
		}
		full := int(float64(barW) * pct)
		r.run(0, 0, full, set[0], fill)
		r.run(full, 0, barW-full, set[2], empty)
	}
	if opts.ShowPercent {
		r.percent(barW, 0, 5, int(pct*100), th.On(th.Raised))
	}
	if opts.ShowETA != "" {
		r.text(r.W-RuneLen(opts.ShowETA), 0, opts.ShowETA, th.Faint(th.Muted, th.Raised))
	}
}

// ProgressState manages progress overlay state
type ProgressState struct {
	Visible  bool
	Opts     ProgressOverlayOpts
	Frame    int
	Progress float64
}

// NewProgressState creates progress overlay state
func NewProgressState(opts ProgressOverlayOpts) *ProgressState {
	return &ProgressState{
		Visible:  true,
		Opts:     opts,
		Progress: opts.Progress,
	}
}

// Tick advances animation frame
func (p *ProgressState) Tick() {
	p.Frame++
	p.Opts.Frame = p.Frame
}

// SetProgress updates progress value (0.0-1.0)
func (p *ProgressState) SetProgress(pct float64) {
	p.Progress = pct
	p.Opts.Progress = pct
}

// SetMessage updates message text
func (p *ProgressState) SetMessage(msg string) {
	p.Opts.Message = msg
}

// SetETA updates ETA string
func (p *ProgressState) SetETA(eta string) {
	p.Opts.ShowETA = eta
}

// Complete marks progress as done
func (p *ProgressState) Complete() {
	p.Progress = 1.0
	p.Opts.Progress = 1.0
}

// Dismiss hides the progress overlay
func (p *ProgressState) Dismiss() {
	p.Visible = false
}

// Show displays the progress overlay
func (p *ProgressState) Show() {
	p.Visible = true
}
