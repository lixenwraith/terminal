//go:build linux

package terminal

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// openPolled opens the terminal fd is on once more for Go's poller, or nil
// where it cannot: no /proc, a terminal the user may not open, a poller that
// refuses an epoll. The poller wakes for a file that can be written as for one
// that can be read, and a terminal can be written each time it has taken output:
// so the file the poller holds is an epoll of the input alone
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
	return newPolled(os.NewFile(uintptr(epfd), "terminal input"), in, true)
}
