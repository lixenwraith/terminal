package main

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
	"github.com/lixenwraith/terminal/tui"
)

// --- palettes ---------------------------------------------------------------

// palette is a theme and the styles of fv's own that no role of it holds
type palette struct {
	name                                string
	th                                  tui.Theme
	badge, badge2                       tui.Style // the browser's and the hex view's marks, the byte cursor
	second                              tui.Style // a value that stands out
	dir, link, exec                     tui.Style // entries by kind
	hexNull, hexSpace, hexCtrl, hexHigh tui.Style // bytes by kind; a printable one is the theme's Text
	match, matchCur                     tui.Style // surfaces: a search match, the one the cursor is on
}

// scheme is a color scheme as its author lists it
type scheme struct {
	name                                string
	bg, fg, raised, cursor, input, bar  color.RGB
	muted, border, accent, second       color.RGB
	ok, warn, err, link                 color.RGB
	hexNull, hexSpace, hexCtrl, hexHigh color.RGB
	match, matchCur                     color.RGB
}

func rgb(r, g, b uint8) color.RGB { return color.RGB{R: r, G: g, B: b} }

var schemes = []scheme{
	{
		name: "tokyonight",
		bg:   rgb(26, 27, 38), fg: rgb(192, 202, 245), raised: rgb(35, 36, 48), cursor: rgb(45, 50, 80), input: rgb(31, 32, 46), bar: rgb(22, 22, 30),
		muted: rgb(86, 95, 137), border: rgb(59, 66, 97), accent: rgb(122, 162, 247), second: rgb(187, 154, 247),
		ok: rgb(158, 206, 106), warn: rgb(224, 175, 104), err: rgb(247, 118, 142), link: rgb(125, 207, 255),
		hexNull: rgb(65, 72, 104), hexSpace: rgb(125, 207, 255), hexCtrl: rgb(187, 154, 247), hexHigh: rgb(255, 158, 100),
		match: rgb(40, 70, 45), matchCur: rgb(60, 110, 60),
	},
	{
		name: "onedark",
		bg:   rgb(40, 44, 52), fg: rgb(171, 178, 191), raised: rgb(47, 52, 63), cursor: rgb(62, 68, 81), input: rgb(33, 37, 43), bar: rgb(33, 37, 43),
		muted: rgb(92, 99, 112), border: rgb(76, 82, 99), accent: rgb(97, 175, 239), second: rgb(198, 120, 221),
		ok: rgb(152, 195, 121), warn: rgb(229, 192, 123), err: rgb(224, 108, 117), link: rgb(86, 182, 194),
		hexNull: rgb(73, 80, 94), hexSpace: rgb(86, 182, 194), hexCtrl: rgb(198, 120, 221), hexHigh: rgb(209, 154, 102),
		match: rgb(45, 70, 45), matchCur: rgb(70, 110, 60),
	},
}

// palettes are the schemes, then tui's own themes, which draw fv on a
// terminal of any color tier
var palettes = func() (ps []palette) {
	for _, c := range schemes {
		ink := func(fg color.RGB) tui.Style { return tui.Style{Fg: fg} }
		ps = append(ps, palette{
			name: c.name,
			th: tui.Theme{
				Text: tui.Style{Fg: c.fg, Bg: c.bg}, Muted: ink(c.muted), Accent: tui.Style{Fg: c.accent, Attr: terminal.AttrBold},
				Error: ink(c.err), Success: ink(c.ok), Warning: ink(c.warn), Border: ink(c.border), Focus: ink(c.accent),
				Selected: tui.Style{Bg: c.cursor}, Idle: tui.Style{Bg: c.raised}, Input: tui.Style{Bg: c.input},
				Raised: tui.Style{Fg: c.fg, Bg: c.raised}, Bar: tui.Style{Fg: c.fg, Bg: c.bar},
				Cursor: tui.Style{Fg: c.bg, Bg: c.fg}, Button: tui.Style{Fg: c.fg, Bg: c.cursor}, ButtonFocus: tui.Style{Fg: c.bg, Bg: c.accent},
			}.Full(),
			badge:  tui.Style{Fg: c.bg, Bg: c.accent, Attr: terminal.AttrBold},
			badge2: tui.Style{Fg: c.bg, Bg: c.second, Attr: terminal.AttrBold},
			second: ink(c.second), dir: tui.Style{Fg: c.accent, Attr: terminal.AttrBold}, link: ink(c.link), exec: ink(c.ok),
			hexNull: ink(c.hexNull), hexSpace: ink(c.hexSpace), hexCtrl: ink(c.hexCtrl), hexHigh: ink(c.hexHigh),
			match: tui.Style{Bg: c.match}, matchCur: tui.Style{Bg: c.matchCur},
		})
	}
	for name, th := range tui.Themes() {
		ps = append(ps, palette{
			name: name, th: th, badge: th.ButtonFocus, badge2: th.Button,
			second: th.Warning, dir: th.Accent, link: th.Warning, exec: th.Success,
			hexNull: th.Muted, hexSpace: th.Accent, hexCtrl: th.Warning, hexHigh: th.Error,
			match: th.Idle, matchCur: th.Selected,
		})
	}
	return ps
}()

