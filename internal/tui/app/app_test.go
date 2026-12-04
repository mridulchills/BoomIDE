package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/diffview"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

// harness runs a Model the way Bubble Tea would: commands execute off the
// update loop and their messages come back through it.
type harness struct {
	t    *testing.T
	m    *Model
	msgs chan tea.Msg
}

func newHarness(t *testing.T, f engine.Client, cfg Config) *harness {
	t.Helper()
	cfg.Engine = f
	if cfg.PollInterval == 0 {
		cfg.PollInterval = -1
	}
	h := &harness{t: t, m: New(cfg), msgs: make(chan tea.Msg, 64)}
	t.Cleanup(h.m.Close)
	return h
}

func (h *harness) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if msg == nil {
			return
		}
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				h.run(c)
			}
			return
		}
		h.msgs <- msg
	}()
}

func (h *harness) send(msg tea.Msg) {
	_, cmd := h.m.Update(msg)
	h.run(cmd)
}

// settle delivers every pending message until things go quiet.
func (h *harness) settle() {
	for {
		select {
		case msg := <-h.msgs:
			h.send(msg)
		case <-time.After(40 * time.Millisecond):
			return
		}
	}
}

func (h *harness) start(w, ht int) {
	h.send(tea.WindowSizeMsg{Width: w, Height: ht})
	h.run(h.m.Init())
	h.settle()
}

func (h *harness) key(s string) {
	h.t.Helper()
	h.send(keyMsg(s))
	h.settle()
}

func keyMsg(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+d":
		return tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	case "super+p":
		return tea.KeyPressMsg{Code: 'p', Mod: tea.ModSuper}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "shift+left":
		return tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}
	case "shift+right":
		return tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

func (h *harness) mouse(msg tea.Msg) { h.send(msg); h.settle() }

func click(x, y int) tea.MouseClickMsg { return tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft} }
func move(x, y int) tea.MouseMotionMsg { return tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft} }
func release(x, y int) tea.MouseReleaseMsg {
	return tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft}
}

func (h *harness) screen() string { return ansi.Strip(h.m.View().Content) }

func (h *harness) line(y int) string { return strings.Split(h.screen(), "\n")[y] }

func (h *harness) must(substr string) {
	h.t.Helper()
	if s := h.screen(); !strings.Contains(s, substr) {
		h.t.Fatalf("screen lacks %q:\n%s", substr, s)
	}
}

func (h *harness) mustNot(substr string) {
	h.t.Helper()
	if s := h.screen(); strings.Contains(s, substr) {
		h.t.Fatalf("screen has %q:\n%s", substr, s)
	}
}

func goDiff(path string) engine.FileDiff {
	rows := []engine.Row{
		{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "package main"},
		{Kind: engine.Del, OldLine: 2, Text: `return "hello, " + name`},
		{Kind: engine.Add, NewLine: 2, Text: `return "hello, dear " + name`},
		{Kind: engine.Add, NewLine: 3, Text: "// added"},
	}
	for i := 3; i <= 40; i++ {
		rows = append(rows, engine.Row{Kind: engine.Context, OldLine: i, NewLine: i + 1, Text: fmt.Sprintf("line %d", i)})
	}
	second := []engine.Row{{Kind: engine.Del, OldLine: 90, Text: "removed"}, {Kind: engine.Add, NewLine: 90, Text: "added"}}
	return engine.FileDiff{Path: path, Hunks: []engine.Hunk{
		{OldStart: 1, NewStart: 1, Section: "func main()", Rows: rows},
		{OldStart: 90, NewStart: 91, Rows: second},
	}}
}

func fixture() *engine.Fake {
	snap := engine.Snapshot{Git: true, Branch: "feature", Ahead: 2, Behind: 1, Changes: []engine.Change{
		{Path: "a.go", Group: engine.Staged, Status: "A"},
		{Path: "src/main.go", Group: engine.Unstaged, Status: "M"},
		{Path: "z.go", Group: engine.Unstaged, Status: "D"},
		{Path: "new.txt", Group: engine.Untracked, Status: "U"},
	}}
	diffs := map[engine.Key]engine.FileDiff{}
	for _, c := range snap.Changes {
		diffs[c.Key()] = goDiff(c.Path)
	}
	return engine.NewFake(engine.Meta{Name: "demo", Root: "/demo", Git: true, Ready: true}, snap, diffs)
}

func TestStartupOpensFirstFile(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 30)
	h.must("BoomIDE")
	h.must("demo")
	h.must("feature ↑2 ↓1")
	h.must("4 changed")
	h.must("▾ Staged 1")
	h.must("▾ Untracked 1")
	h.must("a.go")  // title and list
	h.must("+3 -2") // stat for the open file
	h.must("@@ -1,40 +1,41 @@ func main()")
	if h.m.curKey == nil || h.m.curKey.Path != "a.go" || h.m.cur == nil {
		t.Fatalf("first file not opened: %+v", h.m.curKey)
	}
}

func TestFileNavigation(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 30)
	open := func() string { return h.m.curKey.Path }
	h.key("j")
	if open() != "src/main.go" {
		t.Fatalf("j -> %s", open())
	}
	h.key("down")
	h.key("j")
	if open() != "new.txt" {
		t.Fatalf("down,j -> %s", open())
	}
	h.key("j") // at the end: stays
	if open() != "new.txt" {
		t.Fatalf("clamped -> %s", open())
	}
	h.key("k")
	h.key("g")
	if open() != "a.go" {
		t.Fatalf("g -> %s", open())
	}
	h.key("k") // at the start: stays
	h.key("G")
	if open() != "new.txt" {
		t.Fatalf("G -> %s", open())
	}
	h.key("[")
	if open() != "z.go" {
		t.Fatalf("[ -> %s", open())
	}
	h.key("]")
	if open() != "new.txt" {
		t.Fatalf("] -> %s", open())
	}
	h.key("enter")
	if h.m.focus != keymap.Diff {
		t.Fatal("enter should focus the diff")
	}
	h.key("tab")
	if h.m.focus != keymap.Files {
		t.Fatal("tab should return to the files")
	}
	h.key("tab")
	h.key("esc") // no selection: back to files
	if h.m.focus != keymap.Files {
		t.Fatal("esc should return focus to files")
	}
	h.key("a") // unbound
}

