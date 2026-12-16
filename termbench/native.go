package main

import (
	"bytes"
	"flag"
	"fmt"
	icolor "image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// nativeDir holds the C, C++ and Rust harness binaries native/build.sh makes
var nativeDir string

// native is a library in another language, run by its harness binary: pal for
// one given 256 colors as palette indexes, so its frames are reduced before
// timing as the terminal module reduces them, and full for one handed every
// cell each frame, the diff left to the library
type native struct {
	bin  string
	args []string
	pal  bool
	full bool
}

var natives = map[string]native{
	"notcurses": {bin: "bench-notcurses"},
	"ncurses":   {bin: "bench-ncurses", pal: true},
	"termbox2":  {bin: "bench-termbox2", pal: true},
	"ftxui":     {bin: "bench-ftxui"},
	"ratatui":   {bin: "bench-rust", args: []string{"-lib", "ratatui"}, pal: true},
	"crossterm": {bin: "bench-rust", args: []string{"-lib", "crossterm"}, pal: true},
}

// nativeNames is every native row in the order check runs them
var nativeNames = []string{"notcurses", "notcurses-full", "ncurses", "ncurses-full", "termbox2", "termbox2-full",
	"ftxui", "ftxui-full", "ratatui", "crossterm", "crossterm-full"}

func init() {
	// ratatui has no -full: draw hands it a cleared buffer, so it is always whole
	for _, l := range []string{"notcurses", "ncurses", "termbox2", "ftxui", "crossterm"} {
		n := natives[l]
		n.full = true
		natives[l+"-full"] = n
	}
}

// writeFrames writes s's frames as the harness reads them: each frame's width
// and height as two little-endian uint16, then its cells as terminal.Cell lays
// them out
func writeFrames(path string, s *scene, pal bool) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	buf := make([]terminal.Cell, s.w*s.h)
	for _, fr := range s.frames {
		copy(buf, fr)
		if pal {
			toPalette(buf)
		}
		dim := []byte{byte(s.w), byte(s.w >> 8), byte(s.h), byte(s.h >> 8)}
		f.Write(dim)
		f.Write(unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), len(buf)*int(unsafe.Sizeof(terminal.Cell{}))))
	}
	return f.Close()
}

// toPalette reduces cells' RGB colors to the palette entries the terminal
// module sends for them in 256 colors
func toPalette(cells []terminal.Cell) {
	for i := range cells {
		c := &cells[i]
		if c.Attrs&(terminal.AttrFg256|terminal.AttrFgDefault) == 0 {
			c.Fg, c.Attrs = color.RGB{R: terminal.RGBTo256(c.Fg)}, c.Attrs|terminal.AttrFg256
		}
		if c.Attrs&(terminal.AttrBg256|terminal.AttrBgDefault) == 0 {
			c.Bg, c.Attrs = color.RGB{R: terminal.RGBTo256(c.Bg)}, c.Attrs|terminal.AttrBg256
		}
	}
}

// runNative runs lib's harness over s in a scratch directory and returns its
// output line; rec, when set, also keeps the stream it wrote
func runNative(n native, s *scene, mode terminal.ColorMode, frames, runs int, rec string) (string, []byte, error) {
	if nativeDir == "" {
		return "", nil, fmt.Errorf("C, C++ and Rust rows need -native DIR, made by native/build.sh DIR")
	}
	dir, err := os.MkdirTemp("", "termbench")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(dir)
	pal := n.pal && mode == terminal.ColorMode256
	fp := filepath.Join(dir, "frames.bin")
	if err := writeFrames(fp, s, pal); err != nil {
		return "", nil, err
	}
	m := "tc"
	if mode == terminal.ColorMode256 {
		m = "256"
	}
	args := append(append([]string{}, n.args...), "-mode", m, "-frames", strconv.Itoa(frames), "-runs", strconv.Itoa(runs))
	if n.full {
		args = append(args, "-full")
	}
	if rec != "" {
		args = append(args, "-rec", filepath.Join(dir, "rec.bin"))
	}
	cmd := exec.Command(filepath.Join(nativeDir, n.bin), append(args, fp)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", nil, err
	}
	var stream []byte
	if rec != "" {
		stream, err = os.ReadFile(filepath.Join(dir, "rec.bin"))
	}
	return string(out), stream, err
}

// encodeNative is encode for a library in another language; its loop is the
// same, written in the library's language (native/harness.h)
func encodeNative(lib string, s *scene, mode terminal.ColorMode, frames, runs int) (encodeResult, bool, error) {
	n, ok := natives[lib]
	if !ok {
		return encodeResult{}, false, nil
	}
	out, _, err := runNative(n, s, mode, frames, runs, "")
	if err != nil {
		return encodeResult{}, true, fmt.Errorf("%s: %w", lib, err)
	}
	f := strings.Fields(out)
	if len(f) != 5 {
		return encodeResult{}, true, fmt.Errorf("%s: output %q", lib, out)
	}
	var v [5]float64
	for i := range v {
		if v[i], err = strconv.ParseFloat(f[i], 64); err != nil {
			return encodeResult{}, true, fmt.Errorf("%s: output %q", lib, out)
		}
	}
	return encodeResult{nsFrame: v[0] * 1e3, minNs: v[1] * 1e3, nsCaller: v[0] * 1e3,
		bytesFrame: v[2], allocsFrm: v[3], allocBytes: v[4]}, true, nil
}