func (a *appState) pal() palette { return palettes[a.themeIdx] }

// pulse is the list border's ink, breathing from the theme's Border toward
// its Focus on the 10 fps clock. A palette's or the terminal's own color has
// no shade between, so it rests in Focus; out of focus the border is Border.
func (a *appState) pulse(th tui.Theme) tui.Style {
	switch {
	case a.unfocused:
		return th.Border
	case (th.Border.Attr|th.Focus.Attr)&terminal.AttrFgColor != 0:
		return th.Focus
	}
	t := 0.35 + 0.35*math.Sin(float64(a.frame)*0.35)
	return tui.Style{Fg: th.Border.Fg.Lerp(th.Focus.Fg, t)}
}

// with is s with attr added
func with(s tui.Style, attr terminal.Attr) tui.Style {
	s.Attr |= attr
	return s
}

// faint is the ink of what only orients: offsets, line numbers, empty notes
func (p palette) faint() tui.Style { return with(p.th.Muted, terminal.AttrDim) }

// --- top-level frame --------------------------------------------------------

func (a *appState) render() {
	w, h := a.width, a.height
	if w < 4 || h < 3 {
		return
	}
	p := a.pal()
	cells := make([]terminal.Cell, w*h)
	root := tui.NewRegion(cells, w, 0, 0, w, h)
	root.FillStyle(p.th.Text)

	if w < 60 || h < 12 {
		root.TextFit(0, h/2, w, "terminal too small (need ≥60x12) — q quits", tui.AlignCenter, with(p.th.Warning, terminal.AttrBold))
		a.term.Flush(cells, w, h)
		return
	}

	header, rest := tui.Dock(root, tui.SideTop, 1)
	footer, rest := tui.Dock(rest, tui.SideBottom, 1)
	status, body := tui.Dock(rest, tui.SideBottom, 1)

	if a.view == viewHex {
		a.renderHexHeader(header)
		a.renderHexBody(body)
		a.renderHexStatus(status)
		a.renderFooter(footer, hexHints)
	} else {
		a.refreshPreview()
		a.renderHeader(header)
		a.renderBrowse(body)
		a.renderBrowseStatus(status)
		a.renderFooter(footer, browseHints)
	}

	switch a.overlay {
	case ovPrompt:
		a.renderPrompt(footer) // command line replaces footer row
	case ovConfirm:
		root.ConfirmDialog(a.confirm, tui.ConfirmOpts{
			Title: "Confirm", Message: a.confirmMsg,
			YesLabel: "Delete", NoLabel: "Keep", Destructive: true, Theme: p.th,
		})
	case ovHelp:
		a.renderHelp(root)
	}

	if a.toast.Visible {
		opts := a.toast.Opts
		opts.Theme = p.th
		root.Toast(opts)
	}
	a.term.Flush(cells, w, h)
}

// --- header / footer / status ----------------------------------------------