func TestDiffCursorAndScroll(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 20) // diffH = 17
	h.key("enter")
	if h.m.dCursor != 0 {
		t.Fatalf("cursor = %d", h.m.dCursor)
	}
	h.key("j")
	h.key("down")
	h.key("k")
	if h.m.dCursor != 1 {
		t.Fatalf("cursor = %d", h.m.dCursor)
	}
	h.key("ctrl+d")
	if h.m.dCursor != 1+8 {
		t.Fatalf("half page: cursor = %d", h.m.dCursor)
	}
	h.key("space")
	if h.m.dCursor != 1+8+16 || h.m.dScroll == 0 {
		t.Fatalf("page: cursor=%d scroll=%d", h.m.dCursor, h.m.dScroll)
	}
	last := h.m.rows() - 1
	h.key("G")
	if h.m.dCursor != last || h.m.dScroll != last-h.m.lay.diffH+1 {
		t.Fatalf("G: cursor=%d scroll=%d last=%d", h.m.dCursor, h.m.dScroll, last)
	}
	h.send(keyMsg("ctrl+d"))
	h.send(tea.KeyPressMsg{Code: tea.KeyPgUp})
	h.send(keyMsg("g"))
	if h.m.dCursor != 0 || h.m.dScroll != 0 {
		t.Fatalf("g: cursor=%d scroll=%d", h.m.dCursor, h.m.dScroll)
	}
	h.send(tea.KeyPressMsg{Code: tea.KeyPgDown})
	h.send(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	// Hunks: header rows 0 and the second hunk's.
	h.send(keyMsg("g"))
	h.send(keyMsg("n"))
	second := h.m.cur.model.Hunks(false)[1]
	if h.m.dCursor != second {
		t.Fatalf("n: cursor=%d want %d", h.m.dCursor, second)
	}
	h.send(keyMsg("n")) // no further hunk
	if h.m.dCursor != second {
		t.Fatal("n past the last hunk moved the cursor")
	}
	h.send(keyMsg("N"))
	if h.m.dCursor != 0 {
		t.Fatalf("N: cursor=%d", h.m.dCursor)
	}
	h.send(keyMsg("N"))
	if h.m.dCursor != 0 {
		t.Fatal("N before the first hunk moved the cursor")
	}
	if !strings.Contains(h.screen(), "@@") {
		t.Error("hunk header not visible")
	}
}

func TestUnifiedToggleAndNarrowFallback(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 30)
	h.must("v unified view")
	if h.m.effUni {
		t.Fatal("wide pane should start side by side")
	}
	h.key("enter")
	h.send(keyMsg("g"))
	h.send(keyMsg("j")) // context row "package main" (line 1)
	h.send(keyMsg("j")) // paired row: old line 2 / new line 2
	h.send(keyMsg("j")) // add-only row: new line 3
	cursorLine, _ := h.m.lineAt(h.m.dCursor)
	if cursorLine != 3 {
		t.Fatalf("setup: cursor line = %d", cursorLine)
	}
	h.key("v")
	if !h.m.effUni {
		t.Fatal("v should switch to unified")
	}
	if got, _ := h.m.lineAt(h.m.dCursor); got != 3 {
		t.Errorf("cursor line after toggle = %d, want 3", got)
	}
	h.must("split view")
	h.key("v")
	if h.m.effUni {
		t.Fatal("v should switch back")
	}
	if got, _ := h.m.lineAt(h.m.dCursor); got != 3 {
		t.Errorf("cursor line after toggling back = %d, want 3", got)
	}

	// The reviewer's choice holds when the pane shrinks below the threshold.
	h.send(tea.WindowSizeMsg{Width: 60, Height: 30})
	if h.m.lay.diffW >= diffview.MinSideBySide {
		t.Fatal("test window is not narrow")
	}
	if h.m.effUni {
		t.Fatal("a narrow pane overrode the reviewer's side-by-side choice")
	}
	h.must("v unified view")
	// Toggling when nothing is loaded is harmless.
	e := newHarness(t, engine.NewFake(engine.Meta{Name: "e", Git: true, Ready: true}, engine.Snapshot{Git: true}, nil), Config{})
	e.start(140, 30)
	e.key("v")
	e.send(tea.WindowSizeMsg{Width: 70, Height: 30})
}

func TestSideBySideDefaultAtPaneWidths(t *testing.T) {
	// Half-pane widths keep two columns and offer v.
	for _, w := range []int{84, 100, 125} {
		h := newHarness(t, fixture(), Config{})
		h.start(w, 24)
		if h.m.effUni {
			t.Fatalf("w=%d (diffW=%d) started unified", w, h.m.lay.diffW)
		}
		h.must("v unified view")
		h.key("v")
		if !h.m.effUni {
			t.Fatalf("w=%d: v did not switch to unified", w)
		}
		h.must("v split view")
	}
}

func TestNarrowPaneDefaultsUnifiedAndVOverrides(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(80, 24)
	if h.m.lay.diffW >= diffview.MinSideBySide {
		t.Fatal("test window is not narrow")
	}
	if !h.m.effUni {
		t.Fatal("a too-narrow pane should start unified")
	}
	h.must("v split view")
	// Widening with no choice made follows the width.
	h.send(tea.WindowSizeMsg{Width: 140, Height: 24})
	if h.m.effUni {
		t.Fatal("widening should restore side by side")
	}
	h.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !h.m.effUni {
		t.Fatal("narrowing again should return to unified")
	}
	// v forces side by side even in the narrow pane, and the choice holds.
	h.key("v")
	if h.m.effUni {
		t.Fatal("v should override the narrow default")
	}
	h.must("v unified view")
	h.send(tea.WindowSizeMsg{Width: 70, Height: 24})
	if h.m.effUni {
		t.Fatal("resizing dropped the reviewer's choice")
	}
	h.key("v")
	if !h.m.effUni {
		t.Fatal("v should switch back to unified")
	}
}

