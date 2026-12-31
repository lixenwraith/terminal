package tui

import (
	"iter"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// Theme styles every widget. Each role is a Style whose Attr may carry color
// bits, so one theme per color tier draws every widget alike; the zero Theme
// is DefaultTheme, and Full says what an unset role draws as. An ink is a
// foreground chosen against the panel, Text's background. A surface is a
// background the inks draw on as they are; one under a foreground other
// than Text's is a pair, all on it drawn in that foreground (see Ink).
type Theme struct {
	Text     Style // values and body text; its Bg is the panel's
	Muted    Style // ink: labels, hints, placeholders and defaults, help lines
	Accent   Style // ink: titles and marks: focus, the chosen option, a required field
	Disabled Style // ink: what cannot be used now; unset, Muted
	Error    Style // ink: errors, and a destructive choice
	Success  Style // ink: what went well; unset, Accent
	Warning  Style // ink: what needs care; unset, Accent
	Border   Style // ink: boxes, rules, separators and tree lines
	Focus    Style // ink: the border of the pane or field in focus; unset, Accent
	Thumb    Style // ink: a scroll bar's thumb; unset, Border
	Track    Style // ink: a scroll bar's track, a progress bar's rest; unset, Border dimmed

	Selected Style // surface: the cursor row of a list
	Idle     Style // surface: that row while its list is out of focus; unset, Selected
	Input    Style // surface: a field's text, the line being edited
	Raised   Style // surface: modals, dialogs, toasts and overlays; unset, Text
	Bar      Style // surface: status and menu bars; unset, Selected

	Cursor      Style // the text cursor
	Button      Style // a button; unset, Input
	ButtonFocus Style // the button in focus; unset, Cursor
	ButtonOff   Style // a button that cannot be pressed; unset, Button in Disabled's ink
	Shadow      Style // the cells a floating box shades, which keep their runes; unset, Muted

	Glyphs Glyphs
}

// Glyphs are the marks widgets draw; a selection always changes a glyph, so
// it reads without color. A text console's font takes GlyphsCP437, a
// terminal outside UTF-8 GlyphsASCII. The zero Glyphs is GlyphsUnicode; a set
// of one's own starts from a copy of one of these.
type Glyphs struct {
	Focus    rune // beside the focused control
	Pointer  rune // the cursor row of a list, the button in focus
	Folded   rune // a closed group or tree node
	Unfolded rune // an open one
	Leaf     rune // a tree node that holds none
	On, Off  rune // a toggle
	Required rune // after a required field's label
	Cut      rune // where text is cut short

	Left, Right, Up, Down rune // text out of view on that side
	Thumb, Track          rune // a scroll bar
	Fill, Rest            rune // a progress bar's done part and what is left

	Info, Success, Warning, Failure rune // a toast's severity

	Spinner SpinnerStyle // a spinner asked for no style of its own
	Line    LineType     // frames, rules and wires
	Dialog  LineType     // confirm and alert dialogs; LineNone, Line
}

var (
	GlyphsUnicode = Glyphs{
		Focus: '▌', Pointer: '▸', Folded: '▸', Unfolded: '▾', Leaf: '•', On: '●', Off: '○', Required: '*', Cut: '…',
		Left: '◀', Right: '▶', Up: '▲', Down: '▼', Thumb: '█', Track: '░', Fill: '█', Rest: '░',
		Info: 'ℹ', Success: '✓', Warning: '⚠', Failure: '✗',
		Spinner: SpinnerBraille, Line: LineSingle, Dialog: LineDouble,
	}
	GlyphsCP437 = Glyphs{
		Focus: '▌', Pointer: '►', Folded: '►', Unfolded: '▼', Leaf: '•', On: '•', Off: '○', Required: '*', Cut: '»',
		Left: '◄', Right: '►', Up: '▲', Down: '▼', Thumb: '█', Track: '░', Fill: '█', Rest: '░',
		Info: 'i', Success: '√', Warning: '!', Failure: 'x',
		Spinner: SpinnerLine, Line: LineSingle, Dialog: LineDouble,
	}
	GlyphsASCII = Glyphs{
		Focus: '>', Pointer: '>', Folded: '+', Unfolded: '-', Leaf: '*', On: '*', Off: '-', Required: '*', Cut: '~',
		Left: '<', Right: '>', Up: '^', Down: 'v', Thumb: '#', Track: ':', Fill: '#', Rest: '-',
		Info: 'i', Success: '+', Warning: '!', Failure: 'x',
		Spinner: SpinnerLine, Line: LineASCII, Dialog: LineASCII,
	}
)

// DefaultTheme is a dark theme for true color and 256-color terminals
var DefaultTheme = Theme{
	Text:     Style{Fg: color.LightGray, Bg: color.Obsidian},
	Muted:    Style{Fg: color.Gray},
	Accent:   Style{Fg: color.CeruleanBlue, Attr: terminal.AttrBold},
	Disabled: Style{Fg: color.IronGray},
	Error:    Style{Fg: color.Coral},
	Success:  Style{Fg: color.EmeraldGreen},
	Warning:  Style{Fg: color.PaleGold},
	Border:   Style{Fg: color.SlateGray},
	Focus:    Style{Fg: color.CeruleanBlue},
	Thumb:    Style{Fg: color.CoolSilver},
	Track:    Style{Fg: color.SlateGray},

	Selected: Style{Bg: color.BlueCharcoal},
	Idle:     Style{Bg: color.DarkSlate},
	Input:    Style{Bg: color.DarkSlate},
	Raised:   Style{Fg: color.LightGray, Bg: color.Gunmetal},
	Bar:      Style{Fg: color.LightGray, Bg: color.DarkSlate},

	Cursor:      Style{Fg: color.Obsidian, Bg: color.LightGray},
	Button:      Style{Fg: color.Silver, Bg: color.BlueCharcoal},
	ButtonFocus: Style{Fg: color.White, Bg: color.NavyBlue},
	ButtonOff:   Style{Fg: color.Silver, Bg: color.BlueCharcoal, Attr: terminal.AttrDim},
	Shadow:      Style{Fg: color.DimGray, Bg: color.Charcoal},

	Glyphs: GlyphsUnicode,
}

// MonoTheme draws with attributes alone in the terminal's own colors: the
// theme for ColorModeNone, and one that reads on any terminal
var MonoTheme = Theme{
	Text:     Style{Attr: own | terminal.AttrBgDefault},
	Muted:    Style{Attr: own | terminal.AttrDim},
	Accent:   Style{Attr: own | terminal.AttrBold},
	Disabled: Style{Attr: own | terminal.AttrDim},
	Error:    Style{Attr: own | terminal.AttrBold | terminal.AttrUnderline},
	Success:  Style{Attr: own | terminal.AttrBold},
	Warning:  Style{Attr: own | terminal.AttrBold},
	Border:   Style{Attr: own},
	Focus:    Style{Attr: own | terminal.AttrBold},
	Thumb:    Style{Attr: own},
	Track:    Style{Attr: own | terminal.AttrDim},

	Selected: Style{Attr: own | terminal.AttrReverse},
	Idle:     Style{Attr: own | terminal.AttrReverse | terminal.AttrDim},
	Input:    Style{Attr: own | terminal.AttrUnderline},
	Raised:   Style{Attr: own | terminal.AttrBgDefault},
	Bar:      Style{Attr: own | terminal.AttrReverse},

	Cursor:      Style{Attr: own | terminal.AttrReverse},
	Button:      Style{Attr: own},
	ButtonFocus: Style{Attr: own | terminal.AttrReverse},
	ButtonOff:   Style{Attr: own | terminal.AttrDim},
	Shadow:      Style{Attr: own | terminal.AttrDim},

	Glyphs: GlyphsUnicode,
}

// Theme16 uses the ANSI 16 colors alone, in the terminal's own shades, on
// its own background: the theme for ColorMode16, a text console's. No role is
// bright black or dimmed, which a console may draw in black.
var Theme16 = Theme{
	Text:     Style{Attr: own | terminal.AttrBgDefault},
	Muted:    Style{Attr: own},
	Accent:   ANSI(color.ANSICyan, terminal.AttrBold),
	Disabled: Style{Attr: own},
	Error:    ANSI(color.ANSIRed, terminal.AttrBold),
	Success:  ANSI(color.ANSIGreen, terminal.AttrBold),
	Warning:  ANSI(color.ANSIYellow, terminal.AttrBold),
	Border:   Style{Attr: own},
	Focus:    ANSI(color.ANSICyan, 0),
	Thumb:    Style{Attr: own},
	Track:    ANSI(color.ANSICyan, 0),

	Selected: Style{Attr: own | terminal.AttrReverse},
	Idle:     ANSI(color.ANSIWhite, 0).OnANSI(color.ANSIBlue),
	Input:    Style{Attr: own | terminal.AttrUnderline},
	Raised:   Style{Attr: own | terminal.AttrBgDefault},
	Bar:      Style{Attr: own | terminal.AttrReverse},

	Cursor:      Style{Attr: own | terminal.AttrReverse},
	Button:      Style{Attr: own | terminal.AttrBold},
	ButtonFocus: Style{Attr: own | terminal.AttrReverse},
	ButtonOff:   Style{Attr: own},
	Shadow:      ANSI(color.ANSIBlue, 0).OnANSI(color.ANSIBlack),

	Glyphs: GlyphsUnicode,
}

// own is the terminal's own foreground
const own = terminal.AttrFgDefault

// Full is th with all it leaves unset: DefaultTheme for the zero Theme, each
// unset role the role it is nearest to, the zero Glyphs GlyphsUnicode. The
// nearest in the end is Text's foreground under an attribute, as MonoTheme
// draws, so a theme that sets Text alone reads whole in its two colors. A
// widget draws from it, and so does an app that draws in a theme's roles.
func (th Theme) Full() Theme {
	if th == (Theme{}) {
		th = DefaultTheme
	}
	th.Text = th.Text.or(DefaultTheme.Text)
	ink := Style{Fg: th.Text.Fg, Attr: th.Text.Attr & terminal.AttrFgColor, marks: th.Text.marks & markFg}
	if !ink.hasFg() {
		ink.Attr = own
	}
	under := func(a terminal.Attr) Style { return Style{Fg: ink.Fg, Attr: ink.Attr | a, marks: ink.marks} }
	th.Muted, th.Accent = th.Muted.or(under(terminal.AttrDim)), th.Accent.or(under(terminal.AttrBold))
	th.Error, th.Border = th.Error.or(under(terminal.AttrBold|terminal.AttrUnderline)), th.Border.or(ink)
	th.Selected, th.Cursor = th.Selected.or(under(terminal.AttrReverse)), th.Cursor.or(under(terminal.AttrReverse))
	th.Input = th.Input.or(under(terminal.AttrUnderline))
	th.Disabled = th.Disabled.or(th.Muted)
	th.Success = th.Success.or(th.Accent)
	th.Warning = th.Warning.or(th.Accent)
	th.Focus = th.Focus.or(th.Accent.colors())
	th.Thumb = th.Thumb.or(th.Border)
	th.Track = th.Track.or(th.Border.dim())
	th.Idle = th.Idle.or(th.Selected)
	th.Raised = th.Raised.or(th.Text)
	th.Bar = th.Bar.or(th.Selected)
	th.Button = th.Button.or(th.Input)
	th.ButtonFocus = th.ButtonFocus.or(th.Cursor)
	th.ButtonOff = th.ButtonOff.or(th.Faint(th.Disabled, th.Button))
	th.Shadow = th.Shadow.or(th.Muted)
	if th.Glyphs == (Glyphs{}) {
		th.Glyphs = GlyphsUnicode
	}
	return th
}

// On is the body text on surface: the surface's own foreground where it
// names one, else Text's; on no surface, Text as an ink
func (th *Theme) On(surface Style) Style {
	switch {
	case surface.IsZero():
		return th.Text.ink()
	case surface.hasFg():
		return surface
	}
	return th.Text.On(surface)
}

// Ink is role on surface. An ink was chosen against the panel, and reads on
// a surface that keeps Text's foreground or names none. A pair, a background
// under a foreground of its own, was chosen apart from the inks: on one,
// role keeps its styles alone and draws in the pair's foreground.
func (th *Theme) Ink(role, surface Style) Style {
	return th.ink(role, surface, 0)
}

// Faint is Ink for a role that reads as lesser, as Muted and Disabled do:
// dimmed where it draws in a pair's foreground, which is its body text's too
func (th *Theme) Faint(role, surface Style) Style {
	return th.ink(role, surface, terminal.AttrDim)
}

// ink is Ink, with lesser added to role's styles on a pair
func (th *Theme) ink(role, surface Style, lesser terminal.Attr) Style {
	text := surface.Fg == th.Text.Fg && surface.Attr&terminal.AttrFgColor == th.Text.Attr&terminal.AttrFgColor &&
		surface.marks&markFg == th.Text.marks&markFg
	if text || !surface.hasFg() || !surface.hasBg() {
		return role.On(surface)
	}
	return Style{Fg: surface.Fg, Attr: surface.Attr&terminal.AttrFgColor | role.Attr&terminal.AttrStyle | lesser, marks: surface.marks & markFg}.On(surface)
}

// themes are the themes by name, in the order added
var themes = []struct {
	name string
	th   *Theme
}{{"default", &DefaultTheme}, {"16", &Theme16}, {"mono", &MonoTheme}}

// tiers are each color mode's theme
var tiers = [...]*Theme{
	terminal.ColorMode256:       &DefaultTheme,
	terminal.ColorModeTrueColor: &DefaultTheme,
	terminal.ColorMode16:        &Theme16,
	terminal.ColorModeNone:      &MonoTheme,
}

// ThemeFor returns the theme for a color mode: DefaultTheme with 256 colors
// or more, Theme16 with 16, MonoTheme with none
func ThemeFor(mode terminal.ColorMode) Theme {
	if int(mode) < len(tiers) {
		return *tiers[mode]
	}
	return DefaultTheme
}

// Themes ranges over the named themes in the order added: "default", "16"
// and "mono", then AddTheme's
func Themes() iter.Seq2[string, Theme] {
	return func(yield func(string, Theme) bool) {
		for _, t := range themes {
			if !yield(t.name, *t.th) {
				return
			}
		}
	}
}

// ThemeNamed returns the theme added under name
func ThemeNamed(name string) (Theme, bool) {
	for _, t := range themes {
		if t.name == name {
			return *t.th, true
		}
	}
	return Theme{}, false
}

// AddTheme adds th under name, in place of one of that name. The names are
// the package's own: add before a goroutine draws by them.
func AddTheme(name string, th Theme) {
	for i := range themes {
		if themes[i].name == name {
			themes[i].th = &th
			return
		}
	}
	themes = append(themes, struct {
		name string
		th   *Theme
	}{name, &th})
}
