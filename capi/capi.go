// Command capi is the module's C ABI, liblxt: built with -buildmode=c-shared or
// c-archive, its calls are lxt.h's, each passing entry.c's checks before it enters
// Go. A handle is a Terminal; a pump moves its events to a queue that lxt_poll
// drains and lxt_ready's descriptor reports. README.md holds the contract.
package main

/*
#cgo CFLAGS: -DLXT_BUILD
#include <stdlib.h>
#include <string.h>
#include "lxt.h"

void lxt__call_resize(lxt_resize_fn fn, void *ctx, int cols, int rows);
*/
import "C"

import (
	"fmt"
	"os"
	"runtime/cgo"
	"slices"
	"sync"
	"time"
	"unsafe"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/tui"
)

func main() {}

// A frame crosses as it is: the C cell and extra are Go's, field for field
var (
	_ = [1]struct{}{}[unsafe.Sizeof(C.lxt_cell{})-unsafe.Sizeof(terminal.Cell{})]
	_ = [1]struct{}{}[unsafe.Offsetof(C.lxt_cell{}.fg)-unsafe.Offsetof(terminal.Cell{}.Fg)]
	_ = [1]struct{}{}[unsafe.Offsetof(C.lxt_cell{}.bg)-unsafe.Offsetof(terminal.Cell{}.Bg)]
	_ = [1]struct{}{}[unsafe.Offsetof(C.lxt_cell{}.attrs)-unsafe.Offsetof(terminal.Cell{}.Attrs)]
	_ = [1]struct{}{}[unsafe.Sizeof(C.lxt_extra{})-unsafe.Sizeof(terminal.Extra{})]
	_ = [1]struct{}{}[unsafe.Offsetof(C.lxt_extra{}.under)-unsafe.Offsetof(terminal.Extra{}.Under)]
	_ = [1]struct{}{}[unsafe.Offsetof(C.lxt_extra{}.kind)-unsafe.Offsetof(terminal.Extra{}.Kind)]
	_ = [1]struct{}{}[C.LXT_CLUSTER_FIRST-terminal.ClusterFirst]
	_ = [1]struct{}{}[C.LXT_CLUSTER_MOST-terminal.ClusterMost]
	_ = [1]struct{}{}[C.LXT_UNDER_RGB-terminal.UnderRGB]
	_ = [1]struct{}{}[C.LXT_UNDER_INDEX-terminal.UnderIndex]
)

// queueMost bounds the events waiting for a poll; past it an event is dropped, as
// the input reader's own queue drops one
const queueMost = 1024

type handle struct {
	t terminal.Terminal

	life     sync.Mutex // held across lxtgo_init and lxtgo_fini, so neither runs into the other
	mu       sync.Mutex
	started  bool // Init succeeded and the pump runs
	finished bool
	over     bool // a close came: every poll behind the queue returns one
	queue    []terminal.Event
	woken    bool          // lxt_wake asked the poll to return
	kick     chan struct{} // a poll waiting looks at the queue again
	ready    *ready        // made by the first lxt_ready
	pumped   chan struct{} // the pump returned
	err      *C.char       // the last failure's reason
	text     *C.char       // the texts of the events the last poll returned
	textCap  int

	planeMu sync.Mutex
	plane   [][]terminal.Extra // a plane's rows as a Flush takes them, here so that no frame allocates

	hookMu  sync.Mutex // held while the hook runs, so a new one waits for the old
	hook    C.lxt_resize_fn
	hookCtx unsafe.Pointer
}

// lookup is the handle p names, nil for one freed or never made
func lookup(p C.uintptr_t) (h *handle) {
	defer func() {
		if recover() != nil {
			h = nil
		}
	}()
	h, _ = cgo.Handle(p).Value().(*handle)
	return h
}

// fail keeps reason as t's last error and returns LXT_EFAIL
func (h *handle) fail(reason string) C.int {
	h.mu.Lock()
	defer h.mu.Unlock()
	C.free(unsafe.Pointer(h.err))
	h.err = C.CString(reason)
	return C.LXT_EFAIL
}

// result is err as a call's result
func (h *handle) result(err error) C.int {
	if err != nil {
		return h.fail(err.Error())
	}
	return C.LXT_OK
}

