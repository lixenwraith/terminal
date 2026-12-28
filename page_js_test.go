//go:build js && wasm

package terminal

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"syscall/js"
	"testing"
	"time"
	"unicode"
	"unsafe"

	"github.com/lixenwraith/color"
)

// pageWorker defines the bridge as a page's worker does, over a page that answers
// a zoom as fitted at once, and returns it with the messages it is posted, the
// fields of each by name, as a Go map crosses with them in any order
func pageWorker(t *testing.T) (worker, posted js.Value) {
	worker = js.ValueOf(map[string]any{
		"grid": map[string]any{"cols": 100, "rows": 30}, "kept": map[string]any{"settings": "cell = 14"},
		"features": []any{"menu"}, "hidden": false,
	})
	posted = js.Global().Get("Array").New()
	frame := js.FuncOf(func(js.Value, []js.Value) any { return nil })
	object := js.Global().Get("Object")
	post := js.FuncOf(func(_ js.Value, args []js.Value) any {
		fields := object.Call("fromEntries", object.Call("entries", args[1]).Call("sort"))
		posted.Call("push", object.Call("assign", map[string]any{"type": args[0]}, fields))
		if event := worker.Get("event"); args[0].String() == "zoom" && event.Type() == js.TypeFunction {
			event.Invoke(map[string]any{"type": "fitted"})
		}
		return nil
	})
	worker.Set("frame", frame)
	worker.Set("post", post)
	js.Global().Set(jsPage, worker)
	t.Cleanup(func() {
		js.Global().Delete(jsPage)
		frame.Release()
		post.Release()
	})
	return worker, posted
}

// TestAPagesBarTakesATapWithThePointerOff: with the program taking no pointer, a
// finger's press on the bar's rows is taken with its release, as a phone's view
// takes it; one above them, a mouse's anywhere and a lone release are not.
func TestAPagesBarTakesATapWithThePointerOff(t *testing.T) {
	p := &Page{barRows: 2}
	p.setGrid(10, 4)
	at := func(y int, action MouseAction, touch bool) bool {
		return p.admit(Event{Type: EventMouse, MouseBtn: MouseBtnLeft, MouseAction: action, MouseY: y, Touch: touch})
	}
	if at(1, MouseActionPress, true) || at(1, MouseActionRelease, true) {
		t.Fatal("a finger above the bar was taken")
	}
	if at(3, MouseActionPress, false) {
		t.Fatal("a mouse press on the bar was taken")
	}
	if !at(2, MouseActionPress, true) || !at(0, MouseActionRelease, true) {
		t.Fatal("a finger on the bar was not taken with its release")
	}
}

// TestAProgramsOwnMessagesCrossThePagesBridge: a page opens on its worker's bridge
// with its font, then its zoom, and once that is fitted. From then a kind the page
// handles reaches it with its fields, bytes among them, a document it kept comes
// back by name and goes to be kept, and a kind of the program's own reaches what
// Handle named for it. With no worker nothing is had, kept or posted.
func TestAProgramsOwnMessagesCrossThePagesBridge(t *testing.T) {
	PagePost("menu", nil)
	if PageHas("menu") || PageKept("settings") != nil || PageHidden() {
		t.Fatal("a page with no worker")
	}
	worker, posted := pageWorker(t)
	if !PageHas("menu") || PageHas("audio") {
		t.Fatal("the page handles other kinds than its worker lists")
	}
	if string(PageKept("settings")) != "cell = 14" || PageKept("places") != nil {
		t.Fatalf("kept %q and %q", PageKept("settings"), PageKept("places"))
	}

	start := time.Now()
	p, err := OpenPage(PageConfig{BarRows: 2, Cell: 14, CellLeast: 8, CellMost: 32, CellStep: 2, Font: []byte{1, 2, 3}})
	if err != nil || time.Since(start) >= fitWait {
		t.Fatalf("OpenPage: %v, after %v", err, time.Since(start))
	}
	if cols, rows := p.Size(); cols != 100 || rows != 30 {
		t.Fatalf("the page opened at %dx%d, its worker's grid being 100x30", cols, rows)
	}
	PagePost("menu", map[string]any{"json": "[]"})
	PagePost("audio", map[string]any{"data": PageBytes([]byte{0, 0, 1, 0})})
	PageKeep("settings", []byte("cell = 16"))
	const want = `[{"type":"font","data":{"0":1,"1":2,"2":3}},` +
		`{"type":"zoom","bar":2,"cell":14,"least":8,"most":32,"step":2},` +
		`{"type":"menu","json":"[]"},{"type":"audio","data":{"0":0,"1":0,"2":1,"3":0}},` +
		`{"type":"keep","name":"settings","text":"cell = 16"}]`
	if got := js.Global().Get("JSON").Call("stringify", posted).String(); got != want {
		t.Fatalf("the page was posted\n%s, want\n%s", got, want)
	}

	var away []bool
	p.Handle("away", func(msg js.Value) { away = append(away, msg.Get("away").Truthy()) })
	for _, msg := range []map[string]any{{"type": "away", "away": true}, {"type": "unheard"}, {"type": "away", "away": false}} {
		worker.Get("event").Invoke(msg)
	}
	if !slices.Equal(away, []bool{true, false}) {
		t.Fatalf("away crossed as %v", away)
	}
}

