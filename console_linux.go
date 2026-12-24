//go:build linux

package terminal

import (
	"math"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The Linux console's ioctls (linux/kd.h, linux/vt.h, linux/tiocl.h), which
// golang.org/x/sys/unix does not define
const (
	kdGetKeyboardMode  = 0x4B44 // KDGKBMODE
	kdSetKeyboardMode  = 0x4B45 // KDSKBMODE
	kdGetKeymapEntry   = 0x4B46 // KDGKBENT
	kdGetFunctionKey   = 0x4B48 // KDGKBSENT
	kdGetAccents       = 0x4BFA // KDGKBDIACRUC
	kdGetMetaMode      = 0x4B62 // KDGKBMETA
	kdGetLockFlags     = 0x4B64 // KDGKBLED
	kdSetLockFlags     = 0x4B65 // KDSKBLED
	vtGetState         = 0x5603 // VT_GETSTATE
	vtActivate         = 0x5606 // VT_ACTIVATE
	tioclGetShiftState = 6      // TIOCLINUX subcode: the modifiers down
	ttyMajor           = 4      // the consoles' device major, minors 1 to 63
)

// Keyboard modes, and the meta mode that types Meta keys as ESC prefixes
const (
	kXlate     = 0x01 // K_XLATE
	kMediumRaw = 0x02 // K_MEDIUMRAW
	kUnicode   = 0x03 // K_UNICODE
	kEscPrefix = 0x04 // K_ESCPREFIX
)

type kbEntry struct {
	table, index uint8
	value        uint16
}

type kbSEntry struct {
	fn  uint8
	str [512]byte
}

type kbDiacrsUC struct {
	count   uint32
	entries [256]struct{ diacr, base, result uint32 }
}

type vtStat struct {
	active, signal, state uint16
}

// linuxConsole is the Linux console the game runs on, its keyboard switched
// to K_MEDIUMRAW while releases come from it
type linuxConsole struct {
	fd   int
	vt   int     // the console's number, from 1
	keep *keeper // the guard, without which the keyboard stays as it is

	mu      sync.Mutex
	mode    int // the keyboard mode prepare found, which cooked restores
	isRaw   bool
	km      linuxKeymap
	kb      linuxKeys
	defLock uint8 // the default lock flags, beside the flags in KDGKBLED's answer
	dec     mediumRaw
	away    bool // another console had the keyboard when last asked
}

// openConsole is the console tty is, nil unless it is one: a Linux virtual
// console, not a pty, a serial line or /dev/console
func openConsole(tty *os.File, keep *keeper) keyConsole {
	fd := int(tty.Fd())
	vt := consoleNumber(fd)
	if vt == 0 {
		return nil
	}
	if _, err := unix.IoctlGetInt(fd, kdGetKeyboardMode); err != nil {
		return nil
	}
	c := &linuxConsole{fd: fd, vt: vt, keep: keep}
	c.kb.km = &c.km
	return c
}

// consoleNumber is the number of the virtual console fd is on, 0 for none
func consoleNumber(fd int) int {
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || unix.Major(st.Rdev) != ttyMajor || unix.Minor(st.Rdev) > 63 {
		return 0
	}
	return int(unix.Minor(st.Rdev))
}

// prepare reads the keymap, sees to a guard and lets output a Scroll Lock
// stopped go on; a keyboard some other program has raw is left alone
func (c *linuxConsole) prepare() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isRaw {
		return true
	}
	mode, err := unix.IoctlGetInt(c.fd, kdGetKeyboardMode)
	if err != nil || mode != kXlate && mode != kUnicode || !c.readKeymap() || !c.keep.ensure() {
		return false
	}
	c.mode = mode
	unix.IoctlSetInt(c.fd, unix.TCXONC, unix.TCOON)
	return true
}

