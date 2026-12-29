//go:build linux || freebsd

package window

import (
	"math"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/glyph"
)

// bar is what a Wayland window draws of itself where the compositor draws no title bar, as
// GNOME: over the cells a strip with the title and the buttons, under both a ground of the
// strip's color with a line of it around the window, and under all a shadow, on whose margin the
// pointer drags the window's edges. Each shows with the window's own surface's next commit.
type bar struct {
	shade, ground, strip patch
	letters              *glyph.Textures // the title's, apart from the cells', whose drawer keeps count of its own
	drawn                look            // the strip as its picture has it
	shaded               shadow          // and the shadow

	part    uintptr // the surface the pointer is in, the strip's or the shadow's, 0 for neither
	x, at   float64 // and where there
	entered uint32  // by which its shape is set
	shape   pointerShape
	hover   button // the one it is over
	armed   button // and the one a press is on
	pressed uint32 // when the strip was last pressed, in ms, 0 for not of late
}

// patch is a surface at a place under or over the window's own, and its picture
type patch struct {
	surface, view, place uintptr
	picture              *buffer
	color                color.RGB
}

// look is all a strip's picture is drawn from
type look struct {
	title         string
	width, height int // in pixels
	scale         ratio
	back          color.RGB
	hover         button
	can           capable
	active, grown bool
}

// shadow is all a shadow's picture is drawn from
type shadow struct {
	width, height int
	dark          bool
}

// button is one of the strip's, from its right end on
type button int

const (
	noButton button = iota
	closes
	grows
	hides
)

// capable is what a compositor does for a window: show its menu, maximize and minimize it
type capable struct{ menu, grow, hide bool }

// The bar in logical pixels: as high as the most, the cell of its letters, the shadow's width, how
// far from the window its edges take the pointer and from a corner on both of them, and the time
// in ms within which a second press is a double click
const (
	barMost, barLetter = 38, 20
	shadeWide, grip    = 24, 10
	cornerLong         = 20
	doublePress        = 400
)

// crowned is how high a bar the window has over its cells, 0 where the compositor draws one or
// the window is in full screen
func (y *wayland) crowned() int {
	if y.ask.full || y.drawsBars && !y.ask.bare {
		return 0
	}
	if y.bar == nil {
		y.bar = &bar{letters: glyph.NewTextures(y.font), ground: y.piece(), shade: y.piece(), strip: y.piece()}
		y.send(y.bar.ground.place, 3, y.surface)
		y.send(y.bar.shade.place, 3, y.bar.ground.surface)
		none := y.make(y.surfaces, 1, "wl_region", 0)
		y.send(y.bar.ground.surface, 5, none) // the pointer goes through to the shadow
		y.destroy(none, 0)
	}
	return y.whole(barMost)
}

// piece is a surface of the bar's, with no picture yet
func (y *wayland) piece() (p patch) {
	p.surface = y.make(y.surfaces, 0, "wl_surface", 0)
	p.view = y.make(y.views, 1, "wp_viewport", 0, p.surface)
	p.place = y.make(y.subsurfaces, 1, "wl_subsurface", 0, p.surface, y.surface)
	return p
}

// lay places a patch on the window and commits it, to show with the window's own commit
func (y *wayland) lay(p *patch, left, top, width, height int) {
	y.send(p.place, 1, left, top)
	y.send(p.view, 2, width, height)
	y.send(p.surface, 6)
}

// lift takes a patch away
func (y *wayland) lift(p *patch) {
	if p.picture != nil {
		y.finish(p.picture)
		p.picture = nil
		y.send(p.surface, 1, uintptr(0), 0, 0)
		y.send(p.surface, 6)
	}
}

