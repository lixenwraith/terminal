package tui

import (
	"iter"
	"strings"
	"unicode/utf8"
)

// RuneLen returns s's width in cells, a rune each: Flush draws every rune in
// one column, a wide or joining one as U+FFFD
func RuneLen(s string) int {
	return utf8.RuneCountInString(s)
}

// skipRunes returns the byte offset of s's nth rune, len(s) past its end
func skipRunes(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}

// Truncate truncates string with … suffix if exceeds maxLen
func Truncate(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	if RuneLen(s) <= maxLen {
		return s
	}
	return s[:skipRunes(s, maxLen-1)] + "…"
}

// TruncateLeft truncates with … prefix, keeps end of string
func TruncateLeft(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	n := RuneLen(s)
	if n <= maxLen {
		return s
	}
	return "…" + s[skipRunes(s, n-maxLen+1):]
}

// TruncateMiddle keeps start and end, … in middle
func TruncateMiddle(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	n := RuneLen(s)
	if n <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return Truncate(s, maxLen)
	}
	head := (maxLen - 1) / 2
	return s[:skipRunes(s, head)] + "…" + s[skipRunes(s, n-(maxLen-1-head)):]
}

// PadRight pads string with spaces to width
func PadRight(s string, width int) string {
	return s + strings.Repeat(" ", max(width-RuneLen(s), 0))
}

// PadLeft left-pads string with spaces to width
func PadLeft(s string, width int) string {
	return strings.Repeat(" ", max(width-RuneLen(s), 0)) + s
}

// PadCenter centers string within width
func PadCenter(s string, width int) string {
	pad := max(width-RuneLen(s), 0)
	return strings.Repeat(" ", pad/2) + s + strings.Repeat(" ", pad-pad/2)
}

// WrapText wraps text to fit width: at each line break, at spaces, or, in a
// word longer than a line, after its last '.', ',', ':', '/', '[' or ']'
// that fits (a path or a key such as a[0].b); a word without one is cut.
// Returns slice of lines, each no longer than width.
func WrapText(s string, width int) []string {
	var lines []string
	for line := range wrapLines(s, width) {
		lines = append(lines, line)
	}
	return lines
}

// wrapLines yields the lines WrapText returns, each a slice of s, so a
// renderer wraps without building them
func wrapLines(s string, width int) iter.Seq[string] {
	return func(yield func(string) bool) {
		if width <= 0 {
			return
		}
		for line := range strings.SplitSeq(s, "\n") {
			if !wrapLine(line, width, yield) {
				return
			}
		}
	}
}

// WrapCount returns the number of lines WrapText returns, without building them
func WrapCount(s string, width int) int {
	n := 0
	for range wrapLines(s, width) {
		n++
	}
	return n
}

// wrapLine yields the lines of s, which holds no line break, and reports
// whether yield asked for more. A line is cut at its last space, else after
// its last mark, past its start; a space it is cut at is dropped. A mark
// before the cut still counts for the next line.
func wrapLine(s string, width int, yield func(string) bool) bool {
	if s == "" {
		return yield("")
	}
	start, n := 0, 0      // the line's first byte, and its runes before i
	space, mark := -1, -1 // the last space, and the byte after the last mark
	for i, ch := range s {
		if n >= width {
			at := i
			switch {
			case space > start:
				at = space
			case mark > start:
				at = mark
			}
			if !yield(s[start:at]) {
				return false
			}
			start = at
			if at < len(s) && s[at] == ' ' {
				start++
			}
			n = 0
			if start < i {
				n = RuneLen(s[start:i])
			} else if start > i {
				n = -1 // the space at i begins no line
			}
		}
		switch ch {
		case ' ':
			space = i
		case '.', ',', ':', '/', '[', ']':
			mark = i + 1
		}
		n++
	}
	if start < len(s) {
		return yield(s[start:])
	}
	return true
}
