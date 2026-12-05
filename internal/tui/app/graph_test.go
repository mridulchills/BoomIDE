package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
)

func graphOf(hashes ...string) engine.Graph {
	g := engine.Graph{Available: true, Name: "feat/x", Base: "origin/dev", MergeBase: "9f8e7d6c5b4a", Ahead: len(hashes), Upstream: "origin/feat/x"}
	if len(hashes) > 0 {
		g.Head = hashes[0]
	}
	for i, h := range hashes {
		c := engine.GraphCommit{Hash: h, Short: h, Subject: "subject " + h, Author: "Bob", Date: "2 hours ago", Class: engine.ClassHead}
		if i+1 < len(hashes) {
			c.Parents = []string{hashes[i+1]}
		}
		g.Commits = append(g.Commits, c)
	}
	return g
}

func ctrlG() tea.KeyPressMsg { return tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl} }

// pump delivers messages for d, so timers and background reads can land.
func (h *harness) pump(d time.Duration) {
	end := time.After(d)
	for {
		select {
		case msg := <-h.msgs:
			h.send(msg)
		case <-end:
			return
		}
	}
}

// eventually pumps messages until the screen has substr.
func (h *harness) eventually(substr string) {
	h.t.Helper()
	for i := 0; i < 60; i++ {
		if strings.Contains(h.screen(), substr) {
			return
		}
		h.pump(60 * time.Millisecond)
	}
	h.t.Fatalf("screen never showed %q:\n%s", substr, h.screen())
}

// eventuallyNot pumps messages until the screen lacks substr.
func (h *harness) eventuallyNot(substr string) {
	h.t.Helper()
	for i := 0; i < 60; i++ {
		if !strings.Contains(h.screen(), substr) {
			return
		}
		h.pump(60 * time.Millisecond)
	}
	h.t.Fatalf("screen still shows %q:\n%s", substr, h.screen())
}

type opened struct {
	mu   sync.Mutex
	list []engine.Commit
}

func (o *opened) hook(_ Host, c engine.Commit) tea.Cmd {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.list = append(o.list, c)
	return nil
}

func (o *opened) hashes() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []string
	for _, c := range o.list {
		out = append(out, c.Hash)
	}
	return out
}

func graphHarness(t *testing.T, g engine.Graph, cfg Config) (*harness, *engine.GitFake, *opened) {
	t.Helper()
	gf := &engine.GitFake{GraphInfo: g}
	op := &opened{}
	cfg.Graph, cfg.OpenCommit = gf, op.hook
	if cfg.RefreshInterval == 0 {
		cfg.RefreshInterval = -1
	}
	return newHarness(t, fixture(), cfg), gf, op
}

func TestGraphPanelSplitsTheFileListPane(t *testing.T) {
	h, _, _ := graphHarness(t, graphOf("aaa1", "bbb2", "ccc3"), Config{})
	h.start(140, 30)
	h.must("Branch graph")
	h.must("feat/x → origin/dev")
	h.must("subject aaa1")
	h.must("[feat/x]")
	if l := h.m.lay; l.listH+l.graphH != l.bodyH || l.graphH < minGraphH || l.listH < minFilesH || l.graphTop != l.bodyTop+l.listH {
		t.Errorf("layout = %+v", l)
	}
	// The graph is under the file list, in the same pane, and the diff stays whole.
	h.must("▾ Staged 1")
	h.must("@@ -1,40 +1,41 @@")
	graphY := strings.Index(h.screen(), "Branch graph")
	if graphY < strings.Index(h.screen(), "▾ Untracked 1") {
		t.Error("the graph sits above the file list")
	}
}

func TestGraphPanelNeedsRoomAndASource(t *testing.T) {
	h, _, _ := graphHarness(t, graphOf("aaa1"), Config{})
	h.start(140, 11) // body of 9 rows cannot hold 4 + 6
	h.mustNot("Branch graph")
	h.send(tea.WindowSizeMsg{Width: 140, Height: 12})
	h.must("Branch graph")
	if l := h.m.lay; l.listH != minFilesH || l.graphH != minGraphH {
		t.Errorf("at the minimum: %+v", l)
	}
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	if l := h.m.lay; l.listH != l.graphH && l.listH != l.graphH+1 && l.listH+l.graphH != l.bodyH {
		t.Errorf("half and half: %+v", l)
	}

	plain := newHarness(t, fixture(), Config{})
	plain.start(140, 30)
	plain.mustNot("Branch graph")
	if plain.m.lay.graphH != 0 || plain.m.lay.listH != plain.m.lay.bodyH {
		t.Errorf("no source, no panel: %+v", plain.m.lay)
	}
}

