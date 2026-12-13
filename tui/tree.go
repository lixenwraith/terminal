package tui

import (
	"slices"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal"
)

// ExpandIcon chars
const (
	IconExpanded  = '▼'
	IconCollapsed = '▶'
	IconBullet    = '•'
)

// ExpandIconRune returns appropriate expand/collapse indicator
func ExpandIconRune(expanded bool) rune {
	if expanded {
		return IconExpanded
	}
	return IconCollapsed
}

// TreeLineMode specifies connector line rendering
type TreeLineMode uint8

const (
	TreeLinesNone   TreeLineMode = iota // Indent only, no lines
	TreeLinesSimple                     // │ continuation, └ for last
)

// TreeNode represents a node in a hierarchical tree
type TreeNode struct {
	Key        string // Unique identifier for expansion state
	Label      string // Display text
	Icon       rune   // Custom icon, 0 = auto (▶/▼ for expandable, • for leaf)
	IconFg     color.RGB
	Expandable bool       // Has children
	Expanded   bool       // Currently expanded
	Depth      int        // Nesting level (0 = root)
	Check      CheckState // Optional checkbox, CheckNone to skip
	CheckFg    color.RGB
	Style      Style // Text styling
	Data       any   // Application payload

	Suffix      string    // Secondary text after label (e.g., "(5 files)")
	SuffixStyle Style     // Styling for suffix, zero = dimmed version of Style
	Badge       rune      // Icon between checkbox and label (e.g., '★'), 0 = none
	BadgeFg     color.RGB // Badge color
}

// TreeOpts configures tree rendering
type TreeOpts struct {
	CursorBg    color.RGB
	DefaultBg   color.RGB
	IndentWidth int // Cells per depth, default 2
	IconWidth   int // Width for icon column, default 2
	LineMode    TreeLineMode
	LineFg      color.RGB
}

// DefaultTreeOpts returns sensible defaults
func DefaultTreeOpts() TreeOpts {
	return TreeOpts{
		IndentWidth: 2,
		IconWidth:   2,
		LineMode:    TreeLinesNone,
		LineFg:      color.RGB{R: 80, G: 80, B: 100},
	}
}

// Tree renders hierarchical tree nodes within region, returns number of rows rendered
// Nodes must be pre-flattened (only visible/expanded nodes included)
func (r Region) Tree(nodes []TreeNode, cursor, scroll int, opts TreeOpts) int {
	if scroll < 0 { // the rows before the first node are blank
		r, scroll = r.Sub(0, -scroll, r.W, r.H+scroll), 0
	}
	if r.H < 1 || scroll >= len(nodes) {
		return 0
	}
	indentW, iconW := opts.IndentWidth, opts.IconWidth
	if indentW < 1 {
		indentW = 2
	}
	if iconW < 1 {
		iconW = 2
	}
	lineFg := opts.LineFg
	if lineFg == (color.RGB{}) {
		lineFg = DefaultTheme.Border.Fg
	}

	end := scroll + min(r.H, len(nodes)-scroll)
	var more treeMore
	if opts.LineMode == TreeLinesSimple {
		var buf [64]int
		more = newTreeMore(buf[:], nodes, scroll, end)
	}
	// Rows are drawn last to first, so the connectors of each row follow
	// from the nodes after it
	for i := end - 1; i >= scroll; i-- {
		node, y := &nodes[i], i-scroll
		bg := opts.DefaultBg
		if i == cursor {
			bg = opts.CursorBg
		}
		r.run(0, y, r.W, ' ', Style{Bg: bg})

		lines := Style{Fg: lineFg, Bg: bg}
		x := node.Depth * indentW
		if more != nil && node.Depth > 0 {
			for d := range node.Depth - 1 {
				if more.at(d) {
					r.CellStyled(d*indentW, y, '│', lines)
				}
			}
			branch := '└'
			if more.at(node.Depth) {
				branch = '├'
			}
			r.CellStyled(x-indentW, y, branch, lines)
			r.run(x-indentW+1, y, indentW-1, '─', lines)
		}
		more.step(node.Depth)

		icon, iconFg := node.Icon, node.IconFg
		if icon == 0 {
			icon = IconBullet
			if node.Expandable {
				icon = ExpandIconRune(node.Expanded)
			}
		}
		if iconFg == (color.RGB{}) {
			iconFg = lineFg
		}
		r.CellStyled(x, y, icon, Style{Fg: iconFg, Bg: bg})
		x += iconW

		// A mark with no color of its own takes the label's, color bits and all
		fg := Style{Fg: node.Style.Fg, Bg: bg, Attr: node.Style.Attr & terminal.AttrFgColor}
		if node.Check != CheckNone || node.CheckFg != (color.RGB{}) {
			st := fg
			if node.CheckFg != (color.RGB{}) {
				st = Style{Fg: node.CheckFg, Bg: bg}
			}
			r.check(x, y, node.Check, st)
			x += 4
		}
		if node.Badge != 0 {
			st := fg
			if node.BadgeFg != (color.RGB{}) {
				st = Style{Fg: node.BadgeFg, Bg: bg}
			}
			r.CellStyled(x, y, node.Badge, st)
			x += 2
		}

		// The label keeps its room before the suffix, a column short of the edge;
		// with no background of its own it shows the row's
		avail, labelW := r.W-x-1, RuneLen(node.Label)
		x = r.textCut(x, y, avail, node.Label, node.Style)
		if node.Suffix != "" && labelW <= avail {
			// By default a true color at half, a palette or the terminal's own color dimmed
			suffix := node.SuffixStyle
			if suffix.Fg == (color.RGB{}) && suffix.Attr&terminal.AttrFgColor == 0 {
				fg := node.Style
				if fg.Attr&terminal.AttrFgColor == 0 {
					suffix.Fg = color.RGB{R: fg.Fg.R / 2, G: fg.Fg.G / 2, B: fg.Fg.B / 2}
				} else {
					suffix.Fg, suffix.Attr = fg.Fg, suffix.Attr|fg.Attr&terminal.AttrFgColor|terminal.AttrDim
				}
			}
			r.textCut(x, y, avail-labelW, node.Suffix, suffix)
		}
	}
	return end - scroll
}

