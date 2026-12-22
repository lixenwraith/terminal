//go:build linux || freebsd

package window

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/lixenwraith/terminal/glyph"
)

// The shared objects a Mesa or vendor desktop installs under the same names on
// Linux and FreeBSD; the unversioned names belong to the development packages.
const (
	libX11 = "libX11.so.6"
	libEGL = "libEGL.so.1"
)

// glLibs are the GL libraries the window can draw with, in the order tried, and
// EGL's names for what each is: GLES 2, then desktop OpenGL, which draws the same
// calls and is all a Steam Linux Runtime has
var glLibs = []glLib{
	{"libGLESv2.so.2", eglOpenGLESAPI, eglOpenGLES2Bit, []int32{eglContextClientVersion, 2, eglNone}},
	{"libOpenGL.so.0", eglOpenGLAPI, eglOpenGLBit, []int32{eglNone}},
	{"libGL.so.1", eglOpenGLAPI, eglOpenGLBit, []int32{eglNone}},
}

type glLib struct {
	path    string
	api     uint32  // what eglBindAPI takes
	bit     int32   // its EGL_RENDERABLE_TYPE
	context []int32 // the attributes its context is made with
}

// Xlib, EGL and GL entry points, the GL ones those GLES 2 and desktop OpenGL share.
// C int is int32 here: a 32-bit return leaves the upper half of its register
// undefined.
var (
	xOpenDisplay        func(name uintptr) uintptr
	xCloseDisplay       func(dpy uintptr) int32
	xDefaultScreen      func(dpy uintptr) int32
	xRootWindow         func(dpy uintptr, screen int32) uintptr
	xBlackPixel         func(dpy uintptr, screen int32) uint64
	xCreateSimpleWindow func(dpy, parent uintptr, x, y int32, w, h, border uint32, borderPixel, background uint64) uintptr
	xDestroyWindow      func(dpy, win uintptr) int32
	xSelectInput        func(dpy, win uintptr, mask int64) int32
	xStoreName          func(dpy, win uintptr, name string) int32
	xInternAtom         func(dpy uintptr, name string, onlyIfExists int32) uintptr
	xSetWMProtocols     func(dpy, win uintptr, atoms *uintptr, count int32) int32
	xSetWMNormalHints   func(dpy, win uintptr, hints *sizeHints)
	xChangeProperty     func(dpy, win, property, typ uintptr, format, mode int32, data *uintptr, n int32) int32
	xMapWindow          func(dpy, win uintptr) int32
	xConnectionNumber   func(dpy uintptr) int32
	xPending            func(dpy uintptr) int32
	xNextEvent          func(dpy uintptr, ev *xEvent) int32
	xLookupString       func(ev *xEvent, buf *byte, size int32, keysym *uint64, status uintptr) int32
	xFlush              func(dpy uintptr) int32
	xIconifyWindow      func(dpy, win uintptr, screen int32) int32
	xConvertSelection   func(dpy, selection, target, property, requestor uintptr, time uint64) int32
	xSetSelectionOwner  func(dpy, selection, owner uintptr, time uint64) int32
	xSendEvent          func(dpy, win uintptr, propagate int32, mask int64, ev *xEvent) int32
	// XChangeProperty again, for a property of bytes
	xChangeBytes            func(dpy, win, property, typ uintptr, format, mode int32, data string, n int32) int32
	xMaxRequestSize         func(dpy uintptr) int64
	xExtendedMaxRequestSize func(dpy uintptr) int64
	xSetErrorHandler        func(handler uintptr) uintptr
	xFree                   func(data *byte) int32
	xBell                   func(dpy uintptr, percent int32) int32
	xSync                   func(dpy uintptr, discard int32) int32
	xDefaultVisual          func(dpy uintptr, screen int32) *xVisual
	xDefaultDepth           func(dpy uintptr, screen int32) int32
	xDefaultGC              func(dpy uintptr, screen int32) uintptr
	xCreateImage            func(dpy uintptr, visual *xVisual, depth uint32, format, offset int32, data *byte,
		width, height uint32, pad, bytesPerLine int32) *xImage
	xPutImage          func(dpy, win, gc uintptr, img *xImage, sx, sy, dx, dy int32, width, height uint32) int32
	xCopyArea          func(dpy, src, dst, gc uintptr, sx, sy int32, width, height uint32, dx, dy int32) int32
	xClearArea         func(dpy, win uintptr, x, y int32, width, height uint32, exposures int32) int32
	xGetWindowProperty func(dpy, win, property uintptr, offset, length int64, delete int32, reqType uintptr,
		actualType *uintptr, actualFormat *int32, items, after *uint64, data **byte) int32

	xkbSetDetectableAutoRepeat func(dpy uintptr, detectable int32, supported *int32) int32

	// The input method's. Two of them take a list of names and values, a 0 to end it.
	setlocale           func(category int32, locale *byte) string // the C library's
	xSetLocaleModifiers func(modifiers string) uintptr
	xOpenIM             func(dpy, db, name, class uintptr) uintptr
	xCloseIM            func(im uintptr) int32
	xSetIMValues        func(im uintptr, name string, ended *ximCallback, end uintptr) uintptr
	xCreateIC           func(im uintptr, style string, how uint64, client string, win uintptr, focus string, keys, end uintptr) uintptr
	xDestroyIC          func(ic uintptr)
	xSetICFocus         func(ic uintptr)
	xUnsetICFocus       func(ic uintptr)
	xFilterEvent        func(ev *xEvent, win uintptr) int32
	xutf8LookupString   func(ic uintptr, ev *xEvent, buf *byte, size int32, keysym *uint64, status uintptr) int32

	eglGetDisplay          func(native uintptr) uintptr
	eglGetPlatformDisplay  func(platform uint32, native uintptr, attribs uintptr) uintptr
	eglInitialize          func(dpy uintptr, major, minor *int32) uint32
	eglBindAPI             func(api uint32) uint32
	eglChooseConfig        func(dpy uintptr, attribs []int32, configs *uintptr, size int32, n *int32) uint32
	eglCreateWindowSurface func(dpy, config, win uintptr, attribs []int32) uintptr
	eglCreateContext       func(dpy, config, share uintptr, attribs []int32) uintptr
	eglMakeCurrent         func(dpy, draw, read, ctx uintptr) uint32
	eglSwapBuffers         func(dpy, surface uintptr) uint32
	eglSwapInterval        func(dpy uintptr, interval int32) uint32
	eglDestroySurface      func(dpy, surface uintptr) uint32
	eglDestroyContext      func(dpy, ctx uintptr) uint32
	eglTerminate           func(dpy uintptr) uint32
	eglGetError            func() int32

	glCreateShader            func(kind uint32) uint32
	glShaderSource            func(shader uint32, count int32, src **byte, length *int32)
	glCompileShader           func(shader uint32)
	glGetShaderiv             func(shader, pname uint32, out *int32)
	glGetShaderInfoLog        func(shader uint32, size int32, length *int32, log *byte)
	glCreateProgram           func() uint32
	glAttachShader            func(program, shader uint32)
	glBindAttribLocation      func(program, index uint32, name string)
	glLinkProgram             func(program uint32)
	glGetProgramiv            func(program, pname uint32, out *int32)
	glUseProgram              func(program uint32)
	glGetUniformLocation      func(program uint32, name string) int32
	glUniform1i               func(location, v int32)
	glGenTextures             func(n int32, out *uint32)
	glBindTexture             func(target, texture uint32)
	glTexParameteri           func(target, pname uint32, param int32)
	glPixelStorei             func(pname uint32, param int32)
	glTexImage2D              func(target uint32, level, internal, w, h, border int32, format, kind uint32, pix unsafe.Pointer)
	glTexSubImage2D           func(target uint32, level, x, y, w, h int32, format, kind uint32, pix unsafe.Pointer)
	glGenBuffers              func(n int32, out *uint32)
	glBindBuffer              func(target, buffer uint32)
	glBufferData              func(target uint32, size int, data []float32, usage uint32)
	glVertexAttribPointer     func(index uint32, size int32, kind uint32, normalized uint8, stride int32, offset uintptr)
	glEnableVertexAttribArray func(index uint32)
	glViewport                func(x, y, w, h int32)
	glClearColor              func(r, g, b, a float32)
	glClear                   func(mask uint32)
	glDrawArrays              func(mode uint32, first, count int32)
	glFinish                  func()
	glGetString               func(name uint32) string
)