// dressBar brings the bar to the window as it is, the picture of each part drawn where what it
// shows is new, and tells the compositor what of all that is the window
func (y *wayland) dressBar() {
	b := y.bar
	height := y.height + y.crown
	y.send(y.shell, 3, 0, -y.crown, y.width, height)
	if y.crown == 0 {
		y.lift(&b.strip)
		y.lift(&b.ground)
		y.lift(&b.shade)
		return
	}
	ground, _ := y.ask.inks(y.back)
	line := 1
	if y.ask.held { // against a screen's edge, or another window's
		line = 0
	}
	y.fill(&b.ground, ground, y.width+2*line, height+2*line)
	y.lay(&b.ground, -line, -y.crown-line, y.width+2*line, height+2*line)

	across := y.whole(y.width)
	now := look{y.title, y.scale.of(across), y.scale.of(y.crown), y.scale, y.back, b.hover, y.ask.can, y.ask.active, y.ask.grown}
	if b.strip.picture == nil || now != b.drawn {
		if picture, err := y.buffer(y.shm, now.width, now.height, xrgb8888); err == nil {
			y.drawStrip(picture, now)
			y.attach(&b.strip, picture)
			b.drawn = now
		}
	}
	y.lay(&b.strip, (y.width-across)/2, -y.crown, across, y.crown)

	if y.ask.grown {
		y.lift(&b.shade)
		return
	}
	if cast := (shadow{y.width, height, !y.ask.held}); b.shade.picture == nil || cast != b.shaded {
		y.castShade(&b.shade, cast)
		b.shaded = cast
		edges := y.make(y.surfaces, 1, "wl_region", 0)
		y.send(edges, 1, shadeWide-grip, shadeWide-grip, y.width+2*grip, height+2*grip)
		y.send(b.shade.surface, 5, edges)
		y.destroy(edges, 0)
	}
	y.lay(&b.shade, -shadeWide, -y.crown-shadeWide, y.width+2*shadeWide, height+2*shadeWide)
}

// inks are the bar's ground and what is drawn on it: the backdrop's own color set off from it a
// little, more where the window is the one in use, so a bar goes with what a program shows
func (a asked) inks(back color.RGB) (ground, ink color.RGB) {
	to := color.RGB{R: 255, G: 255, B: 255}
	if color.Luma(back) >= 128 {
		to = color.RGB{}
	}
	if a.active {
		return color.Lerp(back, to, 0.17), color.Lerp(back, to, 0.9)
	}
	return color.Lerp(back, to, 0.1), color.Lerp(back, to, 0.5)
}

// buttons are those the strip has, from its right end on
func (c capable) buttons() []button {
	all := []button{closes}
	if c.grow {
		all = append(all, grows)
	}
	if c.hide {
		all = append(all, hides)
	}
	return all
}

// drawStrip draws the title, in the middle and as much of it as there is room for, and the
// buttons, each as wide as the strip is high
func (y *wayland) drawStrip(b *buffer, now look) {
	ground, ink := y.ask.inks(now.back)
	for i := 0; i < len(b.pix); i += 4 {
		b.pix[i], b.pix[i+1], b.pix[i+2] = ground.B, ground.G, ground.R
	}
	unit := now.scale.float()
	all := now.can.buttons()
	for i, one := range all {
		middle := b.width - i*b.height - b.height/2
		disc := color.Lerp(ground, ink, 0.1)
		if one == now.hover {
			disc = color.Lerp(ground, ink, 0.25)
		}
		b.stroke(middle, b.height/2, 0, 0, 0, 0, 24*unit, disc)
		thick := max(math.Round(1.4*unit), 1)
		for _, l := range one.lines(now.grown) {
			r := func(v float64) float64 { return math.Round(v * unit) }
			b.stroke(middle, b.height/2, r(l[0]), r(l[1]), r(l[2]), r(l[3]), thick, ink)
		}
	}

	a := y.font.Strike(now.scale.of(barLetter))
	room := (b.width - 2*len(all)*b.height) / a.Width
	cells := titleCells(now.title, room, ink, ground)
	if len(cells) == 0 || a.Height > b.height {
		return
	}
	r := y.bar.letters.At(a).Raster()
	r.SetBGRA(true)
	r.DrawIn(b.pix[((b.height-a.Height)/2*b.width+(b.width-len(cells)*a.Width)/2)*4:], b.width*4)
	r.Flush(cells, len(cells), 1)
}

// titleCells are the cells of a title, cut to room for them with an ellipsis behind what is left
func titleCells(title string, room int, ink, ground color.RGB) (cells []terminal.Cell) {
	for _, r := range typeable(title) {
		cell := terminal.Cell{Rune: r, Fg: ink, Bg: ground, Attrs: terminal.AttrBold}
		switch terminal.RuneWidth(r) {
		case 1:
			cells = append(cells, cell)
		case 2:
			cell.Attrs |= terminal.AttrWide
			cells = append(cells, cell, terminal.Cell{Fg: ink, Bg: ground, Attrs: terminal.AttrBold | terminal.AttrSpacer})
		}
	}
	if len(cells) <= room {
		return cells
	}
	if room < 4 {
		return nil
	}
	if room--; cells[room].Attrs&terminal.AttrSpacer != 0 { // no half of a pair
		room--
	}
	return append(cells[:room], terminal.Cell{Rune: '…', Fg: ink, Bg: ground, Attrs: terminal.AttrBold})
}

