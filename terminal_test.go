package terminal

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"math/rand/v2"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/lixenwraith/color"
)

// fakeBackend records output and the waits it is read with, and replays input
// chunks; an empty chunk, or none left, is a wait passing, and pause holds a
// read that has input back. Its size is 1 by 1 until set, and no resize is
// signaled.
type fakeBackend struct {
	mu         sync.Mutex
	out        bytes.Buffer
	chunks     []string
	waits      []time.Duration
	pause      time.Duration
	gate       chan struct{} // when set, a write waits until it is closed
	woken      chan struct{}
	cols, rows int
}

func (f *fakeBackend) Init() error { return nil }
func (f *fakeBackend) Fini()       {}
func (f *fakeBackend) Size() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return max(f.cols, 1), max(f.rows, 1)
}
func (f *fakeBackend) SetResizeHandler(func(width, height int)) {}

func (f *fakeBackend) Write(p []byte) error {
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.out.Write(p)
	return nil
}

func (f *fakeBackend) Read(wait time.Duration) ([]byte, error) {
	f.mu.Lock()
	f.waits = append(f.waits, wait)
	if f.woken == nil {
		f.woken = make(chan struct{}, 1)
	}
	woken := f.woken
	if len(f.chunks) > 0 {
		c := f.chunks[0]
		f.chunks = f.chunks[1:]
		f.mu.Unlock()
		if c == "" {
			time.Sleep(5 * time.Millisecond) // a wait passing
		}
		time.Sleep(f.pause)
		return []byte(c), nil
	}
	f.mu.Unlock()
	select {
	case <-woken:
	case <-time.After(5 * time.Millisecond):
	}
	return nil, nil
}

func (f *fakeBackend) Wake() {
	f.mu.Lock()
	if f.woken == nil {
		f.woken = make(chan struct{}, 1)
	}
	woken := f.woken
	f.mu.Unlock()
	select {
	case woken <- struct{}{}:
	default:
	}
}

func (f *fakeBackend) written() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.out.String()
}

// synced is what a frame of one row writing s sends with the cursor hidden: s,
// then a reset and a carriage return home, as one synchronized update that hides
// the cursor again as it starts and ends
func synced(s string) string {
	return "\x1b[?2026h\x1b[?25l" + s + "\x1b[0m\r\x1b[?25l\x1b[?2026l"
}

// Each color mode writes each kind of color as such a terminal reads it: 16 colors
// as SGR 30-37/90-97 and 40-47, read on what is behind them, restated from a reset since
// a console's bright colors set bold; a palette index below 16 by those codes in every
// mode, but below 8 under bold; the terminal's own as 39/49; none in ColorModeNone. RGB
// colors reduced to one palette entry are one color, and only a change is sent
func TestColorModesWriteWhatTheTerminalReads(t *testing.T) {
	red, yellow := color.RGB{R: 205}, color.RGB{R: 255, G: 255}
	for _, c := range []struct {
		mode  ColorMode
		cells []Cell
		want  string
	}{
		{ColorMode16, []Cell{{Rune: 'x', Fg: red, Bg: yellow}}, "\x1b[0;97;43mx"},
		{ColorMode16, []Cell{{Rune: 'x', Fg: color.RGB{R: 9}, Bg: color.RGB{R: 196}, Attrs: AttrFg256 | AttrBg256}}, "\x1b[0;91;41mx"},
		{ColorMode16, []Cell{{Rune: 'x', Fg: color.RGB{R: 244}, Attrs: AttrFg256 | AttrBgDefault | AttrBold}}, "\x1b[0;1;37;49mx"},
		{ColorMode16, []Cell{{Rune: 'x', Fg: color.RGB{R: 9}, Attrs: AttrFg256}, {Rune: 'y', Fg: color.RGB{R: 1}, Attrs: AttrFg256}}, "\x1b[0;91;40mx\x1b[0;31;40my"},
		{ColorMode256, []Cell{{Rune: 'x', Attrs: AttrFgDefault | AttrBgDefault}}, "\x1b[0;39;49mx"},
		{ColorMode256, []Cell{{Rune: 'x', Fg: color.RGB{R: 1}, Attrs: AttrFg256}, {Rune: 'y', Fg: color.RGB{R: 1}, Bg: color.RGB{R: 2}, Attrs: AttrFg256 | AttrBg256},
			{Rune: 'z', Fg: color.RGB{R: 3}, Bg: color.RGB{R: 4}, Attrs: AttrFg256 | AttrBg256}}, "\x1b[0;31;48;5;16mx\x1b[42my\x1b[33;44mz"},
		{ColorMode256, []Cell{{Rune: 'x', Fg: color.RGB{R: 1}, Bg: color.RGB{R: 12}, Attrs: AttrFg256 | AttrBg256 | AttrBold},
			{Rune: 'y', Fg: color.RGB{R: 9}, Bg: color.RGB{R: 196}, Attrs: AttrFg256 | AttrBg256 | AttrBold}}, "\x1b[0;1;38;5;1;104mx\x1b[91;48;5;196my"},
		{ColorMode16, []Cell{{Rune: 'x', Fg: red}, {Rune: 'y', Fg: color.RGB{R: 200, G: 10}}}, "\x1b[0;91;40mxy"},
		{ColorMode16, []Cell{{Rune: 'x', Fg: color.RGB{R: 9}, Bg: color.RGB{R: 11}, Attrs: AttrFg256 | AttrBg256}}, "\x1b[0;91;103mx"},
		{ColorMode256, []Cell{{Rune: 'x', Fg: color.RGB{R: 255}}, {Rune: 'y', Fg: color.RGB{R: 250, G: 2, B: 3}}}, "\x1b[0;38;5;196;48;5;16mxy"},
		{ColorModeTrueColor, []Cell{{Rune: 'x', Fg: color.RGB{R: 1, G: 2, B: 3}, Attrs: AttrBgDefault}}, "\x1b[0;38;2;1;2;3;49mx"},
		{ColorModeNone, []Cell{{Rune: 'x', Fg: red, Bg: yellow, Attrs: AttrFg256 | AttrUnderline}, {Rune: 'y', Fg: yellow, Attrs: AttrUnderline}}, "\x1b[0;4mxy"},
	} {
		o := newOutputBuffer(c.mode)
		o.flush(c.cells, len(c.cells), 1)
		if got, want := string(o.buf), synced("\x1b[H"+c.want); got != want {
			t.Errorf("mode %d %+v: %q, want %q", c.mode, c.cells, got, want)
		}
	}
}

// In 16 colors half a block is two pixels, both in the eight colors a background has, so
// a flat picture is flat; but '▄' over black or the terminal's own is a bar's fourth level,
// bright as those beside it
func TestHalfABlockIsTwoPixelsOrALevel(t *testing.T) {
	cyan, night := color.RGB{R: 90, G: 220, B: 250}, color.RGB{R: 26, G: 27, B: 38}
	row := func(runes string, bg color.RGB, attr Attr) (cells []Cell) {
		for _, r := range runes {
			cells = append(cells, Cell{Rune: r, Fg: cyan, Bg: bg, Attrs: attr})
		}
		return cells
	}
	for _, c := range []struct {
		name  string
		cells []Cell
		want  string
	}{
		{"a sparkline", row("▁▂▃▄▅▆▇█", night, 0), "\x1b[0;96;40m▁▂▃▄▅▆▇█"},
		{"one on the terminal's own", row("▁▂▃▄▅▆▇█", night, AttrBgDefault), "\x1b[0;96;49m▁▂▃▄▅▆▇█"},
		{"a flat picture", row("▄▄▄", cyan, 0), "\x1b[0;36;46m▄▄▄"},
		{"one by the upper half", row("▀▀▀", cyan, 0), "\x1b[0;36;46m▀▀▀"},
		{"a letter in the style of a pixel", row("▀a", night, 0), "\x1b[0;36;40m▀\x1b[0;96;40ma"},
	} {
		o := newOutputBuffer(ColorMode16)
		o.flush(c.cells, len(c.cells), 1)
		if got, want := string(o.buf), synced("\x1b[H"+c.want); got != want {
			t.Errorf("%s: %q, want %q", c.name, got, want)
		}
	}
}

// A screen cleared to a color shows it as blank cells on it do, in each color mode
func TestAClearIsTheColorOfItsBlankCells(t *testing.T) {
	for mode := range ColorMode(4) {
		for _, c := range []Cell{{Rune: ' ', Bg: color.RGB{R: 255, G: 215}}, {Rune: ' ', Bg: color.RGB{R: 208}, Attrs: AttrBg256}, {Rune: ' ', Attrs: AttrBgDefault}} {
			var screens [2]*vt
			for i := range screens {
				o := newOutputBuffer(mode)
				if o.resize(3, 1); i == 0 {
					o.clear(c.Bg, c.Attrs)
				} else {
					o.flush([]Cell{c, c, c}, 3, 1)
				}
				screens[i] = newVT(3, 1)
				screens[i].play(t, string(o.buf))
			}
			if got, want := seen(screens[0].screen[1]), seen(screens[1].screen[1]); got != want {
				t.Errorf("mode %d: cleared to %+v it shows %+v, and a blank cell %+v", mode, c, got, want)
			}
		}
	}
}

// Frames of a size allocate nothing once two are drawn, in any color mode
func TestAFrameAllocatesNothing(t *testing.T) {
	const w, h = 40, 8
	var frames [2][]Cell
	for n := range frames {
		for i := range w * h {
			frames[n] = append(frames[n], Cell{Rune: 'a' + rune((i+n)%26), Fg: color.RGB{R: uint8(i), G: 180}, Bg: color.RGB{B: uint8(i / w * 30)}})
		}
	}
	for mode := range ColorMode(4) {
		o, n := newOutputBuffer(mode), 0
		draw := func() {
			n++
			o.flush(frames[n&1], w, h)
			o.buf = o.buf[:0]
		}
		draw()
		draw()
		if allocs := testing.AllocsPerRun(100, draw); allocs != 0 {
			t.Errorf("mode %d: %v allocations a frame", mode, allocs)
		}
	}
}

// An SGR of colors is stored with no bounds check: whichever colors changed, of
// whatever kind and length in any mode, and whatever capacity the buffer has
// left, no store lands past that capacity
func TestAnSGRIsStoredWithinTheBuffer(t *testing.T) {
	free := bytes.Repeat([]byte{0xff}, sgrRoom+4)
	buf := make([]byte, len(free))
	for mode := range ColorMode(4) {
		o := newOutputBuffer(mode)
		for _, attr := range []Attr{0, AttrFg256, AttrBg256, AttrFg256 | AttrBg256 | AttrBold, AttrFgDefault | AttrBgDefault} {
			for _, v := range []uint8{0, 7, 8, 15, 16, 99, 100, 255} {
				c := color.RGB{R: v, G: v, B: v}
				for _, put := range []func([]byte) []byte{
					func(b []byte) []byte { return o.appendStyle(b, c, c, attr) },
					func(b []byte) []byte { return o.appendStyle(b, c, o.lastBg, attr) },
					func(b []byte) []byte { return o.appendBackground(b, c, attr) },
					func(b []byte) []byte { return o.appendColor(b, c, attr, 30, true) },
				} {
					for n := range len(buf) + 1 {
						o.lastFg, o.lastBg, o.lastAttr, o.lastValid = color.RGB{R: 1, B: 1}, color.RGB{R: 2, B: 2}, attr&AttrStyle, true
						copy(buf, free)
						if got := put(buf[:0:n]); !bytes.Equal(buf[n:], free[n:]) {
							t.Fatalf("mode %d, attributes %#x, color %d, capacity %d: %q stored past it", mode, attr, v, n, got)
						}
					}
				}
			}
		}
	}
}

