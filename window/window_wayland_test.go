//go:build linux || freebsd

package window

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"math"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/atlas"
	"github.com/lixenwraith/terminal/glyph"
	"golang.org/x/sys/unix"
)

// What the test's second program speaks besides a window: the screen read back, a keyboard and
// a pointer played, an input method, and the selections held or read with no window
func init() {
	protocols = append(protocols, []struct {
		name             string
		version          int32
		requests, events string
	}{
		{"zwlr_screencopy_manager_v1", 2, "capture_output:nio capture_output_region:nioiiii destroy:", ""},
		{"zwlr_screencopy_frame_v1", 2, "copy:o destroy: copy_with_damage:2o", "buffer:uuuu flags:u ready:uuu failed: damage:2uuuu"},
		{"zwp_input_method_manager_v2", 1, "get_input_method:on destroy:", ""},
		{"zwp_input_method_v2", 1, "commit_string:s set_preedit_string:sii delete_surrounding_text:uu commit:u get_input_popup_surface:no " +
			"grab_keyboard:n destroy:", "activate: deactivate: surrounding_text:suu text_change_cause:u content_type:uu done: unavailable:"},
		{"zwp_virtual_keyboard_manager_v1", 1, "create_virtual_keyboard:on", ""},
		{"zwp_virtual_keyboard_v1", 1, "keymap:uhu key:uuu modifiers:uuuu destroy:", ""},
		{"zwlr_virtual_pointer_manager_v1", 1, "create_virtual_pointer:?on destroy:", ""},
		{"zwlr_virtual_pointer_v1", 1, "motion:uff motion_absolute:uuuuu button:uuu axis:uuf frame: axis_source:u axis_stop:uu axis_discrete:uufi destroy:", ""},
		{"zwlr_data_control_manager_v1", 2, "create_data_source:n get_data_device:no destroy:", ""},
		{"zwlr_data_control_device_v1", 2, "set_selection:?o destroy: set_primary_selection:2?o",
			"data_offer:n>zwlr_data_control_offer_v1 selection:?o finished: primary_selection:2?o"},
		{"zwlr_data_control_offer_v1", 2, "receive:sh destroy:", "offer:s"},
		{"zwlr_data_control_source_v1", 2, "offer:s destroy:", "send:sh cancelled:"},
	}...)
}

// realWayland names the compositor a run has the one test that needs no more open its window
// on: a desktop's own, which draws with a GPU at the scale its user has
const realWayland = "WINDOW_TEST_WAYLAND"

// sway is a compositor of a test's own, with one screen of 1280x800 pixels that is no
// machine's, and the test's connection to it
type sway struct {
	t  testing.TB
	at string // the socket it is told by
	*peer
	process *os.Process
}

// swaying starts a sway and makes it the compositor windows open on; a machine with none to
// start, or no libwayland, skips
func swaying(t testing.TB, config string) *sway {
	t.Helper()
	path, err := exec.LookPath("sway")
	if err != nil {
		t.Skip("no sway to open a window on")
	}
	if err := loadWayland(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	os.Chmod(dir, 0o700)
	conf := filepath.Join(dir, "config")
	os.WriteFile(conf, []byte("output HEADLESS-1 mode 1280x800 position 0 0\ndefault_border none\nfocus_follows_mouse no\n"+
		"xwayland disable\n"+config), 0o600)
	s := &sway{t: t, at: filepath.Join(dir, "sway.sock")}
	cmd := exec.Command(path, "-c", conf)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "DISPLAY=") || strings.HasPrefix(v, "WAYLAND_DISPLAY=")
	}), "XDG_RUNTIME_DIR="+dir, "SWAYSOCK="+s.at, "WLR_BACKENDS=headless", "WLR_RENDERER=pixman", "WLR_LIBINPUT_NO_DEVICES=1")
	log, _ := os.Create(filepath.Join(dir, "log"))
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	s.process = cmd.Process
	t.Cleanup(func() {
		cmd.Process.Signal(unix.SIGTERM)
		cmd.Wait()
	})
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")
	t.Setenv("DISPLAY", "")
	t.Setenv(hostEnv, "")
	t.Setenv("LIBGL_ALWAYS_SOFTWARE", "1")
	t.Setenv("LC_ALL", "C")
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(s.at); err == nil {
			if s.peer, err = meet(); err == nil {
				break
			}
		}
		if time.Now().After(end) {
			said, _ := os.ReadFile(filepath.Join(dir, "log"))
			t.Skipf("sway did not start: %s", said)
		}
	}
	t.Cleanup(func() {
		if !s.gone {
			s.close()
		}
	})
	return s
}

// ask sends sway a message of its own protocol, and returns the answer
func (s *sway) ask(kind uint32, text string) []byte {
	s.t.Helper()
	c, err := net.Dial("unix", s.at)
	if err != nil {
		s.t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	le := binary.LittleEndian
	c.Write(append(le.AppendUint32(le.AppendUint32([]byte("i3-ipc"), uint32(len(text))), kind), text...))
	head := make([]byte, 14)
	if _, err := io.ReadFull(c, head); err != nil {
		s.t.Fatal(err)
	}
	answer := make([]byte, le.Uint32(head[6:]))
	io.ReadFull(c, answer)
	return answer
}

// do has sway run a command as its user binds to a key
func (s *sway) do(command string) {
	s.t.Helper()
	if answer := string(s.ask(0, command)); strings.Contains(answer, `"success": false`) {
		s.t.Fatalf("sway: %s: %s", command, answer)
	}
}

// view is what sway knows of a window
type view struct {
	Pid        int
	AppID      string `json:"app_id"`
	Name       string
	Type       string
	Focused    bool
	Fullscreen int `json:"fullscreen_mode"`
	Rect       struct{ X, Y, Width, Height int }
	Inner      struct{ Width, Height int } `json:"window_rect"` // less a border of sway's
	Nodes      []view
	Floating   []view `json:"floating_nodes"`
}

// views are the windows sway has
func (s *sway) views() (all []view) {
	s.t.Helper()
	var root view
	if err := json.Unmarshal(s.ask(4, ""), &root); err != nil {
		s.t.Fatal(err)
	}
	var walk func(v view)
	walk = func(v view) {
		if v.Pid != 0 {
			all = append(all, v)
		}
		for _, in := range slices.Concat(v.Nodes, v.Floating) {
			walk(in)
		}
	}
	walk(root)
	return all
}

// peer is another program on the compositor
type peer struct {
	compositor
	shm, copies           uintptr
	seat, keyboard, mouse uintptr
	time                  uint32
}

func meet() (*peer, error) {
	p := &peer{}
	if err := p.connect(); err != nil {
		return nil, err
	}
	p.shm, p.copies, p.seat = p.bind("wl_shm", 1), p.bind("zwlr_screencopy_manager_v1", 2), p.bind("wl_seat", 1)
	return p, nil
}

// picture is a screen's pixels, R, G and B in a word each
type picture struct {
	pix           []uint32
	width, height int
}

// screen reads one back, whole, or once it has changed where changed asks for that
func (p *peer) screen(output uintptr, changed bool) (picture, error) {
	var pic picture
	var b *buffer
	var err error
	var format uint32
	done, flipped := false, false
	frame := p.make(p.copies, 0, "zwlr_screencopy_frame_v1", 0, 0, output)
	p.hear(frame, func(event uint32, a *wlArgs) {
		switch event {
		case 0:
			if format = a.uint(0); b != nil || a.uint(3) != 4*a.uint(1) {
				err = fmt.Errorf("a screen of %d bytes a row for %d pixels", a.uint(3), a.uint(1))
				return
			}
			pic.width, pic.height = a.int(1), a.int(2)
			if b, err = p.formed(p.shm, pic.width, pic.height, format); err != nil {
				return
			}
			if changed {
				p.send(frame, 2, b.proxy)
			} else {
				p.send(frame, 0, b.proxy)
			}
		case 1:
			flipped = a.uint(0)&1 != 0
		case 2, 3:
			if done = true; event == 3 {
				err = errors.New("the compositor would not copy its screen")
			}
		}
	})
	wait := time.Second // a look asked for as a screen comes on may never be answered
	if os.Getenv(realWayland) != "" {
		wait = 5 * time.Second
	}
	if !p.until(wait, func() bool { return done || err != nil }) {
		err = errors.New("the compositor copied no screen")
	}
	p.destroy(frame, 1)
	if b == nil || err != nil {
		return pic, cmp.Or(err, errors.New("no screen came"))
	}
	defer p.free(b)
	// The formats a screen comes in: 8 or 10 bits a channel, red or blue the highest
	shift, blueLow := []int{16, 8, 0}, true
	switch format {
	case 0, 1:
	case 0x34324241, 0x34324258: // AB24, XB24
		blueLow = false
	case 0x30335241, 0x30335258: // AR30, XR30
		shift = []int{22, 12, 2}
	case 0x30334241, 0x30334258: // AB30, XB30
		shift, blueLow = []int{22, 12, 2}, false
	default:
		return pic, fmt.Errorf("a screen of format %#x, which the test does not read", format)
	}
	pic.pix = make([]uint32, pic.width*pic.height)
	for y := range pic.height {
		row := y
		if flipped {
			row = pic.height - 1 - y
		}
		for x := range pic.width {
			v := binary.LittleEndian.Uint32(b.pix[(row*pic.width+x)*4:])
			hi, g, lo := v>>shift[0]&0xff, v>>shift[1]&0xff, v>>shift[2]&0xff
			if !blueLow {
				hi, lo = lo, hi
			}
			pic.pix[y*pic.width+x] = hi<<16 | g<<8 | lo
		}
	}
	return pic, nil
}

// formed is a buffer of a format the compositor names
func (p *peer) formed(shm uintptr, width, height int, format uint32) (*buffer, error) {
	fd, pix, err := memory(width * height * 4)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	pool := p.make(shm, 0, "wl_shm_pool", 0, fd, len(pix))
	defer p.destroy(pool, 1)
	return &buffer{proxy: p.make(pool, 0, "wl_buffer", 0, 0, width, height, width*4, format), pix: pix, width: width, height: height}, nil
}

// pointerMost is how large a pointer may be, in pixels a side: a window stretched by one alone
// differs along a whole row or column of it
const pointerMost = 96

func (p picture) save(path string) {
	img := image.NewRGBA(image.Rect(0, 0, p.width, p.height))
	for i, v := range p.pix {
		copy(img.Pix[4*i:], []byte{byte(v >> 16), byte(v >> 8), byte(v), 0xff})
	}
	if f, err := os.Create(path); err == nil {
		png.Encode(f, img)
		f.Close()
	}
}

// find is where on a screen the picture lies pixel for pixel, with how many are other there and
// what holds them all, but for those a compositor's round corners cut: by points across a
// quarter of it, all of which must agree, and then by all of it
func (p picture) find(on picture) (at image.Point, differ int, within image.Rectangle, ok bool) {
	var points []image.Point
	for i := range 48 {
		points = append(points, image.Pt(p.width/8+(i*37)%max(p.width/4, 1), p.height/8+(i*23)%max(p.height/4, 1)))
	}
	for oy := range on.height - p.height + 1 {
	next:
		for ox := range on.width - p.width + 1 {
			for _, q := range points {
				if on.pix[(oy+q.Y)*on.width+ox+q.X] != p.pix[q.Y*p.width+q.X] {
					continue next
				}
			}
			for y := range p.height {
				for x := range p.width {
					corner := min(x, p.width-1-x) + min(y, p.height-1-y)
					if corner >= 64 && on.pix[(oy+y)*on.width+ox+x] != p.pix[y*p.width+x] {
						differ++
						within = within.Union(image.Rect(x, y, x+1, y+1))
					}
				}
			}
			return image.Pt(ox, oy), differ, within, true
		}
	}
	return image.Point{}, 0, within, false
}

// inside runs do on the window's own thread
func inside(w *Window, do func()) {
	done := make(chan struct{})
	select {
	case w.calls <- func() { do(); close(done) }:
		<-done
	case <-w.done:
	}
}

// drawn is the picture of the cells' surface as an RGB raster has a frame, centered on the
// window's backdrop, at the window's cell and under its cursor
func drawn(w *Window, draw func(*glyph.Raster)) (pic picture) {
	inside(w, func() {
		ref := glyph.NewRaster(w.tex.Atlas())
		ref.SetCursor(w.cursor)
		draw(ref)
		pw, ph := ref.Bounds()
		fx, fy := (w.winW-pw)/2, (w.winH-ph)/2
		back := uint32(w.back.R)<<16 | uint32(w.back.G)<<8 | uint32(w.back.B)
		pic = picture{slices.Repeat([]uint32{back}, w.winW*w.winH), w.winW, w.winH}
		for y := range min(ph, w.winH) {
			for x := range min(pw, w.winW) {
				sx, sy := x+max(-fx, 0), y+max(-fy, 0)
				p := ref.Pix()[(sy*pw+sx)*4:]
				pic.pix[(y+max(fy, 0))*w.winW+x+max(fx, 0)] = uint32(p[0])<<16 | uint32(p[1])<<8 | uint32(p[2])
			}
		}
	})
	return pic
}

// appears waits for the frame a program draws of the window's grid to be on a screen of the
// compositor's pixel for pixel, and returns where; what is wrong with the last look, else
func appears(p *peer, w *Window, frame func(*Window) func(*glyph.Raster), wait time.Duration) (at image.Point, wrong string) {
	for end := time.Now().Add(wait); ; time.Sleep(10 * time.Millisecond) {
		want := drawn(w, frame(w))
		for output := range p.screens {
			on, err := p.screen(output, false)
			if err != nil { // of a screen taken away
				wrong = err.Error()
				continue
			}
			at, differ, within, ok := want.find(on)
			// A pointer the compositor draws itself is in the picture of its screen
			pointer := os.Getenv(realWayland) != "" && within.Dx() <= pointerMost && within.Dy() <= pointerMost
			if ok && (differ == 0 || pointer) {
				return at, ""
			}
			if wrong = "the window's cells are nowhere on the screen as they were drawn: stretched, or covered"; ok {
				wrong = fmt.Sprintf("%d of the window's %dx%d pixels are not as they were drawn, all in %v", differ, want.width, want.height, within)
			}
			if time.Now().After(end) {
				if os.Getenv(realWayland) != "" {
					on.save(filepath.Join(os.TempDir(), "window-screen.png"))
					want.save(filepath.Join(os.TempDir(), "window-drawn.png"))
					wrong += "; the screen and what was drawn are window-screen.png and window-drawn.png in " + os.TempDir()
				}
			}
		}
		if time.Now().After(end) {
			return at, wrong
		}
	}
}

// showing has Open show frames by the presenter named whatever GL's renderer is: "cells" and
// "gl" by one that says it is a GPU, the second's textures too small for the cells, and
// "shared" by the CPU's own name
func showing(t testing.TB, with string) {
	if loaded.gl == nil && with != "shared" {
		t.Skip(loaded.noGL)
	}
	name, get := glGetString, glGetIntegerv
	t.Cleanup(func() { glGetString, glGetIntegerv = name, get })
	if with != "shared" {
		glGetString = func(uint32) string { return "a GPU" }
	}
	if with == "gl" {
		glGetIntegerv = func(pname uint32, out *int32) {
			if get(pname, out); pname == glMaxTextureSize {
				*out = 64
			}
		}
	}
}

// presentersThere are what a Wayland window shows frames by
var presentersThere = []string{"cells", "gl", "shared"}

// by is the presenter a window took
func by(w *Window) (with string) {
	inside(w, func() { with = strings.TrimPrefix(fmt.Sprintf("%T", w.presenter), "*window.") })
	return map[string]string{"drawer": "cells", "gpu": "gl"}[with] + map[string]string{"shared": "shared"}[with]
}

// opens opens a window on the test's compositor
func opens(t testing.TB, cfg Config) *Window {
	t.Helper()
	if cfg.Font == nil {
		cfg.Font = atlas.Hack()
	}
	cfg.Title = cmp.Or(cfg.Title, "test")
	w, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if w.way == nil {
		t.Fatal("the window is X11's")
	}
	t.Cleanup(w.Close)
	return w
}

// TestTheCellsReachTheScreenPixelForPixel: what every presenter draws is on the screen as the
// raster has it, no pixel stretched, at every scale and wherever the compositor puts the
// window, tiled or not. A run names a desktop's compositor in WINDOW_TEST_WAYLAND to have this
// said of that one, at the scale it has.
func TestTheCellsReachTheScreenPixelForPixel(t *testing.T) {
	cfg := Config{Font: withFaces(t, atlas.HackFamily()), Cols: 28, Rows: 10, Backdrop: color.RGB{R: 90, G: 10, B: 50}}
	frame := func(w *Window) func(*glyph.Raster) {
		cols, rows := w.Size()
		cells := newPlayer(Config{Cols: cols, Rows: rows}).cells
		copy(cells[min(cols, len(cells)):], strange())
		w.Flush(cells, cols, rows)
		return func(ref *glyph.Raster) {
			name(ref)
			ref.Flush(cells, cols, rows)
		}
	}
	if at := os.Getenv(realWayland); at != "" {
		t.Setenv("WAYLAND_DISPLAY", at)
		t.Setenv(hostEnv, "wayland")
		if err := loadWayland(); err != nil {
			t.Fatal(err)
		}
		p, err := meet()
		if err != nil {
			t.Fatal(err)
		}
		defer p.close()
		w := opens(t, cfg)
		name(w)
		cols, rows := w.Size()
		said := fmt.Sprintf("%dx%d cells by %q at a scale of %.4f", cols, rows, by(w), w.Density())
		if p.copies == 0 { // no wlr-screencopy, as on GNOME
			frame(w)
			until(t, "the compositor to show a frame", func() (shown bool) {
				inside(w, func() { shown = w.way.frames > 0 && !w.unshown })
				return shown
			})
			time.Sleep(3 * time.Second) // for who looks at it
			t.Skipf("SHOWN, NOT READ BACK: %s, a frame of it shown; the compositor lets no program read its screen", said)
		}
		at, wrong := appears(p, w, frame, 20*time.Second)
		cols, rows = w.Size()
		said = fmt.Sprintf("%dx%d cells by %q at a scale of %.4f", cols, rows, by(w), w.Density())
		if wrong != "" {
			t.Fatalf("NOT pixel for pixel: %s, %s", said, wrong)
		}
		t.Logf("PIXEL FOR PIXEL: %s, at %v of the screen", said, at)
		return
	}
	for _, with := range presentersThere {
		t.Run(with, func(t *testing.T) {
			s := swaying(t, "")
			showing(t, with)
			w := opens(t, cfg)
			if got := by(w); got != with {
				t.Fatalf("frames are shown by %q, want %q", got, with)
			}
			name(w)
			for _, scale := range []string{"1", "1.25", "1.5", "1.75", "2", "1.1"} {
				s.do("output HEADLESS-1 scale " + scale)
				for _, place := range []string{"floating disable", "floating enable, resize set 421 299, move position 33 21", "move position 7 50",
					"resize set 400 300, move position 10 3", "floating disable, border pixel 3", "border none"} {
					s.do(place)
					s.answered()
					until(t, "the scale to come", func() bool { return fmt.Sprint(w.Density()) == scale })
					if _, wrong := appears(s.peer, w, frame, 3*time.Second); wrong != "" {
						t.Errorf("at %s, %s: %s", scale, place, wrong)
					}
				}
			}
		})
	}
}

// TestARuneAFaceHasLaterIsDrawnOnWayland: a box is the glyph once AskAgain is called, with no frame
// posted, in each of the pictures the compositor may hold
func TestARuneAFaceHasLaterIsDrawnOnWayland(t *testing.T) {
	for _, with := range presentersThere {
		t.Run(with, func(t *testing.T) {
			s := swaying(t, "")
			showing(t, with)
			face, font := &late{}, atlas.Hack()
			font.Fallback = []glyph.Face{face}
			defer func() { font.Fallback = nil }()
			w := opens(t, Config{Title: "test", Font: font, Cols: 20, Rows: 6})
			s.answered()
			cols, rows := w.Size()
			cells := newPlayer(Config{Cols: cols, Rows: rows}).cells
			copy(cells, []terminal.Cell{{Rune: '漢', Fg: color.RGB{G: 200}, Attrs: terminal.AttrWide}, {Fg: color.RGB{G: 200}, Attrs: terminal.AttrSpacer}})
			w.Flush(cells, cols, rows)
			frame := func(*Window) func(*glyph.Raster) { return func(ref *glyph.Raster) { ref.Flush(cells, cols, rows) } }
			if _, wrong := appears(s.peer, w, frame, 3*time.Second); wrong != "" {
				t.Fatalf("a rune no face has: %s", wrong)
			}
			face.has.Store(1)
			w.AskAgain()
			if _, wrong := appears(s.peer, w, frame, 3*time.Second); wrong != "" {
				t.Errorf("once one has it: %s", wrong)
			}
			w.Flush(cells, cols, rows) // in the other picture
			if _, wrong := appears(s.peer, w, frame, 3*time.Second); wrong != "" {
				t.Errorf("and in a frame more: %s", wrong)
			}
		})
	}
}

// until waits for what holds soon
func until(t testing.TB, what string, holds func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !holds(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited 5 s for %s", what)
		}
	}
}

