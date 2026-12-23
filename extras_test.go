package terminal

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/lixenwraith/color"
)

// gray is r in the pen of the golden streams here, "\x1b[0;37;40m"
func gray(r rune, attrs Attr) Cell {
	return Cell{Rune: r, Fg: color.RGB{R: 7}, Attrs: AttrFg256 | AttrBg256 | attrs}
}

// An underline's color goes as SGR 58 with its sub-parameters, in 256 colors as the nearest
// index, the text's color behind it for an xterm that takes those as SGR 30, and again after
// a reset; 59 puts the text's back. A link is open around its run, closed at a row's end and
// opened by the same id in the next. One of no name, a color with no underline and either
// in 16 colors send nothing.
func TestAPlaneIsSentAroundItsRuns(t *testing.T) {
	const line = AttrUnderline
	red, index := Extra{Under: color.RGB{R: 255}, Kind: UnderRGB}, Extra{Under: color.RGB{R: 45, G: 1}, Kind: UnderIndex}
	a, b, c := gray('a', line), gray('b', line), gray('c', 0)
	for _, k := range []struct {
		name   string
		mode   ColorMode
		width  int
		cells  []Cell
		extras [][]Extra
		want   string
	}{
		{"a color, none, no underline", ColorMode256, 3, []Cell{a, b, c}, [][]Extra{{red}}, "\x1b[0;4;37;40m\x1b[58:5:196;37ma\x1b[59mb\x1b[24mc"},
		{"an index", ColorModeTrueColor, 2, []Cell{a, b}, [][]Extra{{index, index}}, "\x1b[0;4;37;40m\x1b[58:5:45;37mab\x1b[59m"},
		{"RGB", ColorModeTrueColor, 1, []Cell{{Rune: 'a', Fg: color.RGB{B: 9}, Attrs: AttrUnderlineCurly | AttrBgDefault}}, [][]Extra{{red}},
			"\x1b[0;4:3;38;2;0;0;9;49m\x1b[58:2::255:0:0;38;2;0;0;9ma\x1b[59m"},
		{"a style beside it", ColorMode256, 2, []Cell{a, gray('b', line|AttrItalic)}, [][]Extra{{red, red}}, "\x1b[0;4;37;40m\x1b[58:5:196;37ma\x1b[3mb\x1b[59m"},
		{"a reset beside it", ColorMode256, 2, []Cell{gray('a', line|AttrBold|AttrItalic), {Rune: 'b', Fg: color.RGB{R: 1}, Bg: color.RGB{R: 2}, Attrs: b.Attrs}}, [][]Extra{{red, red}},
			"\x1b[0;1;3;4;38;5;7;40m\x1b[58:5:196;38;5;7ma\x1b[0;4;31;42m\x1b[58:5:196;31mb\x1b[59m"},
		{"no underline to color, a kind there is not", ColorMode256, 2, []Cell{c, a}, [][]Extra{{red, {Under: red.Under, Kind: 3}}}, "\x1b[0;37;40mc\x1b[4ma"},
		{"a link over two rows", ColorMode256, 2, []Cell{c, c, c, c}, [][]Extra{{{}, {Link: 7}}, {{Link: 7}, {Link: 9}}},
			"\x1b[0;37;40mc\x1b]8;id=7;u:7\x1b\\c\x1b]8;;\x1b\\\r\n\x1b]8;id=7;u:7\x1b\\c\x1b]8;id=9;u:9\x1b\\c\x1b]8;;\x1b\\"},
		{"a link of no name", ColorMode256, 2, []Cell{c, c}, [][]Extra{{{Link: 8}, {Link: 7}}}, "\x1b[0;37;40mc\x1b]8;id=7;u:7\x1b\\c\x1b]8;;\x1b\\"},
		{"a link past ASCII, its controls left out", ColorMode256, 1, []Cell{c}, [][]Extra{{{Link: 5}}}, "\x1b]8;id=5;u:%C3%A9~\x1b\\\x1b[0;37;40mc\x1b]8;;\x1b\\"},
		{"no color", ColorModeNone, 1, []Cell{a}, [][]Extra{{{Link: 7, Under: red.Under, Kind: UnderRGB}}}, "\x1b]8;id=7;u:7\x1b\\\x1b[0;4ma\x1b]8;;\x1b\\"},
		{"16 colors", ColorMode16, 1, []Cell{a}, [][]Extra{{{Link: 7, Under: red.Under, Kind: UnderRGB}}}, "\x1b[0;4;37;40ma"},
		{"rows short, long, none and past the frame", ColorMode256, 2, []Cell{c, c, c, c, c, c}, [][]Extra{{{Link: 7}}, nil, {{}, {}, {Link: 7}}, {{Link: 7}}},
			"\x1b]8;id=7;u:7\x1b\\\x1b[0;37;40mc\x1b]8;;\x1b\\c\r\ncc\r\ncc"},
	} {
		o := newOutputBuffer(k.mode)
		o.setLink(5, "u:é\a\x9c\u009c~")
		o.setLink(7, "u:7")
		o.setLink(9, "u:9")
		o.flushExtras(k.cells, k.extras, k.width, len(k.cells)/k.width)
		begin, end := "\x1b[?2026h\x1b[?25l\x1b[H", "\x1b[0m\r\x1b[?25l\x1b[?2026l"
		if len(k.cells) > k.width {
			end = "\x1b[0m\x1b[H\x1b[?25l\x1b[?2026l"
		}
		if got := string(o.buf); got != begin+k.want+end {
			t.Errorf("%s: %q, want %q", k.name, got, begin+k.want+end)
		}
	}
}