const (
	eglNone, eglSurfaceType, eglWindowBit         = 0x3038, 0x3033, 0x0004
	eglRenderableType, eglOpenGLES2Bit            = 0x3040, 0x0004
	eglOpenGLBit, eglOpenGLAPI                    = 0x0008, 0x30A2
	eglRedSize, eglGreenSize, eglBlueSize         = 0x3024, 0x3023, 0x3022
	eglContextClientVersion, eglOpenGLESAPI       = 0x3098, 0x30A0
	eglPlatformX11                                = 0x31D5
	glVertexShader, glFragmentShader              = 0x8B31, 0x8B30
	glCompileStatus, glLinkStatus, glInfoLogLen   = 0x8B81, 0x8B82, 0x8B84
	glTexture2D, glTextureMinFilter, glTextureMag = 0x0DE1, 0x2801, 0x2800
	glTextureWrapS, glTextureWrapT                = 0x2802, 0x2803
	glNearest, glLinear, glClampToEdge            = 0x2600, 0x2601, 0x812F
	glRGBA, glUnsignedByte, glFloat               = 0x1908, 0x1401, 0x1406
	glUnpackAlignment                             = 0x0CF5
	glArrayBuffer, glStaticDraw                   = 0x8892, 0x88E4
	glColorBufferBit, glTriangleStrip             = 0x4000, 0x0005
	glRenderer                                    = 0x1F01
)

