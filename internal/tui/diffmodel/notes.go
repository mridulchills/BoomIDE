package diffmodel

import (
	"px0/internal/tui/engine"
)

// noteKey names the diff line a note hangs under.
type noteKey struct {
	line int
	old  bool
}

type noteRow struct {
	text string
	kind engine.NoteKind
}

// noteRows turns a note into screen rows: its head on the first row and each
// body line after it, all marked with the same bar so they read as one block.
func noteRows(n engine.Note) []noteRow {
	head := n.Head
	if head == "" {
		head = "note"
	}
	out := make([]noteRow, 0, len(n.Lines)+1)
	out = append(out, noteRow{"▌ " + head, n.Kind})
	for _, l := range n.Lines {
		out = append(out, noteRow{"▌ " + ExpandTabs(l), n.Kind})
	}
	return out
}

// noteIndex groups the notes' rows by the line they hang under.
type noteIndex map[noteKey][]noteRow

func indexNotes(notes []engine.Note) noteIndex {
	idx := noteIndex{}
	for _, n := range notes {
		if n.Line > 0 {
			k := noteKey{n.Line, n.Old}
			idx[k] = append(idx[k], noteRows(n)...)
		}
	}
	return idx
}

// take removes and returns the rows hanging under a line, so each note is
// shown once, under the first row that has its line.
func (idx noteIndex) take(line int, old bool) []noteRow {
	if line <= 0 {
		return nil
	}
	k := noteKey{line, old}
	rows := idx[k]
	delete(idx, k)
	return rows
}

// attachNotes inserts each note's rows directly under the row that shows its
// line, in both views. A note whose line is not part of the diff is not
// shown. The cost is one pass over the rows, however many notes there are.
func (m *Model) attachNotes(notes []engine.Note) {
	if len(indexNotes(notes)) == 0 {
		return
	}
	idx := indexNotes(notes)
	side := make([]SideRow, 0, len(m.Side))
	for _, r := range m.Side {
		side = append(side, r)
		if r.Header != "" {
			continue
		}
		var rows []noteRow
		if r.Right.Present {
			rows = append(rows, idx.take(r.Right.Line, false)...)
		}
		if r.Left.Present {
			rows = append(rows, idx.take(r.Left.Line, true)...)
		}
		for _, n := range rows {
			side = append(side, SideRow{Note: n.text, NoteKind: n.kind})
		}
	}
	m.Side = side

	idx = indexNotes(notes)
	uni := make([]UnifiedRow, 0, len(m.Uni))
	for _, r := range m.Uni {
		uni = append(uni, r)
		if r.Header != "" {
			continue
		}
		rows := append(idx.take(r.NewLine, false), idx.take(r.OldLine, true)...)
		for _, n := range rows {
			uni = append(uni, UnifiedRow{Note: n.text, NoteKind: n.kind})
		}
	}
	m.Uni = uni
}
