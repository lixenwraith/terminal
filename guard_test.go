//go:build linux || freebsd

package terminal

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lixenwraith/color"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// The test binary is also a guarded program and the shell that starts it, by role
func TestMain(m *testing.M) {
	switch os.Getenv("TERMINAL_TEST_ROLE") {
	case "shell":
		testShell()
	case "program":
		testProgram()
	case "guard":
		os.Exit(5) // a run meant for a guard, which never comes here
	}
	os.Exit(m.Run())
}

// testShell is a shell with job control: it leads the session of the terminal on its
// standard descriptors, runs a program in the foreground, one that stops killed, and
// says on descriptor 3 how that ended. It keeps the session until descriptor 4 closes.
func testShell() {
	// Taken here, they are a program's by default, as a shell leaves them: ignored, its
	// guard would have them ignored too
	signal.Notify(make(chan os.Signal, 1), syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU)
	cmd := exec.Command(cmp.Or(os.Getenv("TERMINAL_TEST_BINARY"), os.Args[0]))
	cmd.Env = append(os.Environ(), "TERMINAL_TEST_ROLE=program")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{os.NewFile(3, "report")}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Foreground: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(cmd.ExtraFiles[0], "ended", err)
		os.Exit(1)
	}
	signal.Ignore(syscall.SIGTTOU) // for taking the terminal back
	start := time.Now()
	var ws unix.WaitStatus
	for {
		if _, err := unix.Wait4(cmd.Process.Pid, &ws, unix.WUNTRACED, nil); err == unix.EINTR {
			continue
		}
		if ws.Exited() || ws.Signaled() {
			break
		}
		unix.Kill(cmd.Process.Pid, unix.SIGKILL)
	}
	unix.IoctlSetPointerInt(0, unix.TIOCSPGRP, unix.Getpgrp())
	how := "status " + strconv.Itoa(ws.ExitStatus())
	if ws.Signaled() {
		how = ws.Signal().String()
	}
	fmt.Fprintln(cmd.ExtraFiles[0], "ended", time.Since(start).Milliseconds(), how)
	io.Copy(io.Discard, os.NewFile(4, "stay"))
	os.Exit(0)
}

// testProgram draws on its terminal under a guard, every mode set, and dies as it is
// told to; it says its guard's process on descriptor 3 once the terminal has them all
func testProgram() {
	die := func(what string, err error) {
		if err != nil {
			fmt.Fprintln(os.NewFile(3, "report"), "failed", what, err)
			os.Exit(1)
		}
	}
	was, err := os.Stat(os.Args[0])
	die("its own file", err)
	t := New(ColorModeTrueColor).(*termImpl)
	die("Guard", Guard(t))
	die("Init", t.Init())
	t.SetMouseMode(MouseModeClick | MouseModeDrag | MouseModeMotion)
	t.SetPasteMode(true)
	t.SetFocusMode(true)
	t.SetTitle("mine")
	t.SetCursorShape(CursorBar)
	t.SetCursorColor(color.RGB{R: 0xff}, true)
	t.SetCursorVisible(true)
	t.SetKeyReport(KeyReportReleases, KeySourceProtocol)
	if os.Getenv("TERMINAL_TEST_UNREAD") == "" {
		for t.PollEvent().Type != EventKeyReport {
		}
	}
	w, h := t.Size()
	cells := make([]Cell, w*h)
	draw := func() {
		for i := range cells {
			cells[i] = Cell{Rune: rune('a' + i%26), Bg: color.RGB{R: uint8(i), G: uint8(i >> 3)}}
		}
		t.Flush(cells, w, h)
	}
	draw()
	k := &t.backend.(*unixBackend).keep
	guard := func() (pid int) {
		k.mu.Lock()
		if k.guard != nil {
			pid = k.guard.pid
		}
		k.mu.Unlock()
		fmt.Fprintln(os.NewFile(3, "report"), "guard", pid)
		return pid
	}
	pid := guard()
	time.Sleep(50 * time.Millisecond) // for what the test does to the terminal
	draw()

	switch death := os.Getenv("TERMINAL_TEST_DEATH"); death {
	case "SIGKILL":
		unix.Kill(os.Getpid(), unix.SIGKILL)
	case "SIGQUIT":
		unix.Kill(os.Getpid(), unix.SIGQUIT)
	case "exit":
		os.Exit(3)
	case "Fini":
		t.Fini()
		os.Exit(3)
	case "EmergencyReset":
		EmergencyReset(os.Stdout)
		os.Exit(3)
	case "suspended": // its shell kills it as it stops
		die("Suspend", t.Suspend())
	case "replaced": // once another file has its binary's name, and a second guard for the first
		for now := was; os.SameFile(now, was); now, err = os.Stat(os.Args[0]) {
			die("the file in its place", err)
			time.Sleep(time.Millisecond)
		}
		unix.Kill(pid, unix.SIGKILL)
		for t.PollEvent().Type != EventGuardLost {
		}
		die("the second Guard", Guard(t))
		if !k.ensure() {
			die("the second Guard", errors.New("is not ready"))
		}
		guard()
		unix.Kill(os.Getpid(), unix.SIGKILL)
	case "guard stopped":
		for range 300 {
			go func() { select {} }()
		}
		time.Sleep(10 * time.Millisecond)
		unix.Kill(pid, unix.SIGSTOP)
		unix.Kill(os.Getpid(), unix.SIGQUIT) // which traces them all
	default:
		go func() { panic(death) }()
	}
	time.Sleep(time.Minute)
	os.Exit(4)
}

