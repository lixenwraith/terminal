//go:build linux || freebsd

package window

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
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
	xDefaultColormap    func(dpy uintptr, screen int32) uintptr
	xAllocColor         func(dpy, colormap uintptr, c *xColor) int32
	xCreateSimpleWindow func(dpy, parent uintptr, x, y int32, w, h, border uint32, borderPixel, background uint64) uintptr
	xCreatePixmap       func(dpy, drawable uintptr, w, h, depth uint32) uintptr
	xFreePixmap         func(dpy, pixmap uintptr) int32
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
	xSetIOErrorHandler      func(handler uintptr) uintptr
	xSetIOErrorExitHandler  func(dpy, handler, data uintptr) // nil before libX11 1.7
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
	glUniform2f               func(location int32, x, y float32)
	glUniform3f               func(location int32, x, y, z float32)
	glGetIntegerv             func(pname uint32, out *int32)
	glActiveTexture           func(unit uint32)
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
	glRenderer, glMaxTextureSize                  = 0x1F01, 0x0D33
	glAlpha, glTexture0                           = 0x1906, 0x84C0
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
	xGone  uintptr // and the one for a connection that broke
	ended  uintptr // imEnded, as Xlib calls it
	lost   uintptr // serverLost, as Xlib calls it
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

// windows are the windows open by their display
var windows sync.Map

// errLost is what serverLost panics with, out of a call that would not return
var errLost = errors.New("window: the X server went")

