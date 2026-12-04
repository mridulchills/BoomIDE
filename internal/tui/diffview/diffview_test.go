package diffview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/diffmodel"
	"px0/internal/tui/engine"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

var th = theme.Mocha()

func model() *diffmodel.Model {
	return diffmodel.New(engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{
		OldStart: 3, NewStart: 3, Section: "func f()",
		Rows: []engine.Row{
			{Kind: engine.Context, OldLine: 3, NewLine: 3, Text: "keep"},
			{Kind: engine.Del, OldLine: 4, Text: "return \"hello, \" + name"},
			{Kind: engine.Del, OldLine: 5, Text: "gone"},
			{Kind: engine.Add, NewLine: 4, Text: "return \"hello, dear \" + name"},
			{Kind: engine.Context, OldLine: 6, NewLine: 5, Text: "tail\twith\ttabs"},
		},
	}}})
}

func plain(s string) string { return ansi.Strip(s) }

func TestRenderGeometry(t *testing.T) {
	m := model()
	for _, unified := range []bool{false, true} {
		for _, w := range []int{30, 61, 100, 140} {
			rows := Render(m, Params{Unified: unified, Width: w, Height: 12, Cursor: -1}, th)
			if len(rows) != 12 {
				t.Fatalf("height = %d", len(rows))
			}
			for i, r := range rows {
				if got := ansi.StringWidth(r); got != w {
					t.Errorf("unified=%v w=%d row %d is %d wide: %q", unified, w, i, got, plain(r))
				}
			}
		}
	}
}

func TestRenderSideBySideContent(t *testing.T) {
	m := model()
	rows := Render(m, Params{Width: 80, Height: 8, Cursor: -1}, th)
	if !strings.Contains(plain(rows[0]), "@@ -3,4 +3,3 @@ func f()") {
		t.Errorf("header row = %q", plain(rows[0]))
	}
	if r := plain(rows[2]); !strings.Contains(r, "- return \"hello, \"") || !strings.Contains(r, "+ return \"hello, dear \"") || !strings.Contains(r, "│") {
		t.Errorf("replace row = %q", r)
	}
	if r := plain(rows[3]); !strings.Contains(r, "gone") || strings.Count(r, "+") != 0 {
		t.Errorf("delete-only row = %q", r)
	}
	if r := plain(rows[4]); !strings.Contains(r, "tail    with    tabs") {
		t.Errorf("tabs not expanded: %q", r)
	}
	if strings.TrimSpace(plain(rows[7])) != "" {
		t.Errorf("rows past the end should be blank: %q", plain(rows[7]))
	}
}

func TestRenderUnifiedContent(t *testing.T) {
	m := model()
	rows := Render(m, Params{Unified: true, Width: 80, Height: 8, Cursor: -1}, th)
	if r := plain(rows[2]); !strings.Contains(r, "4") || !strings.Contains(r, "- return") {
		t.Errorf("del row = %q", r)
	}
	if r := plain(rows[4]); !strings.Contains(r, "+ return \"hello, dear") {
		t.Errorf("add row = %q", r)
	}
}

func TestTintsAndEmphasis(t *testing.T) {
	m := model()
	rows := Render(m, Params{Width: 100, Height: 4, Cursor: -1}, th)
	addWash := "48;2;" + rgb(th.AddBg)
	addEmph := "48;2;" + rgb(th.AddEmphBg)
	delWash := "48;2;" + rgb(th.DelBg)
	if !strings.Contains(rows[2], addWash) || !strings.Contains(rows[2], addEmph) {
		t.Errorf("replace row lacks add wash+emphasis: %q", rows[2])
	}
	if !strings.Contains(rows[2], delWash) {
		t.Errorf("replace row lacks delete wash")
	}
}

func rgb(c interface{ RGBA() (r, g, b, a uint32) }) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("%d;%d;%d", r>>8, g>>8, b>>8)
}

