package app

// Smallest sizes the reviewer can drag or key the panes down to.
const (
	minListW = 12 // file list
	minDiffW = 24 // diff pane, so it never vanishes beside a wide list
	minColW  = 12 // one side-by-side column

	listStep  = 2   // cells per < or > press
	splitStep = 50  // permille of the pane per - or = press
	splitHalf = 500 // permille: the default, equal columns
)

// sizes is what the reviewer chose about pane widths. It lives for the
// session and is applied to every layout, so it survives resizes.
type sizes struct {
	listW  int  // file list width in cells; 0 is the default width
	hidden bool // the file list is hidden
	split  int  // old column's share of the diff pane in permille; 0 is half

	graphH      int  // branch graph panel height in rows with its title; 0 is half the pane
	graphHidden bool // the branch graph panel is hidden
}

// layout is the screen geometry: a header row, a body of file list and diff
// side by side, and a footer row.
type layout struct {
	w, h int

	bodyTop, bodyH int

	// The file list pane is split: the file list on top (listH rows) and, when
	// there is room, the branch graph below it (graphH rows, the first of them
	// its title). graphH is 0 without a graph.
	listH, graphTop, graphH int

	listW int // file list width, 0 when hidden
	diffX int // x of the diff pane
	diffW int
	leftW int // old column width in the side-by-side view

	// The diff pane has a one-row title; its rows start below it.
	diffTop, diffH int
}

func computeLayout(w, h int) layout { return layoutFor(w, h, sizes{}) }

// layoutFor computes the geometry for a window and the reviewer's sizes.
func layoutFor(w, h int, sz sizes) layout {
	l := layout{w: w, h: h, bodyTop: 1, bodyH: max(h-2, 0)}
	l.listH = l.bodyH
	sep := 1
	switch {
	case sz.hidden:
		l.listW, sep = 0, 0
	case sz.listW > 0:
		lo := min(minListW, w/2)
		hi := max(w-1-minDiffW, lo)
		l.listW = min(max(sz.listW, lo), hi)
	default:
		l.listW = min(max(w*28/100, 22), 42)
		l.listW = min(l.listW, w/2)
	}
	l.diffX = l.listW + sep
	l.diffW = max(w-l.diffX, 0)
	l.leftW = leftWidth(l.diffW, sz.split)
	l.diffTop = l.bodyTop + 1
	l.diffH = max(l.bodyH-1, 0)
	return l
}

// Smallest heights of the two halves of the file list pane.
const (
	minFilesH = 4 // file list rows
	minGraphH = 6 // graph rows including its title
)

// withGraph splits the file list pane to make room for the branch graph panel.
// h is the reviewer's chosen height of the panel (0 is half the pane). The
// panel is left out when the list is hidden or the pane cannot hold both
// halves at their minimum.
func (l layout) withGraph(h int) layout {
	if !l.hasList() || l.bodyH < minFilesH+minGraphH {
		return l
	}
	if h <= 0 {
		h = l.bodyH / 2
	}
	h = min(max(h, minGraphH), l.bodyH-minFilesH)
	l.graphH = h
	l.listH = l.bodyH - h
	l.graphTop = l.bodyTop + l.listH
	return l
}

// hasGraph reports whether the branch graph panel is on screen.
func (l layout) hasGraph() bool { return l.graphH > 0 }

// graphRows is the commit rows of the panel, below its title.
func (l layout) graphRows() int { return max(l.graphH-1, 0) }

// inGraph reports whether a screen position is over the graph's rows.
func (l layout) inGraph(x, y int) bool {
	return l.hasGraph() && x >= 0 && x < l.listW && y > l.graphTop && y < l.graphTop+l.graphH
}

// onGraphDivider reports whether a position is on the graph's title row, the
// line between the file list and the graph.
func (l layout) onGraphDivider(x, y int) bool {
	return l.hasGraph() && x >= 0 && x < l.listW && y == l.graphTop
}

// leftWidth is the old column's width in a side-by-side pane of the given
// width: its share in permille (0 for half), kept so that neither column is
// narrower than minColW when the pane has room for two.
func leftWidth(diffW, permille int) int {
	room := max(diffW-1, 0) // the divider takes one cell
	half := room / 2
	if permille <= 0 || room < 2*minColW {
		return half
	}
	return min(max(room*permille/1000, minColW), room-minColW)
}

// permilleFor is the share of a diff pane that puts the old column's right
// edge at left cells; the inverse of leftWidth.
func permilleFor(diffW, left int) int {
	room := max(diffW-1, 1)
	return min(max((left*1000+room-1)/room, 1), 999) // rounded up so leftWidth returns left
}

// hasList reports whether the file list is on screen.
func (l layout) hasList() bool { return l.listW > 0 }

// inList reports whether a screen position is over the file list.
func (l layout) inList(x, y int) bool {
	return x >= 0 && x < l.listW && y >= l.bodyTop && y < l.bodyTop+l.listH
}

// onListDivider reports whether a screen position is on the line between the
// file list and the diff.
func (l layout) onListDivider(x, y int) bool {
	return l.hasList() && x == l.listW && y >= l.bodyTop && y < l.bodyTop+l.bodyH
}

// onColDivider reports whether a position is on the line between the old and
// new columns of the side-by-side diff.
func (l layout) onColDivider(x, y int) bool {
	return x == l.diffX+l.leftW && y >= l.diffTop && y < l.diffTop+l.diffH
}

// inDiff reports whether a screen position is over the diff rows.
func (l layout) inDiff(x, y int) bool {
	return x >= l.diffX && x < l.diffX+l.diffW && y >= l.diffTop && y < l.diffTop+l.diffH
}
