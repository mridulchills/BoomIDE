package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
)

const (
	longOld = "OLDSTART " + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + " OLDEND"
	longNew = "NEWSTART " + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" + " NEWEND"
)

// wideFixture is a repository whose file names and diff lines are far wider
// than a half-width pane.
func wideFixture() *engine.Fake {
	names := []string{
		"internal/some/very/deeply/nested/package/directory/with_a_long_name.go",
		"short.go",
	}
	snap := engine.Snapshot{Git: true, Branch: "main"}
	diffs := map[engine.Key]engine.FileDiff{}
	for _, n := range names {
		c := engine.Change{Path: n, Group: engine.Unstaged, Status: "M"}
		snap.Changes = append(snap.Changes, c)
		rows := []engine.Row{
			{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "package main"},
			{Kind: engine.Del, OldLine: 2, Text: longOld},
			{Kind: engine.Add, NewLine: 2, Text: longNew},
		}
		for i := 3; i < 60; i++ {
			rows = append(rows, engine.Row{Kind: engine.Context, OldLine: i, NewLine: i, Text: fmt.Sprintf("line %d", i)})
		}
		diffs[c.Key()] = engine.FileDiff{Path: n, Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows}}}
	}
	return engine.NewFake(engine.Meta{Name: "wide", Git: true, Ready: true}, snap, diffs)
}

func wideHarness(t *testing.T, w, h int) *harness {
	t.Helper()
	hr := newHarness(t, wideFixture(), Config{})
	hr.start(w, h)
	return hr
}

func TestLayoutSizes(t *testing.T) {
	def := computeLayout(140, 30)
	if def.leftW != (def.diffW-1)/2 {
		t.Errorf("default split = %d of %d", def.leftW, def.diffW)
	}
	if got := layoutFor(140, 30, sizes{}); got != def {
		t.Errorf("zero sizes should be the default layout: %+v vs %+v", got, def)
	}
	cases := []struct {
		name  string
		w     int
		sz    sizes
		listW int
	}{
		{"wider", 140, sizes{listW: 60}, 60},
		{"narrower", 140, sizes{listW: 15}, 15},
		{"below the minimum", 140, sizes{listW: 2}, minListW},
		{"leaves the diff its minimum", 140, sizes{listW: 500}, 140 - 1 - minDiffW},
		{"tiny window", 30, sizes{listW: 500}, 12},
		{"hidden", 140, sizes{listW: 60, hidden: true}, 0},
	}
	for _, c := range cases {
		l := layoutFor(c.w, 30, c.sz)
		if l.listW != c.listW {
			t.Errorf("%s: listW = %d, want %d", c.name, l.listW, c.listW)
		}
		sep := 1
		if l.listW == 0 {
			sep = 0
		}
		if l.diffX != l.listW+sep || l.listW+sep+l.diffW != c.w {
			t.Errorf("%s: panes do not fill the window: %+v", c.name, l)
		}
	}
	// The split keeps both columns usable and is a share, so it scales.
	for _, p := range []int{1, 100, 500, 900, 999} {
		l := layoutFor(140, 30, sizes{split: p})
		if l.leftW < minColW || l.diffW-1-l.leftW < minColW {
			t.Errorf("split %d: columns %d | %d", p, l.leftW, l.diffW-1-l.leftW)
		}
	}
	if a, b := layoutFor(100, 30, sizes{split: 700}), layoutFor(200, 30, sizes{split: 700}); b.leftW <= a.leftW {
		t.Errorf("a wider window should give a wider old column: %d vs %d", a.leftW, b.leftW)
	}
	if l := layoutFor(30, 30, sizes{split: 900}); l.leftW != (l.diffW-1)/2 {
		t.Errorf("a pane with no room for two columns stays equal: %+v", l)
	}
	if got := permilleFor(101, 50); got != 500 {
		t.Errorf("permilleFor = %d", got)
	}
	if permilleFor(0, 0) < 1 || permilleFor(100, 1000) > 999 {
		t.Error("permilleFor out of range")
	}
	l := layoutFor(140, 30, sizes{listW: 30})
	if !l.onListDivider(30, 5) || l.onListDivider(29, 5) || l.onListDivider(30, 0) || !l.hasList() {
		t.Error("list divider bounds")
	}
	if !l.onColDivider(l.diffX+l.leftW, 5) || l.onColDivider(l.diffX+l.leftW, 1) {
		t.Error("column divider bounds")
	}
	if layoutFor(140, 30, sizes{hidden: true}).onListDivider(0, 5) {
		t.Error("a hidden list has no divider")
	}
}