type symbol struct {
	name string
	fptr any
}

var loaded struct {
	mu     sync.Mutex // held while load binds, so a call that comes meanwhile waits, and by openIM and closeIM
	done   bool
	err    error
	gl     *glLib  // the GL library bound, nil where EGL or none loads
	noGL   error   // why gl is nil
	xError uintptr // the X error handler Xlib had
	ended  uintptr // imEnded, as Xlib calls it
}

// xErrorEvent is XErrorEvent as 64-bit systems lay it out
type xErrorEvent struct {
	kind                 int32
	display              uintptr
	resource, serial     uint64
	code, request, minor uint8
}

// The error and the requests of an answer to a selection's requestor
const badWindow, opChangeProperty, opSendEvent = 3, 18, 25

// xError is the process's X error handler: an answer to a selection's requestor
// that is gone by then is dropped, and any other error goes to the handler Xlib
// had, which ends the process
func xError(dpy uintptr, e *xErrorEvent) uintptr {
	if e.code == badWindow && (e.request == opChangeProperty || e.request == opSendEvent) {
		return 0
	}
	r, _, _ := purego.SyscallN(loaded.xError, dpy, uintptr(unsafe.Pointer(e)))
	return r
}

// load opens Xlib, and EGL and the first GL library that loads, and binds every
// entry point, once whatever goroutines call it; Xlib missing is an error, GL
// missing leaves the window the X server's own drawing, and neither is a panic
func load() error {
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	if !loaded.done {
		loaded.done, loaded.gl = true, nil
		loaded.err = bindLib(libX11, xSyms, []symbol{{"XkbSetDetectableAutoRepeat", &xkbSetDetectableAutoRepeat}})
		if loaded.err == nil {
			loaded.xError = xSetErrorHandler(purego.NewCallback(xError))
			loaded.ended = purego.NewCallback(imEnded)
			loaded.noGL = bindGL()
		}
	}
	return loaded.err
}