// treeMore holds, for each depth, the depth of the first node after the row
// being drawn at or above it, -1 for none: the ancestor at depth d has a
// later sibling where that node is at d
type treeMore []int

// newTreeMore holds the nodes after row last-1 in buf where it fits,
// scanning on only until a node at depth 0 settles every depth; no row in
// [first, last) asks about a depth deeper than its own
func newTreeMore(buf []int, nodes []TreeNode, first, last int) treeMore {
	deep := 0
	for i := first; i < last; i++ {
		deep = max(deep, nodes[i].Depth+1)
	}
	m := treeMore(slices.Grow(buf[:0], deep)[:deep])
	m.fill(-1)
	for i, low := last, deep; i < len(nodes) && low > 0; i++ {
		if d := nodes[i].Depth; d < low {
			m[max(d, 0):low].fill(d)
			low = max(d, 0)
		}
	}
	return m
}

func (m treeMore) fill(d int) {
	for i := range m {
		m[i] = d
	}
}

// at reports whether the node or ancestor at depth d has a later sibling
func (m treeMore) at(d int) bool { return m[d] == d }

// step moves to the row before, past a node at depth d
func (m treeMore) step(d int) {
	if s := max(d, 0); s < len(m) {
		m[s:].fill(d)
	}
}

// --- Navigation helpers ---

// FindParentIndex returns index of parent node for node at idx, or -1 if root
func FindParentIndex(nodes []TreeNode, idx int) int {
	if idx <= 0 || idx >= len(nodes) {
		return -1
	}
	targetDepth := nodes[idx].Depth - 1
	if targetDepth < 0 {
		return -1
	}
	for i := idx - 1; i >= 0; i-- {
		if nodes[i].Depth == targetDepth {
			return i
		}
	}
	return -1
}

// FindFirstChildIndex returns index of first child for node at idx, or -1 if none
func FindFirstChildIndex(nodes []TreeNode, idx int) int {
	if idx < 0 || idx >= len(nodes)-1 {
		return -1
	}
	if !nodes[idx].Expandable || !nodes[idx].Expanded {
		return -1
	}
	childDepth := nodes[idx].Depth + 1
	if idx+1 < len(nodes) && nodes[idx+1].Depth == childDepth {
		return idx + 1
	}
	return -1
}