// readKeymap reads the kernel's keymap: each map's entries, the function key
// strings, the accent table and the meta mode. Entries are read cooked, while
// KDGKBENT still answers Unicode ones.
func (c *linuxConsole) readKeymap() bool {
	km := &c.km
	for table := range km.maps {
		e := kbEntry{table: uint8(table)}
		if ioctlPtr(c.fd, kdGetKeymapEntry, unsafe.Pointer(&e)) != nil {
			return false
		}
		if e.value == kNoSuchMap {
			km.maps[table] = nil
			continue
		}
		m := km.maps[table]
		if m == nil {
			m = new([nrKeys]uint16)
			km.maps[table] = m
		}
		m[0] = e.value ^ 0xf000
		for i := 1; i < nrKeys; i++ {
			e.index = uint8(i)
			if ioctlPtr(c.fd, kdGetKeymapEntry, unsafe.Pointer(&e)) != nil {
				return false
			}
			m[i] = e.value ^ 0xf000
		}
	}
	var s kbSEntry
	for fn := range km.funcs {
		s.fn, km.funcs[fn] = uint8(fn), ""
		if ioctlPtr(c.fd, kdGetFunctionKey, unsafe.Pointer(&s)) == nil {
			if n := strings.IndexByte(string(s.str[:]), 0); n >= 0 {
				km.funcs[fn] = string(s.str[:n])
			}
		}
	}
	var acc kbDiacrsUC
	km.accents = km.accents[:0]
	if ioctlPtr(c.fd, kdGetAccents, unsafe.Pointer(&acc)) == nil {
		for _, a := range acc.entries[:min(int(acc.count), len(acc.entries))] {
			km.accents = append(km.accents, linuxAccent{rune(a.diacr), rune(a.base), rune(a.result)})
		}
	}
	meta, err := unix.IoctlGetInt(c.fd, kdGetMetaMode)
	km.escMeta = err != nil || meta == kEscPrefix
	km.csiMods = linuxAtLeast(7, 1)
	return true
}

// linuxAtLeast is whether the running kernel is major.minor or later
func linuxAtLeast(major, minor int) bool {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return false
	}
	release := unix.ByteSliceToString(u.Release[:])
	parts := strings.SplitN(release, ".", 3)
	if len(parts) < 2 {
		return false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(strings.TrimRightFunc(parts[1], func(r rune) bool { return r < '0' || r > '9' }))
	if err1 != nil || err2 != nil {
		return false
	}
	return maj > major || maj == major && min >= minor
}

// state reads the modifiers down and the lock flags translation starts from
func (c *linuxConsole) state() (shift, lock uint8) {
	arg := [1]byte{tioclGetShiftState}
	if ioctlPtr(c.fd, unix.TIOCLINUX, unsafe.Pointer(&arg[0])) == nil {
		shift = arg[0]
	}
	if flags, err := unix.IoctlGetInt(c.fd, kdGetLockFlags); err == nil {
		lock, c.defLock = uint8(flags&0x07), uint8(flags>>4&0x07)
	}
	return shift, lock
}

// raw tells the guard and switches the keyboard to K_MEDIUMRAW, which the
// kernel allows on the caller's controlling tty
func (c *linuxConsole) raw() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isRaw {
		return true
	}
	if !c.keep.noteKeyboard(c.mode) {
		return false
	}
	shift, lock := c.state()
	if unix.IoctlSetInt(c.fd, kdSetKeyboardMode, kMediumRaw) != nil {
		c.keep.noteKeyboard(0)
		return false
	}
	c.kb.seed(shift, lock)
	c.dec, c.away, c.isRaw = mediumRaw{}, false, true
	rawConsoleKeys.Store(&consoleRestore{fd: c.fd, mode: c.mode})
	return true
}

// cooked switches the keyboard back
func (c *linuxConsole) cooked() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cookedLocked()
}

// cookedLocked switches the keyboard back; one that refuses is left to the guard.
// Caller MUST hold mu.
func (c *linuxConsole) cookedLocked() {
	if !c.isRaw {
		return
	}
	c.isRaw = false
	rawConsoleKeys.Store(nil)
	if unix.IoctlSetInt(c.fd, kdSetKeyboardMode, c.mode) == nil {
		c.keep.noteKeyboard(0)
	}
}

// keys decodes raw keycodes and translates each key
func (c *linuxConsole) keys(data []byte, key func(code uint32, action KeyAction, typed []byte, named Event)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.isRaw {
		return
	}
	c.dec.decode(data, func(code int, down bool) {
		if code >= nrKeys {
			return // no keymap maps it
		}
		action := KeyRelease
		if down {
			action = KeyPress
			if c.kb.isDown(code) {
				action = KeyRepeat
			}
		}
		typed, act := c.kb.key(code, down, action == KeyRepeat)
		c.act(act)
		key(uint32(code), action, typed, c.kb.named(code))
	})
}

