//go:build linux || freebsd

package window

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/glyph"
)

// wayland is a Window on a Wayland compositor. The window's own surface is its backdrop, a
// pixel the compositor stretches, and the cells are on a surface over it that is whole pixels
// of the screen at any scale, so wherever the compositor rounds the window's edges to, no
// pixel of a cell's is stretched. Sizes are logical, the compositor's, but where said.
type wayland struct {
	*Window
	compositor

	surfaces, subsurfaces, shm, shells, views uintptr // what makes the rest
	patch                                             // the window's own surface, its backdrop
	shell, toplevel                           uintptr // which makes a window of it
	cells, cellsView, over                    uintptr // the cells' surface, and what places it over the window's
	bell                                      uintptr // 0 where the compositor has none
	drawsBars                                 bool    // the compositor may draw the title bar
	bar                                       *bar    // the window's own, nil until it has had one
	crown                                     int     // how high that is over the cells, 0 for none now
	title                                     string
	method                                    method
	letters                                   *glyph.Textures // the bar's and the method's, apart from the cells', whose drawer keeps count of its own

	width, height int              // the window's, less a bar of its own
	want          [2]int           // the grid it opens for
	loose         [2]int           // its size where the compositor leaves that to it, 0 for none so far
	ours          bool             // which it does
	per           float64          // Config.Scale
	scale         ratio            // the screen's
	exact         int              // which the compositor named in 120ths, 0 for not
	onto          map[uintptr]bool // the screens it is on

	ask     asked  // what the compositor asked for last
	asked   bool   // which the window has not done yet
	answer  uint32 // what it has, and has not told the compositor of, 0 for all told
	due     bool   // the window's surface has something to commit
	moved   bool   // and the cells' another size or place
	shown   bool   // which has shown a frame
	settled bool   // Open reported the grid: another is posted
	going   bool   // the window was not told to stop while posting
	frames  int    // the frames handed to the compositor

	seat
}

// asked is what a compositor asks a window to be
type asked struct {
	serial        uint32
	width, height int    // 0 for as the window will
	full, grown   bool   // in full screen, and maximized
	held          bool   // in any state whose size is the compositor's own
	active        bool   // the window in use
	most          [2]int // as large as the compositor would have it, 0 for whatever
	bare          bool   // the title bar is left to the window
	can           capable
}

func newWayland(w *Window) *wayland {
	y := &wayland{Window: w, ask: asked{can: capable{true, true, true}}, letters: glyph.NewTextures(w.font), per: w.density, scale: ratio{1, 1}, ours: true, going: true, onto: map[uintptr]bool{}}
	w.way, w.detectable, w.calls = y, true, make(chan func())
	return y
}

// open connects, shows the window as its backdrop and starts what draws the cells
func (y *wayland) open(cfg Config) error {
	if err := y.connect(); err != nil {
		return err
	}
	err := y.create(cfg)
	if err == nil {
		y.presenter, err = newPresenter(y.Window)
	}
	if err != nil {
		y.release()
		return err
	}
	y.recell()
	return nil
}

