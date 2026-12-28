# The page

What a program built on this module for js/wasm runs in. The Go half is
`page_js.go` in the root package; these are its scripts:

- `page.js` defines `TerminalPage`: it draws the program's frames on a canvas and
  reports keys, text, the pointer and its size back.
- `worker.js` is the program's thread, a Worker: it loads `wasm_exec.js`, runs the
  program and is the bridge between Go and the page.
- `index.html` and `page.css` are a minimal page that runs any program: a canvas
  filling the window, the hidden text field and, on a touch screen, a strip of keys.
- `extra.js` is optional: `TerminalExtra`, an add-on a page opts into, with which
  a mouse selects the screen's text and the copy keys and the browser's own menu
  copy it ([extra.js](#extrajs)).
- `frame.js` is optional: `TerminalFrame`, the frames of a page whose program is
  its own script, with no Go ([frame.js](#framejs)).

The scripts are the npm package `@lixenwraith/terminal-page` as they are, each
defining its global; `capi/js/build.sh` packs it at a release's version.

## Build a page

From a checkout of this module, `cmd/example-tui`'s page:

    GOOS=js GOARCH=wasm go build -o site/app.wasm ./cmd/example-tui
    install -m 0644 web/index.html web/page.css web/page.js web/worker.js \
        "$(go env GOROOT)/lib/wasm/wasm_exec.js" site/
    python3 -m http.server -d site

A program in a module of its own takes `web/`'s four from the module cache, at
the version it builds with, as the root README's
[In a browser](../README.md#in-a-browser) does. `wasm_exec.js` is the loader of
the Go that built the binary: copy it at each build, with `install -m 0644`,
since a toolchain Go fetched keeps its files read-only. Any static server does,
over HTTP: a `file:` page starts no Worker. `index.html` runs `app.wasm` at once
and shows a failure or the program's exit as text. A browser has no files, so
`cmd/example-tui` browses its own source there. To add `extra.js`, install it
with the others and load it after `page.js`, `<script src="extra.js"></script>`:
`index.html` passes `TerminalExtra()` whenever it is loaded.

A program needs nothing for this: `terminal.New()`'s Terminal opens the page at
`Init`. `OpenPage` and the `Page*` functions ([Browser](../README.md#browser) in
the root README) are for one that wants its own font, zoom or messages. A page of
one's own keeps `page.js` and `worker.js` as they are and writes its script
against what follows.

## TerminalPage.open(options)

Draws the screen at once, starts the download and returns the page object. A
document holds one page. `options`:

- `container`: the element the grid fills; the canvas is backed with its device
  pixels, and refitted whenever it resizes.
- `canvas`: the canvas in it, with no context yet. WebGL draws on it, a 2D context
  where there is none.
- `input`: a `textarea` in the container, focused but never seen: keys, composed
  text and pastes arrive through it. Style it as `page.css` does.
- `strip`: optional, the key strip, an element above the container. On a touch
  screen its `hidden` is cleared before the first fit. A `button` in it with
  `data-key` sends that key, a `KeyboardEvent.key` value, with `data-mods`
  (shift 1, alt 2, ctrl 4, meta 8), as a tap; its other buttons are the script's.
- `wasm`: the program's URL. `worker` and `exec`: `worker.js` and `wasm_exec.js`
  by default. Each is resolved against the document.
- `program`: in place of `wasm`, the program itself, a function of the page's own
  script. It takes each event the page would send Go ([The bridge](#the-bridge)),
  a `resize` and a `cell` first, once `open` has returned, and draws through the page
  object's `post`. No worker runs, and of the options that follow only `cell`,
  `font`, `extend` and `on` apply.
- `argv`: the program's `os.Args`, `['js']` by default.
- `kept`: `{name: text}`, what `PageKept(name)` returns, or a promise of it, which
  the start waits for and the download does not.
- `features`: the names `PageHas` answers true for: the program's own kinds this
  script handles.
- `hold`: true has the compiled program wait for `run()`.
- `cell`: a cell's height in CSS pixels, 16 by default; a cell is half as wide.
  The program's `PageConfig.Cell`, unless 0, replaces it.
- `font`: the CSS stack glyphs are drawn in, a list of monospace families by
  default. A program's own font (`PageConfig.Font`) goes ahead of it.
- `extend`: an add-on, `extra.js`'s `TerminalExtra(options)`; none by default.
  What passes between the two is internal to one version of `web/`.
- `on`: the callbacks, each optional.

### Callbacks

None runs before `open` has returned.

- `progress(received, total)`: bytes of the program downloaded; `total` is 0 when
  the server did not say.
- `compiling()`: downloaded, and the worker starts.
- `ready()`: compiled; with `hold` it now waits for `run()`.
- `frame(first)`: a frame came, before it is drawn; `first` is true once.
- `message(msg)`: a message of the program's own, `PagePost(kind, fields)`, as
  `{type: kind, ...fields}`; a `PageBytes` field is a `Uint8Array`.
- `keep(name, text)`: `PageKeep`: a document to keep and hand back in `kept`.
- `gesture()`: a key press, or a pointer's press or release, of the player's.
- `keyboard(up)`: the soft keyboard was asked for or dropped, by `setKeyboard`,
  `toggleKeyboard`, three taps on the bar, or the system dismissing it.
- `notice(text)`: a sentence that ends nothing: no WebGL, a font that did not load,
  a copy the browser refused.
- `exit(code, reason)`: the program exited and its worker is ended. `reason` is
  its crash line (`panic: ...`, `fatal error: ...`), else the last line it wrote to
  stderr, which may be empty.
- `failed(reason, stage)`: `reason` carries no final period. `stage` is
  - `wasm`: the browser has no WebAssembly;
  - `canvas`: the canvas gives no context;
  - `load`: the download, `wasm_exec.js` or the compile failed, or `kept`
    rejected; no worker is left;
  - `start`: the worker threw. The program may still run: `stop()` ends it.

### The page object

- `touch`: a touch-first screen (`pointer: coarse`), decided at load; also
  `TerminalPage.touch`, before `open`.
- `running`: a worker holds the program: from `compiling` until its exit, a
  `load` failure or `stop()`.
- `run()`: starts a held program.
- `send(event)`: an event to the program, as the page sends its own (below). A
  `type` terminal does not know goes to what `Page.Handle(type, fn)` registered.
- `post(msg)`: from a program of the page's own script, what a worker would post:
  `{type: 'frame', data}` with a frame `frame.js` encoded, answered `drawn` before
  it returns, and `cluster`, `pointer`, `font`, `zoom`, `title`, `copy`, `bell` and
  `exit` as Go posts them.
- `stop()`: ends the program's worker; no callback follows.
- `focus()`: focuses the field, so keys reach the program.
- `lost()`: lets go of every button and finger held, as the page does when its
  window loses focus.
- `fit()`: fits the grid again. The page does on its own when the container or
  the pixel ratio changes, on a zoom, and on a fullscreen change on a touch screen.
- `setHidden(hidden)`: true holds the page as hidden whatever the document is, so
  `PageHidden()` is true; false goes back to the document's state, and the
  program's next frame is whole.
- `setKeyboard(up)`, `toggleKeyboard()`: raise or drop the soft keyboard on a
  touch screen, called inside the tap that asks; nothing elsewhere.

`TerminalPage.mods(event)` is a DOM event's modifiers as the program takes them.

### What the page does itself

- Fits the grid to the whole cells the container holds and reports each change.
- Keys: a key the program takes is sent with its `code` and its release. Left to
  the browser: chords with Meta or Alt, Ctrl-Shift, F5, F11, F12, Shift-Insert,
  and a Ctrl chord a terminal has no byte for; asked for keys in full, the
  program takes all but Meta's chords, F5, F11, F12 and the paste chords.
  Composed text and a paste are one `text` each.
- Pointer: buttons, drags and the wheel at their cell while the program asked for
  the pointer, motion once a cell while it asked for motion. A finger is the left
  button, marked `touch`, and is sent with the pointer off too; Go then takes it
  on the bar's rows alone.
- Zoom: Ctrl and the wheel, a trackpad's pinch or two fingers move the cell within
  the program's range (4 to 40 in steps of 0.5 where it names none) and refit; the
  program gets a resize and, once the zoom holds still, the cell.
- Fingers: a second finger lets go of the first's press. Three taps on the bar
  (`PageConfig.BarRows`, at the grid's foot) toggle the soft keyboard.
- Soft keyboard: the grid keeps its size under it. The grid's last row is drawn
  again above the keyboard at twice its size, its left half filling the width, and
  the program learns the rows hidden (`Page.Covered`). This measures the visible
  height less the strip's, so the container must fill the window under the strip.
- Glyphs: each rune a frame brings is rasterized once in each style at the cell's
  device size, from the font stack, into a mask of slots, and again on a zoom or a
  new font. One the program drew itself (`PageConfig.Face`), which comes with the first
  frame to name it at a size, takes the slot as it is: by WebGL a cell is then
  `glyph.Raster`'s, pixel for pixel, and in 2D within 2 of 255. After a zoom the font
  stack shows it until that frame. A font with no bold or italic has the browser make them. A wide rune
  takes a slot a cell, and an emoji is drawn in shades of the cell's color. A rune
  the mask has no room for (the GPU's texture limit, 4096 px a side at most) draws
  as U+FFFD. A cluster is one string, joined as the font joins it, centered in its
  cell or its pair; named again, it is drawn again in the slots it has.
- Lines: an underline in each shape, in the text's color or its own, a strikethrough
  and the cursor's underline, bar and hollow block are drawn in code, on the pixels
  [`glyph`](../glyph/README.md#lines) has them on. A cell's blink is steady; a
  blinking cursor comes and goes in the program's frames.
- A title, a copy and a bell the program asks for (`Terminal.SetTitle`, `Copy`,
  `Bell`): the title is the document's, the copy goes to the browser's clipboard,
  which it allows a secure page soon after a key or a press, a refusal being a
  `notice`, and the bell is a short tone, one at a time, muted until the page has
  had a key or a press. There is no primary selection.
- A hidden document: the program is told, and every key and button held is let go.

## extra.js

`TerminalExtra(options)` is the add-on `open` takes as `extend`. A page without it
keeps every press, key and menu as above; with it:

- Selection: a mouse's drag selects the text from the cell pressed to the cell let
  go, with Alt the rectangle between them; a double click a word, ended by a space,
  a bracket, a quote, one of `,;:|`, or a line or block glyph; a triple click rows.
  Where the program takes the pointer only a press with Shift selects, and the
  program gets none of it.
- Copy: Ctrl+Insert and Ctrl+Shift+C copy the selection, as Cmd+C and the
  browser's own menus do: the hidden field holds its text, selected. A copy is
  what each cell draws, a wide rune once, a line a row, its trailing blanks
  dropped.
- Menu: a right press where a left one would select opens the browser's own menu,
  with Copy and Paste, over the field moved under it. The page prevents any other.
- A selection ends with a key for the program, a press of the program's, a click
  that selects nothing, and a frame or a fit that moves its cells. A frame that
  redraws cells under it keeps it, and a copy takes them as they are then.
- It is drawn as boxes over the canvas inverting what they cover. A page sets
  `--terminal-selection`, a color, and `--terminal-selection-blend`, a
  `mix-blend-mode`, on the container for another look.

`options.select` sets the selection, each field optional:

- `force`: the modifier whose press selects where the program takes the pointer,
  named as an event names it (`shiftKey`, `altKey`, `ctrlKey`, `metaKey`);
  `shiftKey` by default.
- `column`: the modifier that makes a drag a rectangle, `altKey` by default, null
  for none. Many Linux desktops move a window on Alt and a drag.
- `copyOnSelect`: true copies a selection as it is let go.

A finger selects nothing, and a selection reaches no further than the frame on
screen, which is all the page holds.

## frame.js

`TerminalFrame` makes the frames of a page that runs no Go, from cells its own
script fills:

- `encoder()` returns `{encode, sync}`. `encode(cells, cols, rows, extras)` reads
  `cols` by `rows` cells, a `Uint8Array` or an `ArrayBuffer`, and returns the
  [frame](#the-bridge) of the cells changed since its last call: every cell
  after a resize or `sync()`, `null` when none changed. The frame is valid until
  the next call.
- A cell is 12 bytes, as Go's `terminal.Cell` lays one out: the rune in 4,
  little-endian, the foreground in 3, the background in 3 and the attributes in
  2, `terminal.Attr`'s bits. Its colors are drawn as `terminal.CellColors` reads
  them: reverse, dim, a palette index and the terminal's own. A wide rune is two
  cells, the rune under `AttrWide` (0x2000) and 0 under `AttrSpacer` (0x4000).
- `extras`, which a frame may do without, is 8 bytes beside each cell, as Go's
  `terminal.Extra` lays one out: a link's number in 4, which the page ignores, then
  the underline's color in 3 and how it is read in 1: 1 as RGB, 2 with a palette
  index in the first, any other as the text's color.
- A rune from 0x110000 on is a cluster's number, in one cell or a pair, whose text
  `post({type: 'cluster', n, text})` names ahead of the frame.
- `cellRune(r)` is the code point a cell draws for `r`, as `terminal.CellRune`
  has it. Its tables and the palette are written from the Go package: `go test
  -run TestThePagesEncoderIsWrittenFromGo -update` rewrites them.

A program that draws one red `A`:

    const frames = TerminalFrame.encoder();
    const page = TerminalPage.open({ container, canvas, input, program(ev) {
        if (ev.type !== 'resize') return;
        const cells = new DataView(new ArrayBuffer(ev.cols * ev.rows * 12));
        cells.setUint32(0, 0x41, true);
        cells.setUint8(4, 0xff);
        page.post({ type: 'frame', data: frames.encode(cells.buffer, ev.cols, ev.rows) });
    } });

## The bridge

`worker.js` defines one global before the program runs, and Go defines none:

    globalThis.terminalPage = {
        grid: { cols, rows },   // the grid the page measured, kept current
        cell: { width, height },   // a cell in the screen's own pixels, kept current
        kept: { name: text },   // options.kept
        features: [ 'name' ],   // options.features
        hidden: false,          // the page is hidden
        frame(data, glyphs),    // Go to page: a frame, a Uint8Array, transferred, and the
                                // glyphs it is the first to name, another, or undefined
        post(kind, fields),     // Go to page: { type: kind, ...fields }; typed arrays are transferred
        event: null,            // set by Go: function(msg), the page's messages
    };

Go to page, through `post`: `cluster` `{n, text}`, the text a frame's cells that hold
the number `n` draw from the next frame on, `''` for none, `font` `{data}`, `zoom`
`{cell, least, most, step, bar}` (the first four each 0 for the page's own, `bar` the
bar's rows), `pointer`
`{enabled, motion}`, `keys` `{full}`, `keep` `{name, text}`, `title` `{text}`,
`copy` `{text}`, `bell` `{}`; any other kind is the program's own and reaches
`on.message`. The worker itself posts `ready`, `frame`, `exit` and `failed`: a
program names no kind so.

A frame is `terminal.RuneFrame`: little-endian 32-bit words `cols`, `rows`, `n`,
then `n` records of four: the cell's index, its rune or a cluster's number, foreground
and background as `0xRRGGBB`, the top byte of each the cell's attributes,
`terminal.Attr`'s low byte over the foreground and its high one over the background:

    over the foreground        over the background
    0x01  bold                 0x04  strikethrough
    0x04  italic               0x18  the shape, with an underline: 0x00 single,
    0x08  underline                  0x08 double, 0x10 curly, 0x18 dotted
    0x10  blink                0x20  the left half of a wide rune
    0x40  the cursor's         0x40  its right half
          underline
    0x80  the cursor's bar

0x40 and 0x80 over the foreground are together the cursor's hollow block. Reverse, dim
and a block cursor are in the colors, and any other bit is clear. A wide rune is two
records, the rune in both, and a cursor is over both but as a bar, which is over the
first. Behind the records, for each whose underline has a color of its own and in their
order, come two words: the cell's index and the color as `0xRRGGBB`; and behind those
`0xfffffffe` and the color of the cursor's line, in each frame it lies over in one that is
not its cell's foreground. Each frame is answered with `drawn`; Go sends the next after it.

The glyphs beside a frame, which a program of the page's own script may give too, in the
frame message's `glyphs`, are little-endian: the cell's width and height, a word each, then
for each glyph a word, its rune under 1 for bold and 2 for italic from bit 21 on, and a byte a
pixel, rows top first, 255 where the glyph covers all of it. Those of another size than the
page's cell are dropped, and it draws them with its fonts.

Page to Go, through `event` (what `send` posts):

- `drawn` `{}`, `fitted` `{}` (the answer to `zoom`, once the font is loaded and
  the grid fits), `sync` `{}` (the next frame whole), `blur` `{}`
- `resize` `{cols, rows}`, `covered` `{rows}`, `zoom` `{cell}`, and `cell` `{width,
  height}`, a cell in the screen's own pixels, after which Go sends its glyphs anew
- `key` `{key, mods, code?, repeat?}`: with `code` a held key, paired with its
  `keyup` `{code}`; without, a tap
- `text` `{text}`: one `EventPaste`
- `mouse` `{x, y, button, action, mods, touch?}`: `button` 0 none, 1 left,
  2 middle, 3 right, 4 wheel up, 5 wheel down, 6 back, 7 forward; `action`
  1 press, 2 release, 3 move, 4 drag
- any other `type`: the program's own, for `Page.Handle`

Go reads the numbers listed without a default: an event that lacks one ends the
program.

The page talks to the worker in four messages: `start` `{exec, bytes, argv, cols,
rows, cell, kept, features, hold}`, `run`, `event` `{event}` and `visibility` `{hidden}`.
