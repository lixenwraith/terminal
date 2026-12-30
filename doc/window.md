# The window

How the window shows a frame, and what that was measured to save.

## Wayland or X11

Under Linux and FreeBSD `Open` takes a Wayland compositor where one is, and else an X server. A
program chooses neither, and no call or event of the window's is another on either.

- It is a Wayland window where `WAYLAND_DISPLAY` is set, its libraries load, and the compositor
  answers and has all that a window needs. Where one of these is not so the window is X11's,
  through XWayland where that runs.
- A user has every window of every program on one of them by the variable `TERMINAL_WINDOW`,
  `x11` or `wayland`. No other is tried then: where that one is not to be had `Open` returns why.
- GNOME draws no title bar for a Wayland window, so the window
  [draws its own](#a-title-bar-of-its-own) there.
- The libraries are opened at run time: `libwayland-client.so.0` from 1.20 on and
  `libxkbcommon.so.0`, or the window is X11's; `libwayland-egl.so.1`, or no GPU draws;
  `libEGL.so.1` and a GL library, as on X11; and `libwayland-cursor.so.0` for a compositor that
  has no pointer shapes, as GNOME before 48, where without it the pointer stays as it was.
  Hyprland's own package brings them all, and FreeBSD's have the same names.
- With no `WAYLAND_DISPLAY` nothing of this is opened or asked: a window on X costs what it did.

What a compositor is asked for, and what a window has where it is not there:

- `wl_compositor` 4, `wl_subcompositor`, `wl_shm`, `xdg_wm_base` and `wp_viewporter`: it is X11's.
- `wp_fractional_scale_manager_v1`: the screens' scale in whole numbers, which the compositor
  shrinks to a fractional one: smooth, and not sharp.
- `zxdg_output_manager_v1`: the scale as it was named, rounded or not.
- `zxdg_decoration_manager_v1`: a title bar of the window's own.
- `zwp_text_input_manager_v3`: no input method, dead keys and Compose sequences alone.
- `wp_cursor_shape_manager_v1`: the pointer of the user's theme, by `libwayland-cursor`.
- `zwp_primary_selection_device_manager_v1`: no primary selection, as on Windows.
- `xdg_system_bell_v1`: a bell nobody hears.
- `wl_seat`: no keys and no pointer.

## Pixel for pixel on Wayland

A compositor names its screen's scale in 120ths, and has the sizes of windows in logical pixels. A
window drawn at its logical size is stretched, as XWayland's are; one drawn at that size times the
scale is stretched all the same where the two differ by a rounding.

- sway 1.9 rounds a window's two edges apart, so its size on the screen depends on its place. The
  usual window of one surface was stretched by a pixel in 9 of 12 places at 1.25, 1.5 and 1.75.
- So the cells are on a surface of their own over the window's, a subsurface, whose size is always
  a whole number of the screen's pixels: steps of 4 logical pixels at 1.25, 2 at 1.5, 5 at 1.6. A
  whole number added to an edge rounds as the edge does, and no pixel is stretched at any place.
- A scale of no such step under 16, as GNOME's 1.7391 of a 1920x1080 screen, has the size that is
  nearest whole pixels of the last 16: a fifth of a pixel off at the most, and 15 logical ones spared.
- GNOME gives a screen a scale that makes its logical size whole, 1.4953 for 2560x1440 at "150 %", and
  names it in 120ths, 1.4917, by which every window there is stretched. A screen whose logical size has
  its mode's own shape tells the scale by the two (`zxdg_output_v1`), and that is taken.
- The window's own surface is the backdrop, one pixel that the compositor stretches, and shows
  past the cells by less than such a step. A compositor that draws on the CPU fades a pixel it
  stretches, so that one gets a picture of the window's size.
- The two change together: as the size does, the cells' surface waits for the window's commit.
- The size of a cell is in whole pixels of the screen, at `Density`: `Config.Scale` times the
  scale. As a window comes to a screen of another its cell and its grid follow, its size stays.

Run and read back from the screen, by GL's cells, by GL's picture and by the memory shared:

- sway 1.9 at 1, 1.1, 1.25, 1.333, 1.5, 1.6, 1.75 and 2, tiled, floating at odd places, in full
  screen, and in any order of those and of zooms: no pixel other than the raster's.
- Hyprland 0.57.2 at 1, 1.2, 1.25, 1.333, 1.5 and 2, by GL's cells and by the memory, tiled with its
  gaps, round corners and borders: the same. That was in an emulated machine with no GPU.
- alterm at 1.4953 under GNOME 46, which names 1.4917: no pixel other, 21,644 of 171,072 before.
- alterm at 1.25 under sway, Hyprland and GNOME 46, there under a bar of its own: its text is that of a
  screen at 1 with a line as many pixels tall, no pixel other, where through XWayland a tenth to a
  sixth of them are.
- On a desktop, by its GPU's cells: Hyprland at 1.6, a tile among others, the same. By hand there:
  workspaces, a zoom, keys, both selections, the pointer, tiles resized and full screen.
- On a desktop under GNOME at 1: the window opens, its GPU's cells draw it, and GNOME says that a frame
  was shown. Its pixels were not read back, which GNOME lets no program do.
- A screen turned off, one taken away, and GL's context lost meanwhile, under sway: the newest frame
  is there as it comes back. No machine that slept was tried.
- Both desktops have NVIDIA's cards and driver. Not run: another maker's GPU, KDE's KWin and FreeBSD.

`WINDOW_TEST_WAYLAND=$WAYLAND_DISPLAY go test -count=1 -run PixelForPixel -v .` in `window/` opens
a window on the desktop it is run on, reads the screen back by the compositor's screencopy
(Hyprland, sway) and says whether it is pixel for pixel at the scale there. A pointer that the
compositor draws over it, and the corners it rounds, are left out. GNOME lets no program read the
screen: there it says which presenter drew, `"cells"` on a GPU, and that a frame of it was shown.

A compositor stretches a window itself while it animates its size, as Hyprland does one that opens
or is moved to another tile: its letters are then soft, for as long as that lasts, some tenths of a
second, and as sharp as before once it stands. The window slides whole from one size to the other,
where XWayland's is chopped to its new one. As a tile's size changes the last frame stands in its
middle, cut at the edges, until the program has drawn one of the new grid, as on X11. Were it to
stretch one that stands, a column or a row of letters would have a stem or a bar a pixel wider or
fainter than the rest. `x11` in `TERMINAL_WINDOW` has every window back on XWayland:
`hl.env("TERMINAL_WINDOW", "x11")` in Hyprland's `hyprland.lua`, `env = TERMINAL_WINDOW,x11` in the
`hyprland.conf` of an older one, or `export TERMINAL_WINDOW=x11` in the profile of the user's shell
for any desktop.

## A title bar of its own

Where the compositor draws none, as GNOME, or leaves it to the window, the window has one over its
cells: its title in its own font, and the buttons to minimize, to maximize and to close it.

- A drag of it moves the window, two presses within 0.4 s maximize it or give it back its size, and
  the right button opens the compositor's menu. A button does its own as it is let go over it. The
  edges are dragged from 10 logical pixels around the window, in its shadow.
- Its color is the backdrop's (`Config.Backdrop`, `SetBackdrop`) mixed toward white, or black over a
  light one, and less so without the focus: a program's bar goes with its colors.
- It is 38 logical pixels high at the most, in whole pixels of the screen as the cells are, and not
  part of the grid: a window opens at the `Cols` and `Rows` asked for under it. In full screen there
  is none, and what the compositor cannot do has no button.
- It is drawn on the CPU as something of it changes, half a millisecond in a window as large as a 4K
  screen, and no frame of the cells waits for it or has more to do.
- GNOME's own settings of title bars are not read: which buttons, on which side, and what a double
  click does.

Each of these was run by a pointer under GNOME Shell 46 with no screen, at 1.25: every edge and corner,
a tile, full screen and back, with alterm, one that opens maximized too, and vif as it opens. By hand
on a desktop, with alterm at 1: a drag of the bar and the button that maximizes and gives back.

## An input method

On Wayland the compositor passes on what the user's input method has, ibus under GNOME, fcitx5 or
another under sway, Hyprland and KDE.

- The text it ends with is typed, a key a character, as on X11.
- The text it is composing lies over the cells at the program's cursor, hidden or not, underlined and the
  part it marks reversed, in the cell's own colors and pixel for pixel. The program is told none of it,
  and no frame waits for it: it is on a surface of its own.
- One too long for the rest of the row begins further left, and one too long for the row shows the part
  its cursor is in. Before a program's first frame there is no cursor, so nothing is shown.
- It is told where the cursor's cell is as frames move that, and shows its candidates there.
- A dead key shows what it is until the next one, where the method composes those, as ibus does.

Run with fcitx5 5.1.7 under sway (hangul, pinyin, anthy) and ibus 1.5.29 under GNOME 46 (hangul, libpinyin,
the layout `us+intl`), typed on a played keyboard. Not run: KDE, Hyprland, and by hand.

A key goes past the method first, a game's too. From GNOME's playing it to the window's event, medians of
two runs of 100: 2.0 and 2.1 ms, on X11 with `XMODIFIERS=@im=ibus` 2.3 and 2.4, and with no input method
0.6 to 0.8 on either.

## What differs on Wayland

- The selections belong to the window with the keyboard's focus. `Paste` posts nothing without it
  and `AskSelection` is refused at once, since a compositor tells no other window what they hold.
  `Copy` without it reports true, and its text, the last one of several, is the selection as the
  focus comes back.
- A compositor takes one new selection by each key or button. A copy behind the same key as the
  last is that one with another text: who reads it has the new one, but a clipboard's history,
  told of selections, has the first alone.
- `Suspend` minimizes the window where the compositor does that. Hyprland and sway minimize none,
  and leave it as it is.
- An edge dragged stops at whole cells, as on X11, by the window's own doing; a tiled or maximized
  window has the size it is given, and the backdrop past its last whole cell.
- A frame waits for the screen's refresh without the window's thread waiting: the compositor tells
  it that the last one was shown. Out of sight it is told so of none, holds one frame, which
  `Blocked` says, and does all else meanwhile.
- `NoRefreshWait` tears nothing, and is worth a refresh where a program draws as a key comes, and
  nothing after a rest ([below](#a-key-on-its-way-to-the-screen)).
- An input method composes in the window, not in one of its own ([below](#an-input-method)).
- `Config.Class` is the window's app id ([below](#whose-window-it-is)). A title longer than 1,024
  bytes is cut, as one request carries no more.
- A finger on a touchpad scrolls a step in 10 logical pixels, as through XWayland. One on a touch
  screen does nothing, nor does a pen, which XWayland has press as a mouse.
- Which screen a window opens on, and where, is the compositor's to say.

## A GPU, or the server's copy

- GL's renderer is read first, in a context with no surface. A GPU's draws the
  cells: one quad over the frame, a pixel finding its cell in three textures, a
  texel a cell (its foreground and its background as a record of
  `terminal.CellFrame` has them, each under a byte of its attributes, and its
  slot; a fourth holds underlines' own colors, made once a cell has one and read
  where its slot's spare byte says so) and its glyph, and the lines over it, in the
  mask of the cell's size (`glyph.Texture`). It mixes in whole numbers, so the pixels
  are `glyph.Raster`'s at any zoom, and the raster draws none.
- A glyph is in the mask, the font's own and what the faces of a `Fallback` draw, from the
  frame that first names it at the size: none is drawn that no frame did. The mask's texture
  has room for 512 slots as a size is first drawn, whatever the font. A frame whose glyphs have
  no room in it has it made anew, twice as large, and filled from the window's own memory of
  them, up to the 8 MiB a size may come to have, or to all the font holds where that is less.
- A zoom goes by the size's own `glyph.Texture`, which the window keeps as it leaves
  ([glyph](../glyph/README.md#what-is-kept)): one come back to is uploaded as it was.
- A frame is the records of the cells it changed (`terminal.Frames`) and
  uploads the rows of texels they lie in, and the slots it made; one that changed none
  draws nothing. A context that is lost fails its swap and is made again, with the mask and
  the frame it held.
- A GPU that compiles no such shader, for want of a 32-bit float in a fragment,
  or whose textures hold no mask with that room at some size a zoom may come to, for which
  Hack's family takes some 3,000 pixels a side, shows the raster's picture as one texture.
- A cluster's runes reach the window by `SetCluster`, from any goroutine, and wait for its
  next frame: its thread, which alone draws, gives those named since to the masks of every
  size ahead of the frame.
- A face that has more than it had, as one that finds its fonts once it is asked, has the window's
  `AskAgain` called, from any goroutine: the next frame is whole, and asks for what none had alone.
- Where the renderer is the CPU's (llvmpipe, softpipe, swrast), where EGL or no GL library loads,
  or where no context starts, the X server copies that picture instead. On Wayland there is nothing
  to copy: a raster draws straight into memory the compositor reads (`glyph.Raster.DrawIn`). It may
  hold one picture for a while, so there are two or three, each with a raster that brings it from
  its own last frame to the newest, and it is told of the rows that differ from the last one shown.
  An X display whose default visual is not 24- or 32-bit TrueColor, a byte a channel, keeps GL's
  software renderer and the picture as a texture.
- llvmpipe's cost is its draw: it samples the texture for every pixel of the
  window on the CPU, then hands the server the result whole. The copy draws
  nothing past the raster, and sends each run of rows a frame drew (`XPutImage`).
- Each frame is waited on (`XSync`), so over `ssh -X` the link holds one, never a
  queue of them.

## Rows that moved

- The raster finds a scroll by comparing the frame with the one before, moves its
  own pixels and draws the rows that came in. The server then moves the window's
  (`XCopyArea`), a request of 28 bytes over `ssh -X` where the rows were sent.
- Pixels another window covers cannot be moved: the server says so
  (`GraphicsExpose`) before `XSync` returns, and the frame is drawn whole before
  the next one could carry the hole along.
- The picture as a GL texture is not moved in place, so its moved rows are
  uploaded as drawn. A GPU's cells are searched for no scroll: rows that moved
  are rows of cells that changed, 12 bytes a cell uploaded and no pixel.
- On Windows a frame is an internal paint, with no part of the window named, so
  one that names any is the system's and is drawn whole; `ScrollDC` moves rows and
  names what it left to draw.

## The screen's refresh

A swap of GL's on X11, and any frame on Wayland, waits for the screen's refresh, unless
`Config.NoRefreshWait` is set. The X server's copy and Windows' wait for none, and the field
changes nothing there.

- With the wait each frame is shown whole, and none is drawn that the screen has no refresh
  for. A frame waits up to a whole one, 16.7 ms at 60 Hz, a key's among them.
- Without it a frame after a rest is shown at once. Where no compositor is, one that comes as
  the screen is being drawn is shown torn, the old above and the new below, until the next
  refresh; under a compositor, which takes whole frames, it is not, nor ever on Wayland.
- A driver may wait all the same: NVIDIA's under GNOME's XWayland does, two swaps a refresh. Its
  user's word comes before the program's, both ways: Mesa's `vblank_mode`, NVIDIA's
  `__GL_SYNC_TO_VBLANK`. A window whose swaps wait so is bounded by them and loses nothing else.
- What then bounds a program that flushes without end is the window's clock: its swaps are 4 ms
  apart, 250 a second, each of the newest frame there is. A rest saves up one turn, so two
  frames may go at once: the first half of an echo written in two holds back no second, nor
  does a cursor set ahead of its frame and, at times, drawn alone.

The gap is chosen by what it costs either way. A program flushes 20x5 cells each 0.3 ms on Xvfb,
which llvmpipe draws in 0.8 ms, near the 1.1 of a GPU's frame at 1920x1080 ([below](#measured)):
the CPU of the window with its GL, and the time from a frame's flush to its swap's end, the
medians of three runs.

```
the gap, ms             none      2      4      8   16.7
frames a second        1,337    500    250    125     60
CPU, % of a core          94     41     23     13      7
flushed to shown, ms
  the median             1.1    1.8    2.8    4.5    8.4
  90 % within            1.4    2.6    4.4    8.0     16
```

- A frame past the screen's refresh is work nobody sees, or sees torn, and a ms of the gap is one
  a key's frame may wait behind another. At 4 a frame waits less than a refresh of a screen of
  240 Hz, and the window works a quarter of what it does with no gap.
- With the field unset a frame costs what it did: `BenchmarkPresent` on Xvfb, in turn with v0.41.0
  and a second copy of it. The rows that change cells moved by -6.1 to +0.9 % at 1080p, nine
  rounds, the copy's by -6.0 to +1.3; at 4K, five, by -7.0 to +3.8 and -8.5 to +10.4.

## A key on its way to the screen

From a key's press to the compositor's next picture of its screen that has what the program drew
for it, by `BenchmarkKey`: a Wayland window and an X window on one sway 1.9 of 60 Hz, 200 keys a
row, on four cores of a VM with no GPU. The program rests between the keys, or flushes a frame each
0.3 ms besides. Milliseconds, the median and what 90 % are within.

```
                              Wayland                X11 by Xwayland
                              rest       busy        rest       busy
with no GPU
  waiting for the refresh     1.9  2.3   24    33    2.1  2.5   24    33
  NoRefreshWait               1.9  2.2   13    20    2.0  2.4   24    33
GL's cells, on the CPU
  waiting for the refresh     10   11    29    36    12   13    47    55
  NoRefreshWait               10   11    28    36    12   14    48    57
```

- After a rest a key's frame goes at once and the compositor draws it as it comes, with the setting
  or without. A screen shows it at its next refresh, which is 0 to 16.7 ms more, for either window.
- Behind another frame the setting is worth a refresh. A window that waits has handed on the frame
  the next refresh shows, and the key's goes behind it, to the refresh after. With `NoRefreshWait`
  the newest frame, 4 ms old at the most, takes the place of the one no refresh took yet.
- So on Wayland, where every frame is shown at a refresh and none torn, that is what is left of the
  setting: a refresh less for a key that comes while the program draws, as in a game or a log that
  runs, for 250 frames drawn a second of which the screen shows its 60. An editor's key gains nothing.
- X11's copy gains nothing in either: Xwayland itself keeps a window's frame back until the compositor
  has shown the last, whatever the window does.
- GL's frame took 9 ms here, on the CPU, which leaves no refresh to gain. A GPU's was not measured.

A window from the call of `Open` to its first frame on that screen, `BenchmarkOpen`, 20 of each: 34 ms
with no GPU and 78 by GL's cells on Wayland, 177 and 193 on X11, which waits 100 ms for its manager
to leave the window's size alone. A Wayland compositor says when it has.

A frame through each window on that compositor, filling its screen, until the compositor has it or
the X server has copied it: `BenchmarkPresentOnWayland`, and `BenchmarkPresent` on its Xwayland, five
rounds in turn, the medians, milliseconds.

```
                             Wayland                         X11 by Xwayland
                             0%     14%    100%   scrolled   0%     14%    100%   scrolled
with no GPU
1920x1080 12x24              0.006  1.2    2.6    1.6        0.029  5.6    8.0    3.3
3840x2160 12x24              0.032  4.7    10     6.8        0.13   29     31     15
3840x2160 24x48              0.007  2.6    8.1    6.6        0.045  24     28     14
GL's cells, on the CPU
1920x1080 12x24              0.010  18     17     17         0.22   21     21     22
```

- With no GPU a raster draws in the compositor's memory and nothing is copied, where the X server
  copies each row that changed. Copied so on Wayland too, a 4K frame that scrolled took 16 ms.
- The X window's own frames cost what they did: `BenchmarkPresent` on Xvfb, v0.45.0, this one and a
  second copy of v0.45.0 in turn nine times. Its rows that change cells moved by -3.0 to +8.1 % and
  the copy's by -4.3 to +10.1, their means by +2.0 and +1.8.

## The cell and the window manager

On Wayland a window sizes itself by its cell ([above](#what-differs-on-wayland)). An X window
manager resizes a window by the step its size hints give it, from a base of pixels on, and is told
both again at each cell a zoom or `SetCell` leaves.

- The pixels the window has past whole cells are the base, so its size is one the steps
  reach. With no base openbox, metacity, KWin and mutter resize the window as the hints
  change, 960x576 to 952x560 at a cell of 28x56; with it none of these moves it, nor
  xfwm4, icewm, fluxbox, fvwm3, jwm or awesome.
- Once its manager has sized the window the base is 0: an edge dragged stops at whole
  cells, as the Windows window's own does, and leaves nothing around the grid.
- In full screen or maximized nothing is told until the manager gives the window back.
  Told meanwhile, icewm gives it back as large as it was maximized, and openbox a row
  short. The window's states are read as the hints are told, since xfwm4 and icewm size
  it before they write them.

## The cursor's color

`SetCursorColor` gives the cursor a color of its own, in the window as on every host, and nested.
It may be called at any rate, so a program may have the color change as the cursor stands.

- A palette is the program's: it gives the color it means, and one so near its cell's background
  that nobody sees it is drawn so. With none set the cursor is in its cell's foreground, but where
  that is as near the background as black and `#404040`: there it is white, or black over a light
  one. A block's letter is the background, or white or black by the same rule where the block's
  color would hide it.
- A change of color is a cursor that changed, as one that moved: the raster draws its cells and no
  other, and a GPU takes their row. A host shows the newest color as it comes to draw, and a blink
  keeps its turn.
- Nested, a color goes in a frame's update, 14 bytes, the last one set and no other. With no frame
  to come it goes on its own, one in 16 ms at most, and while the terminal takes nothing none waits
  behind another: the last goes as it does again. For a hidden cursor none goes.
- So thirty changes a second are 420 bytes, and any rate with no frame 875 at most; with frames
  the pace bounds those ([pacing.md](pacing.md)) and a color each. No other bound is owed.

What a terminal makes of it: set by OSC 12, `ESC ] 12 ; # rrggbb ESC \`, and given back by OSC 112
where the program sets none, and by `Fini`, `Suspend`, `EmergencyReset` and the guard.

- Known, by running each with a block and a bar: xterm 390, kitty 0.32.2, Alacritty 0.13.2 and
  VTE 0.76 take both, and tmux 3.4 passes both on, a pane's color its own. GNU screen 4.9.1 and
  Konsole 23.08 ignore both and show no stray text.
- 112 gives back the color the terminal's settings have, not one another program set before by 12.
- A terminal that takes 12 and not 112 keeps the program's last color once it ends. None was met.
  Konsole has 12 in its source since September 2024, after the release run here: whether its
  releases since take 112 is not known, nor what foot, WezTerm, iTerm2 and Windows Terminal do.
- Of a text console, whose cursor is its own, nothing is asked, nor by a program under `NO_COLOR`.

A second color, a letter's under a block or another, comes beside this one:

- `Cursor` takes its RGB and whether it is there as two fields more, comparable as it is, and
  `Terminal` a call of its own. `Cursor.Colors` gives a letter's.
- The records need nothing for a letter: a block is its record's two colors. Any other is a pair of
  words behind them, as the cursor's is under `0xfffffffe`, with a first word of its own from
  `0xfffffffd` down to `0xf0000000`: a drawer passes over a pair it does not know
  ([glyph](../glyph/README.md#frames)).
- Nested, OSC 12 names the one color, and a terminal colors the letter by itself.

## The terminal's own colors

`AskColors` asks the terminal a program is nested in for its foreground, its background and its
palette (OSC 10, 11 and 4); a window answers with what it draws them in. What each terminal run
answered, a light one of `#101010` on `#fffff0` by its settings but Konsole:

```
                        10 and 11             4      tells of a change (2031)
xterm 390               yes                   yes    no
kitty 0.32.2            yes                   yes    no
Alacritty 0.13.2        yes                   yes    no
VTE 0.76                yes                   yes    no
foot 1.16.2             yes                   yes    no
Konsole 23.08           yes                   yes    no reply
tmux 3.4 in xterm       yes, xterm's          no     no reply
tmux 3.4 detached       no                    no     no reply
GNU screen 4.9.1        11 alone, behind DA1  no     no reply
```

- Not run: Ghostty, WezTerm, iTerm2, Windows Terminal, and no terminal that has mode 2031: what
  is asked for again at its word is tried in a test alone.
- `no` is a terminal that says it knows no such mode (DECRQM), `no reply` one that says nothing.
  xterm with `allowColorOps` off answers DA1 and no color.
- A color is a question of its own: Konsole answers the first alone of several in an OSC 4, and
  neither it, foot nor tmux takes one OSC for 10 and 11 both.
- Every one answers in its order, DA1 behind the colors, but screen, which hands OSC 11 on to the
  terminal it is in: its answer came 0.6 ms behind DA1, and is an `EventColors` more.
- tmux answers what it was told as it was attached. The first program it starts may ask ahead of
  that and be told of none, and is told once it asks again.
- At hand the answers were there in 0.1 to 0.5 ms, and in 23 to 109 from VTE, Alacritty and kitty
  as each had just started.
- An ask for eighteen colors is 177 bytes, once, and the answers some 440.

## A selection for who asked

`Paste` posts a selection's text as the user's paste. `AskSelection` hands it to who asked, by a
channel of the ask's own, and posts no event: a full queue drops one, and its asker would wait
for good.

- The channel brings one text, `""` where the selection holds none, and is closed with none
  where the ask is refused: the text is longer than it takes, the owner said nothing for a second,
  from the ask on or from the last piece of a long text, the system has no such selection, on
  Windows another program holds the clipboard open, or the window closes or its server goes.
- 16 asks are out at most, and one past them is refused at once.
- On X11 an ask is a window on the server that is never mapped, to which the owner writes: so the
  user's paste, which comes to the window itself, is told from it, and an answer that comes too
  late from the next ask's. It goes as the ask ends, and no ask is without its end.
- With no owner an ask ends in a round trip. The server says nothing of an owner that goes before
  it answered, so the owner's window is watched, and its end is an empty selection's answer.
- A text too long is refused by its size, read ahead of it, and one that comes in pieces (INCR)
  by the size named, or once the pieces are more. The rest of them are deleted unread: an owner
  left with one, as xclip, hands nothing to anyone again, the user's paste among them.
- An owner stopped for longer than the second answers a window that is gone, an X error ICCCM has
  it take. xclip ends by that, as by any other program that did not wait.

## Where the window has no cell

The pixels past its whole cells, and all of them until its first frame, are
`Config.Backdrop`, and from `SetBackdrop` on the color that names.

- An X window is made with it as its background, which the server draws from the map on,
  ahead of any call of the window's, and wherever a resize uncovers. The server's copy
  clears to that, and a GL context to the same color.
- On Wayland it is the window's own surface, on screen from its opening on.
- On Windows it is the brush of the window's device context. The system has the window
  erased as it shows it, ahead of its first paint, and that fills it; once there is a frame
  an erase fills nothing, or a dragged edge would flicker.
- Set while the window is open it goes with the next frame flushed, so cells and edge change at
  once, and with none in 16 ms by itself: at any rate of calls 60 times a second at most. The
  server clears the pixels past the cells and touches none of a cell's, Windows fills them, and
  GL draws the frame it holds again, with nothing uploaded.
- Nothing is drawn for the color there is, nor where the cells leave the window no pixel: the
  color is then what a resize uncovers.

## Whose window it is

A window names its program before its manager maps it. Windows takes none of this.

- Both parts of `WM_CLASS`, instance and class, and on Wayland the app id, are `Config.Class`, or
  the program's file name where that is empty. A manager's rules match either, as sway's
  `[app_id="alterm"]` and Hyprland's `match = { class = "alterm" }`.
- A dock finds a window's desktop entry by them, GNOME's in this order: an entry whose
  `StartupWMClass` is the name, letter for letter; the one whose file is called that,
  `vif.desktop` for a program `vif`; and that in lower case. So an entry called as its program
  is needs neither the line nor a `Class`. For one of another name, as
  `org.example.App.desktop`, the program sets `Class: "org.example.App"`, or the entry says
  `StartupWMClass=` and the program's file name.
- Two builds under two file names are two classes until `Class` names both.
- `_NET_WM_PID` is the program's process, by which a tool finds its windows (`xdotool search
  --pid`), and `WM_CLIENT_MACHINE` the machine that number is of, as over `ssh -X` that is not
  the server's. It is the name the machine has for itself, which may lack the domain EWMH asks
  for; a machine that has none gives neither.

## A line under 12 pixels

A window goes down to a line of 7 pixels in Hack with `Config.OddLines`, and else to one of 8. Lines of
11, 10, 9, 8 and 7 have cells of 6, 5, 5, 4 and 4 columns, and under six a stroke is
[as thick as it is](../glyph/README.md#how-a-glyph-is-drawn), not widened to a pixel.

- Seven is the least that reads. A line of 6 has three columns, two strokes with nothing clear to the
  next letter, and in FreeType's own drawing of Hack in it half the letters lose a stroke.
- Of the 62 letters and digits, regular, those of which two strokes run together, no pixel between them
  lighter by a fifth: FreeType's with its light hinting, as Alacritty has it on most desktops, in the
  size whose line is so tall, and this font's:

```
a line of       12   11   10    9    8    7    6
FreeType         6    7    6   21   22   25   30
this font        7    7    6    6   13   13
```

- Down to 9 they are those of 12, `w`, `M`, `N` and `W` among them. At 8 and 7 `a`, `e`, `k`, `m`, `s`, `z`
  and `2` come to them: three strokes in four pixels, which a reader tells by their shades.
- An odd line has the letters of the even one above it, and a row less between lines.
- A zoom is the picture of a window opened at its size. A test steps from 24 down through every size to
  7 and up again, by GL's cells, by GL's picture and by the server's copy, and holds each frame to the
  raster's and to a new window's: the program's next one, and the last one at the new size before that.
- In that last one, cut at the window's edges as a cell grows, a wide rune cut in two shows the half
  that is inside.
- alterm on Xvfb, zoomed from 17 to 7 and back: a step at each size of 16, 14, 12, 11, 10, 9, 8 and 7,
  the picture on the way up the one on the way down, no pixel other.
- A page in Chromium by WebGL, its masks from `PageConfig.Face`, at cells of 4x8, 5x10, 6x12 and 7x14:
  no pixel other than the raster's. In 2D they are 2 of 255 off at the most, at 7x14 too.

No size there was costs more. `BenchmarkPresent` on Xvfb, v0.48.0, v0.49.0 and a second copy of v0.48.0
in turn on two cores of a VM, the medians, milliseconds a frame: seven rounds by the server's copy, by
GL's cells on the CPU's renderer twelve at 1080p and five at 4K, and six of a frame that changed nothing.

```
                     v0.48.0                         v0.49.0
                     0%     14%    100%   scrolled   0%     14%    100%   scrolled
the server's copy
1920x1080 12x24      0.008  2.8    4.2    2.3        0.008  2.7    4.4    2.2
3840x2160 12x24      0.033  15     20     9.3        0.033  15     22     9.0
3840x2160 24x48      0.011  13     17     8.2        0.011  14     20     8.1
1908x1080 18x36      0.004  2.6    3.9    2.2        0.004  2.6    4.0    2.2
3834x2160 18x36      0.016  14     19     8.3        0.016  15     20     8.5
1920x1080 6x12       0.030  3.1    6.5    2.5        0.030  3.1    6.8    2.4
1920x1078 4x7                                        0.16   3.7    9.5    2.9
GL's cells
1920x1080 12x24      0.014  23     23     23         0.013  23     24     23
3840x2160 12x24      0.042  99     95     98         0.041  97     100    97
3840x2160 24x48      0.019  98     99     97         0.018  101    104    96
1908x1080 18x36      0.010  23     23     23         0.009  23     23     23
3834x2160 18x36      0.024  96     99     99         0.024  95     99     98
1920x1080 6x12       0.036  23     23     23         0.035  23     22     23
1920x1078 4x7                                        0.17   23     23     23
```

- By the copy a frame that changed cells moved by -10.9 to +13.1 %, the second copy's of v0.48.0 by -5.7
  to +13.3, their means by +0.8 and +3.3. By GL at 1080p they moved by -3.6 to +3.7 and -1.5 to +2.3, their
  means by -0.1 and +0.3; at 4K, of 12 frames a round, by -5.5 to +5.3 and -7.0 to +2.6; and one that
  changed nothing by -6.8 to +2.9 and -3.1 to +1.8.
- `BenchmarkRasterFlush`, the least of six rounds: -5.7 to +5.2 %, the second copy's -3.4 to +6.1.
- A line of 7 has 73,920 cells in a 1920x1080 window where one of 12 has 28,800: by the copy a frame of
  them all takes 9.5 ms for 6.8, and by a GPU's cells it is the same draw.

The first frame of a size, `BenchmarkZoom`, as [below](#the-font-in-shades-measured), nine rounds by the
server's copy and five by GL's cells:

```
              the server's copy                    GL's cells
              90 letters   every glyph   again     90 letters   every glyph   again
v0.48.0
line of 12    4.4          40            4.4       13           47            13
line of 18    9.2          48            8.4       27           62            29
line of 24    15           57            14        48           85            48
v0.49.0
line of 7     3.2          51            2.6       5.8          55            4.9
line of 12    4.6          40            4.2       12           47            13
line of 18    9.0          47            8.0       28           64            29
line of 24    15           59            14        49           85            50
```

- They moved by -5.5 to +6.2 % by the copy and -9.6 to +9.8 by GL, the second copy's by -4.5 to +13.5 and
  -8.9 to +7.0, their means by at most 0.9.
- A glyph under six columns takes 6 µs to draw where one at a line of 12 takes 4: how many strokes it has
  across is counted first.

## What faces draw, measured

A screen of letters, every cell changed, beside one of wide runes a `Fallback`'s face draws,
each drawn before or none. `BenchmarkPresent` through the server's copy on Xvfb, two cores of
a VM, v0.38.4 and v0.39.0 in turn seven times, the medians, milliseconds a frame.

```
                     letters            wide, drawn before   wide, none drawn before
                     v0.38.4  v0.39.0   v0.38.4  v0.39.0     v0.38.4  v0.39.0
1920x1080 12x24      7.1      5.9       57       8.0         59       17
3840x2160 12x24      27       25        237      36          249      66
```

- v0.38.4's raster asked its faces at every draw, and scaled what they drew. The face here
  takes 0.3 µs a glyph: one read from a file adds its own time to the last column alone, for
  3,600 wide runes at 1080p and 14,400 at 4K.

The same on a desktop, a GeForce GTX 1060 by NVIDIA's driver 580 under GNOME's XWayland,
1920x1080 at 60 Hz, v0.39.0 in `gpubench.sh`'s nine rounds, the medians. The second figure of a
GPU's is without its swap's wait for the compositor.

```
                     letters       wide, drawn before   wide, none drawn before
a GPU's cells
1920x1080 12x24      8.3   1.8     8.5   2.9            10.6  10.4
3840x2160 12x24      8.4   3.1     8.4   5.3            41    41
the server's copy
1920x1080 12x24      5.5           7.3                  14
3840x2160 12x24      18            25                   56
```

- A wide rune no frame had brought takes a GPU's window 2.1 to 2.5 µs more than one drawn
  before, to be asked for, cut, kept and uploaded. A 4K screen of them is 28,800 slots of the
  29,127 there are, so each such frame gives up those of the last.

A frame of the font's own runes costs what it did. A GPU's cells on that desktop, v0.38.4 and
v0.39.0 in turn with a second copy of v0.38.4:

```
                     v0.38.4                         v0.39.0
                     0%     14%    100%   scrolled   0%     14%    100%   scrolled
a frame
1920x1080 12x24      0.064  8.3    8.3    8.3        0.064  8.4    8.3    8.4
3840x2160 12x24      0.10   8.4    8.3    8.3        0.11   8.5    8.4    8.5
3840x2160 24x48      0.075  8.4    8.5    8.3        0.097  8.2    8.3    8.4
1908x1080 18x36      0.062  8.3    8.4    8.5        0.066  8.4    8.4    8.4
3834x2160 18x36      0.071  8.3    8.3    8.4        0.076  8.3    8.4    8.4
without its swap's wait
1920x1080 12x24             1.1    1.7    1.7               1.1    1.8    1.6
3840x2160 12x24             1.8    2.8    2.9               2.2    3.1    3.0
3840x2160 24x48             1.2    1.7    1.6               1.2    1.8    1.7
1908x1080 18x36             1.0    1.3    1.3               1.0    1.3    1.3
3834x2160 18x36             1.4    2.1    2.3               1.5    2.6    2.3
```

- By every presenter there, a frame that changed cells moved by -4.4 to +7.5 % and the second
  copy's by -3.8 to +3.6, neither's mean by more than 0.5. Without the swap's wait the cells
  moved by -5.8 to +21 and the copy's by -12 to +14, their means by +4.3 and +3.9. The two rows
  past the copy's, 14 % of 3840x2160 and all of 3834x2160, make the same calls of GL with the
  same bytes, in 2.5 and 4.3 % fewer instructions.
- With no GPU, on Xvfb, software GL too, those rows moved by -5 to +9 % at 1080p and the copy's
  by -5 to +20; at 4K by -12 to +6 and -8 to +6. `BenchmarkRasterFlush` runs the same
  instructions a frame to 0.02 %, but for one that changed nothing, 25 to 74 fewer.

The records of a frame for a GPU or a view, `BenchmarkTexture`'s 240x66 cells: thousands of
instructions a frame under callgrind, by the cells it changed.

```
                                 v0.38.4                   v0.39.0
                                 2       14%     100%      2       14%     100%
letters                          4.6     866     4,963     4.6     820     4,646
wide, ▯ across each              6.7     3,179   21,152    6.9     3,345   22,308
wide, a face's glyph drawn       6.6     3,181   21,171    8.8     3,623   24,264
  before, ▯ in v0.38.4
a Take of letters, one cluster   266     1,580   5,678     58      1,327   5,153
  named
```

- `Texture.Frame` clears the two bits of a pair from its records, half a pair having a slot of
  its own: one pass over a frame that has a pair in it, 7 instructions a record of the 1,400 a
  cell of it takes. A frame with none is not walked, and is byte for byte v0.38.4's from a font
  with no `Fallback`.
- `BenchmarkTextureFrame`, letters on Hack, takes 6.4 % fewer: a cell's rune is no longer
  looked at twice.
- `Frames.Take` copied the whole frame once a cluster was named, to put its first rune in place
  of its number: 17 µs of the 43 a `Take` of two changed cells took, 26 since.

- The window holds the bytes there are, in room that doubles as it fills, with an index beside
  what faces drew: past the most, 8.3 MiB of heap at 12x24 and 8.7 at 6x12. The GPU's texture is
  whole from the start.

## The glyphs' texture, measured

What a GPU holds of a size's glyphs, in KiB, as a window opens and after a day's text: every line of
this repository, of lixenwraith/font, alterm and vif, 23 MB, a heading in bold and a comment in
italics. With faces, a Nerd Font's and Noto Sans CJK, then with 100 icons and the 2,700 ideographs of
the Chinese manual pages behind it. All of it was 916 at 8 by 17 and 1,941 at 12 by 24 as a window
opened, and with a face to ask 8,200 at either.

```
                                   8 by 17   12 by 24
as it opens, alone or with faces        68        144
a day's text, alone, 985 slots         137        291
with faces, 1,300 slots                272        576
and 100 icons, 1,400                   272        576
and Chinese, 4,118                   1,096      2,304
```

A texture that has no room left is made and filled again in 1 to 4 ms up to 16,384 slots, more than a
screen of 1080p has cells, and in 9.6 past those, by llvmpipe on a core of 2.1 GHz. A first frame of
ideographs alone, no two alike, takes in ms:

```
                                 the frame   its glyphs drawn   the texture
1080p, 3,600 at 24 by 24              55.3               42.4           2.2
1080p, 7,560 at 16 by 17              94.8               82.7           2.4
4K, 14,400 at 24 by 24               200.3              169.7           9.1
4K, 3,600 at 48 by 48                 85.8               67.2           9.4
```

## The font in shades, measured

v0.43.0 keeps Hack as outlines and draws each glyph for the cell, its edges in shades, where
v0.42.0 had it as bits at 6x12, 8x16 and 12x24 and stretched those to any other. The face is
641,817 bytes for its 552,708 with all four styles, and 272,657 for 277,476 alone; baked as
shades it would be 2.2 MB for the seven sizes to 12x24, and 16 for the nineteen to 24x48.

A frame by the server's copy: `BenchmarkPresent` on Xvfb, v0.42.0, v0.43.0 and a second copy of
v0.42.0 in turn nine times, on two cores of a VM, the medians, milliseconds.

```
                     v0.42.0                         v0.43.0
                     0%     14%    100%   scrolled   0%     14%    100%   scrolled
1920x1080 12x24      0.12   4.0    5.9    2.4        0.13   4.0    5.7    2.4
3840x2160 12x24      0.42   15.6   21.8   9.3        0.41   15.4   20.4   9.0
3840x2160 24x48      0.37   14.7   20.1   10.3       0.36   14.1   17.9   9.9
1908x1080 18x36      0.12   4.1    6.3    2.4        0.12   3.9    5.1    2.4
3834x2160 18x36      0.38   16.1   23.6   9.9        0.39   15.1   19.2   9.8
```

- A frame that changed cells moved by -19.3 to -1.1 %, one that scrolled by -4.0 to +2.8 and one
  that changed nothing by -3.2 to +6.0; the second copy's by -2.2 to +1.5, -2.4 to +4.0 and
  -7.1 to +6.5.
- A cell in part covered needs the colors between its two mixed, which a bit did not: 15 of
  them by one addition each, where 64 shades cost up to 42 % of the raster's time in the small
  cells. A glyph's rows without ink, known as it is drawn, pay for that.
- The raster alone, `BenchmarkRasterFlush`, the least of five rounds: a seventh of the cells
  changed takes -12 % at 12x24 and -33 at 18x36, all of them -27 and -41, scrolled -1 and +1,
  unchanged +1 and +1; the second copy moved by -1 to +6.
- Its worst case, letters in cells each in colors of its own: all changed takes -9 % at 6x12,
  +2 at 8x16, -42 at 9x18, which was stretched, and -16 at 12x24. The +2 is within
  the 3 the second copy moved by, and the linker's layout moves that size by 5.
- A frame's records for a GPU, `BenchmarkTexture`, the median over five link layouts: -5.3 to
  +1.5 %, a cell's glyph found by the font's index and one table.
- On Windows, under Wine, five rounds: a line scrolled in a 4K window of 24x48 cells takes 11.9 ms
  for 7.0. GDI moved a 12x24 picture there and stretched it, a quarter of the pixels; now each is
  the raster's, as at 12x24, which takes 10.8. A seventh changed there takes -30 %, and any other
  frame that drew cells moved by -27 to +10, the second copy's by -14 to +8.
- Slots made for pairs no frame had brought, asked for, cut, kept and handed over: 20 ms for the
  28,800 of a 4K screen, 25 before, and 4.9 for a quarter of them, 5.4 before.

A frame by GL's cells on a desktop, a GeForce GTX 1060 by NVIDIA's driver under GNOME's XWayland
at 120 Hz: v0.42.0, v0.43.0 and a second copy of v0.42.0 in turn nine times, milliseconds ahead of
the swap, the median frame less its median swap.

```
                     v0.42.0                         v0.43.0
                     14%    100%   scrolled   kept   14%    100%   scrolled   kept
1920x1080 12x24      1.35   1.73   1.95       2.80   1.16   1.65   1.77       2.98
3840x2160 12x24      2.08   2.90   2.99       4.92   2.05   3.18   2.77       4.91
3840x2160 24x48      1.43   2.04   1.71              1.30   1.77   1.86
1908x1080 18x36      1.22   1.58   1.59              1.03   1.50   1.51
3834x2160 18x36      1.78   2.50   2.52              1.43   2.46   2.36
```

- They moved by -0.35 to +0.28, the second copy's by -0.20 to +0.49; `kept` is wide runes drawn
  before. With its swap each is one refresh, 8.2 to 8.5 ms, in all three.
- A frame of wide runes no frame had brought takes 8.6 ms for 10.1 at 1080p and 32.6 for 39.8 at
  4K, its swap 0.2 of that.
- One that changed nothing takes 4 to 44 µs, and moved by -1.4 to +2.8 %, within what a row
  varies by itself.

The first frame of a size, `BenchmarkZoom`: 240x66 cells, two cores, milliseconds, by the
server's copy and by GL's cells on the CPU's renderer.

```
              the server's copy                    GL's cells
              90 letters   every glyph   again     90 letters   every glyph   again
line of 12    6.1          38            5.4       16           50            15
line of 18    10.3         48            9.7       32           71            32
line of 24    15.4         58            14.8      55           105           55
```

- 90 letters are 0.6 ms of it, some 6 µs each. The most a frame can ask for is every glyph the
  font has, 6,842 of Hack's four styles, 32 to 48 ms once; a larger cell takes longer each and a
  screen holds fewer.
- On that desktop, by its GPU, 90 letters are shown at the next refresh at each of the three, the
  size drawn before or not, 7.8 to 8.2 ms. Every glyph takes 53, 58 and 65 ms, once.
- A size come back to is the frame alone. v0.42.0's letters took 5.8, 12.2 and 17.8 ms by the
  copy, at 18 the stretching each time, and 20, 57 and 79 by GL, whose mask had every glyph.
- A window of 80x24 opens and shows its first frame in 47.9 ms by the copy, 48.6 before, and in
  93 by GL's cells, 119 before: the masks of three sizes, 13.6 ms, are made no more.
- Resident memory at rest is what it was, in alterm 95 MB with Mesa's libraries.
- A program's binary grows by what the faces do and 30 KB of code: alterm's, with all four styles,
  by 119 KB to 6.61 MB, vif's by 29 KB to 27.7. A page given a `Face` carries that face too: vif's
  wasm by 441 KB to 42.6 MB, 210 of them compressed.
- On an Android view a pinch's step is a size of its own, where every one from 9 dp up at 420
  dpi was the 12x24: 0.55 ms in Go for a phone's screen of letters at a size not drawn before,
  0.12 at one that was, and 0.03 before, and some 100 KB handed over for 24. The drawer paints
  the view's own pixels, 1.8 times those of 12x24 cells at 16x32.

## The cursor, measured

A frame under a cursor over a screen of letters, `BenchmarkCursor` on Xvfb: v0.43.0, v0.44.0 and a
second copy of v0.43.0 in turn nine times, on two cores of a VM, the medians, milliseconds.

```
                       GL's cells                            the server's copy
                       1920x1080         3840x2160           1920x1080         3840x2160
                       v0.43.0  v0.44.0  v0.43.0  v0.44.0    v0.43.0  v0.44.0  v0.43.0  v0.44.0
the cursor alone changed
a block, moved         21.5     20.8     83.8     87.6       0.084    0.083    0.179    0.184
a bar, moved           21.6     21.0     84.0     81.9       0.084    0.083    0.172    0.184
a block, recolored              20.8              85.1                0.083             0.179
a bar, recolored                20.8              82.5                0.084             0.177
a cell elsewhere changed
no cursor              21.2     21.5     85.1     85.5       0.084    0.088    0.182    0.181
a block                21.4     20.9     83.5     89.7       0.085    0.084    0.200    0.194
an underline           21.6     21.3     86.5     87.3       0.083    0.086    0.188    0.189
a bar                  22.4     21.2     87.2     84.4       0.085    0.086    0.193    0.189
a bar in a color                21.0              84.5                0.085             0.183
hollow                          21.5              81.6                0.087             0.192
hollow in a color               21.4              85.3                0.083             0.187
```

- A cursor in another color is one that moved, by either. The rows v0.43.0 has moved by -5.3 to
  +7.3 % by GL and by -3.1 to +7.1 by the copy, its second copy's by -5.9 to +4.6 and -8.1 to +3.6.
- GL draws on the CPU here, every pixel whatever changed. A pixel looks up the mask for the cursor
  once where it did for an underline and for a bar, at a place set once a frame: 160 million
  instructions a frame of 1920x1080 for 164, counted by cachegrind on one thread. With that place
  worked out at each pixel it took 177, and about 1 % more time.
- `BenchmarkPresent`, seven rounds: the rows that change cells moved by -7.2 to +2.1 %, the second
  copy's by -9.9 to +4.3, their means by -2.3 and -0.7. A frame that changed nothing, of 3,000 a
  run, moved by +0.1 to +2.1 %, and by -1.2 to +2.4.
- A page's draw of 1920x1080 by Chromium's software GL takes 36.3 ms, 36.0 before.

By a GPU's cells on a desktop, v0.43.0, v0.44.0 and a second copy of v0.43.0 in turn, the medians.
With its compositor, which takes a swap in some 8.4 ms, 18 runs of 60 frames, milliseconds a frame:

```
                        1920x1080                  3840x2160
                        v0.43.0  v0.44.0  a copy   v0.43.0  v0.44.0  a copy
the cursor alone changed
a block, moved          8.39     8.49     8.48     8.39     8.55     8.51
a bar, moved            8.32     8.57     8.67     8.48     8.38     8.37
a block, recolored               8.54                       8.41
a bar, recolored                 8.54                       8.59
a cell elsewhere changed
no cursor               8.64     8.46     8.50     8.43     8.47     8.44
a block                 8.50     8.50     8.49     8.43     8.43     8.44
an underline            8.71     8.49     8.49     8.44     8.55     8.55
a bar                   8.34     8.37     8.54     8.39     8.49     8.39
a bar in a color                 8.54                       8.49
hollow                           8.48                       8.48
hollow in a color                8.44                       8.46
BenchmarkPresent
14 % of cells           8.41     8.38     8.31     8.39     8.32     8.25
every cell              8.35     8.49     8.38     8.42     8.47     8.42
scrolled                8.45     8.43     8.35     8.39     8.38     8.45
```

Without it, a frame drawn and finished and never swapped (`WINDOW_BENCH_NO_SWAP=1`), 9 runs of
1,000 frames, microseconds:

```
                        1920x1080                  3840x2160
                        v0.43.0  v0.44.0  a copy   v0.43.0  v0.44.0  a copy
the cursor alone changed
a block, moved          240      227      243      290      281      292
a bar, moved            246      226      237      291      274      288
a block, recolored               225                        279
a bar, recolored                 228                        277
a cell elsewhere changed
no cursor               243      235      236      293      285      292
a block                 239      225      238      290      282      288
an underline            237      230      243      289      284      289
a bar                   242      229      238      292      282      290
a bar in a color                 228                        276
hollow                           234                        280
hollow in a color                228                        282
BenchmarkPresent
14 % of cells           329      320      331      615      611      620
every cell              525      510      522      1361     1352     1364
scrolled                529      513      518      1352     1369     1352
```

- Without it every row of the cursor's that v0.43.0 has takes less, by 1.5 to 8.4 %, the copy's
  between -3.9 and +2.6; `BenchmarkPresent`'s moved by -3.1 to +1.3 %, the copy's by -2.1 to +0.7.
- With it none of v0.44.0's moved past chance: a cursor's by -2.5 to +2.9 %, the copy's by -2.5 to
  +4.2. Those runs are of a build before the last, which told the shader of the cursor's line at
  each frame and not as that changes.
- Ahead of the swap that build took 0.03 to 0.28 ms more in each cursor's row, none past chance. A
  frame there wakes from a wait of 7 ms, and swings by half; without the compositor the last
  build's do not show it.
- A recolored cursor's is a moved one's, either way.

## Measured

`BenchmarkPresent` on a desktop, a GeForce GTX 1060 by NVIDIA's driver 580
under GNOME's XWayland, 1920x1080 at 60 Hz: v0.31.0, v0.32.0 and a second copy
of v0.31.0 in turn nine times, in `gpubench.sh`'s rounds, the medians,
milliseconds a frame. Before is the raster's picture as a texture, which a GPU
showed until v0.32.0, and after is the cells.

```
                     the picture, v0.31.0            the cells, v0.32.0
                     0%     14%    100%   scrolled   0%     14%    100%   scrolled
a frame
1920x1080 12x24      0.084  8.2    8.4    8.4        0.091  8.2    8.3    8.5
3840x2160 12x24      0.15   10.8   19.5   12.2       0.14   8.3    8.4    8.5
3840x2160 24x48      0.071  8.4    8.6    8.5        0.069  8.4    8.3    8.5
1908x1080 18x36      0.070  8.4    8.3    8.3        0.17   8.3    8.4    8.4
3834x2160 18x36      0.14   8.4    9.1    8.3        0.096  8.3    8.2    8.2
without its swap's wait
1920x1080 12x24             3.4    5.5    3.4               1.2    1.9    2.4
3840x2160 12x24             10.6   19.8   12.1              2.3    3.0    3.3
3840x2160 24x48             3.4    5.5    3.7               1.4    2.2    2.0
1908x1080 18x36             2.7    3.1    3.1               1.2    1.6    1.6
3834x2160 18x36             5.1    9.2    5.5               1.7    3.0    3.1
```

- The compositor takes two swaps a refresh, so a frame that swaps takes 8.3 ms
  whatever its work, and a swap of a frame finished early waits out the rest:
  `swap-ns/op`, which v0.32.0's benchmark reports and the lower rows leave out,
  the picture's as v0.32.0 shows it. A frame of 4K cells all changed is 19.8 ms
  of work as a picture and 3.0 as cells: 1.8 the records, 0.4 the planes and
  their uploads, 0.5 the GPU's draw.
- The display is 1920x1080 and its manager holds a larger window to it: a 4K
  frame's cells are all rastered, uploaded or encoded, and the pixels drawn are
  the screen's.
- By the picture and by the server's copy, which v0.32.0 leaves as they were, a
  frame that changed moved by -5.6 to +3.3 % and the control's by -8.0 to +3.3.
  One that changed nothing, 0.02 to 0.17 ms, swings by tens of percent either
  way on a desktop in use, the control's too.
- vif with two bots in a 1440x960 window, two runs of 20 s each way: 27 and 29 %
  of a core by v0.30.0's window, 26 and 25 by this one; the X server's 3 % and
  the compositor's 10 did not move.

The path with no GPU, which v0.32.0 leaves as it was, by `winbench.sh` on Xvfb,
llvmpipe on two threads: v0.31.0, v0.32.0 and a second copy of v0.31.0 in turn
nine times, the medians.

```
                     v0.31.0                         v0.32.0
                     0%     14%    100%   scrolled   0%     14%    100%   scrolled
the server's copy
1920x1080 12x24      0.023  2.4    4.4    1.8        0.023  2.3    4.7    1.9
3840x2160 12x24      0.090  8.6    17.9   6.6        0.089  8.8    17.7   6.8
3840x2160 24x48      0.050  8.0    15.4   6.6        0.052  7.5    15.9   6.7
1908x1080 18x36      0.017  2.3    4.7    1.8        0.017  2.4    4.6    1.9
3834x2160 18x36      0.064  8.9    18.5   6.5        0.062  8.1    17.8   6.6
the picture as a texture
1920x1080 12x24      0.10   11.2   11.8   11.2       0.11   11.3   12.2   11.2
3840x2160 12x24      0.44   42.2   43.0   42.3       0.44   42.2   43.3   41.9
3840x2160 24x48      0.45   40.9   39.4   41.2       0.45   40.1   40.5   41.0
1908x1080 18x36      0.10   14.4   14.6   13.8       0.10   13.9   14.0   13.9
3834x2160 18x36      0.44   52.1   52.0   53.0       0.44   51.5   51.5   51.2
```

- No row moved past the control: v0.32.0's medians lie -8.4 to +7.4 % from
  v0.31.0's and the second copy's -3.1 to +7.5 %, and over all rows the mean
  moved by 0.2 % where the control's moved by 0.4. One row has eight samples,
  the window of its ninth not having opened.

`BenchmarkPresent` through the server's copy on Xvfb, the test binaries of v0.28.0
and v0.29.0 in turn nine times, a second copy of v0.28.0 as the control:
milliseconds a frame, by the share of its cells a frame changed, or for one whose
rows moved up by one. The 0 % is of 3000 frames a run, not 60.

```
                     v0.28.0                         v0.29.0
                     0%     14%    100%   scrolled   0%     14%    100%   scrolled
1920x1080 12x24      0.006  2.1    4.9    5.6        0.005  2.0    3.2    1.6
3840x2160 12x24      0.025  10.0   23.8   22.5       0.025  9.9    14.3   6.1
3840x2160 24x48      0.007  8.9    18.7   17.7       0.006  7.9    14.0   6.7
1908x1080 18x36      0.0025 2.1    4.1    4.1        0.0025 2.2    3.4    1.6
3834x2160 18x36      0.011  10.8   20.2   20.4       0.011  8.6    14.8   6.3
```

- The control moved by 11 % at most, and by 22 in 3834x2160's 14 %: a frame with a
  change in every row is copied as before, and gains by the raster alone.
- GL, llvmpipe on two threads, took 8 to 10 ms at 1920x1080 and 31 to 44 at
  3840x2160 for any frame that changed a cell, before and after: its cost is its
  draw.
- Two rows far apart, a line typed near the top and a clock at the foot, were
  copied with all between them: 1.9 ms at 1920x1080 and 0.10 since, 7.8 and 0.26
  at 3840x2160.
- alterm in a 1920x1080 window, a line of a log every 16 ms, three runs of 10 s:
  its window took 19 % of a core and the X server 15, 11 and 6 since.
- On Windows, under Wine 9.0 at 1920x1080 with a profile running, three runs: a
  frame that changed nothing took 0.91 ms and takes 0.20, one that changed every
  cell 4.4 and 2.4, one that scrolled 4.6 and 2.1.

The raster's part, `BenchmarkRasterFlush`, 120x40 cells, pinned, the least of
fifteen runs each in turn: microseconds a frame.

```
                     v0.28.0                         v0.29.0
                     0%     14%    100%   scrolled   0%     14%    100%   scrolled
12x24, not scaled    1.1    294    1986   1990       1.1    172    934    761
18x36                1.1    502    3443   3383       1.1    399    2267   1647
```

- Finding no scroll is 1.2 µs of that, and in 320x90 cells 2.7, or 3.1 where the
  rows differ in their last column alone.
- A cell drawn gains by four pixels stored at a time, and by two colors mixed for
  it, not 65, where it is the font's own size or a whole multiple of it.
- v0.30.0 draws the cursor over its cells and not as one of them. Measured so
  against v0.29.0, the least moved by -9 to +5 %, where a second copy of v0.29.0
  moved by -10 to +21. A frame whose cursor alone moved takes 3.0 µs at 12x24 as a
  block, as before, and 2.4 as a line.
- v0.37.0 finds a glyph by its block of 64 code points, where v0.36.1 searched for it, in
  a file of Hack's with 1,669 runes more. The records of a 240x66 frame with every cell
  changed, `BenchmarkTextureFrame`, take 249 µs where they took 443, the least of nine
  runs in turn, and a frame of `BenchmarkRasterFlush` 1.3 to 3.8 % fewer instructions.
  `BenchmarkPresent` on Xvfb, six runs in turn: +0.4 % over the rows that change cells,
  a second copy of v0.36.1 -1.0.

Why the server copies where GL draws on the CPU: v0.19.0 through GL against the
release after it through the copy, measured the same way, a second copy of v0.19.0
finding no change.

```
                     v0.19.0, GL              the server's copy
                     0%     14%    100%       0%      14%    100%
1920x1080 12x24     0.19   14.4    15.5      0.038    3.3     8.5
3840x2160 12x24     0.55   57.2    65.9      0.14    17.8    32.3
3840x2160 24x48     0.49   51.6    50.1      0.11    15.6    26.6
1908x1080 18x36     0.19   17.1    17.1      0.035    3.0     7.9
3834x2160 18x36     0.54   63.2    61.7      0.12    16.0    29.5
```

- GL's time ends at `glFinish`, before the server takes llvmpipe's frame; the
  copy's ends once the server has it, so its gain is the least it is.
- GL's own path did not move in any row.
- vif with two bots in a 1440x960 window under openbox, 20 s, two runs: vif took
  87 % of a core and the X server 22 % by llvmpipe, 20 and 10 % copied. Over
  `ssh -X` on one machine, one run: 89 and 30 against 25 and 13, ssh's own 85 to
  93 % either way, both at 60 frames a second.
- MIT-SHM was measured and not taken. A whole frame put and waited on took 2.1 to
  2.4 ms at 1080p by `XPutImage`, 1.8 to 2.0 by `XShmPutImage` with the raster
  copied into the segment, and 1.0 drawn in it, which `glyph.Raster` cannot do;
  at 4K, 11 to 13, 13 to 15 and 4.4 to 6.1. Over ssh no segment is shared.
