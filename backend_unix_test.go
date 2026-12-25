//go:build linux || freebsd

package terminal

import (
	"bytes"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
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
			n, err := unix.Poll([]unix.PollFd{{Fd: int32(b.inFd), Events: unix.POLLIN}}, 0)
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
	if runtime.GOOS != "linux" {
		t.Skip("the poller holds the terminal itself, and is told of its output too")
	}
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
	if err := in.waited.SetReadDeadline(time.Now().Add(time.Hour)); err != nil {
		t.Errorf("the poller's file takes no deadline: %v", err)
	}
	var st, rst unix.Stat_t
	if unix.Fstat(fd, &st) != nil || unix.Fstat(in.fd, &rst) != nil || st.Rdev != rst.Rdev {
		t.Errorf("the poller's input is device %#x, the terminal %#x", rst.Rdev, st.Rdev)
	}
}

// A terminal hung up under a program is one EventError, whichever of its reader and its
// writer finds it out, and EventClosed at every poll after; nothing more is drawn, and
// Fini waits for no answer the terminal still owes
func TestATerminalThatHangsUpIsGoneForGood(t *testing.T) {
	term, tt := guardedPty(t, func(*termImpl) error { return nil })
	w, h := term.Size()
	frame := slices.Repeat([]Cell{{Rune: 'α'}}, w*h)
	term.Flush(frame, w, h)
	waitFor(t, "a frame", func() bool { return strings.Contains(tt.all(), "α") })
	tt.hung.Store(true)
	if ev := nextEvent(t, term); ev.Type != EventError || ev.Err == nil {
		t.Fatalf("a terminal that hung up came as %+v, want an EventError", ev)
	}
	frame[0].Rune = 'β'
	term.Flush(frame, w, h)
	term.SetTitle("gone")
	time.Sleep(20 * time.Millisecond)
	for range 3 {
		if ev := nextEvent(t, term); ev.Type != EventClosed {
			t.Fatalf("polled %+v behind the error, want EventClosed each time", ev)
		}
	}
	term.mu.Lock()
	queued, drawn := len(term.queued), term.stats.Drawn
	term.mu.Unlock()
	if queued > 0 || term.Waits() || term.Blocked() != 0 {
		t.Errorf("%d bytes wait, blocked %v", queued, term.Blocked())
	}
	start := time.Now()
	term.Fini()
	if took := time.Since(start); took > settleMost/2 {
		t.Errorf("Fini took %v", took)
	}
	if ev := nextEvent(t, term); ev.Type != EventClosed || term.Stats().Drawn != drawn {
		t.Errorf("after Fini %+v, %d frames more drawn", ev, term.Stats().Drawn-drawn)
	}
}

// Fini on a terminal whose input has ended waits for no answer to what was asked of it, by
// a frame or for the keys, which nothing would read
func TestFiniWaitsForNoAnswerOnceTheInputEnded(t *testing.T) {
	term, tt := guardedPty(t, func(*termImpl) error { return nil })
	w, h := term.Size()
	waitFor(t, "the probe's answer", func() bool { return term.Stats().Paced })
	tt.mute.Store(true)
	term.Flush(slices.Repeat([]Cell{{Rune: 'α'}}, w*h), w, h)
	term.SetKeyReport(KeyReportFull, KeySourceProtocol)
	waitFor(t, "a frame and the keys, asking", func() bool {
		return strings.Contains(tt.all(), "α") && strings.Contains(tt.all(), string(csiKeyQuery))
	})
	term.mu.Lock()
	asked := term.pace.n > 0 && !term.asked.IsZero()
	term.mu.Unlock()
	tt.hung.Store(true)
	nextEvent(t, term)
	start := time.Now()
	if term.Fini(); !asked || time.Since(start) > settleMost/2 {
		t.Errorf("two answers were owed %v and Fini took %v", asked, time.Since(start))
	}
}