// A cell is drawn as one glyph: a control character, C0 or C1, a format one
// (a bidi control, a zero-width space) or a line separator that a pasted
// value or a log line carried in, or no rune at all, is drawn as a space,
// never sent to the terminal
func TestCellsSendNoControlCharacters(t *testing.T) {
	o := newOutputBuffer(ColorMode256)
	o.flush([]Cell{{Rune: 0x1b}, {Rune: 0x9b}, {Rune: 0x7f}, {Rune: -229}, {Rune: 0xd800}, {Rune: 0x202e}, {Rune: 0x2067}, {Rune: 0x061c}, {Rune: 0x200b}, {Rune: 0x2028}, {Rune: 'é'}}, 11, 1)
	if got, want := string(o.buf), synced("\x1b[H\x1b[0;38;5;16;48;5;16m          é"); got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

// A cell is one column: a rune a terminal draws in none (a combining mark, a
// joining jamo), in two (wide, fullwidth, emoji) or in its neighbor's cluster
// (a spacing mark, a letter such as Thai's sara am) is drawn as U+FFFD, any
// other as itself
func TestEachCellIsOneColumn(t *testing.T) {
	o := newOutputBuffer(ColorMode256)
	var row []Cell
	for _, r := range "\u0301\u20dd\u1161漢Ａ😀✅\U0001f1fa\u093e\u0e33é─❤" {
		row = append(row, Cell{Rune: r})
	}
	o.flush(row, len(row), 1)
	if got, want := string(o.buf), synced("\x1b[H\x1b[0;38;5;16;48;5;16m"+strings.Repeat("\ufffd", 10)+"é─❤"); got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

// A wide rune under AttrWide, with its spacer after it (AttrSpacer, no rune), goes
// once and takes the cursor two columns on; with no spacer after it, or at the row's
// end, it is a cell of one column as any other, as is a spacer with no wide rune
// before it. A change to either half draws the pair whole, and one where a pair was
// draws what the terminal erased of it, the next pair along included.
func TestAWideRuneIsDrawnOnceInTwoColumns(t *testing.T) {
	st := func(r rune, a Attr) Cell { return Cell{Rune: r, Fg: color.RGB{R: 7}, Attrs: AttrFg256 | AttrBg256 | a} }
	a, b, wide, sp := st('a', 0), st('b', 0), st('漢', AttrWide), st(0, AttrSpacer)
	const pen = "\x1b[0;37;40m"
	for _, c := range []struct {
		name     string
		from, to []Cell
		want     string
	}{
		{"a pair", nil, []Cell{a, wide, sp, b}, pen + "a漢b"},
		{"no spacer", nil, []Cell{a, wide, b}, pen + "a\ufffdb"},
		{"at the end", nil, []Cell{a, wide}, pen + "a\ufffd"},
		{"a spacer with a rune", nil, []Cell{wide, st('x', AttrSpacer)}, pen + "\ufffdx"},
		{"a rune of one column", nil, []Cell{st('é', AttrWide), sp}, pen + "é "},
		{"a rune of none", nil, []Cell{st('\u0301', AttrWide), sp}, pen + "\ufffd "},
		{"its rune changed", []Cell{a, wide, sp, b}, []Cell{a, st('字', AttrWide), sp, b}, "\x1b[C" + pen + "字"},
		{"its spacer's color changed", []Cell{wide, sp, b}, []Cell{wide, st(0, AttrSpacer|AttrBold), b}, pen + "漢"},
		{"a cell over its rune", []Cell{wide, sp, b}, []Cell{a, sp, b}, pen + "a "},
		{"a cell over its spacer", []Cell{wide, sp, b}, []Cell{wide, b, b}, pen + "\ufffdb"},
		{"a pair over its spacer", []Cell{a, wide, sp, b}, []Cell{st('字', AttrWide), sp, sp, b}, pen + "字 "},
		{"a rune before a spacer, and a cell after", []Cell{a, sp, b, b, b, b, b}, []Cell{wide, sp, b, b, b, b, a}, pen + "漢\x1b[4Ca"},
	} {
		o := newOutputBuffer(ColorMode256)
		if c.from != nil {
			o.flush(c.from, len(c.from), 1)
			o.buf = o.buf[:0]
		}
		o.flush(c.to, len(c.to), 1)
		want := synced("\x1b[H" + c.want)
		if c.from != nil {
			want = "\x1b[?2026h\x1b[?25l" + c.want + "\x1b[0m\r\x1b[?25l\x1b[?2026l"
		}
		if got := string(o.buf); got != want {
			t.Errorf("%s: %q, want %q", c.name, got, want)
		}
	}
}

// RuneWidth is the columns a terminal draws a rune in: 2 for a wide, fullwidth or
// emoji one, a Hangul syllable or leading jamo; 0 for a mark, a vowel or final
// jamo, a letter its neighbor's cluster takes, a control, a format character or no
// rune; 1 for exactly the runes a cell draws as themselves
func TestRuneWidthIsTheColumnsATerminalDraws(t *testing.T) {
	for r, want := range map[rune]int{'漢': 2, 'Ａ': 2, '😀': 2, '\U0001f1fa': 2, 0xac00: 2, 0x1100: 2,
		0x0301: 0, 0x302a: 0, 0x1161: 0, 0xd7b0: 0, 0x0e33: 0, 0x093e: 0, 0x1b: 0, 0x200b: 0, 0x2028: 0, 0xd800: 0, -1: 0} {
		if got := RuneWidth(r); got != want {
			t.Errorf("U+%04X: %d, want %d", r, got, want)
		}
	}
	for r := range rune(0x110000) {
		if (RuneWidth(r) == 1) != OneColumn(r) {
			t.Fatalf("U+%04X: width %d, a cell draws it as %q", r, RuneWidth(r), CellRune(r))
		}
	}
}

var update = flag.Bool("update", false, "write plain_table.go and web/frame.js's tables from the package")

// plain marks each BMP rune a cell draws as itself: no surrogate, and none a
// drawnAs table holds, whose Unicode a Go release can move. -update writes
// plain_table.go from the tables.
func TestPlainMarksEachRuneACellDrawsAsItself(t *testing.T) {
	var want [0x10000 >> 6]uint64
	held := func(r rune) bool {
		for _, k := range drawnAs {
			if unicode.In(r, k.runes...) {
				return true
			}
		}
		return false
	}
	for r := range rune(0x10000) {
		if utf8.ValidRune(r) && !held(r) {
			want[r>>6] |= 1 << (r & 63)
		}
	}
	if *update {
		var b bytes.Buffer
		b.WriteString("// Code generated by go test -run TestPlainMarksEachRuneACellDrawsAsItself -update; DO NOT EDIT.\n\n" +
			"package terminal\n\n// plain has a bit set for each BMP rune a cell draws as itself, so most text\n" +
			"// skips drawnAs's searches\nvar plain = [0x10000 >> 6]uint64{")
		for i, w := range want {
			if i%4 == 0 {
				b.WriteString("\n")
			}
			fmt.Fprintf(&b, "0x%016x, ", w)
		}
		b.WriteString("\n}\n")
		src, err := format.Source(b.Bytes())
		if err == nil {
			err = os.WriteFile("plain_table.go", src, 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	for r := range rune(0x10000) {
		if got, w := plain[r>>6]>>(r&63)&1, want[r>>6]>>(r&63)&1; got != w {
			t.Fatalf("U+%04X: plain holds %d, drawnAs gives %d", r, got, w)
		}
	}
}

// A frame that changes no cell writes nothing, so drawing an idle screen
// again costs the terminal no bytes
func TestUnchangedFrameWritesNothing(t *testing.T) {
	o := newOutputBuffer(ColorMode256)
	frame := []Cell{{Rune: 'a'}, {Rune: 'é'}}
	o.flush(frame, len(frame), 1)
	o.buf = o.buf[:0]
	if o.flush(frame, len(frame), 1); len(o.buf) != 0 {
		t.Fatalf("unchanged frame wrote %q", string(o.buf))
	}
}

// After each flush the screen shows the frame, its clusters and its plane, in every color
// mode, on a terminal that repeats or not and however it joins a cluster's runes, whatever
// changed, moved, was named or was held before, after a Sync or at a new size, the cursor
// hidden or in its shape at its cell. A frame that changed a cell is one update, the same
// again sends nothing, and a repeat is sent only where it is shorter.
func FuzzTheScreenShowsEachFrame(f *testing.F) {
	for _, width := range []uint8{1, 7, 31, 32, 33, 65, 120} {
		for mode := range uint8(4) {
			f.Add(width, mode, uint64(width)<<8|uint64(mode))
			f.Add(width, mode, 1<<32|uint64(width)<<8|uint64(mode))
		}
	}
	runes := []rune{' ', 0, 'a', 'é', '█', '▀', '▄', '⠿', '─', '\u0301', '漢', '😀'}
	texts := []string{"e\u0301", "\u0915\u093e", "a\u0301\u0302\u0323", "\u2764\ufe0f", "1\ufe0f\u20e3", "\U0001f1eb\U0001f1f7", "\U0001f44d\U0001f3fd",
		"\U0001f469\u200d\U0001f469\u200d\U0001f467", "\u1112\u1161\u11ab", "ab", ""}
	uris := []string{"https://a.example/1", "https://a.example/2", "file:///x", ""}
	const numbers = 6 // of each kind that are named, and one more that never is
	colors := []color.RGB{{}, {R: 1, G: 2, B: 3}, {R: 200, G: 10, B: 10}, {R: 9}, {R: 196}, {R: 7, G: 200, B: 230}, {R: 15, G: 90, B: 255}}
	f.Fuzz(func(t *testing.T, width, mode uint8, seed uint64) {
		// Half the runs are of a few columns, a new size every few frames, and of letters,
		// pairs, clusters and links in one style: how each lies beside the rest is met there
		most, frames, stays := 130, 60, 16
		if seed>>32&1 == 1 {
			most, frames, stays = 6, 400, 4
		}
		w, h, cm := int(width)%most+1, 4+int((seed>>8)%2)*8, ColorMode(mode%4)
		rng := rand.New(rand.NewPCG(seed, uint64(width)))
		cell := func() Cell {
			if most == 6 {
				return Cell{Rune: []rune{'a', 'b', 0, '漢', ClusterFirst + rune(rng.IntN(numbers))}[rng.IntN(5)], Attrs: []Attr{0, AttrWide, AttrSpacer}[rng.IntN(3)]}
			}
			if rng.IntN(16) == 0 {
				return Cell{}
			}
			r := runes[rng.IntN(len(runes))]
			if rng.IntN(12) == 0 {
				r = ClusterFirst + rune(rng.IntN(numbers+1))
			}
			return Cell{Rune: r, Fg: colors[rng.IntN(len(colors))], Bg: colors[rng.IntN(len(colors))],
				Attrs: Attr(rng.Uint32()&rng.Uint32()&rng.Uint32()) & (AttrStyle | AttrFgColor | AttrBgColor | AttrWide | AttrSpacer)}
		}
		frame := make([]Cell, w*h)
		// A pair is a wide rune or a cluster and its spacer, in the rune's style or one of
		// its own, wherever it falls: over a row's end it makes none
		pair := func(i int) {
			c, sp := cell(), cell()
			c.Rune, c.Attrs = runes[len(runes)-1-rng.IntN(2)], c.Attrs&^(AttrWide|AttrSpacer)|AttrWide
			if rng.IntN(3) == 0 {
				c.Rune = ClusterFirst + rune(rng.IntN(numbers+1))
			}
			if rng.IntN(2) == 0 {
				sp = c
			}
			sp.Rune, sp.Attrs = 0, sp.Attrs&^AttrWide|AttrSpacer
			if frame[i] = c; i+1 < len(frame) {
				frame[i+1] = sp
			}
		}
		// A run is one cell over and over, or blanks on one background in
		// foregrounds of their own, as a fill or a flash draws them
		run := func() {
			i, c, blanks := rng.IntN(len(frame)), cell(), rng.IntN(2) == 0
			for k := i; k < min(i+1+rng.IntN(2*w), len(frame)); k++ {
				if frame[k] = c; blanks {
					b := cell()
					frame[k] = Cell{Rune: b.Rune & ' ', Fg: b.Fg, Bg: c.Bg, Attrs: b.Attrs&^(blankMarks|AttrBgColor) | c.Attrs&AttrBgColor}
				}
			}
		}
		change := func(n int) {
			for range n {
				switch rng.IntN(8) {
				case 0, 1:
					run()
				case 2, 3:
					pair(rng.IntN(len(frame)))
				default:
					frame[rng.IntN(len(frame))] = cell()
				}
			}
		}
		// Rows of a span move 1 to 3 up or down, as text scrolls under a line that
		// stays, and the rows they leave take cells of their own
		scroll := func() {
			a := rng.IntN(h - 1)
			b := a + 2 + rng.IntN(h-a-1)
			k := 1 + rng.IntN(min(3, b-a-1))
			fill := (b - k) * w
			if rng.IntN(2) == 0 {
				copy(frame[(a+k)*w:b*w], frame[a*w:(b-k)*w])
				fill = a * w
			} else {
				copy(frame[a*w:(b-k)*w], frame[(a+k)*w:b*w])
			}
			for i := fill; i < fill+k*w; i++ {
				frame[i] = cell()
			}
		}
		for i := range frame {
			frame[i] = cell()
		}
		change(len(frame) / 4)
		plain, rep := newOutputBuffer(cm), newOutputBuffer(cm)
		rep.rep = true
		screens := [2]*vt{newVT(w, h), newVT(w, h)}
		joins := int(seed>>9) % joinKinds
		screens[0].joins, screens[1].joins = joins, joins
		src := source{map[rune]string{}, map[uint32]string{}}
		name := func() {
			n, l := ClusterFirst+rune(rng.IntN(numbers)), uint32(1+rng.IntN(numbers))
			src.clusters[n], src.links[l] = texts[rng.IntN(len(texts))], uris[rng.IntN(len(uris))]
			for _, o := range []*outputBuffer{plain, rep} {
				o.setCluster(n, src.clusters[n])
				o.setLink(l, src.links[l])
			}
		}
		for range numbers {
			name()
		}
		// The plane's rows end where no cell past them holds an extra, or run on past the frame
		var plane [][]Extra
		dress := func() {
			y, x := rng.IntN(h+1), rng.IntN(w)
			for len(plane) <= y {
				plane = append(plane, nil)
			}
			e := Extra{Link: uint32(rng.IntN(numbers + 2)), Under: colors[rng.IntN(len(colors))], Kind: uint8(rng.IntN(4))}
			if rng.IntN(3) == 0 {
				e = Extra{}
			}
			if rng.IntN(8) == 0 {
				plane[y] = nil
			}
			for end := x + 1 + rng.IntN(12); x < end; x++ {
				for len(plane[y]) <= x {
					plane[y] = append(plane[y], Extra{})
				}
				plane[y][x] = e
			}
		}
		for k := range frames {
			// A new size, or a Sync, finds the screen holding cells of its own
			switch rng.IntN(stays) {
			case 0:
				for was := [2]int{w, h}; was == [2]int{w, h}; {
					w, h = 1+rng.IntN(most), 4+rng.IntN(2)*8
				}
				frame = make([]Cell, w*h)
				for i := range frame {
					frame[i] = cell()
				}
				plane = nil
				for s, was := range screens {
					screens[s] = newVT(w, h)
					screens[s].shown, screens[s].shape, screens[s].ink, screens[s].joins = was.shown, was.shape, was.ink, joins
					screens[s].garble(rng)
				}
			case 1:
				plain.clearNext, rep.clearNext = true, true
				screens[0].garble(rng)
				screens[1].garble(rng)
			}
			if rng.IntN(3) == 0 {
				scroll()
				change(rng.IntN(w + 1))
			} else {
				change(rng.IntN(len(frame)/2 + 1))
			}
			if rng.IntN(2) == 0 {
				cursor := Cursor{X: rng.IntN(w+4) - 2, Y: rng.IntN(h+4) - 2, Visible: rng.IntN(4) > 0, Shape: CursorShape(rng.IntN(9)), Color: colors[rng.IntN(len(colors))], Colored: rng.IntN(2) == 0}
				plain.cursor, rep.cursor = cursor, cursor
			}
			switch rng.IntN(8) {
			case 0:
				plane = nil
			case 1, 2, 3:
				for range 1 + rng.IntN(2*h) {
					dress()
				}
			case 4, 5:
				for range 1 + rng.IntN(3*numbers) { // a number's more than once among them
					name()
				}
			}
			for s, o := range []*outputBuffer{plain, rep} {
				o.flushExtras(frame, plane, w, h)
				v, out, c := screens[s], string(o.buf), o.cursor
				v.play(t, out)
				if at := [2]int{max(min(c.X, w-1), 0), max(min(c.Y, h-1), 0)}; v.shown != c.Visible || v.shown && (at != [2]int{v.x, v.y} || v.shape != c.Shape.nested() || v.ink != c.color()) {
					t.Fatalf("%dx%d, frame %d: the cursor is at %d,%d in shape %d and color %#x, shown %v; want %+v", w, h, k, v.x, v.y, v.shape, v.ink, v.shown, c)
				}
				if begin, end := string(csiSyncBegin), string(csiSyncEnd); strings.Contains(out, begin) &&
					(!strings.HasPrefix(out, begin) || strings.Index(out, end) != len(out)-len(end)) {
					t.Fatalf("frame %d is not one update: %q", k, out)
				}
				if at := v.differs(frame, plane, cm, src); at != "" {
					t.Fatalf("mode %d, %dx%d, repeats %v, joins %d, frame %d: %s", cm, w, h, o.rep, joins, k, at)
				}
				if o.flushExtras(frame, plane, w, h); len(o.buf) != len(out) {
					t.Fatalf("mode %d, %dx%d, frame %d: again it sends %q", cm, w, h, k, o.buf[len(out):])
				}
			}
			if len(rep.buf) > len(plain.buf) {
				t.Fatalf("mode %d, %d wide, frame %d: %d bytes with repeats, %d without", cm, w, k, len(rep.buf), len(plain.buf))
			}
			plain.buf, rep.buf = plain.buf[:0], rep.buf[:0]
		}
	})
}

// A blank, a space or no rune with no underline or reverse, shows its background
// alone: on the background the pen holds it costs no SGR, on another that
// background alone, the pen's foreground kept for the glyph after it; a pen that
// underlines or reverses changes as for any cell
func TestABlankTakesItsBackgroundAlone(t *testing.T) {
	red, blue, gray := color.RGB{R: 200}, color.RGB{B: 200}, color.RGB{R: 9, G: 9, B: 9}
	pal := func(r rune, fg, bg uint8) Cell {
		return Cell{Rune: r, Fg: color.RGB{R: fg}, Bg: color.RGB{R: bg}, Attrs: AttrFg256 | AttrBg256}
	}
	for _, c := range []struct {
		mode  ColorMode
		cells []Cell
		want  string
	}{
		{ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray}, {Rune: ' ', Fg: blue, Bg: gray}, {Rune: 'y', Fg: red, Bg: gray}},
			"\x1b[0;38;2;200;0;0;48;2;9;9;9mx y"},
		{ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray}, {Fg: blue, Bg: blue}, {Rune: 'y', Fg: red, Bg: gray}},
			"\x1b[0;38;2;200;0;0;48;2;9;9;9mx\x1b[48;2;0;0;200m \x1b[48;2;9;9;9my"},
		{ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrUnderline}, {Rune: ' ', Fg: blue, Bg: gray}},
			"\x1b[0;4;38;2;200;0;0;48;2;9;9;9mx\x1b[24;38;2;0;0;200m "},
		{ColorMode256, []Cell{pal('x', 196, 236), pal(' ', 21, 236), pal('y', 196, 236)}, "\x1b[0;38;5;196;48;5;236mx y"},
		{ColorMode16, []Cell{pal('x', 9, 4), pal(' ', 2, 4), pal('y', 9, 4)}, "\x1b[0;91;44mx y"},
	} {
		o := newOutputBuffer(c.mode)
		o.flush(c.cells, len(c.cells), 1)
		if got, want := string(o.buf), synced("\x1b[H"+c.want); got != want {
			t.Errorf("mode %d %+v: %q, want %q", c.mode, c.cells, got, want)
		}
	}
}

// On a terminal that repeats, a run of cells that draw alike, the same cell or
// blanks on one background whatever their foregrounds, goes as its first cell and
// CSI n b where that is shorter. A run is found where cells runFar apart are
// alike, runNear once its row has had one: from where the drawing starts, a run
// of runFar cells and one more, and after one, of runNear and one more
func TestRunsOfLikeCellsGoAsRepeats(t *testing.T) {
	red, blue, gray := color.RGB{R: 200}, color.RGB{B: 200}, color.RGB{R: 9, G: 9, B: 9}
	cells := func(n int, c ...Cell) []Cell {
		var row []Cell
		for i := range n {
			row = append(row, c[i%len(c)])
		}
		return row
	}
	x, blueX := Cell{Rune: 'x', Fg: red, Bg: gray}, Cell{Rune: 'x', Fg: red, Bg: blue}
	const pen = "\x1b[0;38;2;200;0;0;48;2;9;9;9m"
	for _, c := range []struct {
		name  string
		cells []Cell
		want  string
	}{
		{"17 x", cells(17, x), pen + "x\x1b[16b"},
		{"16 x", cells(16, x), pen + strings.Repeat("x", 16)},
		{"32 blocks after 3 x", append(cells(3, x), cells(32, Cell{Rune: '█', Fg: red, Bg: gray})...), pen + "xxx█\x1b[31b"},
		{"blanks", cells(24, Cell{Rune: ' ', Fg: blue, Bg: gray}, Cell{Fg: red, Bg: gray, Attrs: AttrBold}),
			"\x1b[0;38;2;0;0;200;48;2;9;9;9m \x1b[23b"},
		{"6 after 17", append(cells(17, x), cells(6, blueX)...), pen + "x\x1b[16b\x1b[48;2;0;0;200mx\x1b[5b"},
		{"6 alone", append(cells(3, blueX), cells(6, x)...), "\x1b[0;38;2;200;0;0;48;2;0;0;200mxxx" + "\x1b[48;2;9;9;9mxxxxxx"},
		{"underlined spaces", append(cells(17, Cell{Rune: ' ', Fg: red, Bg: gray, Attrs: AttrUnderline}), cells(17, Cell{Rune: ' ', Fg: red, Bg: gray})...),
			"\x1b[0;4;38;2;200;0;0;48;2;9;9;9m \x1b[16b\x1b[24m \x1b[16b"},
		{"blanks after a pair", append([]Cell{{Rune: '漢', Fg: red, Bg: gray, Attrs: AttrWide}, {Fg: red, Bg: gray, Attrs: AttrSpacer}}, cells(40, Cell{Rune: ' ', Fg: red, Bg: gray})...),
			pen + "漢 \x1b[39b"},
		{"blanks from a spacer", append(append(cells(15, Cell{Rune: ' ', Fg: red, Bg: gray}), Cell{Rune: '漢', Fg: red, Bg: gray, Attrs: AttrWide},
			Cell{Fg: red, Bg: gray, Attrs: AttrSpacer}), cells(30, Cell{Rune: ' ', Fg: red, Bg: gray})...), pen + strings.Repeat(" ", 15) + "漢" + strings.Repeat(" ", 30)},
	} {
		o := newOutputBuffer(ColorModeTrueColor)
		o.rep = true
		o.flush(c.cells, len(c.cells), 1)
		if got, want := string(o.buf), synced("\x1b[H"+c.want); got != want {
			t.Errorf("%s: %q, want %q", c.name, got, want)
		}
	}
}