// testTerminal is the terminal a test plays: it answers what a program asks, in order and
// late after it is asked, and keeps what it was sent
type testTerminal struct {
	master *os.File
	found  unix.Termios
	late   time.Duration
	tmp    string // $TMPDIR of the program run on it

	mute atomic.Bool // answers nothing
	hung atomic.Bool // hangs up

	mu   sync.Mutex
	sent bytes.Buffer
}

// answers is what a testTerminal says to each request, and to the focus mode, as VTE does
var answers = map[string]string{string(csiDA1): "\x1b[?62c", string(csiStatus): "\x1b[0n",
	string(csiKeyQuery): fmt.Sprintf("\x1b[?%du", protoFlags), string(csiFocusOn): "\x1b[I"}

func (tt *testTerminal) read() {
	due := make(chan arrival, 256)
	defer close(due)
	go func() {
		for a := range due {
			time.Sleep(time.Until(a.at))
			tt.master.WriteString(a.data)
		}
	}()
	b := make([]byte, 65536)
	in := []unix.PollFd{{Fd: int32(tt.master.Fd()), Events: unix.POLLIN}}
	for {
		if tt.hung.Load() {
			tt.master.Close()
			return
		}
		if n, _ := unix.Poll(in, 10); n <= 0 {
			continue
		}
		n, err := tt.master.Read(b)
		if err != nil {
			return
		}
		tt.mu.Lock()
		tt.sent.Write(b[:n])
		tt.mu.Unlock()
		if tt.mute.Load() {
			continue
		}
		for i := range n {
			for q, a := range answers {
				if bytes.HasPrefix(b[i:n], []byte(q)) {
					due <- arrival{time.Now().Add(tt.late), a}
				}
			}
		}
	}
}

func (tt *testTerminal) all() string {
	tt.mu.Lock()
	defer tt.mu.Unlock()
	return tt.sent.String()
}

// left is what a terminal is left in by all it was sent: the modes on, by the
// sequence that set each, and what is on its main screen past the last alternate one
func (tt *testTerminal) left() (on []string, main string) {
	all := tt.all()
	modes := map[string]bool{"25": true, "7": true}
	keys := map[bool]int{} // by screen, which each has its own of
	titles, shape := 0, "0"
	for _, m := range regexp.MustCompile(`\x1b\[([?<>]?)([0-9;]*)( ?[a-zA-Z])`).FindAllStringSubmatch(all, -1) {
		alt := modes["1049"]
		switch m[1] + m[3] {
		case "?h", "?l":
			modes[m[2]] = m[3] == "h"
		case ">u":
			keys[alt]++
		case "<u":
			if keys[alt]--; alt {
				keys[alt] = max(keys[alt], 0)
			}
		case "t":
			titles += map[string]int{"22;0": 1, "23;0": -1}[m[2]]
		case " q":
			shape = m[2]
		}
	}
	for mode, set := range modes {
		if set != (mode == "25" || mode == "7") {
			on = append(on, fmt.Sprintf("mode %s %v", mode, set))
		}
	}
	if keys[true] != 0 || keys[false] != 0 {
		on = append(on, fmt.Sprintf("key flags pushed %v", keys))
	}
	if titles != 0 {
		on = append(on, fmt.Sprintf("titles kept %d", titles))
	}
	if shape != "0" {
		on = append(on, "cursor shape "+shape)
	}
	if strings.LastIndex(all, string(oscCursorColor)) > strings.LastIndex(all, string(oscCursorOwn)) {
		on = append(on, "cursor color")
	}
	slices.Sort(on)
	if i := strings.LastIndex(all, "\x1b[?1049l"); i >= 0 {
		main = all[i:]
		for _, own := range [][]byte{csiAltScreenExit, csiSGR0, csiAutoWrapOn, csiSGR0} {
			main = strings.TrimPrefix(main, string(own))
		}
		main = strings.ReplaceAll(main, "\r\r\n", "\r\n") // the terminal's own part in a line end
	}
	return on, main
}