// lines are a button's sign, in logical pixels from its middle: a line at the foot, a square, or
// two, one behind the other, for a window that is maximized, and a cross
func (b button) lines(grown bool) [][4]float64 {
	switch {
	case b == closes:
		return [][4]float64{{-4, -4, 4, 4}, {4, -4, -4, 4}}
	case b == hides:
		return [][4]float64{{-4, 4, 4, 4}}
	case grown:
		return [][4]float64{{-4, -2, 2, -2}, {2, -2, 2, 4}, {2, 4, -4, 4}, {-4, 4, -4, -2}, {-2, -4, 4, -4}, {4, -4, 4, 2}}
	}
	return [][4]float64{{-4, -4, 4, -4}, {4, -4, 4, 4}, {4, 4, -4, 4}, {-4, 4, -4, -4}}
}

// stroke draws a line between two points, thick pixels thick with round ends, each pixel by the
// share of it covered: points are from the corner of the pixel x, y, or for a thickness that is
// odd from its middle, so an upright line is sharp
func (b *buffer) stroke(x, y int, x0, y0, x1, y1, thick float64, c color.RGB) {
	mid := math.Mod(thick, 2) / 2
	reach := int(thick/2) + 2
	left, right := int(min(x0, x1))-reach, int(max(x0, x1))+reach
	for py := int(min(y0, y1)) - reach; py <= int(max(y0, y1))+reach; py++ {
		for px := left; px <= right; px++ {
			if x+px < 0 || x+px >= b.width || y+py < 0 || y+py >= b.height {
				continue
			}
			dx, dy := float64(px)+0.5-mid-x0, float64(py)+0.5-mid-y0
			along := 0.0
			if long := (x1-x0)*(x1-x0) + (y1-y0)*(y1-y0); long > 0 {
				along = min(max((dx*(x1-x0)+dy*(y1-y0))/long, 0), 1)
			}
			share := min(max(thick/2+0.5-math.Hypot(dx-along*(x1-x0), dy-along*(y1-y0)), 0), 1)
			p := b.pix[((y+py)*b.width+x+px)*4:]
			mixed := color.Lerp(color.RGB{R: p[2], G: p[1], B: p[0]}, c, share)
			p[0], p[1], p[2] = mixed.B, mixed.G, mixed.R
		}
	}
}

// castShade draws a shadow an eighth of its size, which the compositor stretches, or one of
// nothing for a window that lies against others
func (y *wayland) castShade(p *patch, cast shadow) {
	const texel, most = 8, 0.45
	picture, err := y.buffer(y.shm, (cast.width+2*shadeWide+texel-1)/texel, (cast.height+2*shadeWide+texel-1)/texel, argb8888)
	if err != nil {
		return
	}
	if cast.dark {
		fall := func(i, texels, size int) float64 { // along one side, 0 at the shadow's edge and 1 under the window
			at := (float64(i)+0.5)*float64(size+2*shadeWide)/float64(texels) - shadeWide
			part := min(max((min(at, float64(size)-at)+shadeWide)/shadeWide, 0), 1)
			return part * part
		}
		for ty := range picture.height {
			down := fall(ty, picture.height, cast.height)
			for tx := range picture.width {
				picture.pix[(ty*picture.width+tx)*4+3] = uint8(255 * most * down * fall(tx, picture.width, cast.width))
			}
		}
	}
	y.attach(p, picture)
}

// pointerShape is a pointer by its number in the cursor shape's protocol, and by its names in a
// theme, today's and the one of old
type pointerShape struct {
	number uint32
	names  [2]string
}

var arrow = pointerShape{1, [2]string{"default", "left_ptr"}}

// edge is one of the window's by its number for the compositor, 0 for none, and the pointer over it
type edge struct {
	number uint32
	shape  pointerShape
}