func (a *appState) renderHeader(r tui.Region) {
	p := a.pal()
	hidden := "off"
	if a.br.showHidden {
		hidden = "on"
	}
	pos := "0/0"
	if n := len(a.br.view); n > 0 {
		pos = fmt.Sprintf("%d/%d", a.br.cursor+1, n)
	}
	r.StatusBar(0, []tui.BarSection{
		{Label: "theme", Value: p.name, ValueStyle: p.second, Priority: 0},
		{Label: "sort", Value: a.br.sortBy.String(), Priority: 1},
		{Label: "dot", Value: hidden, Priority: 1},
		{Label: "sel", Value: fmt.Sprintf("%d", len(a.br.marks)), ValueStyle: p.exec, Priority: 2},
		{Value: pos, ValueStyle: with(p.th.Bar, terminal.AttrBold), Priority: 3},
	}, tui.BarOpts{LabelGap: 1, Theme: p.th})
	// Over the bar, which fills its row
	r.TextStyled(1, 0, " fv ", p.badge)
	r.Spinner(6, 0, a.frame, p.th)
	r.TextStyled(8, 0, tailTruncate(a.br.cwd, r.W-40), with(p.th.Bar, terminal.AttrBold))
}

var browseHints = [][2]string{
	{"↵", "open"}, {"h/l", "nav"}, {"/", "filter"}, {"␣", "mark"},
	{"y", "yank"}, {"r", "ren"}, {"m", "mkdir"}, {"D", "del"},
	{"s", "sort"}, {".", "dot"}, {"T", "theme"}, {"?", "help"}, {"q/Q", "quit"},
}
var hexHints = [][2]string{
	{"hjkl", "move"}, {"0/$", "row"}, {"g/G", "ends"}, {"^D/^U", "half"},
	{"/", "search"}, {"n/N", "match"}, {"esc", "back"},
}

func (a *appState) renderFooter(r tui.Region, hints [][2]string) {
	p := a.pal()
	r.FillStyle(p.th.Bar)
	x := 1
	for _, h := range hints {
		key, label := " "+h[0]+" ", h[1]+"  "
		if x+tui.RuneLen(key)+tui.RuneLen(label) > r.W {
			break
		}
		r.TextStyled(x, 0, key, p.badge)
		x += tui.RuneLen(key)
		r.TextStyled(x, 0, label, p.th.Muted.On(p.th.Bar))
		x += tui.RuneLen(label)
	}
}

func (a *appState) renderBrowseStatus(r tui.Region) {
	p := a.pal()
	r.FillStyle(p.th.Bar)
	// size-distribution sparkline of current view (log scale)
	vals := make([]float64, 0, 40)
	for _, i := range a.br.view {
		if len(vals) == 40 {
			break
		}
		vals = append(vals, math.Log1p(float64(a.br.all[i].size)))
	}
	if len(vals) > 0 {
		r.TextStyled(1, 0, "sizes", p.faint().On(p.th.Bar))
		r.Sparkline(7, 0, min(40, len(vals)), vals, tui.SparklineOpts{Style: p.second.On(p.th.Bar)})
	}
	if a.br.filter != "" {
		r.TextStyled(50, 0, "/"+a.br.filter, with(p.th.Warning, terminal.AttrBold).On(p.th.Bar))
	}
	r.ScrollIndicator(0, a.br.scroll, a.geom.list.H, len(a.br.view), p.th)
}

// --- browser ----------------------------------------------------------------

func (a *appState) renderBrowse(r tui.Region) {
	cols := tui.SplitH(r, 0.18, 0.42, 0.40)
	a.renderParent(cols[0])
	a.renderList(cols[1])
	a.renderPreview(cols[2])
}

// renderParent lists the parent directory, the one fv is in as the cursor
// row of a list out of focus
func (a *appState) renderParent(r tui.Region) {
	p := a.pal()
	r.VLine(r.W-1, p.th.Glyphs.Line, p.th.Border)
	inner := r.Sub(0, 0, r.W-1, r.H)
	a.geom.parent = inner

	scroll := tui.AdjustScroll(a.br.parentSel, 0, inner.H, len(a.br.parent))
	shown := a.br.parent[scroll:min(scroll+inner.H, len(a.br.parent))]
	items := make([]tui.ListItem, len(shown))
	for i, e := range shown {
		items[i] = tui.ListItem{Text: e.name, TextStyle: p.th.Muted}
		if scroll+i == a.br.parentSel {
			items[i].TextStyle = p.dir
		}
	}
	inner.List(items, a.br.parentSel-scroll, 0, tui.ListOpts{IconWidth: 1, Idle: true, Theme: p.th})
}

