//go:build windows

package terminal

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsBackend struct {
	// The console's two ends, the process's own or CONIN$ and CONOUT$ opened for
	// a redirected one, and the calls in progress on each: rd's are reads and
	// wakes, wr's writes and size queries
	in, out windows.Handle
	rd, wr  conGate
	found   *conModes // what Init found, nil until it has changed the console

	// What a read waits on: the event Wake sets, which the wait resets, ahead of
	// the console's input, so a Wake ends a read that has input too
	waits [2]windows.Handle

	// The records a read took and how far they are typed, and what it returns,
	// valid until the next Read
	recs     [32]winRecord
	at, have int
	keys     winKeys
	buf      [256]byte

	// The resize handler and the size it was last given, the reader's alone
	// once it runs
	resize func(int, int)
	w, h   int
}

// conGate counts the calls in progress on handles Fini closes, which close as
// the last call leaves: one Fini stopped waiting for neither has its handle
// closed under it nor finds another's under the same number
type conGate struct {
	calls atomic.Int32
	shut  atomic.Bool
	once  sync.Once
	owned []windows.Handle
}

// enter begins a call, false once Fini has shut the gate
func (g *conGate) enter() bool {
	g.calls.Add(1)
	if g.shut.Load() {
		g.leave()
		return false
	}
	return true
}

func (g *conGate) leave() {
	if g.calls.Add(-1) == 0 && g.shut.Load() {
		g.once.Do(g.free)
	}
}

// close shuts a gate that has handles to close: they close now, or as the last
// call in progress leaves. A gate with none stays open, as the process's own
// handle does
func (g *conGate) close() {
	if len(g.owned) == 0 {
		return
	}
	g.shut.Store(true)
	g.calls.Add(1)
	g.leave()
}

func (g *conGate) free() {
	for _, h := range g.owned {
		windows.CloseHandle(h)
	}
}

// conModes is the console as Init found it: the modes of its two ends and its
// output code page
type conModes struct{ in, out, outCP uint32 }

// conFound is what a Terminal found the console as, for EmergencyReset
var conFound atomic.Pointer[conModes]

func newTerminal(c ColorMode) Terminal { return newTerm(newBackend(), c) }

func newBackend() Backend {
	return &windowsBackend{
		in:  windows.Handle(os.Stdin.Fd()),
		out: windows.Handle(os.Stdout.Fd()),
	}
}

func (b *windowsBackend) Init() (err error) {
	if err := b.openConsole(); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			b.closeConsole()
		}
	}()
	var found conModes
	if err := windows.GetConsoleMode(b.in, &found.in); err != nil {
		return fmt.Errorf("GetConsoleMode stdin: %w", err)
	}
	if err := windows.GetConsoleMode(b.out, &found.out); err != nil {
		return fmt.Errorf("GetConsoleMode stdout: %w", err)
	}
	found.outCP, _ = windows.GetConsoleOutputCP()
	wake, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return fmt.Errorf("CreateEvent: %w", err)
	}
	b.rd.owned = append(b.rd.owned, wake)
	b.waits = [2]windows.Handle{wake, b.in}

	// Mouse reports arrive as VT text once asked for; ENABLE_MOUSE_INPUT would add
	// MOUSE records, which type nothing, and has a newer ConPTY ask the terminal
	// for any-event tracking on its own. Size records report a resize.
	stdinMode := uint32(windows.ENABLE_EXTENDED_FLAGS |
		windows.ENABLE_WINDOW_INPUT |
		windows.ENABLE_VIRTUAL_TERMINAL_INPUT)
	if err := windows.SetConsoleMode(b.in, stdinMode); err != nil {
		return fmt.Errorf("SetConsoleMode stdin, VT input (a legacy console?): %w", err)
	}

	stdoutMode := uint32(windows.ENABLE_PROCESSED_OUTPUT |
		windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING |
		windows.DISABLE_NEWLINE_AUTO_RETURN)
	if err := windows.SetConsoleMode(b.out, stdoutMode); err != nil {
		found.restore(b.in, b.out)
		return fmt.Errorf("SetConsoleMode stdout, VT processing (a legacy console?): %w", err)
	}

	// Frames are written as UTF-8 bytes. Input is read as UTF-16 records, which
	// no code page touches
	if err := windows.SetConsoleOutputCP(65001); err != nil {
		found.restore(b.in, b.out)
		return fmt.Errorf("SetConsoleOutputCP, UTF-8: %w", err)
	}

	b.found = &found
	conFound.Store(&found)
	return nil
}

// restore puts the console's two ends back as found; errors are ignored
func (m *conModes) restore(in, out windows.Handle) {
	windows.SetConsoleMode(in, m.in)
	windows.SetConsoleMode(out, m.out)
	if m.outCP != 0 {
		windows.SetConsoleOutputCP(m.outCP)
	}
}

// openConsole draws on the console itself in place of a redirected stdin or
// stdout, as /dev/tty does on Unix, while a std handle left on the console shows
// it is the one the player sees: with all three redirected (mintty without
// ConPTY) the process's console is a hidden one
func (b *windowsBackend) openConsole() error {
	var mode uint32
	for _, end := range []struct {
		h    *windows.Handle
		gate *conGate
		name string
	}{{&b.in, &b.rd, "CONIN$"}, {&b.out, &b.wr, "CONOUT$"}} {
		if windows.GetConsoleMode(*end.h, &mode) == nil {
			continue
		}
		if !consoleShown() {
			b.closeConsole()
			return errors.New("no console: stdin, stdout and stderr are redirected")
		}
		h, err := openConsoleDev(end.name)
		if err != nil {
			b.closeConsole()
			return fmt.Errorf("open %s: %w", end.name, err)
		}
		*end.h = h
		end.gate.owned = append(end.gate.owned, h)
	}
	return nil
}

