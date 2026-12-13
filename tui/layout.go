package tui

// --- Centering ---

// Center returns a centered region of given size within outer
func Center(outer Region, w, h int) Region {
	x := (outer.W - w) / 2
	y := (outer.H - h) / 2
	return outer.Sub(x, y, w, h)
}

// --- Ratio-based splitting ---
// Ratios are normalized if they don't sum to 1.0

// SplitH splits region horizontally by ratios (0.0-1.0)
func SplitH(r Region, ratios ...float64) []Region {
	return splitRatios(r.W, ratios, func(at, n int) Region { return r.Sub(at, 0, n, r.H) })
}

// SplitV splits region vertically by ratios (0.0-1.0)
func SplitV(r Region, ratios ...float64) []Region {
	return splitRatios(r.H, ratios, func(at, n int) Region { return r.Sub(0, at, r.W, n) })
}

// splitRatios divides total cells by ratios, each boundary rounded to the
// nearest cell, so every part is within a cell of its share and none is lost
func splitRatios(total int, ratios []float64, part func(at, n int) Region) []Region {
	if len(ratios) == 0 {
		return nil
	}
	var sum, cum float64
	for _, f := range ratios {
		sum += f
	}
	if sum <= 0 {
		sum = 1
	}
	parts := make([]Region, len(ratios))
	at := 0
	for i, f := range ratios {
		cum += f
		end := total
		if i < len(ratios)-1 {
			end = min(max(int(float64(total)*cum/sum+0.5), at), total)
		}
		parts[i] = part(at, end-at)
		at = end
	}
	return parts
}

// --- Fixed-size splitting ---

// SplitHFixed splits with fixed left width, rest to right
func SplitHFixed(r Region, leftW int) (left, right Region) {
	if leftW > r.W {
		leftW = r.W
	}
	if leftW < 0 {
		leftW = 0
	}
	left = r.Sub(0, 0, leftW, r.H)
	right = r.Sub(leftW, 0, r.W-leftW, r.H)
	return
}

// SplitVFixed splits with fixed top height, rest to bottom
func SplitVFixed(r Region, topH int) (top, bottom Region) {
	if topH > r.H {
		topH = r.H
	}
	if topH < 0 {
		topH = 0
	}
	top = r.Sub(0, 0, r.W, topH)
	bottom = r.Sub(0, topH, r.W, r.H-topH)
	return
}

// --- Equal splitting ---

// SplitHEqual splits region into n equal-width columns
// gap specifies spacing between columns (e.g., 1 for divider lines)
// Returns n regions positioned with gaps between them
func SplitHEqual(r Region, n, gap int) []Region {
	if n <= 0 {
		return nil
	}
	parts := make([]Region, 0, n)
	equalParts(r.W, n, gap, func(at, size int) { parts = append(parts, r.Sub(at, 0, size, r.H)) })
	return parts
}

// SplitVEqual splits region into n equal-height rows
// gap specifies spacing between rows
func SplitVEqual(r Region, n, gap int) []Region {
	if n <= 0 {
		return nil
	}
	parts := make([]Region, 0, n)
	equalParts(r.H, n, gap, func(at, size int) { parts = append(parts, r.Sub(0, at, r.W, size)) })
	return parts
}

// equalParts calls part with the offset and size of n equal parts of total,
// gap apart, the first ones a cell larger where it does not divide evenly
func equalParts(total, n, gap int, part func(at, size int)) {
	avail := max(total-gap*(n-1), n)
	at := 0
	for i := range n {
		size := avail / n
		if i < avail%n {
			size++
		}
		part(at, size)
		at += size + gap
	}
}

// --- Grid layout ---

// Columns calculates how many columns fit in width
func Columns(availableW, itemW, gap int) int {
	if itemW <= 0 {
		return 0
	}
	if availableW < itemW {
		return 0
	}
	if itemW+gap <= 0 { // gaps that overlap the items fit only one
		return 1
	}
	// First item has no gap, subsequent items need gap + itemW
	cols := 1 + (availableW-itemW)/(itemW+gap)
	if cols < 0 {
		cols = 0
	}
	return cols
}

// GridLayout returns a grid of equally sized regions
func GridLayout(r Region, cols, rows, gapX, gapY int) []Region {
	if cols <= 0 || rows <= 0 {
		return nil
	}

	cellW := (r.W - gapX*(cols-1)) / cols
	cellH := (r.H - gapY*(rows-1)) / rows

	if cellW < 1 {
		cellW = 1
	}
	if cellH < 1 {
		cellH = 1
	}

	regions := make([]Region, cols*rows)
	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			x := col * (cellW + gapX)
			y := row * (cellH + gapY)
			regions[row*cols+col] = r.Sub(x, y, cellW, cellH)
		}
	}

	return regions
}

// --- Divider positioning ---

// DividerPositions returns X coordinates for vertical dividers between equal columns
// Use with VLine to draw dividers in gaps created by SplitHEqual
func DividerPositions(regionW, n, gap int) []int {
	return dividers(regionW, n, gap)
}

// HDividerPositions returns Y coordinates for horizontal dividers between equal rows
func HDividerPositions(regionH, n, gap int) []int {
	return dividers(regionH, n, gap)
}

// dividers returns the first cell of each gap between n equal parts of total
func dividers(total, n, gap int) []int {
	if n <= 1 || gap <= 0 {
		return nil
	}
	at := make([]int, 0, n)
	equalParts(total, n, gap, func(start, size int) { at = append(at, start+size) })
	return at[:n-1]
}

// --- Responsive utilities ---

// Breakpoints should be in descending order

// BreakpointH returns index of first breakpoint <= w, returns len(breakpoints) if w is less than all breakpoints
func BreakpointH(w int, breakpoints ...int) int {
	for i, bp := range breakpoints {
		if w >= bp {
			return i
		}
	}
	return len(breakpoints)
}
