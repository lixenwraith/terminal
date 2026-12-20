//go:build linux

package terminal

import (
	"io"
	"os"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// unixReads runs a test over a backend on a raw pty for each way it reads:
// through Go's poller, and by poll(2) beside the wake pipe
func unixReads(t *testing.T, run func(t *testing.T, b *unixBackend, master *os.File)) {
	for _, polled := range []bool{true, false} {
		name := "poll(2)"
		if polled {
			name = "poller"
		}
		t.Run(name, func(t *testing.T) {
			master, tty := openPty(t)
			if _, err := term.MakeRaw(int(tty.Fd())); err != nil {
				t.Fatal(err)
			}
			b := &unixBackend{inFd: int(tty.Fd()), wake: [2]int{-1, -1}}
			if polled {
				if b.rd = openPolled(b.inFd); b.rd == nil {
					t.Fatal("a pty opened no input the poller waits on")
				}
			} else if err := b.openWake(); err != nil {
				t.Fatal(err)
			}
			defer b.closeRead()
			run(t, b, master)
		})
	}
}

// A read waits on the terminal with no limit until input comes or Wake is
// called, a Wake made before the read ends it at once, and a wait it is given
// passes: an idle terminal takes no wakeup
func TestUnixReadWaitsForInputOrWake(t *testing.T) {
	unixReads(t, func(t *testing.T, b *unixBackend, master *os.File) {
		read := func(wait time.Duration) (string, time.Duration) {
			t.Helper()
			start := time.Now()
			data, err := b.Read(wait)
			if err != nil {
				t.Fatal(err)
			}
			return string(data), time.Since(start)
		}

		if got, took := read(30 * time.Millisecond); got != "" || took < 30*time.Millisecond {
			t.Errorf("a 30 ms wait: %q after %v", got, took)
		}
		time.AfterFunc(60*time.Millisecond, b.Wake)
		if got, took := read(-1); got != "" || took < 50*time.Millisecond {
			t.Errorf("no limit, woken at 60 ms: %q after %v", got, took)
		}
		time.AfterFunc(60*time.Millisecond, func() { master.Write([]byte("q")) })
		if got, took := read(-1); got != "q" || took < 50*time.Millisecond {
			t.Errorf("no limit, typed at 60 ms: %q after %v", got, took)
		}
		b.Wake()
		if got, took := read(-1); got != "" || took > time.Second {
			t.Errorf("woken before the read: %q after %v", got, took)
		}
		if got, took := read(30 * time.Millisecond); got != "" || took < 30*time.Millisecond {
			t.Errorf("a 30 ms wait after a wake was taken: %q after %v", got, took)
		}
	})
}

// A read given no time to wait still takes the input that is there, as one whose
// wait runs out does: a wait that has passed is no reason to call a key in
// flight absent
func TestUnixReadTakesInputThatIsThereWithNoWait(t *testing.T) {
	unixReads(t, func(t *testing.T, b *unixBackend, master *os.File) {
		if data, err := b.Read(0); err != nil || len(data) != 0 {
			t.Fatalf("no wait, nothing typed: %q, %v", data, err)
		}
		master.Write([]byte("q"))
		waitFor(t, "the pty to hold the key", func() bool {
			n, err := unix.IoctlGetInt(b.inFd, unix.TIOCINQ)
			return err == nil && n > 0
		})
		if data, err := b.Read(0); err != nil || string(data) != "q" {
			t.Fatalf("no wait, a key there: %q, %v", data, err)
		}
	})
}

// A terminal that hangs up ends the read with an error, however long it was
// to wait
func TestUnixReadEndsWhenTheTerminalHangsUp(t *testing.T) {
	unixReads(t, func(t *testing.T, b *unixBackend, master *os.File) {
		time.AfterFunc(30*time.Millisecond, func() { master.Close() })
		done := make(chan error, 1)
		go func() {
			_, err := b.Read(-1)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("a read on a terminal that hung up returned no error")
			}
		case <-time.After(5 * time.Second):
			b.Wake()
			t.Fatal("a read on a terminal that hung up went on waiting")
		}
	})
}

