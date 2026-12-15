package tui

import (
	"bytes"
	"unicode"
	"unicode/utf8"

	"github.com/lixenwraith/terminal"
)

// Option is one entry of an option list
type Option struct {
	Name string // what is chosen
	Hint string // a line about it
	Key  rune   // in a menu, the key that picks it at once
}

// OptionListState filters options by the text typed into it, matching name
// or hint regardless of case, and keeps a cursor on the matches. A menu has
// no filter: each option's Key picks it.
type OptionListState struct {
	Options []Option
	Filter  TextFieldState
	Cursor  int  // index into Matches
	Scroll  int  // first match shown
	Menu    bool // no filter; Pick finds an option by its Key

	matches []int
}

// minHintW is the narrowest hint column beside the names; narrower, the
// cursor's hint wraps below the list instead
const minHintW = 16

// NewOptionListState creates a list showing every option
func NewOptionListState(options []Option) *OptionListState {
	return &OptionListState{Options: options}
}

// Matches returns the indices of the options the filter matches, in order,
// keeping the cursor on one of them; the slice is the state's own, valid
// until the next Matches, Chosen, HandleKey or OptionList
func (s *OptionListState) Matches() []int {
	var buf [64]rune
	filter := buf[:0]
	for _, r := range s.Filter.Text {
		filter = append(filter, lower(r))
	}
	s.matches = s.matches[:0]
	for i, o := range s.Options {
		if containsFold(o.Name, filter) || containsFold(o.Hint, filter) {
			s.matches = append(s.matches, i)
		}
	}
	s.Cursor = ClampCursor(s.Cursor, len(s.matches))
	return s.matches
}

// containsFold reports whether s holds sub, which is in lower case,
// regardless of s's case: ASCII both, by bytes.Index over s folded a chunk at
// a time; else rune by rune, as a rune past ASCII can fold to an ASCII one
func containsFold(s string, sub []rune) bool {
	var fb [64]byte
	f := fb[:0]
	for _, r := range sub {
		if r >= utf8.RuneSelf || len(f) == len(fb) {
			return foldScan(s, sub)
		}
		f = append(f, byte(r))
	}
	if len(f) == 0 {
		return true
	}
	var buf [512]byte
	for len(s) >= len(f) {
		w := buf[:min(len(s), len(buf))]
		for i := range w {
			c := s[i]
			if c >= utf8.RuneSelf {
				return foldScan(s, sub)
			}
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			w[i] = c
		}
		if bytes.Index(w, f) >= 0 {
			return true
		}
		if len(w) == len(s) {
			return false
		}
		s = s[len(w)-len(f)+1:] // a match across the chunk's end starts in the next
	}
	return false
}

// foldScan is containsFold rune by rune
func foldScan(s string, sub []rune) bool {
	for i := range s {
		j, k := i, 0
		for k < len(sub) && j < len(s) {
			ch, n := rune(s[j]), 1
			if ch >= utf8.RuneSelf {
				ch, n = utf8.DecodeRuneInString(s[j:])
			}
			if lower(ch) != sub[k] {
				break
			}
			j, k = j+n, k+1
		}
		if k == len(sub) {
			return true
		}
	}
	return false
}

// lower is r in lower case, ASCII without a table lookup
func lower(r rune) rune {
	if r < utf8.RuneSelf {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}
	return unicode.ToLower(r)
}

// Chosen returns the index in Options of the option under the cursor, and
// false when nothing matches
func (s *OptionListState) Chosen() (int, bool) {
	m := s.Matches()
	if len(m) == 0 {
		return 0, false
	}
	return m[s.Cursor], true
}

// HandleKey moves the cursor on Up and Down, or edits the filter, and
// reports whether anything changed
func (s *OptionListState) HandleKey(key terminal.Key, r rune, mod terminal.Modifier) bool {
	n := len(s.Filter.Text)
	switch {
	case key == terminal.KeyUp:
		s.Cursor--
	case key == terminal.KeyDown:
		s.Cursor++
	case s.Menu || !s.Filter.HandleKey(key, r, mod):
		return false
	case len(s.Filter.Text) != n: // every edit adds or takes runes
		s.Cursor = 0
	}
	s.Matches() // keeps the cursor on a match
	return true
}

// Pick returns the index in Options of the option whose Key is r
func (s *OptionListState) Pick(r rune) (int, bool) {
	for i, o := range s.Options {
		if o.Key == r && r != 0 {
			return i, true
		}
	}
	return 0, false
}

