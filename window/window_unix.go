//go:build linux || freebsd

package window

import (
	"cmp"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/lixenwraith/terminal"
	"golang.org/x/sys/unix"
)

// hostEnv is the variable a user names the window system in, for every window of whatever
// program: "wayland" or "x11", unset for the first of the two that has all a window needs
const hostEnv = "TERMINAL_WINDOW"

// hosts are the window systems a window is tried on, in turn
func hosts() ([]hostKind, error) {
	x11 := hostKind{load, func(w *Window) host { return w }}
	wayland := hostKind{loadWayland, func(w *Window) host { return newWayland(w) }}
	switch named := os.Getenv(hostEnv); {
	case named == "x11":
		return []hostKind{x11}, nil
	case named == "wayland":
		return []hostKind{wayland}, nil
	case named != "":
		return nil, fmt.Errorf("window: %s is %q, want x11 or wayland", hostEnv, named)
	case cmp.Or(os.Getenv("WAYLAND_DISPLAY"), os.Getenv("WAYLAND_SOCKET")) == "":
		return []hostKind{x11}, nil
	}
	return []hostKind{wayland, x11}, nil
}

// connected is a host on a display server's connection, X11's or Wayland's, as its thread
// runs it: open makes the window with what draws in it, settle waits for its place on
// screen, pump takes what the server sent, false once it went or the window was told to stop
type connected interface {
	host
	open(cfg Config) error
	settle(asked bool)
	pump() bool
	minimize()
	release()
	descriptor() int32 // the connection's
	gpu() (*gpu, error)
	copier() (presenter, error) // what shows frames with no GPU
}

// run opens the window, reports to opened once the window manager or the compositor has
// placed it (settle), and is its thread until Close. A server that goes is one
// EventClosed, found gone while the window is open or as it closes.
func (w *Window) run(cfg Config, opened chan<- error) {
	defer close(w.done)
	defer w.refuseAll()
	h := w.host.(connected)
	// The connection and the GL context belong to the thread that made them
	runtime.LockOSThread()
	if err := h.open(cfg); err != nil {
		opened <- err
		return
	}
	gone, said := terminal.Event{Type: terminal.EventClosed}, false
	defer func() {
		if h.release(); w.lost && !said {
			select {
			case w.events <- gone:
			default:
			}
		}
	}()
	h.settle(cfg.Fullscreen || cfg.Maximized)
	wake := make(chan struct{})
	end, err := w.watch(wake)
	if err != nil {
		opened <- err
		return
	}
	defer end()
	opened <- nil

	var due <-chan time.Time // the turn of a frame that came ahead of it
	for h.pump() {
		ready := w.ready
		if due != nil || w.unshown && w.gap == 0 { // the newest frame is the one shown then, whatever comes meanwhile
			ready = nil
		}
		select {
		case <-w.stop:
			return
		case <-wake:
		case <-ready:
			if due = w.early(); due == nil {
				h.present()
			}
		case <-due:
			due = nil
			h.present()
		case a := <-w.asks:
			w.keys.Ask(a.report, a.allow, w.detectable)
		case <-w.iconify:
			h.minimize()
		case <-w.told:
			w.heed()
		case <-w.repeat:
			w.way.again()
		case do := <-w.calls:
			do()
		}
	}
	if w.lost {
		w.refuseAll() // ahead of Close, for which the thread waits
		if said = w.post(gone); said {
			<-w.stop
		}
	}
}

// frameGap keeps frames apart where no swap waits for a refresh and a program flushes without
// end: a window draws 250 a second and no more, and a frame behind another waits less than a
// refresh of a 240 Hz screen. doc/window.md has what other gaps cost.
const frameGap = 4 * time.Millisecond

// The clock frames are kept apart by, which a test sets
var now, after = time.Now, time.After

// early is what a frame that came ahead of its turn waits on, nil for one shown at once
func (w *Window) early() <-chan time.Time {
	if left := w.turn.Sub(now()); left > 0 {
		return after(left)
	}
	return nil
}

// took gives the frame behind the one a swap shows its turn, a gap from now at the latest,
// however often a dragged edge drew that one again. A rest saves a turn up: a frame drawn for
// the cursor alone, set ahead of its own, does not hold that back.
func (w *Window) took() {
	if w.gap == 0 {
		return
	}
	at := now()
	if w.turn = w.turn.Add(w.gap); w.turn.Before(at) {
		w.turn = at
	} else if last := at.Add(w.gap); w.turn.After(last) {
		w.turn = last
	}
}

// watch has a goroutine send on wake whenever the connection has input. It waits on
// that and on a pipe with no limit; end closes the pipe, and returns once the
// goroutine is done with the connection.
func (w *Window) watch(wake chan<- struct{}) (end func(), err error) {
	var pipe [2]int
	if err := unix.Pipe2(pipe[:], unix.O_CLOEXEC); err != nil {
		return nil, fmt.Errorf("window: a pipe to wait on: %w", err)
	}
	fds := []unix.PollFd{{Fd: w.host.(connected).descriptor(), Events: unix.POLLIN}, {Fd: int32(pipe[0]), Events: unix.POLLIN}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, err := unix.Poll(fds, -1); err != nil && err != unix.EINTR || fds[1].Revents != 0 {
				return
			}
			if fds[0].Revents == 0 {
				continue
			}
			select {
			case wake <- struct{}{}:
			case <-w.stop:
				return
			}
		}
	}()
	return func() {
		unix.Close(pipe[1]) // read as its end
		<-done
		unix.Close(pipe[0])
	}, nil
}

// stated takes whether the window is in full screen and maximized, as its manager or compositor
// says: full screen alone, as openbox has it over a window maximized too, leaves that as it was
func (w *Window) stated(full, grown bool) {
	if w.filled.Store(full); grown || !full {
		w.grown.Store(grown)
	}
}