// TestAnyOrderOfSizesScalesAndZoomsLeavesWholeCells: whatever is done to a window in whatever
// order, its grid is the whole cells its surface has room for, the surface is whole pixels of
// the screen, and the program's frame is on the screen pixel for pixel
func TestAnyOrderOfSizesScalesAndZoomsLeavesWholeCells(t *testing.T) {
	for seed, name := range append(presentersThere, "cells under a bar") {
		t.Run(name, func(t *testing.T) {
			s := swaying(t, "")
			with, _, bar := strings.Cut(name, " ")
			showing(t, with)
			cfg := Config{Title: "test", Font: atlas.Hack(), Cols: 30, Rows: 8, Zoom: glyph.Zoom{Least: 4, Most: 40, Step: 0.5}, OddLines: seed == 2, Backdrop: color.RGB{G: 40, B: 90}}
			var w *Window
			if bar {
				w = barred(t, cfg)
			} else {
				w = opens(t, cfg)
			}
			rng := rand.New(rand.NewPCG(uint64(seed), 7))
			frame := func(w *Window) func(*glyph.Raster) {
				cols, rows := w.Size()
				cells := newPlayer(Config{Cols: cols, Rows: rows}).cells
				w.Flush(cells, cols, rows)
				return func(ref *glyph.Raster) { ref.Flush(cells, cols, rows) }
			}
			var did []string
			for range 40 {
				does := []func() string{
					func() string {
						return "output HEADLESS-1 scale " + []string{"1", "1.25", "1.5", "2", "1.333333", "1.6", "1.1"}[rng.IntN(7)]
					},
					func() string {
						return fmt.Sprintf("fullscreen disable, floating enable, resize set %d %d, move position %d %d", 80+rng.IntN(400), 60+rng.IntN(300), rng.IntN(60), rng.IntN(60))
					},
					func() string { return "fullscreen disable, floating disable, border pixel " + fmt.Sprint(rng.IntN(5)) },
					func() string { return "fullscreen toggle" },
				}
				what := ""
				if k := rng.IntN(len(does) + 2); k < len(does) {
					what = does[k]()
					s.do(what)
				} else {
					dp := 5 + rng.Float64()*35
					what = fmt.Sprintf("a cell of %.2f dp", dp)
					w.SetCell(dp)
				}
				did = append(did, what)
				s.answered()
				at, wrong := appears(s.peer, w, frame, 3*time.Second)
				if wrong == "" && bar {
					wrong = crowns(s, w, at)
				}
				inside(w, func() {
					y := w.way
					cols, rows := w.Size()
					if cols != max(w.winW/w.cw, 1) || rows != max(w.winH/w.ch, 1) {
						wrong = fmt.Sprintf("a grid of %dx%d cells of %dx%d in %dx%d pixels", cols, rows, w.cw, w.ch, w.winW, w.winH)
					}
					for _, side := range [][2]int{{y.whole(y.width), w.winW}, {y.whole(y.height), w.winH}} {
						if side[0]*y.scale.pixels != side[1]*y.scale.to {
							wrong = fmt.Sprintf("%d logical pixels at a scale of %v for %d of the screen's", side[0], y.scale, side[1])
						}
					}
				})
				if wrong != "" {
					t.Fatalf("after %s: %s", strings.Join(did, "; "), wrong)
				}
			}
		})
	}
}

// TestTheCellsSurfaceIsWholePixelsOrTheNearest: at any scale a compositor may name, the cells'
// surface leaves less of the window than spareMost, and is whole pixels of the screen where any
// size so near is, or else the nearest: a fifth of one off at the most at the scales GNOME gives
// screens; and a window that spans cells holds them
func TestTheCellsSurfaceIsWholePixelsOrTheNearest(t *testing.T) {
	y := newWayland(newWindow(Config{Font: atlas.Hack(), Cols: 10, Rows: 5}))
	for named := 60; named <= 480; named++ {
		y.scale = ratio{named, scaleOne}.least()
		for n := 1; n < 1500; n += 1 + n/40 {
			got := y.whole(n)
			if got > n || got < n-spareMost || got < 1 {
				t.Fatalf("at %d/120 a surface of %d logical pixels in %d", named, got, n)
			}
			off := float64(y.scale.off(got)) / float64(y.scale.to)
			if n > spareMost && (off > 0 && y.scale.to <= spareMost+1 || off > 0.2 && slices.Contains([]int{179, 209, 211, 269, 320, 331}, named)) {
				t.Fatalf("at %d/120 a surface of %d logical pixels in %d is %.3f off a whole pixel", named, got, n, off)
			}
			if size := 7 + n%40; y.scale.of(y.whole(y.spans(n, size, 0))) < n*size {
				t.Fatalf("at %d/120 a window of %d cells of %d pixels has no room for them", named, n, size)
			}
		}
	}
	for _, c := range []struct {
		mode, logical [2]int
		want          ratio
		ok            bool
	}{{[2]int{2560, 1440}, [2]int{1712, 963}, ratio{160, 107}, true}, {[2]int{1080, 1920}, [2]int{1104, 621}, ratio{40, 23}, true},
		{[2]int{1280, 800}, [2]int{853, 533}, ratio{}, false}, {[2]int{1280, 800}, [2]int{0, 0}, ratio{}, false}} {
		if got, ok := (&monitor{mode: c.mode, logical: c.logical}).ratio(); got != c.want || ok != c.ok {
			t.Errorf("%v pixels for %v logical are %v, %v, want %v, %v", c.mode, c.logical, got, ok, c.want, c.ok)
		}
	}
}