// Paste adds pasted text to the filter
func (s *OptionListState) Paste(text string) bool {
	if s.Menu || !s.Filter.Paste(text) {
		return false
	}
	s.Cursor = 0
	return true
}

// layout is how the list fits w columns: the names' width, the column the
// names start at, and the rows below the list that hold the cursor's hint
// where hints do not fit beside the names
func (s *OptionListState) layout(w int) (nameW, nameX, hintRows int) {
	nameX = 2
	if s.Menu {
		nameX = 4
	}
	for _, o := range s.Options {
		nameW = max(nameW, RuneLen(o.Name))
	}
	nameW = min(nameW, (w-nameX)/2)
	if w-nameX-nameW-2 >= minHintW {
		return nameW, nameX, 0
	}
	nameW = w - nameX
	for _, o := range s.Options {
		if o.Hint != "" {
			hintRows = max(hintRows, min(3, WrapCount(o.Hint, max(1, w-2))))
		}
	}
	return nameW, nameX, hintRows
}

// Rows returns the rows the list takes at width w to show every option: the
// filter, a row each, and the cursor's hint where it does not fit beside them
func (s *OptionListState) Rows(w int) int {
	_, _, hintRows := s.layout(w)
	return 1 - boolToInt(s.Menu) + len(s.Options) + hintRows
}

// OptionList draws the filter on the first row, a menu none, and the
// matches below, the cursor row marked with the pointer on the Selected
// background and a menu's keys before the names in the accent style. Hints
// sit muted beside the names or, where that column would be narrower than
// 16, the cursor's hint wraps onto the list's last rows.
func (r Region) OptionList(s *OptionListState, th Theme) {
	if r.W < 4 || r.H < 2 {
		return
	}
	th = th.Full()
	top := 1
	if s.Menu {
		top = 0
	} else {
		r.TextStyled(0, 0, "/", th.Muted)
		r.Sub(2, 0, r.W-2, 1).TextInput(&s.Filter, "type to filter", true, th)
	}
	m := s.Matches()
	if len(m) == 0 {
		r.TextStyled(2, top, "no match", th.Muted)
		return
	}
	nameW, nameX, hintRows := s.layout(r.W)
	rows := max(1, r.H-top-hintRows)
	s.Scroll = AdjustScroll(s.Cursor, s.Scroll, rows, len(m))
	for y := 0; y < rows && s.Scroll+y < len(m); y++ {
		o := &s.Options[m[s.Scroll+y]]
		row := r.Sub(0, top+y, r.W, 1)
		var bg Style
		if s.Scroll+y == s.Cursor {
			bg = th.Selected
			row.FillStyle(th.On(bg))
			row.CellStyled(0, 0, th.Glyphs.Pointer, th.Ink(th.Accent, bg))
		}
		if s.Menu && o.Key != 0 {
			row.CellStyled(2, 0, o.Key, th.Ink(th.Accent, bg))
		}
		row.textCut(nameX, 0, nameW, o.Name, th.On(bg), th.Glyphs.Cut)
		if hintRows == 0 {
			row.textCut(nameX+nameW+2, 0, r.W-nameX-nameW-2, o.Hint, th.Faint(th.Muted, bg), th.Glyphs.Cut)
		}
	}

	// The cursor's hint on the last rows, so the list ends on text; where it
	// runs on, the last row joins its line and the next, cut short
	n := min(hintRows, r.H-top-rows)
	if n <= 0 {
		return
	}
	hint, w := s.Options[m[s.Cursor]].Hint, max(1, r.W-2)
	y0 := r.H - min(WrapCount(hint, w), n)
	i, last := 0, ""
	for l := range wrapLines(hint, w) {
		if i > n { // more than the joined row holds: it ends in the cut mark
			r.CellStyled(1+w, y0+n-1, th.Glyphs.Cut, th.Muted)
			break
		}
		if i == n {
			y, x, rest := y0+n-1, 2+RuneLen(last), w-RuneLen(last)
			switch rest {
			case 0:
				r.CellStyled(x-1, y, th.Glyphs.Cut, th.Muted)
			case 1: // the space joining an empty next line fits; another does not
				ch := th.Glyphs.Cut
				if l == "" {
					ch = ' '
				}
				r.CellStyled(x, y, ch, th.Muted)
			default:
				r.CellStyled(x, y, ' ', th.Muted)
				r.textCut(x+1, y, rest-1, l, th.Muted, th.Glyphs.Cut)
			}
			i++
			continue
		}
		r.text(2, y0+i, l, th.Muted)
		i, last = i+1, l
	}
}