// termios is the terminal's, read through the master as FreeBSD leaves no other way
// once a session has ended
func (tt *testTerminal) termios(t *testing.T) unix.Termios {
	t.Helper()
	now, err := unix.IoctlGetTermios(int(tt.master.Fd()), tcgets)
	if err != nil {
		t.Fatal(err)
	}
	return *now
}

// guardedRun is a program run under a shell on a terminal of its own until it dies
type guardedRun struct {
	*testTerminal
	guard int           // its guard's process
	took  time.Duration // how long it ran
	how   string        // how it ended
	files []os.DirEntry // what was left in its $TMPDIR
}

// runGuarded runs the program to its death, and until its guard has ended. unread has
// the terminal read nothing; before is called ahead of the program's start and drawn
// once it has set its terminal up.
func runGuarded(t *testing.T, death string, unread bool, before, drawn func(tt *testTerminal)) *guardedRun {
	t.Helper()
	master, tty := openPty(t)
	g := &guardedRun{testTerminal: &testTerminal{master: master, tmp: t.TempDir()}}
	if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 50, Col: 200}); err != nil {
		t.Fatal(err)
	}
	reports, report, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stayer, stay, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stay.Close(); reports.Close() })
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "TERMINAL_TEST_ROLE=shell", "TERMINAL_TEST_DEATH="+death, "TERM=xterm-256color", "TMPDIR="+g.tmp)
	if unread {
		cmd.Env = append(cmd.Env, "TERMINAL_TEST_UNREAD=1")
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.ExtraFiles = []*os.File{report, stayer}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if before != nil {
		before(g.testTerminal)
	}
	g.found = g.termios(t)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	report.Close()
	stayer.Close()
	t.Cleanup(func() { stay.Close(); cmd.Process.Kill(); cmd.Wait() })
	if !unread {
		go g.read()
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for lines := bufio.NewScanner(reports); lines.Scan(); {
			what, rest, _ := strings.Cut(lines.Text(), " ")
			switch what {
			case "guard":
				g.guard, _ = strconv.Atoi(rest)
				if drawn != nil {
					drawn(g.testTerminal)
				}
			case "ended":
				ms, how, _ := strings.Cut(rest, " ")
				n, _ := strconv.Atoi(ms)
				g.took, g.how = time.Duration(n)*time.Millisecond, how
				return
			default:
				g.how = lines.Text()
				return
			}
		}
	}()
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatalf("%s: the program did not end", death)
	}
	if g.guard == 0 {
		t.Fatalf("%s: no guard, the program %s", death, g.how)
	}
	waitFor(t, "the guard to end", func() bool { return processEnded(g.guard) })
	g.files, _ = os.ReadDir(g.tmp)
	time.Sleep(20 * time.Millisecond) // for the master to have read what it wrote
	return g
}

// ownTmp has $TMPDIR be a directory of the test's own, where nothing is left once its
// terminals are finished and their guards have ended
func ownTmp(t *testing.T) string {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Cleanup(func() {
		waitFor(t, "$TMPDIR to be empty", func() bool { left, _ := os.ReadDir(dir); return len(left) == 0 })
	})
	return dir
}

// processEnded is whether pid's process has, one nobody waited for yet too
func processEnded(pid int) bool {
	stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	return unix.Kill(pid, 0) != nil || bytes.Contains(stat, []byte(") Z "))
}