func TestResizeKeys(t *testing.T) {
	h := wideHarness(t, 140, 30)
	w0, left0 := h.m.lay.listW, h.m.lay.leftW
	h.key(">")
	if h.m.lay.listW != w0+listStep {
		t.Errorf("> : listW %d -> %d", w0, h.m.lay.listW)
	}
	h.key("<")
	h.key("<")
	if h.m.lay.listW != w0-listStep {
		t.Errorf("< < : listW %d", h.m.lay.listW)
	}
	for i := 0; i < 40; i++ {
		h.send(keyMsg("<"))
	}
	if h.m.lay.listW != minListW {
		t.Errorf("list shrinks to its minimum, got %d", h.m.lay.listW)
	}
	for i := 0; i < 80; i++ {
		h.send(keyMsg(">"))
	}
	if h.m.lay.diffW != minDiffW {
		t.Errorf("list grows until the diff has its minimum, diffW = %d", h.m.lay.diffW)
	}
	// Narrowing the diff to its minimum puts it in unified mode; reset.
	for i := 0; i < 80; i++ {
		h.send(keyMsg("<"))
	}
	h.key("-")
	if h.m.lay.leftW >= left0 && h.m.lay.leftW >= (h.m.lay.diffW-1)/2 {
		t.Errorf("- should narrow the old column: %d", h.m.lay.leftW)
	}
	before := h.m.lay.leftW
	h.key("=")
	h.key("=")
	if h.m.lay.leftW <= before {
		t.Errorf("= should widen the old column: %d -> %d", before, h.m.lay.leftW)
	}
	for i := 0; i < 40; i++ {
		h.send(keyMsg("-"))
	}
	if h.m.lay.leftW != minColW {
		t.Errorf("old column minimum, got %d", h.m.lay.leftW)
	}
	for i := 0; i < 40; i++ {
		h.send(keyMsg("+"))
	}
	if r := h.m.lay.diffW - 1 - h.m.lay.leftW; r != minColW {
		t.Errorf("new column minimum, got %d", r)
	}
	// The screen follows: the divider sits where the layout says.
	row := h.line(h.m.lay.diffTop + 1)
	if x := strings.LastIndex(row, "│"); x < 0 {
		t.Errorf("no column divider drawn: %q", row)
	}
}

func TestSizesSurviveWindowResizes(t *testing.T) {
	h := wideHarness(t, 140, 30)
	for i := 0; i < 3; i++ {
		h.key(">")
	}
	want := h.m.lay.listW
	h.send(tea.WindowSizeMsg{Width: 150, Height: 30})
	if h.m.lay.listW != want {
		t.Errorf("listW after a resize = %d, want %d", h.m.lay.listW, want)
	}
	h.send(tea.WindowSizeMsg{Width: 50, Height: 30})
	if h.m.lay.diffW < minDiffW {
		t.Errorf("diff pane under its minimum in a small window: %+v", h.m.lay)
	}
}

func TestToggleFileList(t *testing.T) {
	h := wideHarness(t, 140, 30)
	h.must("▾ Unstaged")
	h.key("ctrl+b")
	if h.m.lay.listW != 0 || h.m.lay.diffX != 0 || h.m.lay.diffW != 140 {
		t.Fatalf("hidden layout = %+v", h.m.lay)
	}
	h.mustNot("▾ Unstaged")
	if h.m.focus != keymap.Diff {
		t.Error("focus should leave the hidden list")
	}
	for y, line := range strings.Split(h.screen(), "\n") {
		if w := len([]rune(line)); w != 140 {
			t.Errorf("row %d is %d wide", y, w)
		}
	}
	h.key("tab")
	if h.m.focus != keymap.Diff {
		t.Error("tab cannot focus a hidden list")
	}
	h.key("V")
	h.key("esc") // clears the selection...
	h.key("esc") // ...and then has no list to go back to
	if h.m.focus != keymap.Diff || h.m.diffParams().Cursor < 0 {
		t.Errorf("esc cannot focus a hidden list: focus=%v", h.m.focus)
	}
	h.key("<")
	if h.m.sz.hidden || h.m.lay.listW == 0 {
		t.Error("resizing the list brings it back")
	}
	h.key("ctrl+b")
	h.key("ctrl+b")
	h.must("▾ Unstaged")
	// A click in the old list area now lands in the diff.
	h.key("ctrl+b")
	h.mouse(click(3, h.m.lay.diffTop+1))
	if h.m.focus != keymap.Diff {
		t.Error("click should focus the diff")
	}
}