// ruleNames is xkb_rule_names
type ruleNames struct{ rules, model, layout, variant, options *byte }

// layoutText is a keyboard's layouts as a compositor hands them on
func layoutText(t testing.TB, layouts, variants string) []byte {
	t.Helper()
	lib, err := purego.Dlopen(libXKB, dlNow)
	if err != nil {
		t.Skip(err)
	}
	var fromNames func(ctx uintptr, names *ruleNames, flags uint32) uintptr
	var asText func(keymap uintptr, format uint32) string
	purego.RegisterLibFunc(&fromNames, lib, "xkb_keymap_new_from_names")
	purego.RegisterLibFunc(&asText, lib, "xkb_keymap_get_as_string")
	c := func(s string) *byte { return &append([]byte(s), 0)[0] }
	ctx := xkbContext(0)
	defer xkbContextEnd(ctx)
	keys := fromNames(ctx, &ruleNames{c("evdev"), c("pc105"), c(layouts), c(variants), nil}, 0)
	if keys == 0 {
		t.Skipf("no layouts %s on this system", layouts)
	}
	defer xkbKeymapEnd(keys)
	return append([]byte(asText(keys, 1)), 0)
}

// TestAKeyIsTheOneAnXWindowHas: in any layout and group, with any modifiers, a key is in full
// what the X window makes of it by the same layout, a chord's in a script with no ASCII among
// them; but a final sigma under Caps Lock, which Xlib has as a capital and libxkbcommon has not
func TestAKeyIsTheOneAnXWindowHas(t *testing.T) {
	if err := loadWayland(); err != nil {
		t.Skip(err)
	}
	xvfb(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for _, c := range []struct{ layouts, variants string }{{"us,ru", ""}, {"de,gr", ""}, {"fr,us", ",intl"}, {"us,ara", "dvorak,"}, {"il,ch", ""}} {
		args := []string{c.layouts}
		if c.variants != "" {
			args = append(args, "-variant", c.variants)
		}
		layout(t, append(args, "-model", "pc105", "-rules", "evdev")...)
		w := newWindow(Config{Font: atlas.Hack(), Cols: 10, Rows: 5})
		if w.dpy = xOpenDisplay(0); w.dpy == 0 {
			t.Skip("no X display")
		}
		keys := newKeymap(layoutText(t, c.layouts, c.variants))
		wrong := 0
		for code := uint32(9); code < 248; code++ {
			for state := range uint32(1 << 7) {
				if state&1<<5 != 0 { // Mod3, which no layout here has
					continue
				}
				for group := range uint32(2) {
					ev := keyEvent(w, xKeyPress, code, state|group<<13, 0)
					if got, want := keys.key(code, state, group), keyOf(ev); got != want && got.Text != "ς" && wrong < 5 {
						wrong++
						t.Errorf("%s, key %d, state %#x, group %d: %+v, want %+v", c.layouts, code, state, group, got, want)
					}
				}
			}
		}
		keys.end()
		xCloseDisplay(w.dpy)
	}
}

// typist is a keyboard another program plays, whose keys go to the window with the focus
type typist struct {
	p    *peer
	keys uintptr
	mods uint32
}

func (p *peer) typist(t testing.TB, layouts, variants string) *typist {
	t.Helper()
	k := &typist{p: p, keys: p.make(p.bind("zwp_virtual_keyboard_manager_v1", 1), 0, "zwp_virtual_keyboard_v1", p.seat, 0)}
	text := layoutText(t, layouts, variants)
	fd, pix, err := memory(len(text))
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	copy(pix, text)
	unix.Munmap(pix)
	p.send(k.keys, 0, uint32(1), fd, len(text))
	p.answered()
	return k
}

// The kernel's numbers of the keys the tests type
const (
	keyQ, keyE, keyC, keyV, keyQuote = 16, 18, 46, 47, 40
	keyLeftShift, keyLeftCtrl        = 42, 29
	keyEqual, keyMinus, keyInsert    = 13, 12, 110
)

func (k *typist) set(code uint32, down bool) {
	bit := map[uint32]uint32{keyLeftShift: stateShift, keyLeftCtrl: stateControl}[code]
	state := uint32(0)
	if down {
		state, k.mods = 1, k.mods|bit
	} else {
		k.mods &^= bit
	}
	k.p.time++
	k.p.send(k.keys, 1, k.p.time, code, state)
	if bit != 0 {
		k.p.send(k.keys, 2, k.mods, uint32(0), uint32(0), uint32(0))
	}
	k.p.flush()
}

// types presses keys in turn, those behind a first held with it, and lets go of them
func (k *typist) types(codes ...uint32) {
	for _, code := range codes {
		k.set(code, true)
	}
	for _, code := range slices.Backward(codes) {
		k.set(code, false)
	}
	k.p.answered()
}

// next is the next event a window posted of a kind, any other passed over
func next(t testing.TB, w *Window, kind terminal.EventType) terminal.Event {
	t.Helper()
	for late := time.After(5 * time.Second); ; {
		select {
		case ev := <-w.Events():
			if ev.Type == kind {
				return ev
			}
		case <-late:
			t.Fatalf("no event of kind %v came", kind)
		}
	}
}

// quiet drops what a window has posted, once it has had all the compositor sent it
func quiet(w *Window) {
	inside(w, func() { w.way.answered() })
	for len(w.events) > 0 {
		<-w.events
	}
}

// TestAKeyTypedThroughTheCompositorIsPosted: a key's press, its repeats at the compositor's own
// rate and its release come as the keys in full a program asked for; a dead key composes with
// the next, or is a chord's no more; and a key held as the focus leaves is let go of as lost
func TestAKeyTypedThroughTheCompositorIsPosted(t *testing.T) {
	s := swaying(t, "seat * keyboard_grouping none\n")
	keys := s.typist(t, "us", "intl")
	w := opens(t, Config{Cols: 20, Rows: 5})
	if ev := next(t, w, terminal.EventFocus); !ev.Focused {
		t.Fatal("the window opened without the focus")
	}
	keys.types(keyQ)
	if ev := next(t, w, terminal.EventKey); ev.Rune != 'q' {
		t.Fatalf("q typed is %+v", ev)
	}
	w.SetKeyReport(terminal.KeyReportFull|terminal.KeyReportReleases, terminal.KeySourceHost)
	if ev := next(t, w, terminal.EventKeyReport); ev.Report&terminal.KeyReportReleases == 0 {
		t.Fatalf("asked for releases the window answered %+v", ev)
	}
	key := func() terminal.Event { return next(t, w, terminal.EventKey) }

	keys.set(keyQ, true)
	from := time.Now()
	if ev := key(); ev.Rune != 'q' || ev.Text != "q" || ev.Action != terminal.KeyPress {
		t.Errorf("q pressed is %+v", ev)
	}
	var every, delay time.Duration
	inside(w, func() { every, delay = w.way.every, w.way.delay })
	for i := range 4 {
		if ev := key(); ev.Rune != 'q' || ev.Text != "q" || ev.Action != terminal.KeyRepeat {
			t.Errorf("q held is %+v", ev)
		}
		if took, least := time.Since(from), delay+time.Duration(i)*every; took < least || took > least+300*time.Millisecond {
			t.Errorf("repeat %d came after %v, want %v", i, took, least)
		}
	}
	keys.set(keyQ, false)
	for ev := key(); ev.Action != terminal.KeyRelease; ev = key() {
		if ev.Action != terminal.KeyRepeat {
			t.Fatalf("q let go of is %+v", ev)
		}
	}

	quiet(w)
	keys.types(keyQuote) // dead_acute in this variant
	keys.types(keyE)
	if ev := key(); ev.Text != "é" || ev.Rune != 'e' || ev.Action != terminal.KeyPress {
		t.Errorf("a dead acute and e are %+v", ev)
	}
	if ev := key(); ev.Action != terminal.KeyRelease {
		t.Errorf("then e coming up is %+v", ev)
	}
	keys.types(keyQuote)
	keys.types(keyLeftCtrl, keyC)
	for _, want := range []terminal.Key{terminal.KeyLeftCtrl, terminal.KeyRune, terminal.KeyRune, terminal.KeyLeftCtrl} {
		if ev := key(); ev.Key != want || want == terminal.KeyRune && (ev.Rune != 'c' || ev.Text != "" || ev.Modifiers != terminal.ModCtrl) {
			t.Errorf("Ctrl+C behind a dead key: %+v, want %v", ev, want)
		}
	}

	quiet(w)
	keys.set(keyQ, true)
	key()
	other := opens(t, Config{Cols: 20, Rows: 5, Title: "other"}) // which takes the focus
	if ev := key(); ev.Action != terminal.KeyRelease || !ev.Lost {
		t.Errorf("as the focus left, q held is %+v, want its release, lost", ev)
	}
	if ev := next(t, w, terminal.EventFocus); ev.Focused {
		t.Errorf("the focus leaving is %+v", ev)
	}
	keys.set(keyQ, false)
	other.Close()
	if ev := next(t, w, terminal.EventFocus); !ev.Focused {
		t.Errorf("the focus coming back is %+v", ev)
	}
}

// TestThePointerIsPostedByTheCellUnderIt: at a scale that is no whole number the pointer's
// moves, buttons, drags and wheel name the cell drawn there, the wheel by notches and by what a
// finger slides, with Ctrl a zoom; and that it left is posted
func TestThePointerIsPostedByTheCellUnderIt(t *testing.T) {
	s := swaying(t, "output HEADLESS-1 scale 1.25\n")
	keys := s.typist(t, "us", "")
	w := opens(t, Config{Cols: 20, Rows: 8, Zoom: glyph.Zoom{Least: 4, Most: 40, Step: 0.5}})
	s.do("floating enable, resize set 416 260, move position 40 24")
	until(t, "the size, which stops at whole cells", func() (is bool) {
		inside(w, func() { is = w.way.width == 408 && w.way.height == 240 })
		return is
	})
	cells := newPlayer(Config{Cols: 20, Rows: 8}).cells
	at, wrong := appears(s.peer, w, func(w *Window) func(*glyph.Raster) {
		cols, rows := w.Size()
		if len(cells) != cols*rows {
			cells = newPlayer(Config{Cols: cols, Rows: rows}).cells
		}
		w.Flush(cells, cols, rows)
		return func(ref *glyph.Raster) { ref.Flush(cells, cols, rows) }
	}, 3*time.Second)
	if wrong != "" {
		t.Fatal(wrong)
	}
	w.SetPointerMode(true, true)
	mouse := s.make(s.bind("zwlr_virtual_pointer_manager_v1", 1), 0, "zwlr_virtual_pointer_v1", s.seat, 0)
	var cw, ch, fx, fy int
	inside(w, func() {
		cols, rows := w.Size()
		cw, ch = w.cw, w.ch
		fx, fy = at.X+(w.winW-cols*cw)/2, at.Y+(w.winH-rows*ch)/2
	})
	do := func(request uint32, args ...any) {
		s.time++
		s.send(mouse, request, append([]any{s.time}, args...)...)
		s.send(mouse, 4)
		s.answered()
	}
	to := func(px, py int) { do(1, px, py, 1280, 800) }
	over := func(x, y int) { to(fx+x*cw+cw/2, fy+y*ch+ch/2) }
	has := func(what string, x, y int, button terminal.MouseButton, action terminal.MouseAction, mods terminal.Modifier) {
		t.Helper()
		want := terminal.Event{Type: terminal.EventMouse, MouseX: x, MouseY: y, MouseBtn: button, MouseAction: action, Modifiers: mods}
		if ev := next(t, w, terminal.EventMouse); ev != want {
			t.Errorf("%s: %+v, want %+v", what, ev, want)
		}
	}
	const move, press, release, drag, none = terminal.MouseActionMove, terminal.MouseActionPress, terminal.MouseActionRelease, terminal.MouseActionDrag, terminal.MouseBtnNone
	over(3, 2)
	has("it comes in", 3, 2, none, move, 0)
	over(0, 0)
	has("the first cell", 0, 0, none, move, 0)
	to(fx+7*cw, fy+3*ch) // a cell's own first pixel
	has("a cell's corner", 7, 3, none, move, 0)
	to(fx+7*cw-1, fy+3*ch-1)
	has("the pixel before it", 6, 2, none, move, 0)
	for i, b := range []terminal.MouseButton{terminal.MouseBtnLeft, terminal.MouseBtnRight, terminal.MouseBtnMiddle, terminal.MouseBtnBack, terminal.MouseBtnForward} {
		do(2, 0x110+i, 1)
		has("a button down", 6, 2, b, press, 0)
		do(2, 0x110+i, 0)
		has("and up", 6, 2, b, release, 0)
	}
	do(2, 0x110, 1)
	has("a drag begins", 6, 2, terminal.MouseBtnLeft, press, 0)
	over(9, 5)
	has("it goes on", 9, 5, terminal.MouseBtnLeft, drag, 0)
	to(1200, 700)
	cols, rows := w.Size()
	has("past the edge", cols-1, rows-1, terminal.MouseBtnLeft, drag, 0)
	do(2, 0x110, 0)
	has("and ends there", cols-1, rows-1, terminal.MouseBtnLeft, release, 0)
	next(t, w, terminal.EventMouseLeave)
	over(4, 4)
	has("it comes back", 4, 4, none, move, 0)

	fixed := func(v float64) int { return int(v * 256) }
	notch := func(axis, n int) { do(7, axis, fixed(15*float64(n)), n) }
	notch(0, 1)
	has("the wheel down", 4, 4, terminal.MouseBtnWheelDown, press, 0)
	notch(0, -2)
	has("up", 4, 4, terminal.MouseBtnWheelUp, press, 0)
	has("and up", 4, 4, terminal.MouseBtnWheelUp, press, 0)
	notch(1, 1)
	has("the wheel right", 4, 4, terminal.MouseBtnWheelRight, press, 0)
	for range 5 { // 4 logical pixels each time, two steps of 10
		do(3, 0, fixed(4))
	}
	has("a finger slides", 4, 4, terminal.MouseBtnWheelDown, press, 0)
	has("two steps", 4, 4, terminal.MouseBtnWheelDown, press, 0)
	was := w.Cell()
	keys.set(keyLeftCtrl, true)
	notch(0, -1)
	next(t, w, terminal.EventResize)
	if now := w.Cell(); now <= cmp.Or(was, w.own) {
		t.Errorf("Ctrl and the wheel took a cell of %v to %v", was, now)
	}
	keys.set(keyLeftCtrl, false)
	to(1270, 790)
	next(t, w, terminal.EventMouseLeave)
}

// scribe is an input method of the test's
type scribe struct {
	p        *peer
	method   uintptr
	on       bool
	done     int
	of, says uint32 // the content it is told of
}

// scribe has the peer be the seat's input method
func (p *peer) scribe(t testing.TB) *scribe {
	t.Helper()
	maker := p.bind("zwp_input_method_manager_v2", 1)
	if maker == 0 {
		t.Skip("the compositor takes no input method")
	}
	c := &scribe{p: p}
	c.method = p.make(maker, 0, "zwp_input_method_v2", p.seat, 0)
	p.hear(c.method, func(event uint32, a *wlArgs) {
		switch event {
		case 0:
			c.on = true
		case 1:
			c.on = false
		case 4:
			c.says, c.of = a.uint(0), a.uint(1)
		case 5:
			c.done++
		}
	})
	p.answered()
	return c
}

// writes has the method type a text and go on composing another, with a part of that marked
func (c *scribe) writes(typed string, now composed) {
	if typed != "" {
		c.p.send(c.method, 0, typed)
	}
	if now.text != "" {
		c.p.send(c.method, 1, now.text, now.from, now.to)
	}
	c.p.answered()
	c.p.send(c.method, 3, c.done)
	c.p.answered()
}

// TestAComposedTextLiesAtTheCursor: what an input method composes is on the screen at the cell of the
// program's cursor, pixel for pixel in the window's font, underlined and what is marked reversed,
// the cells around it as they were: at any scale, zoom, text and place, as the window changes under
// it; and nothing of it is left behind it or once the method lost the window
func TestAComposedTextLiesAtTheCursor(t *testing.T) {
	for _, bar := range []bool{false, true} {
		t.Run(fmt.Sprintf("a bar of its own %v", bar), func(t *testing.T) {
			s := swaying(t, "")
			s.typist(t, "us", "")
			c := s.scribe(t)
			open := opens
			if bar {
				open = barred
			}
			w := open(t, Config{Cols: 30, Rows: 8, Zoom: glyph.Zoom{Least: 4, Most: 40, Step: 0.5}, OddLines: true, Backdrop: color.RGB{G: 40, B: 90}})
			until(t, "the method to have the window", func() bool { s.answered(); return c.on })
			rng := rand.New(rand.NewPCG(5, 6))
			var now composed
			var cells []terminal.Cell
			var cursor terminal.Cursor
			frame := func(w *Window) func(*glyph.Raster) {
				cols, rows := w.Size()
				if len(cells) != cols*rows {
					cells = newPlayer(Config{Cols: cols, Rows: rows}).cells
				}
				cursor.X, cursor.Y = min(cursor.X, cols-1), min(cursor.Y, rows-1)
				w.SetCursor(cursor)
				w.Flush(cells, cols, rows)
				return func(ref *glyph.Raster) {
					ref.SetCursor(cursor)
					if now.text == "" {
						ref.Flush(cells, cols, rows)
						return
					}
					at := cursor.Y*cols + cursor.X
					ink, _ := terminal.Cursor{Shape: terminal.CursorBar}.Colors(cells[at], cells[at])
					_, ground := terminal.CellColors(cells[at])
					line, caret := composition{composed: now.sound(), spot: spot{cols: cols, ink: ink, ground: ground}}.line()
					first := min(cursor.X, cols-len(line))
					over := slices.Clone(cells)
					copy(over[cursor.Y*cols+first:], line)
					ref.SetCursor(terminal.Cursor{X: first + caret, Y: cursor.Y, Visible: caret >= 0, Shape: terminal.CursorBar})
					ref.Flush(over, cols, rows)
				}
			}
			texts := []string{"", "", "´", "ni hao", "한글", "漢字かな交じり文 and more of it, longer than any row there is", "aé漢"}
			var did []string
			for range 50 {
				what := ""
				switch rng.IntN(6) {
				case 0:
					what = "output HEADLESS-1 scale " + []string{"1", "1.25", "1.5", "2", "1.333333", "1.6"}[rng.IntN(6)]
					s.do(what)
				case 1:
					what = fmt.Sprintf("fullscreen disable, floating enable, resize set %d %d, move position %d %d", 90+rng.IntN(400), 80+rng.IntN(300), rng.IntN(60), rng.IntN(60))
					s.do(what)
				case 2:
					dp := 8 + rng.Float64()*20
					what = fmt.Sprintf("a cell of %.2f dp", dp)
					w.SetCell(dp)
				case 3:
					cols, rows := w.Size()
					cursor = terminal.Cursor{X: rng.IntN(cols), Y: rng.IntN(rows), Visible: rng.IntN(2) == 0}
					what = fmt.Sprintf("the cursor %+v", cursor)
				default:
					now.text = texts[rng.IntN(len(texts))]
					now.from, now.to = rng.IntN(len(now.text)+2)-1, rng.IntN(len(now.text)+2)-1
					what = fmt.Sprintf("%q, %d to %d", now.text, now.from, now.to)
					c.writes("", now)
				}
				did = append(did, what)
				s.answered()
				if _, wrong := appears(s.peer, w, frame, 3*time.Second); wrong != "" {
					t.Fatalf("after %s: %s", strings.Join(did, "; "), wrong)
				}
			}
			now = composed{"left", 0, 4}
			c.writes("", now)
			if _, wrong := appears(s.peer, w, frame, 3*time.Second); wrong != "" {
				t.Fatal(wrong)
			}
			s.send(c.method, 6) // the method ends
			now = composed{}
			if _, wrong := appears(s.peer, w, frame, 3*time.Second); wrong != "" {
				t.Errorf("once the method is gone: %s", wrong)
			}
		})
	}
}

// TestAComposedTextFitsItsRow: the cells of a composed text are its characters in order, as many as
// the row has room for and none half of a wide one, the marked ones reversed and no other, with the
// cursor or the mark's end among them
func TestAComposedTextFitsItsRow(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	letters := []rune("ab é漢字한…\t\u0301🙂")
	ink, ground := color.RGB{R: 200}, color.RGB{B: 9}
	for range 30000 {
		var b strings.Builder
		for range rng.IntN(14) {
			b.WriteRune(letters[rng.IntN(len(letters))])
		}
		if rng.IntN(20) == 0 {
			b.WriteByte(0xff)
		}
		c := composed{b.String(), rng.IntN(50) - 5, rng.IntN(50) - 5}
		is := c.sound()
		cols := 1 + rng.IntN(20)
		cells, caret := composition{composed: is, spot: spot{cols: cols, ink: ink, ground: ground}}.line()
		if len(cells) == 0 || len(cells) > cols || caret >= len(cells) {
			t.Fatalf("%+v in %d cells has %d, its cursor at %d", c, cols, len(cells), caret)
		}
		if stands := is.from >= 0 && is.from == is.to; stands != (caret >= 0) {
			t.Fatalf("%+v in %d cells: its cursor is at %d", c, cols, caret)
		}
		text, marked := "", ""
		for i, cell := range cells {
			if cell.Attrs&terminal.AttrWide != 0 && (i+1 == len(cells) || cells[i+1].Attrs&terminal.AttrSpacer == 0) ||
				cell.Attrs&terminal.AttrSpacer != 0 && (i == 0 || cells[i-1].Attrs&terminal.AttrWide == 0) {
				t.Fatalf("%+v in %d cells has half a character at %d", c, cols, i)
			}
			if cell.Attrs&terminal.AttrUnderline == 0 {
				t.Fatalf("%+v in %d cells is not underlined at %d", c, cols, i)
			}
			if cell.Attrs&terminal.AttrSpacer == 0 {
				text += string(cell.Rune)
				if cell.Fg == ground {
					marked += string(cell.Rune)
				}
			}
		}
		shown := func(s string) string {
			return strings.Map(func(r rune) rune {
				if r == '\t' || r == 0x301 {
					return -1
				}
				return r
			}, s)
		}
		all := shown(is.text) + " "
		if len(cells) < cols && strings.TrimRight(text, " ") != strings.TrimRight(all, " ") || !strings.Contains(" "+all+" ", strings.TrimSpace(text)) {
			t.Fatalf("%+v in %d cells reads %q", c, cols, text)
		}
		if is.from >= 0 && !strings.Contains(" "+shown(is.text[is.from:is.to])+" ", strings.TrimSpace(marked)) || is.from < 0 && marked != "" {
			t.Fatalf("%+v in %d cells has %q marked", c, cols, marked)
		}
	}
}

// TestWhatAnInputMethodEndsWithIsTyped: its text comes a character at a time as keys of their own,
// whatever is composed on, no control character of it, and while it says so alone; and the method is
// told that the window is a terminal's and where the cursor is, as that moves
func TestWhatAnInputMethodEndsWithIsTyped(t *testing.T) {
	s := swaying(t, "output HEADLESS-1 scale 1.25\nfor_window [title=test] floating enable, move position 10 10\n")
	keys := s.typist(t, "us", "")
	var mu sync.Mutex
	var of uintptr
	var told [][4]int
	marshal := wlMarshal
	wlMarshal = func(proxy uintptr, op uint32, iface uintptr, version, flags uint32, args *wlArgs) uintptr {
		if mu.Lock(); proxy == of && op == 6 {
			told = append(told, [4]int{args.int(0), args.int(1), args.int(2), args.int(3)})
		}
		mu.Unlock()
		return marshal(proxy, op, iface, version, flags, args)
	}
	t.Cleanup(func() { wlMarshal = marshal })
	w := opens(t, Config{Cols: 40, Rows: 8})
	inside(w, func() { mu.Lock(); of = w.way.method.text; mu.Unlock() })
	c := s.scribe(t)
	until(t, "the method to have the window", func() bool { s.answered(); return c.on })
	if c.of != 13 {
		t.Errorf("the method is told of a purpose %d, want a terminal's, 13", c.of)
	}
	w.SetKeyReport(terminal.KeyReportReleases, terminal.KeySourceHost)
	quiet(w)
	has := func(what, want string) {
		t.Helper()
		for _, r := range want {
			for _, action := range []terminal.KeyAction{terminal.KeyPress, terminal.KeyRelease} {
				ev := next(t, w, terminal.EventKey)
				if ev.Key != terminal.KeyRune || ev.Rune != r || ev.Action != action {
					t.Errorf("%s: %+v, want %q with action %v", what, ev, r, action)
				}
			}
		}
		inside(w, func() { w.way.answered() })
		if len(w.events) > 0 {
			t.Errorf("%s: %+v behind it", what, <-w.events)
		}
	}
	c.writes("漢字", composed{})
	has("a text", "漢字")
	c.writes("é", composed{"n", 1, 1})
	has("one with another composed on", "é")
	c.writes("", composed{"ni", 2, 2})
	has("one composed alone", "")
	c.writes("a\tb\n\x1b[c", composed{})
	has("one with control characters", "ab[c")

	cols, rows := w.Size()
	var cw, ch, winH int
	inside(w, func() { cw, ch, winH = w.cw, w.ch, w.way.height })
	at := func(x, y int, visible bool) {
		t.Helper()
		w.SetCursor(terminal.Cursor{X: x, Y: y, Visible: visible})
		w.Flush(newPlayer(Config{Cols: cols, Rows: rows}).cells, cols, rows)
		want := [4]int{x * cw * 4 / 5, y * ch * 4 / 5, 0, 0}
		var last [4]int
		until(t, fmt.Sprintf("the method to be told of the cursor at %d, %d", x, y), func() bool {
			mu.Lock()
			defer mu.Unlock()
			if len(told) > 0 {
				last = told[len(told)-1]
			}
			return last[0] == want[0] && last[1] == want[1] && last[2] > 0 && last[3] > 0 && last[1]+last[3] <= winH
		})
	}
	at(7, 3, true)
	at(39, 7, true)
	at(5, 0, false)
	mu.Lock()
	n := len(told)
	mu.Unlock()
	for range 5 {
		w.Flush(newPlayer(Config{Cols: cols, Rows: rows}).cells, cols, rows)
		inside(w, func() {})
	}
	if mu.Lock(); len(told) != n {
		t.Errorf("the method is told %d times more of a cursor that stands", len(told)-n)
	}
	mu.Unlock()

	// A key the method lets through is the window's, and one it takes stops the one that repeats
	keys.set(keyLeftCtrl, false)
	quiet(w)
	keys.set(30, true)
	next(t, w, terminal.EventKey)
	inside(w, func() {
		if w.way.repeating == 0 {
			t.Error("a key held does not repeat with a method there")
		}
	})
	c.writes("", composed{"a", 1, 1})
	until(t, "the repeat to end", func() (is bool) {
		inside(w, func() { is = w.way.repeating == 0 })
		return is
	})
	keys.set(30, false)
}

// clips is another program that holds and reads the selections with no window, as a clipboard's
// manager does
type clips struct {
	p      *peer
	maker  uintptr
	device uintptr
	kinds  map[uintptr][]string
	now    [2]uintptr // each selection's offer
}

func (p *peer) clips(t testing.TB) *clips {
	c := &clips{p: p, maker: p.bind("zwlr_data_control_manager_v1", 2), kinds: map[uintptr][]string{}}
	if c.maker == 0 {
		t.Skip("the compositor has no wlr-data-control")
	}
	c.device = p.make(c.maker, 1, "zwlr_data_control_device_v1", 0, p.seat)
	p.hear(c.device, func(event uint32, a *wlArgs) {
		switch event {
		case 0:
			offer := a.proxy(0)
			p.hear(offer, func(_ uint32, a *wlArgs) { c.kinds[offer] = append(c.kinds[offer], a.text(0)) })
		case 1:
			c.now[Clipboard] = a.proxy(0)
		case 3:
			c.now[Primary] = a.proxy(0)
		}
	})
	p.answered()
	return c
}

// holds has the program hold text as sel: handed over "whole", as nothing by one that
// "refuses", never by one that says "nothing", or its first half alone by one that "stalls"
func (c *clips) holds(sel Selection, how, text string) {
	source := c.p.make(c.maker, 0, "zwlr_data_control_source_v1", 0)
	c.p.hear(source, func(event uint32, a *wlArgs) {
		if event != 0 {
			return
		}
		switch fd := int(a.int(1)); how {
		case "whole":
			go give(fd, text)
		case "refuses":
			unix.Close(fd)
		case "stalls":
			unix.Write(fd, []byte(text[:len(text)/2]))
		}
	})
	c.p.send(source, 0, "text/plain;charset=utf-8")
	c.p.send(c.device, map[Selection]uint32{Clipboard: 0, Primary: 2}[sel], source)
	c.p.answered()
}

// reads is sel's text as the program reads it
func (c *clips) reads(sel Selection) string {
	c.p.answered()
	offer := c.now[sel]
	if !slices.Contains(c.kinds[offer], "text/plain;charset=utf-8") {
		return "no text"
	}
	var pipe [2]int
	unix.Pipe2(pipe[:], unix.O_CLOEXEC|unix.O_NONBLOCK)
	c.p.send(offer, 0, "text/plain;charset=utf-8", pipe[1])
	c.p.flush()
	unix.Close(pipe[1])
	from := os.NewFile(uintptr(pipe[0]), "selection")
	defer from.Close()
	text, _ := drain(from, 1<<30)
	return text
}

// answer is what an ask is answered with while the other program is served, "refused" for none
func (c *clips) answer(t testing.TB, asked <-chan string) string {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); c.p.read(2 * time.Millisecond) {
		select {
		case text, ok := <-asked:
			if !ok {
				return "refused"
			}
			return text
		default:
		}
	}
	t.Fatal("an ask got no answer")
	return ""
}

