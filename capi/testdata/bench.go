// Command bench is the reference of the bindings' benchmarks, run by host.py
// --bench COLSxROWS: what Go's own Terminal and tui.Region take, in nanoseconds,
// a line each in LXT_REPORT, for what python/bench.py and js/bench.mjs time.
package main

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/tui"
)

// each is the least of five runs' nanoseconds a call
func each(n int, call func()) int64 {
	best := time.Duration(1 << 62)
	for range 5 {
		start := time.Now()
		for range n {
			call()
		}
		best = min(best, time.Since(start)/time.Duration(n))
	}
	return best.Nanoseconds()
}

// scene is frame k of two that differ in every cell, the same in every language
func scene(cols, rows, k int) []terminal.Cell {
	cells := make([]terminal.Cell, cols*rows)
	for i := range cells {
		cells[i] = terminal.Cell{Rune: rune(0x41 + (i+k)%26),
			Fg: color.RGB{R: uint8(i*7 + k*91), G: uint8(i * 13), B: uint8(i * 29)},
			Bg: color.RGB{R: uint8(i * 3), G: uint8(k*200 + i), B: 40}}
	}
	return cells
}

func main() {
	t := terminal.New(terminal.ColorModeTrueColor)
	if err := t.Init(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cols, rows := t.Size()
	frames := [][]terminal.Cell{scene(cols, rows, 0), scene(cols, rows, 1)}
	const n = 300
	took := make([]time.Duration, 0, n)
	for i := range n + 20 { // paced, so each frame finds the one before written
		start := time.Now()
		t.Flush(frames[i&1], cols, rows)
		if i >= 20 {
			took = append(took, time.Since(start))
		}
		time.Sleep(3 * time.Millisecond)
	}
	slices.Sort(took) // the median: a sleep's wake costs a few frames their caches
	out := fmt.Sprintf("frame %d\n", took[n/2].Nanoseconds())
	out += fmt.Sprintf("idle %d\n", each(300, func() { t.Flush(frames[1], cols, rows) }))
	out += fmt.Sprintf("call %d\n", each(1000000, func() { t.ColorMode() }))
	r := tui.NewRegion(frames[0], cols, 0, 0, cols, rows)
	st := tui.Style{Fg: color.RGB{R: 255, G: 176}, Bg: color.RGB{R: 16, G: 20, B: 24}}
	out += fmt.Sprintf("text %d\n", each(200000, func() { r.TextStyled(1, 1, "twenty runes of text", st) }))
	out += fmt.Sprintf("fill %d\n", each(5000, func() { r.FillStyle(st) }))
	out += fmt.Sprintf("cell %d\n", each(1000000, func() { frames[0][7] = terminal.Cell{Rune: 'A', Fg: st.Fg, Bg: st.Bg} }))
	t.Fini()
	if f, err := os.OpenFile(os.Getenv("LXT_REPORT"), os.O_APPEND|os.O_WRONLY, 0); err == nil {
		f.WriteString(out)
		f.Close()
	}
}
