package app

// layout is the screen geometry: a header row, a body of file list and diff
// side by side, and a footer row.
type layout struct {
	w, h int

	bodyTop, bodyH int

	listW int // file list width
	diffX int // x of the diff pane
	diffW int

	// The diff pane has a one-row title; its rows start below it.
	diffTop, diffH int
}

func computeLayout(w, h int) layout {
	l := layout{w: w, h: h, bodyTop: 1, bodyH: max(h-2, 0)}
	l.listW = min(max(w*28/100, 22), 42)
	l.listW = min(l.listW, w/2)
	l.diffX = l.listW + 1
	l.diffW = max(w-l.diffX, 0)
	l.diffTop = l.bodyTop + 1
	l.diffH = max(l.bodyH-1, 0)
	return l
}

// inList reports whether a screen position is over the file list.
func (l layout) inList(x, y int) bool {
	return x >= 0 && x < l.listW && y >= l.bodyTop && y < l.bodyTop+l.bodyH
}

// inDiff reports whether a screen position is over the diff rows.
func (l layout) inDiff(x, y int) bool {
	return x >= l.diffX && x < l.diffX+l.diffW && y >= l.diffTop && y < l.diffTop+l.diffH
}
