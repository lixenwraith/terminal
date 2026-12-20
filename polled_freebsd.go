//go:build freebsd

package terminal

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openPolled opens the terminal fd is on once more, by its device's name, for
// Go's poller, or nil where it cannot: a terminal the user may not open, a
// poller that refuses it. The poller holds the input itself, a kqueue being no
// file it takes, and waits on it for writes too, which a terminal allows each
// time it has taken output: that wait is taken out of the poller's kqueue
func openPolled(fd int) polledInput {
	name, err := devName(fd)
	if err != nil {
		return nil
	}
	in, err := unix.Open("/dev/"+name, unix.O_RDONLY|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	rd := newPolled(os.NewFile(uintptr(in), "terminal input"), in, false)
	if rd != nil {
		forgetWrites(in)
	}
	return rd
}

// forgetWrites deletes the wait for writes on fd from the kqueue that holds one,
// the poller's: nothing writes through fd, so nothing waits on it. Any other
// descriptor refuses the change, and a poller that kept none leaves all as it was
func forgetWrites(fd int) {
	change := []unix.Kevent_t{{Ident: uint64(fd), Filter: unix.EVFILT_WRITE, Flags: unix.EV_DELETE}}
	for kq := 0; kq < fd+64; kq++ {
		if _, err := unix.Kevent(kq, change, nil, nil); err == nil {
			return
		}
	}
}

// devName is the name under /dev of the device fd is open on, as fdevname(3)
// asks for it
func devName(fd int) (string, error) {
	var buf [64]byte
	arg := struct {
		n   int32
		buf unsafe.Pointer
	}{int32(len(buf)), unsafe.Pointer(&buf[0])}
	fiodgname := 0x80000000 | uint(unsafe.Sizeof(arg))<<16 | 'f'<<8 | 120
	if err := ioctlPtr(fd, fiodgname, unsafe.Pointer(&arg)); err != nil {
		return "", err
	}
	return unix.ByteSliceToString(buf[:]), nil
}