const dlNow = purego.RTLD_NOW | purego.RTLD_GLOBAL

// bindLib opens a library and binds its entry points; an optional one it lacks
// stays nil
func bindLib(path string, syms, optional []symbol) error {
	h, err := purego.Dlopen(path, dlNow)
	if err != nil {
		return fmt.Errorf("window: %w", err) // dlerror names the library
	}
	return bindSyms(h, path, syms, optional)
}

var xSyms = []symbol{
	{"XOpenDisplay", &xOpenDisplay}, {"XCloseDisplay", &xCloseDisplay},
	{"XDefaultScreen", &xDefaultScreen}, {"XRootWindow", &xRootWindow},
	{"XBlackPixel", &xBlackPixel}, {"XCreateSimpleWindow", &xCreateSimpleWindow},
	{"XDestroyWindow", &xDestroyWindow}, {"XSelectInput", &xSelectInput},
	{"XStoreName", &xStoreName}, {"XInternAtom", &xInternAtom},
	{"XSetWMProtocols", &xSetWMProtocols}, {"XSetWMNormalHints", &xSetWMNormalHints},
	{"XChangeProperty", &xChangeProperty},
	{"XMapWindow", &xMapWindow}, {"XConnectionNumber", &xConnectionNumber},
	{"XPending", &xPending}, {"XNextEvent", &xNextEvent},
	{"XLookupString", &xLookupString}, {"XFlush", &xFlush}, {"XIconifyWindow", &xIconifyWindow},
	{"XConvertSelection", &xConvertSelection}, {"XGetWindowProperty", &xGetWindowProperty},
	{"XSetSelectionOwner", &xSetSelectionOwner}, {"XSendEvent", &xSendEvent}, {"XChangeProperty", &xChangeBytes},
	{"XMaxRequestSize", &xMaxRequestSize}, {"XExtendedMaxRequestSize", &xExtendedMaxRequestSize},
	{"XSetErrorHandler", &xSetErrorHandler},
	{"XFree", &xFree}, {"XBell", &xBell}, {"XSync", &xSync},
	{"XDefaultVisual", &xDefaultVisual}, {"XDefaultDepth", &xDefaultDepth}, {"XDefaultGC", &xDefaultGC},
	{"XCreateImage", &xCreateImage}, {"XPutImage", &xPutImage}, {"XCopyArea", &xCopyArea},
	{"XClearArea", &xClearArea},
	{"setlocale", &setlocale}, {"XSetLocaleModifiers", &xSetLocaleModifiers},
	{"XOpenIM", &xOpenIM}, {"XCloseIM", &xCloseIM}, {"XSetIMValues", &xSetIMValues},
	{"XCreateIC", &xCreateIC}, {"XDestroyIC", &xDestroyIC},
	{"XSetICFocus", &xSetICFocus}, {"XUnsetICFocus", &xUnsetICFocus},
	{"XFilterEvent", &xFilterEvent}, {"Xutf8LookupString", &xutf8LookupString},
}

