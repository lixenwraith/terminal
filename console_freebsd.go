//go:build freebsd

package terminal

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The FreeBSD console's ioctls (sys/kbio.h, sys/consio.h), which
// golang.org/x/sys/unix does not define
const (
	kdGetKeyboardMode = 0x40044B06 // KDGKBMODE
	kdSetKeyboardMode = 0x20044B07 // KDSKBMODE
	kdGetLockState    = 0x40044B13 // KDGKBSTATE
	kdSetLockState    = 0x20044B14 // KDSKBSTATE
	gioKeymap         = 0x20006B06 // GIO_KEYMAP
	gioDeadKeymap     = 0x20006B08 // GIO_DEADKEYMAP
	vtActivate        = 0x20047605 // VT_ACTIVATE
	vtGetActive       = 0x40047607 // VT_GETACTIVE
	vtGetIndex        = 0x40047608 // VT_GETINDEX
)

// Keyboard modes
const (
	kXlate = 1 // K_XLATE
	kCode  = 2 // K_CODE
)

// keymapT is GIO_KEYMAP's keymap_t
type keymapT struct {
	nKeys uint16
	keys  [fbsdNumKeys]fbsdKey
}

// accentmapT is GIO_DEADKEYMAP's accentmap_t
type accentmapT struct {
	nAccs   uint16
	accents [fbsdDeadKeys]fbsdAccent
}

// freebsdConsole is the vt(4) console the game runs on, its keyboard switched
// to keycodes (K_CODE) while releases come from it
type freebsdConsole struct {
	fd   int
	vt   int     // the console's number, from 1
	keep *keeper // the guard, without which the keyboard stays as it is

	mu    sync.Mutex
	isRaw bool
	km    fbsdKeymap
	kb    fbsdKeys
	away  bool // another console had the keyboard when last asked
}

// openConsole is the console tty is, nil unless it is one: a vt(4) console,
// not a pty, a serial line or syscons
func openConsole(tty *os.File, keep *keeper) keyConsole {
	if vty, err := unix.Sysctl("kern.vty"); err != nil || vty != "vt" {
		return nil
	}
	fd := int(tty.Fd())
	vt := consoleNumber(fd)
	if vt == 0 {
		return nil
	}
	if _, err := unix.IoctlGetInt(fd, kdGetKeyboardMode); err != nil {
		return nil
	}
	c := &freebsdConsole{fd: fd, vt: vt, keep: keep}
	c.kb.km = &c.km
	return c
}

// consoleNumber is the number of the vt(4) console fd is on, 0 for none
func consoleNumber(fd int) int {
	vt, err := unix.IoctlGetInt(fd, vtGetIndex)
	if err != nil {
		return 0
	}
	return max(vt, 0)
}

// prepare reads the keymap and sees to a guard; a keyboard some other
// program has raw is left alone
func (c *freebsdConsole) prepare() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isRaw {
		return true
	}
	mode, err := unix.IoctlGetInt(c.fd, kdGetKeyboardMode)
	return err == nil && mode == kXlate && c.readKeymap() && c.keep.ensure()
}

// readKeymap reads the keyboard's keymap and accents, and whether vt takes
// right Alt for AltGr
func (c *freebsdConsole) readKeymap() bool {
	var km keymapT
	if ioctlPtr(c.fd, gioKeymap, unsafe.Pointer(&km)) != nil {
		return false
	}
	c.km.keys = km.keys
	var am accentmapT
	c.km.nAccents = 0
	if ioctlPtr(c.fd, gioDeadKeymap, unsafe.Pointer(&am)) == nil {
		c.km.accents, c.km.nAccents = am.accents, min(int(am.nAccs), fbsdDeadKeys)
	}
	altGr, err := unix.SysctlUint32("kern.vt.enable_altgr")
	c.km.altGr = err != nil || altGr != 0
	return true
}