func TestDragDividers(t *testing.T) {
	h := wideHarness(t, 140, 30)
	l := h.m.lay
	h.mouse(click(l.listW, 5))
	h.mouse(move(60, 5))
	h.mouse(release(60, 5))
	if h.m.lay.listW != 60 {
		t.Errorf("drag list divider to 60: listW = %d", h.m.lay.listW)
	}
	if h.m.dragging || h.m.selActive {
		t.Error("a divider drag is not a selection")
	}
	h.mouse(move(10, 5)) // no button held: ignored
	l = h.m.lay
	x := l.diffX + l.leftW
	h.mouse(click(x, l.diffTop+2))
	h.mouse(move(l.diffX+20, l.diffTop+2))
	h.mouse(release(l.diffX+20, l.diffTop+2))
	if h.m.lay.leftW != 20 {
		t.Errorf("drag column divider to 20: leftW = %d", h.m.lay.leftW)
	}
	// Dragging far past the edge stops at the minimum.
	h.mouse(click(h.m.lay.diffX+h.m.lay.leftW, 5))
	h.mouse(move(0, 5))
	h.mouse(release(0, 5))
	if h.m.lay.leftW != minColW {
		t.Errorf("drag past the edge: leftW = %d", h.m.lay.leftW)
	}
	if h.m.selection != (selection.Selection{}) {
		t.Errorf("dragging a divider selected text: %+v", h.m.selection)
	}
}

func TestHorizontalScrollKeys(t *testing.T) {
	h := wideHarness(t, 100, 30)
	h.must("OLDSTART")
	h.must("NEWSTART")
	h.key("tab") // focus the diff
	h.key("shift+right")
	if h.m.dHScroll != hStep {
		t.Fatalf("shift+right scrolled to %d", h.m.dHScroll)
	}
	h.must("‹")
	h.mustNot("OLDSTART")
	h.mustNot("NEWSTART") // both columns moved together
	h.send(keyMsg("shift+right"))
	h.send(keyMsg("shift+right"))
	if h.m.dHScroll != 3*hStep {
		t.Errorf("shift+right: %d", h.m.dHScroll)
	}
	h.key("shift+left")
	if h.m.dHScroll != 2*hStep {
		t.Errorf("shift+left: %d", h.m.dHScroll)
	}
	h.key("0")
	if h.m.dHScroll != 0 {
		t.Errorf("0 should return to column 0, got %d", h.m.dHScroll)
	}
	h.key("shift+left")
	if h.m.dHScroll != 0 {
		t.Error("cannot scroll left of column 0")
	}
	for i := 0; i < 100; i++ {
		h.send(keyMsg("shift+right"))
	}
	max := h.m.dHScroll
	if max == 0 || max > len(longNew) {
		t.Errorf("clamped at %d", max)
	}
	h.must("OLDEND")
	h.must("NEWEND")
	if row := h.line(h.m.lay.diffTop + 1)[h.m.lay.diffX:]; strings.Contains(row, "›") {
		t.Errorf("nothing continues at the end: %q", row)
	}
	// The list did not move.
	if h.m.fHScroll != 0 {
		t.Errorf("list scrolled with the diff: %d", h.m.fHScroll)
	}
	// A new file starts at column 0 again.
	h.key("]")
	if h.m.dHScroll != 0 {
		t.Errorf("a new file starts at column 0, got %d", h.m.dHScroll)
	}
}