func (a *appState) renderList(r tui.Region) {
	p := a.pal()
	// The pane is in focus throughout, its Focus ink the pulse's
	th := p.th
	th.Focus = a.pulse(th)
	content := r.Pane(tui.PaneOpts{Title: filepath.Base(a.br.cwd), Border: tui.LineRounded, Focused: true, Theme: th})
	if content.W < 12 || content.H < 1 {
		return
	}
	listR := content.Sub(0, 0, content.W-1, content.H) // reserve right col for scrollbar
	a.geom.list = listR

	b := &a.br
	b.scroll = tui.AdjustScroll(b.cursor, b.scroll, listR.H, len(b.view))

	if len(b.view) == 0 {
		msg := "empty"
		if b.filter != "" {
			msg = "no match for /" + b.filter
		}
		listR.TextFit(0, listR.H/2, listR.W, msg, tui.AlignCenter, p.faint())
	} else {
		items := make([]tui.ListItem, len(b.view))
		nameW := max(4, listR.W-15) // "[x] " + name + " " + 7-char size
		for vi, ei := range b.view {
			e := b.all[ei]
			st, suffix := p.th.Text.Transparent(), ""
			switch {
			case e.dir:
				st, suffix = p.dir, "/"
			case e.symlink:
				st, suffix = with(p.link, terminal.AttrItalic), "@"
			case e.mode&0o111 != 0:
				st, suffix = p.exec, "*"
			}
			if strings.HasPrefix(e.name, ".") {
				st.Attr |= terminal.AttrDim
			}
			sz := humanSize(e.size)
			if e.dir {
				sz = ""
			}
			text := padRight(tui.Truncate(e.name+suffix, nameW), nameW) + fmt.Sprintf(" %7s", sz)
			it := tui.ListItem{Text: text, TextStyle: st, Check: tui.CheckNone, CheckStyle: p.th.Muted}
			if b.marks[e.name] {
				it.Check, it.CheckStyle, it.TextStyle = tui.CheckFull, p.exec, with(p.exec, st.Attr&terminal.AttrStyle)
			}
			items[vi] = it
		}
		listR.List(items, b.cursor, b.scroll, tui.ListOpts{IconWidth: 1, Theme: p.th})
	}

	// Correct ScrollBar usage: 1-cell column at the right edge,
	// visible == track height, drawn at x=0 of that sub-region.
	sb := content.Sub(content.W-1, 0, 1, content.H)
	sb.ScrollBar(0, b.scroll, sb.H, len(b.view), tui.ScrollBarOpts{Theme: p.th})
}

// --- preview ----------------------------------------------------------------

func (a *appState) renderPreview(r tui.Region) {
	p := a.pal()
	// Out of focus, the pane's title is as quiet as its border
	th := p.th
	th.Accent = th.Muted
	content := r.Pane(tui.PaneOpts{Title: "preview", Theme: th})
	if content.H < 4 {
		return
	}
	pv := &a.pv

	// Info band: a strip on the theme's Raised, which the keys and values
	// are drawn over
	infoRows := 0
	if pv.info != nil {
		infoRows = 3
	}
	if infoRows > 0 {
		band := content.Sub(0, 0, content.W, infoRows)
		band.FillStyle(p.th.Raised)
		ks, vs := p.th.Muted, p.th.Raised.Transparent()
		band.KeyValue(0, "size", humanSize(pv.info.Size()), ks, vs, ':')
		band.KeyValue(1, "mode", pv.info.Mode().String(), ks, vs, ':')
		band.KeyValue(2, "mtime", pv.info.ModTime().Format("2006-01-02 15:04:05"), ks, vs, ':')
	}
	y := infoRows
	content.Divider(y, "", p.th.Glyphs.Line, p.th.Border)
	y++
	body := content.Sub(0, y, content.W, content.H-y)

	switch pv.kind {
	case pvErr:
		body.TextBlockStyled(1, 0, pv.errMsg, p.th.Error)
	case pvDir:
		rows := make([][]string, 0, min(len(pv.entries), body.H-1))
		for _, e := range pv.entries {
			if len(rows) == body.H-1 {
				break
			}
			n := e.name
			if e.dir {
				n += "/"
			}
			sz := humanSize(e.size)
			if e.dir {
				sz = ""
			}
			rows = append(rows, []string{n, sz, e.mtime.Format("01-02 15:04")})
		}
		body.Table([]string{"name", "size", "modified"}, rows, tui.TableOpts{
			AltRowStyle:  p.th.Raised,
			ColAligns:    []tui.Align{tui.AlignLeft, tui.AlignRight, tui.AlignRight},
			RowSeparator: p.th.Glyphs.Line,
			Theme:        p.th,
		})
	case pvText:
		gut := 5
		for i, line := range pv.lines {
			if i >= body.H {
				break
			}
			body.TextStyled(0, i, fmt.Sprintf("%4d", i+1), p.faint())
			body.TextStyled(gut, i, tui.Truncate(line, body.W-gut), p.th.Text)
		}
	case pvHex:
		a.renderHexRows(body, pv.raw, 0, hexBPR(body.W), -1)
	}
}