// TestTheSelectionsGoBothWays: what a window copies any program reads, however long and however
// soon behind another copy, and what another holds is the window's paste, or the answer of an
// ask: "" where there is none, and none at all for a text longer than it takes or of an owner
// that falls silent. Each selection keeps its own.
func TestTheSelectionsGoBothWays(t *testing.T) {
	s := swaying(t, "")
	s.typist(t, "us", "")
	other := s.clips(t)
	w := opens(t, Config{Cols: 20, Rows: 5})
	if ev := next(t, w, terminal.EventFocus); !ev.Focused {
		t.Fatal("no focus")
	}
	long := strings.Repeat("0123456789abcde\n", 1<<18) // 4 MB
	ask := func(sel Selection, most int) string { return other.answer(t, w.AskSelection(sel, most)) }
	for sel, name := range []string{"the clipboard", "the primary selection"} {
		sel := Selection(sel)
		if got := ask(sel, 100); got != "" {
			t.Errorf("%s, empty, is %q", name, got)
		}
		for _, text := range []string{"héllo\nworld ✓", "and at once another", long} {
			if !w.Copy(sel, text) {
				t.Fatalf("%s took no copy", name)
			}
			inside(w, func() {})
			until(t, "the copy", func() bool { return other.reads(sel) == text })
			if got := ask(sel, len(text)); got != text {
				t.Errorf("%s of the window's own reads %.20q of %d bytes to itself", name, got, len(got))
			}
		}
		for _, c := range []struct {
			how, text string
			most      int
			want      string
		}{{"whole", "from elsewhere ü", 100, "from elsewhere ü"}, {"whole", long, len(long), long}, {"whole", long, len(long) - 1, "refused"},
			{"whole", "12345", 4, "refused"}, {"refuses", "x", 100, ""}, {"nothing", "x", 100, "refused"}, {"stalls", "abcdef", 100, "refused"}} {
			other.holds(sel, c.how, c.text)
			from := time.Now()
			inside(w, func() { w.way.answered() })
			if got := ask(sel, c.most); got != c.want {
				t.Errorf("%s of %d bytes, an owner that hands it over %q, asked for %d: %.20q, want %.20q", name, len(c.text), c.how, c.most, got, c.want)
			}
			if took := time.Since(from); (c.how == "nothing" || c.how == "stalls") != (took >= askWait) {
				t.Errorf("%s, an owner that hands it over %q: answered in %v", name, c.how, took)
			}
		}
		other.holds(sel, "whole", name)
	}
	inside(w, func() { w.way.answered() })
	quiet(w)
	for sel, name := range []string{"the clipboard", "the primary selection"} {
		w.Paste(Selection(sel))
		pasted := make(chan string, 1)
		go func() { pasted <- next(t, w, terminal.EventPaste).Text }()
		if got := other.answer(t, pasted); got != name {
			t.Errorf("%s pastes %q", name, got)
		}
	}
	if w.Copy(Primary+1, "x") {
		t.Error("a selection there is not took a copy")
	}
}