// The file the poller holds is ready while the terminal has input and at no
// other time. A terminal can be written whenever it has taken output, and a
// poller told so wakes for every write a frame is made of
func TestThePollerIsToldOfInputAlone(t *testing.T) {
	master, tty := openPty(t)
	if _, err := term.MakeRaw(int(tty.Fd())); err != nil {
		t.Fatal(err)
	}
	rd := openPolled(int(tty.Fd()))
	if rd == nil {
		t.Fatal("a pty opened no input the poller waits on")
	}
	defer rd.close()
	ready := func() bool {
		var n int
		var err error
		if cerr := rd.(*polledTTY).conn.Control(func(fd uintptr) {
			n, err = unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN | unix.POLLOUT}}, 0)
		}); cerr != nil || err != nil {
			t.Fatal(cerr, err)
		}
		return n > 0
	}
	if fds := []unix.PollFd{{Fd: int32(tty.Fd()), Events: unix.POLLOUT}}; ready() {
		t.Fatal("ready with no input")
	} else if n, err := unix.Poll(fds, 0); err != nil || n == 0 {
		t.Fatalf("the pty takes no output: %d, %v", n, err)
	}
	master.Write([]byte("q"))
	waitFor(t, "the poller's file to be ready for the key", ready)
}

// The poller's input is a description of its own: the terminal's, which the
// shell that started the program shares, stays blocking, and the wait is the
// poller's, which takes a deadline, not a thread's in a system call
func TestThePolledInputLeavesTheTerminalBlocking(t *testing.T) {
	_, tty := openPty(t)
	fd := int(tty.Fd())
	rd := openPolled(fd)
	if rd == nil {
		t.Fatal("a pty opened no input the poller waits on")
	}
	defer rd.close()
	in := rd.(*polledTTY)
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if flags&unix.O_NONBLOCK != 0 {
		t.Error("the terminal's own description went non-blocking")
	}
	if err := in.ep.SetReadDeadline(time.Now().Add(time.Hour)); err != nil {
		t.Errorf("the poller's file takes no deadline: %v", err)
	}
	var st, rst unix.Stat_t
	if unix.Fstat(fd, &st) != nil || unix.Fstat(in.fd, &rst) != nil || st.Rdev != rst.Rdev {
		t.Errorf("the poller's input is device %#x, the terminal %#x", rst.Rdev, st.Rdev)
	}
}

// A resize the moment SetResizeHandler returns is reported: the signal is
// caught before it returns, not once the goroutine it starts runs
func TestAResizeAsTheHandlerIsSetIsReported(t *testing.T) {
	b := &unixBackend{}
	resized := make(chan struct{}, 1)
	b.SetResizeHandler(func(int, int) {
		select {
		case resized <- struct{}{}:
		default:
		}
	})
	defer func() {
		close(b.resizeStopCh)
		<-b.resizeDoneCh
	}()
	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	select {
	case <-resized:
	case <-time.After(5 * time.Second):
		t.Fatal("a resize as the handler was set went unreported")
	}
}

// EmergencyReset leaves the tty in the mode Init found it in, output processing
// and flow control as much as echo and line input
func TestEmergencyResetLeavesTheModeInitFound(t *testing.T) {
	_, tty := openPty(t)
	t.Setenv("TERM", "xterm")
	fd := int(tty.Fd())
	found, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	b := &unixBackend{in: tty, out: tty, inFd: fd, outFd: fd, wake: [2]int{-1, -1}}
	if err := b.Init(); err != nil {
		t.Fatal(err)
	}
	defer b.Fini()
	EmergencyReset(io.Discard)
	if left, _ := unix.IoctlGetTermios(fd, unix.TCGETS); left == nil || *left != *found {
		t.Fatalf("left %+v, found %+v", left, found)
	}
}