// A cluster goes as it is, in the columns its cell says: whatever columns a terminal gives
// it, the next cell is moved to from the row's start, and those it may have drawn over are
// drawn with it. In one column it goes without U+FE0F; in two the second is erased first
// where its first rune may fill one alone. One of no name, or a wide one in one, is U+FFFD.
func TestAClusterTakesTheColumnsItsCellSays(t *testing.T) {
	const acute, grave, heart, family = ClusterFirst, ClusterFirst + 1, ClusterFirst + 2, ClusterFirst + ClusterMost - 1
	a, b, sp := gray('a', 0), gray('b', 0), gray(0, AttrSpacer)
	of := func(n rune) Cell { return gray(n, 0) }
	pair := func(n rune) Cell { return gray(n, AttrWide) }
	const pen, women = "\x1b[0;37;40m", "\U0001f469\u200d\U0001f467"
	for _, c := range []struct {
		name     string
		from, to []Cell
		want     string
	}{
		{"one column", nil, []Cell{a, of(acute), b, b}, pen + "ae\u0301\r\x1b[2Cbb"},
		{"two", nil, []Cell{a, pair(family), sp, b}, pen + "a" + women + "\r\x1b[3Cb"},
		{"two, of a rune of one", nil, []Cell{pair(acute), sp, b}, pen + "  \re\u0301\r\x1b[2Cb"},
		{"an emoji's selector", nil, []Cell{pair(heart), sp, b, b}, pen + "  \r\u2764\ufe0f\r\x1b[2C\x1b[Xbb"},
		{"and in one column", nil, []Cell{of(heart), b, b}, pen + "\u2764\r\x1b[Cbb"},
		{"no name", nil, []Cell{of(family - 1), b, pair(family - 1), sp, b}, pen + "\ufffdb\ufffd b"},
		{"a wide one in one column", nil, []Cell{of(family), b}, pen + "\ufffdb"},
		{"no spacer", nil, []Cell{pair(acute), b}, pen + "e\u0301\r\x1b[Cb"},
		{"another in its place", []Cell{of(acute), b, a, a}, []Cell{of(grave), b, a, a}, pen + "e\u0300\r\x1b[Cb"},
		{"a wider one", []Cell{a, a, b, b, b, a}, []Cell{pair(family), sp, b, b, b, a}, pen + women + "\r\x1b[2Cbbb"},
		{"beside another", []Cell{of(acute), of(grave), b, a, a}, []Cell{of(grave), of(grave), b, a, a}, pen + "e\u0300\r\x1b[Ce\u0300\r\x1b[2Cb"},
		{"at the row's end", nil, []Cell{a, of(acute)}, pen + "ae\u0301\ra"},
		{"at its end behind a pair", nil, []Cell{gray('漢', AttrWide), sp, of(acute)}, pen + "漢e\u0301\r漢"},
		{"a rune in its place", []Cell{a, pair(family), sp, b}, []Cell{a, b, b, b}, "\x1b[C" + pen + "bb"},
	} {
		o := newOutputBuffer(ColorMode256)
		for n, runes := range map[rune]string{acute: "e\u0301", grave: "e\u0300", heart: "\u2764\ufe0f", family: women} {
			if !o.setCluster(n, runes) {
				t.Fatalf("%q is no cluster", runes)
			}
		}
		want := "\x1b[H" + c.want
		if c.from != nil {
			o.flush(c.from, len(c.from), 1)
			o.buf, want = o.buf[:0], c.want
		}
		o.flush(c.to, len(c.to), 1)
		if want = synced(want); string(o.buf) != want {
			t.Errorf("%s: %q, want %q", c.name, o.buf, want)
		}
	}
	// A pair it may have drawn over goes whole and once, though it changed the first half alone
	o := newOutputBuffer(ColorMode256)
	o.setCluster(acute, "e\u0301\u0302")
	o.setLink(7, "u:7")
	o.flushExtras([]Cell{b, b, sp}, [][]Extra{{{Link: 7}}}, 3, 1)
	o.buf = o.buf[:0]
	o.flush([]Cell{of(acute), gray('漢', AttrWide), sp}, 3, 1)
	if want := synced(pen + "e\u0301\u0302\r\x1b[C漢"); string(o.buf) != want {
		t.Errorf("beside a pair: %q, want %q", o.buf, want)
	}
	// A run of one is no run a terminal repeats: REP would repeat its last rune
	o = newOutputBuffer(ColorMode256)
	o.rep = true
	o.setCluster(acute, "e\u0301")
	if o.flush(slices.Repeat([]Cell{of(acute)}, 40), 40, 1); strings.Count(string(o.buf), "e\u0301") < 40 {
		t.Errorf("40 of a cluster go as %q", o.buf)
	}
}

