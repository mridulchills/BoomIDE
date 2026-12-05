package branchgraph

import (
	"slices"

	"px0/internal/tui/engine"
)

// Cell is one character of a row's lane gutter, tagged with the history it
// belongs to so the renderer can colour it.
type Cell struct {
	R     rune
	Class engine.Class // "" for blank cells
}

// Row is the lane gutter of one commit: two cells per lane (the lane's own
// character and the one that joins it to its neighbour), the commit's node in
// lane Node. Gap is the gutter of the gap row after the commit, when one
// follows it (see Lines).
type Row struct {
	Cells []Cell
	Node  int
	Gap   []Cell
}

// maxLanes is how many lanes are drawn; commits in lanes past it lose their
// gutter so a wild history cannot push the subjects off the panel.
const maxLanes = 6

// lane is one column of the graph between two rows: the commit it expects next.
type lane struct {
	hash    string
	class   engine.Class
	pending bool // reserved for the checked-out branch before its tip is reached: draws nothing
}

func (l lane) free() bool { return l.hash == "" && !l.pending }

// Layout draws the lanes of g.Commits, one Row per commit in the same order,
// the way VS Code's Source Control Graph does: the checked-out branch keeps the
// leftmost lane, the base and the upstream take lanes to its right when their
// tips are not on the branch, and lanes join where histories meet: at the
// merge-base the branch's lane runs into the base's.
//
// A commit sits in the leftmost lane that expects it. Its first parent
// continues that lane; further parents (a merge) open or join other lanes.
// Lanes that expected the same commit join into the node's lane with a "╯".
// Every lane's colour is the class of the commit last drawn in it, except a
// lane a merge opens for a further parent, which takes that parent's class.
// A commit above the merge-base whose parent is not listed (its part was cut)
// continues to the merge-base, so its lane still meets the others there; a gap
// row in that lane stands for the commits left out.
func Layout(g engine.Graph) []Row {
	classOf := make(map[string]engine.Class, len(g.Commits))
	for _, c := range g.Commits {
		classOf[c.Hash] = c.Class
	}
	_, mbListed := classOf[g.MergeBase]
	gap := gaps(g)
	var lanes []lane
	if g.Head != "" {
		lanes = []lane{{hash: g.Head, class: engine.ClassHead, pending: true}}
	}
	rows := make([]Row, 0, len(g.Commits))
	width := 1
	for i, c := range g.Commits {
		before := lanes
		var expecting []int
		for j, l := range before {
			if l.hash == c.Hash {
				expecting = append(expecting, j)
			}
		}
		col := 0
		if len(expecting) > 0 {
			col = expecting[0]
		} else {
			col = firstFree(before, nil)
			for len(before) <= col {
				before = append(before, lane{})
			}
			before = append([]lane(nil), before...)
		}
		after := append([]lane(nil), before...)
		for _, j := range expecting {
			after[j] = lane{}
		}
		type link struct {
			to  int
			new bool // the lane is opened by this row
			cls engine.Class
		}
		var links []link
		for pi, p := range c.Parents {
			if _, listed := classOf[p]; !listed && mbListed && (c.Class != engine.ClassBase || c.Incoming) {
				p = g.MergeBase
			}
			cls := c.Class
			if pi > 0 {
				if pc, ok := classOf[p]; ok {
					cls = pc
				}
			}
			if pi == 0 {
				// The first parent always continues the node's lane, even when
				// another lane already expects it: both reach it and join there.
				after = grow(after, col)
				after[col] = lane{hash: p, class: cls}
				continue
			}
			if k := indexOf(after, p); k >= 0 {
				if k != col {
					links = append(links, link{to: k, cls: after[k].class})
				}
				continue
			}
			k := firstFree(before, after)
			after = grow(after, k)
			after[k] = lane{hash: p, class: cls}
			links = append(links, link{to: k, new: true, cls: cls})
		}

		n := max(len(before), len(after), col+1)
		cells := make([]Cell, 2*n)
		put := func(pos int, r rune, cls engine.Class) {
			old := cells[pos].R
			switch {
			case old == 0 || old == ' ':
				cells[pos] = Cell{r, cls}
			case r == '─' && old == '│':
				cells[pos] = Cell{'┼', cls}
			case r == '─':
				// a horizontal run passes over a junction: keep the junction
			case old == '─' || old == '│':
				cells[pos] = Cell{r, cls}
			case old != r:
				cells[pos] = Cell{'┼', cls}
			}
		}
		isEnding := func(j int) bool { return slices.Contains(expecting, j) }
		for j, l := range before {
			if l.hash != "" && !l.pending && !isEnding(j) && !(j == col) {
				put(2*j, '│', l.class)
			}
		}
		span := func(from, to int, cls engine.Class) {
			lo, hi := min(from, to), max(from, to)
			for p := 2*lo + 1; p < 2*hi; p++ {
				put(p, '─', cls)
			}
		}
		for _, j := range expecting[min(1, len(expecting)):] {
			span(col, j, before[j].class)
			put(2*j, '╯', before[j].class)
		}
		for _, l := range links {
			span(col, l.to, l.cls)
			r := '┤'
			switch {
			case l.new && l.to > col:
				r = '╮'
			case l.new:
				r = '╭'
			case l.to < col:
				r = '├'
			}
			put(2*l.to, r, l.cls)
		}
		cells[2*col] = Cell{'●', c.Class}
		rows = append(rows, Row{Cells: cells, Node: col})
		width = max(width, n)

		for len(after) > 0 && after[len(after)-1].free() {
			after = after[:len(after)-1]
		}
		lanes = after
		if gap[i] > 0 {
			gapCells := make([]Cell, 2*len(after))
			for j, l := range after {
				if l.hash != "" && !l.pending {
					r := '│'
					if j == col {
						r = '┊'
					}
					gapCells[2*j] = Cell{r, l.class}
				}
			}
			rows[len(rows)-1].Gap = gapCells
		}
	}
	width = min(width, maxLanes)
	for i := range rows {
		rows[i].Cells = fit(rows[i].Cells, width)
		if rows[i].Gap != nil {
			rows[i].Gap = fit(rows[i].Gap, width)
		}
	}
	return rows
}

// fit makes cells exactly width lanes wide, blank cells as spaces.
func fit(cells []Cell, width int) []Cell {
	if len(cells) > 2*width {
		cells = cells[:2*width]
	}
	for len(cells) < 2*width {
		cells = append(cells, Cell{})
	}
	for j := range cells {
		if cells[j].R == 0 {
			cells[j].R = ' '
		}
	}
	return cells
}

func indexOf(lanes []lane, hash string) int {
	for j, l := range lanes {
		if l.hash == hash {
			return j
		}
	}
	return -1
}

// firstFree is the leftmost lane that is free in both a and b (b may be nil),
// or the next new one.
func firstFree(a, b []lane) int {
	for j := 0; ; j++ {
		if (j >= len(a) || a[j].free()) && (j >= len(b) || b[j].free()) {
			return j
		}
	}
}

func grow(lanes []lane, i int) []lane {
	for len(lanes) <= i {
		lanes = append(lanes, lane{})
	}
	return lanes
}