// create makes the window and maps it, with nothing yet to show frames in it, or says what
// the compositor lacks
func (y *wayland) create(cfg Config) error {
	for _, need := range []struct {
		to          *uintptr
		name        string
		least, most uint32
	}{{&y.surfaces, "wl_compositor", 4, 4}, {&y.subsurfaces, "wl_subcompositor", 1, 1}, {&y.shm, "wl_shm", 1, 1},
		{&y.shells, "xdg_wm_base", 1, 5}, {&y.views, "wp_viewporter", 1, 1}} {
		if y.globals[need.name][1] < need.least {
			return fmt.Errorf("window: the Wayland compositor has no %s of version %d", need.name, need.least)
		}
		*need.to = y.bind(need.name, need.most)
	}
	if cfg.NoRefreshWait {
		y.gap = frameGap
	}
	y.want = [2]int{cfg.Cols, cfg.Rows}
	y.hear(y.shells, func(_ uint32, a *wlArgs) { y.send(y.shells, 3, a.uint(0)) }) // a ping's pong

	y.surface, y.cells = y.make(y.surfaces, 0, "wl_surface", 0), y.make(y.surfaces, 0, "wl_surface", 0)
	y.view, y.cellsView = y.make(y.views, 1, "wp_viewport", 0, y.surface), y.make(y.views, 1, "wp_viewport", 0, y.cells)
	y.over = y.make(y.subsurfaces, 1, "wl_subsurface", 0, y.cells, y.surface)
	y.send(y.over, 5) // each frame shows by itself
	// The pointer is the window's alone, and nothing shows through either surface
	none, all := y.make(y.surfaces, 1, "wl_region", 0), y.make(y.surfaces, 1, "wl_region", 0)
	y.send(all, 1, 0, 0, math.MaxInt32, math.MaxInt32)
	y.send(y.cells, 5, none)
	y.send(y.cells, 4, all)
	y.send(y.surface, 4, all)
	y.destroy(none, 0)
	y.destroy(all, 0)
	if y.measures = y.bind("zxdg_output_manager_v1", 1); y.measures != 0 {
		for output, s := range y.screens {
			y.measure(output, s)
		}
	}
	if scales := y.bind("wp_fractional_scale_manager_v1", 1); scales != 0 {
		y.hear(y.make(scales, 1, "wp_fractional_scale_v1", 0, y.surface), func(_ uint32, a *wlArgs) { y.exact = a.int(0) })
	}
	y.hear(y.surface, func(event uint32, a *wlArgs) { // it enters a screen, or leaves one
		if y.onto[a.proxy(0)] = true; event != 0 {
			delete(y.onto, a.proxy(0))
		}
	})

	y.shell = y.make(y.shells, 2, "xdg_surface", 0, y.surface)
	y.hear(y.shell, func(_ uint32, a *wlArgs) { y.ask.serial, y.asked = a.uint(0), true })
	y.toplevel = y.make(y.shell, 1, "xdg_toplevel", 0)
	y.hear(y.toplevel, y.told)
	if bars := y.bind("zxdg_decoration_manager_v1", 1); bars != 0 {
		const byCompositor = 2
		drawn := y.make(bars, 1, "zxdg_toplevel_decoration_v1", 0, y.toplevel)
		y.hear(drawn, func(_ uint32, a *wlArgs) { y.ask.bare = a.uint(0) != byCompositor })
		y.send(drawn, 1, byCompositor)
		y.drawsBars = true
	}
	y.setTitle(cfg.Title)
	y.send(y.toplevel, 3, wireText(classOf(cfg.Class)))
	if cfg.Fullscreen {
		y.askFullscreen(true)
	} else if cfg.Maximized {
		y.send(y.toplevel, 9)
	}
	y.bell = y.bind("xdg_system_bell_v1", 1)
	y.listen()

	y.send(y.surface, 6) // with nothing in it, which asks what to be
	if !y.until(wlWait, func() bool { return y.asked }) {
		return errCompositor
	}
	y.follow()
	y.flush()
	return nil
}

// told takes what the compositor asks the window to be, for its surface's configure to end,
// or its close
func (y *wayland) told(event uint32, a *wlArgs) {
	const maximized, fullscreen, activated, tiledLeft, tiledBottom = 1, 2, 4, 5, 8
	const menu, maximize, minimize = 1, 2, 4
	switch event {
	case 0:
		states := a.words(2)
		y.ask.width, y.ask.height = max(a.int(0), 0), max(a.int(1), 0)
		y.ask.full, y.ask.grown = slices.Contains(states, fullscreen), slices.Contains(states, maximized)
		y.ask.active = slices.Contains(states, activated)
		y.ask.held = y.ask.full || y.ask.grown || slices.ContainsFunc(states, func(s uint32) bool { return s >= tiledLeft && s <= tiledBottom })
	case 1:
		y.going = y.post(terminal.Event{Type: terminal.EventClosed}) && y.going
	case 2:
		y.ask.most = [2]int{a.int(0), a.int(1)}
	case 3:
		can := a.words(0)
		y.ask.can = capable{slices.Contains(can, menu), slices.Contains(can, maximize), slices.Contains(can, minimize)}
	}
}

