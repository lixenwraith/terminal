package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// openPty opens a pty pair, the far end standing in for the terminal
func openPty(t *testing.T) (master, tty *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pty:", err)
	}
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tty.Close(); master.Close() })
	return master, tty
}

// stopOutput stops the output of the terminal whose master fd is, as a user does
func stopOutput(fd int) {
	n, _ := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if tty, err := unix.Open(fmt.Sprintf("/dev/pts/%d", n), unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0); err == nil {
		unix.IoctlSetInt(tty, unix.TCXONC, unix.TCOOFF)
		unix.Close(tty)
	}
}

// The thread that holds a line early is one Go's scheduler runs on as on any other, and
// it keeps nothing else of the program's open: held and let go of over and over while
// timers are due, the program goes on, and a pipe it closes meanwhile reads its end
func TestALineHeldEarlyLeavesThePollerItsDescriptors(t *testing.T) {
	if os.Getenv("TERMINAL_TEST_HOLDS") == "" { // in a program of its own, which a fault ends
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), "TERMINAL_TEST_HOLDS=1")
		timer := time.AfterFunc(time.Minute, func() { cmd.Process.Kill() })
		defer timer.Stop()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("a program that held lines early ended with %v: %s", err, out)
		}
		return
	}
	for range 8 {
		go func() {
			for {
				time.Sleep(50 * time.Microsecond)
			}
		}()
	}
	var line, other [2]int
	for range 3000 {
		if unix.Pipe2(line[:], unix.O_CLOEXEC) != nil || unix.Pipe2(other[:], unix.O_CLOEXEC|unix.O_NONBLOCK) != nil {
			t.Fatal("no pipes")
		}
		letGo := holdEarly(line[1])
		if _, err := unix.FcntlInt(uintptr(line[1]), unix.F_GETFD, 0); err == nil {
			t.Fatal("a line held early is in the table the threads share still")
		}
		unix.Close(other[1])
		if n, err := unix.Read(other[0], make([]byte, 1)); n != 0 || err != nil {
			t.Fatalf("a pipe the program closed is held open: its other end reads %d, %v", n, err)
		}
		letGo()
		unix.Close(line[0])
		unix.Close(other[0])
	}
}
