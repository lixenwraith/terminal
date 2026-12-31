# tui

Immediate-mode widget toolkit on top of the `terminal` cell buffer. No retained
widget tree, no framework loop: the application owns a `[]terminal.Cell` buffer
and all state; `tui` provides regions, layout math, render functions, and
plain-struct state helpers. Every frame is a full logical redraw — the
`terminal` diff layer keeps actual output minimal.

## Core concept: Region

A `Region` is a bounds-checked rectangular view over a cell slice. All drawing
goes through regions; coordinates are region-relative. Sub-regions nest and
clip to parent bounds, so widgets cannot draw outside their allotted area.

```go
w, h := term.Size()
cells := make([]terminal.Cell, w*h)
root := tui.NewRegion(cells, w, 0, 0, w, h)

panel := root.Sub(2, 1, 40, 10) // clipped view
inner := panel.Inset(1)         // shrink 1 cell on all sides
```

Out-of-bounds writes are silently dropped — no bounds management needed in
widget code.

## Quick start

```go
term := terminal.New()
term.Init()
defer term.Fini()

w, h := term.Size()
cells := make([]terminal.Cell, w*h)

list := tui.NewScrollState(len(items), h-2)
list.Selection = 0
th := tui.ThemeFor(term.ColorMode()) // true color, the ANSI 16 or none

for {
    root := tui.NewRegion(cells, w, 0, 0, w, h)
    content := root.Pane(tui.PaneOpts{Title: "files", Focused: true, Theme: th})
    content.List(buildItems(items), list.Selection, list.Offset, tui.ListOpts{Theme: th})
    content.ScrollBar(content.W-1, list.Offset, list.Visible, list.Total,
        tui.ScrollBarOpts{Theme: th})

    term.Flush(cells, w, h)

    ev := term.PollEvent()
    switch ev.Type {
    case terminal.EventKey:
        switch ev.Key {
        case terminal.KeyUp:
            list.SelectPrev()
        case terminal.KeyDown:
            list.SelectNext()
        case terminal.KeyEscape:
            return
        }
    case terminal.EventResize:
        w, h = ev.Width, ev.Height
        cells = make([]terminal.Cell, w*h)
        list.SetVisible(h - 2)
    case terminal.EventClosed: // a window's close button
        return
    }
}
```

## Layout

```go
cols := tui.SplitH(root, 0.3, 0.7)          // ratio split, normalized
rows := tui.SplitV(cols[1], 0.5, 0.5)
side, main := tui.Dock(root, tui.SideLeft, 24) // a panel of fixed width, and the rest
bar, rest := tui.Dock(main, tui.SideBottom, 1) // any of the four sides
dlg := tui.Center(root, 50, 12)             // centered sub-region
```

The last ratio segment absorbs rounding remainder — no gaps.

## Text and style

```go
r.Text(x, y, "label", fg, bg, terminal.AttrNone)
r.TextCenter(y, "title", fg, bg, terminal.AttrBold)
r.TextRight(y, "hint", fg, bg, terminal.AttrDim)
lines := r.TextBlock(x, y, longText, fg, bg, attr) // word-wrapped, returns line count
r.TextStyled(x, y, s, tui.Style{Fg: fg, Bg: bg, Attr: attr})
x = r.Spans(x, y, []tui.Span{{Text: "4.1", Style: num}, {Text: "K", Style: unit}}) // each its own style
r.TextFit(x, y, 12, name, tui.AlignLeft, st) // in 12 columns, cut with '…' where longer
r.Number(0, y, 4, line, st)                  // right-aligned in 4 columns
r.CellStyled(x, y, '▸', st)
```

A run of cells is clipped to the region once and written as a slice, and no
draw builds a string: `TextFit` and `Number` stand in for `Truncate`,
`PadLeft` or `strconv` on every frame.

String utilities operate on rune counts: `RuneLen`, `Truncate` /
`TruncateLeft` / `TruncateMiddle` (ellipsis variants), `PadLeft` / `PadRight` /
`PadCenter`, `WrapText` (at line breaks and spaces; a path or key longer than
the line breaks after `.`, `,`, `:`, `/`, `[` or `]`) and `WrapCount`, the
lines it makes without making them.

