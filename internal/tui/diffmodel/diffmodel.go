// Package diffmodel turns an engine diff into the rows a view draws: aligned
// side-by-side rows or a single unified column, each carrying the intra-line
// spans that changed. It does no I/O and knows nothing about terminals.
package diffmodel

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/engine"
)

// TabWidth is the tab stop used when expanding tabs in diff text.
const TabWidth = 4

// Cell is one side of a row.
type Cell struct {
	Present bool // false for the blank half of an add-only or delete-only row
	Kind    engine.RowKind
	Line    int    // 1-based line number on this side
	Text    string // tabs expanded
	Emph    []Span // changed words within Text
}

// SideRow is one screen row of the side-by-side view.
type SideRow struct {
	Header string // non-empty: a hunk header spanning both columns
	Left   Cell   // old version
	Right  Cell   // new version
	// Note is non-empty on a row that holds engine.Note text instead of code;
	// it spans both columns and carries no line numbers.
	Note     string
	NoteKind engine.NoteKind
}

// UnifiedRow is one screen row of the unified view.
type UnifiedRow struct {
	Header  string // non-empty: a hunk header
	Kind    engine.RowKind
	OldLine int
	NewLine int
	Text    string
	Emph    []Span
	// Note is non-empty on a row that holds engine.Note text instead of code.
	Note     string
	NoteKind engine.NoteKind
}

// Model is a file diff prepared for both views.
type Model struct {
	Path   string
	Binary bool
	Side   []SideRow
	Uni    []UnifiedRow
	// MaxLine is the largest line number on either side, for gutter sizing.
	MaxLine int
	// MaxText is the widest code line in cells; MaxWide the widest hunk
	// header or note row (with its leading space). They bound how far a
	// view can scroll sideways.
	MaxText int
	MaxWide int
}

// New builds the model for fd.
func New(fd engine.FileDiff) *Model {
	m := &Model{Path: fd.Path, Binary: fd.Binary}
	for _, h := range fd.Hunks {
		header := hunkHeader(h)
		m.Side = append(m.Side, SideRow{Header: header})
		m.Uni = append(m.Uni, UnifiedRow{Header: header})
		rows := h.Rows
		for i := 0; i < len(rows); {
			if rows[i].Kind == engine.Context {
				r := rows[i]
				text := ExpandTabs(r.Text)
				m.Side = append(m.Side, SideRow{
					Left:  Cell{true, engine.Context, r.OldLine, text, nil},
					Right: Cell{true, engine.Context, r.NewLine, text, nil},
				})
				m.Uni = append(m.Uni, UnifiedRow{Kind: engine.Context, OldLine: r.OldLine, NewLine: r.NewLine, Text: text})
				m.track(r.OldLine, r.NewLine)
				i++
				continue
			}
			// A change block: the deletions then additions git emitted.
			var dels, adds []engine.Row
			for ; i < len(rows) && rows[i].Kind == engine.Del; i++ {
				dels = append(dels, rows[i])
			}
			for ; i < len(rows) && rows[i].Kind == engine.Add; i++ {
				adds = append(adds, rows[i])
			}
			m.addBlock(dels, adds)
		}
	}
	if len(fd.Notes) > 0 {
		m.attachNotes(fd.Notes)
	}
	m.measure()
	return m
}

// measure records the widest rows for sideways scrolling.
func (m *Model) measure() {
	for _, r := range m.Side {
		switch {
		case r.Header != "":
			m.MaxWide = max(m.MaxWide, ansi.StringWidth(r.Header)+1)
		case r.Note != "":
			m.MaxWide = max(m.MaxWide, ansi.StringWidth(r.Note)+1)
		default:
			if r.Left.Present {
				m.MaxText = max(m.MaxText, ansi.StringWidth(r.Left.Text))
			}
			if r.Right.Present {
				m.MaxText = max(m.MaxText, ansi.StringWidth(r.Right.Text))
			}
		}
	}
}

func (m *Model) track(lines ...int) {
	for _, l := range lines {
		if l > m.MaxLine {
			m.MaxLine = l
		}
	}
}

// addBlock aligns a delete run with the add run that replaced it, pairing the
// i-th deletion with the i-th addition and word-diffing each pair.
func (m *Model) addBlock(dels, adds []engine.Row) {
	delCells := make([]Cell, len(dels))
	addCells := make([]Cell, len(adds))
	for i, r := range dels {
		delCells[i] = Cell{true, engine.Del, r.OldLine, ExpandTabs(r.Text), nil}
		m.track(r.OldLine)
	}
	for i, r := range adds {
		addCells[i] = Cell{true, engine.Add, r.NewLine, ExpandTabs(r.Text), nil}
		m.track(r.NewLine)
	}
	for i := 0; i < len(delCells) && i < len(addCells); i++ {
		delCells[i].Emph, addCells[i].Emph = WordDiff(delCells[i].Text, addCells[i].Text)
	}
	for i := 0; i < len(delCells) || i < len(addCells); i++ {
		var row SideRow
		if i < len(delCells) {
			row.Left = delCells[i]
		}
		if i < len(addCells) {
			row.Right = addCells[i]
		}
		m.Side = append(m.Side, row)
	}
	for _, c := range delCells {
		m.Uni = append(m.Uni, UnifiedRow{Kind: engine.Del, OldLine: c.Line, Text: c.Text, Emph: c.Emph})
	}
	for _, c := range addCells {
		m.Uni = append(m.Uni, UnifiedRow{Kind: engine.Add, NewLine: c.Line, Text: c.Text, Emph: c.Emph})
	}
}

func hunkHeader(h engine.Hunk) string {
	var old, nw int
	for _, r := range h.Rows {
		if r.Kind != engine.Add {
			old++
		}
		if r.Kind != engine.Del {
			nw++
		}
	}
	s := "@@ -" + strconv.Itoa(h.OldStart) + "," + strconv.Itoa(old) + " +" + strconv.Itoa(h.NewStart) + "," + strconv.Itoa(nw) + " @@"
	if h.Section != "" {
		s += " " + h.Section
	}
	return s
}

// ExpandTabs replaces tabs with spaces to the next TabWidth stop and drops
// carriage returns and other control characters that would corrupt a screen.
func ExpandTabs(s string) string {
	if !strings.ContainsFunc(s, engine.IsControl) {
		return s
	}
	var b strings.Builder
	col := 0
	for _, r := range s {
		switch {
		case r == '\t':
			n := TabWidth - col%TabWidth
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case engine.IsControl(r):
			// control characters are dropped
		default:
			b.WriteRune(r)
			col++
		}
	}
	return b.String()
}

// Hunks returns the row indexes of every hunk header in the given mode, for
// next/previous-hunk jumps.
func (m *Model) Hunks(unified bool) []int {
	var out []int
	if unified {
		for i, r := range m.Uni {
			if r.Header != "" {
				out = append(out, i)
			}
		}
		return out
	}
	for i, r := range m.Side {
		if r.Header != "" {
			out = append(out, i)
		}
	}
	return out
}

// Rows returns the number of screen rows in the given mode.
func (m *Model) Rows(unified bool) int {
	if unified {
		return len(m.Uni)
	}
	return len(m.Side)
}