// However a guarded program ends its terminal has the termios it found, every mode off
// and the main screen, from a guard that is a background job: under stty tostop too,
// which stops one that writes. One that gave the terminal back itself, or whose shell
// has it, has nothing more written.
func TestAGuardedTerminalIsLeftAsItWasFound(t *testing.T) {
	tostop := func(tt *testTerminal) {
		mode, err := unix.IoctlGetTermios(int(tt.master.Fd()), tcgets)
		if err != nil {
			t.Fatal(err)
		}
		mode.Lflag |= unix.TOSTOP
		if err := unix.IoctlSetTermios(int(tt.master.Fd()), tcsets, mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		death, how string
		before     func(tt *testTerminal)
		exits      int // from the alternate screen
	}{
		{"SIGKILL", "killed", nil, 1},
		{"SIGKILL", "killed", tostop, 1},
		{"SIGQUIT", "status 2", nil, 1},
		{"a panic of its own", "status 2", nil, 1},
		{"a panic of its own", "status 2", tostop, 1},
		{"exit", "status 3", nil, 1},
		{"Fini", "status 3", nil, 1},
		{"EmergencyReset", "status 3", nil, 1},
		{"suspended", "killed", nil, 1},
	} {
		name := c.death
		if c.before != nil {
			name += " under tostop"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := runGuarded(t, c.death, false, c.before, nil)
			if g.how != c.how {
				t.Errorf("the program ended with %q, want %q", g.how, c.how)
			}
			if now := g.termios(t); now != g.found {
				t.Errorf("left the termios %+v, found %+v", now, g.found)
			}
			if on, _ := g.left(); len(on) > 0 {
				t.Errorf("left %v", on)
			}
			if n := strings.Count(g.all(), "\x1b[?1049l"); n != c.exits {
				t.Errorf("left the alternate screen %d times, want %d", n, c.exits)
			}
			if len(g.files) > 0 {
				t.Errorf("left %v in $TMPDIR", g.files)
			}
		})
	}
}

// What the guard writes stays for a terminal that is slow to read: it drops what was to
// be read before it and nothing behind, whether the terminal goes with its session or a
// shell has it next
func TestTheResetIsDroppedByNothing(t *testing.T) {
	for _, leads := range []bool{false, true} {
		master, tty := openPty(t)
		fd := int(tty.Fd())
		tt := &testTerminal{master: master}
		tt.found = tt.termios(t)
		if _, err := term.MakeRaw(fd); err != nil {
			t.Fatal(err)
		}
		tty.WriteString("frame")
		w := &ward{in: fd, out: fd, limit: time.AfterFunc(time.Hour, func() {})}
		w.rec = guardRecord{armed: true, leads: leads, modes: modeMouse, found: tt.found, set: tt.termios(t)}
		w.reset = appendScreenOff(appendModesOff(nil, w.rec.modes))
		w.watch(false)
		tty.WriteString("after")
		got := make([]byte, 4096)
		n, _ := master.Read(got)
		for !bytes.HasSuffix(got[:n], []byte("after")) {
			more, err := master.Read(got[n:])
			if err != nil {
				t.Fatal(err)
			}
			n += more
		}
		if want := string(w.reset) + "after"; !strings.HasSuffix(string(got[:n]), want) || tt.termios(t) != tt.found {
			t.Errorf("leading %v the terminal read %q, want %q last, its termios back %v", leads, got[:n], want, tt.termios(t) == tt.found)
		}
	}
}

// A crash's text is on the main screen once and whole, as text alone: what a panic's
// value holds of control characters is left out, but for line ends and tabs, and none of
// it reaches the terminal another way, as by the runtime's own copy on stderr
func TestACrashsTextIsShownAsTextAlone(t *testing.T) {
	g := runGuarded(t, "a\x1b\x07b\x1b]52;c;aGk=\x07c\x1b]2;d\x1b\\e\tf\ng\u009dh\xffi", false, nil, nil)
	_, main := g.left()
	for i, r := range main {
		if unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t' {
			t.Fatalf("a control character %q at %d of %q", r, i, main)
		}
	}
	want := "panic: ab]52;c;aGk=c]2;d\\e\tf\r\n\tgh\ufffdi\r\n"
	if !strings.HasPrefix(main, want) || !strings.HasSuffix(main, "\r\n") || !strings.Contains(main, "created by") {
		t.Fatalf("showed %q, want it to begin with %q", main, want)
	}
	if all := g.all(); strings.Count(all, "panic: ") != 1 || strings.Contains(all, "\x1b]52;") || strings.Contains(all, "\x1b]2;") {
		t.Fatalf("the terminal was sent %q", all)
	}
}