// --- hex viewer -------------------------------------------------------------

func hexBPR(w int) int {
	// 8 offset + 2 gap + bpr*3 hex + group gaps + 1 gap + bpr ascii
	if w >= 10+16*4+2 {
		return 16
	}
	return 8
}

func (a *appState) renderHexHeader(r tui.Region) {
	p := a.pal()
	r.FillStyle(p.th.Bar)
	r.TextStyled(1, 0, " hex ", p.badge2)
	r.TextStyled(7, 0, tailTruncate(a.hx.path, r.W-30), with(p.th.Bar, terminal.AttrBold))
	if a.hx.truncated {
		r.TextFit(0, 0, r.W, fmt.Sprintf("[truncated to %s] ", humanSize(hexLoadCap)), tui.AlignRight, with(p.th.Warning, terminal.AttrBold).On(p.th.Bar))
	}
}

func (a *appState) renderHexBody(r tui.Region) {
	p := a.pal()
	h := &a.hx
	h.bpr = hexBPR(r.W - 1)
	h.visRows = r.H
	a.hexEnsureVisible()

	body := r.Sub(0, 0, r.W-1, r.H)
	a.renderHexRows(body, h.data, h.scrollRow, h.bpr, h.cursor)

	totalRows := (len(h.data) + h.bpr - 1) / h.bpr
	sb := r.Sub(r.W-1, 0, 1, r.H)
	sb.ScrollBar(0, h.scrollRow, sb.H, totalRows, tui.ScrollBarOpts{Theme: p.th})

	if len(h.data) == 0 {
		body.TextFit(0, r.H/2, body.W, "empty file", tui.AlignCenter, p.faint())
	}
}

// renderHexRows is shared by preview (cursor=-1, no matches) and full view.
func (a *appState) renderHexRows(r tui.Region, data []byte, scrollRow, bpr, cursor int) {
	p := a.pal()
	h := &a.hx
	asciiX := 10 + bpr*3 + bpr/8
	for y := 0; y < r.H; y++ {
		base := (scrollRow + y) * bpr
		if base >= len(data) {
			break
		}
		r.TextStyled(0, y, fmt.Sprintf("%08x", base), p.faint())
		for i := 0; i < bpr; i++ {
			off := base + i
			hx := 10 + i*3 + i/8 // extra gap every 8 bytes
			if off >= len(data) {
				break
			}
			b := data[off]
			st := p.byteStyle(b)
			if cursor >= 0 && len(h.starts) > 0 { // match highlight (full view only)
				if mi, cur := a.matchAt(off); cur {
					st = st.On(p.matchCur)
				} else if mi {
					st = st.On(p.match)
				}
			}
			if off == cursor {
				st = p.badge
			}
			r.CellStyled(hx, y, hexDigit(b>>4), st)
			r.CellStyled(hx+1, y, hexDigit(b&0xf), st)

			ac := '·'
			if b >= 0x20 && b < 0x7f {
				ac = rune(b)
			}
			r.CellStyled(asciiX+i, y, ac, st)
		}
	}
}

func (a *appState) matchAt(off int) (in, current bool) {
	h := &a.hx
	i := sort.SearchInts(h.starts, off+1) - 1
	if i < 0 || off >= h.starts[i]+h.patLen {
		return false, false
	}
	return true, i == h.matchIdx
}