// closeConsole closes what an Init that failed opened, and returns to the std
// handles for the next
func (b *windowsBackend) closeConsole() {
	b.rd.free()
	b.wr.free()
	b.rd.owned, b.wr.owned = nil, nil
	b.in, b.out = windows.Handle(os.Stdin.Fd()), windows.Handle(os.Stdout.Fd())
}

// Fini restores the console as Init found it, a mode of zero as any other, and
// closes what Init opened; a std handle stays the console's, as on Unix
func (b *windowsBackend) Fini() {
	if b.found != nil {
		b.found.restore(b.in, b.out)
		conFound.CompareAndSwap(b.found, nil)
		b.found = nil
	}
	b.rd.close()
	b.wr.close()
}

func windowSizeHandle(h windows.Handle) (int, int, bool) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(h, &info); err != nil {
		return 0, 0, false
	}
	w := int(info.Window.Right-info.Window.Left) + 1
	ht := int(info.Window.Bottom-info.Window.Top) + 1
	if w < 1 || ht < 1 {
		return 0, 0, false
	}
	return w, ht, true
}

// WindowSize queries terminal dimensions for f without console mode changes.
// ok=false when f is not a console handle.
func WindowSize(f *os.File) (w, h int, ok bool) {
	return windowSizeHandle(windows.Handle(f.Fd()))
}

func (b *windowsBackend) Size() (int, int) {
	if b.wr.enter() {
		defer b.wr.leave()
		if w, h, ok := windowSizeHandle(b.out); ok {
			return w, h
		}
	}
	return 80, 24
}

func (b *windowsBackend) Write(p []byte) error {
	if !b.wr.enter() {
		return os.ErrClosed
	}
	defer b.wr.leave()
	var written uint32
	return windows.WriteFile(b.out, p, &written, nil)
}

var procReadConsoleInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")

// Read waits on the wake event and the console's input together, with no limit
// while wait is negative: an idle reader takes no wakeup, and a Wake ends the
// wait at once. Input is taken as records, so a key that types nothing never
// holds the read as it holds one for characters
func (b *windowsBackend) Read(wait time.Duration) ([]byte, error) {
	if !b.rd.enter() {
		return nil, os.ErrClosed
	}
	defer b.rd.leave()
	deadline := time.Now().Add(wait)
	for {
		out, done, sized := b.keys.take(b.buf[:0], b.recs[b.at:b.have])
		b.at += done
		if sized {
			b.noteSize()
		}
		if len(out) > 0 {
			return out, nil
		}

		ms := uint32(windows.INFINITE)
		if wait >= 0 {
			ms = uint32(max(time.Until(deadline)+time.Millisecond-1, 0) / time.Millisecond)
		}
		ev, err := windows.WaitForMultipleObjects(b.waits[:], false, ms)
		switch {
		case err != nil:
			return nil, fmt.Errorf("WaitForMultipleObjects: %w", err)
		case ev == windows.WAIT_OBJECT_0:
			return nil, nil
		case ev != windows.WAIT_OBJECT_0+1:
			// The system's clock ticks coarser than a short wait, which may end early
			if wait >= 0 && time.Until(deadline) > 0 {
				continue
			}
			return nil, nil
		}
		var n uint32
		if r, _, e := syscall.SyscallN(procReadConsoleInput.Addr(), uintptr(b.in), uintptr(unsafe.Pointer(&b.recs[0])), uintptr(len(b.recs)), uintptr(unsafe.Pointer(&n))); r == 0 {
			return nil, fmt.Errorf("ReadConsoleInputW: %w", e)
		}
		b.at, b.have = 0, int(n)
	}
}

// Wake sets the event, which stays set until a read takes it
func (b *windowsBackend) Wake() {
	if b.rd.enter() {
		windows.SetEvent(b.waits[0])
		b.rd.leave()
	}
}

// closeSignals: a console closed, a logoff and a shutdown all reach Go as
// SIGTERM, its handler held meanwhile so the program has the system's grace time
func (b *windowsBackend) closeSignals() []os.Signal {
	return []os.Signal{syscall.SIGTERM}
}

// die ends the program with the status the system's own handler gives one it
// ends for a closed console; a console event cannot be raised again
func (b *windowsBackend) die(os.Signal) {
	status := windows.STATUS_CONTROL_C_EXIT
	os.Exit(int(status))
}

// noteSize gives the resize handler the window's size if it changed since the
// handler was last given one. The size record says a resize happened; the size is
// the window's, which the record does not carry where the buffer outgrows it.
func (b *windowsBackend) noteSize() {
	if b.resize == nil {
		return
	}
	if w, h := b.Size(); w != b.w || h != b.h {
		b.w, b.h = w, h
		b.resize(w, h)
	}
}

// SetResizeHandler has a resize reported as Read takes the console's size
// record, the one notice of it: every record reaches Read, and on the alternate
// screen the buffer a record is for is the window
func (b *windowsBackend) SetResizeHandler(handler func(int, int)) {
	b.resize = handler
	b.w, b.h = b.Size()
}