func TestGraphPanelToggleKey(t *testing.T) {
	h, gf, _ := graphHarness(t, graphOf("aaa1"), Config{})
	h.start(140, 30)
	h.send(ctrlG())
	h.settle()
	h.mustNot("Branch graph")
	if h.m.lay.listH != h.m.lay.bodyH {
		t.Errorf("hidden: the file list gets the whole pane: %+v", h.m.lay)
	}
	before := len(gf.Calls())
	h.send(ctrlG())
	h.settle()
	h.must("Branch graph")
	if len(gf.Calls()) <= before {
		t.Error("showing the panel again reads the graph")
	}
	// Hidden while it has focus: focus returns to the file list.
	h.key("tab")
	if h.m.focus != keymap.Graph {
		t.Fatalf("focus = %v", h.m.focus)
	}
	h.send(ctrlG())
	h.settle()
	if h.m.focus != keymap.Files {
		t.Errorf("focus = %v after hiding the focused graph", h.m.focus)
	}
	// The key is listed in help.
	h.key("?")
	h.must("branch graph under the file list")
	h.key("esc")
	// Hiding the file list hides the graph with it.
	h.send(ctrlG())
	h.settle()
	h.send(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	h.settle()
	h.mustNot("Branch graph")
}

func TestGraphFocusCycleAndKeys(t *testing.T) {
	h, _, op := graphHarness(t, graphOf("aaa1", "bbb2", "ccc3"), Config{})
	h.start(140, 30)
	h.key("tab")
	if h.m.focus != keymap.Graph {
		t.Fatalf("tab from files: %v", h.m.focus)
	}
	h.key("tab")
	if h.m.focus != keymap.Diff {
		t.Fatalf("tab from graph: %v", h.m.focus)
	}
	h.key("tab")
	if h.m.focus != keymap.Files {
		t.Fatalf("tab from diff: %v", h.m.focus)
	}
	h.key("tab")
	h.key("j")
	h.key("j")
	if h.m.gCursor != 2 {
		t.Fatalf("cursor = %d", h.m.gCursor)
	}
	h.key("j") // clamps
	if h.m.gCursor != 2 {
		t.Fatalf("cursor = %d", h.m.gCursor)
	}
	h.key("g")
	if h.m.gCursor != 0 {
		t.Fatalf("g: cursor = %d", h.m.gCursor)
	}
	h.key("G")
	if h.m.gCursor != 2 {
		t.Fatalf("G: cursor = %d", h.m.gCursor)
	}
	h.key("k")
	h.key("enter")
	if got := op.hashes(); len(got) != 1 || got[0] != "bbb2" {
		t.Fatalf("opened = %v", got)
	}
	h.send(tea.KeyPressMsg{Code: tea.KeyPgUp})
	h.send(tea.KeyPressMsg{Code: tea.KeyPgDown})
	h.send(tea.KeyPressMsg{Code: tea.KeyUp})
	h.send(tea.KeyPressMsg{Code: tea.KeyDown})
	h.key("esc")
	if h.m.focus != keymap.Files {
		t.Errorf("esc: focus = %v", h.m.focus)
	}
}

func TestGraphClickAndWheel(t *testing.T) {
	h, _, op := graphHarness(t, graphOf("aaa1", "bbb2", "ccc3"), Config{})
	h.start(140, 30)
	l := h.m.lay
	// Row 0 of the panel is the branch summary: it focuses but opens nothing.
	h.mouse(click(3, l.graphTop+1))
	if h.m.focus != keymap.Graph || len(op.hashes()) != 0 {
		t.Fatalf("summary click: focus %v opened %v", h.m.focus, op.hashes())
	}
	// Rows: summary, upstream, commit 0, commit 1, ...
	h.mouse(click(3, l.graphTop+1+3))
	if got := op.hashes(); len(got) != 1 || got[0] != "bbb2" || h.m.gCursor != 1 {
		t.Fatalf("click opened %v cursor %d", got, h.m.gCursor)
	}
	// The wheel scrolls the panel, not the file list.
	h.m.gScroll = 0
	fs := h.m.fScroll
	h.mouse(tea.MouseWheelMsg{X: 3, Y: l.graphTop + 2, Button: tea.MouseWheelDown})
	h.mouse(tea.MouseWheelMsg{X: 3, Y: l.graphTop + 2, Button: tea.MouseWheelUp})
	if h.m.fScroll != fs {
		t.Error("the wheel over the graph scrolled the file list")
	}
	// Clicking a file still works above the divider.
	h.mouse(click(3, l.bodyTop+1))
	if h.m.focus != keymap.Files {
		t.Errorf("focus = %v", h.m.focus)
	}
}

func TestGraphDividerDragResizes(t *testing.T) {
	h, _, _ := graphHarness(t, graphOf("aaa1"), Config{})
	h.start(140, 40)
	l := h.m.lay
	h.mouse(click(3, l.graphTop))
	h.mouse(move(3, l.graphTop-8))
	h.mouse(release(3, l.graphTop-8))
	if got := h.m.lay.graphH; got != l.graphH+8 {
		t.Errorf("graphH = %d, want %d", got, l.graphH+8)
	}
	// Dragged all the way up: the file list keeps its minimum.
	l = h.m.lay
	h.mouse(click(3, l.graphTop))
	h.mouse(move(3, 0))
	h.mouse(release(3, 0))
	if h.m.lay.listH != minFilesH {
		t.Errorf("listH = %d", h.m.lay.listH)
	}
	// And all the way down: the graph keeps its minimum.
	l = h.m.lay
	h.mouse(click(3, l.graphTop))
	h.mouse(move(3, 39))
	h.mouse(release(3, 39))
	if h.m.lay.graphH != minGraphH {
		t.Errorf("graphH = %d", h.m.lay.graphH)
	}
	// The width divider still drags, and the heights survive a resize.
	h.mouse(click(h.m.lay.listW, 3))
	h.mouse(move(50, 3))
	h.mouse(release(50, 3))
	if h.m.lay.listW != 50 {
		t.Errorf("listW = %d", h.m.lay.listW)
	}
	h.send(tea.WindowSizeMsg{Width: 140, Height: 60})
	if h.m.lay.graphH != minGraphH {
		t.Errorf("chosen height lost on resize: %d", h.m.lay.graphH)
	}
	// The width keys still work.
	h.key("<")
	if h.m.lay.listW != 48 {
		t.Errorf("listW = %d", h.m.lay.listW)
	}
}

func TestGraphRefreshesOnItsOwnWhenTheAgentCommits(t *testing.T) {
	h, gf, _ := graphHarness(t, graphOf("aaa1"), Config{RefreshInterval: 100 * time.Millisecond})
	h.start(140, 30)
	h.must("subject aaa1")
	// The agent commits: nothing is pressed, the graph catches up.
	gf.SetGraph(graphOf("bbb2", "aaa1"))
	h.eventually("subject bbb2")
	h.must("subject aaa1")
	// Branch, base and upstream moves redraw too.
	g := graphOf("bbb2", "aaa1")
	g.Name, g.Base, g.Behind, g.UpAhead = "other", "origin/main", 3, 2
	gf.SetGraph(g)
	h.eventually("other → origin/main")
	h.must("↓3")
	h.must("upstream origin/feat/x ↑2")
}

func TestGraphRefreshesWhenTheChangeStreamFires(t *testing.T) {
	f := fixture()
	gf := &engine.GitFake{GraphInfo: graphOf("aaa1")}
	h := newHarness(t, f, Config{Graph: gf, RefreshInterval: -1})
	h.start(140, 30)
	h.must("subject aaa1")
	// A commit empties the staged group: the stream fires and the graph reads.
	gf.SetGraph(graphOf("bbb2", "aaa1"))
	snap := f.Changes
	_ = snap
	s, _ := f.Changes(context.Background())
	s.Changes = s.Changes[1:]
	f.Push(s)
	h.eventually("subject bbb2")
}

func TestHiddenGraphIsNotRead(t *testing.T) {
	f := fixture()
	gf := &engine.GitFake{GraphInfo: graphOf("aaa1")}
	h := newHarness(t, f, Config{Graph: gf, RefreshInterval: 100 * time.Millisecond})
	h.start(140, 30)
	h.must("subject aaa1")
	stream := func() {
		s, _ := f.Changes(context.Background())
		f.Push(s)
	}
	quiet := func(why string) {
		t.Helper()
		h.pump(250 * time.Millisecond) // a read already in flight lands
		before := countOps(gf, "graph")
		h.pump(450 * time.Millisecond)
		stream()
		h.pump(150 * time.Millisecond)
		if n := countOps(gf, "graph"); n != before {
			t.Errorf("%s: %d reads of a graph that is not on screen", why, n-before)
		}
	}

	h.send(ctrlG())
	quiet("hidden with ctrl+g")
	gf.SetGraph(graphOf("bbb2"))
	h.send(ctrlG())
	h.eventually("subject bbb2")

	h.send(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	quiet("hidden with the file list")
	gf.SetGraph(graphOf("ccc3"))
	h.send(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	h.eventually("subject ccc3")

	h.send(tea.WindowSizeMsg{Width: 140, Height: 11})
	quiet("left out of a short window")
	gf.SetGraph(graphOf("ddd4"))
	h.send(tea.WindowSizeMsg{Width: 140, Height: 30})
	h.eventually("subject ddd4")

	// RefreshNow reads only a graph that is shown.
	h.send(ctrlG())
	h.pump(250 * time.Millisecond)
	before := countOps(gf, "graph")
	h.send(callbackMsg(func(Host) tea.Cmd { return h.m.RefreshNow() }))
	h.settle()
	if n := countOps(gf, "graph"); n != before {
		t.Errorf("RefreshNow read a hidden graph %d times", n-before)
	}
}

func TestGraphCursorStaysOnTheSameCommit(t *testing.T) {
	h, gf, _ := graphHarness(t, graphOf("aaa1", "bbb2", "ccc3"), Config{RefreshInterval: 100 * time.Millisecond})
	h.start(140, 30)
	h.key("tab")
	h.key("j")
	h.key("j") // on ccc3
	if h.m.gCursor != 2 {
		t.Fatalf("cursor = %d", h.m.gCursor)
	}
	gf.SetGraph(graphOf("ddd4", "aaa1", "bbb2", "ccc3"))
	h.eventually("subject ddd4")
	if h.m.gCursor != 3 || h.m.graph.Commits[h.m.gCursor].Hash != "ccc3" {
		t.Errorf("cursor = %d", h.m.gCursor)
	}
	// The commit is gone (a rebase): the cursor stays near where it was.
	gf.SetGraph(graphOf("eee5", "fff6"))
	h.eventually("subject eee5")
	if h.m.gCursor != 1 {
		t.Errorf("cursor after rewrite = %d", h.m.gCursor)
	}
	// Everything gone: no cursor, and enter opens nothing.
	empty := graphOf()
	gf.SetGraph(empty)
	h.eventually("No commits ahead of origin/dev")
	if h.m.gCursor != -1 {
		t.Errorf("cursor = %d", h.m.gCursor)
	}
	h.key("enter")
}

func TestGraphCursorFollowsTheNewestUntilMoved(t *testing.T) {
	h, gf, _ := graphHarness(t, graphOf("aaa1", "bbb2"), Config{RefreshInterval: 100 * time.Millisecond})
	h.start(140, 30)
	gf.SetGraph(graphOf("ccc3", "aaa1", "bbb2"))
	h.eventually("subject ccc3")
	if h.m.gCursor != 0 {
		t.Errorf("untouched cursor = %d, want the newest", h.m.gCursor)
	}
}

func TestGraphScrollsToTheCursor(t *testing.T) {
	var hs []string
	for i := 0; i < 30; i++ {
		hs = append(hs, "c"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	h, _, _ := graphHarness(t, graphOf(hs...), Config{})
	h.start(140, 24)
	h.key("tab")
	h.key("G")
	if h.m.gScroll == 0 {
		t.Error("the panel did not scroll")
	}
	rows := h.m.lay.graphRows()
	if y := len(h.m.gLines) - 1; h.m.gScroll+rows < y {
		t.Errorf("scroll %d of %d rows", h.m.gScroll, len(h.m.gLines))
	}
	h.must("subject " + hs[len(hs)-1]) // the end of the graph is in view
	h.send(tea.WindowSizeMsg{Width: 140, Height: 60})
	if h.m.gScroll+h.m.lay.graphRows() > len(h.m.gLines) && h.m.gScroll != 0 {
		t.Errorf("scroll not clamped: %d", h.m.gScroll)
	}
}

func TestGraphErrorKeepsTheLastGraph(t *testing.T) {
	h, gf, _ := graphHarness(t, graphOf("aaa1"), Config{RefreshInterval: 100 * time.Millisecond})
	h.start(140, 30)
	gf.Err = map[string]error{"graph": errors.New("engine down")}
	h.pump(450 * time.Millisecond)
	h.must("subject aaa1")
	if h.m.gFailed == "" {
		t.Error("the failure is not recorded")
	}
	gf.Err = nil
	gf.SetGraph(graphOf("bbb2"))
	h.eventually("subject bbb2")
	if h.m.gFailed != "" {
		t.Error("the failure is not cleared")
	}

	// Before the first read succeeds, the failure is what the panel says.
	gf2 := &engine.GitFake{Err: map[string]error{"graph": errors.New("engine down")}}
	h2 := newHarness(t, fixture(), Config{Graph: gf2, RefreshInterval: -1})
	h2.start(140, 30)
	h2.must("No graph: engine down")
}

func TestGraphUnavailableShowsWhy(t *testing.T) {
	h, _, op := graphHarness(t, engine.Graph{Reason: "no default branch (main or master) found", Name: "x"}, Config{})
	h.start(140, 30)
	h.must("No graph: no default branch")
	h.key("tab")
	h.key("j")
	h.key("enter")
	if len(op.hashes()) != 0 {
		t.Error("opened a commit of a graph that has none")
	}
}

func TestGraphWithoutOpenHookDoesNothing(t *testing.T) {
	gf := &engine.GitFake{GraphInfo: graphOf("aaa1")}
	h := newHarness(t, fixture(), Config{Graph: gf, RefreshInterval: -1})
	h.start(140, 30)
	h.key("tab")
	h.key("enter")
	h.mouse(click(3, h.m.lay.graphTop+3))
}

func TestOnlyOneGraphReadAtATime(t *testing.T) {
	gf := &engine.GitFake{GraphInfo: graphOf("aaa1"), Block: map[string]chan struct{}{"graph": make(chan struct{})}}
	h := newHarness(t, fixture(), Config{Graph: gf, RefreshInterval: 100 * time.Millisecond})
	h.start(140, 30)
	h.pump(450 * time.Millisecond)
	if n := countOps(gf, "graph"); n != 1 {
		t.Fatalf("%d reads started while one was in flight", n)
	}
	close(gf.Block["graph"])
	h.eventually("subject aaa1")
	// The read that was skipped is made up for: a change that arrived while
	// reading triggers one more.
	if n := countOps(gf, "graph"); n < 2 {
		t.Errorf("reads = %d, the change that arrived mid-read was dropped", n)
	}
}

func countOps(gf *engine.GitFake, op string) int {
	n := 0
	for _, c := range gf.Calls() {
		if c.Op == op {
			n++
		}
	}
	return n
}

func TestFileViewRefreshesAndKeepsTheCursor(t *testing.T) {
	gf := &engine.GitFake{GraphInfo: graphOf("aaa1")}
	h := newHarness(t, fixture(), Config{Graph: gf, RefreshInterval: 100 * time.Millisecond})
	h.start(140, 30)

	var mu sync.Mutex
	files := []engine.Change{{Path: "one.go", Status: "M"}, {Path: "two.go", Status: "M"}}
	rev := "r1"
	fails := false
	diff := func(_ context.Context, p string) (engine.FileDiff, error) { return goDiff(p), nil }
	var view func() FileView
	view = func() FileView {
		mu.Lock()
		defer mu.Unlock()
		return FileView{Title: "feat vs dev", Files: append([]engine.Change(nil), files...), Rev: rev, Diff: diff,
			Refresh: func(context.Context) (FileView, error) {
				mu.Lock()
				f := fails
				mu.Unlock()
				if f {
					return FileView{}, errors.New("git exploded")
				}
				return view(), nil
			}}
	}
	h.send(callbackMsg(func(Host) tea.Cmd { return h.m.ShowFiles(view()) }))
	h.settle()
	h.must("feat vs dev")
	h.key("j") // on two.go
	if h.m.curKey.Path != "two.go" {
		t.Fatalf("on %s", h.m.curKey.Path)
	}

	// The agent commits another file: it appears, the cursor stays on two.go.
	mu.Lock()
	files = []engine.Change{{Path: "one.go", Status: "M"}, {Path: "three.go", Status: "A"}, {Path: "two.go", Status: "M"}}
	rev = "r2"
	mu.Unlock()
	h.eventually("three.go")
	if h.m.curKey.Path != "two.go" {
		t.Errorf("cursor moved to %s", h.m.curKey.Path)
	}

	// A failed refresh keeps the view.
	mu.Lock()
	fails = true
	files = nil
	mu.Unlock()
	h.pump(450 * time.Millisecond)
	h.must("three.go")

	// The open file leaves the view: the nearest one opens.
	mu.Lock()
	fails = false
	files = []engine.Change{{Path: "one.go", Status: "M"}}
	rev = "r3"
	mu.Unlock()
	h.eventuallyNot("three.go")
	if h.m.curKey.Path != "one.go" {
		t.Errorf("cursor = %s", h.m.curKey.Path)
	}

	// Leaving the view stops refreshing it: the changes come back and stay.
	h.send(callbackMsg(func(Host) tea.Cmd { cmd, _ := h.m.ShowChanges(); return cmd }))
	h.settle()
	mu.Lock()
	files = []engine.Change{{Path: "late.go", Status: "M"}}
	rev = "r4"
	mu.Unlock()
	h.pump(450 * time.Millisecond)
	h.mustNot("late.go")
	h.must("▾ Staged 1")
}

// callbackMsg runs fn on the app's goroutine, as an async command would.
func callbackMsg(fn func(Host) tea.Cmd) Callback { return Callback(fn) }

func TestRefreshNowReadsGraphAndView(t *testing.T) {
	gf := &engine.GitFake{GraphInfo: graphOf("aaa1")}
	h := newHarness(t, fixture(), Config{Graph: gf, RefreshInterval: -1})
	h.start(140, 30)
	gf.SetGraph(graphOf("bbb2"))
	h.send(callbackMsg(func(Host) tea.Cmd { return h.m.RefreshNow() }))
	h.eventually("subject bbb2")
}

func TestStaleViewRefreshIsDropped(t *testing.T) {
	h := newHarness(t, fixture(), Config{RefreshInterval: -1})
	h.start(140, 30)
	old := &FileView{Title: "old", Files: []engine.Change{{Path: "x.go"}}}
	h.m.fv = &FileView{Title: "new", Files: []engine.Change{{Path: "y.go"}}}
	h.m.viewBusy = true
	h.send(viewMsg{from: old, to: FileView{Title: "stale", Files: []engine.Change{{Path: "z.go"}}}})
	if h.m.fv.Title != "new" || h.m.viewBusy {
		t.Errorf("fv = %+v busy %v", h.m.fv, h.m.viewBusy)
	}
}

func TestGraphIsClearedWhenTheEngineCannotDrawOne(t *testing.T) {
	h, gf, _ := graphHarness(t, graphOf("aaa1"), Config{RefreshInterval: 100 * time.Millisecond})
	h.start(140, 30)
	h.must("subject aaa1")
	gf.Err = map[string]error{"graph": engine.ErrNoGraph}
	h.eventually("No graph: this engine")
	h.mustNot("subject aaa1")
	if h.m.gCursor != -1 {
		t.Errorf("cursor = %d", h.m.gCursor)
	}
}