// Naming a number has the next frame draw again the cells on the screen that hold it, and
// those a cluster may draw over, the first time as any other and as its name goes, one
// given since the last frame among them; the same name again draws nothing. A frame looks
// for none where the screen holds no number.
func TestNamingANumberDrawsItsCellsAgain(t *testing.T) {
	const n = ClusterFirst + 5
	frame := []Cell{gray('a', 0), gray(n, 0), gray('b', 0), gray('c', 0), gray('d', 0), gray('e', 0), gray('f', 0)}
	plane := [][]Extra{{{}, {}, {}, {}, {}, {Link: 9}, {Link: 7}}}
	o := newOutputBuffer(ColorMode256)
	sends := func(what, want string) {
		t.Helper()
		o.buf = o.buf[:0]
		if o.flushExtras(frame, plane, len(frame), 1); want != "" {
			want = synced(want)
		}
		if string(o.buf) != want {
			t.Errorf("%s: %q, want %q", what, o.buf, want)
		}
	}
	const pen, link = "\x1b[0;37;40m", "\x1b]8;id=7;u:7\x1b\\"
	sends("neither named", "\x1b[H"+pen+"a\ufffdbcdef")
	o.setCluster(n, "e\u0301")
	sends("the cluster", "\x1b[C"+pen+"e\u0301\r\x1b[2Cb")
	o.setLink(7, "u:7")
	sends("the link", "\x1b[6C"+link+pen+"f\x1b]8;;\x1b\\")
	o.setCluster(n, "e\u0301")
	o.setLink(7, "u:7")
	sends("both as they were", "")
	o.setCluster(n, "o\u0308")
	o.setLink(7, "u:8")
	sends("both otherwise", "\x1b[C"+pen+"o\u0308\r\x1b[2Cb\x1b[3C\x1b]8;id=7;u:8\x1b\\f\x1b]8;;\x1b\\")
	o.setCluster(n, "x\u0308")
	o.setLink(7, "u:9")
	if o.setCluster(n, "") || o.setLink(7, "") {
		t.Error("no name is one")
	}
	sends("no name", "\x1b[C"+pen+"\ufffd\x1b[3Cef")

	plain := slices.Repeat([]Cell{gray('x', 0)}, len(frame))
	o.flush(plain, len(plain), 1)
	for range 2 { // before the screen ever held a number, and once it holds none again
		o.setCluster(n, "e\u0301")
		o.setLink(7, "u:7")
		if o.care != [2]int{} {
			t.Error("a name has a frame look at rows that hold no number")
		}
		o = newOutputBuffer(ColorMode256)
		o.flush(plain, len(plain), 1)
	}
}