`Style{Fg, Bg, Attr}` bundles cell appearance. Its background is one of
three. None, the zero `Bg`, keeps the cell's: `Transparent()` says so of any
style, and is set where the zero `Style` is not. A color is drawn as it
reads, black among them once `Opaque()` says so. The terminal's own is
`terminal.AttrBgDefault`. A zero `Fg` is unset in the same way, and black
once `Inked()` says so. `ANSI(i, attr)` and `OnANSI(i)` name one of the
ANSI 16 in the terminal's shade of it, and `s.On(surface)` is `s` drawn on a
surface. `FillStyle` follows the same rule, and `Fill` writes its color as it
reads. The zero `Style` is unset: a widget draws its theme's role in its
place.

## Widgets

Widgets are stateless render functions (mostly `Region` methods). Application
state lives in plain structs passed by pointer. Available renderers:

boxes and lines (`Box`, `BoxFilled`, `HLine`, `VLine`, `Divider` — single,
double, rounded, heavy, dashed and ASCII line types), `Pane`, `List`,
`Table`, `Tree`, `TabBar`, `StatusBar`, `KeyValue` / `KeyValueWrap`,
`Progress` / `ProgressV` / `Gauge` / `Spinner`, `ProgressOverlay`,
`Sparkline` / `SparklineV`, `TextField`, `Editor`, `Button`, `Modal` /
`ConfirmDialog` / `AlertDialog`, `Toast`, `ScrollBar` / `ScrollIndicator`,
masonry layout.

Representative patterns below; remaining widgets follow the same
opts-struct + state-struct shape — read the source for full options. Every
widget draws from a `Theme`: the `Theme` field of its options, or its last
argument. A zero value asks for nothing: the zero `LineType` is `LineNone`,
which draws no line or, where a widget is always framed, the theme's; the
zero `CheckState` is `CheckHidden`, no box.

### Theme and form controls

A `Theme` is one `Style` per role plus the `Glyphs` widgets draw. The inks
are foregrounds drawn on whatever is beneath: `Text` (its `Bg` is the
panel's), `Muted`, `Accent`, `Disabled`, `Error`, `Success`, `Warning`,
`Border`, `Focus`, `Thumb` and `Track`. The surfaces are backgrounds:
`Selected`, `Idle` (the cursor row of a list out of focus), `Input`,
`Raised` (modals, dialogs, toasts, overlays) and `Bar`. `Cursor`, `Button`,
`ButtonFocus`, `ButtonOff` (a button that cannot be pressed) and `Shadow` are
whole styles. A widget takes its colors from the theme alone, so one drawn
differently is given a copy with the role changed.

A theme of one's own is a `Theme` value, built whole or from a copy of
another. A role left unset draws as the role nearest it, in the end as
`Text`'s foreground under an attribute the way `MonoTheme` draws, so a
theme that sets `Text` alone reads whole and each role it names refines it.
The zero `Theme` is `DefaultTheme`, and `Full()` is a theme with all of that
filled in, for an application that draws in its roles.

```go
paper := tui.Theme{Text: tui.Style{Fg: ink, Bg: white}} // whole as it is
paper.Accent = tui.Style{Fg: blue, Attr: terminal.AttrBold}
paper.Selected = tui.Style{Bg: wash}
tui.AddTheme("paper", paper) // found by name beside the package's own
```

An ink is chosen against the panel. A surface that names no foreground, or
keeps `Text`'s, takes the inks as they are. A background under another
foreground is a pair chosen together, black on gray for a bar, and
everything on it draws in that foreground: an ink keeps its styles, and
`Muted` and `Disabled` are dimmed. `th.On(surface)` is the body text on a
surface, `th.Ink(role, surface)` a role on it and `th.Faint(role, surface)`
a lesser one, for an application that draws its own widgets by the same
rule; `r.Shadow(box, th.Shadow)` shades the cells a box floats over.

A role's `Attr` may carry color bits, a palette index or the terminal's own
color, so an application builds one theme per color tier and every widget
draws alike in each: `DefaultTheme` is dark true color, `Theme16` uses the
ANSI 16 on the terminal's own background, `MonoTheme` uses attributes
alone, and `ThemeFor(term.ColorMode())` picks among them. No role of `Theme16`
is one that a text console may show in black, so `Muted` and `Disabled` are the
text's own color there. `Themes()` ranges
over the named ones, `ThemeNamed` finds one and `AddTheme` adds an
application's own. A selection always changes a glyph (a radio mark, a
pointer, the focus mark), so it reads without color. A reverse-video surface
with no color of its own (`Theme16`, `MonoTheme`) keeps the terminal's own
foreground in every cell drawn on it, so the cursor row is one bar.
`GlyphsUnicode`, `GlyphsCP437` (text consoles) and `GlyphsASCII` (outside
UTF-8) are the glyph sets: the marks, the cut and scroll marks, a scroll
bar's and a progress bar's runes, a toast's icons, the spinner, and
`Glyphs.Line`, the line type of frames, rules and wires. A set of one's own
starts from a copy of one of these.