// What a Terminal over the page finds on it by assertion
var _ interface {
	Host
	FlushExtras([]Cell, [][]Extra, int, int)
	SetCluster(rune, string)
	SetCursor(Cursor)
	SetTitle(string)
	Copy(Selection, string) bool
	Bell()
} = (*Page)(nil)

// TestATerminalAsksItsPageForATitleACopyAndABell: each crosses to the page as a
// message of terminal's own, but a copy to the primary selection, which no browser has,
// and so does a cluster's text, ahead of the frame that holds its number
func TestATerminalAsksItsPageForATitleACopyAndABell(t *testing.T) {
	worker, posted := pageWorker(t)
	term := New()
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	opened := posted.Length()
	term.SetTitle("notes\x07")
	if term.Copy(SelectionPrimary, "no") || !term.Copy(SelectionClipboard, "yes") {
		t.Error("want a copy to the clipboard to go, and none to a primary selection")
	}
	term.Bell()
	term.SetCluster(ClusterFirst+1, "e\u0301\x07")
	term.SetCluster(ClusterFirst+1, "e\u0301") // the page has it
	worker.Set("frame", js.Global().Call("eval", `(function(posted) { return function(data) {
		posted.push({ type: 'frame', rune: new Uint32Array(data.buffer)[4], under: new Uint32Array(data.buffer)[8] });
	}; })`).Invoke(posted))
	term.FlushExtras([]Cell{{Rune: ClusterFirst + 1, Attrs: AttrUnderline}}, [][]Extra{{{Under: color.RGB{R: 1, G: 2, B: 3}, Kind: UnderRGB}}}, 1, 1)
	const want = `[{"type":"title","text":"notes"},{"type":"copy","text":"yes"},{"type":"bell"},` +
		`{"type":"cluster","n":1114113,"text":"` + "e\u0301" + `"},{"type":"frame","rune":1114113,"under":66051}]`
	if got := js.Global().Get("JSON").Call("stringify", posted.Call("slice", opened)).String(); got != want {
		t.Fatalf("the page was posted\n%s, want\n%s", got, want)
	}
}

// letters is a face of letters alone, each byte of one its rune, and counts what it is asked for
type letters map[string]int

func (f letters) Cover(r rune, attrs Attr, width, height int) []byte {
	f[fmt.Sprintf("%c%d %dx%d", r, attrs&(AttrBold|AttrItalic), width, height)]++
	if r < 'a' {
		return nil
	}
	return bytes.Repeat([]byte{byte(r)}, width*height)
}