// edges are the window's by where they are, from its upper left corner on
var edges = [3][3]edge{
	{{5, pointerShape{21, [2]string{"nw-resize", "top_left_corner"}}}, {1, pointerShape{19, [2]string{"n-resize", "top_side"}}},
		{9, pointerShape{20, [2]string{"ne-resize", "top_right_corner"}}}},
	{{4, pointerShape{25, [2]string{"w-resize", "left_side"}}}, {0, arrow}, {8, pointerShape{18, [2]string{"e-resize", "right_side"}}}},
	{{6, pointerShape{24, [2]string{"sw-resize", "bottom_left_corner"}}}, {2, pointerShape{22, [2]string{"s-resize", "bottom_side"}}},
		{10, pointerShape{23, [2]string{"se-resize", "bottom_right_corner"}}}},
}

// steer takes a pointer's event where it is the bar's: a drag of the strip moves the window, two
// presses maximize it or give it back its size, the right button asks for its menu, and a drag of
// an edge sizes it; false for one of the window's own
func (y *wayland) steer(event uint32, a *wlArgs) bool {
	b := y.bar
	switch {
	case b == nil:
		return false
	case event == 0:
		if b.part = a.proxy(1); b.part != b.strip.surface && b.part != b.shade.surface {
			b.part = 0
			return false
		}
		b.entered, b.shape = a.uint(0), pointerShape{}
		b.x, b.at = a.fixed(2), a.fixed(3)
	case b.part == 0:
		return false
	case event == 1:
		b.part, b.armed = 0, noButton
	case event == 2:
		b.x, b.at = a.fixed(1), a.fixed(2)
	case event == 3:
		y.serial = a.uint(0)
		y.click(a.uint(1), a.uint(2), a.uint(3) != 0)
	}
	over := noButton
	if b.part == b.strip.surface {
		over = y.buttonAt()
	}
	if over != b.hover {
		b.hover, y.due = over, true
	}
	if b.part != 0 && y.edgeAt().shape != b.shape {
		b.shape = y.edgeAt().shape
		y.aim(b.entered, b.shape)
	}
	return true
}

// buttonAt is the button under the pointer in the strip, from which a drag may have gone
func (y *wayland) buttonAt() button {
	all, from := y.ask.can.buttons(), float64(y.whole(y.width))-y.bar.x
	if i := int(from) / max(y.crown, 1); from > 0 && i < len(all) && y.bar.at >= 0 && y.bar.at < float64(y.crown) {
		return all[i]
	}
	return noButton
}

// edgeAt is the edge under the pointer in the shadow's margin, and in the strip none
func (y *wayland) edgeAt() edge {
	if y.bar.part != y.bar.shade.surface {
		return edges[1][1]
	}
	third := func(v float64, size int) int {
		switch v -= shadeWide; {
		case v < cornerLong && v < float64(size)/2:
			return 0
		case v >= float64(size)-cornerLong:
			return 2
		}
		return 1
	}
	return edges[third(y.bar.at, y.height+y.crown)][third(y.bar.x, y.width)]
}

// click takes a button of the pointer's at a time in ms, over the strip or an edge
func (y *wayland) click(at, code uint32, down bool) {
	const left, right = 0x110, 0x111
	b := y.bar
	switch over := y.buttonAt(); {
	case b.part == b.shade.surface:
		if number := y.edgeAt().number; number != 0 && code == left && down {
			y.send(y.toplevel, 6, y.self, y.serial, number)
		}
	case code == right && down && over == noButton && y.ask.can.menu:
		y.send(y.toplevel, 4, y.self, y.serial, int(b.x)+(y.width-y.whole(y.width))/2, int(b.at)-y.crown)
	case code != left:
	case !down:
		if over != noButton && over == b.armed {
			y.press(over)
		}
		b.armed = noButton
	case over != noButton:
		b.armed = over
	case b.pressed != 0 && at-b.pressed < doublePress && y.ask.can.grow:
		b.pressed = 0
		y.press(grows)
	default:
		b.pressed = max(at, 1)
		y.send(y.toplevel, 5, y.self, y.serial)
	}
}

// press does what a button of the strip says
func (y *wayland) press(b button) {
	switch {
	case b == closes:
		y.going = y.post(terminal.Event{Type: terminal.EventClosed}) && y.going
	case b == hides:
		y.minimize()
	case y.ask.grown:
		y.send(y.toplevel, 10)
	default:
		y.send(y.toplevel, 9)
	}
}