// An attribute change from a pen sends the attributes turned off and on and the
// colors that changed, where that is shorter than a reset and both colors: 22 for
// bold and dim off, the one kept put back. A palette foreground below 8 is restated
// as bold comes on, as from a reset, and any behind a shape's sub-parameter, which an
// xterm before 395 takes as SGR 30; 16 colors restate the whole style from one.
func TestAnAttributeChangeSendsWhatChanged(t *testing.T) {
	red, gray, blue := color.RGB{R: 200}, color.RGB{R: 9, G: 9, B: 9}, color.RGB{B: 200}
	const pen = "\x1b[0;1;38;2;200;0;0;48;2;9;9;9mx"
	for _, c := range []struct {
		name  string
		mode  ColorMode
		cells []Cell
		want  string
	}{
		{"bold off", ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrBold}, {Rune: 'y', Fg: red, Bg: gray}}, pen + "\x1b[22my"},
		{"bold off, a background", ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrBold}, {Rune: 'y', Fg: red, Bg: blue}}, pen + "\x1b[22;48;2;0;0;200my"},
		{"bold off, dim kept", ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrBold | AttrDim}, {Rune: 'y', Fg: red, Bg: gray, Attrs: AttrDim}},
			"\x1b[0;1;2;38;2;200;0;0;48;2;9;9;9mx\x1b[22;2my"},
		{"italic off, reverse on, a color", ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrItalic | AttrUnderline},
			{Rune: 'y', Fg: blue, Bg: gray, Attrs: AttrUnderline | AttrReverse}}, "\x1b[0;3;4;38;2;200;0;0;48;2;9;9;9mx\x1b[23;7;38;2;0;0;200my"},
		{"both colors, from a reset", ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrBold}, {Rune: 'y', Fg: blue, Bg: red}},
			pen + "\x1b[0;38;2;0;0;200;48;2;200;0;0my"},
		{"bold on a palette foreground", ColorMode256, []Cell{{Rune: 'x', Fg: color.RGB{R: 1}, Bg: color.RGB{R: 236}, Attrs: AttrFg256 | AttrBg256},
			{Rune: 'y', Fg: color.RGB{R: 1}, Bg: color.RGB{R: 236}, Attrs: AttrFg256 | AttrBg256 | AttrBold}}, "\x1b[0;31;48;5;236mx\x1b[1;38;5;1my"},
		{"16 colors", ColorMode16, []Cell{{Rune: 'x', Fg: red, Attrs: AttrBold}, {Rune: 'y', Fg: red}}, "\x1b[0;1;91;40mx\x1b[0;91;40my"},
		{"strikethrough off", ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrBold | AttrStrikethrough}, {Rune: 'y', Fg: red, Bg: gray, Attrs: AttrBold}},
			"\x1b[0;1;9;38;2;200;0;0;48;2;9;9;9mx\x1b[29my"},
		{"an underline's shape", ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrUnderlineCurly}, {Rune: 'y', Fg: red, Bg: gray, Attrs: AttrUnderlineDotted},
			{Rune: 'z', Fg: red, Bg: gray, Attrs: AttrUnderline}, {Rune: 'w', Fg: red, Bg: gray, Attrs: AttrUnderlineDouble}, {Rune: 'v', Fg: red, Bg: gray}},
			"\x1b[0;4:3;38;2;200;0;0;48;2;9;9;9mx\x1b[4:4;38;2;200;0;0my\x1b[4mz\x1b[4:2;38;2;200;0;0mw\x1b[24mv"},
		{"a shape beside another style", ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrBold | AttrUnderlineCurly | AttrStrikethrough}},
			"\x1b[0;1;4:3;9;38;2;200;0;0;48;2;9;9;9mx"},
		{"a shape alone is no underline", ColorModeTrueColor, []Cell{{Rune: 'x', Fg: red, Bg: gray, Attrs: AttrUnderlineShape}, {Rune: 'y', Fg: red, Bg: gray, Attrs: AttrUnderlineCurly &^ AttrUnderline},
			{Rune: 'z', Fg: red, Bg: gray, Attrs: AttrUnderline}}, "\x1b[0;38;2;200;0;0;48;2;9;9;9mxy\x1b[4mz"},
		{"16 colors draw a shape single", ColorMode16, []Cell{{Rune: 'x', Fg: red, Attrs: AttrUnderlineCurly}, {Rune: 'y', Fg: red, Attrs: AttrUnderlineDotted}}, "\x1b[0;4;91;40mxy"},
		{"no color draws a shape single", ColorModeNone, []Cell{{Rune: 'x', Fg: red, Attrs: AttrUnderlineCurly}}, "\x1b[0;4mx"},
		{"a shape, shorter than a reset", ColorMode256, []Cell{{Rune: 'x', Fg: color.RGB{R: 7}, Bg: color.RGB{R: 236}, Attrs: AttrFg256 | AttrBg256 | AttrBold | AttrItalic},
			{Rune: 'y', Fg: color.RGB{R: 7}, Bg: color.RGB{R: 236}, Attrs: AttrFg256 | AttrBg256 | AttrUnderlineCurly}}, "\x1b[0;1;3;38;5;7;48;5;236mx\x1b[22;23;4:3;37my"},
		{"a shape from a reset, shorter", ColorMode256, []Cell{{Rune: 'x', Fg: color.RGB{R: 7}, Attrs: AttrFg256 | AttrBg256 | AttrBold | AttrItalic | AttrReverse},
			{Rune: 'y', Fg: color.RGB{R: 7}, Attrs: AttrFg256 | AttrBg256 | AttrUnderlineDotted}}, "\x1b[0;1;3;7;38;5;7;40mx\x1b[0;4:4;37;40my"},
	} {
		o := newOutputBuffer(c.mode)
		o.flush(c.cells, len(c.cells), 1)
		if got, want := string(o.buf), synced("\x1b[H"+c.want); got != want {
			t.Errorf("%s: %q, want %q", c.name, got, want)
		}
	}
}

