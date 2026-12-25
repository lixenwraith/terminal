//go:build linux || freebsd

package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The guard gives a terminal back when its program dies where nothing of the
// program's own runs: SIGKILL, the OOM killer, a panic on a goroutine of its own. It
// is a second process, a binary that links this package run under guardName, which
// init turns aside before main. doc/guard.md has what it holds, checks and leaves.

// guardName is what makes a run of a binary a guard, and nothing else does
const guardName = "terminal-guard"

// The guard's descriptors, past the first three, which are /dev/null
const (
	guardLine  = 3 + iota // its program's records, until the program's end closes
	guardIn               // the terminal its program reads, whose termios it gives back
	guardOut              // and the one it draws to
	guardCrash            // what the Go runtime prints as the program crashes
	guardEarly            // closed as a thread of the program's dies, on Linux ahead of the rest
)

const (
	// guardPatience is the longest the guard waits on a terminal that takes nothing, or
	// a console to open again, its program dead by then: no program waits for its guard
	guardPatience = time.Second

	// crashMost bounds what is shown of a crash's text, in bytes
	crashMost = 16 << 10
)

// guardRecord is what the guard has to undo, handed over whole at each change
type guardRecord struct {
	kind     uint32       // guardKind
	armed    bool         // the terminal is the program's
	leads    bool         // and goes with it, as it leads the terminal's session
	keyboard int32        // the mode a console's keyboard goes back to, 0 while it is not raw
	modes    modeSet      // the modes set, or about to be
	found    unix.Termios // the termios Init found
	set      unix.Termios // the termios the program set, zero until it has
}

// guardKind is a record of this layout, which a guard of another refuses
const guardKind = 'G'<<24 | 1<<16 | uint32(unsafe.Sizeof(guardRecord{}))

// bytes is r as it crosses, the same layout on both ends
func (r *guardRecord) bytes() []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(r)), unsafe.Sizeof(*r))
}

// keeper is the program's side: what its terminal needs undone, known whether or not
// a guard is there, and the guard that is
type keeper struct {
	in, out int
	command string      // the program the guard is run from, "" for this one's binary
	wanted  bool        // Guard asked for one
	lost    func(error) // called as a guard ends before its program let it go

	mu     sync.Mutex
	rec    guardRecord
	guard  *guard
	stderr int // the program's own, while /dev/null stands in for it, 0 for none
}

// guard is a guard that runs, as its program holds it
type guard struct {
	pid   int
	line  int
	crash *os.File
	letGo func() // closes the early line
}

// kept is the keeper of the terminal the program has, for EmergencyReset
var kept atomic.Pointer[keeper]

// guardFile is the file made for the program's guards to run from, nil with none, as only
// FreeBSD makes one (runOwnBinary). The next runs from it where one is lost. The guard, told
// of it as its argument, takes it away as its program or the terminal ends, and the program
// where it has no guard by then.
var guardFile atomic.Pointer[string]

func dropGuardFile() {
	if own := guardFile.Swap(nil); own != nil {
		dropFile(*own)
	}
}

// dropFile removes a file made for a guard, "" for none, and the directory made for it
func dropFile(own string) {
	if own != "" {
		os.Remove(own)
		os.Remove(filepath.Dir(own))
	}
}

// open notes the terminal and the termios found, ahead of the program setting its
// own, and starts the guard asked for: one that does not start is one lost
func (k *keeper) open(in, out int, found *unix.Termios) {
	k.mu.Lock()
	k.in, k.out = in, out
	k.rec = guardRecord{kind: guardKind, armed: true, found: *found}
	var err error
	if k.wanted {
		err = k.startLocked()
	}
	k.mu.Unlock()
	kept.Store(k)
	if err != nil {
		go k.lose(err) // the caller may hold what lost takes
	}
}

// lose tells of a guard lost
func (k *keeper) lose(why error) {
	if k.lost != nil {
		k.lost(why)
	}
}