// TestWithoutTheFocusASelectionWaits: a window without the keyboard's focus is refused what it
// asks for at once, and pastes nothing; what it copied is the selection once it has the focus
func TestWithoutTheFocusASelectionWaits(t *testing.T) {
	s := swaying(t, "")
	s.typist(t, "us", "")
	other := s.clips(t)
	w := opens(t, Config{Cols: 20, Rows: 5, Class: "first"})
	opens(t, Config{Cols: 20, Rows: 5, Class: "second"})
	for ev := next(t, w, terminal.EventFocus); ev.Focused; ev = next(t, w, terminal.EventFocus) {
	}
	other.holds(Clipboard, "whole", "another's")
	from := time.Now()
	if got := other.answer(t, w.AskSelection(Clipboard, 100)); got != "refused" || time.Since(from) > askWait/2 {
		t.Errorf("asked for without the focus the clipboard is %q in %v, want a refusal at once", got, time.Since(from))
	}
	w.Paste(Clipboard)
	if !w.Copy(Clipboard, "lost") || !w.Copy(Clipboard, "copied meanwhile") {
		t.Error("a copy without the focus was refused")
	}
	inside(w, func() { w.way.answered() })
	if other.p.answered(); len(other.kinds[other.now[Clipboard]]) != 1 { // the window's come as more
		t.Error("without the focus the window's copy is the clipboard's")
	}
	s.do(`[app_id="first"] focus`)
	until(t, "the copy", func() bool { return other.reads(Clipboard) == "copied meanwhile" })
	for len(w.events) > 0 {
		if ev := <-w.events; ev.Type == terminal.EventPaste {
			t.Errorf("without the focus %q was pasted", ev.Text)
		}
	}
}

// launched is a window a launcher's command opens: this test run again by TestALaunchersEntry,
// for the class in the environment until it is closed
const launched = "WINDOW_TEST_LAUNCHED"

// TestALaunchersEntryAndItsWindowAreOne: a window opened by a desktop entry's command is known
// to the compositor by the entry's own name, which is Config.Class or else the program's file,
// so a launcher, a dock or a rule for the one finds the other
func TestALaunchersEntryAndItsWindowAreOne(t *testing.T) {
	if class, ok := os.LookupEnv(launched); ok {
		w, err := Open(Config{Title: "launched", Font: atlas.Hack(), Cols: 10, Rows: 3, Class: class})
		if err != nil {
			t.Fatal(err)
		}
		next(t, w, terminal.EventClosed)
		w.Close()
		return
	}
	s := swaying(t, "")
	apps := filepath.Join(t.TempDir(), "applications")
	os.MkdirAll(apps, 0o700)
	program := filepath.Join(t.TempDir(), "vif")
	if err := os.Symlink(os.Args[0], program); err != nil {
		t.Skip(err)
	}
	run := " -test.run ^TestALaunchersEntryAndItsWindowAreOne$"
	for entry, command := range map[string]string{
		"alterm.desktop": "env " + launched + "=alterm " + os.Args[0] + run,
		"vif.desktop":    "env " + launched + "= " + program + run,
	} {
		os.WriteFile(filepath.Join(apps, entry), []byte("[Desktop Entry]\nType=Application\nName=x\nExec="+command+"\n"), 0o600)
		file, _ := os.ReadFile(filepath.Join(apps, entry))
		_, exec, _ := strings.Cut(string(file), "Exec=")
		exec, _, _ = strings.Cut(exec, "\n")
		s.do("exec " + exec)
		until(t, "the window of "+entry, func() bool { return len(s.views()) == 1 })
		if v := s.views()[0]; v.AppID+".desktop" != entry {
			t.Errorf("the window %s opens is known as %q", entry, v.AppID)
		}
		s.do(fmt.Sprintf("[app_id=%q] kill", strings.TrimSuffix(entry, ".desktop"))) // a rule by the name
		until(t, "its end", func() bool { return len(s.views()) == 0 })
	}
}

// TestTheCompositorAndTheWindowAgreeOnItsState: its title, full screen and back to the size it
// had, whether the window or its user asked, a close, and a window that opens in full screen,
// whose grid is then the screen's; a title too long for a request is cut, and minimizing one
// that is not minimized leaves it as it is
func TestTheCompositorAndTheWindowAgreeOnItsState(t *testing.T) {
	s := swaying(t, "output HEADLESS-1 scale 1.25\nfor_window [app_id=small] floating enable\n")
	w := opens(t, Config{Title: "a title ✓", Class: "small", Cols: 40, Rows: 10})
	if cols, rows := w.Size(); cols != 40 || rows != 10 {
		t.Errorf("opened at %dx%d cells, want the 40x10 asked for", cols, rows)
	}
	named := func(want string) {
		t.Helper()
		until(t, "the title", func() bool { return s.views()[0].Name == want })
	}
	named("a title ✓")
	w.SetTitle("another")
	named("another")
	w.SetTitle(strings.Repeat("é", 5000))
	named(strings.Repeat("é", wireMost/2))
	w.SetTitle("cut\x00here\xff")
	named("cut")
	w.Bell()
	w.Suspend()
	for _, ask := range []func(on bool){w.SetFullscreen, func(bool) { s.do("fullscreen toggle") }} {
		quiet(w)
		ask(true)
		if ev := next(t, w, terminal.EventResize); !w.Fullscreen() || ev.Width != 1280/15 || ev.Height != 800/30 {
			t.Errorf("in full screen, %v, the grid is %dx%d, want %dx%d", w.Fullscreen(), ev.Width, ev.Height, 1280/15, 800/30)
		}
		quiet(w) // sway has a size answered late for the one to go back to
		ask(false)
		if ev := next(t, w, terminal.EventResize); w.Fullscreen() || ev.Width != 40 || ev.Height != 10 {
			t.Errorf("back from full screen, %v, the grid is %dx%d, want 40x10", w.Fullscreen(), ev.Width, ev.Height)
		}
	}
	s.do("kill")
	next(t, w, terminal.EventClosed)
	w.Close()

	w = opens(t, Config{Cols: 40, Rows: 10, Fullscreen: true})
	if cols, rows := w.Size(); !w.Fullscreen() || cols != 1280/15 || rows != 800/30 || len(w.events) > 0 {
		t.Errorf("opened in full screen, %v, at %dx%d cells with %d events posted", w.Fullscreen(), cols, rows, len(w.events))
	}
}

