package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
)

func TestNoticesShowInTheFooterAndClearOnKeys(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 30)
	h.m.Notify(NoticeInfo, "Staged a.go")
	h.must("Staged a.go")
	h.key("x") // any key clears an info notice
	h.mustNot("Staged a.go")

	h.m.Notify(NoticeError, "fatal: index.lock exists")
	h.must("fatal: index.lock exists")
	h.key("x")
	h.mustNot("index.lock")

	// A busy notice survives key presses until something replaces it.
	h.m.Notify(NoticeBusy, "Pushing…")
	h.must("⟳ Pushing…")
	h.key("x")
	h.must("⟳ Pushing…")
	h.m.Notify(NoticeInfo, "Pushed")
	h.must("Pushed")
	h.mustNot("Pushing")

	// It wins over a stream error and is cut to fit a narrow screen.
	h.m.err = "stream broke"
	h.m.Notify(NoticeInfo, strings.Repeat("long ", 40))
	h.mustNot("stream broke")
	for i, l := range strings.Split(h.screen(), "\n") {
		if w := len([]rune(l)); w > 140 {
			t.Errorf("row %d is %d cells wide", i, w)
		}
	}
}

func TestTimedNoticeExpiryKeepsANewerWorkbenchNotice(t *testing.T) {
	old := noticeTTL
	noticeTTL = 60 * time.Millisecond
	defer func() { noticeTTL = old }()

	h := newHarness(t, fixture(), Config{})
	h.start(140, 30)
	h.send(Notify("Sent a.go:3")())
	h.must("Sent a.go:3")
	h.m.Notify(NoticeBusy, "Pushing…")
	// The earlier timed notice's removal timer fires while the push runs.
	time.Sleep(100 * time.Millisecond)
	h.settle()
	h.must("⟳ Pushing…")
}

func TestCallbackRunsOnTheUpdateLoop(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 30)
	var got Host
	h.send(Callback(func(host Host) tea.Cmd {
		got = host
		return func() tea.Msg { return Callback(func(Host) tea.Cmd { got = nil; return nil }) }
	}))
	if got != h.m {
		t.Fatalf("callback host = %v", got)
	}
	h.settle() // the command it returned runs as well
	if got != nil {
		t.Error("the command a callback returned did not run")
	}
}

func fileView(calls *[]string) FileView {
	return FileView{
		Title: "abc123 fix the thing",
		Files: []engine.Change{{Path: "pkg/x.go", Status: "A"}, {Path: "pkg/y.go", Status: "M"}},
		Diff: func(_ context.Context, path string) (engine.FileDiff, error) {
			*calls = append(*calls, path)
			if path == "pkg/y.go" {
				return engine.FileDiff{}, errors.New("cannot read y")
			}
			return goDiff(path), nil
		},
	}
}

func TestFileViewReplacesTheList(t *testing.T) {
	f := fixture()
	h := newHarness(t, f, Config{})
	h.start(160, 30) // wide enough for the heading's note
	hits := f.DiffHits
	var calls []string

	h.send(Callback(func(host Host) tea.Cmd { return host.(Workbench).ShowFiles(fileView(&calls)) }))
	h.settle()
	h.must("▾ abc123 fix the thing 2")
	h.mustNot("▾ Unstaged")
	h.must("x.go")
	if h.m.curKey == nil || *h.m.curKey != (engine.Key{Path: "pkg/x.go", Group: ViewGroup}) {
		t.Fatalf("open = %+v", h.m.curKey)
	}
	h.must("@@ -1,40 +1,41 @@") // read through the view's loader
	if f.DiffHits != hits || len(calls) == 0 {
		t.Errorf("engine diff hits %d -> %d, loader calls %v", hits, f.DiffHits, calls)
	}
	if _, ok := h.m.Current(); ok {
		t.Error("a view file is not a working-tree change")
	}

	h.key("j")
	h.must("Cannot load diff: cannot read y")

	// A snapshot arriving meanwhile does not bring the changes back, but the
	// heading says the working tree has some: they must not look absent.
	f.Push(engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "q.go", Group: engine.Unstaged, Status: "M"}}})
	h.settle()
	h.must("▾ abc123 fix the thing 2 · 1 uncommitted")
	h.mustNot("q.go")
	// Once the working tree is clean the note goes away.
	f.Push(engine.Snapshot{Git: true})
	h.settle()
	h.must("▾ abc123 fix the thing 2")
	h.mustNot("uncommitted")
	f.Push(engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "q.go", Group: engine.Unstaged, Status: "M"}}})
	h.settle()

	cmd, was := h.m.ShowChanges()
	h.run(cmd)
	h.settle()
	if !was {
		t.Fatal("ShowChanges reported no view")
	}
	h.must("▾ Unstaged 1")
	h.must("q.go")
	h.mustNot("abc123")
	if _, was := h.m.ShowChanges(); was {
		t.Error("ShowChanges while already on the changes")
	}
}