// Of a text past crashMost that much is shown, and that it was cut said
func TestACrashsTextIsBounded(t *testing.T) {
	g := runGuarded(t, strings.Repeat("0123456789abcde\n", 6000), false, nil, nil)
	_, main := g.left()
	if len(main) > crashMost+40 || len(main) < crashMost-40 || !strings.HasSuffix(main, "\r\n[cut at 16384 bytes]\r\n") {
		t.Fatalf("showed %d bytes, ending %.80q; want %d and that it was cut", len(main), main[max(len(main)-80, 0):], crashMost)
	}
	if g.how != "status 2" {
		t.Errorf("the program ended with %q", g.how)
	}
}

// Whatever a crash's text holds the terminal is sent it as text alone, valid UTF-8
// with no control character but a line's end and a tab, crashMost bytes and a line at
// most
func FuzzACrashsTextIsTextAlone(f *testing.F) {
	for _, s := range []string{"panic: a\x1b]52;c;aGk=\x07b\n\ngoroutine 1 [running]:\n\tmain.go:1\n", "\r\r\n\x9b2J", strings.Repeat("\xff", crashMost), strings.Repeat("€\n", crashMost/4)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		shown := crashShown(text)
		plain := strings.ReplaceAll(shown, "\r\n", "")
		if !utf8.ValidString(shown) || len(shown) > crashMost+40 || strings.ContainsFunc(plain, func(r rune) bool { return unicode.IsControl(r) && r != '\t' }) {
			t.Fatalf("%q is shown as %q", text, shown)
		}
		if shown != "" && !strings.HasSuffix(shown, "\r\n") {
			t.Fatalf("%q ends no line", shown)
		}
	})
}

// A dying program waits for no guard and no terminal: one nobody reads, full of a frame,
// one with its output stopped, one that hung up, and a guard stopped as the program
// crashes, in as many writes as a trace of many goroutines takes. The guard ends by
// guardPatience, with the file it ran from.
func TestADyingProgramWaitsForNothing(t *testing.T) {
	stopped := func(tt *testTerminal) { stopOutput(int(tt.master.Fd())) }
	hangup := func(tt *testTerminal) { tt.hung.Store(true) }
	for _, c := range []struct {
		name, death string
		unread      bool
		drawn       func(tt *testTerminal)
		alone       bool // its guard ends first, and leaves the file it ran from
	}{
		{"nobody reads", "a panic of its own", true, nil, false},
		{"nobody reads, killed", "SIGKILL", true, nil, false},
		{"output stopped", "a panic of its own", false, stopped, false},
		{"hung up", "a panic of its own", false, hangup, false},
		{"guard stopped", "guard stopped", false, nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// A millisecond's wait at each write of the trace would be minutes
			g := runGuarded(t, c.death, c.unread, nil, c.drawn)
			if g.took > 5*time.Second {
				t.Errorf("the program ended after %v", g.took)
			}
			if len(g.files) > 0 && !c.alone {
				t.Errorf("left %v in $TMPDIR", g.files)
			}
		})
	}
}

// guardedPty is a Terminal of this process's own on a pty, its guard asked for as asked
// says, and the terminal, which answers late where that is given
func guardedPty(t *testing.T, asked func(term *termImpl) error, late ...time.Duration) (term *termImpl, tt *testTerminal) {
	t.Helper()
	master, tty := openPty(t)
	t.Setenv("TERM", "xterm")
	fd := int(tty.Fd())
	tt = &testTerminal{master: master, late: cmp.Or(late...)}
	tt.found = tt.termios(t)
	term = newTerm(&unixBackend{in: tty, out: tty, inFd: fd, outFd: fd, wake: [2]int{-1, -1}}, ColorModeTrueColor)
	if err := asked(term); err != nil {
		t.Fatal(err)
	}
	if err := term.Init(); err != nil {
		t.Fatal(err)
	}
	go tt.read()
	t.Cleanup(term.Fini)
	return term, tt
}