// TestMaximizedIsWhatTheCompositorNames: Maximized is what each configure names, but one of full
// screen alone, which leaves it as it was; a window opened with Config.Maximized says no once it is
// given back its size. To a shell of version 1, which has no tiles, sway names one maximized.
func TestMaximizedIsWhatTheCompositorNames(t *testing.T) {
	s := swaying(t, "")
	shells := way.interfaces["xdg_wm_base"]
	defer func(version int32) { shells.version = version }(shells.version)
	shells.version = 1
	w := opens(t, Config{Cols: 20, Rows: 5, Maximized: true})
	if !w.Maximized() {
		t.Error("opened maximized, Maximized is false")
	}
	for _, c := range []struct {
		do          string
		full, grown bool // as sway names it then
		want        bool
	}{
		{"floating enable", false, false, false},
		{"fullscreen enable", true, false, false},
		{"fullscreen disable", false, false, false},
		{"floating disable", false, true, true},
		{"fullscreen enable", true, true, true},
		{"floating enable", true, false, true},
		{"fullscreen disable", false, false, false},
	} {
		s.do(c.do)
		until(t, c.do, func() (is bool) {
			inside(w, func() { is = w.way.ask.full == c.full && w.way.ask.grown == c.grown && !w.way.asked })
			return is
		})
		if w.Maximized() != c.want {
			t.Errorf("%s: named full screen %v and maximized %v, Maximized is %v", c.do, c.full, c.grown, !c.want)
		}
	}
}

// TestAWindowOutOfSightHoldsItsFrameAndAnswers: a window on a workspace nobody looks at, or with
// its screen off or taken away, is shown no frame, says how long it has held one, and does all
// else it is told meanwhile, its closing too; in sight again it has the newest, with GL's context
// lost since, as a sleep may lose it. One that waits for no refresh goes on.
func TestAWindowOutOfSightHoldsItsFrameAndAnswers(t *testing.T) {
	for _, with := range presentersThere {
		for _, free := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/NoRefreshWait=%v", with, free), func(t *testing.T) {
				s := swaying(t, "")
				showing(t, with)
				w := opens(t, Config{Cols: 20, Rows: 5, NoRefreshWait: free})
				p := newPlayer(Config{Cols: 20, Rows: 5})
				flush := func() {
					cols, rows := w.Size()
					if len(p.cells) != cols*rows {
						p = newPlayer(Config{Cols: cols, Rows: rows})
					}
					p.step(3)
					w.Flush(p.cells, cols, rows)
				}
				flush()
				for _, way := range [][2]string{{"workspace 2", "workspace 1"}, {"output HEADLESS-1 power off", "output HEADLESS-1 power on"},
					{"output HEADLESS-1 disable", "output HEADLESS-1 enable"}} {
					s.do(way[0])
					s.answered()
					for range 12 {
						flush()
						time.Sleep(5 * time.Millisecond)
					}
					if held := w.Blocked(); !free && held < 50*time.Millisecond {
						t.Errorf("%s: a frame is held for %v", way[0], held)
					} else if free {
						until(t, "a frame that waits for no refresh", func() bool { return w.Blocked() == 0 })
					}
					w.SetTitle(way[0])
					titled := func() bool { return slices.ContainsFunc(s.views(), func(v view) bool { return v.Name == way[0] }) }
					within(t, "an answer out of sight", func() { inside(w, func() { w.way.answered() }) })
					if len(s.views()) > 0 { // sway lists none that has no screen
						until(t, "the title", titled)
					}
					if with == "cells" {
						inside(w, func() {
							g := context(w.presenter)
							eglMakeCurrent(g.display, 0, 0, 0)
							eglDestroyContext(g.display, g.context)
						})
						flush()
					}
					if s.do(way[1]); free { // whose newest was handed on: sway copies a screen come on once that changes
						time.Sleep(100 * time.Millisecond)
						flush()
					}
					if _, wrong := appears(s.peer, w, func(w *Window) func(*glyph.Raster) {
						cols, rows := w.Size()
						return func(ref *glyph.Raster) { ref.Flush(p.cells, cols, rows) }
					}, 3*time.Second); wrong != "" {
						t.Errorf("%s: %s", way[1], wrong)
					}
					until(t, "the title, in sight again", titled)
				}
				s.do("workspace 2")
				flush()
				within(t, "the close of a window out of sight", w.Close)
			})
		}
	}
}

// TestFramesKeepToTheScreensRefresh: of a program that flushes without end a window shows a
// frame a refresh, the newest there is, and with Config.NoRefreshWait one in 4 ms at the most;
// one after a rest goes at once either way
func TestFramesKeepToTheScreensRefresh(t *testing.T) {
	s := swaying(t, "output HEADLESS-1 mode 1280x800@50Hz\n")
	for _, free := range []bool{false, true} {
		w := opens(t, Config{Cols: 20, Rows: 5, NoRefreshWait: free})
		frames := func() (n int) { inside(w, func() { n = w.way.frames }); return n }
		p := newPlayer(Config{Cols: 20, Rows: 5})
		flush := func() {
			p.step(1)
			w.Flush(p.cells, 20, 5)
		}
		flush()
		time.Sleep(100 * time.Millisecond)
		had := frames()
		flush()
		inside(w, func() {})
		if got := frames() - had; got != 1 {
			t.Errorf("NoRefreshWait %v: a frame after a rest took %d commits at once, want 1", free, got)
		}
		had = frames()
		from := time.Now()
		for time.Since(from) < time.Second {
			flush()
			time.Sleep(200 * time.Microsecond)
		}
		got, most, least := float64(frames()-had)/time.Since(from).Seconds(), 53.0, 25.0
		if free {
			most, least = 253, 100
		}
		if got > most || got < least {
			t.Errorf("NoRefreshWait %v: %.0f frames a second on a screen of 50 Hz, want %v to %v", free, got, least, most)
		}
		w.Close()
	}
	_ = s
}

// TestACompositorThatGoesIsTheWindowsClose: killed under a window, whatever shows its frames, it
// is one EventClosed, and what was asked of a selection is refused
func TestACompositorThatGoesIsTheWindowsClose(t *testing.T) {
	for _, with := range presentersThere {
		t.Run(with, func(t *testing.T) {
			s := swaying(t, "")
			s.typist(t, "us", "")
			showing(t, with)
			other := s.clips(t)
			w := opens(t, Config{Cols: 20, Rows: 5})
			next(t, w, terminal.EventFocus)
			p := newPlayer(Config{Cols: 20, Rows: 5})
			w.Flush(p.cells, 20, 5)
			other.holds(Clipboard, "nothing", "x")
			inside(w, func() { w.way.answered() })
			asked := w.AskSelection(Clipboard, 10)
			s.process.Kill()
			p.step(3)
			w.Flush(p.cells, 20, 5)
			next(t, w, terminal.EventClosed)
			if _, ok := <-asked; ok {
				t.Error("an ask was answered with the compositor gone")
			}
			within(t, "its close", w.Close)
			if len(w.events) > 0 {
				t.Errorf("then %+v came", <-w.events)
			}
		})
	}
}

// TestWhereNoCellIsAWaylandWindowIsItsBackdrop: from its opening to its first frame, and past its
// whole cells from then on, in the color set last, with a frame or none
func TestWhereNoCellIsAWaylandWindowIsItsBackdrop(t *testing.T) {
	for _, with := range presentersThere {
		t.Run(with, func(t *testing.T) {
			s := swaying(t, "output HEADLESS-1 scale 1.5\n")
			showing(t, with)
			w := opens(t, Config{Cols: 20, Rows: 5, Backdrop: color.RGB{R: 200, G: 100, B: 50}})
			s.do("floating disable")
			edges := func(what string, want uint32) {
				t.Helper()
				until(t, what, func() bool {
					on, err := s.screen(slices.Collect(func(yield func(uintptr) bool) {
						for o := range s.screens {
							if !yield(o) {
								return
							}
						}
					})[0], false)
					return err == nil && on.pix[0] == want && on.pix[len(on.pix)-1] == want
				})
			}
			edges("the window before a frame", 0xc86432)
			w.SetBackdrop(color.RGB{R: 1, G: 2, B: 3})
			edges("another backdrop before a frame", 0x010203)
			cols, rows := w.Size()
			w.Flush(newPlayer(Config{Cols: cols, Rows: rows}).cells[:(cols-2)*(rows-2)], cols-2, rows-2)
			edges("a frame that leaves an edge", 0x010203)
			w.SetBackdrop(color.RGB{G: 255})
			edges("another backdrop with no frame", 0x00ff00)
			w.SetBackdrop(color.RGB{B: 255})
			w.Flush(newPlayer(Config{Cols: cols, Rows: rows}).cells[:(cols-2)*(rows-2)], cols-2, rows-2)
			edges("and with one", 0x0000ff)
		})
	}
}

// TestAWindowOpensWhereItsUserHasIt: on the compositor where one is, whether or not it draws
// title bars, on the X server where there is none, and on the one TERMINAL_WINDOW names, with no
// other tried; a name that is neither's is an error
func TestAWindowOpensWhereItsUserHasIt(t *testing.T) {
	bare := func(t *testing.T) { // a compositor that draws no title bar
		path, err := exec.LookPath("weston")
		if err != nil {
			t.Skip("no weston to open a window with no title bar on")
		}
		dir := t.TempDir()
		os.Chmod(dir, 0o700)
		cmd := exec.Command(path, "--backend=headless", "--renderer=pixman", "--socket=bare", "--idle-time=0", "--no-config")
		cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+dir)
		if err := cmd.Start(); err != nil {
			t.Skip(err)
		}
		t.Cleanup(func() { cmd.Process.Signal(unix.SIGTERM); cmd.Wait() })
		t.Setenv("XDG_RUNTIME_DIR", dir)
		t.Setenv("WAYLAND_DISPLAY", "bare")
		until(t, "weston", func() bool { _, err := os.Stat(filepath.Join(dir, "bare")); return err == nil })
	}
	for _, c := range []struct {
		name, named string
		compositor  func(t *testing.T)
		x           bool
		want        string // "" for an error
	}{
		{"a compositor and an X server", "", func(t *testing.T) { swaying(t, "") }, true, "wayland"},
		{"a compositor alone", "", func(t *testing.T) { swaying(t, "") }, false, "wayland"},
		{"an X server alone", "", nil, true, "x11"},
		{"a compositor that is gone", "", func(t *testing.T) { t.Setenv("WAYLAND_DISPLAY", "gone") }, true, "x11"},
		{"no title bar", "", bare, true, "wayland"},
		{"X11 named", "x11", func(t *testing.T) { swaying(t, "") }, true, "x11"},
		{"X11 named where it is not", "x11", func(t *testing.T) { swaying(t, "") }, false, ""},
		{"Wayland named where it is not", "wayland", func(t *testing.T) { t.Setenv("WAYLAND_DISPLAY", "gone") }, true, ""},
		{"neither named", "quartz", func(t *testing.T) { swaying(t, "") }, true, ""},
		{"neither there", "", nil, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := loadWayland(); err != nil {
				t.Skip(err)
			}
			t.Setenv("WAYLAND_DISPLAY", "")
			t.Setenv("DISPLAY", "")
			if c.compositor != nil {
				c.compositor(t)
			}
			if c.x {
				xvfb(t)
			}
			t.Setenv(hostEnv, c.named)
			w, err := Open(Config{Title: "test", Font: atlas.Hack(), Cols: 10, Rows: 3})
			got := ""
			if err == nil {
				if got = "x11"; w.way != nil {
					got = "wayland"
				}
				w.Close()
			}
			if got != c.want {
				t.Errorf("opened %q, %v, want %q", got, err, c.want)
			}
		})
	}
}

// lacking is a Wayland window whose compositor is taken to have less than it has
type lacking struct {
	*wayland
	what []string
}

func (l lacking) open(cfg Config) error {
	err := l.connect()
	if err != nil {
		return err
	}
	for _, name := range l.what {
		delete(l.globals, name)
	}
	if err = l.create(cfg); err == nil {
		if l.presenter, err = newPresenter(l.Window); err == nil {
			l.recell()
			return nil
		}
	}
	l.release()
	return err
}

// barred opens a window on the test's compositor as on one that draws no title bar
func barred(t testing.TB, cfg Config) *Window {
	t.Helper()
	cfg.Title, cfg.Font = cmp.Or(cfg.Title, "test"), cmp.Or(cfg.Font, atlas.Hack())
	w, err := hostKind{loadWayland, func(w *Window) host { return lacking{newWayland(w), []string{"zxdg_decoration_manager_v1"}} }}.open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return w
}