func TestMouseFileClickAndWheel(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 24)
	// rows: 1 Staged header, 2 a.go, 3 Unstaged header, 4 src/main.go, 5 z.go, ...
	h.mouse(click(5, 4))
	if h.m.curKey.Path != "src/main.go" || h.m.focus != keymap.Files {
		t.Fatalf("click -> %v focus %v", h.m.curKey, h.m.focus)
	}
	h.mouse(click(5, 3)) // header: ignored
	if h.m.curKey.Path != "src/main.go" {
		t.Fatal("header click changed the file")
	}
	h.mouse(click(5, 20)) // empty list area
	h.mouse(tea.MouseClickMsg{X: 5, Y: 5, Button: tea.MouseRight})
	if h.m.curKey.Path != "src/main.go" {
		t.Fatal("right click opened a file")
	}

	// The wheel scrolls whatever is under the pointer.
	h.m.dScroll = 0
	h.mouse(tea.MouseWheelMsg{X: 80, Y: 10, Button: tea.MouseWheelDown})
	if h.m.dScroll != wheelStep {
		t.Fatalf("diff scroll = %d", h.m.dScroll)
	}
	h.mouse(tea.MouseWheelMsg{X: 80, Y: 10, Button: tea.MouseWheelUp})
	h.mouse(tea.MouseWheelMsg{X: 80, Y: 10, Button: tea.MouseWheelUp})
	if h.m.dScroll != 0 {
		t.Fatalf("diff scroll clamp = %d", h.m.dScroll)
	}
	h.mouse(tea.MouseWheelMsg{X: 80, Y: 10, Button: tea.MouseWheelLeft}) // ignored
	h.mouse(tea.MouseWheelMsg{X: 5, Y: 10, Button: tea.MouseWheelDown})  // list: too short to scroll
	if h.m.fScroll != 0 {
		t.Fatalf("list scroll = %d", h.m.fScroll)
	}
	h.mouse(tea.MouseWheelMsg{X: 1, Y: 0, Button: tea.MouseWheelDown}) // header row: nowhere
}

func TestMouseDragSelection(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 24)
	h.key("j") // src/main.go
	// Diff rows start at y=2. Row 0 = hunk header, 1 = context line 1, 2 = replace pair, 3 = add line 3.
	rightX := h.m.lay.diffX + h.m.lay.diffW - 10
	h.mouse(click(rightX, 2+1))
	if h.m.focus != keymap.Diff || h.m.dCursor != 1 || h.m.selActive {
		t.Fatalf("click: focus=%v cursor=%d sel=%v", h.m.focus, h.m.dCursor, h.m.selActive)
	}
	h.mouse(move(rightX, 2+3))
	if !h.m.Selection().Empty() == false {
		t.Fatal("drag produced no selection")
	}
	h.mouse(release(rightX, 2+3))
	sel := h.m.Selection()
	if sel.Path != "src/main.go" || sel.Side != selection.New || sel.StartLine != 1 || sel.EndLine != 3 {
		t.Fatalf("selection = %+v", sel)
	}
	if sel.Text != "package main\nreturn \"hello, dear \" + name\n// added" {
		t.Fatalf("selection text = %q", sel.Text)
	}
	h.must("src/main.go:1-3 (3 lines)")

	// Dragging in the left column selects the old side.
	h.mouse(click(h.m.lay.diffX+5, 2+1))
	h.mouse(move(h.m.lay.diffX+5, 2+2))
	h.mouse(release(h.m.lay.diffX+5, 2+2))
	if s := h.m.Selection(); s.Side != selection.Old || s.StartLine != 1 || s.EndLine != 2 {
		t.Fatalf("old selection = %+v", s)
	}

	// Dragging past the bottom autoscrolls and extends; past the top scrolls back.
	h.mouse(click(rightX, 2))
	h.mouse(move(rightX, 2+h.m.lay.diffH+3))
	h.mouse(move(rightX, 2+h.m.lay.diffH+3))
	if h.m.dScroll == 0 {
		t.Fatal("dragging below the pane should scroll")
	}
	h.mouse(move(rightX, 0))
	h.mouse(release(rightX, 0))

	// Dragging past the last row extends to it.
	h.m.dScroll = 0
	h.mouse(click(rightX, 2+1))
	h.mouse(tea.MouseMotionMsg{X: rightX, Y: 2 + h.m.lay.diffH - 1, Button: tea.MouseLeft})
	h.mouse(release(rightX, 2))

	// A plain click clears the selection; clicks on empty rows do nothing.
	h.mouse(click(rightX, 2+1))
	h.mouse(release(rightX, 2+1))
	if !h.m.Selection().Empty() {
		t.Fatal("click should clear the selection")
	}
	h.mouse(move(rightX, 5)) // motion with no drag in progress
	h.mouse(release(rightX, 5))
	h.mouse(click(rightX, 2+h.m.lay.diffH-1)) // possibly past the last row
}

func TestMouseDragUnified(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(100, 24)
	h.key("v")
	h.key("j")
	if !h.m.effUni {
		t.Fatal("expected unified")
	}
	x := h.m.lay.diffX + 20
	// unified rows: 0 hunk, 1 ctx(1), 2 del(old 2), 3 add(new 2), 4 add(new 3)
	h.mouse(click(x, 2+2))
	h.mouse(move(x, 2+3))
	h.mouse(release(x, 2+3))
	if s := h.m.Selection(); s.Side != selection.Old || s.StartLine != 2 || s.EndLine != 2 {
		t.Fatalf("unified deletion selection = %+v", s)
	}
}