// TestAPageIsHandedTheGlyphsItsFramesBring: with a frame go the glyphs of a face's it is the
// first to name, by rune and style at the page's own cell, asked for once; none for a rune the
// face has not, a blank, a wide one or a cluster. A page whose cell changed is handed the frame
// whole again, with its glyphs at that size.
func TestAPageIsHandedTheGlyphsItsFramesBring(t *testing.T) {
	worker, _ := pageWorker(t)
	worker.Set("cell", map[string]any{"width": 2, "height": 4})
	var got []string
	frame := js.FuncOf(func(_ js.Value, args []js.Value) any {
		said := fmt.Sprint(js.Global().Get("Uint32Array").New(args[0].Get("buffer"), 0, 3).Index(2).Int(), " cells")
		if len(args) > 1 {
			b := make([]byte, args[1].Length())
			js.CopyBytesToGo(b, args[1])
			word := func(i int) int { return int(binary.LittleEndian.Uint32(b[i:])) }
			size := word(0) * word(4)
			said += fmt.Sprintf(" %dx%d", word(0), word(4))
			for at := 8; at < len(b); at += 4 + size {
				if r := word(at); bytes.Count(b[at+4:][:size], []byte{byte(r)}) != size {
					t.Errorf("the glyph of %#x is %x", r, b[at+4:][:size])
				}
				said += fmt.Sprintf(" %c%d", word(at)&0x1fffff, word(at)>>21)
			}
		}
		got = append(got, said)
		return nil
	})
	defer frame.Release()
	worker.Set("frame", frame)
	face := letters{}
	p, err := OpenPage(PageConfig{Face: face})
	if err != nil {
		t.Fatal(err)
	}
	event := func(msg map[string]any) { worker.Get("event").Invoke(msg) }
	cells := []Cell{{Rune: 'a'}, {Rune: 'b', Attrs: AttrBold}, {Rune: 'a', Attrs: AttrItalic}, {Rune: 'a'}, {Rune: ' '}, {Rune: 'Z'},
		{Rune: '一', Attrs: AttrWide}, {Attrs: AttrSpacer}, {Rune: ClusterFirst}}
	p.Flush(cells, len(cells), 1)
	event(map[string]any{"type": "drawn"})
	cells[0].Rune, cells[3].Rune = 'b', 'c'
	p.Flush(cells, len(cells), 1)
	event(map[string]any{"type": "drawn"})
	event(map[string]any{"type": "cell", "width": 3, "height": 6})
	event(map[string]any{"type": "drawn"})
	cells[0].Rune = 'c'
	p.Flush(cells, len(cells), 1)
	want := []string{"9 cells 2x4 a0 b1 a2", "2 cells 2x4 b0 c0", "9 cells 3x6 b0 b1 a2 c0", "1 cells"}
	if !slices.Equal(got, want) {
		t.Errorf("the page was handed\n%q, want\n%q", got, want)
	}
	for asked, n := range face {
		if n != 1 {
			t.Errorf("the face was asked for %s %d times", asked, n)
		}
	}
}

// TestNewsInitOpensThePageAndFailsWhereNoneIs: New's Terminal is the page, which
// Init opens: under Node, where no worker defines the bridge, Init says so and Fini
// has nothing to end. Until a page opens it is the page's grid, 80x24 with none, in
// truecolor whatever color mode was asked, and draws nothing, as a tty's before Init.
func TestNewsInitOpensThePageAndFailsWhereNoneIs(t *testing.T) {
	term := New(ColorMode256)
	if err := term.Init(); err == nil {
		t.Fatal("Init opened a page where none is")
	}
	if cols, rows := term.Size(); cols != 80 || rows != 24 || term.ColorMode() != ColorModeTrueColor {
		t.Fatalf("with no page the grid is %dx%d in %v", cols, rows, term.ColorMode())
	}
	term.Flush(make([]Cell, 80*24), 80, 24)
	term.Fini()

	_, posted := pageWorker(t)
	if cols, rows := term.Size(); cols != 100 || rows != 30 || posted.Length() != 0 {
		t.Fatalf("before Init the grid is %dx%d, with %d messages posted", cols, rows, posted.Length())
	}
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	if cols, rows := term.Size(); cols != 100 || rows != 30 || term.ColorMode() != ColorModeTrueColor {
		t.Fatalf("the page is %dx%d in %v", cols, rows, term.ColorMode())
	}
}

