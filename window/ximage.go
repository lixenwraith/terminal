//go:build linux || freebsd

package window

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"github.com/lixenwraith/terminal/glyph"
)

// presenter shows a window's frames in it: a GPU draws their cells, GL draws the
// raster's picture of each as a texture, the X server copies that picture, or a compositor
// reads it where rasters draw it (shared)
type presenter interface {
	// cell takes the window's cell, w.cw by w.ch pixels, and w.tex, which draws it
	cell(w *Window)
	// show brings the window to the newest frame posted, from what that changed:
	// once a frame, as a move done twice is another
	show(w *Window)
	// draw shows the frame last shown whole, in the window as it now is
	draw(w *Window)
	release()
}

// newPresenter draws cells with GL where a context starts on a renderer of a
// GPU's, or the raster's picture where that GPU draws no cell, and else what the host has
// with no GPU, which outdraws a renderer on the CPU; GL's software renderer is kept where
// an X server's visual takes no copy
func newPresenter(w *Window) (presenter, error) {
	h, noGL := w.host.(connected), loaded.noGL
	var soft *gpu
	if loaded.gl != nil {
		g, err := h.gpu()
		switch {
		case err != nil:
			noGL = err
		case software(g.renderer):
			soft = g
		default:
			if noGL = g.attach(w); noGL == nil {
				// A renderer that names itself only with a surface may be the CPU's
				if g.renderer = glGetString(glRenderer); !software(g.renderer) {
					if d, err := newDrawer(g, w); err == nil {
						return d, nil
					}
				}
				if noGL = g.setup(); noGL == nil {
					return g, nil
				}
			}
			g.release()
		}
	}
	x, err := h.copier()
	if err == nil {
		if soft != nil {
			soft.release()
		}
		return x, nil
	}
	if soft != nil {
		if noGL = soft.attach(w); noGL == nil {
			if noGL = soft.setup(); noGL == nil {
				return soft, nil
			}
		}
		soft.release()
	}
	return nil, fmt.Errorf("%v; %v", noGL, err)
}

func (w *Window) gpu() (*gpu, error) { return newGPU(w.dpy) }

func (w *Window) copier() (presenter, error) {
	x, err := newXImage(w.dpy, w.win)
	if err != nil {
		return nil, err
	}
	return x, nil
}

// software reports a GL renderer that draws on the CPU: Mesa's llvmpipe, softpipe
// or swrast, zink over lavapipe among them
func software(renderer string) bool {
	r := strings.ToLower(renderer)
	return strings.Contains(r, "llvmpipe") || strings.Contains(r, "softpipe") || strings.Contains(r, "swrast")
}

// ximage shows frames without GL: the raster draws in the visual's channel order, the server moves the rows a frame moved and XPutImage
// copies each run it drew, a frame waited on, so a slow link holds one of them and
// never a queue
type ximage struct {
	dpy, win, gc uintptr
	visual       *xVisual
	depth        int32
	bgra         bool    // the visual's red is a pixel's third byte, as BGRA lays it out
	img          *xImage // Xlib's view of the raster's pixels, nil without a frame
	pix          *byte   // the pixels img was made over
}

// xVisual is Xlib's Visual, as LP64 lays it out
type xVisual struct {
	extData          uintptr
	id               uint64
	class            int32
	red, green, blue uint64
	bitsPerRGB       int32
	entries          int32
}

// xImage is the head of Xlib's XImage, as LP64 lays it out, to the last field read
type xImage struct {
	width, height, xoffset, format int32
	data                           *byte
	byteOrder, bitmapUnit          int32
	bitOrder, bitmapPad            int32
	depth, bytesPerLine            int32
	bitsPerPixel                   int32
}

const (
	trueColor = 4 // a visual's class
	zPixmap   = 2 // an image's format
	lsbFirst  = 0 // an image's byte order
)

// newXImage takes the default visual of the window's screen where it is 24- or
// 32-bit TrueColor, a byte a channel in one of the raster's two orders and 32
// bits a pixel
func newXImage(dpy, win uintptr) (*ximage, error) {
	screen := xDefaultScreen(dpy)
	v, depth := xDefaultVisual(dpy, screen), xDefaultDepth(dpy, screen)
	bgr, rgb := v.red == 0xff0000 && v.blue == 0xff, v.red == 0xff && v.blue == 0xff0000
	if v.class != trueColor || depth != 24 && depth != 32 || v.green != 0xff00 || !bgr && !rgb || packed(dpy, v, depth) != 32 {
		return nil, errors.New("window: the X display's visual is not 24- or 32-bit TrueColor")
	}
	return &ximage{dpy: dpy, win: win, gc: xDefaultGC(dpy, screen), visual: v, depth: depth, bgra: bgr}, nil
}

