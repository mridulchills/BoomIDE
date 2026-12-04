package diffmodel

import "px0/internal/tui/engine"

// HunkAt returns the index of the hunk that screen row `row` belongs to, in
// the given mode, or -1 when the row is above the first hunk header.
func HunkAt(m *Model, unified bool, row int) int {
	at := -1
	for i, h := range m.Hunks(unified) {
		if h > row {
			break
		}
		at = i
	}
	return at
}

// Pick maps a range of screen rows [lo, hi] to the changed rows of fd they
// cover. It returns the hunk the range starts in and the indexes, within that
// hunk's Rows, of every added or deleted row shown in the range; context rows
// are never picked. Both columns of the side-by-side view count: selecting a
// replaced block picks the deletions and the additions together.
func Pick(fd engine.FileDiff, m *Model, unified bool, lo, hi int) (hunk int, rows map[int]bool) {
	hunk = HunkAt(m, unified, lo)
	if hunk < 0 || hunk >= len(fd.Hunks) {
		return -1, nil
	}
	oldLines, newLines := map[int]bool{}, map[int]bool{}
	for r := max(lo, 0); r <= hi && r < m.Rows(unified); r++ {
		if unified {
			u := m.Uni[r]
			switch {
			case u.Header != "":
			case u.Kind == engine.Del:
				oldLines[u.OldLine] = true
			case u.Kind == engine.Add:
				newLines[u.NewLine] = true
			}
			continue
		}
		s := m.Side[r]
		if s.Header != "" {
			continue
		}
		if s.Left.Present && s.Left.Kind == engine.Del {
			oldLines[s.Left.Line] = true
		}
		if s.Right.Present && s.Right.Kind == engine.Add {
			newLines[s.Right.Line] = true
		}
	}
	rows = map[int]bool{}
	for i, r := range fd.Hunks[hunk].Rows {
		switch {
		case r.Kind == engine.Del && oldLines[r.OldLine]:
			rows[i] = true
		case r.Kind == engine.Add && newLines[r.NewLine]:
			rows[i] = true
		}
	}
	return hunk, rows
}