func TestSelectionAndCursorStyling(t *testing.T) {
	m := model()
	sel := "48;2;" + rgb(th.SelectBg)
	p := Params{Width: 100, Height: 6, Cursor: 2, Sel: true, SelLo: 2, SelHi: 4, SelSide: selection.New}
	rows := Render(m, p, th)
	if !strings.Contains(rows[2], sel) || !strings.Contains(rows[4], sel) {
		t.Error("selected rows lack the selection tint")
	}
	if strings.Contains(rows[1], sel) || strings.Contains(rows[3], sel) {
		t.Error("unselected rows must not carry the selection tint")
	}
	if !strings.Contains(rows[2], "38;2;"+rgb(th.Mauve)) {
		t.Error("cursor row's line number should be accented")
	}
	// Selecting the old side tints the left half only.
	p.SelSide = selection.Old
	rows = Render(m, p, th)
	left, right, _ := strings.Cut(rows[2], "│")
	if !strings.Contains(left, sel) || strings.Contains(right, sel) {
		t.Error("old-side selection should tint only the left column")
	}
	// The unified view tints the whole row.
	p.Unified = true
	rows = Render(m, p, th)
	if !strings.Contains(rows[2], sel) {
		t.Error("unified selection not tinted")
	}
}

func TestTruncationAndPadding(t *testing.T) {
	m := diffmodel.New(engine.FileDiff{Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: []engine.Row{
		{Kind: engine.Add, NewLine: 1, Text: strings.Repeat("x", 200)},
		{Kind: engine.Add, NewLine: 2, Text: "日本語のテキストがここにあります、とても長い行です"},
		{Kind: engine.Add, NewLine: 3, Text: ""},
	}}}})
	for _, w := range []int{20, 41, 60} {
		for _, unified := range []bool{false, true} {
			rows := Render(m, Params{Unified: unified, Width: w, Height: 5, Cursor: -1}, th)
			for i, r := range rows {
				if ansi.StringWidth(r) != w {
					t.Errorf("w=%d unified=%v row %d width %d", w, unified, i, ansi.StringWidth(r))
				}
			}
			if !strings.Contains(plain(rows[1]), "›") {
				t.Errorf("long line not marked as continuing: %q", plain(rows[1]))
			}
		}
	}
	// Absurdly narrow panes must not panic or overflow.
	for w := 0; w < 12; w++ {
		for _, unified := range []bool{false, true} {
			rows := Render(m, Params{Unified: unified, Width: w, Height: 3, Cursor: -1}, th)
			for _, r := range rows {
				if ansi.StringWidth(r) > w {
					t.Errorf("w=%d unified=%v overflowed: %d", w, unified, ansi.StringWidth(r))
				}
			}
		}
	}
}

func TestScroll(t *testing.T) {
	m := model()
	rows := Render(m, Params{Width: 80, Height: 3, Scroll: 4, Cursor: -1}, th)
	if !strings.Contains(plain(rows[0]), "tail") {
		t.Errorf("scrolled row = %q", plain(rows[0]))
	}
}

func TestLocate(t *testing.T) {
	m := model()
	p := Params{Width: 81, Height: 10, Scroll: 1}
	lay := LayoutFor(m, p.Width, false)
	if lay.LeftW+1+lay.RightW != 81 {
		t.Errorf("layout %+v does not add up", lay)
	}
	h, ok := Locate(m, p, 5, 0)
	if !ok || h.Row != 1 || h.Side != selection.Old {
		t.Errorf("left hit = %+v %v", h, ok)
	}
	h, ok = Locate(m, p, 70, 2)
	if !ok || h.Row != 3 || h.Side != selection.New {
		t.Errorf("right hit = %+v %v", h, ok)
	}
	if _, ok := Locate(m, p, 5, 9); ok {
		t.Error("hit below the last row")
	}
	if _, ok := Locate(m, p, 5, -1); ok {
		t.Error("hit above the pane")
	}
	// Unified: the side follows the row kind.
	p.Unified = true
	if h, _ := Locate(m, p, 5, 1); h.Side != selection.Old { // row 2 = first deletion
		t.Errorf("unified deletion side = %v", h.Side)
	}
	if h, _ := Locate(m, p, 5, 3); h.Side != selection.New { // row 4 = addition
		t.Errorf("unified addition side = %v", h.Side)
	}
	if h, _ := Locate(m, p, 5, -0); h.Side != selection.New { // row 1 = context
		t.Errorf("unified context side = %v", h.Side)
	}
	p.Scroll = 0
	if h, _ := Locate(m, p, 5, 0); h.Row != 0 || h.Side != selection.New { // header
		t.Errorf("unified header hit = %+v", h)
	}
}