// bindGL binds EGL and the first GL library that loads; its error is why neither
// draws
func bindGL() error {
	if err := bindLib(libEGL, []symbol{
		{"eglGetDisplay", &eglGetDisplay}, {"eglInitialize", &eglInitialize},
		{"eglBindAPI", &eglBindAPI}, {"eglChooseConfig", &eglChooseConfig},
		{"eglCreateWindowSurface", &eglCreateWindowSurface}, {"eglCreateContext", &eglCreateContext},
		{"eglMakeCurrent", &eglMakeCurrent}, {"eglSwapBuffers", &eglSwapBuffers},
		{"eglSwapInterval", &eglSwapInterval}, {"eglDestroySurface", &eglDestroySurface},
		{"eglDestroyContext", &eglDestroyContext}, {"eglTerminate", &eglTerminate},
		{"eglGetError", &eglGetError},
	}, []symbol{{"eglGetPlatformDisplay", &eglGetPlatformDisplay}}); err != nil {
		return err
	}
	var tried []string
	for i := range glLibs {
		h, err := purego.Dlopen(glLibs[i].path, dlNow)
		if err != nil {
			tried = append(tried, err.Error())
			continue
		}
		err = bindSyms(h, glLibs[i].path, []symbol{
			{"glCreateShader", &glCreateShader}, {"glShaderSource", &glShaderSource},
			{"glCompileShader", &glCompileShader}, {"glGetShaderiv", &glGetShaderiv},
			{"glGetShaderInfoLog", &glGetShaderInfoLog}, {"glCreateProgram", &glCreateProgram},
			{"glAttachShader", &glAttachShader}, {"glBindAttribLocation", &glBindAttribLocation},
			{"glLinkProgram", &glLinkProgram}, {"glGetProgramiv", &glGetProgramiv},
			{"glUseProgram", &glUseProgram}, {"glGetUniformLocation", &glGetUniformLocation},
			{"glUniform1i", &glUniform1i}, {"glGenTextures", &glGenTextures},
			{"glBindTexture", &glBindTexture}, {"glTexParameteri", &glTexParameteri},
			{"glPixelStorei", &glPixelStorei}, {"glTexImage2D", &glTexImage2D},
			{"glTexSubImage2D", &glTexSubImage2D}, {"glGenBuffers", &glGenBuffers},
			{"glBindBuffer", &glBindBuffer}, {"glBufferData", &glBufferData},
			{"glVertexAttribPointer", &glVertexAttribPointer},
			{"glEnableVertexAttribArray", &glEnableVertexAttribArray},
			{"glViewport", &glViewport}, {"glClearColor", &glClearColor}, {"glClear", &glClear},
			{"glDrawArrays", &glDrawArrays}, {"glFinish", &glFinish}, {"glGetString", &glGetString},
		}, nil)
		if err == nil {
			loaded.gl = &glLibs[i]
		}
		return err
	}
	return fmt.Errorf("window: no GL library loads: %s", strings.Join(tried, "; "))
}

// bindSyms binds a library's entry points; an optional one it lacks stays nil
func bindSyms(lib uintptr, path string, syms, optional []symbol) error {
	for _, s := range syms {
		fn, err := purego.Dlsym(lib, s.name)
		if err != nil {
			return fmt.Errorf("window: %s: %s: %w", path, s.name, err)
		}
		purego.RegisterFunc(s.fptr, fn)
	}
	for _, s := range optional {
		if fn, err := purego.Dlsym(lib, s.name); err == nil {
			purego.RegisterFunc(s.fptr, fn)
		}
	}
	return nil
}

// gpu is an EGL context on the window and the one textured quad a frame is drawn
// as, a cell of its texels over a cell of window pixels
type gpu struct {
	display, surface, context uintptr
	config                    uintptr
	renderer                  string // GL_RENDERER, empty where EGL makes no context current without a surface
	texture                   uint32
	texW, texH                int  // the texture's allocated size, 0 before the first frame
	cw, ch, tw, th            int  // a cell's window pixels and its texels
	stale                     bool // the cell changed since the last draw
}

// The quad covers the viewport; the texture's first row is the frame's top row.
// The precision line is GLES's alone: desktop GLSL 1.10 has none.
const (
	vertexSource = `attribute vec2 p;
varying vec2 uv;
void main() { uv = vec2(p.x + 1.0, 1.0 - p.y) * 0.5; gl_Position = vec4(p, 0.0, 1.0); }` + "\x00"
	fragmentSource = `#ifdef GL_ES
precision mediump float;
#endif
varying vec2 uv;
uniform sampler2D frame;
void main() { gl_FragColor = texture2D(frame, uv); }` + "\x00"
)

var quad = []float32{-1, -1, 1, -1, -1, 1, 1, 1}