func TestFileListScrollsOnItsOwn(t *testing.T) {
	h := wideHarness(t, 100, 30)
	if h.m.focus != keymap.Files {
		t.Fatal("list starts focused")
	}
	h.key("shift+right")
	h.key("shift+right")
	if h.m.fHScroll != 2*hStep || h.m.dHScroll != 0 {
		t.Errorf("list scroll %d, diff scroll %d", h.m.fHScroll, h.m.dHScroll)
	}
	h.must("‹go  internal/some")
	h.key("shift+right")
	h.key("0")
	if h.m.fHScroll != 0 {
		t.Errorf("0 should reset the list: %d", h.m.fHScroll)
	}
	for i := 0; i < 50; i++ {
		h.send(keyMsg("shift+right"))
	}
	if h.m.fHScroll != filelistLimit(h.m) {
		t.Errorf("list clamps at %d, got %d", filelistLimit(h.m), h.m.fHScroll)
	}
	h.must("ested/package/directory")
	if row := h.line(h.m.lay.bodyTop)[:h.m.lay.listW]; strings.Contains(row, "›") {
		t.Errorf("nothing continues at the end: %q", row)
	}
	// l and right still open the diff.
	for _, k := range []string{"enter", "l", "right"} {
		h.m.focus = keymap.Files
		h.key(k)
		if h.m.focus != keymap.Diff {
			t.Errorf("%s focuses the diff", k)
		}
	}
}

func TestListScrollFollowsAShorterList(t *testing.T) {
	f := wideFixture()
	h := newHarness(t, f, Config{})
	h.start(100, 30)
	h.key("j")
	if h.m.curKey == nil || h.m.curKey.Path != "short.go" {
		t.Fatalf("open file = %v", h.m.curKey)
	}
	for i := 0; i < 50; i++ {
		h.send(keyMsg("shift+right"))
	}
	if h.m.fHScroll == 0 {
		t.Fatal("the list did not scroll")
	}
	// The long file is committed; the open file stays listed and unchanged.
	s, _ := f.Changes(context.Background())
	var keep []engine.Change
	for _, c := range s.Changes {
		if c.Path == "short.go" {
			keep = append(keep, c)
		}
	}
	s.Changes = keep
	f.Push(s)
	h.settle()
	if h.m.fHScroll != filelistLimit(h.m) {
		t.Errorf("list scroll %d, limit %d", h.m.fHScroll, filelistLimit(h.m))
	}
	h.must("  M short.go")
}

func filelistLimit(m *Model) int { return max(m.listLong-(m.lay.listW-4), 0) }

func TestMouseHorizontalScroll(t *testing.T) {
	h := wideHarness(t, 100, 30)
	l := h.m.lay
	inDiff := func(b tea.MouseButton, mod tea.KeyMod) tea.MouseWheelMsg {
		return tea.MouseWheelMsg{X: l.diffX + 5, Y: l.diffTop + 2, Button: b, Mod: mod}
	}
	h.mouse(inDiff(tea.MouseWheelRight, 0))
	if h.m.dHScroll != wheelHStep || h.m.fHScroll != 0 {
		t.Errorf("horizontal wheel over the diff: %d / %d", h.m.dHScroll, h.m.fHScroll)
	}
	h.mouse(inDiff(tea.MouseWheelDown, tea.ModShift))
	if h.m.dHScroll != 2*wheelHStep || h.m.dScroll != 0 {
		t.Errorf("shift+wheel down scrolls right, not down: h=%d v=%d", h.m.dHScroll, h.m.dScroll)
	}
	h.mouse(inDiff(tea.MouseWheelUp, tea.ModShift))
	h.mouse(inDiff(tea.MouseWheelLeft, 0))
	h.mouse(inDiff(tea.MouseWheelLeft, 0))
	if h.m.dHScroll != 0 {
		t.Errorf("scrolling back left: %d", h.m.dHScroll)
	}
	h.mouse(tea.MouseWheelMsg{X: 3, Y: 4, Button: tea.MouseWheelRight})
	if h.m.fHScroll != wheelHStep || h.m.dHScroll != 0 {
		t.Errorf("pointer over the list: list %d diff %d", h.m.fHScroll, h.m.dHScroll)
	}
	// The plain wheel still scrolls vertically.
	h.mouse(inDiff(tea.MouseWheelDown, 0))
	if h.m.dScroll != wheelStep {
		t.Errorf("plain wheel scrolls vertically: %d", h.m.dScroll)
	}
	// A wheel over the title or the divider does nothing sideways.
	h.mouse(tea.MouseWheelMsg{X: l.diffX + 5, Y: 0, Button: tea.MouseWheelRight})
	if h.m.dHScroll != 0 {
		t.Errorf("wheel off the panes scrolled: %d", h.m.dHScroll)
	}
}

