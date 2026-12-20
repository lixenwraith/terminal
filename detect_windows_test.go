//go:build windows

package terminal

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A native console, which names no terminal, gets true color from Windows 10
// 1703 on; an environment that names the terminal is read as on Unix
func TestNativeConsoleIsTrueColor(t *testing.T) {
	for _, c := range []struct {
		colors int
		named  bool
		build  uint32
		want   ColorMode
	}{
		{256, false, 26100, ColorModeTrueColor}, // Windows 11 24H2, cmd or PowerShell
		{256, false, 14393, ColorMode256},       // Windows 10 1607
		{256, true, 26100, ColorMode256},        // TERM=xterm-256color, over ssh
		{1 << 24, true, 26100, ColorModeTrueColor},
		{16, true, 26100, ColorMode16},
	} {
		if got := consoleColorMode(c.colors, c.named, c.build); got != c.want {
			t.Errorf("%+v: mode %d", c, got)
		}
	}
}

// openTestConsole opens the console the test runs in, whatever its std handles
// are, and skips the test where it runs in none
func openTestConsole(t *testing.T) (in, out windows.Handle) {
	t.Helper()
	in, err := openConsoleDev("CONIN$")
	if err != nil {
		t.Skipf("no console: %v", err)
	}
	t.Cleanup(func() { windows.CloseHandle(in) })
	if out, err = openConsoleDev("CONOUT$"); err != nil {
		t.Skipf("no console: %v", err)
	}
	t.Cleanup(func() { windows.CloseHandle(out) })
	return in, out
}

// testConsole is a backend on the test's console, as Init leaves it, its input
// emptied of what was typed before
func testConsole(t *testing.T) *windowsBackend {
	t.Helper()
	in, out := openTestConsole(t)
	b := &windowsBackend{in: in, out: out}
	if err := b.Init(); err != nil {
		t.Skipf("a console the backend refuses: %v", err)
	}
	t.Cleanup(b.Fini)
	windows.FlushConsoleInputBuffer(in)
	return b
}

var procWriteConsoleInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("WriteConsoleInputW")

// typeRecords puts recs in the console's input, where its host puts a key's;
// a timer calls it too, so a failure is an error and ends no goroutine
func typeRecords(t *testing.T, b *windowsBackend, recs ...winRecord) {
	t.Helper()
	var n uint32
	r, _, err := syscall.SyscallN(procWriteConsoleInput.Addr(), uintptr(b.in), uintptr(unsafe.Pointer(&recs[0])), uintptr(len(recs)), uintptr(unsafe.Pointer(&n)))
	if r == 0 || int(n) != len(recs) {
		t.Errorf("WriteConsoleInputW took %d of %d records: %v", n, len(recs), err)
	}
}

// A read waits on the console with no limit until input comes or Wake is
// called, a Wake made before the read ends it at once, and a wait it is given
// passes in full: an idle console takes no wakeup. A key that types nothing,
// Shift alone, neither ends a read nor holds it
func TestConsoleReadWaitsForInputOrWake(t *testing.T) {
	b := testConsole(t)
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
	time.AfterFunc(60*time.Millisecond, func() { typeRecords(t, b, winPress('q')) })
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
	typeRecords(t, b, winRecord{kind: winKeyEvent, down: 1, repeat: 1, vk: 0x10, scan: 0x2a, state: 0x10})
	if got, took := read(30 * time.Millisecond); got != "" || took < 30*time.Millisecond || took > time.Second {
		t.Errorf("a 30 ms wait, Shift pressed alone: %q after %v", got, took)
	}
	typeRecords(t, b, winPress('q'))
	if got, took := read(-1); got != "q" || took > time.Second {
		t.Errorf("a key after Shift alone: %q after %v", got, took)
	}
}

// A read given no time to wait still takes the input that is there, and what
// the console's records hold comes as UTF-8, a pair's two halves as one rune
func TestConsoleReadTakesInputThatIsThereWithNoWait(t *testing.T) {
	b := testConsole(t)
	if data, err := b.Read(0); err != nil || len(data) != 0 {
		t.Fatalf("no wait, nothing typed: %q, %v", data, err)
	}
	typeRecords(t, b, winPress('x'), winPress(0xe9), winPress(0xd83d), winPress(0xde00))
	var got []byte
	for range 4 {
		data, err := b.Read(0)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, data...)
	}
	if string(got) != "xé😀" {
		t.Fatalf("no wait, four records there: %q", got)
	}
}

