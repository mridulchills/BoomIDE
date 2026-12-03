package diffmodel

import (
	"testing"

	"px0/internal/tui/engine"
)

func pickDiff() engine.FileDiff {
	return engine.FileDiff{Path: "f", Hunks: []engine.Hunk{
		{OldStart: 1, NewStart: 1, Rows: []engine.Row{
			{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "a"},
			{Kind: engine.Del, OldLine: 2, Text: "b"},
			{Kind: engine.Add, NewLine: 2, Text: "B"},
			{Kind: engine.Add, NewLine: 3, Text: "C"},
		}},
		{OldStart: 20, NewStart: 21, Rows: []engine.Row{
			{Kind: engine.Del, OldLine: 20, Text: "x"},
		}},
	}}
}

func TestHunkAt(t *testing.T) {
	m := New(pickDiff())
	// side rows: 0 header, 1 ctx, 2 b|B, 3 |C, 4 header, 5 x|
	for row, want := range map[int]int{0: 0, 3: 0, 4: 1, 5: 1} {
		if got := HunkAt(m, false, row); got != want {
			t.Errorf("side row %d: hunk %d, want %d", row, got, want)
		}
	}
	empty := New(engine.FileDiff{})
	if HunkAt(empty, false, 0) != -1 {
		t.Error("empty model has no hunk")
	}
}

func TestPickSideBySide(t *testing.T) {
	fd := pickDiff()
	m := New(fd)
	h, rows := Pick(fd, m, false, 2, 3)
	if h != 0 || len(rows) != 3 || !rows[1] || !rows[2] || !rows[3] {
		t.Errorf("pick = %d %v", h, rows)
	}
	// Only the context row and the header: nothing changed is picked.
	if _, rows := Pick(fd, m, false, 0, 1); len(rows) != 0 {
		t.Errorf("context pick = %v", rows)
	}
	h, rows = Pick(fd, m, false, 5, 5)
	if h != 1 || len(rows) != 1 || !rows[0] {
		t.Errorf("second hunk pick = %d %v", h, rows)
	}
}

func TestPickUnified(t *testing.T) {
	fd := pickDiff()
	m := New(fd)
	// unified rows: 0 header, 1 ctx, 2 -b, 3 +B, 4 +C
	h, rows := Pick(fd, m, true, 2, 3)
	if h != 0 || len(rows) != 2 || !rows[1] || !rows[2] {
		t.Errorf("pick = %d %v", h, rows)
	}
}

func TestPickOutsideHunks(t *testing.T) {
	fd := pickDiff()
	m := New(fd)
	if h, rows := Pick(fd, m, false, -5, -1); h != -1 || rows != nil {
		t.Errorf("pick above = %d %v", h, rows)
	}
	empty := engine.FileDiff{}
	if h, _ := Pick(empty, New(empty), false, 0, 0); h != -1 {
		t.Errorf("empty = %d", h)
	}
}

func BenchmarkPick(b *testing.B) {
	var rows []engine.Row
	for i := 1; i <= 2000; i++ {
		rows = append(rows, engine.Row{Kind: engine.Add, NewLine: i, Text: "line"})
	}
	fd := engine.FileDiff{Path: "f", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows}}}
	m := New(fd)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Pick(fd, m, false, 10, 1500)
	}
}