// crowns is what is wrong with the bar of a window whose cells are at a point of the screen: that
// it lies over them pixel for pixel as it was drawn, and the compositor counts it to the window
func crowns(s *sway, w *Window, cells image.Point) (wrong string) {
	var strip picture
	var size [2]int
	inside(w, func() {
		y := w.way
		if size = [2]int{y.width, y.height + y.crown}; y.crown == 0 {
			return
		}
		b := y.bar.strip.picture
		strip = picture{make([]uint32, b.width*b.height), b.width, b.height}
		for i := range strip.pix {
			strip.pix[i] = uint32(b.pix[4*i+2])<<16 | uint32(b.pix[4*i+1])<<8 | uint32(b.pix[4*i])
		}
	})
	v := s.views()[0]
	switch full := v.Fullscreen != 0; {
	case full != (strip.pix == nil):
		return fmt.Sprintf("in full screen, %v, a bar of %d pixels", full, strip.height)
	case [2]int{v.Inner.Width, v.Inner.Height} != size:
		return fmt.Sprintf("a window of %v with its bar is one of %v to the compositor", size, v.Inner)
	case full:
		return ""
	}
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		on, err := s.screen(slices.Collect(maps.Keys(s.screens))[0], false)
		if err != nil {
			return err.Error()
		}
		for top := cells.Y - strip.height; top > cells.Y-strip.height-2*spareMost; top-- {
			same := true
			for y := max(-top, 0); y < strip.height && same; y++ { // a window may be partly off the screen
				from, to := max(-cells.X, 0), min(strip.width, on.width-cells.X)
				same = slices.Equal(strip.pix[y*strip.width+from:y*strip.width+to], on.pix[(top+y)*on.width+cells.X+from:(top+y)*on.width+cells.X+to])
			}
			if same {
				return ""
			}
		}
		if time.Now().After(end) {
			return "the bar is not over the cells as it was drawn"
		}
	}
}

// TestABarShowsWhatTheWindowIs: its title as it changes, less in a narrow window, and its
// backdrop's color; none is drawn over a compositor's own
func TestABarShowsWhatTheWindowIs(t *testing.T) {
	s := swaying(t, "output HEADLESS-1 scale 1.25\nfor_window [title=test] floating enable\n")
	w := barred(t, Config{Cols: 40, Rows: 5})
	if cols, rows := w.Size(); cols != 40 || rows != 5 {
		t.Errorf("opened at %dx%d cells under a bar, want the 40x5 asked for", cols, rows)
	}
	s.do("resize set 480 200, move position 30 60")
	seen := map[string]string{}
	looks := func(what string) {
		t.Helper()
		at, wrong := appears(s.peer, w, func(w *Window) func(*glyph.Raster) {
			cols, rows := w.Size()
			cells := newPlayer(Config{Cols: cols, Rows: rows}).cells
			w.Flush(cells, cols, rows)
			return func(ref *glyph.Raster) { ref.Flush(cells, cols, rows) }
		}, 3*time.Second)
		if wrong == "" {
			wrong = crowns(s, w, at)
		}
		if wrong != "" {
			t.Fatalf("%s: %s", what, wrong)
		}
		var pix string
		inside(w, func() { pix = string(w.way.bar.strip.picture.pix) })
		for other, was := range seen {
			if was == pix {
				t.Errorf("%s: the bar is as with %s", what, other)
			}
		}
		seen[what] = pix
	}
	looks("the title it opened with")
	w.SetTitle("another")
	until(t, "the bar's title", func() (is bool) {
		inside(w, func() { is = w.way.bar.drawn.title == "another" })
		return is
	})
	looks("another title")
	w.SetBackdrop(color.RGB{R: 240, G: 230, B: 200})
	looks("a light backdrop")
	s.do("resize set 200 200")
	until(t, "the size", func() (is bool) {
		inside(w, func() { is = w.way.width <= 200 })
		return is
	})
	looks("a narrow window")
	w.Close()

	w = opens(t, Config{Cols: 40, Rows: 5})
	inside(w, func() {
		if w.way.bar != nil || w.way.crown != 0 {
			t.Error("a window drew a bar where the compositor does")
		}
	})
}

// TestNoSizeACompositorAsksForLeavesAWindowNone: whatever a compositor asks in whatever order, a
// size of 0 left to the window among it, the window has one, which no compositor refuses; and one
// that opened in full screen is given back the grid it was to open with
func TestNoSizeACompositorAsksForLeavesAWindowNone(t *testing.T) {
	for _, bar := range []bool{false, true} {
		t.Run(fmt.Sprintf("a bar of its own %v", bar), func(t *testing.T) {
			s := swaying(t, "output HEADLESS-1 scale 1.25\n")
			open := opens
			if bar {
				open = barred
			}
			rng := rand.New(rand.NewPCG(3, 4))
			for round := range 4 {
				w := open(t, Config{Cols: 40, Rows: 8, Fullscreen: true})
				asks := func(ask asked) (alive bool) {
					inside(w, func() {
						y := w.way
						ask.can, ask.active = y.ask.can, rng.IntN(2) == 0
						y.ask, y.asked = ask, true // its serial 0, for no answer to sway, which asked nothing
						y.going = y.follow() && y.going
						alive = y.answered() && y.width > 0 && y.height > 0 && y.winW > 0 && y.winH > 0
						y.asked = false // of what sway makes of it
					})
					return alive
				}
				s.answered()
				quiet(w)
				inside(w, func() { w.way.loose = [2]int{} }) // as where the first word was that it is maximized, GNOME's
				if !asks(asked{}) {
					t.Fatal("given back its size, the window is gone or has none")
				}
				if cols, rows := w.Size(); cols != 40 || rows != 8 {
					t.Errorf("given back its size, the window has %dx%d cells, want the 40x8 it was to open with", cols, rows)
				}
				for range 60 {
					side := func() int { return max(rng.IntN(900)-300, 0) / (1 + 20*rng.IntN(2)) }
					ask := asked{width: side(), height: side(), full: rng.IntN(4) == 0, grown: rng.IntN(4) == 0}
					ask.held = ask.full || ask.grown || rng.IntN(3) == 0
					if rng.IntN(3) == 0 {
						ask.most = [2]int{side(), side()}
					}
					if !asks(ask) {
						t.Fatalf("round %d: asked for %+v, the window is gone or has no size", round, ask)
					}
					quiet(w)
				}
				w.Close()
			}
		})
	}
}

// TestATitleIsCutToItsRoomByWholeCharacters: a title is in the bar as far as it goes, the rest an
// ellipsis, in no more cells than there are, and none half of a wide character
func TestATitleIsCutToItsRoomByWholeCharacters(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	letters := []rune("ab é漢字한…\t\x1b\u0301🙂")
	for range 20000 {
		title := make([]rune, rng.IntN(20))
		for i := range title {
			title[i] = letters[rng.IntN(len(letters))]
		}
		room := rng.IntN(24) - 2
		cells := titleCells(string(title), room, color.RGB{R: 1}, color.RGB{})
		all := titleCells(string(title), math.MaxInt32, color.RGB{R: 1}, color.RGB{})
		if len(cells) > max(room, 0) || len(all) <= room && len(cells) != len(all) {
			t.Fatalf("%q in %d cells has %d of its %d", string(title), room, len(cells), len(all))
		}
		for i, c := range cells {
			switch {
			case len(cells) < len(all) && i == len(cells)-1:
				if c.Rune != '…' {
					t.Fatalf("%q cut to %d cells ends in %q", string(title), room, c.Rune)
				}
			case c != all[i], c.Attrs&terminal.AttrWide != 0 && cells[i+1].Attrs&terminal.AttrSpacer == 0:
				t.Fatalf("%q in %d cells is wrong at %d", string(title), room, i)
			}
		}
	}
}

// requests records what a window asks its compositor to do with it, by the number of the request
type requests struct {
	sync.Mutex
	of   uintptr
	kept bool // and the compositor is not asked
	all  [][4]uint32
}

func (a *requests) take() (all [][4]uint32) {
	a.Lock()
	defer a.Unlock()
	all, a.all = a.all, nil
	return all
}

// TestABarDoesWhatATitleBarDoes: a drag of it moves the window, two presses maximize it, the right
// button has its menu where it was pressed, each button does its own where it is let go over it,
// and a drag of an edge, over which the pointer says so, sizes the window by that edge
func TestABarDoesWhatATitleBarDoes(t *testing.T) {
	s := swaying(t, "output HEADLESS-1 scale 1.25\n")
	s.typist(t, "us", "")
	a, marshal := &requests{}, wlMarshal
	wlMarshal = func(proxy uintptr, op uint32, iface uintptr, version, flags uint32, args *wlArgs) uintptr {
		a.Lock()
		of, kept := a.of == proxy, a.kept
		if of {
			said := [4]uint32{op}
			switch op {
			case 4:
				said[1], said[2] = args.uint(2), args.uint(3)
			case 6:
				said[1] = args.uint(2)
			}
			a.all = append(a.all, said)
		}
		a.Unlock()
		if of && kept {
			return 0
		}
		return marshal(proxy, op, iface, version, flags, args)
	}
	t.Cleanup(func() { wlMarshal = marshal })
	w := barred(t, Config{Cols: 40, Rows: 8})
	s.do("floating enable, resize set 480 230, move position 100 80")
	var width, height, crown int
	until(t, "the size", func() bool {
		inside(w, func() { width, height, crown = w.way.width, w.way.height, w.way.crown })
		return width == 480
	})
	s.answered()
	w.SetPointerMode(true, true)
	quiet(w)
	inside(w, func() { a.Lock(); a.of = w.way.toplevel; a.Unlock() })

	mouse := s.make(s.bind("zwlr_virtual_pointer_manager_v1", 1), 0, "zwlr_virtual_pointer_v1", s.seat, 0)
	do := func(request uint32, args ...any) {
		s.time += 20
		s.send(mouse, request, append([]any{s.time}, args...)...)
		s.send(mouse, 4)
		s.answered()
		inside(w, func() { w.way.answered() }) // what sway sent is there
		inside(w, func() {})                   // and what it is answered with
	}
	at := func() (x, y int) { r := s.views()[0].Rect; return r.X, r.Y }
	to := func(x, y int) { left, top := at(); do(1, left+x, top+y, 1024, 640) }
	const left, right = 0x110, 0x111
	press, release := func(b int) { do(2, b, 1) }, func(b int) { do(2, b, 0) }
	asked := func(what string, want ...[4]uint32) {
		t.Helper()
		if got := a.take(); !slices.Equal(got, want) {
			t.Errorf("%s: the compositor was asked %v, want %v", what, got, want)
		}
	}
	middle := crown / 2
	x0, y0 := at()
	to(100, middle)
	press(left)
	do(1, x0+100+60, y0+middle+40, 1024, 640)
	release(left)
	asked("a drag of the title", [4]uint32{5})
	if x, y := at(); x != x0+60 || y != y0+40 {
		t.Errorf("a drag of 60, 40 moved the window from %d, %d to %d, %d", x0, y0, x, y)
	}
	s.time += doublePress
	to(100, middle)
	for range 2 {
		press(left)
		release(left)
	}
	asked("two presses of it", [4]uint32{5}, [4]uint32{9})
	s.time += doublePress
	for range 2 {
		press(left)
		release(left)
		s.time += doublePress
	}
	asked("two apart", [4]uint32{5}, [4]uint32{5})
	press(right)
	release(right)
	asked("the right button", [4]uint32{4, 100, uint32(middle - crown)})
	button := func(i int) int { return width - i*crown - crown/2 }
	for i, want := range map[int]uint32{1: 9, 2: 13} {
		to(button(i), middle)
		press(left)
		asked("a button down")
		release(left)
		asked("a button up", [4]uint32{want})
		press(left)
		to(100, middle)
		release(left)
		asked("let go elsewhere")
	}
	to(button(0), middle)
	inside(w, func() {
		if w.way.bar.hover != closes || w.way.bar.drawn.hover != closes {
			t.Error("the cross does not show that the pointer is over it")
		}
	})
	press(left)
	to(button(0), crown+30)
	release(left)
	for len(w.events) > 0 {
		if ev := <-w.events; ev.Type == terminal.EventClosed {
			t.Error("the cross let go below it closed the window")
		}
	}
	to(button(0), middle)
	press(left)
	release(left)
	next(t, w, terminal.EventClosed)

	// sway has the pointer over no more than the window itself, so the edges' events are made up
	inside(w, func() { a.Lock(); a.kept = true; a.Unlock() })
	a.take()
	fixed := func(v int) uint64 { return uint64(uint32(int32(v * 256))) }
	for _, c := range []struct{ x, y, edge, shape int }{
		{-5, -5, 5, 21}, {width / 2, -5, 1, 19}, {width + 4, -5, 9, 20}, {-5, height / 2, 4, 25}, {width + 4, height / 2, 8, 18},
		{-5, height + crown + 4, 6, 24}, {width / 2, height + crown + 4, 2, 22}, {width + 4, height + crown + 4, 10, 23},
		{-5, 10, 5, 21}, {10, -5, 5, 21}, {width - 10, height + crown + 4, 10, 23},
	} {
		inside(w, func() {
			y := w.way
			y.steer(0, &wlArgs{7, uint64(y.bar.shade.surface), fixed(c.x + shadeWide), fixed(c.y + shadeWide)})
			y.steer(3, &wlArgs{8, 1000, left, 1})
			y.steer(3, &wlArgs{9, 1010, left, 0})
			if got := int(y.bar.shape.number); got != c.shape {
				t.Errorf("at %d, %d the pointer is shape %d, want %d", c.x, c.y, got, c.shape)
			}
			y.steer(1, &wlArgs{10, uint64(y.bar.shade.surface)})
		})
		asked(fmt.Sprintf("an edge pressed at %d, %d", c.x, c.y), [4]uint32{6, uint32(c.edge)})
	}

	// A compositor that can do none of it is asked for none
	inside(w, func() {
		y := w.way
		y.ask.can = capable{}
		for _, at := range []int{1, 2} {
			y.steer(0, &wlArgs{11, uint64(y.bar.strip.surface), fixed(button(at)), fixed(middle)})
			y.steer(3, &wlArgs{12, uint64(5000 * at), right, 1})
			y.steer(3, &wlArgs{12, uint64(5000 * at), right, 0})
			for i := range 4 {
				y.steer(3, &wlArgs{12, uint64(5000*at + 10*i), left, uint64(i+1) % 2})
			}
			y.steer(1, &wlArgs{13, uint64(y.bar.strip.surface)})
		}
	})
	for _, got := range a.take() {
		if got[0] != 5 {
			t.Errorf("a compositor that can neither maximize, minimize nor show a menu was asked %v", got)
		}
	}
}

