package tui

import (
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// canvas returns a w x h region filled with th's panel
func canvas(w, h int, th Theme) Region {
	r := NewRegion(make([]terminal.Cell, w*h), w, 0, 0, w, h)
	r.FillStyle(th.Text)
	return r
}

// row returns the runes of row y, trailing spaces trimmed
func row(r Region, y int) string {
	var b strings.Builder
	for x := 0; x < r.W; x++ {
		b.WriteRune(r.Cells[y*r.TotalW+x].Rune)
	}
	return strings.TrimRight(b.String(), " ")
}

// A transparent background keeps the kind of the one beneath it: text drawn,
// or a style put, on the terminal's own background or a palette color stays
// on it
func TestTransparentBackgroundKeepsItsKind(t *testing.T) {
	for _, panel := range []Style{MonoTheme.Text, {Bg: color.RGB{R: 4}, Attr: terminal.AttrBg256}} {
		r := canvas(4, 1, Theme{Text: panel})
		r.Text(0, 0, "ab", color.RGB{R: 1}, color.RGB{}, terminal.AttrBold)
		if c := r.Cells[0]; c.Bg != panel.Bg || c.Attrs != terminal.AttrBold|panel.Attr&terminal.AttrBgColor {
			t.Errorf("on %+v: %+v", panel, c)
		}
		if on := panel.On(Style{Attr: terminal.AttrReverse}); on.Bg != panel.Bg || on.Attr != panel.Attr&terminal.AttrBgColor|terminal.AttrFgDefault|terminal.AttrReverse {
			t.Errorf("%+v on reverse: %+v", panel, on)
		}
	}
}

// A reverse cursor row is one bar: its pointer, key, name, hint and blanks
// take one style, whatever each draws in off the row, where they keep it
func TestReverseCursorRowIsOneStyle(t *testing.T) {
	s := NewOptionListState([]Option{{Name: "file", Hint: "rotating files", Key: 'f'}, {Name: "tcp", Key: 't'}})
	s.Menu = true
	for name, th := range map[string]Theme{"16 colors": Theme16, "mono": MonoTheme} {
		r := canvas(40, 2, th)
		r.OptionList(s, th)
		for x, c := range r.Cells[:r.W] {
			if first := r.Cells[0]; c.Fg != first.Fg || c.Bg != first.Bg || c.Attrs != first.Attrs {
				t.Errorf("%s %q: column %d %+v, column 0 %+v", name, row(r, 0), x, c, first)
				break
			}
		}
		if c, a := r.Cells[r.W+2], th.Accent; c.Rune != 't' || c.Fg != a.Fg || c.Attrs&^terminal.AttrBgColor != a.Attr {
			t.Errorf("%s %q: the key off the cursor row %+v, want %+v", name, row(r, 1), c, a)
		}
	}
}

// A destructive button in focus is white on an ANSI red, whatever the terminal's own
// background, black on which it is hardly read, and its theme's Error reversed else
func TestADestructiveButtonInFocusIsRead(t *testing.T) {
	for _, c := range []struct {
		th   Theme
		want terminal.Cell
	}{
		{Theme16, terminal.Cell{Rune: 'D', Fg: color.RGB{R: color.ANSIBrightWhite}, Bg: color.RGB{R: color.ANSIRed}, Attrs: terminal.AttrFg256 | terminal.AttrBg256 | terminal.AttrBold}},
		{DefaultTheme, terminal.Cell{Rune: 'D', Fg: DefaultTheme.Error.Fg, Bg: DefaultTheme.Text.Bg, Attrs: terminal.AttrReverse}},
	} {
		r := canvas(8, 1, c.th)
		r.Button(0, 0, "Delete", ButtonOpts{Focused: true, Danger: true, Theme: c.th})
		if got := r.Cells[1]; got != c.want {
			t.Errorf("%+v, want %+v", got, c.want)
		}
	}
}

// Every widget marks its selection with a glyph, so it reads with no color
func TestSelectionChangesAGlyph(t *testing.T) {
	for _, th := range []Theme{DefaultTheme, Theme16, MonoTheme} {
		selectionChangesAGlyph(t, th)
	}
}

func selectionChangesAGlyph(t *testing.T, th Theme) {
	options := NewOptionListState([]Option{{Name: "file"}, {Name: "tcp"}})
	for name, draw := range map[string]func(r Region, on bool){
		"radio":  func(r Region, on bool) { r.Radio(0, 0, []string{"raw", "txt"}, map[bool]int{true: 1}[on], th) },
		"toggle": func(r Region, on bool) { r.Toggle(0, 0, on, th) },
		"field":  func(r Region, on bool) { r.Field(0, 6, Field{Label: "port"}, on, th) },
		"group":  func(r Region, on bool) { r.Group(0, "tls", "", on, false, th) },
		"option list": func(r Region, on bool) {
			options.Cursor = map[bool]int{true: 1}[on]
			r.OptionList(options, th)
		},
	} {
		off, on := canvas(20, 3, th), canvas(20, 3, th)
		draw(off, false)
		draw(on, true)
		if row(off, 0)+row(off, 1)+row(off, 2) == row(on, 0)+row(on, 1)+row(on, 2) {
			t.Errorf("%s: %q either way", name, row(on, 0)+"|"+row(on, 1))
		}
	}
}

// Each role of the 16-color theme names an ANSI color or the terminal's own, and none
// that a text console may show in black, bright black or a dimmed one; what a role is
// told from it differs from; ThemeFor picks it
func TestTheme16NamesOnlyColorsAConsoleShows(t *testing.T) {
	named := func(c color.RGB, attr, palette, own terminal.Attr, transparent bool) bool {
		return attr&own != 0 || attr&palette != 0 && c.R < 16 && c.R != color.ANSIBrightBlack || transparent && c == (color.RGB{}) && attr&(palette|own) == 0
	}
	roles := reflect.ValueOf(Theme16)
	for i := range roles.NumField() {
		s, ok := roles.Field(i).Interface().(Style)
		if ok && (s.Attr&terminal.AttrDim != 0 || !named(s.Fg, s.Attr, terminal.AttrFg256, terminal.AttrFgDefault, false) || !named(s.Bg, s.Attr, terminal.AttrBg256, terminal.AttrBgDefault, true)) {
			t.Errorf("%s: %+v", roles.Type().Field(i).Name, s)
		}
	}
	if Theme16.Idle == Theme16.Selected || Theme16.ButtonOff == Theme16.Button || Theme16.Shadow == Theme16.Text {
		t.Error("two roles that are told apart are one style")
	}
	if ThemeFor(terminal.ColorMode16).Muted != Theme16.Muted || ThemeFor(terminal.ColorModeNone).Muted != MonoTheme.Muted ||
		ThemeFor(terminal.ColorModeTrueColor).Muted != DefaultTheme.Muted {
		t.Error("ThemeFor")
	}
}

// The option list matches name or hint regardless of case, a changed filter
// puts the cursor on the first match, and the cursor stays on the matches
func TestOptionListFilters(t *testing.T) {
	s := NewOptionListState([]Option{{Name: "file", Hint: "tail files"}, {Name: "Console", Hint: "stdin or stdout"},
		{Name: "tcp", Hint: "listen on TCP"}, {Name: "http", Hint: "Serve HTTP"}})
	for range 5 {
		s.HandleKey(terminal.KeyDown, 0, 0)
	}
	if i, _ := s.Chosen(); i != 3 {
		t.Fatalf("past the end: %d", i)
	}
	s.Paste("t")
	if m := s.Matches(); len(m) != 4 || s.Cursor != 0 {
		t.Fatalf("t: %v cursor %d", m, s.Cursor)
	}
	s.HandleKey(terminal.KeyDown, 0, 0)
	if s.HandleKey(terminal.KeyLeft, 0, 0); s.Cursor != 1 {
		t.Fatalf("filter cursor moved: list cursor %d", s.Cursor)
	}
	if s.HandleKey(terminal.KeyBackspace, 0, 0); s.Filter.Value() != "t" || s.Cursor != 1 {
		t.Fatalf("nothing before the filter cursor: %q cursor %d", s.Filter.Value(), s.Cursor)
	}
	s.HandleKey(terminal.KeyRight, 0, 0)
	if s.HandleKey(terminal.KeyBackspace, 0, 0); s.Filter.Value() != "" || s.Cursor != 0 {
		t.Fatalf("erased: %q cursor %d", s.Filter.Value(), s.Cursor)
	}
	for filter, want := range map[string]int{"TCP": 2, "cons": 1, "serve h": 3} {
		s.Filter.SetValue(filter)
		if m := s.Matches(); len(m) != 1 || m[0] != want {
			t.Errorf("%s: %v", filter, m)
		}
	}
	s.Filter.SetValue("udp")
	if _, ok := s.Chosen(); ok {
		t.Fatal("udp matched")
	}
}

// A field holds no control character, which the terminal or a file it is
// saved to would act on: pasted line breaks and tabs become spaces, other
// controls, pasted or typed, are dropped
func TestFieldHoldsNoControls(t *testing.T) {
	var f TextFieldState
	f.Paste("a\x1b[31mb\r\nc\td\u009b")
	f.HandleKey(terminal.KeyRune, 0x9b, 0)
	f.HandleKey(terminal.KeyRune, 0x85, 0)
	if got := f.Value(); got != "a[31mb c d" {
		t.Fatalf("%q", got)
	}
}

// A field whose text the caller replaced draws and takes input without
// panicking: the cursor stays within the text
func TestTextInputSurvivesReplacedText(t *testing.T) {
	f := NewTextFieldState("abcdefghij")
	canvas(4, 1, DefaultTheme).TextInput(f, "", true, DefaultTheme)
	f.Text = []rune("ab")
	canvas(4, 1, DefaultTheme).TextInput(f, "", true, DefaultTheme)
	f.Cursor = 9
	f.Paste("x")
	type press struct {
		key terminal.Key
		mod terminal.Modifier
	}
	ctrl := terminal.ModCtrl
	for cursor, keys := range map[int][]press{
		9:  {{terminal.KeyBackspace, 0}, {terminal.KeyCtrlW, 0}, {terminal.KeyCtrlU, 0}, {terminal.KeyLeft, ctrl}, {terminal.KeyRight, 0}},
		-1: {{terminal.KeyDelete, 0}, {terminal.KeyDelete, ctrl}, {terminal.KeyRight, ctrl}, {terminal.KeyLeft, 0}, {terminal.KeyCtrlK, 0}},
	} {
		for _, k := range keys {
			f.Text, f.Cursor = []rune("a b"), cursor
			f.HandleKey(k.key, 0, k.mod)
		}
	}
	f.Text, f.Cursor = []rune("a b"), -1
	f.HandleKey(terminal.KeyCtrlK, 0, 0)
	if got := f.Value(); got != "" {
		t.Fatalf("%q", got)
	}
}

// A typed field takes only its runes, typed or pasted
func TestTypedFieldTakesItsRunes(t *testing.T) {
	f := TextFieldState{Accept: AcceptInteger}
	for _, r := range "4a2" {
		f.HandleKey(terminal.KeyRune, r, 0)
	}
	f.Paste("1 0x8")
	if got := f.Value(); got != "42108" {
		t.Fatalf("%q", got)
	}
}

// Tab and Shift+Tab move focus around the ring, wrapping either way
func TestFocusRingWraps(t *testing.T) {
	f := Focus{Len: 3}
	f.HandleKey(terminal.KeyBacktab, terminal.ModShift)
	back := f.Index
	f.HandleKey(terminal.KeyTab, terminal.ModShift)
	shifted := f.Index
	for range 2 {
		f.HandleKey(terminal.KeyTab, 0)
	}
	if back != 2 || shifted != 1 || f.Index != 0 || f.HandleKey(terminal.KeyEnter, 0) {
		t.Fatalf("back %d, shifted %d, then %d", back, shifted, f.Index)
	}
}

// A field shows its error whether or not it has focus, its help only with
// focus, and its value beside the label column
func TestFieldShowsErrorOrHelp(t *testing.T) {
	f := Field{Label: "port", Required: true, Help: "listen port"}
	r := canvas(30, 2, DefaultTheme)
	value, rows := r.Field(0, 6, f, false, DefaultTheme)
	if rows != 1 || value.X != 9 || row(r, 0) != "  port *" {
		t.Fatalf("unfocused: %d rows, value at %d, %q", rows, value.X, row(r, 0))
	}
	r = canvas(30, 2, DefaultTheme)
	if _, rows = r.Field(0, 6, f, true, DefaultTheme); rows != 2 || row(r, 1) != "         listen port" {
		t.Fatalf("focused: %d rows, %q", rows, row(r, 1))
	}
	f.Error = "port: want 1-65535"
	r = canvas(30, 2, DefaultTheme)
	if _, rows = r.Field(0, 6, f, false, DefaultTheme); rows != 2 || !strings.HasSuffix(row(r, 1), "want 1-65535") {
		t.Fatalf("error: %d rows, %q", rows, row(r, 1))
	}
}

// An empty input shows its default, muted, with the cursor over it; typed
// text replaces it
func TestTextInputShowsTheDefaultUntilTyped(t *testing.T) {
	var f TextFieldState
	r := canvas(10, 1, DefaultTheme)
	r.TextInput(&f, "8080", true, DefaultTheme)
	if c := r.Cells[1]; row(r, 0) != "8080" || c.Fg != DefaultTheme.Muted.Fg || r.Cells[0].Bg != DefaultTheme.Cursor.Bg {
		t.Fatalf("empty: %q %+v", row(r, 0), c)
	}
	f.HandleKey(terminal.KeyRune, '9', 0)
	r.TextInput(&f, "8080", true, DefaultTheme)
	if c := r.Cells[0]; row(r, 0) != "9" || c.Fg != DefaultTheme.Text.Fg || c.Bg != DefaultTheme.Input.Bg {
		t.Fatalf("typed: %q %+v", row(r, 0), c)
	}
}

// A choice moves with Left and Right, or h and l, and stops at either end
func TestChoiceStopsAtTheEnds(t *testing.T) {
	i, _ := StepChoice(terminal.KeyRune, 'l', 0, 2)
	j, moved := StepChoice(terminal.KeyRight, 0, i, 2)
	k, _ := StepChoice(terminal.KeyLeft, 0, j, 2)
	if i != 1 || j != 1 || moved || k != 0 {
		t.Fatalf("%d %d %v %d", i, j, moved, k)
	}
}

// A folded group says what it holds; an open one shows it instead
func TestGroupSummarizesWhileFolded(t *testing.T) {
	folded, open := canvas(30, 1, MonoTheme), canvas(30, 1, MonoTheme)
	folded.Group(0, "tls", "on, pinned", false, false, MonoTheme)
	open.Group(0, "tls", "on, pinned", true, false, MonoTheme)
	if row(folded, 0) != "  ▸ tls  on, pinned" || row(open, 0) != "  ▾ tls" {
		t.Fatalf("%q %q", row(folded, 0), row(open, 0))
	}
}

// A radio row too wide for its region shows the chosen option and those
// around it, a '…' on each side where others are hidden, and reports the
// columns drawn
func TestRadioKeepsTheChosenInView(t *testing.T) {
	options := []string{"alpha", "beta", "gamma", "delta"}
	for _, c := range []struct {
		chosen, w int
		want      string
	}{
		{3, 40, "○ alpha  ○ beta  ○ gamma  ● delta"},
		{3, 30, "… ○ beta  ○ gamma  ● delta"},
		{3, 16, "… ● delta"},
		{3, 7, "… ● de…"},
		{0, 17, "● alpha  …"},
		{1, 19, "○ alpha  ● beta  …"},
		{1, 25, "… ● beta  ○ gamma  …"},
	} {
		r := canvas(c.w, 1, MonoTheme)
		if n := r.Radio(0, 0, options, c.chosen, MonoTheme); row(r, 0) != c.want || n != min(c.w, RuneLen(c.want)) {
			t.Errorf("%d chosen in %d columns: %q, %d drawn; want %q", c.chosen, c.w, row(r, 0), n, c.want)
		}
	}
}

// A field's view pulls back when its text shrinks, so no column is left
// blank while text is hidden, and a muted '…' marks text out of view, never
// under the cursor
func TestTextInputPullsBackAndMarksHiddenText(t *testing.T) {
	f := NewTextFieldState(strings.Repeat("abcdefghij", 2))
	draw := func(focused bool) string {
		r := canvas(10, 1, MonoTheme)
		r.TextInput(f, "", focused, MonoTheme)
		return row(r, 0)
	}
	if got := draw(true); got != "…cdefghij" {
		t.Fatalf("the cursor after 20 in 10 columns: %q", got)
	}
	for range 8 {
		f.HandleKey(terminal.KeyBackspace, 0, 0)
	}
	if got := draw(true); got != "…efghijab" {
		t.Fatalf("12 left: %q, scroll %d", got, f.Scroll)
	}
	f.HandleKey(terminal.KeyHome, 0, 0)
	if got := draw(true); got != "abcdefghi…" {
		t.Fatalf("the cursor at the start: %q", got)
	}
}

// A field's label leaves the value at least half the row; label width 0
// stacks the label on its own row, whole, and the value under it
func TestFieldLeavesTheValueHalfTheRow(t *testing.T) {
	for _, w := range []int{12, 30, 80} {
		r := canvas(w, 3, MonoTheme)
		if v, rows := r.Field(0, 40, Field{Label: "password_file"}, false, MonoTheme); v.W < (w-3)/2 || rows != 1 {
			t.Errorf("%d columns: value %d wide, %d rows", w, v.W, rows)
		}
		r = canvas(w, 3, MonoTheme)
		v, rows := r.Field(0, 0, Field{Label: "password_file"}, false, MonoTheme)
		if label := Truncate("password_file", w-2); row(r, 0) != "  "+label || v.Y != 1 || v.W != w-4 || rows != 2 {
			t.Errorf("%d columns stacked: %q, value at row %d, %d wide, %d rows", w, row(r, 0), v.Y, v.W, rows)
		}
	}
}

// Text wraps at each line break, keeping an empty line, and a word longer
// than the line breaks after a '.', ',', ':', '/', '[' or ']'
func TestWrapTextBreaksAtLinesAndMarks(t *testing.T) {
	for text, want := range map[string][]string{
		"ab\ncd ef\n\ngh":                      {"ab", "cd ef", "", "gh"},
		"key: /etc/logwisp/very/long/path.pem": {"key:", "/etc/logwisp/very/", "long/path.pem"},
		"aaaaaaaaaa b.ccccccccccccccccccc":     {"aaaaaaaaaa", "b.", "ccccccccccccccccccc"},
	} {
		if got := WrapText(text, map[bool]int{true: 5, false: 20}[strings.HasPrefix(text, "ab")]); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// Wrapping is linear in the lines: 4000 lines allocate under 1 MiB
func TestWrapTextIsLinearInLines(t *testing.T) {
	text := strings.Repeat("x\n", 4000)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	lines := WrapText(text, 80)
	runtime.ReadMemStats(&after)
	if len(lines) != 4001 || after.TotalAlloc-before.TotalAlloc > 1<<20 {
		t.Fatalf("%d lines, %d bytes allocated", len(lines), after.TotalAlloc-before.TotalAlloc)
	}
}

// An editor's value is linear in its lines: 4000 lines allocate under 1 MiB
func TestEditorValueIsLinearInLines(t *testing.T) {
	e := NewEditorState(strings.Repeat("x\n", 4000))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	v := e.Value()
	runtime.ReadMemStats(&after)
	if len(v) != 8000 || after.TotalAlloc-before.TotalAlloc > 1<<20 {
		t.Fatalf("%d bytes, %d bytes allocated", len(v), after.TotalAlloc-before.TotalAlloc)
	}
}

// Where the hint column would be narrow, the list shows names alone and the
// cursor's hint wraps below them, in rows Rows counts; wide, hints sit beside
func TestNarrowOptionListShowsTheCursorsHint(t *testing.T) {
	s := NewOptionListState([]Option{{Name: "pipe", Hint: "standard input to standard output"}, {Name: "tail", Hint: "follow files"}})
	s.Cursor = 1
	for w, want := range map[int][]string{
		60: {"/ type to filter", "  pipe  standard input to standard output", "▸ tail  follow files"},
		20: {"/ type to filter", "  pipe", "▸ tail", "", "  follow files"},
	} {
		r := canvas(w, s.Rows(w), MonoTheme)
		r.OptionList(s, MonoTheme)
		var got []string
		for y := range r.H {
			got = append(got, row(r, y))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%d columns: %q, want %q", w, got, want)
		}
	}
}

// A menu has no filter: a key picks its option, and typing filters nothing
func TestMenuPicksByKey(t *testing.T) {
	s := NewOptionListState([]Option{{Name: "run", Key: 'r'}, {Name: "command", Key: 'c'}})
	s.Menu = true
	if i, ok := s.Pick('c'); !ok || i != 1 {
		t.Fatalf("c: %d, %v", i, ok)
	}
	if _, ok := s.Pick('x'); ok || s.HandleKey(terminal.KeyRune, 'x', 0) || s.Paste("r") || s.Filter.Value() != "" {
		t.Fatalf("x picked or filtered: %q", s.Filter.Value())
	}
	r := canvas(20, s.Rows(20), MonoTheme)
	r.OptionList(s, MonoTheme)
	if r.H != 2 || row(r, 0) != "▸ r run" || row(r, 1) != "  c command" {
		t.Fatalf("%d rows: %q %q", r.H, row(r, 0), row(r, 1))
	}
}

// A frame's inside is the region within its border and padding, so a frame
// sized to what it holds ends on it; the border takes the glyphs' line type
func TestFrameHoldsItsInside(t *testing.T) {
	ascii := MonoTheme
	ascii.Glyphs = GlyphsASCII
	for _, c := range []struct {
		th   Theme
		want [3]string
	}{{MonoTheme, [3]string{"┌─ T ───┐", "│ abcde │", "└───────┘"}}, {ascii, [3]string{"+- T ---+", "| abcde |", "+-------+"}}} {
		r := canvas(9, 3, c.th)
		in := r.Frame("T", c.th)
		in.TextStyled(0, 0, "abcde", c.th.Text)
		if got := [3]string{row(r, 0), row(r, 1), row(r, 2)}; got != c.want || in.W != 5 || in.H != 1 {
			t.Errorf("%q, inside %dx%d", got, in.W, in.H)
		}
	}
}

// A rule keeps its title; the hint at its end goes first when both do not fit
func TestRuleKeepsTheTitleBeforeTheHint(t *testing.T) {
	for w, want := range map[int]string{40: "── file · source ────────────── ⏎ edit ─", 24: "── file · source ───────"} {
		r := canvas(w, 1, MonoTheme)
		if r.Rule(0, "file · source", "⏎ edit", MonoTheme); row(r, 0) != want {
			t.Errorf("%d columns: %q", w, row(r, 0))
		}
	}
}

// Wires join where they meet: each cell draws the arms laid through it,
// whatever order they were laid in
func TestWiresJoinWhereTheyMeet(t *testing.T) {
	g := NewWires(5, 3)
	g.V(4, 1, 2)
	g.H(1, 0, 4)
	g.V(2, 0, 2)
	g.H(9, 0, 9) // off the grid
	for line, want := range map[LineType][3]string{LineSingle: {"  │", "──┼─┐", "  │ │"}, LineASCII: {"  |", "--+-+", "  | |"}} {
		r := canvas(5, 3, MonoTheme)
		r.DrawWires(g, line, MonoTheme.Border)
		if got := [3]string{row(r, 0), row(r, 1), row(r, 2)}; got != want {
			t.Errorf("%d: %q, want %q", line, got, want)
		}
	}
}

// A window shows the content's rows from the scroll offset, and fills what
// the content does not reach; a window with no columns draws nothing
func TestWindowShowsTheRowsInView(t *testing.T) {
	r := canvas(6, 3, MonoTheme)
	var v ViewportScroll
	v.SetDimensions(10, r.H)
	v.EnsureRange(7, 1)
	content := func(c Region) {
		for y := range c.H {
			c.TextStyled(0, y, fmt.Sprintf("row %d", y), MonoTheme.Text)
		}
	}
	r.Window(10, &v, MonoTheme.Text, content)
	if got := [3]string{row(r, 0), row(r, 1), row(r, 2)}; got != [3]string{"row 5", "row 6", "row 7"} {
		t.Fatalf("rows 5-7: %q", got)
	}
	r.Window(2, &v, MonoTheme.Text, content)
	if got := [3]string{row(r, 0), row(r, 1), row(r, 2)}; got != [3]string{"row 0", "row 1", ""} {
		t.Fatalf("two rows of content: %q", got)
	}
	r.Sub(8, 0, 4, 3).Window(10, &v, MonoTheme.Text, content) // no columns, past the right edge
}

// A press on a scrollbar's track moves the thumb's middle to it and a press on
// the thumb leaves it, either taking hold; a drag keeps the held row under the
// pointer, clamped at the ends, or as near as an offset can put it when there are
// fewer offsets than rows. A bar with no thumb, or a row off it, holds nothing.
func TestScrollDragHoldsTheThumbUnderThePointer(t *testing.T) {
	near := func(tops []int, want, got int) bool {
		for _, top := range tops {
			if max(top-want, want-top) < max(got-want, want-got) {
				return false
			}
		}
		return true
	}
	for trackH := 3; trackH <= 10; trackH++ {
		for total := 1; total <= 30; total++ {
			for visible := 1; visible <= total+1; visible++ {
				var tops []int
				for o := 0; o <= total-visible; o++ {
					top, _ := ScrollThumb(trackH, o, visible, total)
					tops = append(tops, top)
				}
				for y := -1; y <= trackH; y++ {
					var d ScrollDrag
					from := (total - visible) / 3
					fromTop, h := ScrollThumb(trackH, from, visible, total)
					off := d.Press(y, trackH, from, visible, total)
					top, _ := ScrollThumb(trackH, off, visible, total)
					onThumb := func(top int) bool { return y >= top && y < top+h }
					switch {
					case h == 0 || y < 0 || y >= trackH:
						if d.Active || off != from {
							t.Fatalf("%d/%d/%d: a press at %d off the bar holds %v at %d", trackH, visible, total, y, d.Active, off)
						}
						continue
					case onThumb(fromTop):
						if off != from {
							t.Fatalf("%d/%d/%d: a press on the thumb moved it %d to %d", trackH, visible, total, from, off)
						}
					case !near(tops, min(max(y-h/2, 0), trackH-h), top) || !onThumb(top) && slices.ContainsFunc(tops, onThumb):
						t.Fatalf("%d/%d/%d: a press at %d starts the thumb at %d", trackH, visible, total, y, top)
					}
					for to := -2; to <= trackH+1; to++ {
						got, _ := ScrollThumb(trackH, d.Drag(to, trackH, off, visible, total), visible, total)
						if want := min(max(to-d.Grab, 0), trackH-h); !near(tops, want, got) {
							t.Fatalf("%d/%d/%d: held at %d and dragged to %d, the thumb starts at %d, want near %d",
								trackH, visible, total, d.Grab, to, got, want)
						}
					}
				}
			}
		}
	}
}

// A label is drawn a column a rune, so one holding runes of more than a byte
// keeps them together: each widget draws s as many times as it is given it
func TestLabelsKeepTheirRunesTogether(t *testing.T) {
	const s = "● é · ñ"
	for _, c := range []struct {
		name string
		n    int
		draw func(r Region)
	}{
		{"pane", 1, func(r Region) { r.Pane(PaneOpts{Title: s}) }},
		{"modal", 2, func(r Region) { r.Modal(ModalOpts{Title: s, Hint: s}) }},
		{"divider", 1, func(r Region) { r.Divider(0, s, LineSingle, Style{}) }},
		{"tabs", 2, func(r Region) { r.TabBar(0, []string{s, s}, 0, DefaultTabBarOpts()) }},
		{"table", 2, func(r Region) { r.Table([]string{s}, [][]string{{s}}, TableOpts{}) }},
		{"form", 1, func(r Region) { r.Form(NewFormState(s), FormOpts{}) }},
		{"field", 1, func(r Region) { r.TextField(NewTextFieldState(""), TextFieldOpts{Placeholder: s}) }},
		{"confirm", 4, func(r Region) {
			r.ConfirmDialog(NewConfirmState(true), ConfirmOpts{Title: s, Message: s, YesLabel: s, NoLabel: s})
		}},
		{"alert", 3, func(r Region) { r.AlertDialog(AlertOpts{Title: s, Message: s, Button: s}) }},
		{"progress", 1, func(r Region) { r.ProgressOverlay(DefaultProgressOpts(s, "", ProgressSpinner)) }},
	} {
		r := canvas(48, 14, MonoTheme)
		c.draw(r)
		rows := make([]string, r.H)
		for y := range rows {
			rows[y] = row(r, y)
		}
		if got := strings.Count(strings.Join(rows, "\n"), s); got != c.n {
			t.Errorf("%s: %d of %d, rows %q", c.name, got, c.n, rows)
		}
	}
}

// A list row of spans draws each in its own style over the row's background,
// cut at the row's end, and a bar section's spans take their width
func TestSpansDrawEachInItsOwnStyle(t *testing.T) {
	r := canvas(6, 1, DefaultTheme)
	red, blue, bg := color.RGB{R: 200}, color.RGB{B: 200}, color.RGB{G: 50}
	spans := []Span{{Text: "ab", Style: Style{Fg: red}}, {Text: "cdefg", Style: Style{Fg: blue, Attr: terminal.AttrBold}}}
	r.List([]ListItem{{Spans: spans, RowStyle: Style{Bg: bg}}}, -1, 0, ListOpts{IconWidth: 1})
	if got := row(r, 0); got != " abcde" {
		t.Fatalf("row %q", got)
	}
	for x, want := range map[int]Style{1: {Fg: red, Bg: bg}, 3: {Fg: blue, Bg: bg, Attr: terminal.AttrBold}} {
		if c := r.Cells[x]; c.Fg != want.Fg || c.Bg != want.Bg || c.Attrs != want.Attr {
			t.Errorf("column %d %+v, want %+v", x, c, want)
		}
	}
	bar := canvas(12, 1, DefaultTheme)
	bar.StatusBar(0, []BarSection{{Label: "x", Spans: spans[:1], Priority: 1}, {Spans: spans[1:]}},
		BarOpts{Separator: " ", Align: BarAlignRight})
	if got, c := row(bar, 0), bar.Cells[3]; got != "  xab cdefg" || c.Fg != red {
		t.Fatalf("bar %q, a %+v", got, c)
	}
}

// A sparkline with gaps draws a value at its floor blank and the least above it
// as the lowest block, so one entry stands apart from none
func TestASparklineWithGapsLeavesItsFloorBlank(t *testing.T) {
	r := canvas(5, 1, DefaultTheme)
	r.Sparkline(0, 0, 5, []float64{0, 1, 0, 100, 0}, SparklineOpts{Max: 100, Gaps: true})
	if got := row(r, 0); got != " ▁ █" {
		t.Fatalf("%q", got)
	}
}

// TextFit places text in its columns by its alignment, and cuts what is longer
// with '…' as Truncate cuts it
func TestTextFitAlignsAndCuts(t *testing.T) {
	for _, c := range []struct {
		s    string
		a    Align
		want string
		end  int
	}{{"ab", AlignLeft, "ab", 2}, {"ab", AlignRight, "    ab", 6}, {"ab", AlignCenter, "  ab", 4}, {"abcdefgh", AlignRight, "abcde…", 6}} {
		r := canvas(8, 1, MonoTheme)
		if end := r.TextFit(0, 0, 6, c.s, c.a, MonoTheme.Text); row(r, 0) != c.want || end != c.end {
			t.Errorf("%q %d: %q ending at %d, want %q at %d", c.s, c.a, row(r, 0), end, c.want, c.end)
		}
	}
}

// A modal's hint gives way to its title: cut to the room beside it, or dropped
func TestModalHintGivesWayToTitle(t *testing.T) {
	for w, want := range map[int]string{
		60: "┌────────────────── TAG EDITOR (3 files) ─ Tab:pane Spac… ─┐",
		28: "┌── TAG EDITOR (3 files) ──┐",
	} {
		r := canvas(w, 3, MonoTheme)
		if r.Modal(ModalOpts{Title: "TAG EDITOR (3 files)", Hint: "Tab:pane Space:del"}); row(r, 0) != want {
			t.Errorf("%d columns: %q", w, row(r, 0))
		}
	}
}

// A filled box's border is on the box's background, so a shadow under it
// shows on one side only
func TestBoxFilledFillsUnderItsBorder(t *testing.T) {
	r := canvas(6, 3, DefaultTheme)
	bg := color.RGB{R: 1, G: 2, B: 3}
	r.BoxFilled(LineSingle, Style{Fg: color.RGB{R: 9}, Bg: bg})
	for i, c := range r.Cells {
		if c.Bg != bg {
			t.Fatalf("cell %d on %v", i, c.Bg)
		}
	}
}

// A branch ends at its last sibling, which the depths of the nodes after it
// tell, though only the rows above them are drawn
func TestTreeEndsABranchAtItsLastSibling(t *testing.T) {
	nodes := []TreeNode{{Label: "a"}, {Label: "b", Depth: 1}, {Label: "c", Depth: 2}, {Label: "d", Depth: 1}, {Label: "e"}}
	r := canvas(12, 3, MonoTheme)
	r.Tree(nodes, -1, 0, TreeOpts{LineMode: TreeLinesSimple, Theme: MonoTheme})
	if got := [3]string{row(r, 0), row(r, 1), row(r, 2)}; got != [3]string{"• a", "├─• b", "│ └─• c"} {
		t.Fatalf("%q", got)
	}
	// Under the last of a branch its line goes no further, whatever comes behind that
	nodes = []TreeNode{{Label: "a"}, {Label: "b", Depth: 1}, {Label: "c", Depth: 2}, {Label: "d", Depth: 3}, {Label: "e"}}
	r = canvas(12, 5, MonoTheme)
	r.Tree(nodes, -1, 0, TreeOpts{LineMode: TreeLinesSimple, Theme: MonoTheme})
	if got := [5]string{row(r, 0), row(r, 1), row(r, 2), row(r, 3), row(r, 4)}; got != [5]string{"• a", "└─• b", "  └─• c", "    └─• d", "• e"} {
		t.Fatalf("%q", got)
	}
}

// A table's column separator is in its theme's Border, color kind and all
func TestTableSeparatorIsItsThemesBorder(t *testing.T) {
	for _, th := range []Theme{DefaultTheme, Theme16} {
		r := canvas(9, 2, th)
		r.Table([]string{"a", "b"}, [][]string{{"1", "2"}}, TableOpts{ColSeparator: '|', Theme: th})
		if c, b := r.Cells[r.W+1], th.Border; c.Rune != '|' || c.Fg != b.Fg || c.Attrs&terminal.AttrFgColor != b.Attr&terminal.AttrFgColor {
			t.Errorf("separator %q %v %x, border %+v", c.Rune, c.Fg, c.Attrs, b)
		}
	}
}

// A status bar's sections are drawn on its background, whatever their own
func TestStatusBarSectionsDrawOnItsBackground(t *testing.T) {
	r := canvas(20, 1, MonoTheme)
	bg, th := color.RGB{R: 1, G: 2, B: 3}, MonoTheme
	th.Bar = Style{Bg: bg}
	r.StatusBar(0, []BarSection{{Label: "k ", Value: "v", LabelStyle: MonoTheme.Text, ValueStyle: MonoTheme.Muted}}, BarOpts{Align: BarAlignLeft, Theme: th})
	for x, c := range r.Cells {
		if c.Bg != bg || c.Attrs&terminal.AttrBgColor != 0 {
			t.Fatalf("column %d on %v %x", x, c.Bg, c.Attrs)
		}
	}
}

// A progress overlay is as tall as the rows it draws, its title on its frame
func TestProgressOverlayFitsItsRows(t *testing.T) {
	for typ, h := range map[ProgressType]int{ProgressDeterminate: 4, ProgressSpinner: 3} {
		if got := canvas(60, 20, DefaultTheme).ProgressOverlay(DefaultProgressOpts("Indexing", "scanning", typ)).H; got != h {
			t.Errorf("type %d: %d rows, want %d", typ, got, h)
		}
	}
}

// Pasted text's line breaks split lines, a "\r\n" or a "\r" as a "\n"
func TestEditorPasteSplitsLines(t *testing.T) {
	e := NewEditorState("ab")
	e.CursorCol = 1
	e.InsertString("1\r\n2\r3\n4")
	if !slices.Equal(e.Lines, []string{"a1", "2", "3", "4b"}) || e.CursorLine != 3 || e.CursorCol != 1 {
		t.Fatalf("%q at %d:%d", e.Lines, e.CursorLine, e.CursorCol)
	}
}

// AdjustScroll clamps the offset it is given, so no caller clamps it first
func TestAdjustScrollClamps(t *testing.T) {
	if got := AdjustScroll(15, 40, 10, 20); got != 10 {
		t.Errorf("past the end: %d", got)
	}
	if got := AdjustScroll(0, -3, 10, 20); got != 0 {
		t.Errorf("before the start: %d", got)
	}
}

// A masonry layout with no options is one column, not a division by zero
func TestMasonryWithoutOptionsIsOneColumn(t *testing.T) {
	m := NewMasonryState()
	m.CalculateLayout([]MasonryItem{{Height: 2}, {Height: 3}}, 40, MasonryOpts{})
	if len(m.Layouts) != 2 || m.Layouts[1].X != 0 || m.Layouts[1].Y != 2 {
		t.Fatalf("%+v", m.Layouts)
	}
}

// A field whose region starts left of the buffer is cut there, its text and
// cursor at their own columns
func TestFieldClipsAtTheBufferEdge(t *testing.T) {
	cells := make([]terminal.Cell, 8)
	s := NewTextFieldState("abcdefgh")
	s.Cursor = 5
	NewRegion(cells, 8, -3, 0, 12, 1).TextField(s, TextFieldOpts{Border: LineNone, Focused: true})
	var got strings.Builder
	for _, c := range cells {
		got.WriteRune(c.Rune)
	}
	if got.String() != "defgh   " || cells[2].Bg != DefaultTheme.Cursor.Bg {
		t.Fatalf("%q, cursor on %q", got.String(), cells[2].Rune)
	}
}

// widgets draws each themed widget in th, every state of it that takes a
// role of its own, with no glyph or line but the theme's
func widgets(th Theme) map[string]func(Region) {
	options := NewOptionListState([]Option{{Name: "file", Hint: "rotating files", Key: 'f'}, {Name: "tcp", Key: 't'}})
	field := NewTextFieldState("a value longer than its box is wide, so it scrolls")
	field.Cursor = 40
	editor := NewEditorState("one\ntwo, a line longer than the editor is wide by a good few columns\nthree")
	editor.CursorLine, editor.CursorCol = 1, 60
	form := NewFormState("name", "port")
	doc, blocks := NewDocState(), []DocBlock{{Kind: DocSection, Text: "Keys"}, {Kind: DocEntry, Key: "q", Text: "quit"}, {Kind: DocPara, Text: "prose"}}
	items := []ListItem{{Icon: '*', Check: CheckFull, Text: "a row longer than the list is wide, so its end is cut"}, {Text: "b"}}
	nodes := []TreeNode{{Label: "a", Expandable: true, Expanded: true, Suffix: "(2)"}, {Label: "b", Depth: 1, Check: CheckPartial, Badge: '!'}, {Label: "c", Depth: 1, Expandable: true}}
	sections := []BarSection{{Label: "mode", Value: "NORMAL"}, {Label: "pos", Spans: []Span{{Text: "1"}, {Text: ":4"}}}}
	draws := map[string]func(Region){
		"pane": func(r Region) { r.Pane(PaneOpts{Title: "pane", Theme: th}) },
		"pane in focus": func(r Region) {
			r.Pane(PaneOpts{Title: "a title longer than the pane is wide, so it is cut", Focused: true, Theme: th})
		},
		"titled":       func(r Region) { r.TitledPane("titled", false, th) },
		"titled focus": func(r Region) { r.TitledPane("titled", true, th) },
		"frame":        func(r Region) { r.Frame("frame", th) },
		"rule":         func(r Region) { r.Rule(0, "rule", "hint", th) },
		"modal":        func(r Region) { r.Modal(ModalOpts{Title: "modal", Hint: "esc", Theme: th}) },
		"list":         func(r Region) { r.List(items, 0, 0, ListOpts{Theme: th}) },
		"list idle":    func(r Region) { r.List(items, 1, 0, ListOpts{Idle: true, Theme: th}) },
		"checkbox":     func(r Region) { r.Checkbox(0, 0, CheckPlus, th) },
		"tree":         func(r Region) { r.Tree(nodes, 1, 0, TreeOpts{LineMode: TreeLinesSimple, Theme: th}) },
		"tree idle":    func(r Region) { r.Tree(nodes, 2, 0, TreeOpts{Idle: true, Theme: th}) },
		"table": func(r Region) {
			r.Table([]string{"a", "b"}, [][]string{{"1", "a cell longer than its column"}, {"2", ""}}, TableOpts{Theme: th})
		},
		"status bar":  func(r Region) { r.StatusBar(0, sections, BarOpts{Theme: th}) },
		"quick bar":   func(r Region) { r.QuickStatusBar(0, [][2]string{{"Ln", "12"}, {"Col", "4"}}, th) },
		"tabs":        func(r Region) { r.TabBar(0, []string{"one", "two"}, 1, TabBarOpts{Padding: 1, Theme: th}) },
		"text field":  func(r Region) { r.TextField(field, TextFieldOpts{Prefix: "> ", Focused: true, Theme: th}) },
		"empty field": func(r Region) { r.TextField(NewTextFieldState(""), TextFieldOpts{Placeholder: "type", Theme: th}) },
		"editor":      func(r Region) { r.Editor(editor, EditorOpts{LineNumbers: true, Focused: true, Theme: th}) },
		"form":        func(r Region) { r.Form(form, FormOpts{Theme: th}) },
		"field": func(r Region) {
			r.Field(0, 8, Field{Label: "port", Required: true, Help: "help", Error: "bad"}, true, th)
		},
		"text input":    func(r Region) { r.TextInput(field, "type", true, th) },
		"group":         func(r Region) { r.Group(0, "tls", "off", false, true, th) },
		"radio":         func(r Region) { r.Radio(0, 0, []string{"raw", "txt"}, 1, th) },
		"toggle":        func(r Region) { r.Toggle(0, 0, true, th) },
		"option list":   func(r Region) { r.OptionList(options, th) },
		"button":        func(r Region) { r.Button(0, 0, "OK", ButtonOpts{Theme: th}) },
		"button focus":  func(r Region) { r.Button(0, 0, "OK", ButtonOpts{Focused: true, Theme: th}) },
		"button off":    func(r Region) { r.Button(0, 0, "OK", ButtonOpts{Disabled: true, Theme: th}) },
		"button danger": func(r Region) { r.Button(0, 0, "Delete", ButtonOpts{Focused: true, Danger: true, Theme: th}) },
		"confirm": func(r Region) {
			r.ConfirmDialog(NewConfirmState(true), ConfirmOpts{Title: "Delete", Message: "Sure?", Theme: th})
		},
		"confirm danger": func(r Region) {
			r.ConfirmDialog(NewConfirmState(true), ConfirmOpts{Title: "Delete", Message: "Sure?", Destructive: true, Theme: th})
		},
		"alert":       func(r Region) { r.AlertDialog(AlertOpts{Title: "Note", Message: "Done", Theme: th}) },
		"scroll bar":  func(r Region) { r.ScrollBar(0, 2, 4, 16, ScrollBarOpts{Theme: th}) },
		"scroll idle": func(r Region) { r.ScrollBar(0, 0, 4, 4, ScrollBarOpts{Theme: th}) },
		"scroll mark": func(r Region) { r.ScrollIndicator(0, 2, 4, 16, th) },
		"progress":    func(r Region) { r.Progress(0, 0, 20, 0.33, th) },
		"progress up": func(r Region) { r.ProgressV(0, 0, 6, 0.5, th) },
		"spinner":     func(r Region) { r.Spinner(0, 0, 3, th) },
		"gauge":       func(r Region) { r.Gauge(0, 0, 20, 3, 4, th) },
		"sparkline":   func(r Region) { r.Sparkline(0, 0, 8, []float64{1, 2, 3}, SparklineOpts{Theme: th}) },
		"doc": func(r Region) {
			opts := DocOpts{Theme: th}
			doc.Layout(blocks, r.W, opts)
			r.Doc(doc, opts)
		},
	}
	for s := range ToastSeverity(4) {
		for _, style := range []ToastStyle{ToastStyleBar, ToastStyleShadow} {
			draws[fmt.Sprint("toast ", s, style)] = func(r Region) {
				o := DefaultToastOpts("saved", s)
				o.Style, o.Position, o.Theme = style, ToastCenter, th
				r.Toast(o)
			}
		}
	}
	for _, typ := range []ProgressType{ProgressSpinner, ProgressDeterminate, ProgressIndeterminate, ProgressPulse} {
		for _, style := range []ProgressStyle{ProgressStyleBox, ProgressStyleShadow} {
			draws[fmt.Sprint("overlay ", typ, style)] = func(r Region) {
				o := DefaultProgressOpts("Indexing", "scanning", typ)
				o.Style, o.Progress, o.Frame, o.ShowETA, o.Cancelable, o.Theme = style, 0.4, 10, "3s", true, th
				r.ProgressOverlay(o)
			}
		}
	}
	return draws
}

// A theme reaches every widget: under a theme of its own colors no cell
// takes a color the theme does not name, under Theme16 none but the ANSI 16
// and the terminal's own, and under MonoTheme the terminal's own alone
func TestEveryWidgetDrawsItsThemesColors(t *testing.T) {
	mine, fgs, bgs := DefaultTheme, map[color.RGB]bool{}, map[color.RGB]bool{}
	roles := reflect.ValueOf(&mine).Elem()
	for i := range roles.NumField() {
		s, ok := roles.Field(i).Addr().Interface().(*Style)
		if !ok {
			continue
		}
		if s.Fg != (color.RGB{}) {
			s.Fg = color.RGB{R: uint8(100 + i), G: 1}
			fgs[s.Fg] = true
		}
		if s.Bg != (color.RGB{}) {
			s.Bg = color.RGB{R: uint8(100 + i), G: 2}
			bgs[s.Bg] = true
		}
	}
	palette := func(c color.RGB, attr, index, own terminal.Attr) bool {
		return attr&own != 0 || attr&index != 0 && c.R < 16
	}
	for name, c := range map[string]struct {
		th Theme
		ok func(terminal.Cell) bool
	}{
		"own colors": {mine, func(c terminal.Cell) bool {
			return c.Attrs&(terminal.AttrFgColor|terminal.AttrBgColor) == 0 && bgs[c.Bg] && (fgs[c.Fg] || c.Rune == ' ' && c.Attrs&terminal.AttrReverse == 0)
		}},
		"16 colors": {Theme16, func(c terminal.Cell) bool {
			return palette(c.Fg, c.Attrs, terminal.AttrFg256, terminal.AttrFgDefault) && palette(c.Bg, c.Attrs, terminal.AttrBg256, terminal.AttrBgDefault)
		}},
		"mono": {MonoTheme, func(c terminal.Cell) bool {
			return c.Attrs&(terminal.AttrFgColor|terminal.AttrBgColor) == terminal.AttrFgDefault|terminal.AttrBgDefault
		}},
	} {
		for widget, draw := range widgets(c.th) {
			r := canvas(40, 8, c.th)
			draw(r)
			for i, cell := range r.Cells {
				if !c.ok(cell) {
					t.Errorf("%s, %s: cell %d,%d %q fg %v bg %v attrs %x", name, widget, i%r.W, i/r.W, cell.Rune, cell.Fg, cell.Bg, cell.Attrs)
					break
				}
			}
		}
	}
}

// A theme's glyphs reach every widget: with GlyphsASCII none draws a rune
// outside ASCII, a sparkline's blocks aside
func TestEveryWidgetDrawsItsThemesGlyphs(t *testing.T) {
	th := MonoTheme
	th.Glyphs = GlyphsASCII
	for widget, draw := range widgets(th) {
		if widget == "sparkline" {
			continue
		}
		r := canvas(40, 8, th)
		draw(r)
		for y := range r.H {
			if i := strings.IndexFunc(row(r, y), func(ch rune) bool { return ch > unicode.MaxASCII }); i >= 0 {
				t.Errorf("%s: row %d %q", widget, y, row(r, y))
			}
		}
	}
}

// A background is none, a color or the terminal's own, in a cell and in a
// fill alike: none keeps the cell's, Opaque draws a zero Bg black, and
// Transparent is set, so no role stands in for it
func TestABackgroundIsNoneAColorOrTheTerminalsOwn(t *testing.T) {
	under, red := color.RGB{R: 7, G: 8, B: 9}, Style{Fg: color.RGB{R: 200}}
	for name, c := range map[string]struct {
		s    Style
		bg   color.RGB
		attr terminal.Attr
	}{
		"none":        {red, under, 0},
		"black":       {red.Opaque(), color.RGB{}, 0},
		"transparent": {Style{Bg: under}.Transparent(), under, 0},
		"own":         {Style{Attr: terminal.AttrBgDefault}, color.RGB{}, terminal.AttrBgDefault},
	} {
		r := canvas(2, 1, Theme{Text: Style{Bg: under}})
		r.CellStyled(0, 0, 'x', c.s)
		r.Sub(1, 0, 1, 1).FillStyle(c.s)
		for _, got := range r.Cells {
			if got.Bg != c.bg || got.Attrs != c.attr {
				t.Errorf("%s: %q on %v with %x", name, got.Rune, got.Bg, got.Attrs)
			}
		}
	}
	base := canvas(1, 1, Theme{Text: Style{Bg: under}})
	if base.Fill(color.RGB{}); base.Cells[0].Bg != (color.RGB{}) {
		t.Error("Fill writes its color as it reads, black among them")
	}
	if (Style{}).or(red) != red || (Style{}).Transparent().or(red) == red || (Style{}).Opaque().or(red) == red {
		t.Error("an unset style takes the role, a transparent or a black one does not")
	}
}

// The zero LineType is none: a pane, always framed, draws its theme's line
// for it, and a text field, framed when asked, draws no border
func TestTheZeroLineIsNone(t *testing.T) {
	th := MonoTheme
	th.Glyphs.Line = LineDouble
	r := canvas(8, 3, th)
	r.Pane(PaneOpts{Theme: th})
	if got := row(r, 0); LineType(0) != LineNone || got != "╔══════╗" {
		t.Errorf("pane %q", got)
	}
	f := canvas(8, 1, th)
	if f.TextField(NewTextFieldState("ab"), TextFieldOpts{Theme: th}); row(f, 0) != "ab" {
		t.Errorf("field %q", row(f, 0))
	}
}

// A role left unset draws as the role nearest it, in the end as Text's
// foreground under an attribute, and the zero Theme is DefaultTheme
func TestAnUnsetRoleIsItsNearest(t *testing.T) {
	if (Theme{}).Full() != DefaultTheme {
		t.Error("the zero theme")
	}
	th := Theme{Text: Style{Fg: color.RGB{R: 1}}, Muted: Style{Fg: color.RGB{R: 2}}, Accent: Style{Fg: color.RGB{R: 3}, Attr: terminal.AttrBold},
		Border: Style{Fg: color.RGB{R: 4}}, Selected: Style{Bg: color.RGB{R: 5}}, Input: Style{Bg: color.RGB{R: 6}}, Cursor: Style{Bg: color.RGB{R: 7}}}
	f := th.Full()
	for role, c := range map[string][2]Style{
		"Disabled": {f.Disabled, th.Muted}, "Success": {f.Success, th.Accent}, "Warning": {f.Warning, th.Accent},
		"Focus": {f.Focus, Style{Fg: th.Accent.Fg}}, "Thumb": {f.Thumb, th.Border}, "Track": {f.Track, Style{Fg: th.Border.Fg, Attr: terminal.AttrDim}},
		"Idle": {f.Idle, th.Selected}, "Raised": {f.Raised, th.Text}, "Bar": {f.Bar, th.Selected},
		"Button": {f.Button, th.Input}, "ButtonFocus": {f.ButtonFocus, th.Cursor}, "Shadow": {f.Shadow, th.Muted},
		"ButtonOff": {f.ButtonOff, Style{Fg: th.Muted.Fg, Bg: th.Input.Bg}},
	} {
		if c[0] != c[1] {
			t.Errorf("%s %+v, want %+v", role, c[0], c[1])
		}
	}
	if f.Glyphs != GlyphsUnicode {
		t.Errorf("glyphs %+v", f.Glyphs)
	}
	paper := Style{Bg: color.RGB{R: 250, G: 250, B: 250}}.Inked()
	black := func(a terminal.Attr) Style { return Style{Attr: a, marks: markFg} }
	f = Theme{Text: paper}.Full()
	for role, c := range map[string][2]Style{
		"Muted": {f.Muted, black(terminal.AttrDim)}, "Accent": {f.Accent, black(terminal.AttrBold)},
		"Error": {f.Error, black(terminal.AttrBold | terminal.AttrUnderline)}, "Border": {f.Border, black(0)},
		"Selected": {f.Selected, black(terminal.AttrReverse)}, "Cursor": {f.Cursor, black(terminal.AttrReverse)},
		"Input": {f.Input, black(terminal.AttrUnderline)}, "Bar": {f.Bar, black(terminal.AttrReverse)},
	} {
		if c[0] != c[1] {
			t.Errorf("of black on paper alone, %s %+v, want %+v", role, c[0], c[1])
		}
	}
	if f = (Theme{Accent: Style{Fg: color.RGB{R: 3}}}).Full(); f.Text != DefaultTheme.Text || f.Border != (Style{Fg: DefaultTheme.Text.Fg}) {
		t.Errorf("with no Text, text %+v and border %+v", f.Text, f.Border)
	}
	if f = (Theme{Text: Style{Bg: color.RGB{B: 9}}}).Full(); f.Muted != (Style{Attr: own | terminal.AttrDim}) {
		t.Errorf("of a Text with no foreground, muted %+v", f.Muted)
	}
}

// A theme of one's own that sets Text alone is whole: every widget draws in
// its two colors, a cursor row and a bar in the two reversed
func TestAThemeOfTextAloneDrawsEveryWidgetInItsTwoColors(t *testing.T) {
	ink, paper := color.RGB{R: 20, G: 30, B: 40}, color.RGB{R: 250, G: 240, B: 230}
	th := Theme{Text: Style{Fg: ink, Bg: paper}}
	for widget, draw := range widgets(th) {
		r := canvas(40, 8, th)
		draw(r)
		for i, c := range r.Cells {
			if c.Fg != ink || c.Bg != paper || c.Attrs&(terminal.AttrFgColor|terminal.AttrBgColor) != 0 {
				t.Errorf("%s: cell %d,%d %q fg %v bg %v attrs %x", widget, i%r.W, i/r.W, c.Rune, c.Fg, c.Bg, c.Attrs)
				break
			}
		}
	}
}

// A background under a foreground other than Text's is a pair: an ink on it
// keeps its styles and draws in the pair's foreground, a lesser one dimmed,
// where on a surface of one color or in Text's foreground it draws as it is
func TestAnInkOnAPairDrawsInThePairsForeground(t *testing.T) {
	gray, blue := color.RGB{R: 170, G: 170, B: 170}, color.RGB{B: 170}
	th := DefaultTheme
	th.Bar, th.Selected = Style{Bg: gray}.Inked(), Style{Bg: blue}
	th = th.Full()
	lined := Style{Fg: gray, Attr: terminal.AttrUnderline}
	for name, c := range map[string][2]Style{
		"muted on a foreground alone": {th.Faint(th.Muted, lined), Style{Fg: th.Muted.Fg, Attr: terminal.AttrUnderline}},
		"muted in text's foreground":  {th.Faint(th.Muted, Style{Fg: th.Text.Fg, Bg: blue}), Style{Fg: th.Muted.Fg, Bg: blue}},
		"accent on a pair":            {th.Ink(th.Accent, th.Bar), Style{Bg: gray, Attr: terminal.AttrBold, marks: markFg}},
		"muted on a pair":             {th.Faint(th.Muted, th.Bar), Style{Bg: gray, Attr: terminal.AttrDim, marks: markFg}},
		"text on a pair":              {th.On(th.Bar), th.Bar},
		"accent on a bare":            {th.Ink(th.Accent, th.Selected), Style{Fg: th.Accent.Fg, Bg: blue, Attr: terminal.AttrBold}},
		"muted on a bare":             {th.Faint(th.Muted, th.Selected), Style{Fg: th.Muted.Fg, Bg: blue}},
		"muted on the text":           {th.Faint(th.Muted, th.Text), Style{Fg: th.Muted.Fg, Bg: th.Text.Bg}},
		"text on a bare":              {th.On(Style{Bg: blue}), Style{Fg: th.Text.Fg, Bg: blue}},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %+v, want %+v", name, c[0], c[1])
		}
	}
	r := canvas(30, 1, th)
	r.QuickStatusBar(0, [][2]string{{"F1", "Help"}}, th)
	for x := range r.W {
		if c := r.Cells[x]; c.Fg != (color.RGB{}) || c.Bg != gray {
			t.Fatalf("column %d of a bar in black on gray is %+v", x, c)
		}
	}
}

// Themes are found by name in the order added, and one added under a name
// in use takes its place
func TestThemesAreFoundByName(t *testing.T) {
	saved := slices.Clone(themes)
	t.Cleanup(func() { themes = saved })
	mine := MonoTheme
	mine.Glyphs = GlyphsASCII
	AddTheme("mine", mine)
	AddTheme("mono", mine)
	var names []string
	for name := range Themes() {
		names = append(names, name)
	}
	if !slices.Equal(names, []string{"default", "16", "mono", "mine"}) {
		t.Errorf("names %q", names)
	}
	if th, ok := ThemeNamed("mono"); !ok || th != mine {
		t.Error("mono is not the one added")
	}
	if _, ok := ThemeNamed("none"); ok {
		t.Error("a name not added")
	}
}

// A progress bar is drawn in whole cells, a half block beside a shaded track
// showing a gap: half a cell or more is a full one
func TestProgressDrawsWholeCells(t *testing.T) {
	for i := range 101 {
		r := canvas(10, 1, MonoTheme)
		r.Progress(0, 0, 10, float64(i)/100, MonoTheme)
		if got, want := row(r, 0), strings.Repeat("█", (i+5)/10)+strings.Repeat("░", 10-(i+5)/10); got != want {
			t.Fatalf("%d%%: %q, want %q", i, got, want)
		}
	}
}

// A scroll bar draws its theme's thumb and track, each in its role with no
// attribute added; with nothing to scroll, the theme's upright line, or
// nothing where it hides idle
func TestScrollBarDrawsItsThemesThumbAndTrack(t *testing.T) {
	th := DefaultTheme
	th.Glyphs = GlyphsASCII
	col := func(total int, hide bool) (string, Region) {
		r := canvas(1, 4, th)
		r.ScrollBar(0, 0, 4, total, ScrollBarOpts{HideIdle: hide, Theme: th})
		var b strings.Builder
		for y := range r.H {
			b.WriteRune(r.Cells[y].Rune)
		}
		return b.String(), r
	}
	got, r := col(8, false)
	if thumb, track := r.Cells[0], r.Cells[3]; got != "##::" || thumb.Fg != th.Thumb.Fg || track.Fg != th.Track.Fg || track.Attrs != th.Track.Attr {
		t.Errorf("%q, thumb %+v, track %+v", got, thumb, track)
	}
	if idle, _ := col(4, false); idle != "||||" {
		t.Errorf("idle %q", idle)
	}
	if hidden, _ := col(4, true); hidden != "    " {
		t.Errorf("hidden %q", hidden)
	}
}

// A pane in focus draws its border in the theme's Focus, and a titled pane
// its title row as a selected one, which shows in every color tier
func TestAPaneInFocusTakesTheFocusInk(t *testing.T) {
	th := DefaultTheme
	for focused, want := range map[bool]Style{false: th.Border, true: th.Focus} {
		r := canvas(8, 3, th)
		r.Pane(PaneOpts{Focused: focused, Theme: th})
		if c := r.Cells[0]; c.Fg != want.Fg {
			t.Errorf("focus %v: border %v, want %v", focused, c.Fg, want.Fg)
		}
		r.TitledPane("t", focused, th)
		if c, bar := r.Cells[0], map[bool]color.RGB{false: th.Text.Bg, true: th.Selected.Bg}[focused]; c.Bg != bar {
			t.Errorf("focus %v: title row on %v, want %v", focused, c.Bg, bar)
		}
	}
}

// A list's cursor row is on its theme's Selected, on its Idle while the
// list is out of focus, and an item with no check draws no box
func TestAListOutOfFocusShowsItsCursorIdle(t *testing.T) {
	th := DefaultTheme
	items := []ListItem{{Text: "a"}, {Check: CheckNone, Text: "b"}}
	for idle, want := range map[bool]Style{false: th.Selected, true: th.Idle} {
		r := canvas(8, 2, th)
		r.List(items, 0, 0, ListOpts{IconWidth: 1, Idle: idle, Theme: th})
		if got := [2]string{row(r, 0), row(r, 1)}; got != [2]string{" a", " [ ] b"} || r.Cells[0].Bg != want.Bg || r.Cells[r.W].Bg != th.Text.Bg {
			t.Errorf("idle %v: %q, cursor row on %v", idle, got, r.Cells[0].Bg)
		}
	}
}

// A button in focus holds the theme's pointer, so the choice reads with no
// color, and the region it returns holds the cells a press lands on
func TestAButtonInFocusShowsThePointer(t *testing.T) {
	r := canvas(12, 2, MonoTheme)
	off := r.Button(1, 1, "OK", ButtonOpts{Theme: MonoTheme})
	on := r.Button(6, 1, "No", ButtonOpts{Focused: true, Theme: MonoTheme})
	if got := row(r, 1); got != "  OK  ▸No" {
		t.Errorf("%q", got)
	}
	if !on.Contains(6, 1) || !on.Contains(9, 1) || on.Contains(10, 1) || on.Contains(6, 0) || !off.Contains(4, 1) || off.Contains(5, 1) {
		t.Errorf("on %+v, off %+v", on, off)
	}
}

// A button that cannot be pressed draws in the theme's ButtonOff, in focus or
// out of it, and shows no pointer
func TestADisabledButtonDrawsInButtonOff(t *testing.T) {
	th := DefaultTheme
	th.ButtonOff = Style{Fg: color.RGB{R: 85, G: 85, B: 85}, Bg: color.RGB{R: 170, G: 170, B: 170}}
	r := canvas(8, 1, th)
	r.Button(0, 0, "Off", ButtonOpts{Disabled: true, Focused: true, Theme: th})
	if got := row(r, 0); got != " Off" {
		t.Errorf("%q", got)
	}
	for x := range 5 {
		if c := r.Cells[x]; c.Fg != th.ButtonOff.Fg || c.Bg != th.ButtonOff.Bg {
			t.Fatalf("column %d is %+v", x, c)
		}
	}
}

// A tree sets a node's suffix a column after its label, and a quick status
// bar a label a cell from its value
func TestALabelStandsApartFromWhatFollowsIt(t *testing.T) {
	r := canvas(16, 1, MonoTheme)
	r.Tree([]TreeNode{{Label: "src", Suffix: "(3)"}}, -1, 0, TreeOpts{Theme: MonoTheme})
	if got := row(r, 0); got != "• src (3)" {
		t.Errorf("tree %q", got)
	}
	bar := canvas(16, 1, MonoTheme)
	bar.QuickStatusBar(0, [][2]string{{"Ln", "12"}, {"Col", "4"}}, MonoTheme)
	if got := row(bar, 0); got != "  Ln 12 │ Col 4" {
		t.Errorf("bar %q", got)
	}
}

// A shadow shades the cells its box casts on in the theme's Shadow, each
// keeping its rune
func TestAShadowKeepsTheRunesItShades(t *testing.T) {
	th := DefaultTheme
	r := canvas(6, 3, th)
	r.text(0, 2, "abcdef", th.Text)
	r.Shadow(r.Sub(0, 0, 4, 2), th.Shadow)
	if got := row(r, 2); got != "abcdef" {
		t.Fatalf("%q", got)
	}
	for x, want := range map[int]Style{0: th.Text, 1: th.Shadow, 4: th.Shadow, 5: th.Text} {
		if c := r.Cells[2*r.W+x]; c.Fg != want.Fg || c.Bg != want.Bg {
			t.Errorf("column %d %v on %v, want %+v", x, c.Fg, c.Bg, want)
		}
	}
}

// BenchmarkDraw draws each widget family into a 160x48 screen, as one frame does
func BenchmarkDraw(b *testing.B) {
	const w, h = 160, 48
	th := DefaultTheme
	items := make([]ListItem, 200)
	nodes := make([]TreeNode, 400)
	rows := make([][]string, 60)
	values := make([]float64, 120)
	var opts []Option
	for i := range items {
		items[i] = ListItem{Icon: '▸', Check: CheckState(i % 5), CheckStyle: Style{Fg: color.RGB{R: 9}}, Text: "item number " + strconv.Itoa(i) + " with a fairly long name that is cut"}
	}
	for i := range nodes {
		nodes[i] = TreeNode{Key: strconv.Itoa(i), Label: "node " + strconv.Itoa(i), Depth: i % 6, Expandable: i%6 < 5, Expanded: true, Suffix: " (3 files)", Style: Style{Fg: color.RGB{R: 200, G: 200, B: 200}}}
	}
	for i := range rows {
		rows[i] = []string{strconv.Itoa(i), "name " + strconv.Itoa(i), "a value that is wide enough to be cut somewhere", "ok"}
	}
	for i := range values {
		values[i] = float64(i % 17)
	}
	for i := range 40 {
		opts = append(opts, Option{Name: "option " + strconv.Itoa(i), Hint: "what option " + strconv.Itoa(i) + " does, in a line long enough to matter"})
	}
	ol := NewOptionListState(opts)
	tf := NewTextFieldState("a text field holding a value longer than its box is wide, so it scrolls")
	ed := NewEditorState("")
	for i := range 300 {
		ed.InsertString("line " + strconv.Itoa(i) + " of the editor buffer with some words on it\n")
	}
	var blocks []DocBlock
	for i := range 30 {
		blocks = append(blocks, DocBlock{Kind: DocSection, Text: "Section " + strconv.Itoa(i)},
			DocBlock{Kind: DocEntry, Key: "key" + strconv.Itoa(i), Text: "a description that wraps across the text column more than once when narrow"},
			DocBlock{Kind: DocPara, Text: "A paragraph of prose that wraps over the width of the document, as help text does."})
	}
	doc := NewDocState()
	docOpts := DocOpts{Rule: LineSingle, Gap: 2}
	sections := []BarSection{
		{Label: "mode ", Value: "NORMAL", Priority: 3},
		{Label: "file ", Value: "/a/rather/long/path/to/some/file.go", Priority: 1},
		{Label: "pos ", Spans: []Span{{Text: "120"}, {Text: ":"}, {Text: "44"}}, Priority: 2},
		{Label: "enc ", Value: "utf-8"},
	}
	vs := NewViewportScroll()
	confirm := NewConfirmState(true)
	cells := make([]terminal.Cell, w*h)
	root := NewRegion(cells, w, 0, 0, w, h)
	draws := []struct {
		name string
		draw func(Region)
	}{
		{"fill", func(r Region) { r.FillStyle(th.Text) }},
		{"box", func(r Region) {
			for i := range 8 {
				r.Sub(i*2, i, r.W-i*4, r.H-i*2).BoxStyle(LineType(i%7), th.Border)
			}
		}},
		{"text", func(r Region) {
			for y := range r.H {
				r.Text(0, y, "a line of text that runs across most of the screen width, as a log line does in a viewer", th.Text.Fg, color.RGB{}, terminal.AttrNone)
			}
		}},
		{"list", func(r Region) { r.List(items, 20, 10, ListOpts{Theme: th}) }},
		{"table", func(r Region) { r.Table([]string{"#", "name", "value", "state"}, rows, TableOpts{Theme: th}) }},
		{"tree", func(r Region) {
			r.Tree(nodes, 30, 20, TreeOpts{LineMode: TreeLinesSimple, Theme: th})
		}},
		{"statusbar", func(r Region) {
			for y := range r.H {
				r.Sub(0, y, 60+y, 1).StatusBar(0, sections, BarOpts{Theme: th})
			}
		}},
		{"textfield", func(r Region) {
			for y := range r.H / 3 {
				r.Sub(0, y*3, 50, 3).TextField(tf, TextFieldOpts{Border: LineSingle, Focused: true, Prefix: "> "})
			}
		}},
		{"editor", func(r Region) { r.Editor(ed, EditorOpts{LineNumbers: true, Border: LineRounded, Focused: true}) }},
		{"optionlist", func(r Region) { r.Sub(0, 0, 70, r.H).OptionList(ol, th) }},
		{"form", func(r Region) {
			for y := 0; y+2 < r.H; y += 3 {
				v, _ := r.Field(y, 12, Field{Label: "a field label", Required: true, Help: "help shown under the focused field"}, y == 3, th)
				v.TextInput(tf, "placeholder", y == 3, th)
			}
		}},
		{"modal", func(r Region) {
			c := Center(r, 60, 20).Modal(ModalOpts{Title: "A modal dialog", Hint: "esc", Border: LineDouble, Theme: th})
			c.TextBlock(0, 0, "Body text of the dialog, which is wrapped into the content region of the modal frame over a few lines of output.", th.Text.Fg, color.RGB{}, 0)
		}},
		{"confirm", func(r Region) {
			r.ConfirmDialog(confirm, ConfirmOpts{Title: "Delete", Message: "Delete the selected files? This cannot be undone once it is done.", Destructive: true})
		}},
		{"toast", func(r Region) {
			for s := range ToastSeverity(4) {
				o := DefaultToastOpts("a toast that says something happened", s)
				o.Position, o.Style = ToastPosition(s+2), ToastStyleRounded
				r.Toast(o)
			}
		}},
		{"progress", func(r Region) {
			for i, t := range []ProgressType{ProgressSpinner, ProgressDeterminate, ProgressIndeterminate, ProgressPulse} {
				o := DefaultProgressOpts("Working", "doing the thing", t)
				o.Progress, o.Frame, o.ShowETA = 0.42, i*7, "3s"
				r.Sub(0, i*8, r.W, 8).ProgressOverlay(o)
			}
		}},
		{"sparkline", func(r Region) {
			for y := range r.H {
				r.Sparkline(0, y, r.W, values, SparklineOpts{Style: th.Accent, Gaps: true})
			}
		}},
		{"keyvalue", func(r Region) {
			for y := 0; y < r.H; y += 2 {
				r.KeyValueWrap(y, "some.config.key", "a value long enough that it wraps to a second line in the value column", th.Muted, th.Text, ':')
			}
		}},
		{"doc", func(r Region) {
			doc.Layout(blocks, r.W, docOpts)
			r.Doc(doc, docOpts)
		}},
		{"window", func(r Region) {
			vs.Offset = 30
			r.Window(200, vs, th.Text, func(c Region) {
				for y := 0; y < c.H; y += 4 {
					c.Text(0, y, "content row drawn off screen", th.Text.Fg, color.RGB{}, 0)
				}
			})
		}},
	}
	for _, d := range draws {
		b.Run(d.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				d.draw(root)
			}
		})
	}
}

