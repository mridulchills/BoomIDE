package filelist

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

var th = theme.Mocha()

func snap() engine.Snapshot {
	return engine.Snapshot{Changes: []engine.Change{
		{Path: "a.go", Group: engine.Staged, Status: "A"},
		{Path: "dir/sub/b.go", Group: engine.Unstaged, Status: "M"},
		{Path: "c.go", Group: engine.Unstaged, Status: "D"},
		{Path: "new.txt", Group: engine.Untracked, Status: "U"},
	}}
}

func TestItems(t *testing.T) {
	items := Items(snap())
	// 3 headers + 4 files
	if len(items) != 7 {
		t.Fatalf("items = %d", len(items))
	}
	if !items[0].Header || items[0].Group != engine.Staged || items[0].Count != 1 {
		t.Errorf("first = %+v", items[0])
	}
	if !items[2].Header || items[2].Count != 2 {
		t.Errorf("unstaged header = %+v", items[2])
	}
	// Empty groups are omitted.
	if got := Items(engine.Snapshot{Changes: []engine.Change{{Path: "x", Group: engine.Untracked}}}); len(got) != 2 {
		t.Errorf("single group items = %d", len(got))
	}
	if len(Items(engine.Snapshot{})) != 0 {
		t.Error("empty snapshot must have no items")
	}
}

func TestNavigation(t *testing.T) {
	items := Items(snap()) // H f H f f H f
	if First(items) != 1 || Last(items) != 6 {
		t.Errorf("First/Last = %d/%d", First(items), Last(items))
	}
	if First(nil) != -1 || Last(nil) != -1 {
		t.Error("empty First/Last")
	}
	for _, tc := range []struct{ from, delta, want int }{
		{1, 1, 3}, {3, 1, 4}, {4, 1, 6}, {6, 1, 6}, {6, -1, 4}, {3, -1, 1}, {1, -1, 1}, {1, 3, 6}, {6, -5, 1}, {1, 0, 1},
	} {
		if got := Move(items, tc.from, tc.delta); got != tc.want {
			t.Errorf("Move(%d,%d) = %d, want %d", tc.from, tc.delta, got, tc.want)
		}
	}
	if got := Move(nil, 0, 1); got != 0 {
		t.Errorf("Move on empty = %d", got)
	}
	k := engine.Key{Path: "c.go", Group: engine.Unstaged}
	if Index(items, k) != 4 || Index(items, engine.Key{Path: "zzz"}) != -1 {
		t.Error("Index")
	}
	for _, tc := range []struct{ at, want int }{{0, 1}, {2, 3}, {5, 6}, {6, 6}, {100, 6}, {-3, 1}} {
		if got := Nearest(items, tc.at); got != tc.want {
			t.Errorf("Nearest(%d) = %d, want %d", tc.at, got, tc.want)
		}
	}
	if Nearest(nil, 0) != -1 || Nearest([]Item{{Header: true}}, 0) != -1 {
		t.Error("Nearest without files")
	}
}

func TestEnsureVisible(t *testing.T) {
	items := Items(snap())
	for _, tc := range []struct{ scroll, cursor, height, want int }{
		{0, 1, 3, 0},  // visible already
		{0, 6, 3, 4},  // scroll down
		{5, 3, 3, 2},  // scroll up, bringing the heading above into view
		{2, 4, 3, 2},  // still visible
		{0, 3, 0, 0},  // no room
		{0, -1, 3, 0}, // no cursor
		{9, 1, 3, 0},  // top clamp
	} {
		if got := EnsureVisible(items, tc.scroll, tc.cursor, tc.height); got != tc.want {
			t.Errorf("EnsureVisible(%d,%d,%d) = %d, want %d", tc.scroll, tc.cursor, tc.height, got, tc.want)
		}
	}
}

