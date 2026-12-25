package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

// guardFiles are the files there are in tmp for a guard to run from
func guardFiles(tmp string) []string {
	files, _ := filepath.Glob(filepath.Join(tmp, guardName+"*", guardName))
	return files
}

// A guard's process has a name of its own, run from a file made for it that is there as
// long as the terminal is the program's. Where none can be made it guards under the
// program's name, and a copy takes no file already there for its own.
func TestAGuardHasItsOwnNameWhereItCan(t *testing.T) {
	for dir, want := range map[string]string{ownTmp(t): guardName, "/nonexistent": filepath.Base(os.Args[0])} {
		t.Setenv("TMPDIR", dir)
		term, _ := guardedPty(t, func(term *termImpl) error { return Guard(term) })
		keep := &term.backend.(*unixBackend).keep
		if !keep.ensure() {
			t.Fatalf("no guard with TMPDIR=%s", dir)
		}
		keep.mu.Lock()
		pid := keep.guard.pid
		keep.mu.Unlock()
		name, _ := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
		if got := strings.TrimSpace(string(name)); got != want {
			t.Errorf("TMPDIR=%s: the guard's process is %q, want %q", dir, got, want)
		}
		if there := len(guardFiles(dir)) == 1; there != (want == guardName) {
			t.Errorf("TMPDIR=%s: its file is there %v", dir, there)
		}
		term.Fini()
	}
	there := filepath.Join(t.TempDir(), guardName)
	if err := os.WriteFile(there, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if copyBinary(os.Args[0], there) == nil {
		t.Error("a copy was written over a file already there")
	}
}

// A guard lost once another file has the binary's name, as after an upgrade, is followed by
// one from the link or the copy it ran from, which gives the terminal back as it would have.
// That file goes with the program.
func TestAGuardFollowsOneLostOnceTheBinaryIsReplaced(t *testing.T) {
	for _, by := range []string{"a link", "a copy"} {
		t.Run(by, func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), "program")
			t.Setenv("TERMINAL_TEST_BINARY", exe)
			if err := copyBinary(os.Args[0], exe); err != nil {
				t.Fatal(err)
			}
			const immutable = 0x2 // UF_IMMUTABLE, whose file takes no link, as from another file system
			if by == "a copy" {
				if err := unix.Chflags(exe, immutable); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { unix.Chflags(exe, 0) }) // or its directory stays
			}
			var replace sync.Once
			g := runGuarded(t, "replaced", false, nil, func(tt *testTerminal) {
				replace.Do(func() {
					was, err := os.Stat(exe)
					if err != nil {
						t.Error(err)
					}
					for _, own := range guardFiles(tt.tmp) {
						if now, err := os.Stat(own); err != nil || os.SameFile(now, was) != (by == "a link") {
							t.Errorf("the guard's file is no %s: %v", by, err)
						}
					}
					unix.Chflags(exe, 0)
					if err := os.WriteFile(exe+".new", []byte("another version"), 0o700); err != nil {
						t.Error(err)
					}
					if err := os.Rename(exe+".new", exe); err != nil {
						t.Error(err)
					}
				})
			})
			if g.how != "killed" || len(g.files) > 0 {
				t.Errorf("the program ended with %q and left %v in $TMPDIR", g.how, g.files)
			}
			if on, _ := g.left(); len(on) > 0 || g.termios(t) != g.found {
				t.Errorf("left %v, the termios as it was found %v", on, g.termios(t) == g.found)
			}
		})
	}
}