```go
th := tui.DefaultTheme
root.FillStyle(th.Text) // the panel the controls draw on

value, rows := form.Field(y, 10, tui.Field{Label: "port", Required: true,
    Help: "TCP port to listen on", Error: portErr}, focus.Index == 0, th)
value.TextInput(port, "8080", focus.Index == 0, th) // the default as placeholder
y += rows

value, rows = form.Field(y, 10, tui.Field{Label: "format"}, focus.Index == 1, th)
value.Radio(0, 0, []string{"raw", "txt", "json"}, format, th) // ○ raw  ● txt  ○ json
y += rows

form.Group(y, "tls", "on, pinned", tlsOpen, focus.Index == 2, th)
```

- `Focus` is the focus ring: `HandleKey` moves it on Tab and Shift+Tab.
- `Field` draws the focus mark, the label, the required mark, and the error,
  or the help while focused, wrapped, and returns the region for the value.
  The label leaves the value at least half the row; label width 0 stacks the
  label above the value, for narrow screens.
- `TextInput` draws a `TextFieldState`, its placeholder muted while empty,
  scrolled to the cursor with a muted `…` where text is out of view.
  `TextFieldState.Accept` filters typed and pasted runes (`AcceptInteger`,
  `AcceptNumber`); `Paste` inserts an `EventPaste`'s text with line breaks
  as spaces and control characters dropped.
- `Radio` draws radio buttons in a row, the chosen one marked; too wide, it
  shows the chosen one and its neighbors. `StepChoice` moves it on Left and
  Right.
- `Toggle` draws an on/off switch.
- `Group` draws a foldable group's header, and its summary while folded.
- `OptionListState` and `OptionList` filter options by what is typed,
  matching name or hint regardless of case. Hints sit beside the names, or,
  narrow, the cursor's hint wraps below them; `Rows(w)` is the height to
  size a dialog by. With `Menu` there is no filter and `Pick` finds an
  option by its `Key`, shown before its name.
- `Frame` fills a region, borders it with its title, and returns the inside;
  sized with `Center` to what it holds, a dialog ends on its last line.
- `Rule` draws a line with a title and a hint, dropping the hint first.
- `Wires` lay lines on a grid by the arms that meet in each cell (`H`, `V`),
  and `DrawWires` draws every junction, tee and crossing joined.

### Scrollable list with scrollbar

```go
items := make([]tui.ListItem, 0, len(files))
for _, f := range files {
    items = append(items, tui.ListItem{
        Icon: '▸', IconStyle: th.Warning,
        Text: f.Name, // in the theme's Text; TextStyle sets a row's own
    })
}
r.List(items, state.Selection, state.Offset, tui.ListOpts{Idle: !focused, Theme: th})
r.ScrollBar(r.W-1, state.Offset, state.Visible, state.Total, tui.ScrollBarOpts{Theme: th})
```

A `ListItem`'s `RowStyle` colors its whole row, as a diff's added or removed
line or a marked file is, and the cursor's `Selected` covers it. Its `Spans`,
where set, are its text in several styles, as a size's unit or a date's age
in a color of its own; a `BarSection`'s `Spans` are its value so. A
`BarSection`'s label stands `BarOpts.LabelGap` cells from its value, and a
tree node's `Suffix` a cell after its label.

`Progress` and a `Gauge`'s bar are drawn in whole cells, the last one filled
from half a cell on, so no half block shows a gap beside the track.

A sparkline with `Gaps` draws a value at or under `Min` blank and the least
above it as the lowest block, so a histogram's lone entry stands apart from an
empty bin.

`ScrollThumb` is the thumb a bar draws. `ScrollDrag` drives one by the
pointer, rows counted from the track's top: a press on the thumb takes hold
of it, a press on the track moves the thumb's middle there and takes hold, and
a drag keeps the held row under the pointer, each returning the offset to show.