func TestSelectionKeepsFullTextWhileScrolled(t *testing.T) {
	sink := &recordSink{}
	h := newHarness(t, wideFixture(), Config{Sink: sink})
	h.start(100, 30)
	h.key("tab")
	h.key("j") // the cursor starts on the first hunk header
	h.key("j")
	h.key("h") // old column
	h.key("V")
	h.key("shift+right")
	h.key("shift+right")
	h.must("‹")
	sel := h.m.Selection()
	if !strings.Contains(sel.Text, longOld) {
		t.Errorf("selection lost text while scrolled: %q", sel.Text)
	}
	if err := h.m.SendSelection(); err != nil {
		t.Fatal(err)
	}
	if len(sink.got) != 1 || !strings.Contains(sink.got[0].Text, longOld) {
		t.Errorf("hand-off text = %+v", sink.got)
	}
	// And a mouse drag in a scrolled pane selects the line under the pointer.
	h.key("esc")
	h.key("esc")
	l := h.m.lay
	h.mouse(click(l.diffX+l.leftW+3, l.diffTop+2))
	h.mouse(move(l.diffX+l.leftW+3, l.diffTop+2))
	h.mouse(release(l.diffX+l.leftW+3, l.diffTop+2))
	if sel := h.m.Selection(); sel.Side != selection.New || !strings.Contains(sel.Text, longNew) {
		t.Errorf("mouse selection = %+v", sel)
	}
}

func TestSideKeysDoNotScroll(t *testing.T) {
	h := wideHarness(t, 140, 30)
	h.key("tab")
	for k, want := range map[string]selection.Side{"h": selection.Old, "l": selection.New, "left": selection.Old, "right": selection.New} {
		h.key(k)
		if h.m.dSide != want || h.m.dHScroll != 0 {
			t.Errorf("%s: side %v, scroll %d", k, h.m.dSide, h.m.dHScroll)
		}
	}
	h.key("l") // map order above is random; pin the side before scrolling
	h.key("shift+right")
	if h.m.dSide != selection.New || h.m.dHScroll != hStep {
		t.Errorf("shift+right: side %v, scroll %d", h.m.dSide, h.m.dHScroll)
	}
}

func TestEveryRowReachableInAShortTerminal(t *testing.T) {
	for _, hgt := range []int{8, 12, 20} {
		h := newHarness(t, wideFixture(), Config{})
		h.start(100, hgt)
		// Diff: G reaches the last row and it is drawn.
		h.key("tab")
		h.key("G")
		n := h.m.rows()
		if h.m.dCursor != n-1 || h.m.dScroll+h.m.lay.diffH < n {
			t.Fatalf("h=%d: cursor %d scroll %d of %d rows, view %d", hgt, h.m.dCursor, h.m.dScroll, n, h.m.lay.diffH)
		}
		h.must("line 59")
		// Wheel past the end still shows the last row at the bottom.
		for i := 0; i < 50; i++ {
			h.send(tea.MouseWheelMsg{X: 60, Y: 4, Button: tea.MouseWheelDown})
		}
		h.must("line 59")
		if h.m.dScroll != n-h.m.lay.diffH {
			t.Errorf("h=%d: max scroll %d, want %d", hgt, h.m.dScroll, n-h.m.lay.diffH)
		}
	}
	// File list: more files than rows.
	snap := engine.Snapshot{Git: true}
	diffs := map[engine.Key]engine.FileDiff{}
	for i := 0; i < 40; i++ {
		c := engine.Change{Path: fmt.Sprintf("f%02d.go", i), Group: engine.Unstaged, Status: "M"}
		snap.Changes = append(snap.Changes, c)
		diffs[c.Key()] = goDiff(c.Path)
	}
	h := newHarness(t, engine.NewFake(engine.Meta{Name: "many", Git: true, Ready: true}, snap, diffs), Config{})
	h.start(100, 20)
	h.key("G")
	h.must("f39.go")
	for i := 0; i < 60; i++ {
		h.send(tea.MouseWheelMsg{X: 3, Y: 4, Button: tea.MouseWheelDown})
	}
	h.must("f39.go")
	if h.m.fScroll != len(h.m.items)-h.m.lay.bodyH {
		t.Errorf("list max scroll = %d, want %d", h.m.fScroll, len(h.m.items)-h.m.lay.bodyH)
	}
}

