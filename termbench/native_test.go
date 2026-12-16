package main

import (
	"testing"
	"unsafe"

	"github.com/lixenwraith/terminal"
)

// The harness reads a frame's cells as tbcell in native/harness.h: a rune, the
// foreground and background as three bytes each, then the attributes
func TestFramesAreTheHarnessLayout(t *testing.T) {
	var c terminal.Cell
	got := [5]uintptr{unsafe.Sizeof(c), unsafe.Offsetof(c.Rune), unsafe.Offsetof(c.Fg), unsafe.Offsetof(c.Bg), unsafe.Offsetof(c.Attrs)}
	if want := [5]uintptr{12, 0, 4, 7, 10}; got != want {
		t.Fatalf("Cell size and offsets %v, harness.h reads %v", got, want)
	}
}