func TestShowFilesResetsFocusAndSelection(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 30)
	h.key("enter")
	h.key("V")
	h.key("j")
	if h.m.focus != keymap.Diff || !h.m.selActive {
		t.Fatal("setup: expected a selection in the diff")
	}
	var calls []string
	h.run(h.m.ShowFiles(fileView(&calls)))
	h.settle()
	if h.m.focus != keymap.Files || h.m.selActive {
		t.Errorf("focus = %v, selActive = %v", h.m.focus, h.m.selActive)
	}
}

func TestEmptyFileViewIsHarmless(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 30)
	h.run(h.m.ShowFiles(FileView{Title: "nothing"}))
	h.settle()
	h.must("▾ nothing 0")
	if h.m.curKey != nil {
		t.Errorf("opened %+v in an empty view", h.m.curKey)
	}
}

func TestDiffTarget(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	if _, ok := h.m.DiffTarget(); ok {
		t.Error("a diff target before anything loaded")
	}
	h.start(140, 30)
	h.key("enter")
	tg, ok := h.m.DiffTarget()
	if !ok || tg.Hunk != 0 || tg.Rows != nil || len(tg.Diff.Hunks) != 2 {
		t.Fatalf("target = %+v, %v", tg, ok)
	}
	// V on the changed rows selects them; the context row above is left out.
	h.key("j")
	h.key("j")
	h.key("V")
	h.key("j")
	h.key("j")
	tg, _ = h.m.DiffTarget()
	if tg.Hunk != 0 || len(tg.Rows) != 3 || !tg.Rows[1] || !tg.Rows[2] || !tg.Rows[3] {
		t.Fatalf("selection target = %+v", tg)
	}
	// Unified view maps the same way.
	h.key("esc")
	h.key("esc")
	h.key("v")
	h.key("enter")
	h.key("g")
	h.key("j")
	h.key("j")
	h.key("V")
	h.key("j")
	h.key("j")
	tg, _ = h.m.DiffTarget()
	if len(tg.Rows) != 3 {
		t.Fatalf("unified selection target = %+v", tg)
	}
	// The cursor in the second hunk reports the second hunk.
	h.key("esc")
	h.key("n")
	h.key("n")
	if tg, _ = h.m.DiffTarget(); tg.Hunk != 1 {
		t.Errorf("hunk = %d", tg.Hunk)
	}
}

func TestDiffTargetNeedsALoadedDiff(t *testing.T) {
	f := fixture()
	f.DiffErr = errors.New("boom")
	h := newHarness(t, f, Config{})
	h.start(140, 30)
	if _, ok := h.m.DiffTarget(); ok {
		t.Error("a diff target for a diff that failed to load")
	}
}

func TestReloadReReadsTheChanges(t *testing.T) {
	f := fixture()
	h := newHarness(t, f, Config{})
	h.start(140, 30)
	f.Set(engine.Key{Path: "a.go", Group: engine.Staged}, engine.FileDiff{Path: "a.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: []engine.Row{{Kind: engine.Add, NewLine: 1, Text: "reloaded line"}}}}})
	h.run(h.m.Reload())
	h.settle()
	h.must("reloaded line")
}

func BenchmarkBuildItems(b *testing.B) {
	m := New(Config{Engine: fixture()})
	defer m.Close()
	m.snap, _ = m.cfg.Engine.Changes(context.Background())
	for i := 0; i < 2000; i++ {
		m.snap.Changes = append(m.snap.Changes, engine.Change{Path: "f.go", Group: engine.Unstaged, Status: "M"})
	}
	m.fv = &FileView{Title: "t", Files: m.snap.Changes}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.buildItems()
	}
}