// TestThePagesEncoderEncodesAsGoDoes: web/frame.js, the encoder of a page that
// runs no Go, draws each code point as CellRune does and gives the frames Frames
// does, attributes, pairs, clusters' numbers and a plane's colors among them: every
// cell at first and after a sync, then the cells changed, and none where nothing did.
func TestThePagesEncoderEncodesAsGoDoes(t *testing.T) {
	src, err := os.ReadFile("web/frame.js")
	if err != nil {
		t.Fatal(err)
	}
	js.Global().Call("eval", string(src))
	frame := js.Global().Get("TerminalFrame")
	t.Cleanup(func() { js.Global().Delete("TerminalFrame") })
	array := func(b []byte) js.Value {
		a := js.Global().Get("Uint8Array").New(len(b))
		js.CopyBytesToJS(a, b)
		return a
	}

	drawn := make([]byte, 4*(unicode.MaxRune+2)) // and a cluster's number
	for r := rune(0); r <= unicode.MaxRune+1; r++ {
		binary.LittleEndian.PutUint32(drawn[4*r:], uint32(CellRune(r)))
	}
	differs := js.Global().Call("eval", `(function(frame, drawn) {
		const want = new Uint32Array(drawn.buffer);
		for (let r = 0; r < want.length; r++) if (frame.cellRune(r) !== want[r]) return r;
		return frame.cellRune(0xffffffff) === 0x20 ? -1 : 0xffffffff;
	})`)
	if r := differs.Invoke(frame, array(drawn)).Int(); r >= 0 {
		t.Fatalf("the page draws %U as %U, a cell as %U", r, frame.Call("cellRune", r).Int(), CellRune(rune(r)))
	}

	const cols, rows = 9, 5
	rng := rand.New(rand.NewPCG(1, 2))
	runes := []rune{'a', 'é', '─', ' ', 0, 0x301, '一', 0x1f600, 0x1b, 0xd800, -1, ClusterFirst + 7}
	mutate := func(cells []Cell, n int) {
		for range n {
			v, i := rng.Uint64(), rng.IntN(len(cells))
			cells[i] = Cell{Rune: runes[rng.IntN(len(runes))],
				Fg: color.RGB{R: uint8(v), G: uint8(v >> 8), B: uint8(v >> 16)},
				Bg: color.RGB{R: uint8(v >> 24), G: uint8(v >> 32), B: uint8(v >> 40)}, Attrs: Attr(v>>48) &^ (1 << 15)}
			if v>>63 != 0 && i+1 < len(cells) { // a pair, or one the end of a row cuts
				cells[i].Rune, cells[i].Attrs = []rune{'一', ClusterFirst}[i%2], cells[i].Attrs&^AttrSpacer|AttrWide
				cells[i+1].Rune, cells[i+1].Attrs = 0, cells[i+1].Attrs|AttrSpacer
			}
		}
	}
	enc, frames := frame.Call("encoder"), NewFrames(nil)
	take := func(cells []Cell, extras []Extra) []byte {
		raw := unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(cells))), len(cells)*int(unsafe.Sizeof(Cell{})))
		beside := js.Undefined()
		if extras != nil {
			beside = array(unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(extras))), len(extras)*int(unsafe.Sizeof(Extra{}))))
		}
		got := enc.Call("encode", array(raw), cols, rows, beside)
		if got.IsNull() {
			return nil
		}
		out := make([]byte, got.Get("byteLength").Int())
		js.CopyBytesToGo(out, got)
		return out
	}
	next, beside := make([]Cell, cols*rows), make([]Extra, cols*rows)
	for round := range 60 {
		mutate(next, round%24)
		for range round % 5 {
			beside[rng.IntN(len(beside))] = Extra{Link: 9, Under: color.RGB{R: uint8(rng.IntN(3)), B: 7}, Kind: uint8(rng.IntN(4))}
		}
		if round == 12 {
			enc.Call("sync")
			frames.Sync()
		}
		extras, plane := beside, slices.Collect(slices.Chunk(beside, cols))
		if round%9 < 3 { // a frame with none, its first and one after another's among them
			extras, plane = nil, nil
		}
		frames.FlushExtras(next, plane, cols, rows)
		want := frames.Take()
		if got := take(next, extras); !bytes.Equal(got, want) {
			t.Fatalf("round %d: the page encodes\n%x, Go\n%x", round, got, want)
		}
		frames.FlushExtras(next, plane, cols, rows)
		if got := take(next, extras); got != nil || frames.Take() != nil {
			t.Fatalf("round %d: the same frame again is one, on the page %x", round, got)
		}
	}
}