func TestKeyboardSelection(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 24)
	h.key("enter")
	h.send(keyMsg("j")) // context line 1
	h.key("V")
	h.send(keyMsg("j"))
	h.send(keyMsg("j"))
	s := h.m.Selection()
	if s.StartLine != 1 || s.EndLine != 3 || s.Side != selection.New || s.Path != "a.go" {
		t.Fatalf("selection = %+v", s)
	}
	h.send(keyMsg("h")) // switch to the old column
	if s := h.m.Selection(); s.Side != selection.Old || s.EndLine != 2 {
		t.Fatalf("old selection = %+v", s)
	}
	h.send(keyMsg("l"))
	if h.m.Selection().Side != selection.New {
		t.Fatal("l should return to the new column")
	}
	h.key("V") // toggle off
	if !h.m.Selection().Empty() {
		t.Fatal("V should end the selection")
	}
	h.key("V")
	h.key("esc") // clears the selection first...
	if !h.m.Selection().Empty() || h.m.focus != keymap.Diff {
		t.Fatalf("esc: sel=%v focus=%v", h.m.Selection(), h.m.focus)
	}
	h.key("esc") // ...then goes back to the file list
	if h.m.focus != keymap.Files {
		t.Fatal("second esc should leave the diff")
	}

	// Unified: the side follows the row under the cursor, and h/l do nothing.
	h.key("v")
	h.key("tab")
	h.send(keyMsg("g"))
	h.send(keyMsg("j"))
	h.send(keyMsg("j")) // del row
	h.key("V")
	h.send(keyMsg("h"))
	if s := h.m.Selection(); s.Side != selection.Old || s.StartLine != 2 {
		t.Fatalf("unified selection = %+v", s)
	}
	// Selecting while nothing is loaded is harmless.
	e := newHarness(t, engine.NewFake(engine.Meta{Name: "e", Git: true, Ready: true}, engine.Snapshot{Git: true}, nil), Config{})
	e.start(140, 24)
	e.m.focus = keymap.Diff
	e.key("V")
	e.key("j")
	if !e.m.Selection().Empty() {
		t.Fatal("selection without a diff")
	}
}

func TestUnifiedNoteRowSelectsTheNewSide(t *testing.T) {
	f := fixture()
	d := goDiff("a.go")
	d.Notes = []engine.Note{{Line: 3, Head: "@ann why?"}}
	f.Set(engine.Key{Path: "a.go", Group: engine.Staged}, d)
	h := newHarness(t, f, Config{})
	h.start(140, 24)
	h.key("v")
	h.key("tab")
	h.send(keyMsg("g"))
	// unified rows: 0 hunk, 1 ctx(1), 2 del(old 2), 3 add(new 2), 4 add(new 3), 5 note, 6 ctx(old 3, new 4)
	for range 5 {
		h.send(keyMsg("j"))
	}
	h.key("V")
	h.send(keyMsg("j"))
	if s := h.m.Selection(); s.Side != selection.New || s.StartLine != 4 || s.EndLine != 4 {
		t.Fatalf("selection from a note row = %+v, want new line 4", s)
	}
}

func TestLiveRefresh(t *testing.T) {
	f := fixture()
	h := newHarness(t, f, Config{})
	h.start(140, 24)
	h.key("j") // src/main.go
	h.m.dScroll = 2
	h.key("enter")
	h.send(keyMsg("V"))

	// An unrelated file appears: the open file, scroll and selection survive.
	s, _ := f.Changes(context.Background())
	s.Changes = append(s.Changes, engine.Change{Path: "zz.go", Group: engine.Unstaged, Status: "M"})
	engine.SortChanges(s.Changes)
	f.Set(engine.Key{Path: "zz.go", Group: engine.Unstaged}, goDiff("zz.go"))
	f.Push(s)
	h.settle()
	h.must("5 changed")
	h.must("zz.go")
	if h.m.curKey.Path != "src/main.go" || h.m.dScroll != 2 || !h.m.selActive {
		t.Fatalf("unrelated change disturbed the view: %v scroll=%d sel=%v", h.m.curKey, h.m.dScroll, h.m.selActive)
	}

	// The open file's content changes: new diff shown, selection cleared.
	d := goDiff("src/main.go")
	d.Hunks[0].Rows[1].Text = "changed text here"
	f.Set(engine.Key{Path: "src/main.go", Group: engine.Unstaged}, d)
	h.send(pollMsg{})
	h.settle()
	h.must("changed text here")
	if h.m.selActive {
		t.Fatal("selection should clear when the diff changes")
	}

	// Same content again: nothing is disturbed.
	h.send(keyMsg("V"))
	h.send(pollMsg{})
	h.settle()
	if !h.m.selActive {
		t.Fatal("an unchanged diff must not clear the selection")
	}

	// The open file leaves the list: the nearest file opens instead.
	var rest []engine.Change
	for _, c := range s.Changes {
		if c.Path != "src/main.go" {
			rest = append(rest, c)
		}
	}
	s.Changes = rest
	f.Push(s)
	h.settle()
	if h.m.curKey.Path != "z.go" {
		t.Fatalf("nearest file = %v", h.m.curKey)
	}

	// Everything is committed.
	f.Push(engine.Snapshot{Git: true})
	h.settle()
	h.must("No changes")
	if h.m.curKey != nil || h.m.cursor != -1 {
		t.Fatalf("state after clean: %v %d", h.m.curKey, h.m.cursor)
	}
	h.send(pollMsg{}) // nothing open: harmless
	// ...and changes reappear: the first file opens by itself.
	f.Push(s)
	h.settle()
	if h.m.curKey == nil {
		t.Fatal("a file should open when changes reappear")
	}
}

