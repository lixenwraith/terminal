//go:build linux || freebsd

package window

import (
	"math/bits"
	"slices"

	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/glyph"
)

// shared shows frames with no GPU on Wayland: rasters draw them in memory the compositor reads,
// so none is copied. It holds a picture for a while, so there are two or three, each with a
// raster of its own that brings it from the frame it had to the newest.
type shared struct {
	way    *wayland
	leaves []*leaf
	whole  bool // what the compositor is told of the next frame is all of it

	// The frame handed on last, but for its cells and its plane, which are the window's, and as
	// a new one is taken the one before that, for the rows they differ in
	cols, rows int
	cursor     terminal.Cursor
	cells      []terminal.Cell
	plane      [][]terminal.Extra
	diff       []uint64
	marks      []bool
}

// leaf is a picture the size of the cells' surface, and what draws in it
type leaf struct {
	*buffer
	raster *glyph.Raster
	of     [2]int // the pixels of the frame it holds, in the middle; -1 where the backdrop around is to be filled
}

// cell has each picture drawn anew, in the window's cell
func (s *shared) cell(w *Window) {
	for _, b := range s.leaves {
		b.raster = s.drawer(w)
		b.of[0] = -1
	}
	s.whole = true
}

// drawer is a raster of the window's cell in B, G, R, which every compositor takes
func (s *shared) drawer(w *Window) *glyph.Raster {
	r := w.tex.Raster()
	r.SetBGRA(true)
	return r
}

// SetCluster has every picture's raster draw n as runes, from the next frame on
func (s *shared) SetCluster(n rune, runes string) {
	s.way.tex.SetCluster(n, runes)
	for _, b := range s.leaves {
		b.raster.SetCluster(n, runes)
	}
	s.whole = true
}

// show draws the newest frame posted in a picture, and hands that on with the rows that differ
// from the last one's, or nothing where none does
func (s *shared) show(w *Window) {
	s.cells, w.cells, s.plane, w.plane = w.cells, s.cells, w.plane, s.plane
	cols, rows, cursor, sync := w.take(s)
	edged := w.recolored(cols*w.cw, rows*w.ch)
	for _, b := range s.leaves {
		if edged {
			b.of[0] = -1
		}
		if sync {
			b.raster.Sync()
		}
	}
	whole := s.whole || sync || edged || cols != s.cols || rows != s.rows
	was := s.cursor
	s.cols, s.rows, s.cursor = cols, rows, cursor
	if whole {
		s.hand(w, nil)
	} else if runs := s.changed(w, was); len(runs) > 0 {
		s.hand(w, runs)
	}
}

// draw hands on the frame last shown, in the window as it now is
func (s *shared) draw(w *Window) { s.hand(w, nil) }

// changed are the rows the window's frame differs in from the one before, and those the cursor
// left or came to
func (s *shared) changed(w *Window, was terminal.Cursor) (runs []glyph.Rows) {
	s.marks = append(s.marks[:0], make([]bool, s.rows)...)
	s.diff = terminal.ChangedCells(s.diff, w.cells, s.cells)
	for i, word := range s.diff {
		for ; word != 0; word &= word - 1 {
			if at := i<<6 | bits.TrailingZeros64(word); at < len(w.cells) {
				s.marks[at/s.cols] = true
			}
		}
	}
	for y := range min(max(len(w.plane), len(s.plane)), s.rows) {
		var now, then []terminal.Extra
		if y < len(w.plane) {
			now = w.plane[y]
		}
		if y < len(s.plane) {
			then = s.plane[y]
		}
		s.marks[y] = s.marks[y] || !slices.Equal(now, then)
	}
	if was != s.cursor {
		for _, y := range [2]int{was.Y, s.cursor.Y} {
			if y >= 0 && y < s.rows {
				s.marks[y] = true
			}
		}
	}
	for y, marked := range s.marks {
		if k := len(runs) - 1; marked && k >= 0 && runs[k].Last == y {
			runs[k].Last++
		} else if marked {
			runs = append(runs, glyph.Rows{First: y, Last: y + 1})
		}
	}
	return runs
}