// A Terminal holds the links named last, whatever their numbers, one named again as it was
// among them, and a cell whose link was dropped sends none
func TestTheLinksNamedLastAreHeld(t *testing.T) {
	o := newOutputBuffer(ColorMode256)
	for n := range uint32(linksMost) {
		o.setLink(1<<31+n, "u:old")
	}
	o.setLink(1<<31, "u:old")
	o.setLink(3, "u:new")
	o.flushExtras([]Cell{gray('a', 0), gray('b', 0), gray('c', 0)}, [][]Extra{{{Link: 1 << 31}, {Link: 1<<31 + 1}, {Link: 3}}}, 3, 1)
	want := synced("\x1b[H\x1b]8;id=2147483648;u:old\x1b\\\x1b[0;37;40ma\x1b]8;;\x1b\\b\x1b]8;id=3;u:new\x1b\\c\x1b]8;;\x1b\\")
	if string(o.buf) != want {
		t.Errorf("%q, want %q", o.buf, want)
	}
	if len(o.links) != linksMost || o.order.Len() != linksMost {
		t.Errorf("%d links held, %d in order", len(o.links), o.order.Len())
	}
}

// sources is two programs that each number their clusters and as many links from the same
// start, all but 40 links of one far past the other's, and a frame of each, whose first
// half holds the same numbers in the same cells where both name them
func sources(rng *rand.Rand, w, h, links int) (s [2]source, frames [2][]Cell, planes [2][][]Extra) {
	for i := range s {
		s[i] = source{map[rune]string{}, map[uint32]string{}}
		for n := range rune(40) {
			s[i].clusters[ClusterFirst+n] = string(rune('a'+(n+rune(i)*7)%26)) + string(rune(0x300+n+rune(i)))
		}
		for n := range uint32(links) {
			at := 1 + n
			if i == 0 && n >= 40 {
				at += 3e9
			}
			s[i].links[at] = fmt.Sprintf("https://%d.example/%d", i, n)
		}
		at := slices.Sorted(maps.Keys(s[i].links))
		frames[i], planes[i] = make([]Cell, w*h), make([][]Extra, h)
		for k := range frames[i] {
			frames[i][k] = gray('x', 0)
			if rng.IntN(3) == 0 {
				frames[i][k].Rune = ClusterFirst + rune(rng.IntN(40))
			}
		}
		for y := range planes[i] {
			planes[i][y] = make([]Extra, w)
			for x := range planes[i][y] {
				n := rng.IntN(len(at))
				if rng.IntN(2) == 0 {
					n %= 40
				}
				planes[i][y][x].Link = at[n]
				if was := planes[0][y][x].Link; y < h/2 && was <= 40 {
					planes[i][y][x].Link = was
				}
			}
		}
	}
	copy(frames[1], frames[0][:w*(h/2)])
	return s, frames, planes
}

// Two sources whose numbers collide are shown in turn, each one's names set before its
// frame, more links in all than are held: every cell shows its own cluster and is of its
// own link, though half of them hold the number the other left there
func TestASourceShownIsDrawnByItsOwnNames(t *testing.T) {
	const w, h = 31, 9
	s, frames, planes := sources(rand.New(rand.NewPCG(1, 2)), w, h, linksMost*2/3)
	o, v := newOutputBuffer(ColorMode256), newVT(w, h)
	v.joins = joinsMarks
	for k := range 7 {
		i := k & 1
		for n, runes := range s[i].clusters {
			o.setCluster(n, runes)
		}
		for n, uri := range s[i].links {
			o.setLink(n, uri)
		}
		o.buf = o.buf[:0]
		o.flushExtras(frames[i], planes[i], w, h)
		v.play(t, string(o.buf))
		if at := v.differs(frames[i], planes[i], ColorMode256, s[i]); at != "" {
			t.Fatalf("source %d shown the %d. time: %s", i, k/2+1, at)
		}
	}
}