// scriptedPage is a page with no browser under it, what page.js touches of one standing
// still. A program of its own script draws through frame.js "Hi" on a background, its i
// bold and struck through, a wide rune in italic, the H under the cursor's bar and its
// underline, and a cluster in a pair and in a column, underlined in a color, named again
// ahead of another frame. It draws the H and a bold A itself, and asks for a title and a copy
// and answers what came of it
const scriptedPage = `(async function() {
	const noop = function() {}, painted = [], glyphs = [], tinted = [];
	function context() {
		return new Proxy({}, {
			get(t, k) {
				if (k === 'measureText') return () => ({ width: 8, fontBoundingBoxAscent: 12, fontBoundingBoxDescent: 4 });
				if (k === 'getImageData') return () => ({ data: [] });
				if (k === 'createImageData') return (w, h) => ({ data: new Uint8ClampedArray(4 * w * h) });
				if (k === 'putImageData') return (image, x) => image.data.length && glyphs.push(['given', image.data[3], image.data[7], x].join(' '));
				if (k === 'fillRect') return (x, y, w, h) => painted.push([t.fillStyle, x, y, w, h].join(' '));
				if (k === 'drawImage') return (...a) => a.length === 9 && tinted.push(a[1] / 8);
				if (k === 'fillText') return (text, x) => glyphs.push([text, ...t.font.match(/bold|italic/g) || [], x].join(' '));
				return k in t ? t[k] : noop;
			},
			set(t, k, v) { t[k] = v; return true; },
		});
	}
	function element(w, h) {
		let ctx;
		return { clientWidth: w, clientHeight: h, addEventListener: noop, setAttribute: noop, focus: noop,
			getBoundingClientRect: () => ({ left: 0, top: 0 }), getContext: kind => kind === '2d' ? ctx ||= context() : null };
	}
	const had = ['window', 'matchMedia', 'devicePixelRatio', 'addEventListener', 'ResizeObserver', 'document', 'navigator']
		.map(name => [name, Object.getOwnPropertyDescriptor(globalThis, name)]);
	Object.assign(globalThis, { window: globalThis, devicePixelRatio: 1, addEventListener: noop,
		matchMedia: () => ({ matches: false, addEventListener: noop, removeEventListener: noop }),
		ResizeObserver: function() { this.observe = noop; },
		document: { createElement: () => element(0, 0), addEventListener: noop, documentElement: element(640, 384) } });
	const copied = [], notices = [];
	Object.defineProperty(globalThis, 'navigator', { configurable: true, value: {
		clipboard: { writeText: async text => { if (copied.push(text) > 1) throw new Error('Refused'); } } } });
	try {
		PAGE; FRAME;
		const events = [];
		let surface;
		const page = TerminalPage.open({ container: element(640, 384), canvas: element(640, 384), input: element(0, 0),
			program: ev => events.push(ev), extend: s => { surface = s; return { frame: noop, fit: noop }; },
			on: { notice: text => notices.push(text) } });
		await null;
		const { cols, rows } = events[0], cells = new DataView(new ArrayBuffer(cols * rows * 12));
		for (const [i, [rune, attrs]] of [[0x48, 0], [0x69, 0x401], [0x4e00, 0x2004], [0, 0x4004]].entries()) {
			cells.setUint32((cols + 2 + i) * 12, rune, true);
			cells.setUint8((cols + 2 + i) * 12 + 7, 0x10);
			cells.setUint16((cols + 2 + i) * 12 + 10, attrs, true);
		}
		const encoder = TerminalFrame.encoder();
		page.post({ type: 'frame', data: encoder.encode(cells.buffer, cols, rows) });
		const answer = { events: events.slice(), running: page.running, text: [2, 3, 4, 5].map(i => surface.text(cols + i)),
			again: encoder.encode(cells.buffer, cols, rows), painted: painted.filter(p => p.startsWith('rgb(16,0,0)')),
			glyphs: glyphs.slice(), cursor: [] };
		for (const [line, half, ...ink] of [[0x80, 0], [0x40, 0], [0xc0, 0], [0xc0, 0x20, 0xfffffffd, 7, 0xfffffffe, 0x40506], [0xc0, 0x40]]) {
			tinted.length = painted.length = 0;
			page.post({ type: 'frame', data: new Uint8Array(Uint32Array.of(cols, rows, 1, cols + 2, 0x48, line << 24, half << 24, ...ink).buffer) });
			answer.cursor.push([...tinted, painted.findLast(p => p.startsWith('rgb')).split(' ')[0]].join(' '));
		}
		glyphs.length = 0;
		for (const width of [9, 8]) { // the H and a bold A drawn by the program, first at a cell the page has not
			const given = new DataView(new ArrayBuffer(8 + 2 * (4 + width * 16)));
			given.setUint32(0, width, true);
			given.setUint32(4, 16, true);
			for (const [i, key] of [0x48, 0x200041].entries()) {
				given.setUint32(8 + i * (4 + width * 16), key, true);
				given.setUint8(8 + i * (4 + width * 16) + 4, 200 + i);
			}
			page.post({ type: 'frame', glyphs: new Uint8Array(given.buffer),
				data: new Uint8Array(Uint32Array.of(cols, rows, 1, cols + 7, 0x41, 1 << 24, 0).buffer) });
		}
		answer.given = glyphs.slice();
		const extras = new DataView(new ArrayBuffer(cols * rows * 8)), n = 0x110000;
		for (const [i, attrs] of [0x2000, 0x4000, 0x8].entries()) {
			cells.setUint32(i * 12, i === 1 ? 0 : n, true);
			cells.setUint16(i * 12 + 10, attrs, true);
		}
		for (const [i, v] of [1, 2, 3, 1].entries()) extras.setUint8(2 * 8 + 4 + i, v);
		answer.clusters = ['\u2764\ufe0f', 'e\u0301'].map((text, i) => {
			glyphs.length = painted.length = 0;
			page.post({ type: 'cluster', n: n, text: text });
			cells.setUint8(3 * 12, 0x41 + i);
			page.post({ type: 'frame', data: encoder.encode(cells.buffer, cols, rows, extras.buffer) });
			return { drawn: glyphs.slice(), text: [0, 1, 2].map(i => surface.text(i)), own: painted.filter(p => p.startsWith('rgb(1,2,3)')) };
		});
		page.post({ type: 'title', text: 'notes' });
		for (const text of ['taken', 'refused']) page.post({ type: 'copy', text: text });
		page.post({ type: 'bell' }); // no sound to be had here, and no harm
		await new Promise(resolve => setTimeout(resolve));
		return JSON.stringify(Object.assign(answer, { title: document.title, copied: copied, notices: notices.slice(1) }));
	} finally {
		for (const [name, was] of had) was ? Object.defineProperty(globalThis, name, was) : delete globalThis[name];
		delete globalThis.TerminalPage;
		delete globalThis.TerminalFrame;
	}
})()`