// newGPU starts EGL on the display and reads the renderer the GL library bound
// draws with, in a context of its own current with no surface, so a window GL is
// not kept for never takes one
func newGPU(xdpy uintptr) (*gpu, error) {
	g := &gpu{cw: 1, ch: 1, tw: 1, th: 1}
	// EGL 1.5 names the platform; an older one guesses it from the pointer
	if eglGetPlatformDisplay != nil {
		g.display = eglGetPlatformDisplay(eglPlatformX11, xdpy, 0)
	} else {
		g.display = eglGetDisplay(xdpy)
	}
	if g.display == 0 || eglInitialize(g.display, nil, nil) == 0 {
		return nil, eglErr("eglInitialize")
	}
	gl := loaded.gl
	if eglBindAPI(gl.api) == 0 {
		g.release()
		return nil, eglErr("eglBindAPI")
	}
	var n int32
	attribs := []int32{eglSurfaceType, eglWindowBit, eglRenderableType, gl.bit,
		eglRedSize, 8, eglGreenSize, 8, eglBlueSize, 8, eglNone}
	if eglChooseConfig(g.display, attribs, &g.config, 1, &n) == 0 || n == 0 {
		g.release()
		return nil, fmt.Errorf("window: no EGL config draws to a window with %s", gl.path)
	}
	if probe := eglCreateContext(g.display, g.config, 0, gl.context); probe != 0 {
		if eglMakeCurrent(g.display, 0, 0, probe) != 0 {
			g.renderer = glGetString(glRenderer)
			eglMakeCurrent(g.display, 0, 0, 0)
		}
		eglDestroyContext(g.display, probe)
	}
	return g, nil
}

// attach makes the context that draws to win, current on the calling thread
func (g *gpu) attach(win uintptr) error {
	if g.surface = eglCreateWindowSurface(g.display, g.config, win, nil); g.surface == 0 {
		return eglErr("eglCreateWindowSurface")
	}
	if g.context = eglCreateContext(g.display, g.config, 0, loaded.gl.context); g.context == 0 {
		return eglErr("eglCreateContext")
	}
	if eglMakeCurrent(g.display, g.surface, g.surface, g.context) == 0 {
		return eglErr("eglMakeCurrent")
	}
	eglSwapInterval(g.display, 1)
	return g.setup()
}

func (g *gpu) setup() error {
	program := glCreateProgram()
	for _, s := range []struct {
		kind uint32
		src  string
	}{{glVertexShader, vertexSource}, {glFragmentShader, fragmentSource}} {
		shader, err := compile(s.kind, s.src)
		if err != nil {
			return err
		}
		glAttachShader(program, shader)
	}
	glBindAttribLocation(program, 0, "p\x00")
	glLinkProgram(program)
	var ok int32
	if glGetProgramiv(program, glLinkStatus, &ok); ok == 0 {
		return errors.New("window: the frame shader does not link")
	}
	glUseProgram(program)
	glUniform1i(glGetUniformLocation(program, "frame\x00"), 0)

	var vbo uint32
	glGenBuffers(1, &vbo)
	glBindBuffer(glArrayBuffer, vbo)
	glBufferData(glArrayBuffer, len(quad)*4, quad, glStaticDraw)
	glVertexAttribPointer(0, 2, glFloat, 0, 0, 0)
	glEnableVertexAttribArray(0)

	glGenTextures(1, &g.texture)
	glBindTexture(glTexture2D, g.texture)
	for _, p := range [][2]uint32{{glTextureMinFilter, glNearest}, {glTextureMag, glNearest},
		{glTextureWrapS, glClampToEdge}, {glTextureWrapT, glClampToEdge}} {
		glTexParameteri(glTexture2D, p[0], int32(p[1]))
	}
	glPixelStorei(glUnpackAlignment, 1)
	glClearColor(0, 0, 0, 1)
	return nil
}