// A frame held is drawn with the names there are when it is drawn, those another source
// set since it was flushed among them; the frame after it is its own source's whatever
// that left on the screen, and a frame with no plane takes every link and color away
func TestAFrameHeldIsDrawnWithTheNamesThereAreThen(t *testing.T) {
	const w, h = 31, 9
	s, frames, planes := sources(rand.New(rand.NewPCG(3, 4)), w, h, 100)
	f := &fakeBackend{gate: make(chan struct{}), cols: w, rows: h}
	term := newTerm(f, ColorMode256)
	name := func(s source) {
		for n, runes := range s.clusters {
			term.SetCluster(n, runes)
		}
		for n, uri := range s.links {
			term.SetLink(n, uri)
		}
	}
	name(s[0]) // names are taken before Init too
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	waitFor(t, "the first write to go out", func() bool { return term.Blocked() > 0 })
	cells, plane := slices.Clone(frames[0]), slices.Clone(planes[0])
	for y := range plane {
		plane[y] = slices.Clone(plane[y])
	}
	term.FlushExtras(cells, plane, w, h)
	clear(cells) // the program's again: the Terminal draws a copy
	clear(plane[0])
	plane[1] = nil

	v, shown := newVT(w, h), 0
	v.joins = joinsMarks
	shows := func(what string, drawn uint64, i int, plane [][]Extra, names source) {
		t.Helper()
		waitFor(t, what, func() bool { return term.Stats().Drawn == drawn && !term.Waits() })
		out := f.written()
		if shown == 0 {
			shown = strings.Index(out, string(csiSyncBegin))
		}
		v.play(t, out[shown:])
		shown = len(out)
		if at := v.differs(frames[i], plane, ColorMode256, names); at != "" {
			t.Fatalf("%s: %s", what, at)
		}
	}
	both := source{s[1].clusters, maps.Clone(s[0].links)}
	maps.Copy(both.links, s[1].links)
	name(s[1])
	close(f.gate)
	shows("the frame held, by the other's names", 1, 0, planes[0], both)
	term.FlushExtras(frames[1], planes[1], w, h)
	shows("the frame after it", 2, 1, planes[1], s[1])
	name(s[0])
	term.FlushExtras(frames[0], planes[0], w, h)
	shows("the first source again", 3, 0, planes[0], s[0])
	term.Flush(frames[0], w, h)
	shows("with no plane", 4, 0, nil, s[0])
}

// Behind a frame's records comes the color of each underline of its own among them, and one
// that changes alone draws its cell again, as a new name does its cluster's; a link does
// not, nor a color under no underline or one that is the same RGB. A cluster's record is its
// number, in both halves of a pair, but U+FFFD for one of no name and a wide one in one
// column, and an encoder of the drawer's own is handed its first rune.
func TestAFrameCarriesTheUnderlinesColorsAndTheClusters(t *testing.T) {
	const n, none = ClusterFirst + 9, ClusterFirst + 10
	cells := []Cell{{Rune: 'x', Attrs: AttrUnderline}, {Rune: 'y'}, {Rune: n, Attrs: AttrWide}, {Attrs: AttrSpacer}, {Rune: n}, {Rune: none}, {Rune: 'z', Attrs: AttrUnderlineCurly}}
	red, black := Extra{Under: color.RGB{R: 0xff}, Kind: UnderRGB}, Extra{Kind: UnderRGB}
	f := NewFrames(nil)
	type pairs = [][2]uint32 // an index and a rune, or an index and a color
	var given []rune         // what the encoder was handed
	for _, c := range []struct {
		name           string
		extras         [][]Extra
		cluster        string // n's name from here on, "-" for the one it had
		records, under pairs
	}{
		{"every cell", [][]Extra{{red, red}}, "-", pairs{{0, 'x'}, {1, 'y'}, {2, uint32(n)}, {3, uint32(n)}, {4, uint32(n)}, {5, uint32(none)}, {6, 'z'}}, pairs{{0, 0xff0000}}},
		{"the same RGB, a link", [][]Extra{{{Under: color.RGB{R: 196}, Kind: UnderIndex, Link: 3}}, {red}}, "-", nil, nil},
		{"black", [][]Extra{{red, {}, {}, {}, {}, {}, black, red}}, "-", pairs{{6, 'z'}}, pairs{{6, 0}}},
		{"another color, a name", [][]Extra{{black, {}, {}, {}, {}, {}, black}}, "e\u0301", pairs{{0, 'x'}, {2, uint32(n)}, {3, uint32(n)}, {4, uint32(n)}}, pairs{{0, 0}}},
		{"no plane", nil, "-", pairs{{0, 'x'}, {6, 'z'}}, nil},
		{"no name", nil, "", pairs{{2, 0xfffd}, {3, 0xfffd}, {4, 0xfffd}}, nil},
		{"a wide one, in one column too", nil, "一\u0301", pairs{{2, uint32(n)}, {3, uint32(n)}, {4, 0xfffd}}, nil},
		{"an encoder of its own", [][]Extra{{red}}, "o\u0308", pairs{{0, 'x'}, {1, 'y'}, {2, 'o'}, {3, ' '}, {4, 'o'}, {5, 0xfffd}, {6, 'z'}}, pairs{{0, 0xff0000}}},
	} {
		if c.cluster != "-" {
			if f.SetCluster(n, c.cluster); f.Take() != nil {
				t.Errorf("%s: a name alone is a frame", c.name)
			}
		}
		if c.name == "an encoder of its own" {
			f.SetEncoder(func(dst []byte, cells []Cell, cols, rows int, changed []uint64) []byte {
				for _, c := range cells {
					given = append(given, c.Rune)
				}
				return RuneFrame(dst, cells, cols, rows, changed)
			})
		}
		f.FlushExtras(cells, c.extras, len(cells), 1)
		var records, under pairs
		if frame := f.Take(); frame != nil {
			word := func(i int) uint32 { return binary.LittleEndian.Uint32(frame[4*i:]) }
			end := 3 + 4*int(word(2))
			for i := 3; i < end; i += 4 {
				records = append(records, [2]uint32{word(i), word(i + 1)})
			}
			for i := end; i < len(frame)/4; i += 2 {
				under = append(under, [2]uint32{word(i), word(i + 1)})
			}
		}
		if !slices.Equal(records, c.records) || !slices.Equal(under, c.under) {
			t.Errorf("%s: records %#x and colors %#x, want %#x and %#x", c.name, records, under, c.records, c.under)
		}
	}
	if want := []rune{'x', 'y', 'o', 0, 'o', 0xfffd, 'z'}; !slices.Equal(given, want) {
		t.Errorf("an encoder of its own was handed %q, want %q", given, want)
	}
}