// want asks for a guard run from command, started now where the terminal is the
// program's already and by open where it is not yet
func (k *keeper) want(command string) error {
	if inLibrary() && command == "" {
		return errors.New("terminal: a library's guard is a command, which it was given none of")
	}
	if unix.Getuid() != unix.Geteuid() || unix.Getgid() != unix.Getegid() {
		return errors.New("terminal: no guard for a program with another user's rights")
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.wanted, k.command = true, command
	if !k.rec.armed {
		return nil
	}
	return k.startLocked()
}

// ensure is whether a guard is there and ready, one started for a console's keyboard
// where the program asked for none. A program leading its session takes the console from
// a guard still starting, which would never learn what it was given.
func (k *keeper) ensure() bool {
	k.mu.Lock()
	if k.guard == nil && (!k.rec.armed || inLibrary() && k.command == "" || k.startLocked() != nil) {
		k.mu.Unlock()
		return false
	}
	line, err := unix.FcntlInt(uintptr(k.guard.line), unix.F_DUPFD_CLOEXEC, 3)
	k.mu.Unlock()
	if err != nil {
		return false
	}
	defer unix.Close(line)
	// It says so by closing its line one way
	said := []unix.PollFd{{Fd: int32(line), Events: unix.POLLIN}}
	for by := time.Now().Add(guardPatience); time.Now().Before(by); {
		if n, _ := unix.Poll(said, int(guardPatience/time.Millisecond)); n > 0 {
			return said[0].Revents&unix.POLLIN != 0
		}
	}
	return false
}

// note changes the record and tells the guard, and is whether one was told
func (k *keeper) note(change func(r *guardRecord)) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	was := k.rec
	if change(&k.rec); k.guard == nil {
		return false
	}
	return k.rec == was || k.guard.tell(&k.rec) == nil
}

// setMode notes the termios the program set, which alone the guard replaces: a
// terminal that has another by then is a shell's
func (k *keeper) setMode() {
	if set, err := unix.IoctlGetTermios(k.in, tcgets); err == nil {
		k.note(func(r *guardRecord) { r.set = *set })
	}
}

// noteModes notes the modes the terminal has, or is about to
func (k *keeper) noteModes(m modeSet) { k.note(func(r *guardRecord) { r.modes = m }) }

// noteKeyboard notes the mode a console's keyboard goes back to, 0 for one that has,
// and is whether a guard was told: a keyboard goes raw under none
func (k *keeper) noteKeyboard(mode int) bool {
	return k.note(func(r *guardRecord) { r.keyboard = int32(mode) })
}

// arm says whether the terminal is the program's, around a suspend: given back, it
// has nothing to undo
func (k *keeper) arm(on bool) {
	k.note(func(r *guardRecord) {
		if r.armed = on; !on {
			r.modes = 0
		}
		k.muteLocked(on && k.guard != nil)
	})
}

// close lets the guard go, which ends with nothing to undo
func (k *keeper) close() {
	kept.CompareAndSwap(k, nil)
	k.arm(false)
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.guard == nil {
		dropGuardFile()
		return
	}
	k.guard.cut()
	k.guard = nil
	guardFile.Store(nil) // the guard's to take away
}

// muteLocked has the program's stderr go nowhere where it is the terminal, or puts it
// back unless the program put another there. The runtime prints a crash to it raw, and
// ahead of the guard: a panic's value would reach the terminal, and on one that nobody
// reads the program would never end. Caller MUST hold mu.
func (k *keeper) muteLocked(on bool) {
	switch {
	case on && k.stderr == 0 && !inLibrary() && sameTerminal(2, k.out):
		null, err := unix.Open(os.DevNull, unix.O_WRONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			return
		}
		defer unix.Close(null)
		if own, err := unix.FcntlInt(2, unix.F_DUPFD_CLOEXEC, 3); err == nil {
			if k.stderr = own; unix.Dup3(null, 2, 0) != nil {
				unix.Close(own)
				k.stderr = 0
			}
		}
	case !on && k.stderr != 0:
		var st, null unix.Stat_t
		if unix.Fstat(2, &st) == nil && unix.Stat(os.DevNull, &null) == nil && st.Rdev == null.Rdev {
			unix.Dup3(k.stderr, 2, 0)
		}
		unix.Close(k.stderr)
		k.stderr = 0
	}
}

// sameTerminal is whether a and b are one: one device, or the controlling terminal
// under both its names
func sameTerminal(a, b int) bool {
	var sa, sb unix.Stat_t
	if !isTTY(a) || unix.Fstat(a, &sa) != nil || unix.Fstat(b, &sb) != nil {
		return false
	}
	as, aerr := unix.IoctlGetInt(a, unix.TIOCGSID)
	bs, berr := unix.IoctlGetInt(b, unix.TIOCGSID)
	return sa.Rdev == sb.Rdev || aerr == nil && berr == nil && as == bs
}

