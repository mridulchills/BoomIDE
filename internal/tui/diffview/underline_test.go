package diffview

import (
	"strings"
	"testing"

	"px0/internal/tui/diffmodel"
	"px0/internal/tui/engine"
	"px0/internal/tui/selection"
)

func codeModel() *diffmodel.Model {
	return diffmodel.New(engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{
		OldStart: 5, NewStart: 5, Rows: []engine.Row{
			{Kind: engine.Context, OldLine: 5, NewLine: 5, Text: "func run() {"},
			{Kind: engine.Del, OldLine: 6, Text: "\tx := pkg.Old(a)"},
			{Kind: engine.Add, NewLine: 6, Text: "\tx := pkg.New(a)"},
		},
	}}})
}

// side-by-side at width 80: gutter 2, the old column 39 wide, divider at 39,
// the new column from 40. Text starts after gutter and the two sign cells.
func TestTextAtSideBySide(t *testing.T) {
	m := codeModel()
	p := Params{Width: 80, Height: 10, Cursor: -1}
	lay := LayoutFor(m, 80, false)
	oldX0 := lay.Gutter + 2
	newX0 := lay.LeftW + 1 + lay.Gutter + 2

	// Row 2 is the replaced line: old text left, new text right. Tab = 4 cols,
	// so "pkg" starts at column 9 ("\tx := " is 4+5).
	for _, c := range []struct {
		name string
		x    int
		side selection.Side
		text string
		col  int
	}{
		{"old column, first text cell", oldX0, selection.Old, "    x := pkg.Old(a)", 0},
		{"old column, on Old", oldX0 + 14, selection.Old, "    x := pkg.Old(a)", 14},
		{"new column, on New", newX0 + 14, selection.New, "    x := pkg.New(a)", 14},
	} {
		hit, ok := TextAt(m, p, c.x, 2)
		if !ok || hit.Row != 2 || hit.Side != c.side || hit.Text != c.text || hit.Col != c.col {
			t.Errorf("%s: TextAt(%d, 2) = %+v ok=%v", c.name, c.x, hit, ok)
		}
	}
	for _, c := range []struct {
		name string
		x, y int
	}{
		{"hunk header", 10, 0},
		{"old gutter", 0, 2},
		{"old sign column", lay.Gutter, 2},
		{"divider", lay.LeftW, 2},
		{"new gutter", lay.LeftW + 1, 2},
		{"past the text", 79, 1},
		{"below the rows", 10, 9},
		{"above the rows", 10, -1},
	} {
		if hit, ok := TextAt(m, p, c.x, c.y); ok {
			t.Errorf("%s: TextAt(%d, %d) = %+v, want none", c.name, c.x, c.y, hit)
		}
	}
}

func TestTextAtUnifiedAndScrolled(t *testing.T) {
	m := codeModel()
	p := Params{Unified: true, Width: 80, Height: 10, Cursor: -1}
	lay := LayoutFor(m, 80, true)
	x0 := 2*lay.Gutter + 2
	hit, ok := TextAt(m, p, x0+9, 2) // row 2: the deleted line in unified
	if !ok || hit.Side != selection.Old || hit.Text != "    x := pkg.Old(a)" || hit.Col != 9 {
		t.Fatalf("unified deleted line: %+v ok=%v", hit, ok)
	}
	if hit, ok := TextAt(m, p, x0+9, 3); !ok || hit.Side != selection.New {
		t.Fatalf("unified added line: %+v ok=%v", hit, ok)
	}
	// Scrolled sideways by 5: the first cell is the "‹" marker, then text from
	// column 5 + cell offset.
	p.HScroll = 5
	if _, ok := TextAt(m, p, x0, 2); ok {
		t.Error("the scroll marker cell counts as text")
	}
	if hit, ok := TextAt(m, p, x0+4, 2); !ok || hit.Col != 9 {
		t.Errorf("scrolled: %+v ok=%v, want column 9", hit, ok)
	}
	// Vertical scroll shifts the rows.
	p.HScroll, p.Scroll = 0, 2
	if hit, ok := TextAt(m, p, x0+9, 0); !ok || hit.Row != 2 {
		t.Errorf("scrolled rows: %+v ok=%v", hit, ok)
	}
}

func TestRenderUnderlinesWordInTheRightColumnOnly(t *testing.T) {
	m := codeModel()
	for _, unified := range []bool{false, true} {
		for _, side := range []selection.Side{selection.Old, selection.New} {
			ul := &Underline{Row: 2, Side: side, Start: 13, End: 16} // "Old" / "New"
			rows := Render(m, Params{Unified: unified, Width: 80, Height: 5, Cursor: -1, Underline: ul}, th)
			count := strings.Count(rows[2], "\x1b[4m")
			if !unified && count != 1 {
				t.Errorf("side-by-side %v: %d underlined spans on the row, want 1", side, count)
			}
			// In unified view row 2 is the deleted line, so only the old side's
			// request matches the row's one column; the cell text is the same.
			if unified && count != 1 {
				t.Errorf("unified %v: %d spans", side, count)
			}
			for i, r := range rows {
				if i != 2 && strings.Contains(r, "\x1b[4m") {
					t.Errorf("row %d underlined", i)
				}
			}
		}
	}
	// The underline lands on the word's own cells.
	rows := Render(m, Params{Width: 80, Height: 5, Cursor: -1, Underline: &Underline{Row: 2, Side: selection.New, Start: 13, End: 16}}, th)
	i := strings.LastIndex(rows[2], "\x1b[4m")
	rest := rows[2][i+len("\x1b[4m"):]
	if !strings.Contains(plain(rest[:strings.Index(rest, "\x1b[m")+3]), "New") {
		t.Errorf("underlined text = %q", plain(rest))
	}
	// And only with sideways scroll applied to the same text columns.
	rows = Render(m, Params{Width: 80, Height: 5, Cursor: -1, HScroll: 3, Underline: &Underline{Row: 2, Side: selection.New, Start: 13, End: 16}}, th)
	if strings.Count(rows[2], "\x1b[4m") != 1 {
		t.Error("scrolled underline lost")
	}
}