// follow brings the window to what the compositor asked last: its size, the cell the screen's
// scale gives and the grid of them. The answer goes with the frame drawn so, or by itself.
// False once the window was told to stop while posting the grid.
func (y *wayland) follow() bool {
	scale := y.scaled()
	if !y.asked && scale == y.scale && y.width > 0 {
		return y.dress()
	}
	recelled := false
	if scale != y.scale {
		y.scale = scale
		y.mu.Lock() // for SetCell, on whatever goroutine
		y.density = y.per * scale.float()
		y.mu.Unlock()
		recelled = y.setCell(y.Cell())
	}
	// Less a bar of the window's own, which goes over what follows
	was, crown := y.crown, y.crowned()
	less := func(n int) int {
		if n <= 0 {
			return n
		}
		return max(n-crown, 1)
	}
	askW, askH := y.ask.width, less(y.ask.height)
	if y.crown = crown; crown != was {
		y.bound()
	}
	if y.asked {
		y.stated(y.ask.full, y.ask.grown)
		y.ours = !y.ask.held && (askW == 0 || askH == 0 || y.ours && askW == y.width && askH == y.height)
		y.due, y.answer = true, y.ask.serial
	}
	width, height := y.width, y.height
	loose := y.loose
	if loose[0] == 0 || !y.settled { // as one that opened maximized has none until it is given back its size
		loose = [2]int{y.spans(y.want[0], y.cw, y.ask.most[0]), y.spans(y.want[1], y.ch, less(y.ask.most[1]))}
	}
	switch {
	case y.ours && !y.settled:
		width, height = loose[0], loose[1]
	case !y.asked: // of another scale, the window as large as it was
		height = max(height+was-crown, 1)
	case y.ours:
		if askW == 0 || askH == 0 {
			width, height = loose[0], loose[1]
		}
	case y.ask.held || wlVersion(y.shells) < 2: // which tells no window that it is tiled
		width, height = cmp.Or(askW, loose[0]), cmp.Or(askH, loose[1])
	case askW != y.width || askH != y.height: // an edge dragged, which stops at whole cells
		width, height = y.spans(math.MaxInt32, y.cw, askW), y.spans(math.MaxInt32, y.ch, askH)
	}
	if y.asked = false; !y.ask.held {
		y.loose = [2]int{width, height}
	}
	if width != y.width || height != y.height || recelled || y.sized() != [2]int{y.winW, y.winH} {
		y.width, y.height = width, height
		y.moved, y.due = true, true
		size := y.sized()
		if y.winW, y.winH = size[0], size[1]; y.win != 0 {
			wlEGLResize(y.win, int32(y.winW), int32(y.winH), 0, 0)
			if g, ok := y.presenter.(interface{ resurface(*Window) error }); ok && !y.shown {
				g.resurface(y.Window)
			}
		}
	}
	switch {
	case recelled && y.presenter != nil && y.shown:
		return y.refit() && y.dress()
	case recelled && y.presenter != nil:
		y.recell()
	case y.moved && y.cut:
		y.present()
	case y.moved:
		y.draw()
	}
	return y.dress() && (!y.regrid() || !y.settled || y.postGrid())
}

// scaled is the scale of the window's screen: as the compositor names it, which may be rounded
// where the size of a screen it is on tells it whole; or by none that names one the largest of
// its screens', which the compositor shrinks on the others
func (y *wayland) scaled() ratio {
	largest := 0
	for output := range y.onto {
		s := y.screens[output]
		if s == nil {
			continue
		}
		if r, ok := s.ratio(); ok && (ratio{r.pixels * scaleOne, r.to}).of(1) == y.exact {
			return r
		}
		largest = max(largest, s.scale)
	}
	switch {
	case y.exact > 0:
		return ratio{y.exact, scaleOne}.least()
	case largest > 0:
		return ratio{largest, 1}
	}
	return y.scale
}