// rescue turns a panic into the call's failure: none may cross into C
func (h *handle) rescue(rc *C.int) {
	if r := recover(); r != nil {
		*rc = h.fail(fmt.Sprint("lxt: panic: ", r))
	}
}

//export lxtgo_new
func lxtgo_new(mode C.int) C.uintptr_t {
	var t terminal.Terminal
	if mode < 0 {
		t = terminal.New()
	} else {
		t = terminal.New(terminal.ColorMode(mode))
	}
	return C.uintptr_t(cgo.NewHandle(&handle{t: t, kick: make(chan struct{}, 1)}))
}

//export lxtgo_init
func lxtgo_init(p C.uintptr_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.life.Lock()
	defer h.life.Unlock()
	h.mu.Lock()
	started, finished := h.started, h.finished
	h.mu.Unlock()
	switch {
	case finished:
		return h.fail("lxt: the terminal was finished")
	case started:
		return C.LXT_OK
	}
	if err := h.t.Init(); err != nil {
		return h.fail(err.Error())
	}
	h.mu.Lock()
	h.started, h.pumped = true, make(chan struct{})
	h.mu.Unlock()
	go h.pump()
	return C.LXT_OK
}

// pump moves the Terminal's events to the queue, calling the hook on a resize, until
// a close ends it: a signal's, or that of a terminal gone or finished
func (h *handle) pump() {
	defer close(h.pumped)
	for {
		ev := h.t.PollEvent()
		if ev.Type == terminal.EventResize {
			h.resized(ev.Width, ev.Height)
		}
		h.push(ev)
		if ev.Type == terminal.EventClosed {
			return
		}
	}
}

