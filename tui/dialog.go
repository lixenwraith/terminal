package tui

import (
	"cmp"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// ConfirmResult represents dialog outcome
type ConfirmResult uint8

const (
	ConfirmPending ConfirmResult = iota
	ConfirmYes
	ConfirmNo
	ConfirmCancel
)

// ConfirmState holds confirmation dialog state
type ConfirmState struct {
	FocusYes bool // true = Yes focused, false = No focused
	Result   ConfirmResult
}

// NewConfirmState creates dialog state with default selection
func NewConfirmState(defaultYes bool) *ConfirmState {
	return &ConfirmState{
		FocusYes: defaultYes,
		Result:   ConfirmPending,
	}
}

// Toggle switches focus between Yes and No
func (c *ConfirmState) Toggle() {
	c.FocusYes = !c.FocusYes
}

// Confirm selects currently focused button
func (c *ConfirmState) Confirm() {
	if c.FocusYes {
		c.Result = ConfirmYes
	} else {
		c.Result = ConfirmNo
	}
}

// SelectYes directly selects Yes
func (c *ConfirmState) SelectYes() {
	c.Result = ConfirmYes
}

// SelectNo directly selects No
func (c *ConfirmState) SelectNo() {
	c.Result = ConfirmNo
}

// Cancel cancels the dialog
func (c *ConfirmState) Cancel() {
	c.Result = ConfirmCancel
}

// HandleKey processes input, returns true if dialog should close
func (c *ConfirmState) HandleKey(key terminal.Key, r rune) bool {
	switch key {
	case terminal.KeyLeft, terminal.KeyRight, terminal.KeyTab:
		c.Toggle()
		return false
	case terminal.KeyEnter:
		c.Confirm()
		return true
	case terminal.KeyEscape:
		c.Cancel()
		return true
	case terminal.KeyRune:
		switch r {
		case 'y', 'Y':
			c.SelectYes()
			return true
		case 'n', 'N':
			c.SelectNo()
			return true
		case 'h':
			c.FocusYes = true
			return false
		case 'l':
			c.FocusYes = false
			return false
		}
	}
	return false
}

// ConfirmOpts configures confirmation dialog
type ConfirmOpts struct {
	Title       string
	Message     string
	YesLabel    string // Default "Yes"
	NoLabel     string // Default "No"
	Destructive bool   // Style Yes as warning
	Style       ConfirmStyle
}

// ConfirmStyle defines dialog colors
type ConfirmStyle struct {
	BorderFg      color.RGB
	TitleFg       color.RGB
	MessageFg     color.RGB
	Bg            color.RGB
	ButtonFg      color.RGB
	ButtonBg      color.RGB
	ButtonFocusFg color.RGB
	ButtonFocusBg color.RGB
	DestructiveFg color.RGB
	DestructiveBg color.RGB
}

// DefaultConfirmStyle returns default dialog colors
func DefaultConfirmStyle() ConfirmStyle {
	return ConfirmStyle{
		BorderFg:      color.RGB{R: 100, G: 100, B: 120},
		TitleFg:       color.RGB{R: 255, G: 255, B: 255},
		MessageFg:     color.RGB{R: 200, G: 200, B: 200},
		Bg:            color.RGB{R: 30, G: 30, B: 40},
		ButtonFg:      color.RGB{R: 180, G: 180, B: 180},
		ButtonBg:      color.RGB{R: 50, G: 50, B: 60},
		ButtonFocusFg: color.RGB{R: 255, G: 255, B: 255},
		ButtonFocusBg: color.RGB{R: 60, G: 80, B: 120},
		DestructiveFg: color.RGB{R: 255, G: 255, B: 255},
		DestructiveBg: color.RGB{R: 180, G: 60, B: 60},
	}
}

// ConfirmDialog renders confirmation dialog centered in region
// Returns content region for additional content if needed
func (r Region) ConfirmDialog(state *ConfirmState, opts ConfirmOpts) Region {
	style := opts.Style
	if style == (ConfirmStyle{}) {
		style = DefaultConfirmStyle()
	}
	yes, no := cmp.Or(opts.YesLabel, "Yes"), cmp.Or(opts.NoLabel, "No")
	yesW, noW := RuneLen(yes)+2, RuneLen(no)+2
	content, y := r.dialog(opts.Title, opts.Message, 40, yesW+4+noW, style)
	x := max((content.W-yesW-4-noW)/2, 0)

	yesSt, noSt := Style{Fg: style.ButtonFg, Bg: style.ButtonBg}, Style{Fg: style.ButtonFg, Bg: style.ButtonBg}
	switch {
	case !state.FocusYes:
		noSt = Style{Fg: style.ButtonFocusFg, Bg: style.ButtonFocusBg}
	case opts.Destructive:
		yesSt = Style{Fg: style.DestructiveFg, Bg: style.DestructiveBg}
	default:
		yesSt = Style{Fg: style.ButtonFocusFg, Bg: style.ButtonFocusBg}
	}
	content.title(x, y, yesW, yes, yesSt)
	content.title(x+yesW+4, y, noW, no, noSt)
	return content.Sub(0, 0, content.W, y-1)
}

// AlertOpts configures single-button alert dialog
type AlertOpts struct {
	Title   string
	Message string
	Button  string // Default "OK"
	Style   ConfirmStyle
}

// AlertDialog renders a single-button alert centered in region and returns
// the region above its message's button row, for additional content
func (r Region) AlertDialog(opts AlertOpts) Region {
	style := opts.Style
	if style == (ConfirmStyle{}) {
		style = DefaultConfirmStyle()
	}
	button := cmp.Or(opts.Button, "OK")
	w := RuneLen(button) + 2
	content, y := r.dialog(opts.Title, opts.Message, 36, w, style)
	content.title((content.W-w)/2, y, w, button, Style{Fg: style.ButtonFocusFg, Bg: style.ButtonFocusBg})
	return content.Sub(0, 0, content.W, y-1)
}

// dialog draws a modal sized to the message wrapped in it, minW wide where
// the region allows and never narrower than its buttons, buttonsW wide, the
// message centered on its first rows; it returns its content and the buttons' row
func (r Region) dialog(title, message string, minW, buttonsW int, style ConfirmStyle) (Region, int) {
	wrapW, lines, longest := r.W-8, 0, 0
	for line := range wrapLines(message, wrapW) {
		lines, longest = lines+1, max(longest, RuneLen(line))
	}
	lines = max(lines, 1)
	w := max(min(max(minW, longest+6), r.W-4), buttonsW+2)
	h := min(3+lines+3, r.H-2)

	content := Center(r, w, h).Modal(ModalOpts{
		Title:    title,
		Border:   LineDouble,
		BorderFg: style.BorderFg,
		TitleFg:  style.TitleFg,
		Bg:       style.Bg,
	})
	y := 0
	for line := range wrapLines(message, wrapW) {
		if y >= content.H-2 {
			break
		}
		content.TextCenter(y, line, style.MessageFg, style.Bg, terminal.AttrNone)
		y++
	}
	return content, max(content.H-1, 0)
}