func TestPollTickRearms(t *testing.T) {
	f := fixture()
	h := newHarness(t, f, Config{PollInterval: 5 * time.Millisecond})
	_, cmd := h.m.Update(pollMsg{}) // not started: Init would tick forever
	if cmd == nil {
		t.Fatal("poll should re-arm")
	}
	if h.m.Init() == nil {
		t.Fatal("Init should schedule polling")
	}
	h.m.curKey = &engine.Key{Path: "a.go", Group: engine.Staged}
	_, cmd = h.m.Update(pollMsg{})
	if cmd == nil {
		t.Fatal("poll should re-arm")
	}
}

func TestStaleDiffIgnored(t *testing.T) {
	f := fixture()
	m := New(Config{Engine: f, PollInterval: -1})
	defer m.Close()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
	s, _ := f.Changes(context.Background())
	first := m.applySnapshot(s) // a.go opens; its request is in flight...
	second := m.stepFile(1)     // ...when src/main.go opens
	m.Update(first())           // the old file answers first: dropped
	if m.cur != nil {
		t.Fatalf("answer for a file no longer open was applied: %+v", m.cur.key)
	}
	m.Update(second())
	src := engine.Key{Path: "src/main.go", Group: engine.Unstaged}
	if m.cur == nil || m.cur.key != src {
		t.Fatal("the open file's diff was not applied")
	}

	// Two reloads of the open file answer in reverse order: the older one
	// must not replace the newer.
	older := m.loadDiff(src)()
	d := goDiff("src/main.go")
	d.Hunks[0].Rows[1].Text = "newer text"
	f.Set(src, d)
	m.Update(m.loadDiff(src)())
	m.Update(older)
	if got := m.cur.raw.Hunks[0].Rows[1].Text; got != "newer text" {
		t.Fatalf("an out-of-order answer replaced the diff: %q", got)
	}
	m.applyDiff(diffMsg{}) // never requested: dropped
}

// gatedEngine holds Diff calls while hold is set, until release closes.
type gatedEngine struct {
	*engine.Fake
	hold    atomic.Bool
	release chan struct{}
	calls   atomic.Int32
}

func (g *gatedEngine) Diff(ctx context.Context, path string, group engine.Group) (engine.FileDiff, error) {
	g.calls.Add(1)
	if g.hold.Load() {
		select {
		case <-g.release:
		case <-ctx.Done():
		}
	}
	return g.Fake.Diff(ctx, path, group)
}

func TestPollSkipsWhileLoadInFlight(t *testing.T) {
	g := &gatedEngine{Fake: fixture(), release: make(chan struct{})}
	h := newHarness(t, g, Config{})
	h.start(140, 24)
	base := g.calls.Load()
	g.hold.Store(true)
	for i := 0; i < 3; i++ {
		h.send(pollMsg{})
	}
	h.settle()
	if got := g.calls.Load() - base; got != 1 {
		t.Fatalf("polls with a load in flight issued %d requests, want 1", got)
	}
	g.hold.Store(false)
	close(g.release)
	h.settle()
	h.send(pollMsg{})
	h.settle()
	if got := g.calls.Load() - base; got != 2 {
		t.Fatalf("poll after the answer issued %d requests in total, want 2", got)
	}
}

func TestFailedReloadKeepsDiff(t *testing.T) {
	f := fixture()
	h := newHarness(t, f, Config{})
	h.start(140, 24)
	h.key("enter")
	h.send(keyMsg("G"))
	h.key("V")
	h.send(keyMsg("k"))
	cursor, scroll := h.m.dCursor, h.m.dScroll
	f.DiffErr = errors.New("engine busy")
	h.send(pollMsg{})
	h.settle()
	h.mustNot("Cannot load diff")
	h.must("@@")
	if h.m.dCursor != cursor || h.m.dScroll != scroll || !h.m.selActive {
		t.Fatalf("a failed reload disturbed the view: cursor %d/%d scroll %d/%d sel=%v",
			h.m.dCursor, cursor, h.m.dScroll, scroll, h.m.selActive)
	}
}

func TestStreamErrorShownThenCleared(t *testing.T) {
	f := fixture()
	h := newHarness(t, f, Config{})
	h.start(140, 24)
	f.Fail(errors.New("change stream: connection reset"))
	h.settle()
	h.must("connection reset")
	// The stream is still read: the next snapshot clears the error.
	s, _ := f.Changes(context.Background())
	s.Branch = "next-branch"
	f.Push(s)
	h.settle()
	h.mustNot("connection reset")
	h.must("next-branch")
}

func TestSelectionStaysInAnchorHunk(t *testing.T) {
	// goDiff side-by-side rows: 0 header, 1-41 first hunk (new lines 1-41),
	// 42 header, 43 second hunk (line 90).
	contiguous := func(s selection.Selection) bool {
		return !s.Empty() && s.Lines() == strings.Count(s.Text, "\n")+1
	}
	h := newHarness(t, fixture(), Config{})
	h.start(140, 24)
	h.key("enter")

	// Keyboard, downward: the cursor stops at the last row of the hunk.
	h.send(keyMsg("j"))
	h.key("V")
	h.send(keyMsg("G"))
	if s := h.m.Selection(); !contiguous(s) || s.StartLine != 1 || s.EndLine != 41 || h.m.dCursor != 41 {
		t.Fatalf("down: cursor %d selection %+v", h.m.dCursor, s)
	}
	h.key("esc")

	// Keyboard, upward from the second hunk: the cursor stops at its header.
	h.send(keyMsg("G"))
	h.key("V")
	for i := 0; i < 3; i++ {
		h.send(keyMsg("k"))
	}
	if s := h.m.Selection(); !contiguous(s) || s.StartLine != 90 || s.EndLine != 90 || h.m.dCursor != 42 {
		t.Fatalf("up: cursor %d selection %+v", h.m.dCursor, s)
	}
	h.key("esc")

	// Mouse: dragging from the first hunk into the second stops at the first's end.
	h.m.dScroll = 23 // rows 23..43 on screen
	x := h.m.lay.diffX + h.m.lay.diffW - 5
	h.mouse(click(x, h.m.lay.diffTop+40-23))
	h.mouse(move(x, h.m.lay.diffTop+43-23))
	h.mouse(release(x, h.m.lay.diffTop+43-23))
	if s := h.m.Selection(); !contiguous(s) || s.StartLine != 40 || s.EndLine != 41 || h.m.dCursor != 41 {
		t.Fatalf("drag: cursor %d selection %+v", h.m.dCursor, s)
	}
}