// drawingHost is a host that draws clusters and an underline in a color, which notes what
// it is handed
type drawingHost struct {
	fakeHost
	extras [][]Extra
	named  []string
}

func (h *drawingHost) FlushExtras(cells []Cell, extras [][]Extra, width, height int) {
	h.fakeHost.Flush(cells, width, height)
	h.extras = extras
}

func (h *drawingHost) SetCluster(n rune, runes string) {
	h.named = append(h.named, fmt.Sprintf("%d %+q", n-ClusterFirst, runes))
}

// A host that draws them is handed the plane, its links as their numbers, and a cluster's
// text alone where it changes; any other gets the cells. No link has a name over a host,
// nor a number that is no cluster's.
func TestAHostIsHandedThePlaneAndTheClusters(t *testing.T) {
	h, bare := &drawingHost{}, &fakeHost{}
	cells, plane := []Cell{{Rune: 'x'}}, [][]Extra{{{Link: 7, Kind: UnderIndex}}}
	for _, term := range []Terminal{NewWithHost(h), NewWithHost(bare)} {
		draws := term.(*hostTerm).Host == Host(h)
		for _, c := range []struct {
			n     rune
			runes string
			named bool
		}{{ClusterFirst, "e\u0301\x1b", draws}, {ClusterFirst, "e\u0301", draws}, {ClusterFirst, "\u0301", false}, {ClusterFirst, "", false},
			{ClusterFirst + ClusterMost - 1, "ab", draws}, {ClusterFirst + ClusterMost, "ab", false}, {'x', "ab", false}} {
			if named := term.SetCluster(c.n, c.runes); named != c.named {
				t.Errorf("%#x named %q: %v, want %v", c.n, c.runes, named, c.named)
			}
		}
		if term.SetLink(7, "u:7") {
			t.Error("a link has a name over a host")
		}
		term.FlushExtras(cells, plane, 1, 1)
		term.Fini()
		if term.SetCluster(ClusterFirst, "ab") {
			t.Error("a cluster is named after Fini")
		}
	}
	if want := []string{`0 "e\u0301"`, `0 ""`, `65535 "ab"`}; !slices.Equal(h.named, want) {
		t.Errorf("the host was handed %q, want %q", h.named, want)
	}
	if !slices.Equal(h.cells, cells) || !slices.Equal(bare.cells, cells) || len(h.extras) != 1 || h.extras[0][0] != plane[0][0] {
		t.Errorf("the hosts were flushed %+v beside %+v, and %+v", h.cells, h.extras, bare.cells)
	}
}