```go
var drag tui.ScrollDrag        // kept across events
bar := r.Sub(r.W-1, 0, 1, r.H) // the column ScrollBar draws, in screen cells at bar.X, bar.Y

// per left button event:
switch ev.MouseAction {
case terminal.MouseActionPress:
    if ev.MouseX == bar.X {
        state.ScrollTo(drag.Press(ev.MouseY-bar.Y, bar.H, state.Offset, state.Visible, state.Total))
    }
case terminal.MouseActionDrag:
    state.ScrollTo(drag.Drag(ev.MouseY-bar.Y, bar.H, state.Offset, state.Visible, state.Total))
case terminal.MouseActionRelease:
    drag.Release()
}
```

### Modal dialog

```go
dlg := tui.Center(root, 50, 12)
content := dlg.Modal(tui.ModalOpts{Title: "Settings", Border: tui.LineDouble, Theme: th})
content.TextBlockStyled(0, 0, body, th.Text.Transparent()) // on the modal's Raised
ok := content.Button(2, content.H-1, "Save", tui.ButtonOpts{Focused: true, Theme: th})
// a press is the button's where ok.Contains(ev.MouseX, ev.MouseY)
```

`Modal` fills in the theme's `Raised`, borders, titles, and returns the
content region; its hint, on the right of the top edge, gives way to the
title. `Button` draws a label as a button and returns the region it covers;
in focus it shows the theme's `Pointer`. `ConfirmDialog` adds yes/no buttons
with focus state.

### Progress overlay

```go
prog := tui.NewProgressState(tui.DefaultProgressOpts("Indexing", "Scanning...",
    tui.ProgressDeterminate))

// per frame:
prog.Tick()
prog.SetProgress(done / total)
if prog.Visible {
    root.ProgressOverlay(prog.Opts)
}
```

Five progress types (spinner, determinate, indeterminate, pulse, dots), eight
spinner styles, eight bar styles, seven frame styles — combinable via opts.

### Multi-line editor

```go
ed := tui.NewEditorState(initialText)

// input:
if ev.Type == terminal.EventKey {
    ed.HandleKey(ev.Key, ev.Rune, ev.Modifiers) // Ctrl+A/E/K/U/W, word motions with Ctrl
}

// render:
r.Editor(ed, tui.EditorOpts{LineNumbers: true, Border: tui.LineSingle, Focused: true})
text := ed.Value()
```

`InsertString` pastes text, its line breaks splitting lines. `TextFieldState` +
`TextField` provide the single-line equivalent, with a prefix and a
placeholder shown while it is empty; `TextFieldState.Mask` draws each rune as
the mask, for a password, and `Accept` filters what is typed.

## State helpers

Pure logic, no rendering — usable independently:

- `ScrollState` — item-index scrolling with selection
  (`SelectNext/Prev`, `EnsureVisible`, `PageUp/Down`, `AtTop/AtBottom`)
- `ViewportScroll` — row-based content scrolling with viewport clipping
  (`ClipToViewport` maps content rows to visible rows, `EnsureRange` keeps a
  range in view); `Region.Window` draws content taller than the region
  straight into it, every row out of view dropped
- `TreeState` + `TreeExpansion` + `TreeBuilder` — cursor/scroll, expand/collapse
  keyed state, hierarchical → flat visible-node list; `Tree` draws each
  connector from the depths of the nodes after it
- `EditorState`, `TextFieldState` — text content, cursor, scroll, key handling
- `MasonryState` — multi-column layout calculation over a viewport
- Free functions: `AdjustScroll` (keeps a cursor in view, clamped as
  `ClampScroll` clamps), `ClampScroll`, `ClampCursor`, `ScrollPercent`,
  `PageDelta`

## Notes

- Width calculations count runes, one column each, as `Flush` draws a wide or
  joining rune as U+FFFD.
- A style field left unset takes its theme's role; a `Style` with no
  background keeps the one beneath it, bits and all.
- Mouse hit testing: `Region.Contains` takes a mouse event's cell, `Button`
  returns its region, `TabBar` returns `[]TabBounds`, and `ScrollDrag` maps
  a scrollbar's rows to offsets; other widgets require application-side
  geometry from the regions used.
