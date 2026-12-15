package tui

import (
	"cmp"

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
	Destructive bool   // Yes is a Danger button
	Theme       Theme
}

// ConfirmDialog renders a confirmation dialog centered in region, on its
// theme's Raised, and returns the region above its buttons for additional
// content
func (r Region) ConfirmDialog(state *ConfirmState, opts ConfirmOpts) Region {
	th := opts.Theme.Full()
	yes, no := cmp.Or(opts.YesLabel, "Yes"), cmp.Or(opts.NoLabel, "No")
	yesW, noW := RuneLen(yes)+2, RuneLen(no)+2
	content, y := r.dialog(opts.Title, opts.Message, 40, yesW+4+noW, th)
	x := max((content.W-yesW-4-noW)/2, 0)
	content.Button(x, y, yes, ButtonOpts{Focused: state.FocusYes, Danger: opts.Destructive, Theme: th})
	content.Button(x+yesW+4, y, no, ButtonOpts{Focused: !state.FocusYes, Theme: th})
	return content.Sub(0, 0, content.W, y-1)
}

// AlertOpts configures single-button alert dialog
type AlertOpts struct {
	Title   string
	Message string
	Button  string // Default "OK"
	Theme   Theme
}

// AlertDialog renders a single-button alert centered in region and returns
// the region above its message's button row, for additional content
func (r Region) AlertDialog(opts AlertOpts) Region {
	th := opts.Theme.Full()
	button := cmp.Or(opts.Button, "OK")
	w := RuneLen(button) + 2
	content, y := r.dialog(opts.Title, opts.Message, 36, w, th)
	content.Button((content.W-w)/2, y, button, ButtonOpts{Focused: true, Theme: th})
	return content.Sub(0, 0, content.W, y-1)
}

// dialog draws a modal sized to the message wrapped in it, minW wide where
// the region allows and never narrower than its buttons, buttonsW wide, the
// message centered on its first rows; it returns its content and the buttons' row
func (r Region) dialog(title, message string, minW, buttonsW int, th Theme) (Region, int) {
	wrapW, lines, longest := r.W-8, 0, 0
	for line := range wrapLines(message, wrapW) {
		lines, longest = lines+1, max(longest, RuneLen(line))
	}
	lines = max(lines, 1)
	w := max(min(max(minW, longest+6), r.W-4), buttonsW+2)
	h := min(3+lines+3, r.H-2)

	content := Center(r, w, h).Modal(ModalOpts{Title: title, Border: th.Glyphs.Dialog, Theme: th})
	y, body := 0, th.On(th.Raised)
	for line := range wrapLines(message, wrapW) {
		if y >= content.H-2 {
			break
		}
		content.text((content.W-RuneLen(line))/2, y, line, body)
		y++
	}
	return content, max(content.H-1, 0)
}