// runCheck replays each native library's output into an emulator and counts
// the cells whose screen differs from the scene's: runes always, and colors and
// bold where the library is given the colors the scene draws
func runCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	fs.StringVar(&nativeDir, "native", "", "directory of the native harness binaries (native/build.sh DIR)")
	scenes := fs.String("scenes", strings.Join(sceneNames, ","), "scenes to check")
	sizes := fs.String("sizes", "120x40,240x66", "WxH sizes")
	modes := fs.String("modes", "tc,256", "color modes: tc, 256")
	libs := fs.String("libs", strings.Join(nativeNames, ","), "native libraries")
	fs.Parse(args)
	bad := 0
	for _, sz := range strings.Split(*sizes, ",") {
		w, h, err := parseSize(sz)
		if err != nil {
			return err
		}
		for _, k := range strings.Split(*scenes, ",") {
			s, err := buildScene(k, w, h, 120)
			if err != nil {
				return err
			}
			for _, m := range strings.Split(*modes, ",") {
				mode, err := parseMode(m)
				if err != nil {
					return err
				}
				for _, l := range strings.Split(*libs, ",") {
					n, ok := natives[l]
					if !ok {
						return fmt.Errorf("check: %s is not a native library", l)
					}
					_, rec, err := runNative(n, s, mode, 70, 1, "rec")
					if err != nil {
						return fmt.Errorf("%s: %w", l, err)
					}
					// Colors are checked where they are what the scene asks for: in
					// truecolor, and in 256 when the frames came reduced
					colors := mode == terminal.ColorModeTrueColor || n.pal
					off, worst, first := replay(s, rec, colors, n.pal && mode == terminal.ColorMode256)
					if off > 0 {
						bad++
					}
					fmt.Printf("%-8s %-7s %-4s %-15s %6d cells off, at most %d in a frame %s\n", k, sz, m, l, off, worst, first)
				}
			}
		}
	}
	if bad > 0 {
		return fmt.Errorf("check: %d runs drew a screen the scene does not", bad)
	}
	return nil
}

// replay writes rec frame by frame into an emulator of s's size and compares
// each screen with the frame it stands for
func replay(s *scene, rec []byte, colors, pal bool) (off, worst int, first string) {
	chunks := bytes.Split(rec, []byte("\x1b_TBF\x1b\\"))
	e := cvt.NewEmulator(s.w, s.h)
	var want []terminal.Cell
	for j := range len(chunks) - 1 {
		e.Write(chunks[j])
		want = append(want[:0], s.frames[j%len(s.frames)]...)
		if pal {
			toPalette(want)
		}
		k := 0
		for i, c := range want {
			x, y := i%s.w, i/s.w
			if got := e.CellAt(x, y); !sameCell(c, got, colors) {
				k++
				if first == "" {
					first = fmt.Sprintf("(first: frame %d at %d,%d)", j, x, y)
				}
			}
		}
		off += k
		worst = max(worst, k)
	}
	return off, worst, first
}

func sameCell(c terminal.Cell, g *uv.Cell, colors bool) bool {
	if g == nil {
		return false
	}
	r := g.Content
	if r == "" {
		r = " "
	}
	if r != string(c.Rune) {
		return false
	}
	if !colors {
		return true
	}
	bg := shownColor(c.Bg, c.Attrs&terminal.AttrBg256 != 0)
	if c.Rune == ' ' { // a space shows its background alone
		return g.Style.Bg != nil && sameColor(bg, g.Style.Bg)
	}
	if g.Style.Fg == nil || g.Style.Bg == nil {
		return false
	}
	bold := g.Style.Attrs&uv.AttrBold != 0
	return sameColor(shownColor(c.Fg, c.Attrs&terminal.AttrFg256 != 0), g.Style.Fg) &&
		sameColor(bg, g.Style.Bg) && bold == (c.Attrs&terminal.AttrBold != 0)
}

// shownColor is how a cell's color shows: a palette color by xterm's palette
func shownColor(c color.RGB, pal bool) icolor.Color {
	if pal {
		return ansi.IndexedColor(c.R)
	}
	return icolor.RGBA{c.R, c.G, c.B, 255}
}

func sameColor(a, b icolor.Color) bool {
	r1, g1, b1, _ := a.RGBA()
	r2, g2, b2, _ := b.RGBA()
	return r1>>8 == r2>>8 && g1>>8 == g2>>8 && b1>>8 == b2>>8
}
