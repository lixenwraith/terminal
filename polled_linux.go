//go:build linux

package terminal

import (
	"errors"
	"io"
	"os"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// polledTTY is a terminal's input in Go's poller. The poller wakes for a file
// that can be written as for one that can be read, and a terminal can be written
// each time it has taken output: so the file the poller holds is an epoll of the
// input alone. The input is a description of its own, the terminal's again, so
// that it alone is non-blocking and the one a shell shares stays as it was
type polledTTY struct {
	ep    *os.File        // the epoll, in the poller
	conn  syscall.RawConn // ep's
	fd    int             // the input, non-blocking
	woken atomic.Bool     // wake was called and no read has returned for it yet

	// One read's buffer and result, and the two calls that fill them, made once
	// so that a read allocates nothing
	p    []byte
	n    int
	err  error
	wait func(uintptr) bool
	look func(uintptr)
}

// openPolled opens the terminal fd is on once more for Go's poller, or nil
// where it cannot: no /proc, a terminal the user may not open, a poller that
// refuses an epoll
func openPolled(fd int) polledInput {
	in, err := unix.Open("/proc/self/fd/"+strconv.Itoa(fd), unix.O_RDONLY|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	epfd, err := unix.EpollCreate1(unix.EPOLL_CLOEXEC)
	if err != nil {
		unix.Close(in)
		return nil
	}
	ev := unix.EpollEvent{Events: unix.EPOLLIN, Fd: int32(in)}
	if unix.EpollCtl(epfd, unix.EPOLL_CTL_ADD, in, &ev) != nil || unix.SetNonblock(epfd, true) != nil {
		unix.Close(epfd)
		unix.Close(in)
		return nil
	}
	r := &polledTTY{ep: os.NewFile(uintptr(epfd), "terminal input"), fd: in}
	r.wait = func(uintptr) bool { return r.take() }
	r.look = func(uintptr) { r.take() }
	// A file the poller refused takes no deadline
	if r.conn, err = r.ep.SyscallConn(); err != nil || r.ep.SetReadDeadline(time.Time{}) != nil {
		r.close()
		return nil
	}
	return r
}

// take reads what input is there and reports whether a read is done waiting:
// on input, on the terminal's end and on an error, not while there is none
func (r *polledTTY) take() bool {
	r.n, r.err = unix.Read(r.fd, r.p)
	for errors.Is(r.err, unix.EINTR) {
		r.n, r.err = unix.Read(r.fd, r.p)
	}
	return !errors.Is(r.err, unix.EAGAIN)
}

// read waits by the epoll's read deadline, which wake moves into the past
func (r *polledTTY) read(p []byte, wait time.Duration) (int, error) {
	var by time.Time
	if wait >= 0 {
		by = time.Now().Add(wait)
	}
	r.ep.SetReadDeadline(by)
	if r.woken.Swap(false) {
		return 0, nil
	}
	r.p, r.n, r.err = p, 0, unix.EAGAIN
	err := r.conn.Read(r.wait)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		if r.woken.Swap(false) {
			return 0, nil
		}
		// A deadline that has passed ends the wait before it looks, so a wait
		// of nothing would never find input: what is there by now is taken, as
		// poll(2) takes it
		err = r.conn.Control(r.look)
	}
	switch {
	case err != nil:
		return 0, err
	case errors.Is(r.err, unix.EAGAIN):
		return 0, nil
	case r.err != nil:
		return 0, r.err
	case r.n == 0:
		return 0, io.EOF // the terminal hung up
	}
	return r.n, nil
}

// wake ends the read in progress by its deadline, and flags one not yet begun,
// which sets its own
func (r *polledTTY) wake() {
	r.woken.Store(true)
	r.ep.SetReadDeadline(time.Unix(1, 0))
}

// close closes the epoll, which waits out a read in progress, then the input
func (r *polledTTY) close() {
	r.ep.Close()
	unix.Close(r.fd)
}