// TestAPageDrawsTheFramesItsOwnScriptEncodes: a page opened with a program of its
// own script and no Go tells it the grid once open has returned, and draws and answers
// the frame frame.js encoded: a style in its font, a wide rune's halves in two slots,
// the cursor's lines over the cell a record marks, a pair's halves around its own, in the color
// behind the records where one is, past one it does not know. A glyph the program drew is that in its
// slot, had it one or not, and one of another cell is not taken. It takes a title and a copy,
// a refused one a notice.
func TestAPageDrawsTheFramesItsOwnScriptEncodes(t *testing.T) {
	src := scriptedPage
	for mark, file := range map[string]string{"PAGE;": "web/page.js", "FRAME;": "web/frame.js"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src = strings.Replace(src, mark, string(b), 1)
	}
	done := make(chan string, 1)
	settle := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if args[0].Type() != js.TypeString {
			args[0] = js.Global().Call("String", args[0])
		}
		done <- args[0].String()
		return nil
	})
	defer settle.Release()
	js.Global().Call("eval", src).Call("then", settle, settle)
	// The mask's slots are 8 pixels wide: U+FFFD, the ten lines, then the glyphs as they came
	want := strings.NewReplacer("+fe0f", "\ufe0f", "+0301", "\u0301").Replace(`{"events":[{"type":"resize","cols":80,"rows":24},{"type":"cell","width":8,"height":16},{"type":"drawn"}],"running":true,"text":["H","i","一",""],` +
		`"again":null,"painted":["rgb(16,0,0) 16 16 8 16","rgb(16,0,0) 24 16 8 16","rgb(16,0,0) 32 16 8 16","rgb(16,0,0) 40 16 8 16"],` +
		`"glyphs":["� 0","H 88","i bold 96","一 italic 108","一 italic 108"],"cursor":["11 7 rgb(0,0,0)","11 6 rgb(0,0,0)","11 8 rgb(0,0,0)","15 9 rgb(4,5,6)","16 10 rgb(0,0,0)"],` +
		`"given":["A bold 136","given 200 0 88","given 201 0 136"],` +
		`"clusters":[{"drawn":["❤+fe0f 148","❤+fe0f 148","❤ 160","A 168"],"text":["❤+fe0f","","❤+fe0f"],"own":["rgb(1,2,3) 0 0 8 16"]},` +
		`{"drawn":["e+0301 160","e+0301 148","e+0301 148","B 176"],"text":["e+0301","","e+0301"],"own":["rgb(1,2,3) 0 0 8 16"]}],` +
		`"title":"notes","copied":["taken","refused"],"notices":["Not copied: Refused."]}`)
	if got := <-done; got != want {
		t.Fatalf("the page answered\n%s, want\n%s", got, want)
	}
}
