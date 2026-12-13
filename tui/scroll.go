package tui

// AdjustScroll returns the scroll offset nearest scroll that keeps cursor in
// view, clamped as ClampScroll clamps it
func AdjustScroll(cursor, scroll, visible, total int) int {
	switch {
	case cursor < scroll:
		scroll = cursor
	case cursor >= scroll+visible:
		scroll = cursor - visible + 1
	}
	return ClampScroll(scroll, visible, total)
}

// ScrollPercent returns scroll position as 0-100 percentage
func ScrollPercent(scroll, visible, total int) int {
	if total <= visible {
		return 0
	}
	return min(max(scroll*100/(total-visible), 0), 100)
}

// ClampScroll ensures scroll offset is within valid range
func ClampScroll(scroll, visible, total int) int {
	return max(min(scroll, total-visible), 0)
}

// ClampCursor ensures cursor is within valid range
func ClampCursor(cursor, total int) int {
	return max(min(cursor, total-1), 0)
}

// PageDelta returns recommended page scroll amount
func PageDelta(visible int) int {
	return max(visible/2, 1)
}

// ScrollState tracks scroll position for a scrollable container
type ScrollState struct {
	Offset    int // First visible item index
	Total     int // Total item count
	Visible   int // Visible item count (viewport height)
	Selection int // Currently selected item, -1 if none
}

// NewScrollState creates initialized scroll state
func NewScrollState(total, visible int) *ScrollState {
	return &ScrollState{
		Total:     total,
		Visible:   visible,
		Selection: -1,
	}
}

// ScrollBy adjusts offset by delta, clamping to valid range
func (s *ScrollState) ScrollBy(delta int) {
	s.Offset += delta
	s.Clamp()
}

// ScrollTo sets offset to specific position
func (s *ScrollState) ScrollTo(pos int) {
	s.Offset = pos
	s.Clamp()
}

// EnsureVisible adjusts offset to make item at pos visible
func (s *ScrollState) EnsureVisible(pos int) {
	s.Offset = AdjustScroll(pos, s.Offset, s.Visible, s.Total)
}

// Clamp ensures offset is within valid range
func (s *ScrollState) Clamp() {
	s.Offset = ClampScroll(s.Offset, s.Visible, s.Total)
}

// PageUp scrolls up by half visible height
func (s *ScrollState) PageUp() {
	s.ScrollBy(-PageDelta(s.Visible))
}

// PageDown scrolls down by half visible height
func (s *ScrollState) PageDown() {
	s.ScrollBy(PageDelta(s.Visible))
}

// SetTotal updates total count and reclamps
func (s *ScrollState) SetTotal(total int) {
	s.Total = total
	s.Clamp()
	if s.Selection >= total {
		s.Selection = total - 1
	}
}

// SetVisible updates visible count and reclamps
func (s *ScrollState) SetVisible(visible int) {
	s.Visible = visible
	s.Clamp()
}

// AtTop returns true if scrolled to top
func (s *ScrollState) AtTop() bool {
	return s.Offset == 0
}

// AtBottom returns true if scrolled to bottom
func (s *ScrollState) AtBottom() bool {
	return s.Offset >= s.Total-s.Visible
}

// Select sets selection and ensures it's visible
func (s *ScrollState) Select(idx int) {
	s.Selection = min(max(idx, 0), s.Total-1) // -1 where there is nothing, as SetTotal leaves it
	s.EnsureVisible(s.Selection)
}

// SelectNext moves selection down
func (s *ScrollState) SelectNext() {
	if s.Selection < s.Total-1 {
		s.Selection++
		s.EnsureVisible(s.Selection)
	}
}

// SelectPrev moves selection up
func (s *ScrollState) SelectPrev() {
	if s.Selection > 0 {
		s.Selection--
		s.EnsureVisible(s.Selection)
	}
}