// act does what a key asks of the console. Caller MUST hold mu.
func (c *linuxConsole) act(a consoleAct) {
	if a.leds {
		unix.IoctlSetInt(c.fd, kdSetLockFlags, int(c.kb.leds)|int(c.defLock)<<4)
	}
	if a.start {
		unix.IoctlSetInt(c.fd, unix.TCXONC, unix.TCOON)
	}
	if a.vt != 0 {
		c.switchTo(a.vt)
	}
}

// switchTo switches to console vt, or the one before or after this one in
// use, as the kernel does for a key cooked: only to a console in use, which
// VT_GETSTATE tells of the first 15
func (c *linuxConsole) switchTo(vt int) {
	var st vtStat
	if ioctlPtr(c.fd, vtGetState, unsafe.Pointer(&st)) != nil {
		return
	}
	cur, inUse := int(st.active), func(n int) bool { return n > 15 || st.state&(1<<n) != 0 }
	if vt < 0 && cur >= 1 && cur <= 15 {
		step := 1
		if vt == vtPrev {
			step = -1
		}
		vt = 0
		for n := (cur+step+14)%15 + 1; n != cur; n = (n+step+14)%15 + 1 {
			if inUse(n) {
				vt = n
				break
			}
		}
	}
	if vt > 0 && vt != cur && inUse(vt) {
		unix.IoctlSetInt(c.fd, vtActivate, vt)
	}
}

// front is whether this console is on screen; back on it, translation starts
// again from the console's state, its modifiers having moved elsewhere
func (c *linuxConsole) front() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	var st vtStat
	if !c.isRaw || ioctlPtr(c.fd, vtGetState, unsafe.Pointer(&st)) != nil {
		return true
	}
	front := int(st.active) == c.vt
	if front && c.away {
		c.kb.seed(c.state())
		c.dec = mediumRaw{}
	}
	c.away = !front
	return front
}

// close switches the keyboard back
func (c *linuxConsole) close() { c.cooked() }

// runOwnBinary runs the program's binary as the guard: the running one, even
// replaced or deleted since
func runOwnBinary(run func(exe string) error) error { return run("/proc/self/exe") }

// nameGuard names the guard's process as its argument does, on the main thread, whose
// name is the process's
func nameGuard() {
	name := append([]byte(guardName), 0)
	unix.Prctl(unix.PR_SET_NAME, uintptr(unsafe.Pointer(&name[0])), 0, 0, 0)
}

// runSoon has the kernel run this thread soon after it wakes, ahead of the many threads
// of its program's dying as it does
func runSoon() {
	if attr, err := unix.SchedGetAttr(0, 0); err == nil {
		attr.Runtime = 100_000 // a slice in nanoseconds, from Linux 6.12
		unix.SchedSetAttr(0, attr, 0)
	}
}

// raisedRights is whether this process has rights its starter had not
func raisedRights() bool {
	const atSecure = 23 // AT_SECURE: set by an exec that raised any
	aux, _ := unix.Auxv()
	for _, a := range aux {
		if a[0] == atSecure && a[1] != 0 {
			return true
		}
	}
	return unix.Getuid() != unix.Geteuid() || unix.Getgid() != unix.Getegid()
}

// ownSocket is whether fd is a Unix socket whose other end this user made
func ownSocket(fd int) bool {
	peer, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	return err == nil && int(peer.Uid) == unix.Geteuid()
}

// closeOnFork has nothing to do here: a child forked off keeps the line open and not
// the early one
func closeOnFork(int) {}

// holdEarly keeps fd in a descriptor table of one thread's own, which closes as that
// thread dies, and is what lets go of it. The one a program's threads share closes
// with the last of them, its memory gone by then: too late for a guard to come before
// the shell, which is told next. Where the system has none, that one keeps it.
func holdEarly(fd int) (letGo func()) {
	keep := append(slices.Clone(pollers()), fd)
	if slices.Sort(keep); len(keep) == 1 {
		return func() { unix.Close(fd) }
	}
	held, done := make(chan bool), make(chan struct{})
	offMainThread(func() {
		var all unix.Sigset_t
		for i := range all.Val {
			all.Val[i]-- // every signal
		}
		unix.PthreadSigmask(unix.SIG_BLOCK, &all, nil) // they are the other threads' to take
		err := unix.CloseRange(uint(keep[len(keep)-1])+1, math.MaxUint32, unix.CLOSE_RANGE_UNSHARE)
		from := uint(0)
		for _, n := range keep {
			if err == nil && uint(n) > from {
				err = unix.CloseRange(from, uint(n)-1, 0)
			}
			from = uint(n) + 1
		}
		if held <- err == nil; err == nil {
			<-done
		}
	})
	if <-held {
		unix.Close(fd)
		return func() { close(done) }
	}
	return func() { unix.Close(fd) }
}