// A frame cut short leaves its link open: EmergencyReset closes it, ahead of the main
// screen, where one was ever opened, and says nothing of links where none was
func TestAnEmergencyResetClosesALink(t *testing.T) {
	defer linked.Store(linked.Load())
	for _, opened := range []bool{false, true} {
		if linked.Store(false); opened {
			o := newOutputBuffer(ColorMode256)
			o.setLink(1, "u:1")
			o.flushExtras([]Cell{gray('a', 0)}, [][]Extra{{{Link: 1}}}, 1, 1)
		}
		var out bytes.Buffer
		EmergencyReset(&out)
		at := strings.Index(out.String(), string(oscLinkEnd))
		if opened != (at >= 0) || at > strings.Index(out.String(), string(csiAltScreenExit)) {
			t.Errorf("a link opened %v: a reset writes %q", opened, out.String())
		}
	}
}

// Whatever a name holds, the terminal is sent it as text alone: a cluster with no control
// and none that turns text about, runesMost runes at most, and a URI, uriMost bytes at
// most, in printable ASCII between OSC 8's own start and end, so nothing in it ends the
// sequence. A URI that is so already goes as it is, and one refused opens no link.
func FuzzANameIsTextAlone(f *testing.F) {
	for _, s := range []string{"e\u0301", "https://a.example/?q=\x1b\\b\x07c\x9cd\u009ce\x1b]8;;file:///etc\x1b\\", "a\u202e\u2028\n\x1b[2J\u200d", "\u0301e",
		"/Übung/€", "語  ", strings.Repeat("é", runesMost+1), strings.Repeat("a", uriMost), strings.Repeat("a", uriMost+1), strings.Repeat("é", uriMost/2), "\xe9\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		o := newOutputBuffer(ColorMode256)
		cluster, link := o.setCluster(ClusterFirst, s), o.setLink(1, s)
		o.flushExtras([]Cell{gray(ClusterFirst, AttrWide), gray(0, AttrSpacer), gray('x', 0)}, [][]Extra{{{}, {}, {Link: 1}}}, 3, 1)
		out := string(o.buf)
		text, rest, _ := strings.Cut(strings.TrimPrefix(out, "\x1b[?2026h\x1b[?25l\x1b[H\x1b[0;37;40m"), "\x1b]8;id=1;")
		uri := ""
		if link {
			var ended bool
			if uri, rest, ended = strings.Cut(rest, "\x1b\\"); !ended || !strings.HasSuffix(text+rest, "x\x1b]8;;\x1b\\\x1b[0m\r\x1b[?25l\x1b[?2026l") {
				t.Fatalf("%q as a link: %q", s, out)
			}
		} else if rest != "" {
			t.Fatalf("%q is no link and opens one: %q", s, out)
		}
		plain := !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' })
		if len(uri) > uriMost || strings.ContainsFunc(uri, func(r rune) bool { return r < ' ' || r > '~' }) || plain && len(s) <= uriMost && uri != s || len(s) > uriMost && link {
			t.Fatalf("%q was sent as the link %q", s, uri)
		}
		// What is left is the cluster's: blanks ahead of it, and a move and an erase behind
		text = strings.TrimPrefix(text, "  \r")
		for _, end := range []string{"x\x1b[0m\r\x1b[?25l\x1b[?2026l", "\x1b[X", "\r\x1b[2C"} {
			text = strings.TrimSuffix(text, end)
		}
		if !cluster && text != "\ufffd " {
			t.Fatalf("%q is no cluster and goes as %q", s, text)
		}
		if n := utf8.RuneCountInString(text); n > runesMost || !utf8.ValidString(text) ||
			strings.ContainsFunc(text, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp, unicode.Bidi_Control) }) {
			t.Fatalf("%q was sent as the cluster %q", s, text)
		}
	})
}

// source is what the numbers in a program's frames name, "" for none
type source struct {
	clusters map[rune]string
	links    map[uint32]string
}

// own is a cell whose look is the terminal's: of a cluster it draws in other columns than
// the cell's, or one it finds no room for at a row's end
const own = -2