// serverLost is the process's handler of a connection to an X server that broke, and
// what a window's display then calls in place of ending the process: the window's
// thread, whose call found it, tells the program once that returns. Another display's
// loss, or any where Xlib has no such call, goes to the handler Xlib had, which exits.
func serverLost(dpy, _ uintptr) uintptr {
	if w, ok := windows.Load(dpy); ok && xSetIOErrorExitHandler != nil {
		w := w.(*Window)
		if w.lost = true; w.waits {
			panic(errLost)
		}
		return 0
	}
	r, _, _ := purego.SyscallN(loaded.xGone, dpy)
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
		loaded.err = bindLib(libX11, xSyms, []symbol{{"XkbSetDetectableAutoRepeat", &xkbSetDetectableAutoRepeat},
			{"XSetIOErrorExitHandler", &xSetIOErrorExitHandler}})
		if loaded.err == nil {
			// Once, however often a test binds: the handlers Xlib had would be these, and an
			// error handed on to them come back without end
			if loaded.lost == 0 {
				loaded.xError = xSetErrorHandler(purego.NewCallback(xError))
				loaded.ended, loaded.lost = purego.NewCallback(imEnded), purego.NewCallback(serverLost)
				loaded.xGone = xSetIOErrorHandler(loaded.lost)
			}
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
	{"XDefaultColormap", &xDefaultColormap}, {"XAllocColor", &xAllocColor},
	{"XCreateSimpleWindow", &xCreateSimpleWindow},
	{"XCreatePixmap", &xCreatePixmap}, {"XFreePixmap", &xFreePixmap},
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
	{"XSetErrorHandler", &xSetErrorHandler}, {"XSetIOErrorHandler", &xSetIOErrorHandler},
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
			{"glUniform1i", &glUniform1i}, {"glUniform2f", &glUniform2f},
			{"glUniform3f", &glUniform3f}, {"glGetIntegerv", &glGetIntegerv},
			{"glActiveTexture", &glActiveTexture}, {"glGenTextures", &glGenTextures},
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
	texW, texH                int    // the texture's allocated size, 0 before the first frame
	cw, ch, tw, th            int    // a cell's window pixels and its texels
	stale                     bool   // the cell changed since the last draw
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

// attach makes the context that draws to w, current on the calling thread and
// holding nothing yet but the color it clears to
func (g *gpu) attach(w *Window) error {
	if g.surface = eglCreateWindowSurface(g.display, g.config, w.win, nil); g.surface == 0 {
		return eglErr("eglCreateWindowSurface")
	}
	if g.context = eglCreateContext(g.display, g.config, 0, loaded.gl.context); g.context == 0 {
		return eglErr("eglCreateContext")
	}
	if eglMakeCurrent(g.display, g.surface, g.surface, g.context) == 0 {
		return eglErr("eglMakeCurrent")
	}
	interval := int32(1) // the refreshes a swap waits for
	if w.gap > 0 {
		interval = 0
	}
	eglSwapInterval(g.display, interval)
	glClearColor(float32(w.back.R)/255, float32(w.back.G)/255, float32(w.back.B)/255, 1)
	return nil
}

// setup has the context draw a frame as a texture
func (g *gpu) setup() error {
	program, err := shade(fragmentSource)
	if err != nil {
		return err
	}
	glUniform1i(glGetUniformLocation(program, "frame\x00"), 0)
	newTexture(0)
	return nil
}

// shade makes the quad and the program that draws it through a fragment shader,
// and makes them current
func shade(fragment string) (uint32, error) {
	program := glCreateProgram()
	for _, s := range []struct {
		kind uint32
		src  string
	}{{glVertexShader, vertexSource}, {glFragmentShader, fragment}} {
		shader, err := compile(s.kind, s.src)
		if err != nil {
			return 0, err
		}
		glAttachShader(program, shader)
	}
	glBindAttribLocation(program, 0, "p\x00")
	glLinkProgram(program)
	var ok int32
	if glGetProgramiv(program, glLinkStatus, &ok); ok == 0 {
		return 0, errors.New("window: the frame shader does not link")
	}
	glUseProgram(program)

	var vbo uint32
	glGenBuffers(1, &vbo)
	glBindBuffer(glArrayBuffer, vbo)
	glBufferData(glArrayBuffer, len(quad)*4, quad, glStaticDraw)
	glVertexAttribPointer(0, 2, glFloat, 0, 0, 0)
	glEnableVertexAttribArray(0)
	glPixelStorei(glUnpackAlignment, 1)
	return program, nil
}

// newTexture makes a texture whose texels are read as they are, the one a unit
// draws from and the one an upload with that unit active goes to
func newTexture(unit uint32) {
	var texture uint32
	glGenTextures(1, &texture)
	glActiveTexture(glTexture0 + unit)
	glBindTexture(glTexture2D, texture)
	for _, p := range [][2]uint32{{glTextureMinFilter, glNearest}, {glTextureMag, glNearest},
		{glTextureWrapS, glClampToEdge}, {glTextureWrapT, glClampToEdge}} {
		glTexParameteri(glTexture2D, p[0], int32(p[1]))
	}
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

// cell has the raster draw RGBA at the strike's own cell and sets the window pixels
// such a cell is drawn over: a whole multiple keeps each texel a block of whole
// pixels, and any other is filtered
func (g *gpu) cell(w *Window) {
	tw, th := w.atlas.Width, w.atlas.Height
	w.raster.SetCell(tw, th)
	w.raster.SetBGRA(false)
	g.cw, g.ch, g.tw, g.th, g.stale = w.cw, w.ch, tw, th, true
	filter := int32(glLinear)
	if g.cw%tw == 0 && g.ch%th == 0 {
		filter = glNearest
	}
	glTexParameteri(glTexture2D, glTextureMinFilter, filter)
	glTexParameteri(glTexture2D, glTextureMag, filter)
}

// show has the raster draw the newest frame posted, takes what that changed into
// the texture, and draws it where that took any or the cell changed
func (g *gpu) show(w *Window) {
	w.rasterize()
	if g.upload(w.raster) || g.stale {
		g.draw(w)
	}
}

// draw clears the window and draws the texture at its cell's size, centered
func (g *gpu) draw(w *Window) {
	g.stale = false
	glViewport(0, 0, int32(w.winW), int32(w.winH))
	glClear(glColorBufferBit)
	if g.texW > 0 {
		fw, fh := g.texW/g.tw*g.cw, g.texH/g.th*g.ch
		x, y := (w.winW-fw)/2, (w.winH-fh)/2
		glViewport(int32(x), int32(w.winH-y-fh), int32(fw), int32(fh))
		glDrawArrays(glTriangleStrip, 0, 4)
	}
	g.swap(w)
}

// swap shows what was drawn; false where it failed
func (g *gpu) swap(w *Window) bool {
	w.took()
	return eglSwapBuffers(g.display, g.surface) != 0
}

// detach lets go of the context and the window's surface, and all they held
func (g *gpu) detach() {
	eglMakeCurrent(g.display, 0, 0, 0)
	if g.context != 0 {
		eglDestroyContext(g.display, g.context)
	}
	if g.surface != 0 {
		eglDestroySurface(g.display, g.surface)
	}
	g.context, g.surface = 0, 0
}

func (g *gpu) release() {
	if g.display == 0 {
		return
	}
	g.detach()
	eglTerminate(g.display)
	g.display = 0
}

func eglErr(call string) error {
	return fmt.Errorf("window: %s failed, EGL error 0x%x", call, eglGetError())
}

// drawer draws a frame's cells on a GPU, where gpu shows a picture of them drawn on
// the CPU: one quad over the frame, each pixel finding its cell in three textures,
// a texel a cell, and its glyph in the strike's mask, as web/page.js draws a page.
// A frame takes the rows of texels it changed, and the slots of the mask it made.
type drawer struct {
	*gpu
	strikes    map[*glyph.Atlas]*glyph.Texture // each strike of the font as its mask
	tex        *glyph.Texture                  // the one the GPU holds, nil for none yet
	per        int                             // how many of its slots lie in a column of the GPU's texture
	frames     *terminal.Frames                // what a frame changed, in records of tex's slots
	planes     [texMask][]byte                 // the frame held, a cell four bytes in each; nil at texUnder for no color yet
	cols, rows int                             // its size
	whole      bool                            // the planes' textures are not of that size
	limit      int32                           // the pixels a side a texture holds
	at         [uniforms]int32                 // where the shader's uniforms are
}

// The textures by their unit. A cell's foreground and background are a record's of
// terminal.CellFrame: B, G, R and a byte of its attributes. Its slot is the mask's and
// 1, in three bytes, 0 for none, and a byte that is not 0 where its underline has a color
// of its own, B, G, R in texUnder. The mask's slots lie below each other in columns, and
// the lines, a cell each, are at the window's cell.
const (
	texFore = iota
	texBack
	texSlot
	texUnder
	texMask
	texLines
	textures
)

const (
	uGrid = iota
	uCell
	uStrike
	uSheet
	uniforms
)

var (
	samplerNames = [textures]string{"fore\x00", "back\x00", "slots\x00", "under\x00", "mask\x00", "lines\x00"}
	uniformNames = [uniforms]string{"grid\x00", "cell\x00", "strike\x00", "sheet\x00"}
)

// The kinds of line in the lines' texture, in the order of a strike's first slots:
// an underline by its shape, a strikethrough, the cursor's underline and its bar
const lineCursor, lineKinds = 5, 7

// A pixel is the window's, counted from the frame's corner, so no cell is scaled
// but its glyph. Every number is whole and under 1<<24, exact in the floats of 32
// bits GLES is asked for, a texel's among them, and a division is taken a half
// past a whole one, so no rounding of a GPU's moves it: the pixels are
// glyph.Raster's. A GPU with no such float fails the compile.
const cellSource = `#ifdef GL_ES
precision highp float;
precision highp sampler2D;
#endif
varying vec2 uv;
uniform sampler2D fore, back, slots, under, mask, lines;
uniform vec2 grid, cell, strike;
uniform vec3 sheet;

// How much of pixel at of a cell a slot covers, in 64ths: the raster's scale, the
// strike's pixels stretched over the cell, a texel the nearest share of 255 to its 64ths.
float level(float slot, vec2 at) {
	float column = floor((slot + 0.5) / sheet.z);
	vec2 corner = vec2(column, slot - column * sheet.z) * strike;
	vec2 from = at * strike, to = from + strike;
	float sum = 0.0, sy = floor((from.y + 0.5) / cell.y);
	for (int j = 0; j < 2; j++) {
		float tall = min(to.y, (sy + 1.0) * cell.y) - max(from.y, sy * cell.y);
		if (tall <= 0.0) break;
		float sx = floor((from.x + 0.5) / cell.x);
		for (int i = 0; i < 33; i++) {
			float span = min(to.x, (sx + 1.0) * cell.x) - max(from.x, sx * cell.x);
			if (span <= 0.0) break;
			sum += tall * span * floor(texture2D(mask, (corner + vec2(sx, sy) + 0.5) / sheet.xy).a * 64.0 + 0.5);
			sx += 1.0;
		}
		sy += 1.0;
	}
	float area = strike.x * strike.y;
	return floor((sum + floor(area / 2.0) + 0.5) / area);
}

float flag(float bits, float bit) { return mod(floor(bits / bit), 2.0); }

float lined(float kind, vec2 at) {
	return texture2D(lines, (vec2(kind * cell.x, 0.0) + at + 0.5) / vec2(7.0 * cell.x, cell.y)).a;
}

void main() {
	vec2 at = floor(uv * grid * cell);
	vec2 c = floor((at + 0.5) / cell);
	at -= c * cell;
	vec2 its = (c + 0.5) / grid;
	vec4 f = floor(texture2D(fore, its) * 255.0 + 0.5), b = floor(texture2D(back, its) * 255.0 + 0.5);
	vec4 s = floor(texture2D(slots, its) * 255.0 + 0.5);
	float slot = dot(s.rgb, vec3(1.0, 256.0, 65536.0)) - 1.0;
	float m = 0.0, line = 0.0;
	if (slot >= 0.0) m = level(slot, at);
	vec3 rgb = floor(((64.0 - m) * b.bgr + m * f.bgr + 32.5) / 64.0);
	if (flag(f.a, 8.0) > 0.0 && lined(mod(floor(b.a / 8.0), 4.0), at) > 0.0) {
		if (s.a > 0.0) rgb = floor(texture2D(under, its).bgr * 255.0 + 0.5);
		else rgb = f.bgr;
	}
	if (flag(b.a, 4.0) > 0.0) line += lined(4.0, at);
	if (flag(f.a, 64.0) > 0.0) line += lined(5.0, at);
	if (flag(f.a, 128.0) > 0.0) line += lined(6.0, at);
	if (line > 0.0) rgb = f.bgr;
	gl_FragColor = vec4(rgb / 255.0, 1.0);
}` + "\x00"

// newDrawer draws cells in g's context, attached, where its shader compiles and one
// texture holds each strike of the font with every slot it may come to have, few enough
// to count in a float
func newDrawer(g *gpu, font *glyph.Font) (*drawer, error) {
	d := &drawer{gpu: g, strikes: map[*glyph.Atlas]*glyph.Texture{}, frames: terminal.NewFrames(nil)}
	glGetIntegerv(glMaxTextureSize, &d.limit)
	for _, a := range font.Strikes() {
		tex := glyph.NewTexture(a)
		if n := tex.Most(); n >= 1<<22 || sheet(n, a.Width, a.Height, int(d.limit)) == 0 {
			return nil, fmt.Errorf("window: no texture of the GPU's, %d pixels a side, holds the font's %dx%d strike",
				d.limit, a.Width, a.Height)
		}
		d.strikes[a] = tex
	}
	return d, d.build()
}

// build makes the shader and the textures in a context that holds neither
func (d *drawer) build() error {
	program, err := shade(cellSource)
	if err != nil {
		return err
	}
	for unit, name := range samplerNames {
		glUniform1i(glGetUniformLocation(program, name), int32(unit))
		newTexture(uint32(unit))
	}
	for i, name := range uniformNames {
		d.at[i] = glGetUniformLocation(program, name)
	}
	d.tex, d.whole = nil, true
	return nil
}

// sheet is how many of a mask's n slots, a strike's cell each, lie in a column of
// its texture, as near a square as limit pixels a side let it be: 0 where no such
// texture has room for them
func sheet(n, tw, th, limit int) int {
	per := min(max(int(math.Ceil(math.Sqrt(float64(n*tw)/float64(th)))), 1), limit/th)
	if per == 0 || (n+per-1)/per*tw > limit {
		return 0
	}
	return per
}

// cell takes the mask of the window's strike where the GPU holds another, in a texture
// with room for the slots it may come to have, and the lines at the window's cell, to
// which the shader scales a glyph and no line
func (d *drawer) cell(w *Window) {
	a := w.atlas
	if tex := d.strikes[a]; tex != d.tex {
		d.tex = tex
		d.frames.SetEncoder(tex.Frame)
		d.per = sheet(tex.Most(), a.Width, a.Height, int(d.limit))
		width, height := (tex.Most()+d.per-1)/d.per*a.Width, d.per*a.Height
		glActiveTexture(glTexture0 + texMask)
		glTexImage2D(glTexture2D, 0, glAlpha, int32(width), int32(height), 0, glAlpha, glUnsignedByte, nil)
		tex.Made() // all in its bytes
		mask := tex.Bytes()
		d.put(0, int(binary.LittleEndian.Uint32(mask[8:])), mask[12:])
		glUniform2f(d.at[uStrike], float32(a.Width), float32(a.Height))
		glUniform3f(d.at[uSheet], float32(width), float32(height), float32(d.per))
	}
	d.cw, d.ch, d.stale = w.cw, w.ch, true
	lines := lineMask(a, d.cw, d.ch)
	glActiveTexture(glTexture0 + texLines)
	glTexImage2D(glTexture2D, 0, glAlpha, int32(lineKinds*d.cw), int32(d.ch), 0, glAlpha, glUnsignedByte, unsafe.Pointer(&lines[0]))
	glUniform2f(d.at[uCell], float32(d.cw), float32(d.ch))
}

// put uploads n slots from first on, their rows one below another in pix, to where the
// columns of the mask's texture have them
func (d *drawer) put(first, n int, pix []byte) {
	a := d.tex.Atlas()
	glActiveTexture(glTexture0 + texMask)
	for n > 0 {
		column, row := first/d.per, first%d.per
		k := min(n, d.per-row)
		glTexSubImage2D(glTexture2D, 0, int32(column*a.Width), int32(row*a.Height), int32(a.Width), int32(k*a.Height),
			glAlpha, glUnsignedByte, unsafe.Pointer(&pix[0]))
		first, n, pix = first+k, n-k, pix[k*a.Width*a.Height:]
	}
}

// SetCluster has n draw runes from the next frame on, in its records and in the mask. The
// window keeps the names and gives every one again as a zoom comes to a strike's mask; its
// thread alone calls this, and the mask's Frame and Made.
func (d *drawer) SetCluster(n rune, runes string) {
	d.frames.SetCluster(n, runes)
	d.tex.SetCluster(n, runes)
}

// lineMask is each kind of line in a cell of cw by ch pixels, 255 where it is set:
// glyph.Raster's own picture of them, which has a line on the cell's whole pixels
// at any size
func lineMask(a *glyph.Atlas, cw, ch int) []byte {
	r := glyph.NewRaster(a)
	r.SetCell(cw, ch)
	row := make([]terminal.Cell, lineKinds)
	for i := range row {
		row[i] = terminal.Cell{Rune: ' ', Fg: color.RGB{R: 0xff}}
	}
	for i, line := range [...]terminal.Attr{terminal.AttrUnderline, terminal.AttrUnderlineDouble,
		terminal.AttrUnderlineCurly, terminal.AttrUnderlineDotted, terminal.AttrStrikethrough} {
		row[i].Attrs = line
	}
	mask := make([]byte, lineKinds*cw*ch)
	for i, shape := range [...]terminal.CursorShape{terminal.CursorUnderline, terminal.CursorBar} {
		r.SetCursor(terminal.Cursor{X: lineCursor + i, Visible: true, Shape: shape})
		r.Flush(row, lineKinds, 1)
		for p, pix := 0, r.Pix(); p < len(mask); p++ {
			mask[p] |= pix[4*p]
		}
	}
	return mask
}

// show takes the newest frame posted into the cells' textures, the rows its cells
// or the cursor over them changed, and the slots it made into the mask's, and draws where
// that took any or the cell changed
func (d *drawer) show(w *Window) {
	w.mu.Lock()
	d.frames.FlushExtras(w.frame, w.extras, w.frameW, w.frameH)
	w.tellNames(d)
	if w.sync {
		d.frames.Sync()
	}
	d.frames.SetCursor(w.cursor)
	w.posted, w.sync = time.Time{}, false
	w.mu.Unlock()
	frame := d.frames.Take()
	if made := d.tex.Made(); made != nil {
		le, size := binary.LittleEndian, d.tex.Atlas().Width*d.tex.Atlas().Height
		for made = made[4:]; len(made) > 0; {
			first, n := int(le.Uint32(made)), int(le.Uint32(made[4:]))
			d.put(first, n, made[8:])
			made = made[8+n*size:]
		}
	}
	if d.take(frame) || d.stale {
		d.draw(w)
	}
}

// take brings the planes to a frame's records, which come in the cells' order,
// and uploads each run of rows they changed; false for a frame that changed none
func (d *drawer) take(frame []byte) bool {
	if frame == nil {
		return false
	}
	le := binary.LittleEndian
	cols, rows := int(le.Uint32(frame)), int(le.Uint32(frame[4:]))
	if cols != d.cols || rows != d.rows {
		d.cols, d.rows, d.whole = cols, rows, true
		for p := range d.planes[:texUnder] {
			d.planes[p] = make([]byte, 4*cols*rows)
		}
		d.planes[texUnder] = nil
	}
	recs, under := frame[12:][:16*le.Uint32(frame[8:])], frame[12+16*le.Uint32(frame[8:]):]
	if len(under) > 0 && d.planes[texUnder] == nil {
		d.planes[texUnder], d.whole = make([]byte, 4*cols*rows), true
	}
	first, last, end := 0, 0, 0 // the run of rows being taken, and the cell past its last row
	for rec := recs; len(rec) >= 16; rec = rec[16:] {
		i := int(le.Uint32(rec))
		if i >= end {
			y := i / cols
			if y > last && !d.whole { // a row left as it was ends the run
				d.upload(first, last)
				first = y
			}
			last, end = y+1, (y+1)*cols
		}
		copy(d.planes[texFore][4*i:], rec[8:12])
		copy(d.planes[texBack][4*i:], rec[12:16])
		le.PutUint32(d.planes[texSlot][4*i:], le.Uint32(rec[4:])+1)
		if len(under) >= 8 && int(le.Uint32(under)) == i {
			d.planes[texSlot][4*i+3] = 0xff
			copy(d.planes[texUnder][4*i:], under[4:8])
			under = under[8:]
		}
	}
	if d.whole {
		first, last = 0, rows
	}
	d.upload(first, last)
	return true
}

// upload takes rows of the planes into their textures, made at the frame's size
// where they are of another
func (d *drawer) upload(first, last int) {
	if first == last {
		return
	}
	for unit, pix := range d.planes {
		if pix == nil {
			continue
		}
		glActiveTexture(glTexture0 + uint32(unit))
		if at := unsafe.Pointer(&pix[4*first*d.cols]); d.whole {
			glTexImage2D(glTexture2D, 0, glRGBA, int32(d.cols), int32(d.rows), 0, glRGBA, glUnsignedByte, at)
		} else {
			glTexSubImage2D(glTexture2D, 0, 0, int32(first), int32(d.cols), int32(last-first), glRGBA, glUnsignedByte, at)
		}
	}
	d.whole = false
}

// draw draws the frame held, and where the swap fails, as a lost context's does,
// once more in a context made again
func (d *drawer) draw(w *Window) {
	if !d.paint(w) && d.restore(w) {
		d.paint(w)
	}
}

// paint clears the window and draws the frame's cells over it, centered; false
// where the swap failed
func (d *drawer) paint(w *Window) bool {
	d.stale = false
	glViewport(0, 0, int32(w.winW), int32(w.winH))
	glClear(glColorBufferBit)
	if d.cols > 0 && d.rows > 0 {
		fw, fh := d.cols*d.cw, d.rows*d.ch
		x, y := (w.winW-fw)/2, (w.winH-fh)/2
		glViewport(int32(x), int32(w.winH-y-fh), int32(fw), int32(fh))
		glUniform2f(d.at[uGrid], float32(d.cols), float32(d.rows))
		glDrawArrays(glTriangleStrip, 0, 4)
	}
	return d.swap(w)
}

// restore makes the context and the window's surface again, with the mask, the
// lines and the frame the lost ones held; false where none starts
func (d *drawer) restore(w *Window) bool {
	d.detach()
	if d.attach(w) != nil || d.build() != nil {
		return false
	}
	d.cell(w)
	d.upload(0, d.rows)
	return true
}