func TestExtract(t *testing.T) {
	m := model()
	// Side-by-side, new side across the whole hunk: header skipped, blank halves skipped.
	got := Extract(m, false, 0, 5, selection.New)
	if got.Path != "f.go" || got.Side != selection.New || got.StartLine != 3 || got.EndLine != 5 || got.Lines() != 3 {
		t.Errorf("new = %+v", got)
	}
	if got.Text != "keep\nreturn \"hello, dear \" + name\ntail    with    tabs" {
		t.Errorf("new text = %q", got.Text)
	}
	old := Extract(m, false, 3, 2, selection.Old) // reversed range
	if old.StartLine != 4 || old.EndLine != 5 || old.Text != "return \"hello, \" + name\ngone" {
		t.Errorf("old = %+v", old)
	}
	uni := Extract(m, true, 0, 10, selection.New)
	if uni.StartLine != 3 || uni.EndLine != 5 || strings.Count(uni.Text, "\n") != 2 {
		t.Errorf("unified new = %+v", uni)
	}
	uniOld := Extract(m, true, 0, 10, selection.Old)
	if uniOld.StartLine != 3 || uniOld.EndLine != 6 || strings.Count(uniOld.Text, "\n") != 3 {
		t.Errorf("unified old = %+v", uniOld)
	}
	if e := Extract(m, false, 0, 0, selection.New); !e.Empty() {
		t.Errorf("header-only selection should be empty: %+v", e)
	}
	if e := Extract(m, false, 3, 3, selection.New); e.Text != "" && e.Lines() != 1 {
		t.Errorf("delete-only row on new side = %+v", e)
	}
}

// twoHunks has rows (both modes): 0 header, 1-3 first hunk (new lines 3-5),
// 4 header, 5-7 second hunk (new lines 40-42).
func twoHunks() *diffmodel.Model {
	hunk := func(start int) engine.Hunk {
		h := engine.Hunk{OldStart: start, NewStart: start}
		for i := 0; i < 3; i++ {
			h.Rows = append(h.Rows, engine.Row{Kind: engine.Context, OldLine: start + i, NewLine: start + i, Text: fmt.Sprint("line ", start+i)})
		}
		return h
	}
	return diffmodel.New(engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{hunk(3), hunk(40)}})
}

func TestExtractStaysInAnchorHunk(t *testing.T) {
	m := twoHunks()
	for _, unified := range []bool{false, true} {
		for _, side := range []selection.Side{selection.New, selection.Old} {
			down := Extract(m, unified, 1, 7, side)
			if down.StartLine != 3 || down.EndLine != 5 || down.Lines() != strings.Count(down.Text, "\n")+1 {
				t.Errorf("unified=%v %v down = %+v", unified, side, down)
			}
			up := Extract(m, unified, 6, 1, side)
			if up.StartLine != 40 || up.EndLine != 41 || up.Lines() != strings.Count(up.Text, "\n")+1 {
				t.Errorf("unified=%v %v up = %+v", unified, side, up)
			}
		}
	}
}