// FindNextSiblingIndex returns index of next sibling at same depth, or -1
func FindNextSiblingIndex(nodes []TreeNode, idx int) int {
	if idx < 0 || idx >= len(nodes) {
		return -1
	}
	depth := nodes[idx].Depth
	for i := idx + 1; i < len(nodes); i++ {
		if nodes[i].Depth < depth {
			return -1 // Went up, no more siblings
		}
		if nodes[i].Depth == depth {
			return i
		}
	}
	return -1
}

// FindPrevSiblingIndex returns index of previous sibling at same depth, or -1
func FindPrevSiblingIndex(nodes []TreeNode, idx int) int {
	if idx <= 0 || idx >= len(nodes) {
		return -1
	}
	depth := nodes[idx].Depth
	for i := idx - 1; i >= 0; i-- {
		if nodes[i].Depth < depth {
			return -1 // Went up, no more siblings
		}
		if nodes[i].Depth == depth {
			return i
		}
	}
	return -1
}

// TreeBuilder helps construct flattened visible node list from hierarchical data
type TreeBuilder struct {
	nodes     []TreeNode
	expansion *TreeExpansion
}

// NewTreeBuilder creates a builder with expansion state
func NewTreeBuilder(expansion *TreeExpansion) *TreeBuilder {
	return &TreeBuilder{
		expansion: expansion,
	}
}

func (b *TreeBuilder) Reset() {
	b.nodes = b.nodes[:0]
}

// Add adds a node if visible (parent expanded)
// parentExpanded should be true for root-level nodes
func (b *TreeBuilder) Add(node TreeNode, parentExpanded bool) {
	if !parentExpanded {
		return
	}
	node.Expanded = b.expansion.IsExpanded(node.Key)
	b.nodes = append(b.nodes, node)
}

func (b *TreeBuilder) Nodes() []TreeNode {
	return b.nodes
}

// TreeState manages navigation state for a tree
type TreeState struct {
	Cursor  int
	Scroll  int
	Visible int // Viewport height
}

func NewTreeState(visible int) *TreeState {
	return &TreeState{
		Visible: visible,
	}
}

// MoveCursor moves the cursor by delta, clamped to the nodes
func (t *TreeState) MoveCursor(delta, total int) {
	t.Cursor = ClampCursor(t.Cursor+delta, total)
	t.AdjustScroll(total)
}

// AdjustScroll scrolls the cursor into view
func (t *TreeState) AdjustScroll(total int) {
	if t.Visible > 0 {
		t.Scroll = AdjustScroll(t.Cursor, t.Scroll, t.Visible, total)
	}
}

func (t *TreeState) JumpStart() {
	t.Cursor = 0
	t.Scroll = 0
}

// JumpEnd moves the cursor to the last node, if any
func (t *TreeState) JumpEnd(total int) {
	if total > 0 {
		t.Cursor = total - 1
	}
	t.AdjustScroll(total)
}

// PageUp moves the cursor up half a viewport
func (t *TreeState) PageUp(total int) {
	t.MoveCursor(-PageDelta(t.Visible), total)
}

// PageDown moves the cursor down half a viewport
func (t *TreeState) PageDown(total int) {
	t.MoveCursor(PageDelta(t.Visible), total)
}

func (t *TreeState) SetVisible(visible int) {
	t.Visible = visible
}

// TreeExpansion manages expand/collapse state
type TreeExpansion struct {
	State map[string]bool
}

func NewTreeExpansion() *TreeExpansion {
	return &TreeExpansion{
		State: make(map[string]bool),
	}
}

func (e *TreeExpansion) IsExpanded(key string) bool {
	return e.State[key]
}

func (e *TreeExpansion) SetExpanded(key string, expanded bool) {
	e.State[key] = expanded
}

func (e *TreeExpansion) Toggle(key string) bool {
	e.State[key] = !e.State[key]
	return e.State[key]
}

func (e *TreeExpansion) Expand(key string) {
	e.State[key] = true
}

func (e *TreeExpansion) Collapse(key string) {
	e.State[key] = false
}

// ExpandAll expands each of keys
func (e *TreeExpansion) ExpandAll(keys []string) {
	for _, k := range keys {
		e.State[k] = true
	}
}

// CollapseAll collapses every key, keeping it known
func (e *TreeExpansion) CollapseAll() {
	for k := range e.State {
		e.State[k] = false
	}
}

// Clear forgets every key
func (e *TreeExpansion) Clear() {
	e.State = make(map[string]bool)
}