func TestHelpListsTheNewKeys(t *testing.T) {
	h := wideHarness(t, 120, 60)
	h.key("?")
	for _, want := range []string{"narrower file list", "wider file list", "hide / show the file list", "narrower old column", "scroll the diff left", "scroll the file names right", "scroll back to the first column", "shift+wheel"} {
		h.must(want)
	}
}

func TestKeyBindingsDoNotCollide(t *testing.T) {
	km := keymap.Default()
	reserved := []string{"q", "?", "j", "k", "g", "G", "n", "N", "V", "v", "tab", "[", "]", "super+e", "super+k", "super+t", "super+w", "a", "s", "u", "c", "P", "U", "L", "B", "R", "o", "e"}
	mine := map[string]keymap.Action{"<": keymap.ListNarrow, ">": keymap.ListWiden, "-": keymap.SplitOldNarr, "=": keymap.SplitOldWide, "+": keymap.SplitOldWide, "ctrl+b": keymap.ListToggle}
	for k, want := range mine {
		for _, r := range reserved {
			if k == r {
				t.Errorf("%q is reserved", k)
			}
		}
		for _, ctx := range []keymap.Context{keymap.Global, keymap.Files, keymap.Diff} {
			if got, _ := km.Lookup(ctx, k); got != want {
				t.Errorf("%s in %s = %q, want %q", k, ctx, got, want)
			}
		}
	}
	for _, ctx := range []keymap.Context{keymap.Files, keymap.Diff} {
		for k, want := range map[string]keymap.Action{"shift+left": keymap.ScrollLeft, "shift+right": keymap.ScrollRight, "0": keymap.ScrollReset} {
			if got, _ := km.Lookup(ctx, k); got != want {
				t.Errorf("%s in %s = %q, want %q", k, ctx, got, want)
			}
		}
	}
	// The keys that were there before keep their actions.
	for _, c := range []struct {
		ctx  keymap.Context
		keys []string
		want keymap.Action
	}{
		{keymap.Files, []string{"enter", "l", "right"}, keymap.ListOpen},
		{keymap.Diff, []string{"h", "left"}, keymap.SideOld},
		{keymap.Diff, []string{"l", "right"}, keymap.SideNew},
	} {
		for _, k := range c.keys {
			if got, _ := km.Lookup(c.ctx, k); got != c.want {
				t.Errorf("%s in %s = %q, want %q", k, c.ctx, got, c.want)
			}
		}
	}
	for _, k := range []string{"ctrl+left", "ctrl+right", "ctrl+up", "ctrl+down", "alt+up", "alt+down", "super+up", "super+down"} {
		if got, ok := km.Lookup(keymap.Diff, k); ok {
			t.Errorf("%s is the terminal layer's, bound to %q", k, got)
		}
	}
}

func BenchmarkViewLargeDiffScrolled(b *testing.B) {
	var rows []engine.Row
	for i := 1; i <= 100000; i++ {
		rows = append(rows, engine.Row{Kind: engine.Context, OldLine: i, NewLine: i, Text: strings.Repeat("ordinary source code context line ", 6)})
	}
	f := engine.NewFake(engine.Meta{Name: "big", Git: true, Ready: true},
		engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "big.go", Group: engine.Unstaged, Status: "M"}}},
		map[engine.Key]engine.FileDiff{{Path: "big.go", Group: engine.Unstaged}: {Path: "big.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows}}}})
	m := New(Config{Engine: f, PollInterval: -1})
	defer m.Close()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	snap, _ := f.Changes(context.Background())
	m.Update(m.applySnapshot(snap)())
	m.dScroll = 50000
	m.dHScroll = 40
	m.clampAll()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Update(keyMsg("j"))
		m.Update(tea.MouseWheelMsg{X: 70, Y: 10, Button: tea.MouseWheelRight})
		m.Update(tea.MouseWheelMsg{X: 70, Y: 10, Button: tea.MouseWheelLeft})
		_ = m.View()
	}
}