func compile(kind uint32, src string) (uint32, error) {
	shader := glCreateShader(kind)
	buf := []byte(src)
	ptr := []*byte{&buf[0]}
	var pin runtime.Pinner
	pin.Pin(&buf[0])
	pin.Pin(&ptr[0])
	glShaderSource(shader, 1, &ptr[0], nil)
	pin.Unpin()
	glCompileShader(shader)
	var ok int32
	if glGetShaderiv(shader, glCompileStatus, &ok); ok != 0 {
		return shader, nil
	}
	var size int32
	glGetShaderiv(shader, glInfoLogLen, &size)
	log := make([]byte, max(size, 1))
	glGetShaderInfoLog(shader, int32(len(log)), nil, &log[0])
	return 0, fmt.Errorf("window: shader: %s", log)
}

// upload takes the rows the raster's last frame moved into the texture, which GL
// cannot move in place, and each run it drew, or the whole frame where the size
// changed, which allocates it; false when it took nothing
func (g *gpu) upload(r *glyph.Raster) bool {
	pix := r.Pix()
	width, height := r.Bounds()
	if len(pix) == 0 {
		return false
	}
	if width != g.texW || height != g.texH {
		g.texW, g.texH = width, height
		glTexImage2D(glTexture2D, 0, glRGBA, int32(width), int32(height), 0, glRGBA, glUnsignedByte, unsafe.Pointer(&pix[0]))
		return true
	}
	_, rh := r.Cell()
	take := func(rows glyph.Rows) {
		glTexSubImage2D(glTexture2D, 0, 0, int32(rows.First*rh), int32(width), int32((rows.Last-rows.First)*rh),
			glRGBA, glUnsignedByte, unsafe.Pointer(&pix[rows.First*rh*width*4]))
	}
	moved, drawn := r.Changed()
	if moved.By != 0 {
		take(moved.Rows)
	}
	for _, run := range drawn {
		if run.First < moved.First || run.Last > moved.Last { // any other went with the rows moved
			take(run)
		}
	}
	return moved.By != 0 || len(drawn) > 0
}

// cell has the raster draw RGBA at the strike's own cell, tw by th texels, and
// sets the window pixels such a cell is drawn over: a whole multiple keeps each
// texel a block of whole pixels, and any other is filtered
func (g *gpu) cell(r *glyph.Raster, cw, ch, tw, th int) {
	r.SetCell(tw, th)
	r.SetBGRA(false)
	g.cw, g.ch, g.tw, g.th, g.stale = cw, ch, tw, th, true
	filter := int32(glLinear)
	if cw%tw == 0 && ch%th == 0 {
		filter = glNearest
	}
	glTexParameteri(glTexture2D, glTextureMinFilter, filter)
	glTexParameteri(glTexture2D, glTextureMag, filter)
}

// show takes what the raster's last frame changed into the texture, and draws it
// where that took any or the cell changed
func (g *gpu) show(r *glyph.Raster, winW, winH int) {
	if g.upload(r) || g.stale {
		g.draw(r, winW, winH)
	}
}

// draw clears the window and draws the texture at its cell's size, centered
func (g *gpu) draw(_ *glyph.Raster, winW, winH int) {
	g.stale = false
	glViewport(0, 0, int32(winW), int32(winH))
	glClear(glColorBufferBit)
	if g.texW > 0 {
		w, h := g.texW/g.tw*g.cw, g.texH/g.th*g.ch
		x, y := (winW-w)/2, (winH-h)/2
		glViewport(int32(x), int32(winH-y-h), int32(w), int32(h))
		glDrawArrays(glTriangleStrip, 0, 4)
	}
	eglSwapBuffers(g.display, g.surface)
}

func (g *gpu) release() {
	if g.display == 0 {
		return
	}
	eglMakeCurrent(g.display, 0, 0, 0)
	if g.context != 0 {
		eglDestroyContext(g.display, g.context)
	}
	if g.surface != 0 {
		eglDestroySurface(g.display, g.surface)
	}
	eglTerminate(g.display)
	g.display = 0
}

func eglErr(call string) error {
	return fmt.Errorf("window: %s failed, EGL error 0x%x", call, eglGetError())
}