func TestRender(t *testing.T) {
	items := Items(snap())
	for _, w := range []int{4, 12, 24, 40} {
		rows := Render(items, Params{Width: w, Height: 9, Cursor: 4, Focused: true}, th)
		if len(rows) != 9 {
			t.Fatalf("rows = %d", len(rows))
		}
		for i, r := range rows {
			if got := ansi.StringWidth(r); got != w {
				t.Errorf("w=%d row %d is %d wide: %q", w, i, got, ansi.Strip(r))
			}
		}
	}
	rows := Render(items, Params{Width: 30, Height: 9, Cursor: 2 + 2, Focused: true}, th)
	plain := func(i int) string { return ansi.Strip(rows[i]) }
	if !strings.HasPrefix(plain(0), "▾ Staged 1") {
		t.Errorf("header = %q", plain(0))
	}
	if !strings.Contains(plain(1), " A ") || !strings.Contains(plain(1), "a.go") {
		t.Errorf("file row = %q", plain(1))
	}
	if r := plain(3); !strings.Contains(r, "b.go") || !strings.Contains(r, "dir/sub") {
		t.Errorf("dir shown = %q", r)
	}
	if strings.TrimSpace(plain(8)) != "" {
		t.Errorf("padding row = %q", plain(8))
	}
	// Focused vs unfocused cursor rows use different backgrounds.
	foc := Render(items, Params{Width: 30, Height: 9, Cursor: 1, Focused: true}, th)[1]
	unf := Render(items, Params{Width: 30, Height: 9, Cursor: 1, Focused: false}, th)[1]
	if foc == unf {
		t.Error("focus should change the cursor row's style")
	}
	// Empty status falls back to M; scroll offset skips rows.
	odd := []Item{{Change: engine.Change{Path: "q.go"}}}
	if r := ansi.Strip(Render(odd, Params{Width: 20, Height: 1, Cursor: -1}, th)[0]); !strings.Contains(r, " M ") {
		t.Errorf("default status = %q", r)
	}
	if r := ansi.Strip(Render(items, Params{Width: 30, Height: 2, Scroll: 1, Cursor: -1}, th)[0]); !strings.Contains(r, "a.go") {
		t.Errorf("scrolled = %q", r)
	}
	// Long names show a continuation mark.
	long := []Item{{Change: engine.Change{Path: "x/" + strings.Repeat("n", 50) + ".go", Status: "M"}}}
	if r := ansi.Strip(Render(long, Params{Width: 20, Height: 1, Cursor: -1}, th)[0]); !strings.Contains(r, "›") {
		t.Errorf("long name = %q", r)
	}
}

func TestLocate(t *testing.T) {
	items := Items(snap())
	if i, ok := Locate(items, 0, 1); !ok || i != 1 {
		t.Errorf("file hit = %d %v", i, ok)
	}
	if _, ok := Locate(items, 0, 0); ok {
		t.Error("header must not be a hit")
	}
	if _, ok := Locate(items, 0, 50); ok {
		t.Error("past the end must not be a hit")
	}
	if i, ok := Locate(items, 2, 1); !ok || i != 3 {
		t.Errorf("scrolled hit = %d %v", i, ok)
	}
	if _, ok := Locate(items, 0, -1); ok {
		t.Error("negative y")
	}
}

func TestStatusColor(t *testing.T) {
	seen := map[string]bool{}
	for _, st := range []string{"A", "D", "!", "R", "C", "U", "M", ""} {
		seen[theme.Hex(StatusColor(st, th))] = true
	}
	if len(seen) != 5 { // green, red, mauve, teal, yellow
		t.Errorf("distinct status colors = %d", len(seen))
	}
}

func BenchmarkRender(b *testing.B) {
	var s engine.Snapshot
	for i := 0; i < 5000; i++ {
		s.Changes = append(s.Changes, engine.Change{Path: fmt.Sprintf("pkg%d/file%d.go", i%40, i), Group: engine.Group(i % 3), Status: "M"})
	}
	engine.SortChanges(s.Changes)
	items := Items(s)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Render(items, Params{Width: 40, Height: 50, Scroll: 1000, Cursor: 1010, Focused: true}, th)
	}
}

func TestTitled(t *testing.T) {
	changes := []engine.Change{{Path: "a.go", Group: 100, Status: "A"}, {Path: "b/c.go", Group: 100, Status: "M"}}
	items := Titled("abc123 fix the thing", 100, changes)
	if len(items) != 3 || !items[0].Header || items[0].Count != 2 || items[0].Title != "abc123 fix the thing" {
		t.Fatalf("items = %+v", items)
	}
	if items[1].Change.Path != "a.go" || items[2].Change.Path != "b/c.go" {
		t.Errorf("files = %+v", items[1:])
	}
	rows := Render(items, Params{Width: 40, Height: 3, Cursor: 1}, theme.Mocha())
	if got := ansi.Strip(rows[0]); !strings.HasPrefix(got, "▾ abc123 fix the thing 2") {
		t.Errorf("heading = %q", got)
	}
	if i := Index(items, engine.Key{Path: "b/c.go", Group: 100}); i != 2 {
		t.Errorf("Index = %d", i)
	}
}