// A read allocates nothing, on input or woken: what it returns is its own buffer
func TestConsoleReadAllocatesNothing(t *testing.T) {
	b := testConsole(t)
	q, ok := []winRecord{winPress('q')}, true
	allocs := testing.AllocsPerRun(50, func() {
		var n uint32
		syscall.SyscallN(procWriteConsoleInput.Addr(), uintptr(b.in), uintptr(unsafe.Pointer(&q[0])), 1, uintptr(unsafe.Pointer(&n)))
		data, err := b.Read(5 * time.Second)
		ok = ok && err == nil && string(data) == "q"
		b.Wake()
		data, err = b.Read(5 * time.Second)
		ok = ok && err == nil && len(data) == 0
	})
	if !ok || allocs != 0 {
		t.Fatalf("%v allocations a round of two reads, the reads right: %v", allocs, ok)
	}
}

// A size record has the resize handler told the window's size, which the
// record itself does not carry
func TestASizeRecordReportsTheWindowsSize(t *testing.T) {
	b := testConsole(t)
	w, h, ok := windowSizeHandle(b.out)
	if !ok {
		t.Fatal("the console has no size")
	}
	var got [2]int
	b.SetResizeHandler(func(w, h int) { got = [2]int{w, h} })
	b.w, b.h = w+1, h+1 // the size before the resize
	typeRecords(t, b, winRecord{kind: winSizeEvent, down: 1 | 1<<16})
	if data, err := b.Read(0); err != nil || len(data) != 0 {
		t.Fatalf("a size record typed %q, %v", data, err)
	}
	if got != [2]int{w, h} {
		t.Fatalf("the handler was told %v, the window is %dx%d", got, w, h)
	}
}

// Fini and EmergencyReset each leave the console's modes and its output code
// page as Init found them, a mode of zero too, which a parent that read raw left
func TestTheConsoleIsLeftAsInitFoundIt(t *testing.T) {
	in, out := openTestConsole(t)
	state := func() (m conModes) {
		windows.GetConsoleMode(in, &m.in)
		windows.GetConsoleMode(out, &m.out)
		m.outCP, _ = windows.GetConsoleOutputCP()
		return m
	}
	was := state()
	defer was.restore(in, out)
	if err := windows.SetConsoleMode(in, 0); err != nil {
		t.Fatal(err)
	}
	found := state()
	for _, c := range []struct {
		name  string
		leave func(b *windowsBackend)
	}{
		{"Fini", func(b *windowsBackend) { b.Fini() }},
		{"EmergencyReset", func(b *windowsBackend) { EmergencyReset(io.Discard) }},
	} {
		b := &windowsBackend{in: in, out: out}
		if err := b.Init(); err != nil {
			t.Skipf("a console the backend refuses: %v", err)
		}
		raw := state()
		c.leave(b)
		if left := state(); left != found || raw == found {
			t.Errorf("%s left %+v of %+v, found %+v", c.name, left, raw, found)
		}
		b.Fini()
	}
}

// A console Init opened for a redirected stdout closes with Fini, yet not
// under a write Fini stopped waiting for, which keeps its handle until it
// returns; a write that follows fails, and none lands in the process's stdout
func TestAWriteFiniDidNotWaitForKeepsItsHandle(t *testing.T) {
	name, err := windows.UTF16PtrFromString(filepath.Join(t.TempDir(), "console"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.CREATE_ALWAYS, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	b := &windowsBackend{out: h}
	b.wr.owned = []windows.Handle{h}
	if !b.wr.enter() {
		t.Fatal("no write began before Fini")
	}
	b.Fini()
	var n uint32
	if err := windows.WriteFile(h, []byte("in flight"), &n, nil); err != nil {
		t.Errorf("the handle closed under a write in progress: %v", err)
	}
	if err := b.Write([]byte("late")); !errors.Is(err, os.ErrClosed) {
		t.Errorf("a write after Fini: %v", err)
	}
	b.wr.leave()
	if windows.WriteFile(h, []byte("gone"), &n, nil) == nil {
		t.Error("the handle is open after its last write returned")
	}
}