// byteStyle is the ink of a byte by its kind
func (p *palette) byteStyle(b byte) tui.Style {
	switch {
	case b == 0x00:
		return p.hexNull
	case b == 0x20 || b == 0x09 || b == 0x0a || b == 0x0d:
		return p.hexSpace
	case b < 0x20 || b == 0x7f:
		return p.hexCtrl
	case b >= 0x80:
		return p.hexHigh
	default:
		return p.th.Text.Transparent()
	}
}

func hexDigit(n byte) rune {
	if n < 10 {
		return rune('0' + n)
	}
	return rune('a' + n - 10)
}

func (a *appState) renderHexStatus(r tui.Region) {
	p := a.pal()
	r.FillStyle(p.th.Bar)
	h := &a.hx
	n := len(h.data)
	pct := 0
	if n > 1 {
		pct = h.cursor * 100 / (n - 1)
	}
	r.Gauge(1, 0, 22, pct, 100, p.th)

	valStr, off := "--", "--"
	if n > 0 {
		b := h.data[h.cursor]
		ch := "·"
		if b >= 0x20 && b < 0x7f {
			ch = string(rune(b))
		}
		valStr = fmt.Sprintf("0x%02x %3d 0b%08b '%s'", b, b, b, ch)
		off = fmt.Sprintf("0x%08x/%08x", h.cursor, n)
	}
	match := "-"
	if len(h.starts) > 0 {
		match = fmt.Sprintf("%d/%d", h.matchIdx+1, len(h.starts))
	}
	r.StatusBar(0, []tui.BarSection{
		{Label: "byte", Value: valStr, ValueStyle: with(p.second, terminal.AttrBold), Priority: 3},
		{Label: "match", Value: match, ValueStyle: p.exec, Priority: 2},
		{Label: "off", Value: off, Priority: 1},
	}, tui.BarOpts{LabelGap: 1, Theme: p.th})
}

// --- prompt / help / load frame ---------------------------------------------

func (a *appState) renderPrompt(r tui.Region) {
	prefix := map[promptKind]string{
		prFilter: "/", prRename: "rename: ", prMkdir: "mkdir: ", prHexSearch: "search: ",
	}[a.prompt]
	r.TextField(a.promptTF, tui.TextFieldOpts{Prefix: prefix, Focused: true, Placeholder: "…", Theme: a.pal().th})
}

func (a *appState) renderHelp(root tui.Region) {
	p := a.pal()
	pairs := [][2]string{
		{"j/k ↑/↓", "move"}, {"h/l ←/→", "parent / enter"}, {"Enter", "open dir · hex view file"},
		{"gg / G", "top / bottom"}, {"^D / ^U", "half page"}, {"/", "filter (live) · hex search"},
		{"Space", "mark"}, {"a / u", "mark all / clear"}, {"y", "yank paths"},
		{"r / m / D", "rename / mkdir / delete"}, {". / s", "hidden / sort"},
		{"n / N", "next / prev match (hex)"}, {"T", "theme"}, {"^L", "redraw"},
		{"q", "quit (writes lastdir)"}, {"Q", "quit + exec $SHELL in dir"},
	}
	h := len(pairs) + 4
	box := tui.Center(root, min(64, root.W-4), min(h, root.H-2))
	content := box.Modal(tui.ModalOpts{Title: "fv — keys", Hint: "any key closes", Border: tui.LineDouble, Theme: p.th})
	for i, kv := range pairs {
		content.KeyValue(i+1, kv[0], kv[1], p.th.Accent, p.th.Raised.Transparent(), ' ')
	}
}

// drawLoadFrame renders one determinate-progress frame during hex file load.
func (a *appState) drawLoadFrame(name string, frac float64) {
	w, h := a.width, a.height
	p := a.pal()
	cells := make([]terminal.Cell, w*h)
	root := tui.NewRegion(cells, w, 0, 0, w, h)
	root.FillStyle(p.th.Text)
	opts := tui.DefaultProgressOpts("Loading", name, tui.ProgressDeterminate)
	opts.Width = min(52, w-6)
	opts.Progress = frac
	opts.Frame = a.frame
	opts.Theme = p.th
	root.ProgressOverlay(opts)
	a.term.Flush(cells, w, h)
	a.frame++
}

func tailTruncate(s string, w int) string {
	if w < 4 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= w {
		return s
	}
	return "…" + string(rs[len(rs)-w+1:])
}