// whole is the size of the cells' surface along n logical pixels of the window's: the largest
// that is whole pixels of the screen, or at a scale that has none so near the nearest to that
func (y *wayland) whole(n int) int { return y.scale.whole(n, -1, 1) }

// sized is the cells' surface in pixels of the screen
func (y *wayland) sized() [2]int {
	return [2]int{y.scale.of(y.whole(y.width)), y.scale.of(y.whole(y.height))}
}

// spans is the least size that holds n cells of size pixels each, or as many as fit in most,
// one at least; most 0 is no bound
func (y *wayland) spans(n, size, most int) int {
	if most > 0 {
		n = min(n, y.scale.of(y.whole(most))/size)
	}
	need := max(n, 1) * size
	for l := need * y.scale.to / y.scale.pixels; ; l++ {
		if y.scale.of(y.whole(l)) >= need {
			return l
		}
	}
}

// dress commits the window's own surface where that has something to say: that it is as the
// compositor asked, its size, its backdrop. True, for who asks to go on.
func (y *wayland) dress() bool {
	if !y.due {
		return true
	}
	if y.due = false; y.answer != 0 {
		y.send(y.shell, 4, y.answer)
		y.answer = 0
	}
	if y.bar != nil {
		y.dressBar()
	}
	y.dressMethod()
	y.fill(&y.patch, y.back, y.width, y.height)
	y.send(y.view, 2, y.width, y.height)
	y.send(y.surface, 6)
	return true
}

// fill gives a patch a pixel of a color to be stretched, or on the CPU's compositor, which fades
// a pixel it stretches to nothing at its edge, as many as its size takes
func (y *wayland) fill(p *patch, c color.RGB, width, height int) {
	size := [2]int{1, 1}
	if _, gpu := y.globals["zwp_linux_dmabuf_v1"]; !gpu { // which takes no GPU's memory
		size = [2]int{y.scale.of(width), y.scale.of(height)}
	}
	if p.picture != nil && p.color == c && size == [2]int{p.picture.width, p.picture.height} {
		return
	}
	b, err := y.buffer(y.shm, size[0], size[1], xrgb8888)
	if err != nil {
		return // as it was
	}
	for i := 0; i < len(b.pix); i += 4 {
		b.pix[i], b.pix[i+1], b.pix[i+2] = c.B, c.G, c.R
	}
	p.color = c
	y.attach(p, b)
}

// attach gives a patch another picture, from its next commit on
func (y *wayland) attach(p *patch, b *buffer) {
	if p.picture != nil {
		y.finish(p.picture)
	}
	p.picture, b.held = b, true
	y.send(p.surface, 1, b.proxy, 0, 0)
	y.send(p.surface, 9, 0, 0, b.width, b.height)
}

// commit has do hand the compositor a frame drawn on the cells' surface, together with what
// the window's own has to say, and hears when it is on screen
func (y *wayland) commit(do func() bool) bool {
	if y.moved {
		y.moved, y.due = false, true
		width, height := y.whole(y.width), y.whole(y.height)
		y.send(y.cellsView, 2, width, height)
		inset := y.inset()
		y.send(y.over, 1, inset[0], inset[1])
	}
	together := y.due
	if together {
		y.send(y.over, 4) // held back until the window's own surface commits
	}
	y.frames++
	y.shown = true
	frame := y.frames
	y.after(y.make(y.cells, 3, "wl_callback", 0), func() {
		if frame == y.frames {
			y.unshown = false
		}
	})
	done := do()
	y.unshown = done
	if together {
		y.dress()
		y.send(y.over, 5)
	}
	y.flush()
	return done
}

// recolored has a backdrop that is new go with the next commit, and reports whether the
// window shows any of it past the cells' surface
func (y *wayland) recolored() bool {
	y.due = true
	return y.whole(y.width) < y.width || y.whole(y.height) < y.height
}

