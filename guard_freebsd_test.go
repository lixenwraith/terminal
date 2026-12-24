package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A guard's process has a name of its own, run from a file that is gone by then with
// the directory made for it. Where none can be made it guards under the program's name,
// and a copy takes no file already there for its own.
func TestAGuardHasItsOwnNameWhereItCan(t *testing.T) {
	for dir, want := range map[string]string{t.TempDir(): guardName, "/nonexistent": filepath.Base(os.Args[0])} {
		t.Setenv("TMPDIR", dir)
		term, _ := guardedPty(t, func(term *termImpl) error { return Guard(term) })
		keep := &term.backend.(*unixBackend).keep
		keep.mu.Lock()
		if keep.guard == nil {
			t.Fatalf("no guard with TMPDIR=%s", dir)
		}
		pid := keep.guard.pid
		keep.mu.Unlock()
		name, _ := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
		if got := strings.TrimSpace(string(name)); got != want {
			t.Errorf("TMPDIR=%s: the guard's process is %q, want %q", dir, got, want)
		}
		if left, _ := os.ReadDir(dir); len(left) > 0 {
			t.Errorf("%v is left in %s", left, dir)
		}
	}
	there := filepath.Join(t.TempDir(), guardName)
	if err := os.WriteFile(there, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if copyBinary(os.Args[0], there) == nil {
		t.Error("a copy was written over a file already there")
	}
}
