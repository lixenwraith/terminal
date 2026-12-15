// canvas: the three canvases of package canvas, each in a pane of its own
// beside a docked panel. Plasma on half blocks, a curve on braille over text,
// and light that follows the mouse and shines on the text under it.
//
// Keys: Space pauses · T takes the next theme · q quits; a click flashes the
// light
package main

import (
	"fmt"
	"math"
	"os"
	"time"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/canvas"
	"github.com/lixenwraith/terminal/tui"
)

const (
	tick   = 33 * time.Millisecond
	panelW = 26
	prose  = "A canvas is sized in cells and drawn on in its own units, then put on a region from the region's corner and clipped to it. Text drawn first shows through a braille canvas, and takes the light of a layer that shines on it."
)

func main() {
	term := terminal.New()

	// Raw-mode safety net: restore the terminal before re-panicking.
	defer func() {
		if r := recover(); r != nil {
			terminal.EmergencyReset(os.Stdout)
			panic(r)
		}
	}()

	if err := term.Init(); err != nil {
		fmt.Fprintln(os.Stderr, "terminal init:", err)
		os.Exit(1)
	}
	defer term.Fini()
	_ = term.SetMouseMode(terminal.MouseModeClick | terminal.MouseModeMotion)

	s := &show{term: term, mx: -1}
	for name, th := range tui.Themes() {
		if th == tui.ThemeFor(term.ColorMode()) {
			s.theme = len(s.themes)
		}
		s.names, s.themes = append(s.names, name), append(s.themes, th.Full())
	}

	// The clock: the input reader never sends a key event of KeyNone, so one
	// posted is a tick and nothing else.
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				term.PostEvent(terminal.Event{Type: terminal.EventKey, Key: terminal.KeyNone})
			}
		}
	}()

	for {
		s.draw()
		switch ev := term.PollEvent(); ev.Type {
		case terminal.EventClosed, terminal.EventError:
			return
		case terminal.EventMouse:
			s.mx, s.my = ev.MouseX, ev.MouseY
			if ev.MouseAction != terminal.MouseActionPress || ev.MouseBtn != terminal.MouseBtnLeft {
				continue
			}
			switch {
			case s.pause.Contains(s.mx, s.my):
				s.paused = !s.paused
			case s.next.Contains(s.mx, s.my):
				s.theme = (s.theme + 1) % len(s.themes)
			default:
				s.flash = 1
			}
		case terminal.EventKey:
			switch {
			case ev.Key == terminal.KeyNone && !s.paused:
				s.t += tick.Seconds()
			case ev.Key == terminal.KeyCtrlC, ev.Rune == 'q':
				return
			case ev.Rune == ' ':
				s.paused = !s.paused
			case ev.Rune == 't', ev.Rune == 'T':
				s.theme = (s.theme + 1) % len(s.themes)
			}
		}
	}
}

// show is the screen: its theme, its clock, the three canvases and where the
// buttons were last drawn
type show struct {
	term   terminal.Terminal
	cells  []terminal.Cell
	names  []string
	themes []tui.Theme
	theme  int

	t      float64 // seconds the pictures have run
	paused bool
	mx, my int     // the mouse's cell, mx -1 before it first moved
	flash  float64 // what is left of a click's flash, 1 as it starts

	pixels canvas.Pixels
	dots   canvas.Braille
	light  canvas.Light

	pause, next tui.Region
}

func (s *show) draw() {
	w, h := s.term.Size()
	if w <= 0 || h <= 0 {
		return
	}
	if len(s.cells) != w*h {
		s.cells = make([]terminal.Cell, w*h)
	}
	th := s.themes[s.theme]
	root := tui.NewRegion(s.cells, w, 0, 0, w, h)
	root.FillStyle(th.Text.Opaque())

	// The panel keeps its width and the pictures share what is left
	panel, rest := tui.Dock(root, tui.SideRight, min(panelW, w/3))
	in := panel.Pane(tui.PaneOpts{Title: "canvas", Theme: th})
	y := in.TextBlockStyled(0, 0, "Half blocks, braille and light, each on a region of its own.", th.Muted) + 1
	s.pause = in.Button(0, y, "Space pause", tui.ButtonOpts{Focused: s.paused, Theme: th})
	s.next = in.Button(0, y+2, "T theme "+s.names[s.theme], tui.ButtonOpts{Theme: th})
	in.TextStyled(0, y+4, "q quits", th.Muted)

	panes := tui.SplitHEqual(rest, 3, 0)
	s.plasma(panes[0].Pane(tui.PaneOpts{Title: "pixels", Theme: th}))
	s.curve(panes[1].Pane(tui.PaneOpts{Title: "braille", Theme: th}), th)
	s.glow(panes[2].Pane(tui.PaneOpts{Title: "light", Focused: s.flash > 0, Theme: th}), th)

	s.term.Flush(s.cells, w, h)
}

// plasma colors every pixel from waves that cross: a pixel is half a cell
// high, so a picture on half blocks keeps its shape
func (s *show) plasma(r tui.Region) {
	p := &s.pixels
	p.Fit(r.W, r.H)
	for y := range p.H {
		for x := range p.W {
			fx, fy := float64(x)/8, float64(y)/8
			v := math.Sin(fx+s.t) + math.Sin(fy-s.t/2) + math.Sin((fx+fy+s.t)/2) + math.Sin(math.Hypot(fx-4, fy-3)-s.t)
			p.P[y*p.W+x] = color.NavyBlue.Lerp(color.PaleGold, (v+4)/8).Lerp(color.Coral, max(v, 0)/4)
		}
	}
	p.Draw(r)
}

// curve draws a figure that turns, in dots over the text beneath it
func (s *show) curve(r tui.Region, th tui.Theme) {
	r.TextBlockStyled(0, 0, prose, th.Muted)
	d := &s.dots
	d.Fit(r.W, r.H)
	d.Clear()
	at := func(i int) (x, y int) {
		a := float64(i) * math.Pi / 180
		return int(float64(d.W-1) * (1 + math.Sin(3*a+s.t)) / 2), int(float64(d.H-1) * (1 + math.Sin(2*a)) / 2)
	}
	x0, y0 := at(0)
	for i := 1; i <= 360; i++ {
		x, y := at(i)
		d.Line(x0, y0, x, y, color.CeruleanBlue.Lerp(color.EmeraldGreen, float64(i)/360))
		x0, y0 = x, y
	}
	d.Draw(r)
}

// glow lights the text from the mouse, or from a point that wanders until the
// mouse comes; a click's flash fades with the light. Shine lights RGB colors
// alone, so a theme of palette colors or the terminal's own shows the layer.
func (s *show) glow(r tui.Region, th tui.Theme) {
	r.TextBlockStyled(0, 0, prose, th.Text)
	l := &s.light
	l.Fit(r.W, r.H)
	if !s.paused {
		l.Decay(0.25)
		s.flash = max(s.flash-0.1, 0)
	}
	x, y := float64(l.W)*(1+math.Sin(s.t))/2, float64(l.H)*(1+math.Cos(s.t*1.3))/2
	if r.Contains(s.mx, s.my) {
		x, y = float64(s.mx-r.X), float64(2*(s.my-r.Y))+0.5
	}
	l.Glow(x, y, 7+18*s.flash, color.PaleGold, 0.4+2*s.flash)
	if th.Text.Attr&(terminal.AttrFgColor|terminal.AttrBgColor) != 0 {
		l.Draw(r, nil)
		return
	}
	l.Shine(r)
}