func TestClamp(t *testing.T) {
	m := twoHunks()
	for _, c := range []struct{ anchor, head, want int }{
		{1, 3, 3},   // inside the hunk
		{1, 7, 3},   // down across the next header
		{1, 99, 3},  // far past the end
		{6, 1, 4},   // up to the anchor's own header
		{6, -5, 4},  // far above the top
		{4, 2, 4},   // anchor on a header: up stays on it
		{4, 7, 7},   // anchor on a header: down covers its hunk
		{6, 99, 99}, // last hunk: the caller bounds the end
	} {
		for _, unified := range []bool{false, true} {
			if got := Clamp(m, unified, c.anchor, c.head); got != c.want {
				t.Errorf("unified=%v Clamp(%d, %d) = %d, want %d", unified, c.anchor, c.head, got, c.want)
			}
		}
	}
}

func BenchmarkRender(b *testing.B) {
	var rows []engine.Row
	for i := 1; i <= 50000; i++ {
		if i%5 == 0 {
			rows = append(rows, engine.Row{Kind: engine.Del, OldLine: i, Text: "old line with some content here"},
				engine.Row{Kind: engine.Add, NewLine: i, Text: "new line with other content here"})
		} else {
			rows = append(rows, engine.Row{Kind: engine.Context, OldLine: i, NewLine: i, Text: "context line of ordinary code"})
		}
	}
	m := diffmodel.New(engine.FileDiff{Path: "big.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows}}})
	p := Params{Width: 160, Height: 50, Scroll: 20000, Cursor: 20010}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Render(m, p, th)
	}
}

// A cursor on a hunk header (where tab, n/N and g land) must be visible: the
// header row looks different from the same row without the cursor.
func TestCursorOnHunkHeaderIsDrawn(t *testing.T) {
	m := model()
	for _, unified := range []bool{false, true} {
		off := Render(m, Params{Unified: unified, Width: 80, Height: 2, Cursor: -1}, th)
		on := Render(m, Params{Unified: unified, Width: 80, Height: 2, Cursor: 0}, th)
		if plain(on[0]) != plain(off[0]) {
			t.Errorf("unified=%v: cursor changed header text: %q vs %q", unified, plain(on[0]), plain(off[0]))
		}
		if on[0] == off[0] {
			t.Errorf("unified=%v: cursor on the hunk header is not drawn", unified)
		}
		if !strings.Contains(on[0], "38;2;"+rgb(th.Mauve)) {
			t.Errorf("unified=%v: cursor header should use the Mauve accent", unified)
		}
		if on[1] != off[1] {
			t.Errorf("unified=%v: cursor on the header must not restyle the next row", unified)
		}
	}
}

func TestNoteRowsAreDrawnAndNeverSelectable(t *testing.T) {
	f := engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: []engine.Row{
		{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "alpha"},
		{Kind: engine.Add, NewLine: 2, Text: "beta"},
	}}}, Notes: []engine.Note{
		{Line: 1, Kind: engine.NoteComment, Head: "@ann", Lines: []string{"a fairly long review comment that must be cut to the pane width"}},
		{Line: 2, Kind: engine.NoteDraft, Head: "draft", Lines: []string{"mine"}},
	}}
	m := diffmodel.New(f)
	for _, unified := range []bool{false, true} {
		rows := Render(m, Params{Unified: unified, Width: 40, Height: 8, Cursor: 2}, th)
		var text []string
		for _, r := range rows {
			if w := ansi.StringWidth(r); w != 40 {
				t.Errorf("unified=%v: row is %d wide: %q", unified, w, plain(r))
			}
			text = append(text, plain(r))
		}
		joined := strings.Join(text, "\n")
		for _, want := range []string{"▌ @ann", "▌ draft", "▌ mine", "›"} {
			if !strings.Contains(joined, want) {
				t.Errorf("unified=%v: missing %q in\n%s", unified, want, joined)
			}
		}
		// A comment is yellow, a draft teal, and the cursor row changes the wash.
		if !strings.Contains(rows[2], "\x1b[") {
			t.Error("note row is unstyled")
		}
		if rows[2] == Render(m, Params{Unified: unified, Width: 40, Height: 8, Cursor: -1}, th)[2] {
			t.Error("the cursor on a note row should change its look")
		}
		// Selecting across a note keeps only code lines.
		sel := Extract(m, unified, 1, 4, selection.New)
		if sel.StartLine != 1 || sel.EndLine != 2 || sel.Text != "alpha\nbeta" {
			t.Errorf("unified=%v: selection = %+v", unified, sel)
		}
	}
}