// recPanel records the type of every message it receives.
type recPanel struct{ got map[string]bool }

func (*recPanel) ID() string { return "rec" }
func (p *recPanel) Update(msg tea.Msg, _ Host) tea.Cmd {
	p.got[fmt.Sprintf("%T", msg)] = true
	return nil
}
func (*recPanel) View(int, int, theme.Theme) []string { return nil }

func TestPanelGetsEveryMessage(t *testing.T) {
	f := fixture()
	p := &recPanel{got: map[string]bool{}}
	h := newHarness(t, f, Config{Panels: []Panel{p}})
	h.start(140, 24)
	h.m.OpenPanel("rec")
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	s, _ := f.Changes(context.Background())
	s.Branch = "other"
	f.Push(s)
	h.settle()
	h.send(pollMsg{})
	h.settle()
	h.send(errMsg{errors.New("x")})
	h.mouse(click(50, 5))
	h.mouse(move(50, 6))
	h.mouse(release(50, 6))
	h.mouse(tea.MouseWheelMsg{X: 50, Y: 5, Button: tea.MouseWheelDown})
	h.key("a")
	for _, want := range []string{
		"tea.WindowSizeMsg", "app.streamMsg", "app.diffMsg", "app.pollMsg", "app.errMsg",
		"tea.MouseClickMsg", "tea.MouseMotionMsg", "tea.MouseReleaseMsg", "tea.MouseWheelMsg", "tea.KeyPressMsg",
	} {
		if !p.got[want] {
			t.Errorf("panel never got %s (got %v)", want, p.got)
		}
	}
	// The app still handled them: the resize and the new snapshot took effect.
	if h.m.w != 120 || h.m.snap.Branch != "other" {
		t.Fatalf("app skipped messages while the panel was open: w=%d branch=%q", h.m.w, h.m.snap.Branch)
	}
}

func TestHelpOverlay(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 24)
	h.key("?")
	if h.m.panel == nil {
		t.Fatal("? should open help")
	}
	h.must("╭ help")
	h.must("Anywhere")
	h.must("quit")
	h.send(tea.MouseClickMsg{X: 5, Y: 3, Button: tea.MouseLeft}) // ignored while open
	h.send(tea.MouseWheelMsg{X: 5, Y: 3, Button: tea.MouseWheelDown})
	h.send(keyMsg("j")) // scrolls the help, not the file list
	if h.m.curKey.Path != "a.go" {
		t.Fatal("keys leaked through the overlay")
	}
	h.send(keyMsg("k"))
	h.key("esc")
	if h.m.panel != nil {
		t.Fatal("esc should close help")
	}
	h.key("?")
	h.key("?")
	if h.m.panel != nil {
		t.Fatal("? again should close help")
	}

	// A short window must scroll the help rather than lose its tail.
	h.send(tea.WindowSizeMsg{Width: 140, Height: 16})
	h.key("?")
	hp := h.m.panel.(*helpPanel)
	if hp.total <= hp.page {
		t.Fatalf("help should overflow a 16-row window: %d/%d", hp.total, hp.page)
	}
	for i := 0; i < 60; i++ {
		h.send(keyMsg("j"))
		_ = h.m.View() // the real loop renders after every update
	}
	h.must("Mouse:")
	for i := 0; i < 60; i++ {
		h.send(keyMsg("k"))
		_ = h.m.View()
	}
	h.must("Anywhere")
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40}) // taller than the help: it shrinks to fit
	h.send(tea.WindowSizeMsg{Width: 50, Height: 40})  // narrow: long rows truncate
	h.must("help")
	// ctrl+c quits even from the overlay.
	_, cmd := h.m.Update(keyMsg("ctrl+c"))
	if cmd == nil {
		t.Fatal("ctrl+c should quit from an overlay")
	}
	// Other messages reach the panel without effect.
	h.send(struct{}{})
}

type recordSink struct {
	got      []selection.Selection
	comments []string
}

func (r *recordSink) Send(s selection.Selection, comment string) error {
	r.got = append(r.got, s)
	r.comments = append(r.comments, comment)
	return nil
}

type testPanel struct {
	seen   []string
	closed bool
}

func (*testPanel) ID() string { return "finder" }
func (p *testPanel) Update(msg tea.Msg, h Host) tea.Cmd {
	switch m := msg.(type) {
	case tea.KeyPressMsg:
		p.seen = append(p.seen, m.String())
		if m.String() == "esc" {
			h.ClosePanel()
			p.closed = true
		}
	case struct{ n int }:
		p.seen = append(p.seen, fmt.Sprint("msg", m.n))
	}
	return nil
}
func (*testPanel) View(w, h int, th theme.Theme) []string {
	return []string{"finder body", strings.Repeat("x", w+10)}
}