// TestWhatACompositorLacksAWindowDoesWithout: where the scale comes in whole numbers alone the
// cells are drawn at the next of those, pixel for pixel where it is the screen's; the pointer
// is the theme's where there are no shapes; a selection there is not takes no copy and refuses
// an ask; and with no surface in a surface there is no window
func TestWhatACompositorLacksAWindowDoesWithout(t *testing.T) {
	s := swaying(t, "")
	s.typist(t, "us", "")
	opened := func(what ...string) (*Window, error) {
		return hostKind{loadWayland, func(w *Window) host { return lacking{newWayland(w), what} }}.open(
			Config{Title: "test", Font: atlas.Hack(), Cols: 20, Rows: 5})
	}
	if w, err := opened("wl_subcompositor"); err == nil {
		w.Close()
		t.Error("a window opened with no surface for its cells")
	}
	w, err := opened("wp_fractional_scale_manager_v1", "wp_cursor_shape_manager_v1", "zwp_primary_selection_device_manager_v1", "xdg_system_bell_v1")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for scale, want := range map[string]float64{"1": 1, "1.25": 2, "2": 2} {
		s.do("output HEADLESS-1 scale " + scale)
		until(t, "the scale", func() bool { return w.Density() == want })
		if scale == "1.25" {
			continue
		}
		if _, wrong := appears(s.peer, w, func(w *Window) func(*glyph.Raster) {
			cols, rows := w.Size()
			cells := newPlayer(Config{Cols: cols, Rows: rows}).cells
			w.Flush(cells, cols, rows)
			return func(ref *glyph.Raster) { ref.Flush(cells, cols, rows) }
		}, 3*time.Second); wrong != "" {
			t.Errorf("at %s: %s", scale, wrong)
		}
	}
	mouse := s.make(s.bind("zwlr_virtual_pointer_manager_v1", 1), 0, "zwlr_virtual_pointer_v1", s.seat, 0)
	s.send(mouse, 1, uint32(1), 640, 400, 1280, 800)
	s.send(mouse, 4)
	s.answered()
	if loadCursor() == nil {
		until(t, "the theme's pointer", func() (is bool) {
			inside(w, func() { is = w.way.theme.surface != 0 })
			return is
		})
	}
	w.Bell()
	if w.Copy(Primary, "x") || !w.Copy(Clipboard, "x") {
		t.Error("the primary selection, which there is not, took a copy, or the clipboard did not")
	}
	if text, ok := <-w.AskSelection(Primary, 10); ok {
		t.Errorf("the primary selection, which there is not, is %q", text)
	}
	inside(w, func() {
		if !w.way.answered() {
			t.Error("the compositor went")
		}
	})
}

// eye reads one pixel of a screen each time that changes
type eye struct {
	p      *peer
	output uintptr
	at     image.Point
	b      *buffer
	frame  uintptr
	sees   uint32
	seen   bool // the look asked for is done
}

// look asks for the screen as it next changes, and leaves the pixel in sees once seen
func (e *eye) look() {
	e.seen = false
	e.frame = e.p.make(e.p.copies, 0, "zwlr_screencopy_frame_v1", 0, 0, e.output)
	e.p.hear(e.frame, func(event uint32, a *wlArgs) {
		switch event {
		case 0:
			if e.b == nil {
				e.b, _ = e.p.formed(e.p.shm, a.int(1), a.int(2), a.uint(0))
			}
			e.p.send(e.frame, 2, e.b.proxy)
		case 2, 3:
			e.seen = true
			e.sees = binary.LittleEndian.Uint32(e.b.pix[(e.at.Y*e.b.width+e.at.X)*4:]) & 0xffffff
			e.p.destroy(e.frame, 1)
		}
	})
	e.p.flush()
}

// until looks until the pixel is of a color, and returns when it was
func (e *eye) until(b *testing.B, want uint32) time.Time {
	for end := time.Now().Add(5 * time.Second); ; {
		if e.p.read(time.Millisecond); e.seen {
			at := time.Now()
			if e.look(); e.sees == want {
				return at
			}
		}
		if time.Now().After(end) {
			b.Fatalf("the pixel is %#x, want %#x", e.sees, want)
		}
	}
}

// both starts a sway with an X server of its own, for windows of either kind on one compositor
func both(b *testing.B, mode string) *sway {
	at := filepath.Join(b.TempDir(), "display")
	s := swaying(b, "xwayland force\noutput HEADLESS-1 mode "+mode+"\nexec sh -c 'echo $DISPLAY > "+at+".new; mv "+at+".new "+at+"'\n")
	until(b, "Xwayland", func() bool { _, err := os.Stat(at); return err == nil })
	display, _ := os.ReadFile(at)
	b.Setenv("DISPLAY", strings.TrimSpace(string(display)))
	return s
}

// BenchmarkKey times a key to the screen: from a keyboard's press to the compositor's next picture
// of its screen, at 60 Hz, that has the cell the program changed for it. The window is Wayland's or
// X11's on the same compositor, shows frames by a copy or by GL's cells, waits for the refresh or
// not, and its program rests between the keys or flushes without end. 200 keys take 17 s a row.
func BenchmarkKey(b *testing.B) {
	for _, kind := range []string{"wayland", "x11"} {
		for _, with := range []string{"shared", "cells"} {
			for _, busy := range []bool{false, true} {
				for _, free := range []bool{false, true} {
					b.Run(fmt.Sprintf("%s/%s/busy=%v/NoRefreshWait=%v", kind, with, busy, free), func(b *testing.B) {
						s := both(b, "1280x800@60Hz")
						keys := s.typist(b, "us", "")
						b.Setenv(hostEnv, kind)
						if kind == "x11" {
							if err := load(); err != nil {
								b.Skip(err)
							}
						}
						showing(b, with)
						w, err := Open(Config{Title: "bench", Font: atlas.Hack(), Cols: 20, Rows: 10, NoRefreshWait: free})
						if err != nil {
							b.Fatal(err)
						}
						defer w.Close()
						cols, rows := w.Size()
						cells := gameFrames(cols*rows, 0)[0]
						var mu sync.Mutex
						colors := [2]uint32{0x102030, 0xf0e0d0}
						paint := func(k int) {
							mu.Lock()
							defer mu.Unlock()
							cells[0] = terminal.Cell{Rune: ' ', Bg: color.RGB{R: uint8(colors[k] >> 16), G: uint8(colors[k] >> 8), B: uint8(colors[k])}}
							w.Flush(cells, cols, rows)
						}
						paint(0)
						done := make(chan struct{})
						defer close(done)
						go func() {
							for k := 1; ; {
								select {
								case ev := <-w.Events():
									if ev.Type == terminal.EventKey {
										paint(k)
										k ^= 1
									}
								case <-done:
									return
								}
							}
						}()
						if busy {
							go func() {
								for i := 0; ; i++ {
									select {
									case <-done:
										return
									case <-time.After(300 * time.Microsecond):
										mu.Lock()
										cells[cols*rows-1].Fg.R = uint8(i)
										w.Flush(cells, cols, rows)
										mu.Unlock()
									}
								}
							}()
						}
						e := &eye{p: s.peer, output: slices.Collect(maps.Keys(s.screens))[0]}
						x, y := (1280-cols*w.cw)/2, (800-rows*w.ch)/2
						e.at = image.Pt(x+3, y+3)
						e.look()
						e.until(b, colors[0])
						rng := rand.New(rand.NewPCG(1, 1))
						var took []time.Duration
						b.ResetTimer()
						for i := range b.N {
							for rest := time.Now().Add(time.Duration(40+rng.IntN(40)) * time.Millisecond); time.Now().Before(rest); {
								if s.read(time.Millisecond); e.seen {
									e.look()
								}
							}
							from := time.Now()
							keys.set(keyQ, true)
							took = append(took, e.until(b, colors[1-i%2]).Sub(from))
							keys.set(keyQ, false)
						}
						slices.Sort(took)
						b.ReportMetric(took[len(took)/2].Seconds()*1000, "ms-median")
						b.ReportMetric(took[len(took)*9/10].Seconds()*1000, "ms-90%")
						b.ReportMetric(0, "ns/op")
					})
				}
			}
		}
	}
}

// BenchmarkOpen times a window from the call of Open to its first frame on the compositor's
// screen: Wayland's, and X11's through its Xwayland, at rest and running already
func BenchmarkOpen(b *testing.B) {
	for _, kind := range []string{"wayland", "x11"} {
		for _, with := range []string{"shared", "cells"} {
			b.Run(kind+"/"+with, func(b *testing.B) {
				s := both(b, "1280x800@60Hz")
				b.Setenv(hostEnv, kind)
				if kind == "x11" {
					if err := load(); err != nil {
						b.Skip(err)
					}
				}
				showing(b, with)
				e := &eye{p: s.peer, output: slices.Collect(maps.Keys(s.screens))[0], at: image.Pt(640, 400)}
				e.look()
				b.ResetTimer()
				for i := range b.N {
					want := 0x400000 + uint32(i%2)*0x80
					w, err := Open(Config{Title: "bench", Font: atlas.Hack(), Cols: 80, Rows: 24})
					if err != nil {
						b.Fatal(err)
					}
					cols, rows := w.Size()
					w.Flush(slices.Repeat([]terminal.Cell{{Rune: ' ', Bg: color.RGB{R: 0x40, B: uint8(want)}}}, cols*rows), cols, rows)
					e.until(b, want)
					b.StopTimer()
					w.Close()
					s.answered()
					b.StartTimer()
				}
			})
		}
	}
}

// BenchmarkPresentOnWayland times a frame as BenchmarkPresent does, through a window that fills
// the screen of a compositor, until that is handed it: what it then draws of it is its own part.
func BenchmarkPresentOnWayland(b *testing.B) {
	for _, shape := range []struct {
		mode       string
		scale      string
		cols, rows int
	}{{"1920x1080", "1", 160, 45}, {"3840x2160", "1", 320, 90}, {"3840x2160", "2", 160, 45}} {
		for _, load := range []struct {
			name  string
			every int
		}{{"changed=0%", 0}, {"changed=14%", 7}, {"changed=100%", 1}, {"scrolled=1", rowsMove}} {
			for _, with := range presentersThere {
				b.Run(fmt.Sprintf("%s/scale=%s/%s/presenter=%s", shape.mode, shape.scale, load.name, with), func(b *testing.B) {
					swaying(b, "output HEADLESS-1 mode --custom "+shape.mode+" scale "+shape.scale+"\n")
					showing(b, with)
					w := opens(b, Config{Cols: 80, Rows: 24, Title: "bench"})
					until(b, "the size", func() bool {
						cols, rows := w.Size()
						return cols == shape.cols && rows == shape.rows && fmt.Sprint(w.Density()) == shape.scale
					})
					frames := gameFrames(shape.cols*shape.rows, max(load.every, 0))
					frames = append(frames, slices.Clone(frames[0])) // three, none that a picture before the last has
					for i := range frames[2] {
						if load.every > 0 && i%load.every == 0 {
							frames[2][i].Rune, frames[2][i].Fg = '+', color.RGB{G: uint8(i), B: 90}
						}
					}
					if load.every == rowsMove {
						frames[1] = slices.Concat(frames[0][shape.cols:], frames[0][:shape.cols])
						frames[2] = slices.Concat(frames[1][shape.cols:], frames[1][:shape.cols])
					}
					inside(w, func() {
						var took time.Duration
						for i := range b.N + 6 {
							w.Flush(frames[i%3], shape.cols, shape.rows)
							from := time.Now()
							if w.host.present(); context(w.presenter) != nil {
								glFinish()
							}
							if i >= 6 { // the pictures and the masks are made
								took += time.Since(from)
							}
							w.way.answered() // and has read the picture it held
						}
						b.ReportMetric(float64(took)/float64(b.N), "ns/op")
					})
				})
			}
		}
	}
}