// raw tells the guard and switches the keyboard to keycodes, which vt allows
// whoever has the console open. Scroll Lock on is the console's history mode,
// which takes every key but its own: the keyboard stays as it is then.
func (c *freebsdConsole) raw() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isRaw {
		return true
	}
	if !c.keep.noteKeyboard(kXlate) {
		return false
	}
	locks, err := unix.IoctlGetInt(c.fd, kdGetLockState)
	if err != nil || locks&fbsdSLKED != 0 || unix.IoctlSetInt(c.fd, kdSetKeyboardMode, kCode) != nil {
		c.keep.noteKeyboard(0)
		return false
	}
	// What was typed cooked would read as keycodes
	dropInput(c.fd)
	c.kb.seed(uint32(locks))
	c.away, c.isRaw = false, true
	rawConsoleKeys.Store(&consoleRestore{fd: c.fd, mode: kXlate})
	return true
}

// cooked switches the keyboard back
func (c *freebsdConsole) cooked() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cookedLocked()
}

// cookedLocked switches the keyboard back, dropping keycodes not yet read; one that
// refuses is left to the guard. Caller MUST hold mu.
func (c *freebsdConsole) cookedLocked() {
	if !c.isRaw {
		return
	}
	c.isRaw = false
	rawConsoleKeys.Store(nil)
	if switchKeyboard(c.fd, kXlate) == nil {
		c.keep.noteKeyboard(0)
	}
}

// keys translates raw keycodes: one byte each, bit 7 set on release
func (c *freebsdConsole) keys(data []byte, key func(code uint32, action KeyAction, typed []byte, named Event)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.isRaw {
		return
	}
	for _, b := range data {
		code, down := int(b&0x7f), b&0x80 == 0
		if code == 0 {
			continue
		}
		action := KeyRelease
		if down {
			action = KeyPress
			if c.kb.isDown(code) {
				action = KeyRepeat
			}
		}
		typed, act := c.kb.key(code, down)
		c.act(act)
		key(uint32(code), action, typed, c.kb.named(code))
	}
}

// act does what a key asks of the console: the locks it toggled kept with the
// keyboard and its lights, and a switch to another console. Caller MUST hold
// mu.
func (c *freebsdConsole) act(a consoleAct) {
	if a.leds {
		unix.IoctlSetInt(c.fd, kdSetLockState, int(c.kb.state&fbsdLockMask))
	}
	if a.vt != 0 {
		c.switchTo(a.vt)
	}
}

// switchTo switches to console vt, or the one before or after the one on
// screen, as vt does for a key cooked; vt itself refuses a console no one has
// open
func (c *freebsdConsole) switchTo(vt int) {
	cur, err := unix.IoctlGetInt(c.fd, vtGetActive)
	if err != nil {
		return
	}
	switch vt {
	case vtNext:
		vt = cur%fbsdWindows + 1
	case vtPrev:
		vt = (cur+fbsdWindows-2)%fbsdWindows + 1
	}
	if vt != cur {
		unix.IoctlSetInt(c.fd, vtActivate, vt)
	}
}

// front is whether this console is on screen; back on it, translation starts
// again from the console's locks, its modifiers having moved elsewhere
func (c *freebsdConsole) front() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	active, err := unix.IoctlGetInt(c.fd, vtGetActive)
	if !c.isRaw || err != nil {
		return true
	}
	front := active == c.vt
	if front && c.away {
		locks, _ := unix.IoctlGetInt(c.fd, kdGetLockState)
		c.kb.seed(uint32(locks))
	}
	c.away = !front
	return front
}

// close switches the keyboard back
func (c *freebsdConsole) close() { c.cooked() }

