//go:build unix

package main

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// ready is a pipe whose read end is readable while events wait
type ready struct{ r, w int }

var readyByte = []byte{1}

func newReady() (*ready, error) {
	var p [2]int
	syscall.ForkLock.RLock() // no child execs between the pipe and its close-on-exec
	err := unix.Pipe(p[:])
	if err == nil {
		unix.CloseOnExec(p[0])
		unix.CloseOnExec(p[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	for _, fd := range p {
		if err := unix.SetNonblock(fd, true); err != nil {
			unix.Close(p[0])
			unix.Close(p[1])
			return nil, err
		}
	}
	return &ready{r: p[0], w: p[1]}, nil
}

func (r *ready) fd() uintptr { return uintptr(r.r) }
func (r *ready) set()        { unix.Write(r.w, readyByte) }

func (r *ready) clear() {
	var b [64]byte
	for {
		if n, err := unix.Read(r.r, b[:]); n <= 0 || err != nil {
			return
		}
	}
}

func (r *ready) close() {
	unix.Close(r.r)
	unix.Close(r.w)
}
