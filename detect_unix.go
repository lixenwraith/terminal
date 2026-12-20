//go:build unix

package terminal

import (
	"os"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// controllingTTY opens the controlling terminal for writing, nil without one
func controllingTTY() *os.File {
	f, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return nil
	}
	return f
}

// resetTerminalMode puts the terminal a Terminal has raw back in the mode Init
// found it in, and with none raw makes the controlling terminal cooked again,
// what MakeRaw turned off turned on. It takes no lock, for a reset from a panic
// that may hold one; errors are ignored.
func resetTerminalMode() {
	if r := rawTTY.Swap(nil); r != nil {
		term.Restore(r.fd, r.state)
		return
	}
	if tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
		defer tty.Close()
		fd := int(tty.Fd())
		if termios, err := unix.IoctlGetTermios(fd, tcgets); err == nil {
			termios.Lflag |= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
			termios.Iflag |= unix.ICRNL | unix.IXON
			termios.Oflag |= unix.OPOST | unix.ONLCR
			unix.IoctlSetTermios(fd, tcsets, termios)
		}
	}
}