// runOwnBinary runs the program's binary as the guard, under the guard's name where it
// can: FreeBSD names a process after its file, and pkill goes by that name. The next guard
// runs from the first one's file, as the system has no name for the binary once another
// file, an upgrade's, has taken its place.
func runOwnBinary(run func(exe string) error) error {
	if own := guardFile.Load(); own != nil {
		if err := run(*own); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		dropGuardFile() // as cleaned out of $TMPDIR
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if own, err := nameBinary(exe); err == nil {
		guardFile.Store(&own)
		if run(own) == nil {
			return nil
		}
		dropGuardFile()
	}
	return run(exe)
}

// nameBinary has the binary exe be guardName in a directory made for it, which no other
// user may enter: by a link, or a copy where that is another file system
func nameBinary(exe string) (own string, err error) {
	dir, err := os.MkdirTemp("", guardName) // mode 0700
	if err != nil {
		return "", err
	}
	own = filepath.Join(dir, guardName)
	if os.Link(exe, own) != nil {
		if err = copyBinary(exe, own); err != nil {
			dropFile(own)
		}
	}
	return own, err
}

// copyBinary copies the binary from to a new file. No child is forked meanwhile: one
// would hold the file open for writing until its exec, and a file so held does not run.
func copyBinary(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o500)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if e := out.Close(); err == nil {
		err = e
	}
	return err
}

// nameGuard has nothing to do here: the guard's file named its process
func nameGuard() {}

// runSoon has nothing to ask for here: a program's descriptors close well ahead of its
// parent being told
func runSoon() {}

// raisedRights is whether this process has rights its starter had not
func raisedRights() bool { return unix.Issetugid() }

// ownSocket is whether fd is a Unix socket whose other end this user made
func ownSocket(fd int) bool {
	peer, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	return err == nil && int(peer.Uid) == unix.Geteuid()
}

// closeOnFork keeps fd out of a child a C host forks off, which would keep the line
// open past its program's end; a system before 15.0 leaves it in
func closeOnFork(fd int) {
	const fdCloFork = 4 // FD_CLOFORK
	unix.FcntlInt(uintptr(fd), unix.F_SETFD, unix.FD_CLOEXEC|fdCloFork)
}

// holdEarly is what lets go of fd: a program's threads share one descriptor table
// here, which the kernel closes ahead of its memory and of telling its parent
func holdEarly(fd int) (letGo func()) {
	closeOnFork(fd)
	return func() { unix.Close(fd) }
}

// dropInput drops what the terminal sent and nothing has read. Around a switch of the
// console's keyboard keycodes would read as characters, and characters as keycodes.
func dropInput(fd int) {
	which := int32(unix.TCIFLUSH) // FREAD, which it equals here
	ioctlNow(fd, unix.TIOCFLUSH, unsafe.Pointer(&which))
}

// dropOutput drops what the terminal has yet to read, which wakes a write that
// waited for room
func dropOutput(fd int) {
	which := int32(unix.TCOFLUSH) // FWRITE
	ioctlNow(fd, unix.TIOCFLUSH, unsafe.Pointer(&which))
}

// pollNow polls p, waiting for nothing and as ioctlNow, and is whether it could
func pollNow(p *unix.PollFd) bool {
	_, _, err := unix.RawSyscall(unix.SYS_POLL, uintptr(unsafe.Pointer(p)), 1, 0)
	return err == 0
}

// startOutput starts output that was stopped
func startOutput(fd int) { ioctlNow(fd, unix.TIOCSTART, nil) }

// consoleDevice is the vt(4) console fd is on, for the guard to open again, "" for
// another terminal
func consoleDevice(fd int) string {
	if vt := consoleNumber(fd); vt != 0 {
		return "/dev/ttyv" + strconv.FormatInt(int64(vt-1), 32)
	}
	return ""
}

// switchKeyboard switches the console's keyboard to mode, which vt allows whoever
// has the console open
func switchKeyboard(fd, mode int) error {
	err := unix.IoctlSetInt(fd, kdSetKeyboardMode, mode)
	if err == nil {
		dropInput(fd)
	}
	return err
}

// letGoOf has nothing to give up: vt leaves a console opened again as it is
func letGoOf(int) {}