func longModel() *diffmodel.Model {
	return diffmodel.New(engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{
		OldStart: 1, NewStart: 1, Section: "func long()",
		Rows: []engine.Row{
			{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "0123456789abcdefghijklmnopqrstuvwxyz"},
			{Kind: engine.Del, OldLine: 2, Text: "old: " + strings.Repeat("o", 60)},
			{Kind: engine.Add, NewLine: 2, Text: "new: " + strings.Repeat("n", 60)},
		},
	}}})
}

func TestHorizontalScrollShiftsTextNotGutters(t *testing.T) {
	m := longModel()
	for _, unified := range []bool{false, true} {
		w := 40
		base := plain(Render(m, Params{Unified: unified, Width: w, Height: 4, Cursor: -1}, th)[1])
		if !strings.Contains(base, "0123") || !strings.HasSuffix(strings.TrimRight(base, " "), "›") {
			t.Errorf("unified=%v offset 0 = %q", unified, base)
		}
		if strings.Contains(base, "‹") {
			t.Errorf("unified=%v: nothing is hidden on the left at offset 0: %q", unified, base)
		}
		rows := Render(m, Params{Unified: unified, Width: w, Height: 4, HScroll: 10, Cursor: -1}, th)
		got := plain(rows[1])
		if ansi.StringWidth(rows[1]) != w {
			t.Errorf("unified=%v scrolled row is %d wide", unified, ansi.StringWidth(rows[1]))
		}
		if !strings.Contains(got, "‹") || strings.Contains(got, "0123") || !strings.Contains(got, "bcde") {
			t.Errorf("unified=%v offset 10 = %q", unified, got)
		}
		if !strings.Contains(got, "1 ") { // the line number stays put
			t.Errorf("unified=%v gutter lost: %q", unified, got)
		}
	}
}

func TestHorizontalScrollKeepsColumnsAligned(t *testing.T) {
	m := longModel()
	row := plain(Render(m, Params{Width: 61, Height: 4, HScroll: 8, Cursor: -1}, th)[2])
	left, right, ok := strings.Cut(row, "│")
	if !ok {
		t.Fatalf("no divider: %q", row)
	}
	// Both columns drop the same 8 cells: "old: " + 3 o's, "new: " + 3 n's.
	if !strings.Contains(left, "ooooo") || strings.Contains(left, "old:") || !strings.Contains(right, "nnnnn") || strings.Contains(right, "new:") {
		t.Errorf("columns did not scroll together: %q | %q", left, right)
	}
}

func TestHorizontalScrollToTheEnd(t *testing.T) {
	m := longModel()
	for _, unified := range []bool{false, true} {
		w := 40
		max := MaxScroll(m, w, unified, 0)
		if max <= 0 {
			t.Fatalf("unified=%v MaxScroll = %d", unified, max)
		}
		rows := Render(m, Params{Unified: unified, Width: w, Height: 4, HScroll: max, Cursor: -1}, th)
		if got := plain(rows[2]); strings.Contains(got, "›") || !strings.Contains(got, "ooo") {
			t.Errorf("unified=%v at the end = %q", unified, got)
		}
		// One past the end is the caller's clamp, but rendering must not break.
		rows = Render(m, Params{Unified: unified, Width: w, Height: 4, HScroll: max + 500, Cursor: -1}, th)
		for _, r := range rows {
			if ansi.StringWidth(r) != w {
				t.Errorf("overscrolled row is %d wide", ansi.StringWidth(r))
			}
		}
	}
}