// push queues ev, past queueMost one that says what ended alone, or notes a close, and
// has a poll waiting look
func (h *handle) push(ev terminal.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ev.Type == terminal.EventClosed {
		h.over = true
	} else if len(h.queue) < queueMost || ev.Err != nil {
		h.queue = append(h.queue, ev)
	}
	if h.ready != nil && (h.over || len(h.queue) == 1) {
		h.ready.set()
	}
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

func (h *handle) resized(cols, rows int) {
	h.hookMu.Lock()
	defer h.hookMu.Unlock()
	if h.hook != nil {
		C.lxt__call_resize(h.hook, h.hookCtx, C.int(cols), C.int(rows))
	}
}

//export lxtgo_fini
func lxtgo_fini(p C.uintptr_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.life.Lock()
	defer h.life.Unlock()
	h.mu.Lock()
	if h.finished {
		h.mu.Unlock()
		return C.LXT_OK
	}
	h.finished = true
	started, pumped := h.started, h.pumped
	h.mu.Unlock()
	h.t.Fini()
	if started {
		<-pumped // a finished terminal's polls are closes
	} else {
		h.push(terminal.Event{Type: terminal.EventClosed})
	}
	return C.LXT_OK
}

//export lxtgo_free
func lxtgo_free(p C.uintptr_t) {
	h := lookup(p)
	if h == nil {
		return
	}
	lxtgo_fini(p)
	cgo.Handle(p).Delete()
	h.mu.Lock()
	defer h.mu.Unlock()
	C.free(unsafe.Pointer(h.err))
	C.free(unsafe.Pointer(h.text))
	h.err, h.text = nil, nil
	if h.ready != nil {
		h.ready.close()
		h.ready = nil
	}
}

// noHandle is the error of a handle freed or never made
var noHandle = C.CString("lxt: no handle")

//export lxtgo_error
func lxtgo_error(p C.uintptr_t) *C.char {
	h := lookup(p)
	if h == nil {
		return noHandle
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err == nil {
		h.err = C.CString("")
	}
	return h.err
}

//export lxtgo_size
func lxtgo_size(p C.uintptr_t, cols, rows *C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	w, ht := h.t.Size()
	*cols, *rows = C.int(w), C.int(ht)
	return C.LXT_OK
}

//export lxtgo_color_mode
func lxtgo_color_mode(p C.uintptr_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return C.int(h.t.ColorMode())
}

//export lxtgo_flush
func lxtgo_flush(p C.uintptr_t, cells *C.lxt_cell, cols, rows C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.t.Flush(frame(cells, cols, rows), int(cols), int(rows))
	return C.LXT_OK
}

// frame is a caller's cells as a Flush takes them
func frame(cells *C.lxt_cell, cols, rows C.int) []terminal.Cell {
	if n := int(cols) * int(rows); n > 0 {
		return unsafe.Slice((*terminal.Cell)(unsafe.Pointer(cells)), n)
	}
	return nil
}

//export lxtgo_flush_extras
func lxtgo_flush_extras(p C.uintptr_t, cells *C.lxt_cell, extras *C.lxt_extra, cols, rows C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.planeMu.Lock()
	defer h.planeMu.Unlock()
	h.plane = h.plane[:0]
	if n := int(cols) * int(rows); n > 0 && extras != nil {
		h.plane = slices.AppendSeq(h.plane, slices.Chunk(unsafe.Slice((*terminal.Extra)(unsafe.Pointer(extras)), n), int(cols)))
	}
	h.t.FlushExtras(frame(cells, cols, rows), h.plane, int(cols), int(rows))
	return C.LXT_OK
}

//export lxtgo_set_cluster
func lxtgo_set_cluster(p C.uintptr_t, n C.uint32_t, runes *C.char, size C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return C.int(bit(h.t.SetCluster(rune(n), C.GoStringN(runes, size)), 1))
}

//export lxtgo_set_link
func lxtgo_set_link(p C.uintptr_t, n C.uint32_t, uri *C.char, size C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return C.int(bit(h.t.SetLink(uint32(n), C.GoStringN(uri, size)), 1))
}

//export lxtgo_sync
func lxtgo_sync(p C.uintptr_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.t.Sync()
	return C.LXT_OK
}

//export lxtgo_clear
func lxtgo_clear(p C.uintptr_t, rgb C.uint32_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.t.Clear(color.RGB{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb)})
	return C.LXT_OK
}

//export lxtgo_show_cursor
func lxtgo_show_cursor(p C.uintptr_t, visible C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.t.SetCursorVisible(visible != 0)
	return C.LXT_OK
}

//export lxtgo_move_cursor
func lxtgo_move_cursor(p C.uintptr_t, x, y C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.t.MoveCursor(int(x), int(y))
	return C.LXT_OK
}

//export lxtgo_set_cursor_shape
func lxtgo_set_cursor_shape(p C.uintptr_t, shape C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.t.SetCursorShape(terminal.CursorShape(shape))
	return C.LXT_OK
}

//export lxtgo_set_cursor_color
func lxtgo_set_cursor_color(p C.uintptr_t, rgb C.uint32_t, on C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.t.SetCursorColor(ink(rgb, false), on != 0)
	return C.LXT_OK
}

//export lxtgo_ask_colors
func lxtgo_ask_colors(p C.uintptr_t, which *C.int, n C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	asked := make([]terminal.TermColor, n)
	for i, c := range unsafe.Slice(which, n) {
		asked[i] = terminal.TermColor(c)
	}
	h.t.AskColors(asked...)
	return C.LXT_OK
}

//export lxtgo_color
func lxtgo_color(p C.uintptr_t, which C.int, rgb *C.uint32_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	c, known := h.t.Color(terminal.TermColor(which))
	*rgb = C.uint32_t(c.R)<<16 | C.uint32_t(c.G)<<8 | C.uint32_t(c.B)
	return C.int(bit(known, 1))
}

//export lxtgo_set_title
func lxtgo_set_title(p C.uintptr_t, title *C.char, n C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.t.SetTitle(C.GoStringN(title, n))
	return C.LXT_OK
}

//export lxtgo_copy
func lxtgo_copy(p C.uintptr_t, sel C.int, text *C.char, n C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	if h.t.Copy(terminal.Selection(sel), C.GoStringN(text, n)) {
		return 1
	}
	return 0
}

//export lxtgo_bell
func lxtgo_bell(p C.uintptr_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.t.Bell()
	return C.LXT_OK
}

//export lxtgo_blocked_ns
func lxtgo_blocked_ns(p C.uintptr_t) (ns C.int64_t) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer func() {
		if recover() != nil {
			ns = 0
		}
	}()
	return C.int64_t(h.t.Blocked())
}