func TestExtensionPoints(t *testing.T) {
	sink := &recordSink{}
	panel := &testPanel{}
	var gotHost Host
	keys := keymap.Default()
	keys.Register(keymap.Binding{Keys: []string{"cmd+p"}, Action: "panel:finder", Context: keymap.Global, Help: "find file"})
	keys.Register(keymap.Binding{Keys: []string{"x"}, Action: "custom.act", Context: keymap.Global})
	keys.Register(keymap.Binding{Keys: []string{"s"}, Action: "send", Context: keymap.Diff})
	keys.Register(keymap.Binding{Keys: []string{"w"}, Action: "nonexistent.panel", Context: keymap.Global})
	keys.Register(keymap.Binding{Keys: []string{"P"}, Action: "panel:missing", Context: keymap.Global})
	h := newHarness(t, fixture(), Config{
		Keys: keys, Sink: sink, Panels: []Panel{panel},
		Actions: map[keymap.Action]ActionFunc{
			"custom.act":      func(h Host) tea.Cmd { gotHost = h; return nil },
			"send":            func(h Host) tea.Cmd { _ = h.SendSelection(); return nil },
			keymap.ViewToggle: func(Host) tea.Cmd { return nil }, // override a built-in
		},
	})
	h.start(140, 24)

	h.key("x")
	if gotHost == nil {
		t.Fatal("custom action not run")
	}
	cur, ok := gotHost.Current()
	if !ok || cur.Path != "a.go" || len(gotHost.Snapshot().Changes) != 4 {
		t.Fatalf("host state: %+v %v", cur, ok)
	}

	h.key("v") // overridden: no toggle
	if h.m.effUni || h.m.unified != nil {
		t.Fatal("override ignored")
	}
	h.key("w")
	h.key("P")
	if h.m.panel != nil {
		t.Fatal("unknown panel opened")
	}

	h.send(keyMsg("super+p"))
	if h.m.panel != panel {
		t.Fatal("cmd+p should open the registered panel")
	}
	h.must("╭ finder")
	h.must("finder body")
	h.key("a")
	h.send(struct{ n int }{7})
	h.key("esc")
	if !panel.closed || len(panel.seen) != 3 || panel.seen[0] != "a" || panel.seen[1] != "msg7" {
		t.Fatalf("panel saw %v", panel.seen)
	}
	h.mustNot("finder body")

	// Selection reaches the sink.
	h.key("enter")
	h.send(keyMsg("j"))
	h.key("V")
	h.key("j")
	h.key("s")
	if len(sink.got) != 1 || sink.got[0].Path != "a.go" || sink.got[0].Lines() != 2 {
		t.Fatalf("sink got %+v", sink.got)
	}
	// Help lists the registered binding.
	h.key("esc")
	h.key("esc")
	h.key("?")
	h.must("find file")
}

func TestSendToAgentCarriesTheComment(t *testing.T) {
	sink := &recordSink{}
	h := newHarness(t, fixture(), Config{Sink: sink})
	h.start(140, 24)
	sel := selection.Selection{Path: "q.go", StartLine: 1, EndLine: 2, Text: "x"}
	if err := h.m.SendToAgent(sel, "why?"); err != nil {
		t.Fatal(err)
	}
	if err := h.m.SendSelection(); err != nil {
		t.Fatal(err)
	}
	if len(sink.got) != 2 || sink.got[0] != sel || sink.comments[0] != "why?" || sink.comments[1] != "" {
		t.Fatalf("sink got %+v %q", sink.got, sink.comments)
	}
}

func TestNotice(t *testing.T) {
	old := noticeTTL
	noticeTTL = 60 * time.Millisecond
	defer func() { noticeTTL = old }()

	h := newHarness(t, fixture(), Config{})
	h.start(140, 24)
	h.send(Notify("saved the thing")())
	h.must("saved the thing")
	h.send(NotifyError("could not do it")())
	h.must("could not do it")
	h.mustNot("saved the thing")
	// The first notice's timer must not clear the newer one early.
	h.send(noticeClearMsg{seq: 1})
	h.must("could not do it")
	h.send(NoticeMsg{Text: strings.Repeat("long ", 80)})
	h.must("long long")
	h.settle()
	time.Sleep(100 * time.Millisecond)
	h.settle()
	h.mustNot("long long")
	if h.m.notice.Text != "" {
		t.Fatalf("notice not cleared: %+v", h.m.notice)
	}
}

func TestDefaultSinkIsNoop(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 24)
	if err := h.m.SendSelection(); err != nil {
		t.Fatal(err)
	}
}

func TestQuit(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 24)
	_, cmd := h.m.Update(keyMsg("q"))
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q should quit")
	}
	if h.m.ctx.Err() == nil {
		t.Fatal("quitting should cancel background work")
	}
	// The closed stream ends quietly.
	h.settle()
	h.send(streamEndMsg{})
}

func TestEngineErrors(t *testing.T) {
	f := fixture()
	f.DiffErr = errors.New("diff exploded")
	h := newHarness(t, f, Config{})
	h.start(140, 24)
	h.must("Cannot load diff: diff exploded")
	// A later poll that succeeds replaces the error.
	f.DiffErr = nil
	h.send(pollMsg{})
	h.settle()
	h.mustNot("Cannot load diff")

	h.send(errMsg{errors.New("engine unreachable")})
	h.must("engine unreachable")
	h.send(metaMsg(engine.Meta{Name: "demo", Ready: true})) // ok
	f2 := &failing{Fake: fixture()}
	h2 := newHarness(t, f2, Config{})
	h2.start(140, 24)
	h2.must("meta failed")
}

type failing struct{ *engine.Fake }

func (*failing) Meta(context.Context) (engine.Meta, error) {
	return engine.Meta{}, errors.New("meta failed")
}