// restoreStderr gives the program its stderr back, for what it says once EmergencyReset
// has reset the terminal
func restoreStderr() {
	if k := kept.Load(); k != nil {
		k.mu.Lock()
		k.muteLocked(false)
		k.mu.Unlock()
	}
}

// disarmGuard has the guard undo nothing, EmergencyReset having undone it all. It
// takes no lock the program may hold but the keeper's own, which none keeps for long.
func disarmGuard() {
	if k := kept.Swap(nil); k != nil {
		k.note(func(r *guardRecord) { r.armed, r.keyboard = false, 0 })
	}
}

// tell sends the guard r, waiting for nothing: a guard that has read none of what a
// line holds is no guard. FreeBSD keeps one record from the next by MSG_EOR alone.
func (g *guard) tell(r *guardRecord) error {
	return unix.Send(g.line, r.bytes(), unix.MSG_DONTWAIT|unix.MSG_NOSIGNAL|unix.MSG_EOR)
}

// cut ends the lines to the guard, but for the runtime's own copy of the crash line
func (g *guard) cut() {
	g.crash.Close()
	unix.Close(g.line)
	g.letGo()
}

// startLocked starts the guard and watches it. The record is in its line before it
// runs, so a program that dies the next moment is guarded. Caller MUST hold mu.
func (k *keeper) startLocked() (err error) {
	if k.guard != nil {
		return nil
	}
	var ends []int // the descriptors to close on a failure, and the guard's own always
	defer func() {
		for _, fd := range ends {
			unix.Close(fd)
		}
	}()
	pair := func(kind int) (p [2]int) {
		if err == nil {
			if p, err = unix.Socketpair(unix.AF_UNIX, kind|unix.SOCK_CLOEXEC, 0); err == nil {
				ends = append(ends, p[0], p[1])
			}
		}
		return p
	}
	line, early := pair(unix.SOCK_SEQPACKET), pair(unix.SOCK_STREAM)
	var crash [2]int
	if err == nil {
		if err = unix.Pipe2(crash[:], unix.O_CLOEXEC); err == nil {
			ends = append(ends, crash[0], crash[1])
		}
	}
	if err != nil {
		return fmt.Errorf("terminal: the guard's lines: %w", err)
	}
	null, err := unix.Open("/dev/null", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("terminal: the guard's /dev/null: %w", err)
	}
	ends = append(ends, null)
	closeOnFork(line[0])
	// A group of its own, so a kill of the program's job leaves it to restore. A program
	// that leads its terminal's session takes a console with it as it dies, the kernel
	// hanging the console up: its guard leads a session too, to take that up again.
	sid, err := unix.IoctlGetInt(k.in, unix.TIOCGSID)
	k.rec.leads = err == nil && sid == os.Getpid()
	sys := &syscall.SysProcAttr{Setpgid: !k.rec.leads, Setsid: k.rec.leads}
	g := &guard{line: line[0]}
	if err := g.tell(&k.rec); err != nil {
		return fmt.Errorf("terminal: the guard's first record: %w", err)
	}
	attr := &syscall.ProcAttr{Dir: "/", Env: os.Environ(), Sys: sys, Files: []uintptr{
		uintptr(null), uintptr(null), uintptr(null),
		uintptr(line[1]), uintptr(k.in), uintptr(k.out), uintptr(crash[0]), uintptr(early[1]),
	}}
	run := func(exe string) (err error) {
		argv := []string{guardName}
		if own := guardFile.Load(); own != nil && *own == exe {
			argv = append(argv, exe)
		}
		// On FreeBSD Go hands a process its path for a name longer than that, and the run would
		// be the program's: slashes ahead of the path, which change nothing, make it as long
		exe = strings.Repeat("/", max(len(guardName)-len(exe), 0)) + exe
		g.pid, err = syscall.ForkExec(exe, argv, attr)
		return err
	}
	if k.command != "" {
		err = run(k.command)
	} else {
		err = runOwnBinary(run)
	}
	if err != nil {
		return fmt.Errorf("terminal: the guard did not start: %w", err)
	}
	ends = []int{line[1], crash[0], early[1], null}
	g.letGo = holdEarly(early[0])
	g.crash = os.NewFile(uintptr(crash[1]), "crash")
	debug.SetCrashOutput(g.crash, debug.CrashOptions{}) // the last to ask has it, the program too
	// The runtime prints a crash in as many writes as it has words. None waits for a
	// guard that does not read: what a full pipe has no room for is past crashMost.
	unix.SetNonblock(crash[1], true)
	k.guard = g
	k.muteLocked(k.rec.armed)
	go k.watch(g)
	return nil
}