func TestHeaderAndNoteRowsScroll(t *testing.T) {
	m := diffmodel.New(engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{
		OldStart: 1, NewStart: 1, Section: "func " + strings.Repeat("h", 80),
		Rows: []engine.Row{{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "x"}},
	}}})
	if got := MaxScroll(m, 40, false, 0); got < 40 {
		t.Fatalf("header should extend the scroll range, got %d", got)
	}
	row := plain(Render(m, Params{Width: 40, Height: 2, HScroll: 30, Cursor: -1}, th)[0])
	if !strings.HasPrefix(row, "‹") || !strings.Contains(row, "hhhh") || strings.Contains(row, "@@") {
		t.Errorf("scrolled header = %q", row)
	}
	if end := plain(Render(m, Params{Width: 40, Height: 2, HScroll: MaxScroll(m, 40, false, 0), Cursor: -1}, th)[0]); strings.Contains(end, "›") {
		t.Errorf("header at the end still continues: %q", end)
	}
}

func TestSplitWidthMovesTheDivider(t *testing.T) {
	m := longModel()
	for _, leftW := range []int{0, 12, 20, 40, 1000} {
		lay := LayoutWith(m, 61, false, leftW)
		if lay.LeftW+1+lay.RightW != 61 {
			t.Errorf("leftW=%d: columns %d+1+%d != 61", leftW, lay.LeftW, lay.RightW)
		}
		rows := Render(m, Params{Width: 61, Height: 4, LeftW: leftW, Cursor: -1}, th)
		for _, r := range rows {
			if ansi.StringWidth(r) != 61 {
				t.Errorf("leftW=%d row is %d wide", leftW, ansi.StringWidth(r))
			}
		}
		if hit, ok := Locate(m, Params{Width: 61, Height: 4, LeftW: leftW}, lay.LeftW-1, 1); leftW != 1000 && (!ok || hit.Side != selection.Old) {
			t.Errorf("leftW=%d: x in the old column located %+v", leftW, hit)
		}
		if hit, _ := Locate(m, Params{Width: 61, Height: 4, LeftW: leftW}, lay.LeftW+1, 1); lay.RightW > 1 && hit.Side != selection.New {
			t.Errorf("leftW=%d: x in the new column located %+v", leftW, hit)
		}
	}
	if def := LayoutWith(m, 61, false, 0); def != LayoutFor(m, 61, false) || def.LeftW != 30 {
		t.Errorf("default layout = %+v", def)
	}
}

func TestSelectionTextIsNeverTheScrolledSlice(t *testing.T) {
	m := longModel()
	sel := Extract(m, false, 1, 2, selection.Old)
	if !strings.Contains(sel.Text, strings.Repeat("o", 60)) || !strings.Contains(sel.Text, "0123456789abcdefghijklmnopqrstuvwxyz") {
		t.Errorf("selection text = %q", sel.Text)
	}
}

func TestClipEdgeCases(t *testing.T) {
	for _, c := range []struct {
		s      string
		off, w int
		want   string
	}{
		{"abc", 0, 5, "abc"},
		{"abcdefgh", 0, 5, "abcd›"},
		{"abcdefgh", 2, 5, "‹def›"},
		{"abcdefgh", 3, 5, "‹efgh"},
		{"abcdefgh", 4, 5, "‹fgh"},
		{"abc", 0, 0, ""},
		{"abc", 5, 0, ""},
		{"abcdefgh", 100, 4, "‹"},
		{"日本abcdefgh", 2, 5, "‹ ab›"},
		{"日本abcdefgh", 2, 3, "‹ ›"},
		{"日本abcdefgh", 2, 10, "‹ abcdefgh"},
	} {
		if got := clip(c.s, c.off, c.w); got != c.want {
			t.Errorf("clip(%q, %d, %d) = %q, want %q", c.s, c.off, c.w, got, c.want)
		}
	}
}

