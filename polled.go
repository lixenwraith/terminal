//go:build linux || freebsd

package terminal

import (
	"errors"
	"io"
	"os"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// polledTTY is a terminal's input waited on in Go's poller. The input is a
// description of its own, the terminal's opened again, so that it alone is
// non-blocking and the one a shell shares stays as it was; waited is the file
// the poller holds for it, which each system makes its own way
type polledTTY struct {
	waited *os.File        // in the poller, ready while the input is
	conn   syscall.RawConn // waited's
	fd     int             // the input, non-blocking
	own    bool            // fd is no part of waited, and is closed after it
	woken  atomic.Bool     // wake was called and no read has returned for it yet

	// One read's buffer and result, and the two calls that fill them, made once
	// so that a read allocates nothing
	p    []byte
	n    int
	err  error
	wait func(uintptr) bool
	look func(uintptr)
}

// newPolled waits on waited for the input fd, which waited holds unless own;
// nil where the poller refused waited, both then closed
func newPolled(waited *os.File, fd int, own bool) polledInput {
	r := &polledTTY{waited: waited, fd: fd, own: own}
	r.wait = func(uintptr) bool { return r.take() }
	r.look = func(uintptr) { r.take() }
	var err error
	// A file the poller refused takes no deadline
	if r.conn, err = waited.SyscallConn(); err != nil || waited.SetReadDeadline(time.Time{}) != nil {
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

// read waits by waited's read deadline, which wake moves into the past
func (r *polledTTY) read(p []byte, wait time.Duration) (int, error) {
	var by time.Time
	if wait >= 0 {
		by = time.Now().Add(wait)
	}
	r.waited.SetReadDeadline(by)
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
	r.waited.SetReadDeadline(time.Unix(1, 0))
}

// close closes waited, which waits out a read in progress, then the input
func (r *polledTTY) close() {
	r.waited.Close()
	if r.own {
		unix.Close(r.fd)
	}
}