// A separator left unset is the theme's upright line between two blanks, in
// a tab bar and a status bar alike
func TestAnUnsetSeparatorIsTheThemesLineBetweenBlanks(t *testing.T) {
	th := MonoTheme
	th.Glyphs.Line = LineDouble
	r := canvas(8, 2, th)
	r.rect('·', th.Text)
	r.TabBar(0, []string{"a", "b"}, 0, TabBarOpts{Theme: th})
	r.StatusBar(1, []BarSection{{Value: "a"}, {Value: "b"}}, BarOpts{Align: BarAlignLeft, Theme: th})
	if tabs, bar := row(r, 0), row(r, 1); tabs != "a ║ b···" || bar != " a ║ b" {
		t.Errorf("tabs %q, bar %q", tabs, bar)
	}
}

// A docked panel takes its side of the region and what stands beside it the
// rest, the two covering the region between them; a panel wider than the
// region takes all of it
func TestDockSplitsARegionBetweenAPanelAndTheRest(t *testing.T) {
	root := canvas(10, 6, Theme{}).Sub(1, 1, 7, 4)
	for side, want := range map[Side][2][4]int{
		SideLeft:   {{1, 1, 3, 4}, {4, 1, 4, 4}},
		SideRight:  {{5, 1, 3, 4}, {1, 1, 4, 4}},
		SideTop:    {{1, 1, 7, 3}, {1, 4, 7, 1}},
		SideBottom: {{1, 2, 7, 3}, {1, 1, 7, 1}},
	} {
		panel, rest := Dock(root, side, 3)
		px, py, pw, ph := panel.Bounds()
		rx, ry, rw, rh := rest.Bounds()
		if got := [2][4]int{{px, py, pw, ph}, {rx, ry, rw, rh}}; got != want {
			t.Errorf("side %d: panel and rest %v, want %v", side, got, want)
		}
		if panel, rest = Dock(root, side, 99); panel.W != 7 || panel.H != 4 || rest.W*rest.H != 0 {
			t.Errorf("side %d: a panel past the region is %dx%d beside %dx%d", side, panel.W, panel.H, rest.W, rest.H)
		}
	}
}