// next is the next event but a resize, within two seconds
func nextEvent(t *testing.T, term Terminal) Event {
	t.Helper()
	got := make(chan Event, 1)
	go func() {
		for {
			if ev := term.PollEvent(); ev.Type != EventResize {
				got <- ev
				return
			}
		}
	}()
	select {
	case ev := <-got:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
		return Event{}
	}
}

// A guard outlives what its shell and its terminal send a job: it is there to give the
// terminal back when they end the program
func TestAGuardOutlivesItsJobsSignals(t *testing.T) {
	term, _ := guardedPty(t, func(term *termImpl) error { return Guard(term) })
	keep := &term.backend.(*unixBackend).keep
	if !keep.ensure() {
		t.Fatal("no guard")
	}
	keep.mu.Lock()
	pid := keep.guard.pid
	keep.mu.Unlock()
	for _, sig := range []syscall.Signal{unix.SIGHUP, unix.SIGINT, unix.SIGQUIT, unix.SIGTERM, unix.SIGTSTP, unix.SIGTTIN, unix.SIGTTOU} {
		unix.Kill(pid, sig)
	}
	time.Sleep(50 * time.Millisecond)
	keep.mu.Lock()
	defer keep.mu.Unlock()
	if keep.guard == nil || processEnded(pid) {
		t.Fatal("a signal ended the guard, or stopped it")
	}
}

// A guard that ends first, killed or stopped, is an EventGuardLost that says how, and
// changes nothing else: the program draws on, and may ask for another. One stopped is
// ended, so it never wakes to a terminal it no longer minds.
func TestAGuardThatEndsFirstIsAnEvent(t *testing.T) {
	ownTmp(t)
	term, tt := guardedPty(t, func(term *termImpl) error { return Guard(term) })
	keep := &term.backend.(*unixBackend).keep
	pid := func() int { keep.mu.Lock(); defer keep.mu.Unlock(); return keep.guard.pid }
	for sig, how := range map[syscall.Signal]string{unix.SIGKILL: "killed", unix.SIGSTOP: "stopped"} {
		was := pid()
		unix.Kill(was, sig)
		if ev := nextEvent(t, term); ev.Type != EventGuardLost || ev.Err == nil || !strings.Contains(ev.Err.Error(), how) {
			t.Fatalf("%v: %+v, want an EventGuardLost that says %q", sig, ev, how)
		}
		waitFor(t, "the guard to be gone", func() bool { return processEnded(was) })
		w, h := term.Size()
		term.Flush(slices.Repeat([]Cell{{Rune: rune('α' + int(sig))}}, w*h), w, h)
		waitFor(t, "a frame after it", func() bool { return strings.ContainsRune(tt.all(), rune('α'+int(sig))) })
		if err := Guard(term); err != nil {
			t.Fatal(err)
		}
		if pid() == was {
			t.Fatal("asked again, no other guard")
		}
	}
	last := pid()
	term.Fini()
	waitFor(t, "the guard to end with the terminal finished", func() bool { return processEnded(last) })
	if ev := nextEvent(t, term); ev.Type != EventClosed {
		t.Fatalf("after Fini %+v, want no guard lost", ev)
	}
}

// A guard's command is an absolute path, which no search finds, and runs under the
// guard's name and checks as the program's own binary does, by a path shorter than that
// name too
func TestAGuardsCommandIsAnAbsolutePath(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, short := t.TempDir(), "/tmp/"+strconv.Itoa(os.Getpid())
	t.Setenv("PATH", dir)
	t.Setenv("TERMINAL_TEST_ROLE", "guard")
	for _, command := range []string{"guard", "./guard", ""} {
		if err := Guard(New(), command); err == nil {
			t.Errorf("a guard from %q", command)
		}
	}
	for _, command := range []string{filepath.Join(dir, "guard"), short} {
		if err := os.Symlink(exe, command); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(command)
		term, _ := guardedPty(t, func(term *termImpl) error { return Guard(term, command) })
		keep := &term.backend.(*unixBackend).keep
		ready := keep.ensure()
		time.Sleep(50 * time.Millisecond) // for a run that is no guard to have ended
		keep.mu.Lock()
		if !ready || keep.guard == nil {
			t.Errorf("no guard from %q", command)
		}
		keep.mu.Unlock()
	}
}