// packed is the bits the server takes a pixel of an image of depth in
func packed(dpy uintptr, v *xVisual, depth int32) int32 {
	img := xCreateImage(dpy, v, uint32(depth), zPixmap, 0, nil, 1, 1, 32, 0)
	if img == nil {
		return 0
	}
	defer xFree((*byte)(unsafe.Pointer(img)))
	return img.bitsPerPixel
}

// cell has the raster draw in the visual's order
func (x *ximage) cell(w *Window) { w.raster.SetBGRA(x.bgra) }

// show has the raster draw the newest frame posted, the server move the rows that
// moved, and copies the runs it drew, or the frame whole where its pixels are new, a
// backdrop new with it cleared to around it. Rows moved from where another window covers
// this one come as a GraphicsExpose, before the next frame.
func (x *ximage) show(w *Window) {
	w.rasterize()
	r, winW, winH := w.raster, w.winW, w.winH
	edged := w.recolored(r.Bounds())
	if x.image(r) {
		x.draw(w)
		return
	}
	moved, drawn := r.Changed()
	if moved.By == 0 && len(drawn) == 0 && !edged {
		return
	}
	if edged {
		x.clear(w)
	}
	rh := w.ch
	if moved.By != 0 {
		pw, ph := r.Bounds()
		fx, fy := (winW-pw)/2, (winH-ph)/2
		xCopyArea(x.dpy, x.win, x.win, x.gc, int32(fx), int32(fy+(moved.First+moved.By)*rh),
			uint32(pw), uint32((moved.Last-moved.First)*rh), int32(fx), int32(fy+moved.First*rh))
	}
	for _, run := range drawn {
		x.put(r, winW, winH, run.First*rh, run.Last*rh)
	}
	xSync(x.dpy, 0)
}

// draw clears around the frame and copies it whole
func (x *ximage) draw(w *Window) {
	x.image(w.raster)
	x.clear(w)
	if x.img != nil {
		_, ph := w.raster.Bounds()
		x.put(w.raster, w.winW, w.winH, 0, ph)
	}
	xSync(x.dpy, 0)
}

// clear has the server draw the window's background where the frame, centered, leaves it
func (x *ximage) clear(w *Window) {
	winW, winH := w.winW, w.winH
	pw, ph := w.raster.Bounds()
	fx, fy := (winW-pw)/2, (winH-ph)/2
	for _, m := range [4][4]int{{0, 0, winW, fy}, {0, fy + ph, winW, winH - fy - ph},
		{0, fy, fx, ph}, {fx + pw, fy, winW - fx - pw, ph}} {
		if m[2] > 0 && m[3] > 0 { // a width of 0 clears to the window's edge
			xClearArea(x.dpy, x.win, int32(m[0]), int32(m[1]), uint32(m[2]), uint32(m[3]), 0)
		}
	}
}

// put copies the frame's pixel rows from y0 up to y1, the frame centered in the
// window, and leaves out what falls outside it
func (x *ximage) put(r *glyph.Raster, winW, winH, y0, y1 int) {
	pw, ph := r.Bounds()
	fx, fy := (winW-pw)/2, (winH-ph)/2
	sx, sy, ex, ey := max(0, -fx), max(y0, -fy), min(pw, winW-fx), min(y1, winH-fy)
	if sx < ex && sy < ey {
		xPutImage(x.dpy, x.win, x.gc, x.img, int32(sx), int32(sy), int32(fx+sx), int32(fy+sy), uint32(ex-sx), uint32(ey-sy))
	}
}

// image makes the XImage over the raster's pixels where they are new or none, and
// reports whether it made one. Its pixels are laid out as a little-endian word,
// which Xlib swaps for a server of the other order.
func (x *ximage) image(r *glyph.Raster) bool {
	pix := r.Pix()
	pw, ph := r.Bounds()
	if len(pix) > 0 && x.img != nil && x.pix == &pix[0] && int(x.img.width) == pw && int(x.img.height) == ph {
		return false
	}
	x.release()
	if len(pix) == 0 {
		return false
	}
	if x.img = xCreateImage(x.dpy, x.visual, uint32(x.depth), zPixmap, 0, &pix[0], uint32(pw), uint32(ph), 32, int32(pw*4)); x.img != nil {
		x.img.byteOrder, x.pix = lsbFirst, &pix[0]
	}
	return true
}

// release frees the XImage, never the raster's pixels it was made over
func (x *ximage) release() {
	if x.img != nil {
		xFree((*byte)(unsafe.Pointer(x.img)))
		x.img, x.pix = nil, nil
	}
}
