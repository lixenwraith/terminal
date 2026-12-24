//go:build unix && !linux && !freebsd

package terminal

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// openConsole finds no console whose keyboard goes raw here
func openConsole(*os.File, *keeper) keyConsole { return nil }

// keeper keeps no guard: none has been run on these systems
type keeper struct{ lost func(error) }

func (*keeper) want(string) error                 { return errors.New("terminal: no guard on this system") }
func (*keeper) open(in, out int, _ *unix.Termios) {}
func (*keeper) setMode()                          {}
func (*keeper) noteModes(modeSet)                 {}
func (*keeper) arm(bool)                          {}
func (*keeper) close()                            {}