//export lxtgo_poll
func lxtgo_poll(p C.uintptr_t, out *C.lxt_event, capacity C.int, timeout C.int64_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	var expired <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(time.Duration(timeout))
		defer timer.Stop()
		expired = timer.C
	}
	for {
		h.mu.Lock()
		switch {
		case h.woken:
			h.woken = false
			h.mu.Unlock()
			return 0
		case len(h.queue) > 0 || h.over:
			if len(h.queue) == 0 {
				h.queue = append(h.queue, terminal.Event{Type: terminal.EventClosed})
			}
			n := h.take(unsafe.Slice(out, int(capacity)))
			h.mu.Unlock()
			return C.int(n)
		}
		h.mu.Unlock()
		if timeout == 0 {
			return 0
		}
		select {
		case <-h.kick:
		case <-expired:
			return 0
		}
	}
}

// take moves the first events of the queue into out, their texts into C memory
// the handle owns until the next poll. Caller MUST hold mu.
func (h *handle) take(out []C.lxt_event) int {
	n := min(len(out), len(h.queue))
	size := 0
	for _, ev := range h.queue[:n] {
		size += len(eventText(ev)) + 1
	}
	if size > h.textCap {
		C.free(unsafe.Pointer(h.text))
		h.text, h.textCap = (*C.char)(C.malloc(C.size_t(size))), size
	}
	texts := unsafe.Slice((*byte)(unsafe.Pointer(h.text)), h.textCap)
	at := 0
	for i, ev := range h.queue[:n] {
		e := &out[i]
		*e = C.lxt_event{
			_type:        C.uint8_t(ev.Type),
			mods:         C.uint8_t(ev.Modifiers),
			action:       C.uint8_t(ev.Action),
			key:          C.uint16_t(ev.Key),
			mouse_button: C.uint8_t(ev.MouseBtn),
			mouse_action: C.uint8_t(ev.MouseAction),
			rune:         C.int32_t(ev.Rune),
			shifted:      C.int32_t(ev.Shifted),
			base:         C.int32_t(ev.Base),
			x:            C.int32_t(ev.MouseX),
			y:            C.int32_t(ev.MouseY),
			report:       C.uint8_t(ev.Report),
			source:       C.uint8_t(ev.Source),
		}
		if ev.Type == terminal.EventResize {
			e.x, e.y = C.int32_t(ev.Width), C.int32_t(ev.Height)
		}
		e.flags = C.uint8_t(bit(ev.Lost, C.LXT_FLAG_LOST) | bit(ev.Focused, C.LXT_FLAG_FOCUSED) | bit(ev.Touch, C.LXT_FLAG_TOUCH))
		s := eventText(ev)
		copy(texts[at:], s)
		texts[at+len(s)] = 0
		e.text, e.text_len = (*C.char)(unsafe.Pointer(&texts[at])), C.uint32_t(len(s))
		at += len(s) + 1
	}
	rest := copy(h.queue, h.queue[n:])
	clear(h.queue[rest:])
	h.queue = h.queue[:rest]
	if rest == 0 && h.ready != nil && !h.over {
		h.ready.clear()
	}
	return n
}

// eventText is what an event's text field holds: a paste, or why the terminal is gone
// or its guard
func eventText(ev terminal.Event) string {
	if ev.Err != nil {
		return ev.Err.Error()
	}
	return ev.Text
}

func bit(on bool, b int) int {
	if on {
		return b
	}
	return 0
}

//export lxtgo_wake
func lxtgo_wake(p C.uintptr_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.mu.Lock()
	h.woken = true
	h.mu.Unlock()
	select {
	case h.kick <- struct{}{}:
	default:
	}
	return C.LXT_OK
}

//export lxtgo_ready
func lxtgo_ready(p C.uintptr_t) (fd C.intptr_t) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	rc := C.int(C.LXT_OK)
	defer func() {
		h.rescue(&rc)
		if rc != C.LXT_OK {
			fd = C.intptr_t(rc)
		}
	}()
	r, err := h.readyMade()
	if err != nil {
		rc = h.fail(err.Error())
		return
	}
	return C.intptr_t(r.fd())
}

// readyMade is the handle's ready descriptor, made at the first ask
func (h *handle) readyMade() (*ready, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ready == nil {
		r, err := newReady()
		if err != nil {
			return nil, err
		}
		h.ready = r
		if len(h.queue) > 0 || h.over {
			r.set()
		}
	}
	return h.ready, nil
}