// watch waits for the guard to end, or be stopped: one stopped restores nothing, so it
// is cut off and ended. Either is a guard lost unless the program had let it go.
func (k *keeper) watch(g *guard) {
	var ws unix.WaitStatus
	wait := func(options int) error {
		for {
			if _, err := unix.Wait4(g.pid, &ws, options, nil); err != unix.EINTR {
				return err
			}
		}
	}
	err := wait(unix.WUNTRACED)
	k.mu.Lock()
	lost := k.guard == g
	if lost {
		k.guard = nil
		k.muteLocked(false)
		g.cut()
	}
	k.mu.Unlock()
	why := "ended"
	switch {
	case err != nil: // reaped by the program, or never its child to wait for
	case ws.Exited():
		why = fmt.Sprintf("ended with status %d", ws.ExitStatus())
	case ws.Signaled():
		why = "ended: " + ws.Signal().String()
	default: // where BSD's Stopped is not for a SIGSTOP
		why = "was stopped"
		unix.Kill(g.pid, unix.SIGKILL)
		wait(0)
	}
	if lost {
		k.lose(errors.New("terminal: the guard " + why))
	}
}

func init() {
	if len(os.Args) > 0 && os.Args[0] == guardName && !inLibrary() {
		nameGuard()
		// An init's goroutine is held to the main thread, which costs it a turn through
		// two others whenever the scheduler takes the processor from it
		go func() { os.Exit(runGuard()) }()
		select {}
	}
}

// inLibrary is whether the package is built into a C shared library or archive,
// whose binary is the program that loaded it: run again, it starts that program
// and never a guard
func inLibrary() bool {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, s := range bi.Settings {
		if s.Key == "-buildmode" {
			return s.Value == "c-shared" || s.Value == "c-archive"
		}
	}
	return false
}

// runGuard is the guard's run, and its exit status: 2, having touched nothing, where
// it was not started as a program starts one
func runGuard() int {
	signal.Ignore(unix.SIGHUP, unix.SIGINT, unix.SIGQUIT, unix.SIGTERM, unix.SIGTSTP, unix.SIGTTIN, unix.SIGTTOU, unix.SIGPIPE)
	debug.SetGCPercent(-1) // its few allocations are not worth the wakeups
	if raisedRights() || !ownSocket(guardLine) {
		return 2
	}
	unix.SetNonblock(guardLine, true)
	w := &ward{}
	more := w.records()
	if w.rec.kind != guardKind {
		return 2
	}
	if len(os.Args) > 1 {
		w.own = os.Args[1]
	}
	if !isTTY(guardIn) || !isTTY(guardOut) {
		dropFile(w.own) // no guard has anything to do on a terminal that is gone
		return 2
	}
	unix.SetNonblock(guardCrash, true)
	w.rehearse()
	w.in, w.out, w.console = guardIn, guardOut, consoleDevice(guardIn)
	unix.Fstat(guardIn, &w.device)         // while it can be asked: not once FreeBSD revoked it
	unix.Shutdown(guardLine, unix.SHUT_WR) // ready
	runSoon()
	w.watch(more)
	return 0
}

// isTTY is whether fd is a terminal, one hung up too: a console its program led the
// session of is by the time it can be opened again
func isTTY(fd int) bool {
	_, err := unix.IoctlGetTermios(fd, tcgets)
	return err == nil || err == unix.EIO
}

// ward is the guard's side: its program's last record, the terminal, and what the
// program printed as it crashed
type ward struct {
	rec     guardRecord
	in, out int
	console string                    // the name of a kernel console, "" for another terminal
	device  unix.Stat_t               // and the device it is
	reset   []byte                    // what turns off the modes of rec and gives back the screen, made as it came
	ours    bool                      // the terminal is as the program left it: no shell has it yet
	shown   bool                      // the main screen is given back
	text    []byte                    // what the program printed as it crashed, past crashMost by a byte at most
	own     string                    // the file made for this guard to run from, "" for none, removed last
	limit   *time.Timer               // ends the guard
	died    atomic.Pointer[time.Time] // when its program did, nil before
	buf     [4096]byte                // what a read took
}

