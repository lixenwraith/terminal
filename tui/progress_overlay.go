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
	SpinnerBraille SpinnerStyle = iota // ⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏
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
	BarStyleBlock   BarStyle = iota // █░
	BarStyleShade                   // ▓▒░
	BarStyleArrow                   // =>-
	BarStyleDot                     // ●○
	BarStyleBracket                 // [###   ]
	BarStylePipe                    // |===  |
	BarStyleThin                    // ━╺
	BarStyleThick                   // ▰▱
)

// barRunes are each BarStyle's filled, partial and empty runes
var barRunes = [...][3]rune{
	BarStyleBlock:   {'█', '▌', '░'},
	BarStyleShade:   {'▓', '▒', '░'},
	BarStyleArrow:   {'=', '>', '-'},
	BarStyleDot:     {'●', '◐', '○'},
	BarStyleBracket: {'#', '#', ' '},
	BarStylePipe:    {'=', '=', ' '},
	BarStyleThin:    {'━', '╸', '╺'},
	BarStyleThick:   {'▰', '▰', '▱'},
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
	Fg           color.RGB
	Bg           color.RGB
	BarFg        color.RGB
	BarBg        color.RGB
	AccentFg     color.RGB // Spinner/highlight color
}

// DefaultProgressOpts returns sensible defaults
func DefaultProgressOpts(title, message string, ptype ProgressType) ProgressOverlayOpts {
	return ProgressOverlayOpts{
		Title:        title,
		Message:      message,
		Type:         ptype,
		Style:        ProgressStyleBox,
		SpinnerStyle: SpinnerBraille,
		BarStyle:     BarStyleBlock,
		ShowPercent:  true,
		Width:        40,
		Fg:           color.RGB{R: 220, G: 220, B: 220},
		Bg:           color.RGB{R: 30, G: 30, B: 40},
		BarFg:        color.RGB{R: 80, G: 160, B: 255},
		BarBg:        color.RGB{R: 50, G: 50, B: 60},
		AccentFg:     color.RGB{R: 100, G: 200, B: 255},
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

// progressFrames are each ProgressStyle's frame, and the colors and bar it
// puts in place of the opts'
var progressFrames = [...]struct {
	line          LineType
	shadow        bool
	accent, barFg color.RGB // where set
	block         bool      // the bar drawn in BarStyleBlock
}{
	ProgressStyleMinimal: {line: LineNone},
	ProgressStyleBox:     {line: LineSingle},
	ProgressStyleDouble:  {line: LineDouble},
	ProgressStyleRounded: {line: LineRounded},
	ProgressStyleShadow:  {line: LineSingle, shadow: true},
	ProgressStyleNeon:    {line: LineDouble, accent: color.RGB{G: 255, B: 200}, barFg: color.RGB{R: 255, B: 255}},
	ProgressStyleRetro:   {line: LineHeavy, block: true},
}

// ProgressOverlay renders centered progress overlay
func (r Region) ProgressOverlay(opts ProgressOverlayOpts) Region {
	if r.W < 10 || r.H < 5 {
		return Region{}
	}
	frame := progressFrames[ProgressStyleBox]
	if int(opts.Style) < len(progressFrames) {
		frame = progressFrames[opts.Style]
	}
	opts.AccentFg = cmp.Or(frame.accent, opts.AccentFg)
	opts.BarFg = cmp.Or(frame.barFg, opts.BarFg)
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
		r.shadow(overlay, shadowBg)
	}
	overlay.BoxFilled(frame.line, opts.Fg, opts.Bg)
	if opts.Title != "" {
		overlay.title((w-min(RuneLen(opts.Title)+2, w-4))/2, 0, w-4, opts.Title, Style{Fg: opts.AccentFg, Bg: opts.Bg, Attr: terminal.AttrBold})
	}

	content := overlay.Inset(1)
	text := Style{Fg: opts.Fg, Bg: opts.Bg}
	y := 0
	if kind.spins {
		if content.W > 2 {
			content.CellStyled(0, y, opts.SpinnerStyle.frame(opts.Frame), Style{Fg: opts.AccentFg, Bg: opts.Bg, Attr: terminal.AttrBold})
		}
		content.textCut(2, y, content.W-2, opts.Message, text)
		y++
	} else {
		if opts.Message != "" {
			content.textCut((content.W-min(RuneLen(opts.Message), content.W))/2, y, content.W, opts.Message, text)
			y++
		}
		if y < content.H {
			content.Sub(0, y, content.W, 1).progressBar(opts)
			y++
		}
	}

	if opts.Cancelable && y < content.H {
		hint := cmp.Or(opts.CancelKey, "Esc") + " to cancel"
		content.TextCenter(y, hint, color.RGB{R: 120, G: 120, B: 130}, opts.Bg, terminal.AttrDim)
	}
	return overlay
}

// progressBar draws the bar of a determinate, indeterminate or pulse
// overlay across the region's row, its percent and its ETA after it
func (r Region) progressBar(opts ProgressOverlayOpts) {
	if r.W < 3 || r.H < 1 {
		return
	}
	barW := r.W - 5*boolToInt(opts.ShowPercent)
	if opts.ShowETA != "" {
		barW -= RuneLen(opts.ShowETA) + 1
	}
	barW = max(barW, 3)

	set := barRunes[BarStyleBlock]
	if int(opts.BarStyle) < len(barRunes) {
		set = barRunes[opts.BarStyle]
	}
	fill, empty := Style{Fg: opts.BarFg, Bg: opts.Bg}, Style{Fg: opts.BarBg, Bg: opts.Bg}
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
		// The filled cells brighten to full and dim to half over 20 frames
		phase := (opts.Frame%20 + 20) % 20
		fill.Fg = color.Scale(opts.BarFg, 1-float64(max(phase-10, 10-phase))/20)
		full := int(float64(barW) * pct)
		r.run(0, 0, full, set[0], fill)
		r.run(full, 0, barW-full, set[2], empty)
	}
	if opts.ShowPercent {
		r.percent(barW, 0, 5, int(pct*100), Style{Fg: opts.Fg, Bg: opts.Bg})
	}
	if opts.ShowETA != "" {
		r.Text(r.W-RuneLen(opts.ShowETA), 0, opts.ShowETA, color.RGB{R: 150, G: 150, B: 160}, opts.Bg, terminal.AttrDim)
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