// However soon a program ends it leaves its shell nothing to read, its terminal late by a
// link: neither what Init asked is on its way, nor what asking for its keys did at any step
// of that, nor the focus there is
func TestAProgramThatEndsAtOnceLeavesNothingToRead(t *testing.T) {
	const late = 20 * time.Millisecond
	for i := range 12 {
		after, focus := time.Duration(i/2)*late/2, i%2 == 0
		p, tt := guardedPty(t, func(*termImpl) error { return nil }, late)
		p.SetKeyReport(KeyReportFull, KeySourceProtocol)
		time.Sleep(after)
		p.SetFocusMode(focus)
		p.Fini()
		if tt.termios(t) != tt.found {
			t.Fatalf("ended after %v: the termios is not as it was found", after)
		}
		// Raw, a terminal hands on what has no line's end too, as to a shell's prompt
		tty := p.backend.(*unixBackend).in
		if _, err := term.MakeRaw(int(tty.Fd())); err != nil {
			t.Fatal(err)
		}
		if n, _ := unix.Poll([]unix.PollFd{{Fd: int32(tty.Fd()), Events: unix.POLLIN}}, int(2*late/time.Millisecond)); n > 0 {
			left := make([]byte, 256)
			n, _ := tty.Read(left)
			t.Errorf("ended after %v, focus reports %v: its shell reads %q", after, focus, left[:n])
		}
	}
}

// A write waits for a terminal that takes no more where another program made the
// description it shares with this one non-blocking, and loses nothing
func TestAWriteWaitsOnANonBlockingTerminal(t *testing.T) {
	master, tty := openPty(t)
	if _, err := term.MakeRaw(int(tty.Fd())); err != nil {
		t.Fatal(err)
	}
	b := &unixBackend{out: tty, outFd: int(tty.Fd())}
	if err := unix.SetNonblock(b.outFd, true); err != nil {
		t.Fatal(err)
	}
	sent := bytes.Repeat([]byte("0123456789abcdef"), 1<<14)
	wrote := make(chan error, 1)
	go func() { wrote <- b.Write(sent) }()
	got := make([]byte, len(sent))
	if _, err := io.ReadFull(master, got); err != nil || !bytes.Equal(got, sent) {
		t.Fatalf("read %d bytes, %v, the same %v", len(got), err, bytes.Equal(got, sent))
	}
	if err := <-wrote; err != nil {
		t.Fatal(err)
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
	found, err := unix.IoctlGetTermios(fd, tcgets)
	if err != nil {
		t.Fatal(err)
	}
	b := &unixBackend{in: tty, out: tty, inFd: fd, outFd: fd, wake: [2]int{-1, -1}}
	if err := b.Init(); err != nil {
		t.Fatal(err)
	}
	defer b.Fini()
	EmergencyReset(io.Discard)
	if left, _ := unix.IoctlGetTermios(fd, tcgets); left == nil || *left != *found {
		t.Fatalf("left %+v, found %+v", left, found)
	}
}

// sigBackend's terminal closes by SIGUSR1, and to die of it is only noted
type sigBackend struct {
	fakeBackend
	died chan os.Signal
}

func (s *sigBackend) closeSignals() []os.Signal { return []os.Signal{syscall.SIGUSR1} }
func (s *sigBackend) die(sig os.Signal)         { s.died <- sig }

// A signal that closes the terminal is an EventClosed while the signal mode is
// on, and one more that finds that event unread resets the terminal and ends the
// program; with the mode off the signal is the program's alone
func TestAClosingSignalIsAnEventOrTheProgramsOwn(t *testing.T) {
	own := make(chan os.Signal, 1)
	signal.Notify(own, syscall.SIGUSR1) // the program's handler, which the test also lives by
	defer signal.Stop(own)
	b := &sigBackend{died: make(chan os.Signal, 1)}
	term := newTerm(b, ColorModeTrueColor)
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	defer term.Fini()
	// signaled sends the signal and waits for the Terminal to hold so many events
	signaled := func(unread int) {
		syscall.Kill(os.Getpid(), syscall.SIGUSR1)
		<-own
		for end := time.Now().Add(time.Second); len(term.closeCh) != unread && len(b.died) == 0 && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
	}
	signaled(1)
	if ev := term.PollEvent(); ev.Type != EventClosed {
		t.Fatalf("the signal came as event %d, not EventClosed", ev.Type)
	}
	signaled(1)
	signaled(2)
	select {
	case sig := <-b.died:
		if out := b.written(); sig != syscall.SIGUSR1 || !strings.Contains(out, string(csiAltScreenExit)) {
			t.Fatalf("died of %v after writing %q", sig, out)
		}
	default:
		t.Fatal("a signal with the event unread ended nothing")
	}
	term.PollEvent()
	if err := term.SetSignalMode(false); err != nil {
		t.Fatal(err)
	}
	syscall.Kill(os.Getpid(), syscall.SIGUSR1)
	<-own
	time.Sleep(20 * time.Millisecond)
	if len(term.closeCh) != 0 || len(b.died) != 0 {
		t.Fatal("the signal reached the Terminal with its signal mode off")
	}
}