// hand gives the compositor a picture it does not read, brought to the window's frame, which
// differs from the last one's in rows, nil for all of it
func (s *shared) hand(w *Window, rows []glyph.Rows) {
	b := s.idle(w)
	if b == nil { // no memory: the window stays as it was
		s.whole = true
		return
	}
	y, pw, ph := s.way, s.cols*w.cw, s.rows*w.ch
	fx, fy := (w.winW-pw)/2, (w.winH-ph)/2
	inside := fx >= 0 && fy >= 0
	if b.of != [2]int{pw, ph} {
		b.of = [2]int{pw, ph}
		if s.surround(w, b); inside {
			b.raster.DrawIn(b.pix[(fy*w.winW+fx)*4:], w.winW*4)
		}
	}
	if w.raster = b.raster; !inside {
		w.raster = s.drawer(w)
	}
	w.raster.SetCursor(s.cursor)
	w.raster.FlushExtras(w.cells, w.plane, s.cols, s.rows)
	if !inside { // cells the window cuts at its edges are drawn beside it
		s.crop(w, b)
		b.of[0] = -1
	}
	s.whole = false
	w.took()
	b.held = true
	y.commit(func() bool {
		y.send(y.cells, 1, b.proxy, 0, 0)
		if rows == nil {
			y.send(y.cells, 9, 0, 0, w.winW, w.winH)
		}
		for _, run := range rows {
			y.send(y.cells, 9, 0, fy+run.First*w.ch, w.winW, (run.Last-run.First)*w.ch)
		}
		y.send(y.cells, 6)
		return true
	})
}

// idle is a picture of the window's size the compositor does not read, made where there is none
func (s *shared) idle(w *Window) (idle *leaf) {
	kept := s.leaves[:0]
	for _, b := range s.leaves {
		if b.width != w.winW || b.height != w.winH {
			s.way.finish(b.buffer)
			continue
		}
		if kept = append(kept, b); !b.held && idle == nil {
			idle = b
		}
	}
	if s.leaves = kept; idle == nil {
		b, err := s.way.buffer(s.way.shm, w.winW, w.winH, xrgb8888)
		if err != nil {
			return nil
		}
		idle = &leaf{b, s.drawer(w), [2]int{-1}}
		s.leaves = append(s.leaves, idle)
	}
	return idle
}

// crop copies what the window shows of a frame larger than it is, its middle
func (s *shared) crop(w *Window, b *leaf) {
	pw, ph := w.raster.Bounds()
	pix, fx, fy := w.raster.Pix(), (w.winW-pw)/2, (w.winH-ph)/2
	from, to := max(0, -fx), min(pw, w.winW-fx)
	for y := max(0, -fy); y < min(ph, w.winH-fy); y++ {
		copy(b.pix[((fy+y)*w.winW+fx+from)*4:], pix[(y*pw+from)*4:(y*pw+to)*4])
	}
}

// surround fills a picture with the backdrop where its frame leaves it uncovered
func (s *shared) surround(w *Window, b *leaf) {
	pw, ph := b.of[0], b.of[1]
	fx, fy := (w.winW-pw)/2, (w.winH-ph)/2
	for _, m := range [4][4]int{{0, 0, w.winW, fy}, {0, fy + ph, w.winW, w.winH - fy - ph},
		{0, fy, fx, ph}, {fx + pw, fy, w.winW - fx - pw, ph}} {
		for y := max(m[1], 0); y < min(m[1]+m[3], w.winH); y++ {
			for x := m[0]; x < m[0]+m[2]; x++ {
				p := b.pix[(y*w.winW+x)*4:]
				p[0], p[1], p[2] = w.back.B, w.back.G, w.back.R
			}
		}
	}
}

func (s *shared) release() {
	for _, b := range s.leaves {
		s.way.free(b.buffer)
	}
	s.leaves = nil
}
