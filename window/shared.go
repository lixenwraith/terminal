//go:build linux || freebsd

package window

import "github.com/lixenwraith/terminal/glyph"

// shared shows frames with no GPU on Wayland: the raster draws, and the rows a frame changed
// are copied into a picture in memory the compositor reads. That holds one a while, so there
// are two or three, each given the rows it has missed as its turn comes.
type shared struct {
	way      *wayland
	pictures []*buffer
	pix      *byte  // the raster's pixels they are of
	of       [4]int // the raster's and the surface's size
}

// cell has the raster draw B, G, R, which every compositor takes
func (s *shared) cell(w *Window) { w.raster.SetBGRA(true) }

// show has the raster draw the newest frame posted, and hands on the rows that changed or
// moved, or all where the raster, the size or the backdrop's margin is new
func (s *shared) show(w *Window) {
	w.rasterize()
	r := w.raster
	edged := w.recolored(r.Bounds())
	moved, drawn := r.Changed()
	if edged || s.other(w) {
		s.draw(w)
		return
	}
	if moved.By != 0 {
		drawn = append(drawn[:len(drawn):len(drawn)], moved.Rows)
	}
	if len(drawn) > 0 {
		s.hand(w, drawn)
	}
}

// other reports a raster or a size that is not the pictures'
func (s *shared) other(w *Window) bool {
	pw, ph := w.raster.Bounds()
	pix := w.raster.Pix()
	return len(pix) == 0 || s.pix != &pix[0] || s.of != [4]int{pw, ph, w.winW, w.winH}
}

// draw hands on the frame whole, with the backdrop around it
func (s *shared) draw(w *Window) {
	pw, ph := w.raster.Bounds()
	if s.pix, s.of = nil, [4]int{pw, ph, w.winW, w.winH}; pw*ph > 0 {
		s.pix = &w.raster.Pix()[0]
	}
	for _, b := range s.pictures {
		b.blank = true
	}
	s.hand(w, nil)
}

// hand gives the compositor a picture it does not read, brought to the raster's frame. What
// differs from the last frame is rows, nil for all of it.
func (s *shared) hand(w *Window, rows []glyph.Rows) {
	for _, b := range s.pictures {
		for _, run := range rows {
			for y := run.First; y < run.Last && y < len(b.stale); y++ {
				b.stale[y] = true
			}
		}
	}
	b := s.idle(w)
	if b == nil {
		return
	}
	y, fy := s.way, (w.winH-s.of[1])/2
	if b.blank {
		b.blank, b.stale = false, make([]bool, s.of[1]/w.ch)
		s.surround(w, b)
		s.copy(w, b, glyph.Rows{Last: len(b.stale)})
	}
	for first := 0; first < len(b.stale); first++ {
		last := first
		for ; last < len(b.stale) && b.stale[last]; last++ {
			b.stale[last] = false
		}
		if last > first {
			s.copy(w, b, glyph.Rows{First: first, Last: last})
			first = last
		}
	}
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
func (s *shared) idle(w *Window) (idle *buffer) {
	kept := s.pictures[:0]
	for _, b := range s.pictures {
		switch {
		case b.width != w.winW || b.height != w.winH:
			s.way.finish(b)
			continue
		case !b.held && idle == nil:
			idle = b
		}
		kept = append(kept, b)
	}
	if s.pictures = kept; idle == nil {
		b, err := s.way.buffer(s.way.shm, w.winW, w.winH)
		if err != nil {
			return nil // the frame stays the last one
		}
		idle, s.pictures = b, append(s.pictures, b)
	}
	return idle
}

// copy brings rows of the frame's cells into a picture, the frame centered, what falls
// outside of it left out
func (s *shared) copy(w *Window, b *buffer, rows glyph.Rows) {
	pw, pix := s.of[0], w.raster.Pix()
	fx, fy := (w.winW-pw)/2, (w.winH-s.of[1])/2
	from, to := max(0, -fx), min(pw, w.winW-fx)
	first, last := max(rows.First*w.ch, -fy), min(rows.Last*w.ch, w.winH-fy)
	if from >= to || first >= last {
		return
	}
	if pw == w.winW {
		copy(b.pix[(fy+first)*pw*4:], pix[first*pw*4:last*pw*4])
		return
	}
	for y := first; y < last; y++ {
		copy(b.pix[((fy+y)*w.winW+fx+from)*4:], pix[(y*pw+from)*4:(y*pw+to)*4])
	}
}

// surround fills a picture with the backdrop where the frame leaves it uncovered
func (s *shared) surround(w *Window, b *buffer) {
	pw, ph := s.of[0], s.of[1]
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
	for _, b := range s.pictures {
		s.way.free(b)
	}
	s.pictures = nil
}
