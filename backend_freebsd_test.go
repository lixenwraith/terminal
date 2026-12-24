package terminal

import (
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// openPty opens a pty pair, the far end standing in for the terminal
func openPty(t *testing.T) (master, tty *os.File) {
	t.Helper()
	fd, _, errno := unix.Syscall(unix.SYS_POSIX_OPENPT, uintptr(os.O_RDWR|syscall.O_NOCTTY), 0, 0)
	if errno != 0 {
		t.Skip("no pty:", errno)
	}
	master = os.NewFile(fd, "pty")
	name, err := devName(int(fd))
	if err != nil {
		t.Fatal(err)
	}
	if tty, err = os.OpenFile("/dev/"+name, os.O_RDWR|syscall.O_NOCTTY, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tty.Close(); master.Close() })
	return master, tty
}

// The poller's kqueue waits on the input for reads alone: a terminal can be
// written each time it has taken output, and a poller waiting on that wakes for
// every write a frame is made of
func TestThePollersKqueueWaitsOnInputAlone(t *testing.T) {
	_, tty := openPty(t)
	rd := openPolled(int(tty.Fd()))
	if rd == nil {
		t.Fatal("a pty opened no input the poller waits on")
	}
	defer rd.close()
	fd := rd.(*polledTTY).fd
	waits := func(filter int16) bool {
		change := []unix.Kevent_t{{Ident: uint64(fd), Filter: filter, Flags: unix.EV_ENABLE}}
		for kq := 0; kq < fd+64; kq++ {
			if _, err := unix.Kevent(kq, change, nil, nil); err == nil {
				return true
			}
		}
		return false
	}
	if !waits(unix.EVFILT_READ) {
		t.Fatal("no kqueue waits on the input for reads")
	}
	if waits(unix.EVFILT_WRITE) {
		t.Fatal("the poller's kqueue waits on the input for writes")
	}
}

// stopOutput stops the output of the terminal whose master fd is, as a user does
func stopOutput(fd int) {
	name, _ := devName(fd)
	if tty, err := unix.Open("/dev/"+name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0); err == nil {
		unix.IoctlSetInt(tty, unix.TIOCSTOP, 0)
		unix.Close(tty)
	}
}