func TestTitledHeadingNote(t *testing.T) {
	items := Titled("abc123 fix", 100, []engine.Change{{Path: "a.go", Group: 100, Status: "A"}})
	items[0].Note = "3 uncommitted (esc)"
	rows := Render(items, Params{Width: 60, Height: 2}, theme.Mocha())
	if got := ansi.Strip(rows[0]); !strings.HasPrefix(got, "▾ abc123 fix 1 · 3 uncommitted (esc)") {
		t.Errorf("heading = %q", got)
	}
}

func TestHorizontalScroll(t *testing.T) {
	th := theme.Mocha()
	items := []Item{{Change: engine.Change{Path: "internal/deeply/nested/dir/" + strings.Repeat("n", 30) + ".go", Status: "M"}}}
	long := Longest(items)
	if long != 30+3+2+len("internal/deeply/nested/dir") {
		t.Fatalf("Longest = %d", long)
	}
	if got := MaxScroll(long, 24); got != long-20 {
		t.Errorf("MaxScroll = %d", got)
	}
	if MaxScroll(long, 200) != 0 || MaxScroll(0, 24) != 0 {
		t.Error("nothing to scroll when everything fits")
	}
	at := func(off int) string {
		r := Render(items, Params{Width: 24, Height: 1, Cursor: -1, HScroll: off}, th)[0]
		if w := ansi.StringWidth(r); w != 24 {
			t.Fatalf("off=%d row is %d wide", off, w)
		}
		return ansi.Strip(r)
	}
	if r := at(0); !strings.HasSuffix(r, "›") || strings.Contains(r, "‹") || !strings.HasPrefix(r, "  M nnn") {
		t.Errorf("start = %q", r)
	}
	if r := at(10); !strings.HasPrefix(r, "  M ‹") || !strings.HasSuffix(r, "›") {
		t.Errorf("middle = %q", r)
	}
	end := at(MaxScroll(long, 24))
	if strings.Contains(end, "›") || !strings.Contains(end, "dir") || !strings.HasPrefix(end, "  M ‹") {
		t.Errorf("end = %q", end)
	}
	// The status letter never scrolls away, and headings stay put.
	hs := []Item{{Header: true, Group: engine.Unstaged, Count: 1}, items[0]}
	if r := ansi.Strip(Render(hs, Params{Width: 24, Height: 2, Cursor: -1, HScroll: 15}, th)[0]); !strings.Contains(r, "Unstaged") {
		t.Errorf("heading scrolled: %q", r)
	}
	for w := 0; w < 8; w++ { // tiny panels must not panic or overflow
		for _, off := range []int{0, 3, 99} {
			for _, r := range Render(items, Params{Width: w, Height: 1, Cursor: 0, HScroll: off}, th) {
				if ansi.StringWidth(r) != w {
					t.Errorf("w=%d off=%d row is %d wide", w, off, ansi.StringWidth(r))
				}
			}
		}
	}
}

func TestWideRuneAtTheLeftEdge(t *testing.T) {
	th := theme.Mocha()
	items := []Item{{Change: engine.Change{Path: "docs/日本abcdefghijklmnopqrstuvwxyz.md", Status: "M"}}}
	long := Longest(items)
	for w := 0; w < 45; w++ {
		end := MaxScroll(long, w)
		for off := 0; off <= end+2; off++ {
			r := Render(items, Params{Width: w, Height: 1, Cursor: 0, Focused: true, HScroll: off}, th)[0]
			if got := ansi.StringWidth(r); got != w {
				t.Fatalf("w=%d off=%d: row is %d wide: %q", w, off, got, ansi.Strip(r))
			}
			if w >= fileHead+2 && strings.Contains(ansi.Strip(r), "›") != (off < end) {
				t.Errorf("w=%d off=%d: continuation mark wrong: %q", w, off, ansi.Strip(r))
			}
		}
	}
	if r := ansi.Strip(Render(items, Params{Width: 15, Height: 1, Cursor: -1, HScroll: 2}, th)[0]); r != "  M ‹ abcdefgh›" {
		t.Errorf("straddling rune = %q", r)
	}
}
