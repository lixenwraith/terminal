//go:build linux || freebsd

package window

import (
	"cmp"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// What a Wayland window is opened with: the connection, which EGL draws on too, and the
// keyboard's layouts. libwayland-egl gives GL a surface of the window's, and libwayland-cursor
// the pointer's picture where the compositor has no shapes; a window does without either.
const (
	libWayland       = "libwayland-client.so.0"
	libWaylandEGL    = "libwayland-egl.so.1"
	libWaylandCursor = "libwayland-cursor.so.0"
	libXKB           = "libxkbcommon.so.0"
)

var (
	wlConnect         func(name uintptr) uintptr
	wlDisconnect      func(display uintptr)
	wlFd              func(display uintptr) int32
	wlFlush           func(display uintptr) int32
	wlPrepareRead     func(display uintptr) int32
	wlCancelRead      func(display uintptr)
	wlReadEvents      func(display uintptr) int32
	wlDispatchPending func(display uintptr) int32
	wlAddDispatcher   func(proxy, call, conn, data uintptr) int32
	wlMarshal         func(proxy uintptr, op uint32, iface uintptr, version, flags uint32, args *wlArgs) uintptr
	wlVersion         func(proxy uintptr) uint32
	wlDestroy         func(proxy uintptr)

	wlEGLCreate  func(surface uintptr, width, height int32) uintptr
	wlEGLResize  func(win uintptr, width, height, dx, dy int32)
	wlEGLDestroy func(win uintptr)

	wlThemeLoad     func(name string, size int32, shm uintptr) uintptr
	wlThemeDestroy  func(theme uintptr)
	wlThemeCursor   func(theme uintptr, name string) *wlCursor
	wlCursorPicture func(image *wlCursorImage) uintptr

	xkbContext    func(flags uint32) uintptr
	xkbContextEnd func(ctx uintptr)
	xkbKeymap     func(ctx uintptr, text *byte, format, flags uint32) uintptr
	xkbKeymapEnd  func(keymap uintptr)
	xkbRepeats    func(keymap uintptr, code uint32) int32
	xkbGroups     func(keymap uintptr, code uint32) uint32
	xkbState      func(keymap uintptr) uintptr
	xkbStateEnd   func(state uintptr)
	xkbUpdate     func(state uintptr, depressed, latched, locked, depressedGroup, latchedGroup, lockedGroup uint32) uint32
	xkbSym        func(state uintptr, code uint32) uint32
	xkbTable      func(ctx uintptr, locale string, flags uint32) uintptr
	xkbTableEnd   func(table uintptr)
	xkbCompose    func(table uintptr, flags uint32) uintptr
	xkbComposeEnd func(compose uintptr)
	xkbFeed       func(compose uintptr, sym uint32) int32
	xkbStatus     func(compose uintptr) int32
	xkbText       func(compose uintptr, buf *byte, size uint64) int32
	xkbReset      func(compose uintptr)

	memfdCreate func(name string, flags uint32) int32 // the C library's, for memory shared with the compositor
)

// wlCursor and wlCursorImage are wl_cursor and wl_cursor_image, as LP64 lays them out
type wlCursor struct {
	images uint32
	image  **wlCursorImage
}

type wlCursorImage struct{ width, height, hotX, hotY, delay uint32 }

// wlArgs are a message's arguments, a wl_argument union each
type wlArgs [12]uint64

func (a *wlArgs) int(i int) int       { return int(int32(uint32(a[i]))) }
func (a *wlArgs) uint(i int) uint32   { return uint32(a[i]) }
func (a *wlArgs) proxy(i int) uintptr { return uintptr(a[i]) }

// fixed is a wl_fixed_t: 24 bits and 8 behind the point
func (a *wlArgs) fixed(i int) float64 { return float64(int32(uint32(a[i]))) / 256 }
func (a *wlArgs) text(i int) string {
	if a[i] == 0 {
		return ""
	}
	return unix.BytePtrToString(*(**byte)(unsafe.Pointer(&a[i])))
}

// words are a wl_array's, of 32 bits each
func (a *wlArgs) words(i int) []uint32 {
	array := *(**struct {
		size, room uint64
		data       *uint32
	})(unsafe.Pointer(&a[i]))
	if array == nil || array.data == nil {
		return nil
	}
	return unsafe.Slice(array.data, array.size/4)
}

// wlInterface and wlMessage are wl_interface and wl_message, as LP64 lays them out
type wlInterface struct {
	name     *byte
	version  int32
	requests int32
	request  *wlMessage
	events   int32
	event    *wlMessage
}

type wlMessage struct {
	name, signature *byte
	types           *uintptr
}

// protocols are the interfaces the window binds and those they make. The library exports the
// tables of its own, those of no request here; the rest are described as wayland-scanner would:
// a name and a signature each, in the order of their numbers, and behind an event's > the
// interface of the object it brings.
var protocols = []struct {
	name             string
	version          int32
	requests, events string
}{
	{name: "wl_registry"}, {name: "wl_callback"}, {name: "wl_compositor"}, {name: "wl_surface"}, {name: "wl_region"},
	{name: "wl_subcompositor"}, {name: "wl_subsurface"}, {name: "wl_shm"}, {name: "wl_shm_pool"}, {name: "wl_buffer"},
	{name: "wl_output"}, {name: "wl_seat"}, {name: "wl_pointer"}, {name: "wl_keyboard"},
	{name: "wl_data_device_manager"}, {name: "wl_data_device"}, {name: "wl_data_source"}, {name: "wl_data_offer"},
	{"xdg_wm_base", 5, "destroy: create_positioner:n get_xdg_surface:no pong:u", "ping:u"},
	{"xdg_surface", 5, "destroy: get_toplevel:n get_popup:n?oo set_window_geometry:iiii ack_configure:u", "configure:u"},
	{"xdg_toplevel", 5, "destroy: set_parent:?o set_title:s set_app_id:s show_window_menu:ouii move:ou resize:ouu " +
		"set_max_size:ii set_min_size:ii set_maximized: unset_maximized: set_fullscreen:?o unset_fullscreen: set_minimized:",
		"configure:iia close: configure_bounds:4ii wm_capabilities:5a"},
	{"wp_viewporter", 1, "destroy: get_viewport:no", ""},
	{"wp_viewport", 1, "destroy: set_source:ffff set_destination:ii", ""},
	{"wp_fractional_scale_manager_v1", 1, "destroy: get_fractional_scale:no", ""},
	{"wp_fractional_scale_v1", 1, "destroy:", "preferred_scale:u"},
	{"zwp_text_input_manager_v3", 1, "destroy: get_text_input:no", ""},
	{"zwp_text_input_v3", 1, "destroy: enable: disable: set_surrounding_text:sii set_text_change_cause:u set_content_type:uu " +
		"set_cursor_rectangle:iiii commit:", "enter:?o leave:?o preedit_string:?sii commit_string:?s delete_surrounding_text:uu done:u"},
	{"zxdg_output_manager_v1", 1, "destroy: get_xdg_output:no", ""},
	{"zxdg_output_v1", 1, "destroy:", "logical_position:ii logical_size:ii done:"},
	{"zxdg_decoration_manager_v1", 1, "destroy: get_toplevel_decoration:no", ""},
	{"zxdg_toplevel_decoration_v1", 1, "destroy: set_mode:u unset_mode:", "configure:u"},
	{"wp_cursor_shape_manager_v1", 1, "destroy: get_pointer:no get_tablet_tool_v2:no", ""},
	{"wp_cursor_shape_device_v1", 1, "destroy: set_shape:uu", ""},
	{"xdg_system_bell_v1", 1, "destroy: ring:?o", ""},
	{"zwp_primary_selection_device_manager_v1", 1, "create_source:n get_device:no destroy:", ""},
	{"zwp_primary_selection_device_v1", 1, "set_selection:?ou destroy:", "data_offer:n>zwp_primary_selection_offer_v1 selection:?o"},
	{"zwp_primary_selection_offer_v1", 1, "receive:sh destroy:", "offer:s"},
	{"zwp_primary_selection_source_v1", 1, "offer:s destroy:", "send:sh cancelled:"},
}

// way is what loadWayland bound, under loaded's mutex
var way struct {
	done       bool
	err        error
	interfaces map[string]*wlInterface
	dispatch   uintptr // dispatched, as libwayland calls it
	noEGL      error   // why GL gets no surface of a window's
	cursor     sync.Once
	noCursor   error
	kept       []any // what C reads by pointers Go does not see
}

// loadWayland opens libwayland and libxkbcommon and binds what a window calls of them, and
// EGL with the first GL library as load does; the first two missing is an error
func loadWayland() error {
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	if !way.done {
		way.done, way.err = true, bindWayland()
	}
	return way.err
}

func bindWayland() error {
	if err := bindLib(libWayland, []symbol{
		{"wl_display_connect", &wlConnect}, {"wl_display_disconnect", &wlDisconnect}, {"wl_display_get_fd", &wlFd},
		{"wl_display_flush", &wlFlush}, {"wl_display_prepare_read", &wlPrepareRead}, {"wl_display_cancel_read", &wlCancelRead},
		{"wl_display_read_events", &wlReadEvents}, {"wl_display_dispatch_pending", &wlDispatchPending},
		{"wl_proxy_add_dispatcher", &wlAddDispatcher}, {"wl_proxy_marshal_array_flags", &wlMarshal},
		{"wl_proxy_get_version", &wlVersion}, {"wl_proxy_destroy", &wlDestroy},
	}, nil); err != nil {
		return err
	}
	if err := bindLib(libXKB, []symbol{
		{"xkb_context_new", &xkbContext}, {"xkb_context_unref", &xkbContextEnd}, {"xkb_keymap_new_from_string", &xkbKeymap},
		{"xkb_keymap_unref", &xkbKeymapEnd}, {"xkb_keymap_key_repeats", &xkbRepeats}, {"xkb_keymap_num_layouts_for_key", &xkbGroups},
		{"xkb_state_new", &xkbState}, {"xkb_state_unref", &xkbStateEnd}, {"xkb_state_update_mask", &xkbUpdate},
		{"xkb_state_key_get_one_sym", &xkbSym},
		{"xkb_compose_table_new_from_locale", &xkbTable}, {"xkb_compose_table_unref", &xkbTableEnd},
		{"xkb_compose_state_new", &xkbCompose}, {"xkb_compose_state_unref", &xkbComposeEnd}, {"xkb_compose_state_feed", &xkbFeed},
		{"xkb_compose_state_get_status", &xkbStatus}, {"xkb_compose_state_get_utf8", &xkbText}, {"xkb_compose_state_reset", &xkbReset},
	}, nil); err != nil {
		return err
	}
	if err := bindSyms(purego.RTLD_DEFAULT, "the C library", []symbol{{"memfd_create", &memfdCreate}}, nil); err != nil {
		return err
	}
	if err := bindProtocols(); err != nil {
		return err
	}
	way.dispatch = purego.NewCallback(dispatched)
	way.noEGL = bindLib(libWaylandEGL, []symbol{{"wl_egl_window_create", &wlEGLCreate}, {"wl_egl_window_resize", &wlEGLResize},
		{"wl_egl_window_destroy", &wlEGLDestroy}}, nil)
	if loaded.gl == nil && loaded.noGL == nil {
		loaded.gl, loaded.noGL = bindGL()
	}
	return nil
}

// bindProtocols finds the tables the library exports and makes the rest
func bindProtocols() error {
	lib, err := purego.Dlopen(libWayland, dlNow)
	if err != nil {
		return fmt.Errorf("window: %w", err)
	}
	way.interfaces = map[string]*wlInterface{}
	for _, p := range protocols {
		if p.requests != "" {
			way.interfaces[p.name] = &wlInterface{name: cString(p.name), version: p.version}
			continue
		}
		at, err := purego.Dlsym(lib, p.name+"_interface")
		if err != nil {
			return fmt.Errorf("window: %s: %w", libWayland, err)
		}
		way.interfaces[p.name] = *(**wlInterface)(unsafe.Pointer(&at))
	}
	for _, p := range protocols {
		if p.requests != "" {
			i := way.interfaces[p.name]
			i.request, i.requests = messages(p.requests)
			i.event, i.events = messages(p.events)
		}
	}
	return nil
}

// messages are the messages of a protocol's table, described as protocols has them
func messages(described string) (*wlMessage, int32) {
	var all []wlMessage
	for _, one := range strings.Fields(described) {
		name, signature, _ := strings.Cut(one, ":")
		signature, brings, _ := strings.Cut(signature, ">")
		types := make([]uintptr, len(wlArgs{}))
		types[0] = uintptr(unsafe.Pointer(way.interfaces[brings])) // nil, C's NULL, for none
		way.kept = append(way.kept, types)
		all = append(all, wlMessage{cString(name), cString(signature), &types[0]})
	}
	if len(all) == 0 {
		return nil, 0
	}
	way.kept = append(way.kept, all)
	return &all[0], int32(len(all))
}

// cString is s for C to keep
func cString(s string) *byte {
	b := append([]byte(s), 0)
	way.kept = append(way.kept, b)
	return &b[0]
}

// compositor is a connection to a Wayland compositor. Its calls and what its events run are
// the one thread's that opened it.
type compositor struct {
	display  uintptr
	id       uintptr
	gone     bool
	heard    map[uintptr]func(event uint32, a *wlArgs) // what each object's events run, nil for none
	listed   uintptr                                   // the registry
	globals  map[string][2]uint32                      // the name and the version of each it has, the first of a kind
	screens  map[uintptr]*monitor                      // every output
	measures uintptr                                   // what tells their logical sizes, 0 for nothing
}

// monitor is an output: its scale in whole numbers, and its size in pixels and in logical ones
type monitor struct {
	scale         int
	mode, logical [2]int
}

// ratio is the screen's pixels to a logical one, where its logical size is its mode's to the
// pixel, as GNOME has it, turned or not; false where that was rounded, as sway's may be
func (s *monitor) ratio() (ratio, bool) {
	for _, l := range [2][2]int{s.logical, {s.logical[1], s.logical[0]}} {
		if l[0] > 0 && s.mode[0]*l[1] == s.mode[1]*l[0] {
			return ratio{s.mode[0], l[0]}.least(), true
		}
	}
	return ratio{}, false
}

// ratio is a scale: so many pixels to so many logical ones
type ratio struct{ pixels, to int }

// scaleOne is what a scale named by the fractional scale's protocol is out of
const scaleOne = 120

// least is the same ratio in the smallest numbers
func (r ratio) least() ratio {
	a, b := r.pixels, r.to
	for b != 0 {
		a, b = b, a%b
	}
	return ratio{r.pixels / a, r.to / a}
}

// of is n logical pixels in pixels, to the nearest, and off how far from it, in parts of one
// that are r.to to a pixel
func (r ratio) of(n int) int { return (2*n*r.pixels + r.to) / (2 * r.to) }
func (r ratio) off(n int) int {
	part := n * r.pixels % r.to
	return min(part, r.to-part)
}

// spareMost is the most logical pixels a length of a window's goes without, or beyond, to be whole
// ones of the screen, less than a cell of most sizes
const spareMost = 15

// whole is the length of n logical pixels and the spareMost next ones, up or down by step, that is
// the nearest to whole pixels, the first of those: none under least
func (r ratio) whole(n, step, least int) int {
	best := n
	for i := 1; i <= spareMost && n+i*step >= least; i++ {
		if at := n + i*step; r.off(at) < r.off(best) {
			best = at
		}
	}
	return best
}

func (r ratio) float() float64 { return float64(r.pixels) / float64(r.to) }

// compositors are the connections open, by the id libwayland hands the dispatcher
var (
	compositors sync.Map
	connections atomic.Uintptr
)

// dispatched is what libwayland calls with each event, its message's arguments decoded
func dispatched(id, proxy uintptr, event uint32, _ uintptr, args *wlArgs) uintptr {
	if c, ok := compositors.Load(id); ok {
		if do := c.(*compositor).heard[proxy]; do != nil {
			do(event, args)
		}
	}
	return 0
}

// wlWait bounds what a window waits for a compositor to answer, one of a loaded machine too:
// past it the window is X11's
const wlWait = 10 * time.Second

var errCompositor = errors.New("window: the Wayland compositor does not answer")

// connect opens the connection WAYLAND_DISPLAY names and lists what the compositor has
func (c *compositor) connect() error {
	if c.display = wlConnect(0); c.display == 0 {
		return errors.New("window: cannot connect to the Wayland compositor; is WAYLAND_DISPLAY set?")
	}
	c.id, c.heard = connections.Add(1), map[uintptr]func(uint32, *wlArgs){}
	c.globals, c.screens = map[string][2]uint32{}, map[uintptr]*monitor{}
	compositors.Store(c.id, c)
	c.listed = c.make(c.display, 1, "wl_registry", 0)
	c.hear(c.listed, func(event uint32, a *wlArgs) {
		if event != 0 {
			return
		}
		name, at := a.text(1), [2]uint32{a.uint(0), a.uint(2)}
		if _, had := c.globals[name]; !had {
			c.globals[name] = at
		}
		if name == "wl_output" {
			c.screen(at)
		}
	})
	if !c.answered() {
		c.close()
		return errCompositor
	}
	return nil
}

// close ends the connection, with every object of it
func (c *compositor) close() {
	for proxy := range c.heard {
		wlDestroy(proxy)
	}
	wlDisconnect(c.display)
	compositors.Delete(c.id)
	c.display, c.heard = 0, nil
}

// bind takes the compositor's one of an interface, at the version most at the highest, 0 where
// it has none
func (c *compositor) bind(name string, most uint32) uintptr {
	at, ok := c.globals[name]
	if !ok {
		return 0
	}
	return c.take(at, name, most)
}

func (c *compositor) take(at [2]uint32, name string, most uint32) uintptr {
	version := min(at[1], most, uint32(way.interfaces[name].version))
	return c.call(c.listed, 0, way.interfaces[name], version, 0, at[0], name, version, 0)
}

// screen keeps an output: a surface is told which it is on of those bound alone
func (c *compositor) screen(at [2]uint32) {
	output, s := c.take(at, "wl_output", 2), &monitor{scale: 1}
	c.screens[output] = s
	c.hear(output, func(event uint32, a *wlArgs) {
		switch event {
		case 1:
			if a.uint(0)&1 != 0 { // the mode it is in
				s.mode = [2]int{a.int(1), a.int(2)}
			}
		case 3:
			s.scale = a.int(0)
		}
	})
	c.measure(output, s)
}

// measure asks for an output's logical size
func (c *compositor) measure(output uintptr, s *monitor) {
	if c.measures != 0 {
		c.hear(c.make(c.measures, 1, "zxdg_output_v1", 0, output), func(event uint32, a *wlArgs) {
			if event == 1 {
				s.logical = [2]int{a.int(0), a.int(1)}
			}
		})
	}
}

// make sends a request that makes an object of an interface, 0 in args where its id goes, of
// the version its maker has
func (c *compositor) make(proxy uintptr, request uint32, interfaced string, args ...any) uintptr {
	return c.call(proxy, request, way.interfaces[interfaced], max(wlVersion(proxy), 1), 0, args...)
}

// send sends a request that makes none
func (c *compositor) send(proxy uintptr, request uint32, args ...any) {
	c.call(proxy, request, nil, wlVersion(proxy), 0, args...)
}

// destroy sends the request that ends an object, and lets go of it
func (c *compositor) destroy(proxy uintptr, request uint32) {
	const destroys = 1
	c.call(proxy, request, nil, wlVersion(proxy), destroys)
	delete(c.heard, proxy)
}

// drop lets go of an object the compositor has ended
func (c *compositor) drop(proxy uintptr) {
	wlDestroy(proxy)
	delete(c.heard, proxy)
}

// hear has do run with each event of an object
func (c *compositor) hear(proxy uintptr, do func(event uint32, a *wlArgs)) {
	if c.heard[proxy] == nil { // which takes one for good
		wlAddDispatcher(proxy, way.dispatch, c.id, 0)
	}
	c.heard[proxy] = do
}

func (c *compositor) call(proxy uintptr, request uint32, makes *wlInterface, version, flags uint32, args ...any) uintptr {
	var a wlArgs
	var pin runtime.Pinner
	defer pin.Unpin()
	for i, arg := range args {
		switch arg := arg.(type) {
		case int:
			a[i] = uint64(uint32(int32(arg)))
		case uint32:
			a[i] = uint64(arg)
		case uintptr:
			a[i] = uint64(arg)
		case string:
			b := append([]byte(arg), 0)
			pin.Pin(&b[0])
			a[i] = uint64(uintptr(unsafe.Pointer(&b[0])))
		default:
			panic(fmt.Sprintf("window: a Wayland request takes no %T", arg))
		}
	}
	made := wlMarshal(proxy, request, uintptr(unsafe.Pointer(makes)), version, flags, &a)
	if makes != nil && made != 0 {
		c.heard[made] = nil // known, for close to end
	}
	return made
}

// flush sends what was asked
func (c *compositor) flush() { wlFlush(c.display) }

// read takes what the compositor sent and runs what its events do, waiting for some as long
// as wait at the most; false where none came
func (c *compositor) read(wait time.Duration) (some bool) {
	for wlPrepareRead(c.display) != 0 { // events read already, by a GL driver's own wait
		if some = true; wlDispatchPending(c.display) < 0 {
			c.gone = true
			return true
		}
	}
	c.flush()
	fds := []unix.PollFd{{Fd: wlFd(c.display), Events: unix.POLLIN}}
	if n, _ := unix.Poll(fds, int((wait+time.Millisecond-1)/time.Millisecond)); n <= 0 {
		wlCancelRead(c.display)
		return some
	}
	c.gone = wlReadEvents(c.display) < 0 || wlDispatchPending(c.display) < 0
	return true
}

// until reads until done holds, for as long as wait at the most; false where it does not
func (c *compositor) until(wait time.Duration, done func() bool) bool {
	for end := time.Now().Add(wait); !done(); {
		left := time.Until(end)
		if left <= 0 || c.gone {
			return false
		}
		c.read(left)
	}
	return !c.gone
}

// answered waits for the compositor to have done all that was asked of it, with whatever
// events that brought; false where it does not answer
func (c *compositor) answered() bool {
	done := false
	c.after(c.make(c.display, 0, "wl_callback", 0), func() { done = true })
	return c.until(wlWait, func() bool { return done })
}

// after has do run as a callback's one event comes
func (c *compositor) after(callback uintptr, do func()) {
	c.hear(callback, func(uint32, *wlArgs) {
		c.drop(callback)
		do()
	})
}

// memory is a file of size bytes that is memory alone, for the compositor to map too
func memory(size int) (fd int, pix []byte, err error) {
	const cloexec = 1 // MFD_CLOEXEC, on Linux and FreeBSD
	if fd = int(memfdCreate("terminal", cloexec)); fd < 0 {
		return 0, nil, errors.New("window: no memory to share with the Wayland compositor")
	}
	if err = unix.Ftruncate(fd, int64(size)); err == nil {
		pix, err = unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	}
	if err != nil {
		unix.Close(fd)
		return 0, nil, fmt.Errorf("window: memory to share with the Wayland compositor: %w", err)
	}
	return fd, pix, nil
}

// buffer is a picture in memory the compositor reads, B, G, R and a byte unused a pixel
type buffer struct {
	proxy         uintptr
	pix           []byte
	width, height int
	held          bool // the compositor reads it yet
}

// The formats of a picture every compositor takes, the second with its last byte the share of a
// pixel that covers what is behind, 255 for all, by which its colors are multiplied
const xrgb8888, argb8888 = 1, 0

// buffer makes a picture of width by height pixels, through the compositor's wl_shm
func (c *compositor) buffer(shm uintptr, width, height, format int) (*buffer, error) {
	size := width * height * 4
	fd, pix, err := memory(size)
	if err != nil {
		return nil, err
	}
	pool := c.make(shm, 0, "wl_shm_pool", 0, fd, size)
	b := &buffer{proxy: c.make(pool, 0, "wl_buffer", 0, 0, width, height, width*4, format), pix: pix, width: width, height: height}
	c.destroy(pool, 1)
	unix.Close(fd) // libwayland sends one of its own
	c.hear(b.proxy, func(uint32, *wlArgs) { b.held = false })
	return b, nil
}

// free ends a buffer the compositor reads no more
func (c *compositor) free(b *buffer) {
	c.destroy(b.proxy, 0)
	unix.Munmap(b.pix)
}

// finish ends a buffer no frame is drawn in again, once the compositor reads it no more
func (c *compositor) finish(b *buffer) {
	if !b.held {
		c.free(b)
		return
	}
	c.hear(b.proxy, func(uint32, *wlArgs) { c.free(b) })
}

// loadCursor opens the library of pointer pictures, for a compositor that has no shapes
func loadCursor() error {
	way.cursor.Do(func() {
		way.noCursor = bindLib(libWaylandCursor, []symbol{{"wl_cursor_theme_load", &wlThemeLoad}, {"wl_cursor_theme_destroy", &wlThemeDestroy},
			{"wl_cursor_theme_get_cursor", &wlThemeCursor}, {"wl_cursor_image_get_buffer", &wlCursorPicture}}, nil)
	})
	return way.noCursor
}

// pointerSize is how large a user has the pointer, by the variable every toolkit reads
func pointerSize(named string) int {
	size := 0
	fmt.Sscanf(named, "%d", &size)
	return min(cmp.Or(max(size, 0), 24), 512)
}