// present shows the newest frame, and until there is one the window's backdrop
func (y *wayland) present() {
	y.mu.Lock()
	if y.shown || y.frameW > 0 {
		y.mu.Unlock()
		y.Window.present()
		return
	}
	y.takeEdge()
	y.edged, y.due = false, y.due || y.edged
	y.mu.Unlock()
	y.dress()
	y.flush()
}

func (y *wayland) draw() {
	if y.shown {
		y.Window.draw()
	}
}

// recell hands the presenter the cell a zoom or the scale left, and the compositor what the
// least window is of it
func (y *wayland) recell() {
	y.presenter.cell(y.Window)
	y.bound()
}

// bound tells the compositor the least size of the window: a cell, under the bar it has
func (y *wayland) bound() { y.send(y.toplevel, 8, y.spans(1, y.cw, 0), y.spans(1, y.ch, 0)+y.crown) }

// settle takes the size and the scale the window has once it is on screen. A compositor sizes
// a tile as the window is mapped, by the time it answered twice, and may name the scale only
// as it shows it on a screen, which a window opened out of sight waits for no longer than X's.
func (y *wayland) settle(bool) {
	for range 2 {
		y.answered()
		y.follow()
	}
	y.until(settleQuiet, func() bool { return len(y.onto) > 0 })
	y.answered()
	y.follow()
	y.flush()
	y.settled, y.lost = true, y.gone
}

// pump runs what the compositor sent, and brings the window to what it asked for
func (y *wayland) pump() bool {
	for y.going && !y.gone && y.read(0) {
	}
	if y.lost = y.gone; y.lost {
		return false
	}
	y.going = y.going && y.follow()
	y.attend()
	y.flush()
	return y.going
}

// release closes the window and what draws in it. Of a compositor that went what GL holds is
// left to it, as a driver may call on its connection.
func (y *wayland) release() {
	if y.lost = y.lost || y.gone; y.lost {
		compositors.Delete(y.id)
	}
	if y.display == 0 || y.lost {
		return
	}
	if y.presenter != nil {
		y.presenter.release()
		y.presenter = nil
	}
	if y.win != 0 {
		wlEGLDestroy(y.win)
		y.win = 0
	}
	y.unseat()
	all := []*patch{&y.patch, &y.method.over}
	if y.bar != nil {
		all = append(all, &y.bar.strip, &y.bar.ground, &y.bar.shade)
	}
	for _, p := range all {
		if p.picture != nil {
			y.free(p.picture)
		}
	}
	y.flush()
	y.close()
}

func (y *wayland) descriptor() int32 { return wlFd(y.display) }

// gpu starts EGL on the connection, for a surface of GL's that is the cells'
func (y *wayland) gpu() (*gpu, error) {
	if way.noEGL != nil {
		return nil, way.noEGL
	}
	if y.win == 0 {
		y.win = wlEGLCreate(y.cells, int32(y.winW), int32(y.winH))
	}
	return startGPU(eglPlatformWayland, y.display)
}

func (y *wayland) copier() (presenter, error) { return &shared{way: y}, nil }

// wireMost bounds a text a request carries, 4096 bytes with all the rest of it
const wireMost = 1024

// wireText is s as a request takes it: UTF-8 to its first NUL, no longer than that
func wireText(s string) string {
	s, _, _ = strings.Cut(strings.ToValidUTF8(s, "\ufffd"), "\x00")
	if end := wireMost; len(s) > end {
		for !utf8.RuneStart(s[end]) {
			end--
		}
		s = s[:end]
	}
	return s
}

func (y *wayland) setTitle(title string) {
	y.title, y.due = title, y.due || y.crown > 0
	y.send(y.toplevel, 2, wireText(title))
}

// askFullscreen asks the compositor for full screen, on whatever screen it will, or back
func (y *wayland) askFullscreen(on bool) {
	if on {
		y.send(y.toplevel, 11, uintptr(0))
	} else {
		y.send(y.toplevel, 12)
	}
}

func (y *wayland) minimize() { y.send(y.toplevel, 13) }

func (y *wayland) ring() {
	if y.bell != 0 {
		y.send(y.bell, 1, y.surface)
	}
}