// pollers is the descriptors that table keeps beside its line: the epoll Go's scheduler
// may wait in and the eventfd it wakes that by, by number, on whichever thread it runs.
// The epoll is the one a pipe of Go's own is in, the eventfd the one in it too; they are
// Go's for as long as the program runs. Told once, nil where they cannot be.
var pollers = sync.OnceValue(func() (fds []int) {
	time.AfterFunc(time.Hour, func() {}).Stop() // the first timer makes the poller
	r, w, err := os.Pipe()
	if err != nil {
		return nil
	}
	defer r.Close()
	defer w.Close()
	entries, _ := os.ReadDir("/proc/self/fd")
	for _, e := range entries {
		n, _ := strconv.Atoi(e.Name())
		if !untyped(n) || kind(n) != "anon_inode:[eventpoll]" {
			continue
		}
		info, _ := os.ReadFile("/proc/self/fdinfo/" + e.Name())
		var in []int // what it watches: "tfd: 7 events: 19 data: ..." a line each
		for line := range strings.Lines(string(info)) {
			if f := strings.Fields(line); len(f) > 1 && f[0] == "tfd:" {
				t, _ := strconv.Atoi(f[1])
				in = append(in, t)
			}
		}
		if conn, err := r.SyscallConn(); err != nil || conn.Control(func(fd uintptr) {
			if !slices.Contains(in, int(fd)) {
				in = nil
			}
		}) != nil {
			continue
		}
		for _, t := range in {
			if untyped(t) && kind(t) == "anon_inode:[eventfd]" {
				fds = append(fds, t)
			}
		}
		if len(fds) == 1 { // more are the program's too, which may close one
			return append(fds, n)
		}
	}
	return nil
})

// kind is what /proc names the file fd is open on
func kind(fd int) string {
	link, _ := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	return link
}

// untyped is whether fd is open on a file of no type, as an eventfd and an epoll are
func untyped(fd int) bool {
	var st unix.Stat_t
	return unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT == 0
}

// offMainThread runs f on a thread that ends with it, and never the main one, whose
// descriptors /proc shows for the process's
func offMainThread(f func()) {
	go func() {
		runtime.LockOSThread()
		if unix.Gettid() != unix.Getpid() {
			f()
			return
		}
		away := make(chan struct{})
		offMainThread(func() { close(away); f() })
		<-away
		runtime.UnlockOSThread()
	}()
}

// dropInput drops what the terminal sent and nothing has read
func dropInput(fd int) { valueNow(fd, unix.TCFLSH, unix.TCIFLUSH) }

// dropOutput drops what the terminal has yet to read
func dropOutput(fd int) { valueNow(fd, unix.TCFLSH, unix.TCOFLUSH) }

// startOutput starts output that was stopped, and wakes a write that waited for room
func startOutput(fd int) {
	valueNow(fd, unix.TCXONC, unix.TCOOFF)
	valueNow(fd, unix.TCXONC, unix.TCOON)
}

// valueNow is ioctlNow for a request that takes a value and no pointer to one
func valueNow(fd int, req uint, value uintptr) {
	unix.RawSyscall(unix.SYS_IOCTL, uintptr(fd), uintptr(req), value)
}

// pollNow polls p, waiting for nothing and as ioctlNow, and is whether it could
func pollNow(p *unix.PollFd) bool {
	var none unix.Timespec
	_, _, err := unix.RawSyscall6(unix.SYS_PPOLL, uintptr(unsafe.Pointer(p)), 1, uintptr(unsafe.Pointer(&none)), 0, 0, 0)
	return err == 0
}

// consoleDevice is the virtual console fd is on, for the guard to open again, ""
// for another terminal
func consoleDevice(fd int) string {
	if vt := consoleNumber(fd); vt != 0 {
		return "/dev/tty" + strconv.Itoa(vt)
	}
	return ""
}

// switchKeyboard switches the console's keyboard to mode, which the kernel allows on
// the caller's controlling tty: of a guard leading a session, the console it opened
// again
func switchKeyboard(fd, mode int) error {
	return unix.IoctlSetInt(fd, kdSetKeyboardMode, mode)
}

// letGoOf gives up a console opened again, which is then not hung up as the guard ends
func letGoOf(fd int) { unix.IoctlSetInt(fd, unix.TIOCNOTTY, 0) }