// The cursor moves by the shortest of a cursor position, its column left out in
// the first column, a cursor forward, and a carriage return and line feed from the
// row above with a forward after them; a frame ends home by a carriage return on
// the first row and a position below it
func TestTheCursorMovesTheShortestWay(t *testing.T) {
	const w, h = 30, 4
	a, b := Cell{Rune: 'a', Fg: color.RGB{R: 7}, Attrs: AttrFg256 | AttrBg256}, Cell{Rune: 'b', Fg: color.RGB{R: 7}, Attrs: AttrFg256 | AttrBg256}
	frame := make([]Cell, w*h)
	for i := range frame {
		frame[i] = a
	}
	o := newOutputBuffer(ColorMode256)
	o.flush(frame, w, h)
	o.buf = o.buf[:0]
	for _, at := range [][2]int{{20, 0}, {0, 1}, {9, 2}, {1, 3}} {
		frame[at[1]*w+at[0]] = b
	}
	o.flush(frame, w, h)
	want := "\x1b[?2026h\x1b[?25l\x1b[20C\x1b[0;37;40mb\r\nb\r\n\x1b[9Cb\r\n\x1b[Cb\x1b[0m\x1b[H\x1b[?25l\x1b[?2026l"
	if got := string(o.buf); got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

// A frame whose rows moved by 1 to 3, where they are most of the rows it changed
// and those half the screen, scrolls them: a margin over the changed rows from
// the first of the frame's first three that moved, line feeds at its foot to move
// them up or reverse indexes at its head to move them down, the margin reset, and
// only the rows that came in drawn
func TestMovedRowsScrollInAMargin(t *testing.T) {
	const w, h = 3, 8
	row := func(r rune) []Cell {
		c := Cell{Rune: r, Fg: color.RGB{R: 7}, Attrs: AttrFg256 | AttrBg256}
		return []Cell{c, c, c}
	}
	screen := func(rows string) []Cell {
		var f []Cell
		for _, r := range rows {
			f = append(f, row(r)...)
		}
		return f
	}
	for _, c := range []struct {
		name, from, to, want string
	}{
		{"up a row over a line that stays", "abcdefgS", "bcdefghS", "\x1b[1;7r\x1b[7H\n\x1b[r\x1b[7H\x1b[0;37;40mhhh\x1b[0m\x1b[H"},
		{"down two rows", "abcdefgh", "zyabcdef", "\x1b[1;8r\x1b[H\x1bM\x1bM\x1b[r\x1b[H\x1b[0;37;40mzzz\r\nyyy\x1b[0m\x1b[H"},
		{"up a row under a line that changed", "Tabcdefg", "Ubcdefgh", "\x1b[0;37;40mUUU\x1b[2;8r\x1b[8H\n\x1b[r\x1b[8Hhhh\x1b[0m\x1b[H"},
	} {
		o := newOutputBuffer(ColorMode256)
		o.flush(screen(c.from), w, h)
		o.buf = o.buf[:0]
		o.flush(screen(c.to), w, h)
		if got, want := string(o.buf), "\x1b[?2026h\x1b[?25l"+c.want+"\x1b[?25l\x1b[?2026l"; got != want {
			t.Errorf("%s: %q, want %q", c.name, got, want)
		}
	}
}

// ChangedCells marks exactly the cells where two runs differ, whichever of a
// cell's twelve bytes differs, at any length and offset, in the kernel the build
// selected: plain Go, or with GOEXPERIMENT=simd, AVX2, NEON or wasm SIMD128
func FuzzChangedCells(f *testing.F) {
	for _, n := range []uint16{0, 1, 3, 4, 7, 8, 9, 63, 64, 65, 127, 128, 200, 333} {
		f.Add(n, uint64(n)*0x9e3779b97f4a7c15, uint8(n%5))
	}
	f.Fuzz(func(t *testing.T, size uint16, seed uint64, skip uint8) {
		n := int(size % 400)
		rng := rand.New(rand.NewPCG(seed, uint64(size)))
		a := make([]Cell, n+int(skip%5))
		for i := range a {
			a[i] = Cell{Rune: rng.Int32(), Fg: color.RGB{R: uint8(rng.Uint32()), G: uint8(rng.Uint32()), B: uint8(rng.Uint32())},
				Bg: color.RGB{R: uint8(rng.Uint32()), G: uint8(rng.Uint32()), B: uint8(rng.Uint32())}, Attrs: Attr(rng.Uint32())}
		}
		b := slices.Clone(a)
		if n > 0 {
			for range rng.IntN(n/2 + 2) {
				i := rng.IntN(len(b))
				cell := (*[12]byte)(unsafe.Pointer(&b[i]))
				cell[rng.IntN(12)] ^= 1 << rng.IntN(8)
			}
		}
		a, b = a[skip%5:], b[skip%5:] // a run starting past a block's first cell
		m := ChangedCells(make([]uint64, 1), a, b)
		if len(m) != (len(a)+63)/64 {
			t.Fatalf("%d cells: %d words", len(a), len(m))
		}
		for i := range 64 * len(m) {
			if got, want := m[i>>6]>>(i&63)&1 == 1, i < len(a) && a[i] != b[i]; got != want {
				t.Fatalf("%d cells: cell %d marked %v", len(a), i, got)
			}
		}
	})
}

// vt is a terminal as far as frames drive one: cursor moves, its shape, color and whether
// it shows, a scroll margin and reverse index, SGR, links, erases, runes and REP, the cursor
// held at the right edge as auto-wrap off holds it. A cell holds what it shows, a color as
// an index, RGB or the terminal's own (Attrs' color bits), a wide rune under AttrWide and a
// spacer; a scroll brings rows in in the pen's background, as xterm does.
type vt struct {
	screen              []Cell
	beside              []beside // what each cell holds past its twelve bytes
	width, height, x, y int
	top, bottom         int // the scroll margin's first and last rows
	pen                 Cell
	last                rune // the last rune put, which REP repeats
	shown               bool
	shape               CursorShape
	ink                 uint32 // the cursor's, as Cursor.color has it
	wet                 beside // what a cell put now takes, its text aside
	at                  int    // the cell last put, which a rune that joins one joins
	joins               int    // how it joins a cluster's runes: joinsNone and those after it
}

// beside is a cell's text whole, the URI of its link and its underline's color, zero for
// the text's own
type beside struct {
	text, link string
	under      Extra
}

// How a terminal joins a cluster's runes: none, each a glyph of its own in a column at
// least; those of no width to the cell last put, as xterm, Alacritty and VTE do; or most of
// them, to the cell before its cursor, as tmux does, which U+FE0F widens
const (
	joinsNone = iota
	joinsMarks
	joinsAll
	joinKinds
)

func newVT(width, height int) *vt {
	v := &vt{screen: make([]Cell, width*height), width: width, height: height, bottom: height - 1,
		pen: Cell{Rune: ' ', Attrs: AttrFgDefault | AttrBgDefault}, beside: make([]beside, width*height)}
	for i := range v.screen {
		v.screen[i] = v.pen
	}
	return v
}

func (v *vt) play(t *testing.T, s string) {
	for s != "" {
		switch {
		case s[0] == '\r':
			v.x, s = 0, s[1:]
			continue
		case s[0] == '\n':
			v.feed(v.bottom, v.top, 1)
			s = s[1:]
			continue
		case strings.HasPrefix(s, "\x1bM"):
			v.feed(v.top, v.bottom, -1)
			s = s[2:]
			continue
		case strings.HasPrefix(s, "\x1b]8;"):
			seq, rest, ok := strings.Cut(s[4:], "\x1b\\")
			params, uri, _ := strings.Cut(seq, ";")
			if !ok || (uri == "") != (params == "") || uri != "" && !strings.HasPrefix(params, "id=") {
				t.Fatalf("a link %q", seq)
			}
			v.wet.link, s = uri, rest
			continue
		case strings.HasPrefix(s, "\x1b]12;#"), strings.HasPrefix(s, string(oscCursorOwn)):
			was := v.ink
			if rest, ok := strings.CutPrefix(s, string(oscCursorOwn)); ok {
				v.ink, s = 0, rest
			} else if n, err := strconv.ParseUint(s[6:12], 16, 24); err == nil && s[12:14] == "\x1b\\" {
				v.ink, s = ownColor|uint32(n), s[14:]
			}
			if v.ink == was {
				t.Fatalf("the cursor's color is asked for again, or as none is: %q", s)
			}
			continue
		case s[0] != 0x1b:
			r, n := utf8.DecodeRuneInString(s)
			v.put(t, r)
			s = s[n:]
			continue
		}
		end := 2 + strings.IndexFunc(s[2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e })
		if s[end-1:end+1] == " q" { // DECSCUSR
			v.shape, s = CursorShape(s[2]-'0'), s[end+1:]
			continue
		}
		params, final := strings.Split(s[2:end], ";"), s[end]
		s = s[end+1:]
		// A parameter's sub-parameter, after a colon, is -1 where it has none
		n, sub := make([]int, len(params)), make([]int, len(params))
		for i, p := range params {
			if strings.HasPrefix(p, "58:") { // an underline's color, whole in its sub-parameters
				var c Extra
				if _, err := fmt.Sscanf(p, "58:2::%d:%d:%d", &c.Under.R, &c.Under.G, &c.Under.B); err == nil {
					c.Kind = UnderRGB
				} else if _, err := fmt.Sscanf(p, "58:5:%d", &c.Under.R); err == nil {
					c.Kind = UnderIndex
				} else {
					t.Fatalf("SGR %s", p)
				}
				n[i], sub[i], v.wet.under = 58, -1, c
				continue
			}
			p, q, ok := strings.Cut(p, ":")
			n[i], _ = strconv.Atoi(p)
			if sub[i] = -1; ok {
				sub[i], _ = strconv.Atoi(q)
			}
		}
		// A parameter left out or 0 is its default
		arg := func(i, def int) int {
			if i < len(n) && n[i] > 0 {
				return n[i]
			}
			return def
		}
		switch {
		case final == 'H':
			v.y, v.x = arg(0, 1)-1, arg(1, 1)-1
		case final == 'C':
			v.x = min(v.x+arg(0, 1), v.width-1)
		case final == 'r':
			v.top, v.bottom, v.x, v.y = arg(0, 1)-1, arg(1, v.height)-1, 0, 0
		case final == 'b':
			for range arg(0, 1) {
				v.put(t, v.last)
			}
		case final == 'J':
			for i := range v.screen {
				v.screen[i], v.beside[i] = v.erased(), beside{}
			}
		case final == 'X':
			row := v.y * v.width
			for i := row + v.x; i < min(row+v.x+arg(0, 1), row+v.width); i++ {
				v.halve(i)
				v.screen[i], v.beside[i] = v.erased(), beside{}
			}
		case final == 'm':
			v.sgr(t, n, sub)
		case params[0] == "?25":
			v.shown = final == 'h'
		case params[0] == "?2026":
		default:
			t.Fatalf("unexpected sequence ending %q", final)
		}
	}
}

// feed moves the cursor a row by step, toward edge, a line feed's foot or a
// reverse index's head of the margin, where it scrolls the margin from there
// toward from instead
func (v *vt) feed(edge, from, step int) {
	if v.y != edge {
		v.y = min(max(v.y+step, 0), v.height-1)
		return
	}
	w := v.width
	if step > 0 {
		copy(v.screen[from*w:edge*w], v.screen[(from+1)*w:(edge+1)*w])
		copy(v.beside[from*w:edge*w], v.beside[(from+1)*w:(edge+1)*w])
	} else {
		copy(v.screen[(edge+1)*w:(from+1)*w], v.screen[edge*w:from*w])
		copy(v.beside[(edge+1)*w:(from+1)*w], v.beside[edge*w:from*w])
	}
	for i := range w {
		v.screen[edge*w+i], v.beside[edge*w+i] = v.erased(), beside{}
	}
}

// erased is a cell erased in the pen's background
func (v *vt) erased() Cell {
	return Cell{Rune: ' ', Bg: v.pen.Bg, Attrs: AttrFgDefault | v.pen.Attrs&AttrBgColor}
}

// garble leaves the screen holding cells no frame drew and the cursor anywhere,
// as a terminal's reflow or another program's output leaves them
func (v *vt) garble(rng *rand.Rand) {
	for i := range v.screen {
		v.screen[i] = Cell{Rune: '?', Fg: color.RGB{R: 7}, Bg: color.RGB{R: uint8(rng.IntN(9))}, Attrs: AttrBold}
		v.beside[i] = beside{"?", "none's", Extra{Kind: UnderIndex}}
	}
	v.x, v.y = rng.IntN(v.width), rng.IntN(v.height)
}

// put draws r at the cursor in the pen and moves on, held at the right edge: a rune
// RuneWidth makes two columns wide fills the cell and the next, one of no width that joins
// no cell fills one. A write to half of a wide rune erases its other half, to a cell no
// frame draws, as each terminal erases it its own way.
func (v *vt) put(t *testing.T, r rune) {
	n, row := max(RuneWidth(r), 1), v.y*v.width
	if v.join(row, r) {
		return
	}
	if v.x+n > v.width {
		if v.joins == joinsAll {
			return
		}
		n = 1 // what a terminal draws of one that does not fit is its own
	}
	v.halve(row + v.x)
	v.halve(row + v.x + n - 1)
	v.pen.Rune, v.last, v.at = r, r, row+v.x
	v.screen[v.at], v.beside[v.at] = v.pen, beside{string(r), v.wet.link, v.wet.under}
	if n == 2 {
		v.widen(v.at)
	}
	v.x = min(v.x+n, v.width-1)
}

// halve erases the other half of the wide rune cell i is a half of
func (v *vt) halve(i int) {
	switch {
	case v.screen[i].Attrs&AttrSpacer != 0:
		v.screen[i-1] = Cell{Rune: -1}
	case v.screen[i].Attrs&AttrWide != 0:
		v.screen[i+1] = Cell{Rune: -1}
	}
}

// widen gives cell i its spacer
func (v *vt) widen(i int) {
	c := v.screen[i]
	v.screen[i].Attrs |= AttrWide
	v.screen[i+1] = Cell{Fg: c.Fg, Bg: c.Bg, Attrs: c.Attrs | AttrSpacer}
	v.beside[i+1] = beside{"", v.beside[i].link, v.beside[i].under}
}

// join draws r in the cell that takes it, of those whose row starts at row, and reports
// whether one did, or tmux drew it nowhere
func (v *vt) join(row int, r rune) bool {
	at := v.at
	if v.joins == joinsAll {
		if at = row + v.x - 1; v.x == 0 {
			return RuneWidth(r) == 0
		}
		if v.screen[at].Attrs&AttrSpacer != 0 {
			at--
		} else if v.screen[at].Attrs&AttrWide != 0 { // the cursor held on its second column
			return RuneWidth(r) == 0
		}
	}
	to := &v.beside[at]
	if !v.joined(to.text, r) {
		return false
	}
	if to.text += string(r); r == styled && v.joins == joinsAll && v.screen[at].Attrs&AttrWide == 0 {
		v.halve(row + v.x)
		v.widen(at)
		v.x = min(v.x+1, v.width-1)
	}
	return true
}

// joined reports whether the terminal draws r in the cell that holds text
func (v *vt) joined(text string, r rune) bool {
	last, _ := utf8.DecodeLastRuneInString(text)
	region := func(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
	switch v.joins {
	case joinsNone:
		return false
	case joinsMarks:
		return RuneWidth(r) == 0
	}
	return RuneWidth(r) == 0 || last == 0x200d || r >= 0x1f3fb && r <= 0x1f3ff || region(last) && region(r) && utf8.RuneCountInString(text) == 1
}

// sgrOn and sgrOff are the SGR parameters that set and clear style bits;
// underlines are SGR 4's sub-parameters' shapes, 0 none
var (
	sgrOn      = map[int]Attr{1: AttrBold, 2: AttrDim, 3: AttrItalic, 5: AttrBlink, 7: AttrReverse, 9: AttrStrikethrough}
	sgrOff     = map[int]Attr{22: AttrBold | AttrDim, 23: AttrItalic, 24: AttrUnderline | AttrUnderlineShape, 25: AttrBlink, 27: AttrReverse, 29: AttrStrikethrough}
	underlines = map[int]Attr{0: 0, 1: AttrUnderline, 2: AttrUnderlineDouble, 3: AttrUnderlineCurly, 4: AttrUnderlineDotted}
)

func (v *vt) sgr(t *testing.T, n, sub []int) {
	for i := 0; i < len(n); i++ {
		if sub[i] >= 0 && n[i] != 4 {
			t.Fatalf("SGR %d with a sub-parameter", n[i])
		}
		switch p := n[i]; {
		case p == 0:
			v.pen = Cell{Rune: ' ', Attrs: AttrFgDefault | AttrBgDefault}
			v.wet.under = Extra{}
		case p == 58:
		case p == 59:
			v.wet.under = Extra{}
		case p == 4:
			k := sub[i]
			if k < 0 {
				k = 1
			}
			shape, ok := underlines[k]
			if !ok {
				t.Fatalf("SGR 4:%d", sub[i])
			}
			v.pen.Attrs = v.pen.Attrs&^(AttrUnderline|AttrUnderlineShape) | shape
		case sgrOn[p] != 0:
			v.pen.Attrs |= sgrOn[p]
		case sgrOff[p] != 0:
			v.pen.Attrs &^= sgrOff[p]
		case p == 39, p == 49:
			v.color(p == 39, color.RGB{}, AttrFgDefault)
		case p >= 30 && p <= 37, p >= 40 && p <= 47:
			v.color(p < 40, color.RGB{R: uint8(p % 10)}, AttrFg256)
		case p >= 90 && p <= 97, p >= 100 && p <= 107:
			v.color(p < 100, color.RGB{R: uint8(p%10 + 8)}, AttrFg256)
		case (p == 38 || p == 48) && n[i+1] == 5:
			v.color(p == 38, color.RGB{R: uint8(n[i+2])}, AttrFg256)
			i += 2
		case p == 38 || p == 48:
			v.color(p == 38, color.RGB{R: uint8(n[i+2]), G: uint8(n[i+3]), B: uint8(n[i+4])}, 0)
			i += 4
		default:
			t.Fatalf("unexpected SGR %d", p)
		}
	}
}

// color sets the pen's foreground or background, kind AttrFg256 for an index,
// AttrFgDefault for the terminal's own and none for RGB
func (v *vt) color(fg bool, c color.RGB, kind Attr) {
	if fg {
		v.pen.Fg, v.pen.Attrs = c, v.pen.Attrs&^AttrFgColor|kind
		return
	}
	v.pen.Bg, v.pen.Attrs = c, v.pen.Attrs&^AttrBgColor|kind<<1
}

// shownRow is row as a terminal in mode shows it, as vt holds it: a wide rune
// under AttrWide alone, two columns wide, with a spacer after it (AttrSpacer, no
// rune) fills both in its style, and any other cell is shown as one
func shownRow(row []Cell, mode ColorMode) []Cell {
	out := make([]Cell, len(row))
	for x := 0; x < len(row); x++ {
		c := shown(row[x], mode)
		if x+1 < len(row) && row[x].Attrs&(AttrWide|AttrSpacer) == AttrWide && (RuneWidth(row[x].Rune) == 2 || row[x].Rune > utf8.MaxRune) &&
			row[x+1].Attrs&AttrSpacer != 0 && row[x+1].Rune == 0 {
			out[x], out[x+1] = c, Cell{Fg: c.Fg, Bg: c.Bg, Attrs: c.Attrs | AttrSpacer}
			out[x].Rune, out[x].Attrs = row[x].Rune, c.Attrs|AttrWide
			x++
			continue
		}
		out[x] = c
	}
	return out
}

// shown is c as a terminal in mode shows it in one column, its colors as vt holds
// them: an underline's shape shows with one alone, and not in 16 colors or none
func shown(c Cell, mode ColorMode) Cell {
	if mode == ColorMode16 {
		return shown16(c)
	}
	channel := func(v color.RGB, palette, own bool) (color.RGB, Attr) {
		switch {
		case mode == ColorModeNone || own:
			return color.RGB{}, AttrFgDefault
		case palette:
			return color.RGB{R: v.R}, AttrFg256
		case mode == ColorMode256:
			return color.RGB{R: color.RGBTo256(v)}, AttrFg256
		}
		return v, 0
	}
	fg, fk := channel(c.Fg, c.Attrs&AttrFg256 != 0, c.Attrs&AttrFgDefault != 0)
	bg, bk := channel(c.Bg, c.Attrs&AttrBg256 != 0, c.Attrs&AttrBgDefault != 0)
	style := c.Attrs & AttrStyle
	if style&AttrUnderline == 0 || mode == ColorModeNone {
		style &^= AttrUnderlineShape
	}
	return Cell{Rune: CellRune(c.Rune), Fg: fg, Bg: bg, Attrs: style | fk | bk<<1}
}

// shown16 is c as 16 colors show it, the rule said apart from the code that has it: from
// what is seen, a front color on a back one that a reversed cell has the other way about,
// by color's tables alone
func shown16(c Cell) Cell {
	is := func(a Attr) bool { return c.Attrs&a != 0 }
	slot := func(v color.RGB, index, own bool, def uint8) (i uint8, named bool) {
		switch {
		case own:
			return def, false
		case index:
			return color.Xterm256To16(v.R), v.R < 16
		}
		return color.RGBTo16(v), false
	}
	fg, fgNamed := slot(c.Fg, is(AttrFg256), is(AttrFgDefault), 7)
	bg, bgNamed := slot(c.Bg, is(AttrBg256), is(AttrBgDefault), 0)
	front, frontNamed, back, backNamed, backOwn := fg, fgNamed, bg, bgNamed, is(AttrBgDefault)
	if is(AttrReverse) {
		front, frontNamed, back, backNamed, backOwn = bg, bgNamed, fg, fgNamed, is(AttrFgDefault)
	}
	seen := back // the color behind, one of eight unless its program says other
	if !backNamed || is(AttrReverse) {
		seen %= 8
	}
	reads := func(on uint8, colors ...uint8) bool {
		for _, i := range colors {
			if color.Legible16(i, on) != i {
				return false
			}
		}
		return true
	}
	bold, italic, underline := is(AttrBold), is(AttrItalic), is(AttrUnderline)
	if bright := front > 8 || bold && front > 0 && front < 8; is(AttrDim) && bright && reads(seen, front%8) {
		front, bold = front%8, false
	}
	alike := !is(AttrFgDefault|AttrBgDefault) && !fgNamed && !bgNamed && is(AttrFg256) == is(AttrBg256) &&
		(c.Fg == c.Bg || is(AttrFg256) && c.Fg.R == c.Bg.R)
	switch blocks := c.Rune >= '▀' && c.Rune <= '▟' || c.Rune >= '⠀' && c.Rune <= '⣿'; {
	case blocks:
		italic, underline = false, false
		if !frontNamed && (c.Rune == '▀' || c.Rune == '▄' && back != 0 && !backOwn) {
			front, bold = front%8, false
		}
	case alike:
		front, bold, italic, underline = seen, false, false, false
	default:
		if !frontNamed {
			front = color.Legible16(front, seen)
		}
		if front == 0 && reads(seen, 0) || front < 8 && reads(seen, front) && !reads(seen, front+8) {
			bold = false // black gone gray, or a color gone too bright
		}
		up := uint8(0)
		if bold {
			up = 8
		}
		if is(AttrReverse) { // the color of a style is then behind the text
			italic, underline = italic && reads(2, front|up), underline && reads(6, front|up)
		} else {
			italic, underline = italic && reads(seen, 2|up), underline && reads(seen, 6|up)
		}
	}
	bold = bold || is(AttrReverse) && front > 7
	out := Cell{Rune: CellRune(c.Rune), Attrs: c.Attrs & (AttrBlink | AttrReverse | AttrStrikethrough)}
	for a, on := range map[Attr]bool{AttrBold: bold, AttrItalic: italic, AttrUnderline: underline} {
		if on {
			out.Attrs |= a
		}
	}
	if fg, bg = front, seen; is(AttrReverse) {
		fg, bg = seen, front
	}
	if out.Fg, out.Attrs = (color.RGB{R: fg}), out.Attrs|AttrFg256; is(AttrFgDefault) && fg == 7 {
		out.Fg, out.Attrs = color.RGB{}, out.Attrs&^AttrFgColor|AttrFgDefault
	}
	if out.Bg, out.Attrs = (color.RGB{R: bg}), out.Attrs|AttrBg256; is(AttrBgDefault) && bg == 0 {
		out.Bg, out.Attrs = color.RGB{}, out.Attrs&^AttrBgColor|AttrBgDefault
	}
	return out
}

// seen is what of a shown cell the eye sees: all of it, but a space neither
// underlined, reversed nor struck through shows its background alone
func seen(c Cell) Cell {
	if c.Rune == ' ' && c.Attrs&(AttrUnderline|AttrReverse|AttrStrikethrough) == 0 {
		return Cell{Rune: ' ', Bg: c.Bg, Attrs: c.Attrs & AttrBgColor}
	}
	return c
}

// A paste arrives as one event, whatever reads split it into: an escape
// inside it is text even when a poll times out on it, and a paste the
// terminal never ends ends when input pauses, whether reads time out or
// block. With paste mode off, a paste marker is no paste.
func TestPasteArrivesWhole(t *testing.T) {
	defer func(d time.Duration) { pasteIdle = d }(pasteIdle)
	paste := func(s string) Event { return Event{Type: EventPaste, Text: s} }
	expectEvents(t, map[string]input{
		"split":    {chunks: []string{"a\x1b[20", "0~", "\x1b", "", "[A one\ntwo\x1b[2", "01~b"}, want: []Event{key('a'), paste("\x1b[A one\ntwo"), key('b')}},
		"unended":  {idle: 20 * time.Millisecond, chunks: []string{"\x1b[200~ab\x1b[2", "", "", "", "", "", "", "", "", "", "q"}, want: []Event{paste("ab\x1b[2"), key('q')}},
		"blocking": {idle: 20 * time.Millisecond, pause: 40 * time.Millisecond, chunks: []string{"\x1b[200~ab", "q"}, want: []Event{paste("ab"), key('q')}},
		"mode off": {off: true, chunks: []string{"\x1b[200~q"}, want: []Event{key('q')}},
	})
}

// stepBackend hands the reader the chunks a test sends, one a read, a nil one
// a wait passing, and tells the test the wait each read was given
type stepBackend struct {
	fakeBackend
	in    chan []byte
	waits chan time.Duration
}

func newStepBackend() *stepBackend {
	s := &stepBackend{in: make(chan []byte), waits: make(chan time.Duration, 1)}
	s.woken = make(chan struct{}, 1)
	return s
}

func (s *stepBackend) Read(wait time.Duration) ([]byte, error) {
	s.waits <- wait
	select {
	case c := <-s.in:
		return c, nil
	case <-s.woken:
		return nil, nil
	}
}

// A reader with nothing pending waits on input with no limit, so a terminal
// nobody types at costs no wakeups. A lone ESC, a paste and an exchange with the
// terminal bound the wait by what is left of theirs; an ask wakes it, and stopping
// ends it.
func TestAReaderWaitsOnlyForWhatIsPending(t *testing.T) {
	s := newStepBackend()
	r := newInputReader(s)
	r.pasteMode.Store(true)
	r.sources, r.write = KeySourceProtocol, func([]byte, bool, bool) bool { return true }
	r.start()
	next := func(what string, ok func(time.Duration) bool) {
		t.Helper()
		select {
		case w := <-s.waits:
			if !ok(w) {
				t.Fatalf("%s: read waits %v", what, w)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: no read", what)
		}
	}
	unbounded := func(w time.Duration) bool { return w < 0 }
	next("idle", unbounded)
	s.in <- []byte("\x1b")
	next("ESC", func(w time.Duration) bool { return w > 0 && w <= escapeWait })
	time.Sleep(escapeWait)
	s.in <- nil
	next("Escape sent", unbounded)
	s.in <- []byte("\x1b[200~ab")
	next("pasting", func(w time.Duration) bool { return w > 0 && w <= pasteIdle })
	s.in <- []byte("\x1b[201~")
	next("pasted", unbounded)
	r.askKeys(KeyReportReleases, KeySourceProtocol)
	next("ask taken", func(w time.Duration) bool { return w > protoTimeout/2 && w <= protoTimeout })
	r.stop()
	select {
	case <-r.doneCh:
	default:
		t.Fatal("stopping left the reader waiting")
	}
}

// ESC ESC is Escape before a paste, in one read or split after the second
// ESC, and before a report no key sends, a frame's answer or the pointer's; before
// another sequence it is Alt and that key (rxvt's Alt+arrows); alone, once input
// pauses, Alt+Escape
func TestDoubleEscape(t *testing.T) {
	esc := Event{Type: EventKey, Key: KeyEscape}
	altEsc := Event{Type: EventKey, Key: KeyEscape, Modifiers: ModAlt}
	pasted := Event{Type: EventPaste, Text: "hi"}
	expectEvents(t, map[string]input{
		"one read": {chunks: []string{"\x1b\x1b[200~hi\x1b[201~"}, want: []Event{esc, pasted}},
		"split":    {chunks: []string{"\x1b\x1b", "[200~hi\x1b[201~"}, want: []Event{esc, pasted}},
		"alt+up":   {chunks: []string{"\x1b\x1b[A"}, want: []Event{{Type: EventKey, Key: KeyUp, Modifiers: ModAlt}}},
		"answer":   {chunks: []string{"\x1b", "\x1b[0n", "\x1b", "\x1b[?62;22c"}, want: []Event{esc, esc}},
		"pointer":  {chunks: []string{"\x1b\x1b[<35;5;3M"}, want: []Event{esc, {Type: EventMouse, MouseX: 4, MouseY: 2, MouseAction: MouseActionMove}}},
		"alone":    {chunks: []string{"\x1b\x1b"}, want: []Event{altEsc}},
	})
}

// linkBackend is a terminal a round trip away that answers in order what is asked
// of it, once it is up: over a heavy frame it is busy for over before it answers and
// as long again, drawing it. What it sends waits in sent until it has arrived
type linkBackend struct {
	fakeBackend
	trip, over time.Duration
	free       time.Time // when it is up, or done with the last heavy frame
	sent       []arrival
	stirs      chan bool // something was sent, or true for a Wake
}

type arrival struct {
	at   time.Time
	data string
}

func (l *linkBackend) keySources() KeySource { return KeySourceProtocol }
func (l *linkBackend) suspend() error        { return nil }

func (l *linkBackend) Write(p []byte) error {
	l.fakeBackend.Write(p)
	at := time.Now()
	if at.Before(l.free) {
		at = l.free
	}
	if len(p) > tripBytes {
		at = at.Add(l.over)
		l.free = at.Add(l.over)
	}
	at = at.Add(l.trip)
	for i := range p {
		for q, a := range map[string]string{string(csiDA1): "\x1b[?62c", string(csiStatus): "\x1b[0n"} {
			if bytes.HasPrefix(p[i:], []byte(q)) {
				l.send(at, a)
			}
		}
	}
	return nil
}

func (l *linkBackend) send(at time.Time, data string) {
	l.mu.Lock()
	l.sent = append(l.sent, arrival{at, data})
	l.mu.Unlock()
	l.stir(false)
}

func (l *linkBackend) stir(wake bool) {
	select {
	case l.stirs <- wake:
	default:
	}
}

func (l *linkBackend) Wake() { l.stir(true) }

func (l *linkBackend) Read(wait time.Duration) ([]byte, error) {
	var passed <-chan time.Time
	if wait >= 0 {
		passed = time.After(wait)
	}
	for {
		var next <-chan time.Time
		l.mu.Lock()
		if len(l.sent) > 0 {
			a := l.sent[0]
			if left := time.Until(a.at); left > 0 {
				next = time.After(left)
			} else {
				l.sent = l.sent[1:]
				l.mu.Unlock()
				return []byte(a.data), nil
			}
		}
		l.mu.Unlock()
		select {
		case <-next:
		case wake := <-l.stirs:
			if wake {
				return nil, nil
			}
		case <-passed:
			return nil, nil
		}
	}
}

// A lone ESC is Escape once what may follow it is late by the link: 10 ms on where
// the terminal answers at once, however slowly it starts, over heavy frames or while
// it is drawn to without a pause, and until answers enough tell the round trip;
// behind a link the trip and 10 ms more, up to 100. A wake ends no wait.
func TestALoneEscapeWaitsByTheLink(t *testing.T) {
	const ms = time.Millisecond
	each := func(pause time.Duration, heavy bool) func(int) (bool, time.Duration) {
		return func(int) (bool, time.Duration) { return heavy, pause }
	}
	behind := func(gap time.Duration) func(int) (bool, time.Duration) { // a little frame gap behind each heavy one
		return func(i int) (bool, time.Duration) { return i%2 == 0, []time.Duration{gap, 400 * ms}[i%2] }
	}
	for _, c := range []struct {
		name       string
		trip, late time.Duration // late is how long the terminal takes to start
		over       time.Duration // and what a heavy frame keeps it busy for, twice
		frames     int
		frame      func(i int) (heavy bool, pause time.Duration)
		want       time.Duration
	}{
		{"local", 1 * ms, 0, 0, 9, each(1000*ms, false), 10 * ms},
		{"local, a frame of its display behind", 17 * ms, 0, 0, 9, each(1000*ms, false), 10 * ms},
		{"local, asked as it started", 1 * ms, 200 * ms, 0, 1, each(1000*ms, false), 10 * ms},
		{"local, heavy frames alone", 1 * ms, 0, 100 * ms, 20, each(1000*ms, true), 10 * ms},
		{"local, asked before it has taken a heavy one", 1 * ms, 0, 100 * ms, 40, behind(80 * ms), 10 * ms},
		{"local, asked before it has drawn a heavy one", 1 * ms, 0, 100 * ms, 40, behind(150 * ms), 10 * ms},
		{"a link drawn over without a pause", 60 * ms, 0, 0, 99, each(16*ms, false), 10 * ms},
		{"a link not measured yet", 60 * ms, 0, 0, 8, each(1000*ms, false), 10 * ms},
		{"a link", 60 * ms, 0, 0, 9, each(1000*ms, false), 70 * ms},
		{"a long link", 400 * ms, 0, 0, 9, each(1000*ms, false), 100 * ms},
	} {
		synctest.Test(t, func(t *testing.T) {
			l := &linkBackend{trip: c.trip, over: c.over, free: time.Now().Add(c.late), stirs: make(chan bool, 1)}
			l.cols, l.rows = 100, 40
			term := newTerm(l, ColorModeTrueColor)
			if err := term.Init(); err != nil {
				t.Fatal(err)
			}
			defer term.Fini()
			cells := make([]Cell, l.cols*l.rows)
			for i := range c.frames {
				changed := cells[:1]
				heavy, pause := c.frame(i)
				if heavy {
					changed = cells
				}
				for j := range changed {
					changed[j] = Cell{Rune: 'a' + rune((i+j)%26), Fg: color.RGB{R: uint8(j), G: uint8(i)}}
				}
				term.Flush(cells, l.cols, l.rows)
				time.Sleep(pause)
			}
			time.Sleep(time.Second) // the last answers are in
			escape := func(rest string, after time.Duration) (Event, time.Duration) {
				start := time.Now()
				l.send(start, "\x1b")
				time.Sleep(after)
				l.Wake()
				if rest != "" {
					l.send(time.Now(), rest)
				}
				ev := term.PollEvent()
				return ev, time.Since(start)
			}
			if ev, took := escape("", c.want/2); ev.Key != KeyEscape || took != c.want {
				t.Errorf("%s: %v came after %v; want Escape after %v", c.name, ev.Key, took, c.want)
			}
			if ev, _ := escape("[A", c.want-ms); ev.Key != KeyUp {
				t.Errorf("%s: a sequence cut for %v reads as %v, want Up", c.name, c.want-ms, ev.Key)
			}
		})
	}
	if left := (&inputReader{source: KeySourceProtocol}).escapeLeft(); left >= 0 {
		t.Errorf("under the key protocol an ESC waits %v; want no limit, as one begins a sequence there", left)
	}
}

func key(r rune) Event { return Event{Type: EventKey, Key: KeyRune, Rune: r} }

// parsed is what a reader sends for input arriving in chunks without pauses,
// and how many bytes it still holds back for the rest of a sequence
func parsed(chunks ...string) (events []Event, held int) {
	return parsedBy(&inputReader{}, chunks...)
}

// probing is a reader awaiting the REP probe's answers, counting the reports at
// column 3 in reps
func probing(reps *int) *inputReader {
	return &inputReader{repAsked: true, repBy: time.Now().Add(time.Hour), rep: func() { *reps++ }}
}

// parsedBy is parsed by the reader r
func parsedBy(r *inputReader, chunks ...string) (events []Event, held int) {
	r.eventCh = make(chan Event, 4096)
	r.pasteMode.Store(true)
	var buf []byte
	for _, c := range chunks {
		buf = append(buf, c...)
		buf = buf[r.parseInput(buf):]
	}
	close(r.eventCh)
	for ev := range r.eventCh {
		events = append(events, ev)
	}
	return events, len(buf)
}

// Every sequence the key tables hold reads as its key, and the key after it
// as itself
func TestKnownSequencesKeepTheirKeys(t *testing.T) {
	for _, s := range csiSequences {
		want := []Event{{Type: EventKey, Key: s.key, Modifiers: s.mod}, key('x')}
		if s.key > KeyCtrlUnderscore {
			want = want[1:] // a key reported in full alone
		}
		if got, _ := parsed("\x1b[" + s.seq + "x"); !slices.Equal(got, want) {
			t.Errorf("ESC [ %s: got %+v, want %+v", s.seq, got, want)
		}
	}
}

// In full a terminal's bytes read as far as they say: a control byte is Ctrl
// with its character, Backtab is Tab with Shift, a capital its letter with
// Shift, a character typed alone its text, and the keypad in application mode
// its own keys, which at presses type their characters as other keys do
func TestATerminalsBytesReadInFull(t *testing.T) {
	full := func(k Key, r, shifted rune, text string, m Modifier) Event {
		return Event{Type: EventKey, Key: k, Rune: r, Shifted: shifted, Text: text, Modifiers: m, Report: KeyReportFull}
	}
	for _, c := range []struct {
		name, in string
		want     Event
	}{
		{"ctrl+b", "\x02", full(KeyRune, 'b', 0, "", ModCtrl)},
		{"ctrl+space", "\x00", full(KeyRune, ' ', 0, "", ModCtrl)},
		{"a capital", "A", full(KeyRune, 'a', 'A', "A", ModShift)},
		{"é", "é", full(KeyRune, 'é', 0, "é", 0)},
		{"alt+a", "\x1ba", full(KeyRune, 'a', 0, "", ModAlt)},
		{"backtab", "\x1b[Z", full(KeyTab, 0, 0, "", ModShift)},
		{"enter", "\r", full(KeyEnter, 0, 0, "", 0)},
		{"shift+up", "\x1b[1;2A", full(KeyUp, 0, 0, "", ModShift)},
		{"keypad 1, application mode", "\x1bOq", full(KeyKP1, 0, 0, "1", 0)},
		{"keypad enter, application mode", "\x1bOM", full(KeyKPEnter, 0, 0, "", 0)},
		{"menu", "\x1b[29~", full(KeyMenu, 0, 0, "", 0)},
	} {
		if got, _ := parsedBy(&inputReader{report: KeyReportFull}, c.in); !slices.Equal(got, []Event{c.want}) {
			t.Errorf("%s: %q reads as %+v, want %+v", c.name, c.in, got, c.want)
		}
	}
	if got, _ := parsed("\x1bOq\x1bOM\x1bOX"); !slices.Equal(got, []Event{key('1'), {Type: EventKey, Key: KeyEnter}, key('=')}) {
		t.Errorf("the keypad in application mode at presses: %+v", got)
	}
}

// Space is text: every source reads it as its rune, and no key or key name
// stands for it, so a text field and a binding check the same event
func TestSpaceIsText(t *testing.T) {
	if got, _ := parsed(" x"); !slices.Equal(got, []Event{key(' '), key('x')}) {
		t.Errorf("typed: got %+v", got)
	}
	if k, ok := KeyByName("space"); ok {
		t.Errorf("a key named space: %v", k)
	}
}

// No input stops the reader: a reply of any length, Alt with Backspace or a
// character past ASCII, a malformed mouse report, or ESC [ before a byte no
// sequence holds (typed Alt+[) leave the keys after them read. An unknown or
// over-long sequence is dropped up to its final byte, by ECMA-48.
func TestNoInputStopsTheReader(t *testing.T) {
	altBracket := Event{Type: EventKey, Key: KeyRune, Rune: '[', Modifiers: ModAlt}
	enter := Event{Type: EventKey, Key: KeyEnter}
	for _, c := range []struct {
		name   string
		chunks []string
		want   []Event
	}{
		{"long reply", []string{"\x1b[?65;1;9;15;18;21;22cx"}, []Event{key('x')}},
		{"split reply", []string{"\x1b[?65;1;9;", "15;18;21;22", "cx"}, []Event{key('x')}},
		{"longest reply", []string{"\x1b[" + strings.Repeat("1", csiMaxLen-3) + "zx"}, []Event{key('x')}},
		{"over-long reply", []string{"\x1b[" + strings.Repeat("1", csiMaxLen) + ";2", "3zx"}, []Event{key('x')}},
		{"over-long cut", []string{"\x1b[" + strings.Repeat("1", csiMaxLen) + "\rx"}, []Event{enter, key('x')}},
		{"unknown final", []string{"\x1b[2^x"}, []Event{key('x')}},
		{"alt+backspace", []string{"\x1b\x7fx"}, []Event{{Type: EventKey, Key: KeyBackspace, Modifiers: ModAlt}, key('x')}},
		{"alt+ö", []string{"\x1b\xc3", "\xb6x"}, []Event{{Type: EventKey, Key: KeyRune, Rune: 'ö', Modifiers: ModAlt}, key('x')}},
		{"stray byte", []string{"\x1b\x80x"}, []Event{{Type: EventKey, Key: KeyEscape}, key('x')}},
		{"alt+[ enter", []string{"\x1b[\rx"}, []Event{altBracket, enter, key('x')}},
		{"alt+[ 1 é", []string{"\x1b[1éx"}, []Event{altBracket, key('1'), key('é'), key('x')}},
		{"esc alt+[ enter", []string{"\x1b\x1b[\rx"}, []Event{{Type: EventKey, Key: KeyEscape, Modifiers: ModAlt}, key('['), enter, key('x')}},
		{"bad mouse", []string{"\x1b[<0;1;1;1Mx"}, []Event{key('x')}},
		{"mouse", []string{"\x1b[<0;5;3M\x1b[<0;5;3m"}, []Event{
			{Type: EventMouse, MouseX: 4, MouseY: 2, MouseBtn: MouseBtnLeft, MouseAction: MouseActionPress},
			{Type: EventMouse, MouseX: 4, MouseY: 2, MouseBtn: MouseBtnLeft, MouseAction: MouseActionRelease}}},
	} {
		if got, held := parsed(c.chunks...); !slices.Equal(got, c.want) || held != 0 {
			t.Errorf("%s: got %+v holding %d, want %+v", c.name, got, held, c.want)
		}
	}
}

// A mouse report names its button in each bank: the main three, the wheel's four
// directions, and back and forward among buttons 8 to 11, whose others, which no
// application could tell apart from the main three before, are dropped
func TestMouseReportsNameTheirButtons(t *testing.T) {
	at := func(btn MouseButton, action MouseAction, mods Modifier) Event {
		return Event{Type: EventMouse, MouseX: 4, MouseY: 2, MouseBtn: btn, MouseAction: action, Modifiers: mods}
	}
	for _, c := range []struct {
		report string
		want   []Event
	}{
		{"\x1b[<20;5;3M", []Event{at(MouseBtnLeft, MouseActionPress, ModShift|ModCtrl)}},
		{"\x1b[<34;5;3M", []Event{at(MouseBtnRight, MouseActionDrag, 0)}},
		{"\x1b[<35;5;3M", []Event{at(MouseBtnNone, MouseActionMove, 0)}},
		{"\x1b[<64;5;3M", []Event{at(MouseBtnWheelUp, MouseActionPress, 0)}},
		{"\x1b[<65;5;3M", []Event{at(MouseBtnWheelDown, MouseActionPress, 0)}},
		{"\x1b[<66;5;3M", []Event{at(MouseBtnWheelLeft, MouseActionPress, 0)}},
		{"\x1b[<75;5;3M", []Event{at(MouseBtnWheelRight, MouseActionPress, ModAlt)}},
		{"\x1b[<128;5;3M\x1b[<128;5;3m", []Event{at(MouseBtnBack, MouseActionPress, 0), at(MouseBtnBack, MouseActionRelease, 0)}},
		{"\x1b[<129;5;3M", []Event{at(MouseBtnForward, MouseActionPress, 0)}},
		{"\x1b[<130;5;3Mx", []Event{key('x')}},
		{"\x1b[<192;5;3Mx", []Event{key('x')}},
	} {
		if got, _ := parsed(c.report); !slices.Equal(got, c.want) {
			t.Errorf("%q: got %+v, want %+v", c.report, got, c.want)
		}
	}
}

// Whatever bytes arrive, however reads split them, the reader sends the same
// events, holds back no more than ESC and the longest sequence, and holds
// nothing once four DEL, which end any sequence or character, and a paste
// end follow; so too while the REP probe's answers are still to come, and
// with keys in full
func FuzzInputNeverStalls(f *testing.F) {
	for _, s := range []string{"\x1b[?65;1;9;15;18;21;22cx", "\x1b\x7fx", "\x1b\xc3\xb6", "\x1b[\rx", "\x1b[<0;1;1;1Mx", "\x1b\x1b[A", "a\x1b[200~\x1b[A\x1b[201~b",
		"\x1b[1;3R\x1b[?62c\x1b[1;3R"} {
		f.Add(s, uint(len(s)/2))
	}
	f.Fuzz(func(t *testing.T, in string, cut uint) {
		cut %= uint(len(in)) + 1
		for _, reader := range []func() *inputReader{func() *inputReader { return &inputReader{} },
			func() *inputReader { return probing(new(int)) }, func() *inputReader { return &inputReader{report: KeyReportFull} }} {
			whole, held := parsedBy(reader(), in)
			if split, _ := parsedBy(reader(), in[:cut], in[cut:]); !slices.Equal(whole, split) {
				t.Fatalf("%q: whole %+v, split at %d %+v", in, whole, cut, split)
			}
			if held > csiMaxLen+1 {
				t.Fatalf("%q: holds %d bytes", in, held)
			}
			if _, held := parsedBy(reader(), in, "\x7f\x7f\x7f\x7f\x1b[201~"); held != 0 {
				t.Fatalf("%q: stalled holding %d bytes", in, held)
			}
		}
	})
}

// BenchmarkParseInput reads what a terminal sends: typed text, a bracketed
// paste, the pointer's reports as it moves, and the key protocol's presses and
// releases of typed text, those keys in full too; each event is taken off the
// queue as a program would
func BenchmarkParseInput(b *testing.B) {
	var mouse, proto strings.Builder
	for i := range 200 {
		fmt.Fprintf(&mouse, "\x1b[<35;%d;%dM", 1+i%120, 1+i/12)
	}
	for _, c := range "the quick brown fox jumps over the lazy dog" {
		fmt.Fprintf(&proto, "\x1b[%d;1;%du\x1b[%d;1:3u", c, c, c)
	}
	for _, c := range []struct {
		name, in string
		setup    func(r *inputReader)
	}{
		{"typed", strings.Repeat("The quick brown fox jumps over the lazy dog, à l'été: 5 €\x7f\r", 16), nil},
		{"paste", "\x1b[200~" + strings.Repeat("for i := range n { sum += i }\n", 128) + "\x1b[201~",
			func(r *inputReader) { r.pasteMode.Store(true) }},
		{"mouse", mouse.String(), nil},
		{"protocol", proto.String(),
			func(r *inputReader) { r.decoding, r.source, r.report = true, KeySourceProtocol, KeyReportReleases }},
		{"typed-full", strings.Repeat("The quick brown fox jumps over the lazy dog, à l'été: 5 €\x7f\r", 16),
			func(r *inputReader) { r.report = KeyReportFull }},
		{"protocol-full", proto.String(), func(r *inputReader) {
			r.decoding, r.source, r.report = true, KeySourceProtocol, KeyReportReleases|KeyReportFull
		}},
	} {
		b.Run(c.name, func(b *testing.B) {
			r := &inputReader{eventCh: make(chan Event, len(c.in))}
			if c.setup != nil {
				c.setup(r)
			}
			in := []byte(c.in)
			b.SetBytes(int64(len(in)))
			b.ReportAllocs()
			for b.Loop() {
				r.parseInput(in)
				for len(r.eventCh) > 0 {
					<-r.eventCh
				}
			}
		})
	}
}

// The REP probe's cursor report is read as such only until the DA1 reply after
// it, or its time: no key, and REP where it puts the cursor at column 3. Before
// the probe and after, CSI 1;3R is Alt+F3, as a terminal sends that key.
func TestTheProbesReportIsReadInItsExchangeAlone(t *testing.T) {
	altF3 := Event{Type: EventKey, Key: KeyF3, Modifiers: ModAlt}
	var reps int
	if got, _ := parsedBy(probing(&reps), "\x1b[1;2R\x1b[1;3R\x1b[?62;22c\x1b[1;3R"); !slices.Equal(got, []Event{altF3}) || reps != 1 {
		t.Errorf("in the exchange and after it: %+v and %d repeats; want Alt+F3 after its DA1 reply, and 1", got, reps)
	}
	late := probing(&reps)
	late.repBy = time.Now().Add(-time.Second)
	if got, _ := parsedBy(late, "\x1b[1;3R"); !slices.Equal(got, []Event{altF3}) || reps != 1 {
		t.Errorf("past its time: %+v and %d repeats; want Alt+F3, and none more", got, reps)
	}
	if got, _ := parsed("\x1b[1;3R"); !slices.Equal(got, []Event{altF3}) {
		t.Errorf("with no probe: %+v, want Alt+F3", got)
	}
}

// answeringBackend is a terminal that answers what is asked of it, in order: a
// cursor report at column 3 where it repeated the rune before it and at 2 where
// it did not, as it does of the runes up to repeats, DA1's reply, and a status report
type answeringBackend struct {
	fakeBackend
	repeats rune
}

func (a *answeringBackend) keySources() KeySource { return KeySourceProtocol }

func (a *answeringBackend) Write(p []byte) error {
	a.fakeBackend.Write(p)
	report := "\x1b[1;2R"
	a.mu.Lock()
	for i := range p {
		if r, _ := utf8.DecodeLastRune(p[:i]); r <= a.repeats && bytes.HasPrefix(p[i:], []byte("\x1b[1b")) {
			report = "\x1b[1;3R"
		}
		for _, qa := range [...][2]string{{"\x1b[6n", report}, {"\x1b[c", "\x1b[?62;22c"}, {"\x1b[5n", "\x1b[0n"}} {
			if bytes.HasPrefix(p[i:], []byte(qa[0])) {
				a.chunks = append(a.chunks, qa[1])
			}
		}
	}
	a.mu.Unlock()
	a.Wake()
	return nil
}

// A terminal whose answer to the REP probe puts the cursor at column 3 repeats:
// a run of like cells goes to it as CSI n b, and cell by cell to one that repeats
// ASCII alone, as tmux before 3.5, or nothing. The probe goes on the alternate
// screen, ahead of the clear that wipes it, and its answers reach the program as
// no event.
func TestTheProbeFindsATerminalThatRepeats(t *testing.T) {
	for repeats, want := range map[rune]string{unicode.MaxRune: "─\x1b[19b", unicode.MaxASCII: strings.Repeat("─", 20), 0: strings.Repeat("─", 20)} {
		a := &answeringBackend{repeats: repeats}
		a.cols = 20
		term := newTerm(a, ColorModeTrueColor)
		if err := term.Init(); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the answers", func() bool { term.mu.Lock(); defer term.mu.Unlock(); return term.pace.state == paceOn })
		init := a.written()
		if probe := strings.Index(init, string(csiRepProbe)); probe < strings.Index(init, string(csiAltScreenEnter)) || probe > strings.Index(init, "\x1b[2J") {
			t.Errorf("repeats to %U: the probe is not between the alternate screen and the clear in %q", repeats, init)
		}
		term.Flush(slices.Repeat([]Cell{{Rune: '─'}}, 20), 20, 1)
		waitFor(t, "the frame", func() bool { return strings.Contains(a.written()[len(init):], "─") })
		if got := a.written()[len(init):]; !strings.Contains(got, want) {
			t.Errorf("repeats to %U: drew %q, want %q in it", repeats, got, want)
		}
		select {
		case ev := <-term.input.events():
			t.Errorf("repeats to %U: an answer reached the program as %+v", repeats, ev)
		case <-time.After(20 * time.Millisecond):
		}
		term.Fini()
	}
}

// input is what a reader is given, in chunks, and the events it must send
type input struct {
	off         bool
	idle, pause time.Duration
	chunks      []string
	want        []Event
}

func expectEvents(t *testing.T, cases map[string]input) {
	t.Helper()
	for name, c := range cases {
		pasteIdle = cmp.Or(c.idle, time.Second)
		r := newInputReader(&fakeBackend{chunks: c.chunks, pause: c.pause})
		r.pasteMode.Store(!c.off)
		r.start()
		for _, w := range c.want {
			select {
			case ev := <-r.events():
				if ev != w {
					t.Errorf("%s: got %+v, want %+v", name, ev, w)
				}
			case <-time.After(2 * time.Second):
				t.Errorf("%s: no event, want %+v", name, w)
			}
		}
		r.stop()
	}
}

// Paste mode set on the terminal is what its reader parses by
func TestPasteModeReachesTheReader(t *testing.T) {
	f := &fakeBackend{}
	term := newTerm(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	term.SetPasteMode(true)
	f.mu.Lock()
	f.chunks = append(f.chunks, "\x1b[200~x\x1b[201~")
	f.mu.Unlock()
	got := make(chan Event, 1)
	go func() { got <- term.PollEvent() }()
	select {
	case ev := <-got:
		if ev.Type != EventPaste || ev.Text != "x" {
			t.Fatalf("%+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
	}
}

// The terminal's own bidi reordering is off while the session runs, paste
// mode ends with it, and Init clears to the terminal's own background rather
// than painting it black
func TestSessionLeavesTheTerminalAsItFoundIt(t *testing.T) {
	f := &fakeBackend{}
	term := newTerm(f, ColorModeTrueColor)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	if err := term.SetPasteMode(true); err != nil {
		t.Fatal(err)
	}
	term.Fini()
	got := f.written()
	if !strings.Contains(got, "\x1b[0m\x1b[49m\x1b[2J") || !strings.Contains(got, "\x1b[?2004h") ||
		!strings.Contains(got[strings.Index(got, "\x1b[?2004h"):], "\x1b[?2004l") {
		t.Fatalf("%q", got)
	}
	if i := strings.Index(got, "\x1b[8l"); i < 0 || !strings.Contains(got[i:], "\x1b[8h") {
		t.Fatalf("bidi reordering not off for the session: %q", got)
	}
}

// A mouse mode change resets the modes dropped, sets those added and sets the
// highest kept again, last, when another was dropped or added under it; SGR is on
// while any mode is. A terminal then reports by the highest mode asked for whether it
// keeps one (xterm, kitty), lets a set clear the others (alacritty) or keeps each
// (VTE, WezTerm, Windows Terminal).
func TestMouseModeChangesKeepReporting(t *testing.T) {
	c, d, m := MouseModeClick, MouseModeDrag, MouseModeMotion
	for _, tc := range []struct {
		from, to MouseMode
		want     string // +n sets mode n, -n resets it
	}{
		{0, 0, ""}, {0, c, "+1006 +1000"}, {0, d, "+1006 +1002"}, {0, c | d, "+1006 +1000 +1002"},
		{0, m, "+1006 +1003"}, {0, c | m, "+1006 +1000 +1003"}, {0, d | m, "+1006 +1002 +1003"}, {0, c | d | m, "+1006 +1000 +1002 +1003"},
		{c, 0, "-1000 -1006"}, {c, c, ""}, {c, d, "-1000 +1002"}, {c, c | d, "+1002"},
		{c, m, "-1000 +1003"}, {c, c | m, "+1003"}, {c, d | m, "-1000 +1002 +1003"}, {c, c | d | m, "+1002 +1003"},
		{d, 0, "-1002 -1006"}, {d, c, "-1002 +1000"}, {d, d, ""}, {d, c | d, "+1000 +1002"},
		{d, m, "-1002 +1003"}, {d, c | m, "-1002 +1000 +1003"}, {d, d | m, "+1003"}, {d, c | d | m, "+1000 +1003"},
		{c | d, 0, "-1002 -1000 -1006"}, {c | d, c, "-1002 +1000"}, {c | d, d, "-1000 +1002"}, {c | d, c | d, ""},
		{c | d, m, "-1002 -1000 +1003"}, {c | d, c | m, "-1002 +1003"}, {c | d, d | m, "-1000 +1003"}, {c | d, c | d | m, "+1003"},
		{m, 0, "-1003 -1006"}, {m, c, "-1003 +1000"}, {m, d, "-1003 +1002"}, {m, c | d, "-1003 +1000 +1002"},
		{m, m, ""}, {m, c | m, "+1000 +1003"}, {m, d | m, "+1002 +1003"}, {m, c | d | m, "+1000 +1002 +1003"},
		{c | m, 0, "-1003 -1000 -1006"}, {c | m, c, "-1003 +1000"}, {c | m, d, "-1003 -1000 +1002"}, {c | m, c | d, "-1003 +1002"},
		{c | m, m, "-1000 +1003"}, {c | m, c | m, ""}, {c | m, d | m, "-1000 +1002 +1003"}, {c | m, c | d | m, "+1002 +1003"},
		{d | m, 0, "-1003 -1002 -1006"}, {d | m, c, "-1003 -1002 +1000"}, {d | m, d, "-1003 +1002"}, {d | m, c | d, "-1003 +1000 +1002"},
		{d | m, m, "-1002 +1003"}, {d | m, c | m, "-1002 +1000 +1003"}, {d | m, d | m, ""}, {d | m, c | d | m, "+1000 +1003"},
		{c | d | m, 0, "-1003 -1002 -1000 -1006"}, {c | d | m, c, "-1003 -1002 +1000"}, {c | d | m, d, "-1003 -1000 +1002"}, {c | d | m, c | d, "-1003 +1002"},
		{c | d | m, m, "-1002 -1000 +1003"}, {c | d | m, c | m, "-1002 +1003"}, {c | d | m, d | m, "-1000 +1003"}, {c | d | m, c | d | m, ""},
	} {
		term := newTerm(&fakeBackend{}, ColorMode256)
		term.initialized = true // no writer runs, so what is sent stays queued
		term.SetMouseMode(tc.from)
		before := string(term.queued)
		term.queued = nil
		term.SetMouseMode(tc.to)
		got := string(term.queued)

		var want strings.Builder
		for _, f := range strings.Fields(tc.want) {
			want.WriteString("\x1b[?" + f[1:] + map[byte]string{'+': "h", '-': "l"}[f[0]])
		}
		if got != want.String() {
			t.Errorf("%03b to %03b: %q, want %q", tc.from, tc.to, got, want.String())
		}
		one, alacritty, each, sgr := reportedMouseMode(before + got)
		if top := highestMouseMode(tc.to); one != top || alacritty != top || each != top || sgr != (tc.to != 0) {
			t.Errorf("%03b to %03b reports by %03b, %03b, %03b, SGR %t; want %03b", tc.from, tc.to, one, alacritty, each, sgr, top)
		}
	}
}

// reportedMouseMode replays mode sets and resets as each kind of terminal
// keeps them and returns the mode each then reports by: xterm and
// kitty keep the last mode set, which a reset of any turns off; alacritty's set
// clears the others and its reset only its own; VTE, WezTerm and Windows
// Terminal keep each, reporting by the highest
func reportedMouseMode(out string) (one, alacritty, each MouseMode, sgr bool) {
	modes := map[string]MouseMode{"1000": MouseModeClick, "1002": MouseModeDrag, "1003": MouseModeMotion}
	for _, s := range strings.Split(out, "\x1b[?")[1:] {
		code, set := s[:len(s)-1], strings.HasSuffix(s, "h")
		switch m := modes[code]; {
		case code == "1006":
			sgr = set
		case set:
			one, alacritty, each = m, m, each|m
		default:
			one, alacritty, each = 0, alacritty&^m, each&^m
		}
	}
	return one, alacritty, highestMouseMode(each), sgr
}

func highestMouseMode(m MouseMode) MouseMode {
	for m&(m-1) != 0 {
		m &= m - 1
	}
	return m
}

// A terminal that stops reading holds the write in flight, not whoever draws:
// Flush returns while it is out, Blocked says how long it has waited, the newest
// frame held meanwhile is the one drawn once the terminal reads again, and a
// control sequence asked for after a held frame reaches the terminal after it
func TestAStoppedTerminalHoldsNoCaller(t *testing.T) {
	f := &fakeBackend{gate: make(chan struct{})}
	term := newTerm(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first write to go out", func() bool { return term.Blocked() > 0 })

	frame := func(r rune) []Cell { return []Cell{{Rune: r}} }
	returned := make(chan struct{})
	go func() {
		term.Flush(frame('a'), 1, 1)
		term.Flush(frame('b'), 1, 1)
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("Flush waited on a terminal that stopped reading")
	}
	time.Sleep(10 * time.Millisecond)
	if b := term.Blocked(); b < 10*time.Millisecond {
		t.Fatalf("blocked %v while the write is held", b)
	}
	term.SetCursorVisible(true)

	close(f.gate)
	waitFor(t, "output to drain", func() bool { return term.Blocked() == 0 && strings.Contains(f.written(), "\x1b[?25h") })
	got := f.written()
	if strings.Contains(got, "a") || !strings.Contains(got, "b") {
		t.Fatalf("drew %q; want the newest held frame only", got)
	}
	if strings.Index(got, "b") > strings.Index(got, "\x1b[?25h") {
		t.Fatalf("the cursor was shown before the frame held ahead of it: %q", got)
	}
	term.Fini()
}

// A cursor move while a frame is held leaves the frame held, for a newer one to
// replace, and whichever is drawn ends at it: a program that places a shown cursor
// after each frame queues no frame, and the terminal takes the newest with the
// cursor where the last move put it
func TestAMoveWhileAFrameIsHeldQueuesNoFrame(t *testing.T) {
	f := &fakeBackend{gate: make(chan struct{}), cols: 3, rows: 2}
	term := newTerm(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	waitFor(t, "the first write to go out", func() bool { return term.Blocked() > 0 })
	term.SetCursorVisible(true)
	for i, r := range []rune("αβγ") {
		term.Flush(slices.Repeat([]Cell{{Rune: r}}, 6), 3, 2)
		term.MoveCursor(i, 1)
	}
	term.mu.Lock()
	queued := string(term.queued)
	term.mu.Unlock()
	if strings.ContainsAny(queued, "αβγ") {
		t.Fatalf("a move queued a held frame: %q", queued)
	}
	close(f.gate)
	waitFor(t, "the newest frame", func() bool { return strings.Contains(f.written(), "γ") })
	_, got, _ := strings.Cut(f.written(), string(csiSyncBegin))
	v := newVT(3, 2)
	if v.play(t, string(csiSyncBegin)+got); strings.ContainsAny(got, "αβ") || !v.shown || v.x != 2 || v.y != 1 {
		t.Fatalf("drew %q, the cursor at %d,%d; want the newest frame alone, ending at 2,1", got, v.x, v.y)
	}
	if s := term.Stats(); s.Drawn != 1 || s.Replaced != 2 {
		t.Fatalf("%+v; want 1 frame drawn, 2 replaced", s)
	}
}

// A frame of a size the terminal no longer has is dropped and posts the
// terminal's size as one resize, however many such frames follow, and none where
// a resize posted that size already
func TestAStaleSizedFrameYieldsOneResize(t *testing.T) {
	f := &fakeBackend{}
	term := newTerm(f, ColorModeTrueColor)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	f.mu.Lock()
	f.cols, f.rows = 3, 2
	f.mu.Unlock()
	for n := range uint64(3) {
		term.Flush([]Cell{{Rune: 'x'}}, 1, 1)
		waitFor(t, "the frame to be dropped", func() bool { return term.Stats().Stale == n+1 })
		select {
		case re := <-term.ResizeChan():
			if n > 0 || re != (ResizeEvent{Width: 3, Height: 2}) {
				t.Fatalf("stale frame %d posted %+v; want one resize to 3x2, for the first", n+1, re)
			}
		default:
			if n == 0 {
				t.Fatal("a stale frame posted no resize")
			}
		}
	}
	if strings.Contains(f.written(), "x") {
		t.Fatalf("a stale frame was drawn: %q", f.written())
	}
	f.mu.Lock()
	f.cols = 4
	f.mu.Unlock()
	term.postSize(4, 2) // as the backend's resize handler does
	<-term.ResizeChan()
	term.Flush([]Cell{{Rune: 'x'}}, 3, 2)
	waitFor(t, "the frame to be dropped", func() bool { return term.Stats().Stale == 4 })
	select {
	case re := <-term.ResizeChan():
		t.Fatalf("a stale frame posted %+v again", re)
	default:
	}
}

// A frame flushed before the writer took the output ahead of it is held, not
// queued behind it: a program drawing faster than the writer runs sends only the
// newest. One P and no yield between the flushes keep the writer from running.
func TestAFrameTheWriterHasNotTakenIsReplaced(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	f := &fakeBackend{}
	term := newTerm(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	for _, r := range "αβγ" {
		term.Flush([]Cell{{Rune: r}}, 1, 1)
	}
	waitFor(t, "the newest frame to go out", func() bool { return strings.Contains(f.written(), "γ") })
	if got := f.written(); strings.Contains(got, "β") {
		t.Fatalf("drew %q; want no frame the newest replaced", got)
	}
}

// suspendBackend is a fake terminal that takes what was written by the time the
// process stops
type suspendBackend struct {
	fakeBackend
	before string
	during func() // when set, runs while the process would be stopped
}

func (s *suspendBackend) suspend() error {
	if s.during != nil {
		s.during()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.before = s.out.String()
	s.out.Reset()
	return nil
}

// Suspend leaves the screen as Fini does, its mouse and paste reports off, and
// takes it back with them on, drawing the next frame whole
func TestSuspendHandsTheScreenBackAndTakesItAgain(t *testing.T) {
	b := &suspendBackend{}
	term := NewWithBackend(b, ColorModeTrueColor)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	_ = term.SetMouseMode(MouseModeClick | MouseModeDrag)
	_ = term.SetPasteMode(true)
	frame := []Cell{{Rune: 'x'}}
	term.Flush(frame, 1, 1)
	if err := term.Suspend(); err != nil {
		t.Fatal(err)
	}
	for _, seq := range [][]byte{csiMouseDragOff, csiMouseSGROff, csiPasteOff, csiCursorShow, csiAltScreenExit} {
		if !strings.Contains(b.before, string(seq)) {
			t.Errorf("stopped without %q: %q", seq, b.before)
		}
	}
	term.Flush(frame, 1, 1)
	var after string
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		b.mu.Lock()
		after = b.out.String()
		b.mu.Unlock()
		if strings.Contains(after, "x") {
			break
		}
	}
	for _, seq := range [][]byte{csiAltScreenEnter, csiMouseSGROn, csiMouseDragOn, csiPasteOn, []byte("x")} {
		if !strings.Contains(after, string(seq)) {
			t.Errorf("continued without %q: %q", seq, after)
		}
	}
}

// Fini restores the termios even when the terminal never reads its last
// sequences: it stops waiting after finiDrainTimeout
func TestFiniLeavesAStoppedTerminal(t *testing.T) {
	f := &fakeBackend{gate: make(chan struct{})}
	defer close(f.gate)
	term := newTerm(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { term.Fini(); close(done) }()
	select {
	case <-done:
	case <-time.After(finiDrainTimeout + 2*time.Second):
		t.Fatal("Fini waited on a terminal that stopped reading")
	}
}

// failingBackend is a terminal whose writes fail once it is gone
type failingBackend struct {
	fakeBackend
	gone   atomic.Bool
	writes atomic.Int32 // since
}

func (b *failingBackend) Write(p []byte) error {
	if b.gone.Load() {
		b.writes.Add(1)
		return errors.New("gone")
	}
	return b.fakeBackend.Write(p)
}

// The first write to fail is one EventError and the last: no frame is written after it,
// and every poll behind what was queued is EventClosed, a full queue losing neither
func TestAFailedWriteIsTheLast(t *testing.T) {
	b := &failingBackend{}
	term := newTerm(b, ColorModeTrueColor)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Init's output", func() bool { return b.written() != "" && !term.Waits() })
	for range cap(term.input.eventCh) + 1 {
		term.input.sendEvent(Event{Type: EventKey, Key: KeyRune, Rune: 'k'})
	}
	b.gone.Store(true)
	for i, r := range "αβγ" {
		term.Flush([]Cell{{Rune: r}}, 1, 1)
		waitFor(t, "the failure", func() bool { return b.writes.Load() > 0 && !term.Waits() })
		if i == 0 {
			term.SetMouseMode(MouseModeClick)
		}
	}
	var got []EventType
	for range cap(term.input.eventCh) + 4 {
		got = append(got, term.PollEvent().Type)
	}
	end := []EventType{EventKey, EventError, EventClosed, EventClosed, EventClosed}
	if tail := got[len(got)-len(end):]; !slices.Equal(tail, end) || b.writes.Load() != 1 {
		t.Fatalf("%d writes on a gone terminal, polled %v last; want 1 and %v", b.writes.Load(), tail, end)
	}
	start := time.Now()
	if term.Fini(); time.Since(start) > time.Second || b.writes.Load() != 1 {
		t.Fatalf("Fini took %v and wrote %d times", time.Since(start), b.writes.Load()-1)
	}
}

// Every poll of a finished terminal is EventClosed, one that waited as it was finished
// first
func TestEveryPollOfAFinishedTerminalIsClosed(t *testing.T) {
	term := newTerm(&fakeBackend{}, ColorModeTrueColor)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan Event)
	go func() { waited <- term.PollEvent() }()
	time.Sleep(10 * time.Millisecond)
	term.Fini()
	polls := []Event{<-waited}
	for range 3 {
		polls = append(polls, term.PollEvent())
	}
	for i, ev := range polls {
		if ev.Type != EventClosed {
			t.Errorf("poll %d is %+v", i, ev)
		}
	}
	term.PostEvent(Event{Type: EventKey, Key: KeyEnter})
	if ev := term.PollEvent(); ev.Key != KeyEnter {
		t.Errorf("an event posted after Fini came as %+v", ev)
	}
}

// stopBackend is a console whose process stops for a millisecond at each
// suspend; it notes a write while stopped and a keyboard raw at either end of
// a stop, and its Fini, which takes a while, says when it starts and ends
type stopBackend struct {
	*fakeConsole
	stops                             atomic.Int32
	stopped, wrote, rawStop, finished atomic.Bool
	finishing                         chan struct{}
}

func (s *stopBackend) suspend() error {
	s.stops.Add(1)
	s.stopped.Store(true)
	for i := range 2 {
		time.Sleep(time.Duration(i) * time.Millisecond)
		if isRaw, _, _, _, _, _ := s.state(); isRaw {
			s.rawStop.Store(true)
		}
	}
	s.stopped.Store(false)
	return nil
}

func (s *stopBackend) Write(p []byte) error {
	if s.stopped.Load() {
		s.wrote.Store(true)
	}
	return s.fakeConsole.Write(p)
}

func (s *stopBackend) Fini() {
	s.fakeConsole.Fini()
	close(s.finishing)
	time.Sleep(50 * time.Millisecond)
	s.finished.Store(true)
}

// Calls from other goroutines racing a suspend or a Fini wait for it: no frame,
// clear, move or mode reaches the screen given back, the console's keyboard is
// cooked while the process stops, and a second Fini returns once the first
// has restored the terminal
func TestASuspendOrAFiniHoldsTheCallsThatRaceIt(t *testing.T) {
	b := &stopBackend{fakeConsole: newFakeConsole(t), finishing: make(chan struct{})}
	term := newTerm(b, ColorModeTrueColor)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	loop := func(call func(i int)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				call(i)
			}
		}()
	}
	loop(func(i int) {
		term.Flush([]Cell{{Rune: 'α'}}, 1, 1)
		term.MoveCursor(0, 0)
		term.SetCursorVisible(i%2 == 0)
		term.SetMouseMode(MouseMode(i%2) * MouseModeClick)
		term.SetPasteMode(i%2 == 0)
		term.SetFocusMode(i%2 == 0)
		term.Clear(color.RGB{})
	})
	loop(func(int) { term.Suspend() })
	ended := make(chan struct{})
	go func() {
		for i := range 40 {
			term.SetKeyReport(KeyReport(i%2), KeySourceConsole)
			time.Sleep(time.Millisecond)
		}
		term.Fini()
		close(ended)
	}()
	<-b.finishing
	term.Fini()
	if !b.finished.Load() {
		t.Error("a second Fini returned while the first was restoring the terminal")
	}
	<-ended
	close(stop)
	wg.Wait()

	if b.stops.Load() == 0 {
		t.Fatal("no suspend stopped the process")
	}
	if b.wrote.Load() {
		t.Error("wrote to the terminal while the process was stopped")
	}
	if b.rawStop.Load() {
		t.Error("the console's keyboard was raw while the process was stopped")
	}
	for _, after := range strings.Split(b.written(), string(csiAltScreenExit))[1:] {
		if given, _, _ := strings.Cut(after, string(csiAltScreenEnter)); given != string(csiAutoWrapOn)+string(csiSGR0) {
			t.Fatalf("wrote %.80q between the alternate screen left and entered", given)
		}
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// slowBackend takes a time over each write
type slowBackend struct {
	*fakeBackend
	takes time.Duration
}

func (b slowBackend) Write(p []byte) error {
	time.Sleep(b.takes)
	return b.fakeBackend.Write(p)
}

// cursorBubble runs do in a synctest bubble, on a Terminal of 4 by 2 cells whose
// writes take a time: frame flushes one rune in every cell, and sent is what was
// written since it was last asked, once wait has passed
func cursorBubble(t *testing.T, takes time.Duration, do func(t *testing.T, term *termImpl, frame func(r rune), sent func(wait time.Duration) string)) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeBackend{cols: 4, rows: 2}
		term := newTerm(slowBackend{f, takes}, ColorModeTrueColor)
		if err := term.Init(); err != nil {
			t.Fatal(err)
		}
		defer term.Fini()
		read := 0
		sent := func(wait time.Duration) string {
			time.Sleep(wait)
			synctest.Wait()
			all := f.written()
			defer func() { read = len(all) }()
			return all[read:]
		}
		sent(time.Second)
		do(t, term, func(r rune) { term.Flush(slices.Repeat([]Cell{{Rune: r}}, 8), 4, 2) }, sent)
	})
}

// The cursor calls made ahead of a frame go in its update, which ends at the
// cursor, however soon after the last frame it comes, within cursorWait of them, and
// however long the terminal takes one: none is ever sent outside an update
func TestACursorCallGoesWithItsFrame(t *testing.T) {
	for _, takes := range []time.Duration{0, cursorWait / 3, 3 * cursorWait} {
		cursorBubble(t, takes, func(t *testing.T, term *termImpl, frame func(rune), sent func(time.Duration) string) {
			v, rng := newVT(4, 2), rand.New(rand.NewPCG(1, 2))
			term.SetCursorShape(CursorBar)
			term.SetCursorVisible(true)
			for i := range 400 {
				term.MoveCursor(i%4, i%2)
				time.Sleep(rng.N(cursorWait))
				frame('a' + rune(i%26))
				got := sent(time.Duration(rng.IntN(3)) * rng.N(3*cursorWait))
				for update := range strings.SplitAfterSeq(got, string(csiSyncEnd)) {
					if v.play(t, update); update != "" && (!strings.HasPrefix(update, string(csiSyncBegin)) || !strings.HasSuffix(update, string(csiSyncEnd))) {
						t.Fatalf("a write taking %v, frame %d: %q was sent outside an update", takes, i, update)
					}
				}
				if takes == 0 && (got == "" || v.x != i%4 || v.y != i%2 || v.shape != CursorBar || !v.shown) {
					t.Fatalf("frame %d sent %q, which leaves the cursor at %d,%d; want a bar at %d,%d", i, got, v.x, v.y, i%4, i%2)
				}
			}
		})
	}
}

// A cursor call with no frame to come goes on its own once it has waited for one,
// a frame of a size the terminal has not being none; one that changes nothing sends
// nothing
func TestACursorCallWithNoFrameGoesAlone(t *testing.T) {
	cursorBubble(t, 0, func(t *testing.T, term *termImpl, frame func(rune), sent func(time.Duration) string) {
		term.SetCursorVisible(true)
		frame('x')
		sent(time.Second)
		term.MoveCursor(3, 0)
		term.cursorAlone() // the timer of calls a frame took, late
		if sent(0) != "" || sent(cursorWait) != "\x1b[3C" {
			t.Error("a move with no frame to come did not go on its own once it had waited for one")
		}
		if term.MoveCursor(3, 0); sent(time.Second) != "" {
			t.Error("a move to where the cursor is was sent")
		}
		for i := range 8 { // faster than one waits
			time.Sleep(cursorWait * 3 / 4)
			term.MoveCursor(i%4, 1)
		}
		if got := sent(0); strings.Count(got, "\x1b[") < 3 {
			t.Errorf("moves coming faster than one waits sent %q, want each wait's last", got)
		}
		sent(time.Second)
		term.MoveCursor(0, 1)
		if term.Flush(make([]Cell, 3), 3, 1); sent(cursorWait) != "\r" {
			t.Error("a move ahead of a frame dropped for its size was not sent")
		}
	})
}

// Whatever the order of a program's calls and however long the terminal takes a write, the
// cursor's color is asked for as it changes and no more, the last one set is there once both
// rest, and Fini takes it back. A terminal of 16 colors, or shown none, is asked for none.
func TestACursorsColorIsAskedOnceAChangeAndTakenBack(t *testing.T) {
	for seed := range uint64(150) {
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 7))
			f := &fakeBackend{cols: 4, rows: 2}
			mode := []ColorMode{ColorModeTrueColor, ColorMode256, ColorMode16, ColorModeNone}[seed%4]
			term := newTerm(slowBackend{f, []time.Duration{0, 300 * time.Microsecond, 90 * time.Millisecond}[seed%3]}, mode)
			term.Init()
			term.SetCursorVisible(true)
			term.SetCursorColor(color.RGB{R: 1}, true)
			time.Sleep(time.Second)
			for step := range 80 {
				switch at, on := rng.IntN(8), rng.IntN(3) > 0; rng.IntN(9) {
				case 0, 1, 2:
					term.SetCursorColor(color.RGB{B: uint8(at)}, on)
				case 3:
					term.MoveCursor(at%4, at/4)
				case 4:
					term.SetCursorVisible(on)
				case 5:
					term.SetCursorShape(CursorShape(at))
				default:
					term.Flush(slices.Repeat([]Cell{{Rune: rune('a' + at)}}, 8), 4, 2)
				}
				time.Sleep([]time.Duration{0, 100 * time.Microsecond, 5 * time.Millisecond, time.Second}[rng.IntN(4)])
				if step%20 == 19 {
					time.Sleep(time.Second)
					synctest.Wait()
					_, screen, _ := strings.Cut(f.written(), string(csiClear))
					v := newVT(4, 2)
					v.play(t, screen) // which finds a color asked for twice
					if c := term.output.cursor; v.shown && v.ink != c.color() {
						t.Fatalf("seed %d, step %d: the cursor is in %#x, want %+v", seed, step, v.ink, c)
					}
				}
			}
			term.Fini()
			sent := f.written()
			asked, back := strings.LastIndex(sent, string(oscCursorColor)), strings.LastIndex(sent, string(oscCursorOwn))
			if asked > back || (asked >= 0) != (seed%4 < 2) {
				t.Fatalf("seed %d, mode %d: a color was asked for at byte %d, and the terminal's own at %d", seed, mode, asked, back)
			}
		})
	}
}

// What frames send under a cursor with colors is what they send under it with none, and the
// colors: whatever the frames and the cursors
func TestACursorsColorAddsItsOwnBytesAlone(t *testing.T) {
	const w, h = 6, 5
	rng := rand.New(rand.NewPCG(8, 9))
	colors := regexp.MustCompile("\x1b](12;#[0-9a-f]{6}|112)\x1b\\\\")
	plain, colored := newOutputBuffer(ColorModeTrueColor), newOutputBuffer(ColorModeTrueColor)
	cells := make([]Cell, w*h)
	for range 5000 {
		for range rng.IntN(5) {
			cells[rng.IntN(len(cells))] = Cell{Rune: rune('a' + rng.IntN(3)), Fg: color.RGB{G: uint8(rng.IntN(2))}}
		}
		if rng.IntN(2) == 0 {
			c := Cursor{X: rng.IntN(w), Y: rng.IntN(h), Visible: rng.IntN(4) > 0, Shape: CursorShape(rng.IntN(9))}
			plain.cursor = c
			c.colored(color.RGB{B: uint8(rng.IntN(3))}, rng.IntN(4) > 0)
			colored.cursor = c
		}
		plain.flush(cells, w, h)
		colored.flush(cells, w, h)
		if got := colors.ReplaceAllString(string(colored.buf), ""); got != string(plain.buf) || colors.Match(plain.buf) {
			t.Fatalf("a frame sends %q under %+v, and %q with no color", colored.buf, colored.cursor, plain.buf)
		}
		plain.buf, colored.buf = plain.buf[:0], colored.buf[:0]
	}
}

// Colors set at any rate with no frame to come go out one in each colorWait, the last set
// at last, none for a hidden cursor, and while the terminal takes nothing none queues: the
// one then set goes as it does again. A move of the cursor waits for none of that.
func TestColorsAtAnyRateAreNoFlood(t *testing.T) {
	cursorBubble(t, 0, func(t *testing.T, term *termImpl, frame func(rune), sent func(time.Duration) string) {
		set := func(n int) (last string) {
			for i := range n {
				term.SetCursorColor(color.RGB{R: uint8(i >> 8), G: uint8(i)}, true)
				last = fmt.Sprintf("\x1b]12;#%04x00\x1b\\", i)
				time.Sleep(100 * time.Microsecond)
			}
			return last
		}
		if set(1000); sent(time.Second) != "" {
			t.Error("a hidden cursor's color was sent")
		}
		term.SetCursorVisible(true)
		sent(time.Second)
		last := set(10000)
		if got := sent(colorWait); strings.Count(got, "]12;") > 63 || !strings.HasSuffix(got, last) {
			t.Errorf("10000 colors in a second sent %d of them, the last in %q; want it %q", strings.Count(got, "]12;"), got[max(0, len(got)-20):], last)
		}
		set(1)
		term.MoveCursor(3, 1)
		if got := sent(cursorWait); got != "\x1b]12;#000000\x1b\\\x1b[2;4H" {
			t.Errorf("a move behind a color sent %q within %v", got, cursorWait)
		}
		gate := make(chan struct{})
		term.backend.(slowBackend).gate = gate
		term.Bell()
		last = set(10000)
		if len(term.queued) != 0 {
			t.Errorf("%q waits behind a write", term.queued)
		}
		close(gate)
		if got := sent(colorWait); got != "\a"+last {
			t.Errorf("a terminal that takes writes again is sent %q, want the bell and %q", got, last)
		}
	})
}

// A cursor placed behind each frame goes at once, once one such call found no frame
// to go with; from there on a call ahead of its frame, or between two that come
// without a pause, goes with a frame again
func TestACursorPlacedBehindEachFrameGoesAtOnce(t *testing.T) {
	cursorBubble(t, 0, func(t *testing.T, term *termImpl, frame func(rune), sent func(time.Duration) string) {
		v := newVT(4, 2)
		// moved is whether got moved the cursor to x, y past its last update
		moved := func(got string, x, y int) bool {
			t.Helper()
			v.play(t, got)
			return got != "" && !strings.HasSuffix(got, string(csiSyncEnd)) && v.x == x && v.y == y
		}
		behind := func(what string, r rune, x, y int, waits bool) {
			t.Helper()
			frame(r)
			term.MoveCursor(x, y)
			if got := sent(0); moved(got, x, y) == waits {
				t.Errorf("%s: a move behind its frame sent %q at once, want it to wait %v", what, got, waits)
			}
			if got := sent(cursorWait); moved(got, x, y) != waits {
				t.Errorf("%s: a move behind its frame sent %q within its wait, want it to wait %v", what, got, waits)
			}
			sent(time.Second)
		}
		between := func(what string, r rune, x, y int) {
			t.Helper()
			if term.MoveCursor(x, y); sent(0) != "" {
				t.Errorf("%s: a move ahead of the next frame did not wait for it", what)
			}
			frame(r)
			if got := sent(0); got == "" || moved(got, x, y) || v.x != x || v.y != y {
				t.Errorf("%s: the frame did not take the move ahead of it: %q", what, got)
			}
			sent(time.Second)
		}
		term.SetCursorVisible(true)
		v.play(t, sent(time.Second))
		behind("the first", 'a', 1, 0, true)
		behind("the second", 'b', 2, 1, false)
		behind("the third", 'c', 0, 1, false)

		frame('d')
		term.MoveCursor(3, 0)
		frame('e')
		v.play(t, sent(0))
		between("frames with no pause", 'f', 1, 1)
		behind("the first since", 'g', 2, 0, true)
		behind("the second since", 'h', 3, 1, false)

		term.MoveCursor(0, 0)
		frame('i')
		v.play(t, sent(0))
		between("a frame that took one", 'j', 2, 1)
	})
}

// Whatever a title holds the terminal is sent it as text alone, one OSC 0 around
// valid UTF-8 with no control character, cut to titleMost: no part of it ends the
// sequence or begins another. A title of text alone within that is sent as it is.
func FuzzATitleIsTextAlone(f *testing.F) {
	for _, s := range []string{"vi ~/notes — Übung", "a\x1b]52;c;aGk=\x07b\x1b\\c\x9cd\u009ce\x1b[2Jf\r\n\x00", strings.Repeat("€", titleMost)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, title string) {
		term := newTerm(&fakeBackend{}, ColorModeTrueColor)
		term.initialized = true // no writer runs, so what is sent stays queued
		term.SetTitle(title)
		text, begun := strings.CutPrefix(string(term.queued), "\x1b[22;0t\x1b]0;")
		text, ended := strings.CutSuffix(text, "\x1b\\")
		if !begun || !ended || !utf8.ValidString(text) || len(text) > titleMost || strings.ContainsFunc(text, unicode.IsControl) {
			t.Fatalf("%q was sent as %q", title, term.queued)
		}
		if utf8.ValidString(title) && !strings.ContainsFunc(title, unicode.IsControl) && len(title) <= titleMost && text != title {
			t.Fatalf("%q was sent as %q", title, text)
		}
	})
}

// A copy goes as OSC 52, the whole text in base64, to the selection named, and one
// past copyMost, or to no selection there is, sends nothing; Copy says which
func TestACopyIsSentWholeOrNotAtAll(t *testing.T) {
	longest := strings.Repeat("abc", copyMost/3)
	for _, c := range []struct {
		sel        Selection
		text, want string
	}{
		{SelectionClipboard, "a\x1b\\\x07é", "\x1b]52;c;YRtcB8Op\x1b\\"},
		{SelectionPrimary, "", "\x1b]52;p;\x1b\\"},
		{SelectionPrimary, longest, "\x1b]52;p;" + strings.Repeat("YWJj", copyMost/3) + "\x1b\\"},
		{SelectionClipboard, longest + "abc", ""},
		{SelectionPrimary + 1, "a", ""},
	} {
		term := newTerm(&fakeBackend{}, ColorModeTrueColor)
		term.initialized = true
		if went := term.Copy(c.sel, c.text); string(term.queued) != c.want || went != (c.want != "") {
			t.Errorf("%d bytes to selection %d went %v, sent as %.60q; want %.60q", len(c.text), c.sel, went, term.queued, c.want)
		}
	}
}

// A copy made while the screen is given back waits for nothing: it goes as the
// screen comes back, the last to each selection; before Init and after Fini none goes
func TestACopyWhileSuspendedGoesAsTheScreenReturns(t *testing.T) {
	b := &suspendBackend{}
	term := newTerm(b, ColorModeTrueColor)
	early := term.Copy(SelectionClipboard, "early")
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	b.during = func() {
		for _, text := range []string{"a", "b"} {
			if !term.Copy(SelectionClipboard, text) || !term.Copy(SelectionPrimary, text+text) {
				t.Error("a copy while suspended did not go")
			}
		}
	}
	if err := term.Suspend(); err != nil {
		t.Fatal(err)
	}
	term.Fini()
	if late := term.Copy(SelectionClipboard, "late"); early || late {
		t.Errorf("a copy before Init went %v and one after Fini %v, want neither", early, late)
	}
	// Written after the suspend, which emptied what was
	if got := b.written(); strings.Contains(b.before, "\x1b]52;") || strings.Count(got, "\x1b]52;") != 2 ||
		!strings.Contains(got, string(csiAltScreenEnter)) || !strings.Contains(got, "\x1b]52;c;Yg==\x1b\\\x1b]52;p;YmI=\x1b\\") {
		t.Errorf("wrote %q, then %q; want the last copy to each as the screen came back", b.before, got)
	}
}

// Fini, Suspend and EmergencyReset each put back the title and the cursor's shape and
// color the terminal had where the program set its own, and send nothing for any where
// it set none; the screen taken back from a suspend has them again
func TestATitleAShapeAndAColorAreGivenBackWhereTheProgramSetThem(t *testing.T) {
	back := []string{string(csiTitlePop), string(appendCursorShape(nil, CursorDefault)), "\x1b]112\x1b\\"}
	own := []string{string(csiTitlePush) + "\x1b]0;mine\x1b\\", string(appendCursorShape(nil, CursorBar)), "\x1b]12;#0a0bfc\x1b\\"}
	emergency := func() string {
		var out strings.Builder
		EmergencyReset(&out)
		return out.String()
	}
	for _, set := range []bool{false, true} {
		b := &suspendBackend{}
		term := newTerm(b, ColorModeTrueColor)
		if err := term.Init(); err != nil {
			t.Fatal(err)
		}
		if set {
			term.SetTitle("mine")
			term.SetCursorShape(CursorBar)
			term.SetCursorColor(color.RGB{R: 10, G: 11, B: 252}, true)
			term.SetCursorVisible(true)
		}
		term.Flush([]Cell{{Rune: 'α'}}, 1, 1)
		waitFor(t, "the frame", func() bool { return strings.Contains(b.written(), "α") })
		crash := emergency()
		if err := term.Suspend(); err != nil {
			t.Fatal(err)
		}
		term.Fini()
		out := b.written()
		for i := range back {
			for exit, sent := range map[string]string{"EmergencyReset": crash, "Suspend": b.before, "Fini": out} {
				if strings.Contains(sent, back[i]) != set {
					t.Errorf("set %v: %s sent %q; want %q in it %v", set, exit, sent, back[i], set)
				}
			}
			if strings.Contains(out, own[i]) != set {
				t.Errorf("set %v: the screen came back with %q; want %q in it %v", set, out, own[i], set)
			}
			if after := emergency(); strings.Contains(after, back[i]) {
				t.Errorf("set %v: after Fini EmergencyReset sent %q again", set, back[i])
			}
		}
	}
}

// A cursor the caller shows stays shown through the frames that follow
func TestAShownCursorStaysShown(t *testing.T) {
	f := &fakeBackend{}
	term := NewWithBackend(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	term.SetCursorVisible(true)
	term.Flush([]Cell{{Rune: 'x'}}, 1, 1)
	waitFor(t, "the frame to reach the backend", func() bool { return strings.Contains(f.written(), "x") })
	if _, after, _ := strings.Cut(f.written(), "\x1b[?25h"); strings.Contains(after, "\x1b[?25l") {
		t.Fatalf("a frame hid the shown cursor: %q", after)
	}
}

// Sync's clear goes out inside the next frame's synchronized update, ahead of its
// cells, so a terminal that holds the update never shows the screen blank
func TestSyncClearsInsideTheNextFrame(t *testing.T) {
	f := &fakeBackend{}
	term := NewWithBackend(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	frame := []Cell{{Rune: 'x'}}
	term.Flush(frame, 1, 1)
	waitFor(t, "the first frame", func() bool { return strings.Contains(f.written(), "x") })
	start := len(f.written())

	term.Sync()
	term.Flush(frame, 1, 1)
	waitFor(t, "the frame after Sync", func() bool { return strings.Contains(f.written()[start:], "x") })
	got := f.written()[start:]
	if clear := strings.Index(got, "\x1b[2J"); !strings.HasPrefix(got, "\x1b[?2026h") || clear < 0 || clear > strings.Index(got, "x") {
		t.Fatalf("after Sync wrote %q; want the clear inside the frame's update, ahead of its cells", got)
	}
}

// A Terminal built over a caller's backend draws a flushed frame to it
func TestNewWithBackendFlushesToTheBackend(t *testing.T) {
	f := &fakeBackend{}
	term := NewWithBackend(f, ColorMode256)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	if term.ColorMode() != ColorMode256 {
		t.Fatalf("color mode %v", term.ColorMode())
	}
	term.Flush([]Cell{{Rune: 'x'}}, 1, 1)
	waitFor(t, "the frame to reach the backend", func() bool { return strings.Contains(f.written(), "x") })
}

// crashBackend writes to stdout and, once armed, panics whoever reads its size:
// the writer, drawing a frame it held
type crashBackend struct {
	fakeBackend
	armed atomic.Bool
}

func (c *crashBackend) Size() (int, int) {
	if c.armed.Load() {
		panic("no size")
	}
	return 1, 1
}

func (c *crashBackend) Write(p []byte) error {
	<-c.gate
	_, err := os.Stdout.Write(p)
	return err
}

// A goroutine of the package's own that panics resets the terminal and then lets
// the panic end the program, so its message is read on the screen the program
// found
func TestAPanicOnTheWritersGoroutineResetsTheTerminalFirst(t *testing.T) {
	if os.Getenv("TERMINAL_TEST_CRASH") != "" {
		b := &crashBackend{}
		b.gate = make(chan struct{})
		term := NewWithBackend(b, ColorModeTrueColor)
		if err := term.Init(); err != nil {
			t.Fatal(err)
		}
		term.Flush([]Cell{{Rune: 'α'}}, 1, 1) // held behind Init's write
		b.armed.Store(true)
		close(b.gate)
		time.Sleep(10 * time.Second)
		return
	}
	if runtime.GOOS == "js" {
		t.Skip("no process to run")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "TERMINAL_TEST_CRASH=1")
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("the program ended with %v, not a panic's status 2: %q", err, out)
	}
	left, died := bytes.Index(out, csiAltScreenExit), bytes.Index(out, []byte("panic: no size"))
	if left < 0 || died < left {
		t.Fatalf("no reset before the panic's message: %q", out)
	}
}