func TestEmptyStates(t *testing.T) {
	notGit := engine.NewFake(engine.Meta{Name: "plain", Ready: true}, engine.Snapshot{}, nil)
	h := newHarness(t, notGit, Config{})
	h.start(100, 20)
	h.must("Not a git repository")

	scanning := engine.NewFake(engine.Meta{Name: "big"}, engine.Snapshot{}, nil)
	h = newHarness(t, scanning, Config{})
	h.start(100, 20)
	h.must("Scanning workspace")

	bin := engine.NewFake(engine.Meta{Name: "b", Git: true, Ready: true},
		engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "x.png", Group: engine.Unstaged, Status: "M"}}},
		map[engine.Key]engine.FileDiff{{Path: "x.png", Group: engine.Unstaged}: {Path: "x.png", Binary: true}})
	h = newHarness(t, bin, Config{})
	h.start(100, 20)
	h.must("Binary file not shown")

	empty := engine.NewFake(engine.Meta{Name: "e", Git: true, Ready: true},
		engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "mode.sh", Group: engine.Unstaged, Status: "M"}}},
		map[engine.Key]engine.FileDiff{{Path: "mode.sh", Group: engine.Unstaged}: {Path: "mode.sh"}})
	h = newHarness(t, empty, Config{})
	h.start(100, 20)
	h.must("No textual changes")

	// Before anything loads: empty window and loading states render safely.
	m := New(Config{Engine: fixture()})
	defer m.Close()
	if m.View().Content != "" {
		t.Error("zero-size view should be empty")
	}
	m.Update(tea.WindowSizeMsg{Width: 10, Height: 3})
	if !strings.Contains(m.View().Content, "too small") {
		t.Error("tiny window should say so")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	m.curKey = &engine.Key{Path: "a.go"}
	if !strings.Contains(ansi.Strip(m.View().Content), "Loading…") {
		t.Error("loading state missing")
	}
	// A snapshot with files but nothing selected yet draws a blank pane.
	m.curKey = nil
	m.snap = engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "q"}}}
	m.meta = engine.Meta{Name: "x", Ready: true, Git: true}
	_ = m.View()
}

func TestViewFlags(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 24)
	v := h.m.View()
	if !v.AltScreen || v.MouseMode != tea.MouseModeCellMotion || v.BackgroundColor == nil || v.ForegroundColor == nil {
		t.Errorf("view flags: %+v", v)
	}
	if !v.KeyboardEnhancements.ReportAlternateKeys {
		t.Error("keyboard enhancements not requested")
	}
	if v.WindowTitle != "BoomIDE demo" {
		t.Errorf("title = %q", v.WindowTitle)
	}
}

func TestCustomTheme(t *testing.T) {
	th := theme.Mocha()
	th.Base = theme.RGB(0x000000)
	h := newHarness(t, fixture(), Config{Theme: &th})
	h.start(140, 24)
	if theme.Hex(h.m.View().BackgroundColor) != "#000000" {
		t.Error("theme not applied")
	}
}

func TestInitialRenderBeforeMeta(t *testing.T) {
	m := New(Config{Engine: fixture()})
	defer m.Close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, "…") {
		t.Errorf("header should show a placeholder before meta arrives:\n%s", s)
	}
}

func TestLayout(t *testing.T) {
	l := computeLayout(140, 30)
	if l.bodyH != 28 || l.listW != 39 || l.diffX != 40 || l.diffW != 100 || l.diffTop != 2 || l.diffH != 27 {
		t.Errorf("layout = %+v", l)
	}
	if !l.inList(0, 1) || l.inList(39, 1) || l.inList(5, 0) || l.inList(5, 29) {
		t.Error("inList bounds")
	}
	if !l.inDiff(40, 2) || l.inDiff(40, 1) || l.inDiff(140, 5) || l.inDiff(39, 5) || l.inDiff(50, 29) {
		t.Error("inDiff bounds")
	}
	if narrow := computeLayout(30, 10); narrow.listW > 15 || narrow.listW < 1 {
		t.Errorf("narrow listW = %d", narrow.listW)
	}
	if tiny := computeLayout(0, 0); tiny.bodyH != 0 || tiny.diffW != 0 || tiny.diffH != 0 {
		t.Errorf("tiny = %+v", tiny)
	}
}

func BenchmarkViewLargeDiff(b *testing.B) {
	var rows []engine.Row
	for i := 1; i <= 100000; i++ {
		if i%7 == 0 {
			rows = append(rows, engine.Row{Kind: engine.Del, OldLine: i, Text: "old content of the line"},
				engine.Row{Kind: engine.Add, NewLine: i, Text: "new content of the line"})
		} else {
			rows = append(rows, engine.Row{Kind: engine.Context, OldLine: i, NewLine: i, Text: "ordinary source code context line"})
		}
	}
	f := engine.NewFake(engine.Meta{Name: "big", Git: true, Ready: true},
		engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "big.go", Group: engine.Unstaged, Status: "M"}}},
		map[engine.Key]engine.FileDiff{{Path: "big.go", Group: engine.Unstaged}: {Path: "big.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows}}}})
	m := New(Config{Engine: f, PollInterval: -1})
	defer m.Close()
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	m.Update(metaMsg(engine.Meta{Name: "big", Ready: true, Git: true}))
	snap, _ := f.Changes(context.Background())
	m.Update(m.applySnapshot(snap)())
	m.dScroll = 50000
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Update(keyMsg("j"))
		_ = m.View()
	}
}

func TestNoticeCanReload(t *testing.T) {
	f := fixture()
	h := newHarness(t, f, Config{})
	h.start(100, 20)
	hits := f.DiffHits

	h.send(NoticeMsg{Text: "reload", Reload: true})
	h.must("reload")
	h.settle()
	if f.DiffHits <= hits {
		t.Error("Reload should re-read the open diff")
	}

	// Reload with no file open still refreshes the workspace description.
	empty := engine.NewFake(engine.Meta{Name: "first", Git: true, Ready: true}, engine.Snapshot{Git: true}, nil)
	h2 := newHarness(t, empty, Config{})
	h2.start(100, 20)
	empty2 := engine.NewFake(engine.Meta{Name: "second", Git: true, Ready: true}, engine.Snapshot{Git: true}, nil)
	h2.m.cfg.Engine = empty2
	h2.send(NoticeMsg{Reload: true})
	h2.settle()
	if h2.m.meta.Name != "second" {
		t.Errorf("meta = %q, want it re-read", h2.m.meta.Name)
	}
}