// A shell is told of its program's death a fraction of a millisecond after the guard
// is. The way from there to the shell's screen is calls that wait for nothing, made
// without telling Go's scheduler, which might run something else at each; and it was
// gone once before, by rehearse.

// rehearse plays the end on /dev/null, for its code, stack and timer to be there when
// it comes
func (w *ward) rehearse() {
	w.limit = time.AfterFunc(guardPatience, w.late)
	w.limit.Stop()
	if null, err := unix.Open(os.DevNull, unix.O_RDWR|unix.O_CLOEXEC, 0); err == nil {
		w.in, w.out = null, null
		w.giveBack()
		w.leave()
		unix.Close(null)
	}
	w.shown = false
	w.died.Store(nil)
}

// late ends the guard where its program has been dead for guardPatience, and else looks
// again when it will have been
func (w *ward) late() {
	left := guardPatience
	if died := w.died.Load(); died != nil {
		left -= time.Since(*died)
	}
	if left <= 0 {
		dropFile(w.own)
		os.Exit(1)
	}
	w.limit.Reset(left)
}

// readNow is n bytes of what fd has into b, 0 at its end, and EAGAIN for nothing yet
func readNow(fd int, b []byte) (n int, err error) {
	for {
		r, _, e := unix.RawSyscall(unix.SYS_READ, uintptr(fd), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
		if e == 0 {
			return int(r), nil
		} else if e != unix.EINTR {
			return 0, e
		}
	}
}

// writeNow is unix.Write for a terminal known to take b
func writeNow(fd int, b []byte) (n int, err error) {
	r, _, e := unix.RawSyscall(unix.SYS_WRITE, uintptr(fd), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	if e != 0 {
		return 0, e
	}
	return int(r), nil
}

// records takes what the program has said, and is whether it may say more: not once
// its end has closed
func (w *ward) records() bool {
	for {
		n, err := readNow(guardLine, w.buf[:])
		if err != nil || n == 0 {
			return err == unix.EAGAIN
		}
		w.rec = guardRecord{}
		copy(w.rec.bytes(), w.buf[:n])
		w.reset = appendScreenOff(appendModesOff(slices.Clone(st), w.rec.modes))
	}
}

// watch waits for the program to die and gives the terminal back. A crash's first byte
// tells of it while the program prints the rest, and what cannot wait is given back then:
// a shell takes for its own the termios it finds as a program ends by status, and a
// terminal that goes with its session is soon nobody's to write.
func (w *ward) watch(more bool) {
	lines := []unix.PollFd{{Fd: guardLine, Events: unix.POLLIN}, {Fd: guardCrash, Events: unix.POLLIN}, {Fd: guardEarly, Events: unix.POLLIN}}
	first := func() {
		if w.rec.armed && w.rec.leads {
			w.shown = w.put(w.reset)
		}
		w.giveBack()
	}
	crashed := false
	for more {
		if _, err := unix.Poll(lines, -1); err != nil && err != unix.EINTR {
			return
		}
		more = w.records() && lines[2].Revents == 0
		if !crashed && lines[1].Revents&unix.POLLIN != 0 {
			crashed = true
			first()
			w.limit.Reset(guardPatience)
		}
		if more && lines[1].Revents != 0 && !w.read() {
			lines[1].Fd = -1
		}
	}
	if !crashed {
		first()
	} else {
		w.ours = w.ours && w.set(&w.rec.found)
	}
	if lines[1].Revents != 0 {
		w.read()
	}
	if w.rec.armed {
		w.leave()
	}
	dropFile(w.own)
}

// read takes the crash's text, as far as it is shown, and is whether more may come
func (w *ward) read() bool {
	for {
		n, err := readNow(guardCrash, w.buf[:])
		if err != nil || n == 0 {
			return err == unix.EAGAIN
		}
		w.text = append(w.text, w.buf[:min(n, crashMost+1-len(w.text))]...)
	}
}

// giveBack gives back the termios, first of all as a shell is soonest to take it for
// its own, and only where it is still as the program set it; then a console's keyboard
func (w *ward) giveBack() {
	if !w.rec.armed {
		return
	}
	if w.ours = w.rec.set == (unix.Termios{}) || w.set(&w.rec.set); w.ours {
		ioctlNow(w.in, tcsets, unsafe.Pointer(&w.rec.found))
	}
	if w.rec.keyboard != 0 && switchKeyboard(w.in, int(w.rec.keyboard)) == nil {
		w.rec.keyboard = 0
	}
}

// set is whether the terminal's termios is t
func (w *ward) set(t *unix.Termios) bool {
	var now unix.Termios
	return ioctlNow(w.in, tcgets, unsafe.Pointer(&now)) == nil && now == *t
}

// leave turns the modes off and gives back the screen, unless that is done, and a crash's
// text on it. What the terminal has yet to read goes first: a frame the program was
// writing as it died, and answers a shell would read. A console that took neither is
// taken up again.
func (w *ward) leave() {
	now := time.Now()
	w.died.Store(&now)
	b := []byte(crashShown(string(w.text)))
	if !w.shown {
		if w.ours && !w.rec.leads {
			w.empty()
		}
		b = append(w.reset, b...)
	}
	w.shown = w.put(b) || w.shown
	if w.console != "" && (w.rec.keyboard != 0 || !w.shown) {
		w.takeUp(!w.shown)
	}
}

// takeUp opens a kernel console again that the kernel hung up as its program died
// leading its session, the same device and no other, and gives back its keyboard and,
// where it was not to be written, its screen
func (w *ward) takeUp(screen bool) {
	for by := time.Now().Add(guardPatience); time.Now().Before(by); time.Sleep(10 * time.Millisecond) {
		fd, err := unix.Open(w.console, unix.O_RDWR|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		var now unix.Stat_t
		ok := unix.Fstat(fd, &now) == nil && now.Rdev == w.device.Rdev && now.Mode&unix.S_IFMT == unix.S_IFCHR
		if ok = ok && (w.rec.keyboard == 0 || switchKeyboard(fd, int(w.rec.keyboard)) == nil); ok {
			if screen {
				unix.Write(fd, w.reset)
			}
			letGoOf(fd)
		}
		unix.Close(fd)
		if ok {
			return
		}
	}
}

// empty drops what the terminal has yet to read or be read, and starts its output again
// where that was stopped: a write that waits on either goes on
func (w *ward) empty() {
	dropInput(w.in)
	dropOutput(w.out)
	startOutput(w.out)
}

// put writes b to the terminal and is whether it took it: at once where one just
// emptied takes the little a reset is, no program writing any more, or one that goes
// with its session ends the wait, and else within guardPatience, past which the guard
// ends. A terminal a shell has by now is left to it.
func (w *ward) put(b []byte) bool {
	write := writeNow
	if !w.rec.leads && (len(b) > 256 || !w.ready()) {
		w.limit.Reset(guardPatience)
		write = unix.Write
	}
	for w.ours && !w.rec.leads && !w.ready() {
		w.empty()
		time.Sleep(time.Millisecond)
	}
	for len(b) > 0 {
		n, err := write(w.out, b)
		if err != nil && err != unix.EINTR && err != unix.EAGAIN {
			return false
		}
		b = b[max(n, 0):]
	}
	return true
}

// ready is whether the terminal takes output
func (w *ward) ready() bool {
	out := unix.PollFd{Fd: int32(w.out), Events: unix.POLLOUT}
	return pollNow(&out) && out.Revents != 0
}

// crashShown is a crash's text as a terminal is sent it: text alone, as a title is,
// but for its line ends and tabs, since a panic's value may hold what another program
// wrote; crashMost bytes at most, and a line that says so where that cut it
func crashShown(text string) string {
	if text == "" {
		return ""
	}
	shown := strings.ReplaceAll(textAlone(text, "\n\t"), "\n", "\r\n")
	cut := len(text) > crashMost || len(shown) > crashMost
	if len(shown) > crashMost {
		n := crashMost
		for !utf8.RuneStart(shown[n]) {
			n--
		}
		shown = shown[:n]
	}
	shown = strings.TrimRight(shown, "\r\n")
	if cut {
		shown = fmt.Sprintf("%s\r\n[cut at %d bytes]", shown, crashMost)
	}
	return shown + "\r\n"
}