func TestWideRuneAtTheLeftEdge(t *testing.T) {
	m := diffmodel.New(engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{
		OldStart: 1, NewStart: 1,
		Rows: []engine.Row{
			{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "日本語のテキストです。長い行"},
			{Kind: engine.Context, OldLine: 2, NewLine: 2, Text: "abc中d"},
		},
	}}})
	// Width 11 leaves each side-by-side column one cell of text.
	for _, w := range []int{30, 11, 12, 13} {
		for off := 0; off < 20; off++ {
			for _, unified := range []bool{false, true} {
				for _, r := range Render(m, Params{Unified: unified, Width: w, Height: 4, HScroll: off, Cursor: -1}, th) {
					if ansi.StringWidth(r) != w {
						t.Fatalf("w=%d off=%d unified=%v: row is %d wide: %q", w, off, unified, ansi.StringWidth(r), plain(r))
					}
				}
			}
		}
	}
}

func TestWideRuneAtTheLeftEdgeOfHeaderAndNoteRows(t *testing.T) {
	wide := "日本abcdefghijklmnopqrstuvwxyz0123456789"
	code := []engine.Row{{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "x"}}
	for _, m := range []*diffmodel.Model{
		diffmodel.New(engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Section: wide, Rows: code}}}),
		diffmodel.New(engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: code}},
			Notes: []engine.Note{{Line: 1, Kind: engine.NoteComment, Head: "@a", Lines: []string{wide}}}}),
	} {
		at := -1
		for i, r := range m.Side {
			if strings.Contains(r.Header+r.Note, "日本") {
				at = i
			}
		}
		if at < 0 {
			t.Fatal("no header or note row holds the wide text")
		}
		for w := 20; w < 40; w++ {
			end := MaxScroll(m, w, false, 0)
			for off := 0; off <= end+2; off++ {
				r := Render(m, Params{Width: w, Height: len(m.Side), HScroll: off, Cursor: -1}, th)[at]
				if got := ansi.StringWidth(r); got != w {
					t.Fatalf("w=%d off=%d: row is %d wide: %q", w, off, got, plain(r))
				}
				if more := strings.Contains(plain(r), "›"); more != (off < end) {
					t.Errorf("w=%d off=%d: continuation mark %v, want %v: %q", w, off, more, off < end, plain(r))
				}
			}
		}
	}
}

func TestBlankLineHasNoLeftMarker(t *testing.T) {
	m := diffmodel.New(engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{
		OldStart: 1, NewStart: 1,
		Rows: []engine.Row{
			{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: strings.Repeat("x", 80)},
			{Kind: engine.Context, OldLine: 2, NewLine: 2, Text: ""},
		},
	}}})
	for _, unified := range []bool{false, true} {
		rows := Render(m, Params{Unified: unified, Width: 40, Height: 3, HScroll: 10, Cursor: -1}, th)
		if got := plain(rows[1]); !strings.Contains(got, "‹") {
			t.Errorf("unified=%v: a scrolled long line shows ‹: %q", unified, got)
		}
		if got := plain(rows[2]); strings.Contains(got, "‹") || ansi.StringWidth(rows[2]) != 40 {
			t.Errorf("unified=%v: a blank line hides nothing: %q", unified, got)
		}
	}
}

func BenchmarkRenderScrolled(b *testing.B) {
	var rows []engine.Row
	for i := 1; i <= 50000; i++ {
		rows = append(rows, engine.Row{Kind: engine.Context, OldLine: i, NewLine: i, Text: strings.Repeat("context line of ordinary code ", 8)})
	}
	m := diffmodel.New(engine.FileDiff{Path: "big.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows}}})
	p := Params{Width: 160, Height: 50, Scroll: 20000, Cursor: 20010, HScroll: 120}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Render(m, p, th)
	}
}