//export lxtgo_on_resize
func lxtgo_on_resize(p C.uintptr_t, fn C.lxt_resize_fn, ctx unsafe.Pointer) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	h.hookMu.Lock()
	h.hook, h.hookCtx = fn, ctx
	h.hookMu.Unlock()
	return C.LXT_OK
}

//export lxtgo_set_mouse
func lxtgo_set_mouse(p C.uintptr_t, mode C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return h.result(h.t.SetMouseMode(terminal.MouseMode(mode)))
}

//export lxtgo_set_paste
func lxtgo_set_paste(p C.uintptr_t, on C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return h.result(h.t.SetPasteMode(on != 0))
}

//export lxtgo_set_focus
func lxtgo_set_focus(p C.uintptr_t, on C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return h.result(h.t.SetFocusMode(on != 0))
}

//export lxtgo_set_signals
func lxtgo_set_signals(p C.uintptr_t, on C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return h.result(h.t.SetSignalMode(on != 0))
}

//export lxtgo_set_key_report
func lxtgo_set_key_report(p C.uintptr_t, report, allow C.int) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return h.result(h.t.SetKeyReport(terminal.KeyReport(report), terminal.KeySource(allow)))
}

//export lxtgo_suspend
func lxtgo_suspend(p C.uintptr_t) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return h.result(h.t.Suspend())
}

//export lxtgo_guard
func lxtgo_guard(p C.uintptr_t, path *C.char) (rc C.int) {
	h := lookup(p)
	if h == nil {
		return C.LXT_EINVAL
	}
	defer h.rescue(&rc)
	return h.result(terminal.Guard(h.t, C.GoString(path)))
}

//export lxtgo_cell_rune
func lxtgo_cell_rune(r C.int32_t) C.int32_t {
	return C.int32_t(terminal.CellRune(rune(r)))
}

// region is r as tui draws in one: its cells are the caller's, entry.c having
// checked that cols by rows of them are there
func region(r *C.lxt_region) tui.Region {
	var cells []terminal.Cell
	if n := int(r.cols) * int(r.rows); n > 0 {
		cells = unsafe.Slice((*terminal.Cell)(unsafe.Pointer(r.cells)), n)
	}
	return tui.NewRegion(cells, int(r.cols), int(r.x), int(r.y), int(r.w), int(r.h))
}

// style is a drawing call's colors and attrs: opaque, a zero background black,
// unless LXT_KEEP_BG leaves each cell its own
func style(fg, bg, attrs C.uint32_t) tui.Style {
	a := terminal.Attr(attrs)
	s := tui.Style{Fg: ink(fg, a&terminal.AttrFg256 != 0), Bg: ink(bg, a&terminal.AttrBg256 != 0), Attr: a}
	if attrs&C.LXT_KEEP_BG != 0 {
		return s.Transparent()
	}
	return s.Opaque()
}

// ink is a call's color as a cell holds it: 0xRRGGBB, or a palette index in R
func ink(c C.uint32_t, palette bool) color.RGB {
	if palette {
		return color.RGB{R: uint8(c)}
	}
	return color.RGB{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c)}
}

//export lxtgo_text
func lxtgo_text(r *C.lxt_region, x, y C.int, s *C.char, n C.int, fg, bg, attrs C.uint32_t) (rc C.int) {
	defer func() {
		if recover() != nil {
			rc = C.LXT_EFAIL
		}
	}()
	text := unsafe.String((*byte)(unsafe.Pointer(s)), int(n))
	region(r).TextStyled(int(x), int(y), text, style(fg, bg, attrs))
	return C.int(tui.RuneLen(text))
}

//export lxtgo_fill
func lxtgo_fill(r *C.lxt_region, fg, bg, attrs C.uint32_t) (rc C.int) {
	defer func() {
		if recover() != nil {
			rc = C.LXT_EFAIL
		}
	}()
	region(r).FillStyle(style(fg, bg, attrs))
	return C.LXT_OK
}

//export lxtgo_emergency_reset
func lxtgo_emergency_reset() {
	defer func() { recover() }()
	terminal.EmergencyReset(os.Stdout)
}