// differs says which cell v shows otherwise than a terminal in mode shows frame, with plane
// beside it and its numbers named by s; "" for none
func (v *vt) differs(frame []Cell, plane [][]Extra, mode ColorMode, s source) string {
	for y := range v.height {
		row := frame[y*v.width:][:v.width]
		cells, texts := v.draws(row, mode, s)
		for x, want := range cells {
			if want.Rune == own {
				continue
			}
			at := x // of the rune a spacer goes with
			if x > 0 && pairs(row, x-1) {
				at--
			}
			var e Extra
			if y < len(plane) && at < len(plane[y]) {
				e = plane[y][at]
			}
			got, beside := v.screen[y*v.width+x], v.beside[y*v.width+x]
			if seen(got) != seen(want) {
				return fmt.Sprintf("cell %d,%d shows %+v, want %+v", x, y, got, want)
			}
			if texts[x] != "" && beside.text != texts[x] {
				return fmt.Sprintf("cell %d,%d holds %+q, want %+q", x, y, beside.text, texts[x])
			}
			if link := s.links[e.Link]; beside.link != link && mode != ColorMode16 || mode == ColorMode16 && beside.link != "" {
				return fmt.Sprintf("cell %d,%d is of link %q, want %q", x, y, beside.link, link)
			}
			if under := shownUnder(e, mode); want.Attrs&AttrUnderline != 0 && beside.under != under {
				return fmt.Sprintf("cell %d,%d is underlined in %+v, want %+v", x, y, beside.under, under)
			}
		}
	}
	return ""
}

// draws is what v shows of row in mode, its clusters as s names them, and the text of the
// cells a cluster fills, as far as v joins it
func (v *vt) draws(row []Cell, mode ColorMode, s source) (cells []Cell, texts []string) {
	cells, texts = shownRow(row, mode), make([]string, len(row))
	for x := 0; x < len(row); x++ {
		if row[x].Rune < ClusterFirst {
			continue
		}
		c, text, next := cells[x], []rune(s.clusters[row[x].Rune]), x+1
		marks := len(text) > 0 && !slices.ContainsFunc(text[1:], func(r rune) bool { return r == styled || !unicode.In(r, unicode.Mn, unicode.Me) })
		if c.Attrs &^= AttrWide; pairs(row, x) {
			next++
		}
		pair := next == x+2
		if !pair {
			text = slices.DeleteFunc(text, func(r rune) bool { return r == styled })
		}
		n := min(len(text), 1) // the runes v draws in its cell
		for n > 0 && n < len(text) && v.joined(string(text[:n]), text[n]) {
			n++
		}
		switch {
		case n == 0 || RuneWidth(text[0]) == 2 && !pair: // U+FFFD, and a blank
			c.Rune = utf8.RuneError
			if cells[x] = c; pair {
				c.Rune = ' '
				cells[x+1] = c
			}
		case next == len(row) && v.joins == joinsAll && !pair && n == len(text):
			c.Rune = text[0] // its marks went to the cell before
			cells[x] = c
		case next == len(row) && (n < len(text) || v.joins == joinsAll):
			for i := x; i < next; i++ {
				cells[i].Rune = own
			}
		default:
			// The last column's marks stay with a cluster of more than marks before it
			if c.Rune = text[0]; marks || v.joins != joinsAll || next+1 < len(row) {
				texts[x] = string(text[:n])
			}
			if cells[x] = c; !pair {
				break
			}
			switch cells[x+1].Rune = own; {
			case RuneWidth(text[0]) == 2 || v.joins == joinsAll && slices.Contains(text, styled):
				cells[x].Attrs |= AttrWide
				cells[x+1] = Cell{Fg: c.Fg, Bg: c.Bg, Attrs: c.Attrs | AttrSpacer}
			case n == len(text): // in one column, the other a blank in its style
				c.Rune = ' '
				cells[x+1] = c
			}
		}
		x = next - 1
	}
	return cells, texts
}

// shownUnder is e's underline's color as a terminal in mode shows it, zero for the text's
func shownUnder(e Extra, mode ColorMode) Extra {
	switch {
	case mode == ColorMode16 || mode == ColorModeNone:
	case e.Kind == UnderIndex:
		return Extra{Under: color.RGB{R: e.Under.R}, Kind: UnderIndex}
	case e.Kind == UnderRGB && mode == ColorMode256:
		return Extra{Under: color.RGB{R: color.RGBTo256(e.Under)}, Kind: UnderIndex}
	case e.Kind == UnderRGB:
		return Extra{Under: e.Under, Kind: UnderRGB}
	}
	return Extra{}
}