// A guard that does not start is one lost, and the program goes on without
func TestAGuardThatDoesNotStartIsAnEvent(t *testing.T) {
	term, _ := guardedPty(t, func(term *termImpl) error { return Guard(term, filepath.Join(t.TempDir(), "none")) })
	if ev := nextEvent(t, term); ev.Type != EventGuardLost || !errors.Is(ev.Err, os.ErrNotExist) {
		t.Fatalf("%+v, want an EventGuardLost for a file that is not there", ev)
	}
}

// A console's keyboard goes raw under a guard that says it is ready. One that does not,
// still starting or another program, has it left as it is.
func TestAKeyboardWaitsForAReadyGuard(t *testing.T) {
	script := filepath.Join(t.TempDir(), "guard")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		command string
		ready   bool
	}{{"", true}, {script, false}} {
		term, _ := guardedPty(t, func(*termImpl) error { return nil })
		keep := &term.backend.(*unixBackend).keep
		keep.command = c.command
		if ready := keep.ensure(); ready != c.ready {
			t.Errorf("a guard run from %q is ready %v, want %v", c.command, ready, c.ready)
		}
	}
}

// A guard started by hand does nothing and ends: with no line that this user's program
// made and spoke on, or on no terminal. Under any other name, the old variable set or
// not, the binary is its program and no guard.
func TestAGuardStartedByHandDoesNothing(t *testing.T) {
	master, tty := openPty(t)
	tt := &testTerminal{master: master}
	tt.found = tt.termios(t)
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	// line is the guard's end of a line whose other end said what, and closed
	line := func(what []byte) *os.File {
		p, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(what) > 0 {
			unix.Write(p[0], what)
		}
		unix.Close(p[0])
		f := os.NewFile(uintptr(p[1]), "line")
		t.Cleanup(func() { f.Close() })
		return f
	}
	record := guardRecord{kind: guardKind, armed: true, modes: modeMouse, found: tt.found}
	record.found.Lflag ^= unix.ECHO
	other := record
	other.kind++
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	for _, c := range []struct {
		what, name string
		files      []*os.File
		status     int
	}{
		{"nothing handed", guardName, nil, 2},
		{"no socket", guardName, []*os.File{null, tty, tty, null, null}, 2},
		{"a pipe", guardName, []*os.File{r, tty, tty, null, null}, 2},
		{"a line that says nothing", guardName, []*os.File{line(nil), tty, tty, null, null}, 2},
		{"a line that says a word", guardName, []*os.File{line([]byte("A")), tty, tty, null, null}, 2},
		{"another guard's record", guardName, []*os.File{line(other.bytes()), tty, tty, null, null}, 2},
		{"no terminal to read", guardName, []*os.File{line(record.bytes()), null, tty, null, null}, 2},
		{"no terminal to draw to", guardName, []*os.File{line(record.bytes()), tty, null, null, null}, 2},
		{"another name", "console-guard", []*os.File{line(record.bytes()), tty, tty, null, null}, 0},
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Args[0] = c.name
		cmd.Env = append(os.Environ(), "LIXENWRAITH_TERMINAL_GUARD=1")
		cmd.ExtraFiles = c.files
		var out bytes.Buffer
		cmd.Stdout = &out
		timer := time.AfterFunc(5*time.Second, func() { cmd.Process.Kill() })
		cmd.Run()
		timer.Stop()
		if got := cmd.ProcessState.ExitCode(); got != c.status {
			t.Errorf("%s: ended with status %d, want %d", c.what, got, c.status)
		}
		if ran := strings.Contains(out.String(), "PASS"); ran != (c.name != guardName) {
			t.Errorf("%s: ran as the program %v: %q", c.what, ran, out.String())
		}
		if now := tt.termios(t); now != tt.found {
			t.Fatalf("%s: the termios changed", c.what)
		}
		if n, _ := unix.Poll([]unix.PollFd{{Fd: int32(master.Fd()), Events: unix.POLLIN}}, 0); n > 0 {
			t.Fatalf("%s: something was written to the terminal", c.what)
		}
	}
}
