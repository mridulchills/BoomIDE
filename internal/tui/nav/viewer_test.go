package nav

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/selection"
)

// openMain shows the diff of src/main.go (the harness's first change) and
// leaves the cursor on a diff line.
func openMain(h *harness) {
	h.start(140, 40)
	h.must("@@ -40")
}

func TestOpenKeyShowsCurrentFileAtCursorLine(t *testing.T) {
	h := newHarness(t, projectFiles())
	openMain(h)
	h.press("tab", "j", "j") // the diff cursor moves to the added line (new line 41)
	h.press("o")
	h.waitFor("line 41 of the file")
	h.must(" src/main.go")
	h.must("Ln 41/120")
	h.press("esc") // origin is the main screen
	h.must("@@ -40")
	h.mustNot("Ln 41")
}

func TestOpenKeyWithoutFile(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.eng.Push(engine.Snapshot{Git: true})
	h.start(140, 40)
	h.press("o")
	h.waitFor("no file to open")
	h.press("e")
	h.waitFor("no file to edit")
	h.mustNot("no file to open") // the newer notice replaces the older one
}

func TestViewerScrollingAndCursor(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.openViewer("src/main.go", 1)
	h.must("Ln 1/120")
	h.press("j", "j", "down")
	h.must("Ln 4/120")
	h.press("k", "up")
	h.must("Ln 2/120")
	h.press("ctrl+d")
	h.must("Ln 20/120") // half of the 36 text rows of the pane
	h.press("ctrl+u")
	h.press("pgdown")
	h.press("space")
	h.press("pgup")
	h.press("G")
	h.must("Ln 120/120")
	h.must("line 120 of the file")
	h.press("j") // already at the end
	h.must("Ln 120/120")
	h.press("g")
	h.must("Ln 1/120")
	h.press("end", "home")
	h.must("Ln 1/120")
	h.press("k") // already at the top
	h.must("Ln 1/120")
	h.must("package main") // token markup is rendered as text
	h.mustNot("<i class")
}

func TestViewerSelectionIsASelection(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.openViewer("src/main.go", 1)
	h.must("Ln 1/120")
	h.press("j", "V", "j", "j")
	got := h.m.Selection()
	want := selection.Selection{Path: "src/main.go", Side: selection.New, StartLine: 2, EndLine: 4,
		Text: "line 2 of the file\nline 3 of the file\nline 4 of the file"}
	if got != want {
		t.Fatalf("selection = %+v, want %+v", got, want)
	}
	h.must("src/main.go:2-4 (3 lines)")
	// A sink receives the viewer's selection, not the diff's.
	h.press("k") // shrinks: the head moves back
	if s := h.m.Selection(); s.StartLine != 2 || s.EndLine != 3 {
		t.Errorf("after k: %+v", s)
	}
	h.press("V") // V again ends the selection
	if !h.m.Selection().Empty() {
		t.Error("V should clear the selection")
	}
	h.press("V", "esc") // esc clears before leaving
	if !h.m.Selection().Empty() {
		t.Error("esc should clear the selection")
	}
	h.must("Ln ")
	h.press("esc")
	h.must("@@ -40")
}

// selOf is the selection of lines lo..hi of a sourceFile (lo > 1).
func selOf(path string, lo, hi int) selection.Selection {
	lines := make([]string, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		lines = append(lines, fmt.Sprintf("line %d of the file", i))
	}
	return selection.Selection{Path: path, Side: selection.New, StartLine: lo, EndLine: hi, Text: strings.Join(lines, "\n")}
}

func TestViewerSelectionAcrossChunksHasEveryLine(t *testing.T) {
	files := map[string][]string{"big.txt": sourceFile(3500), "src/main.go": sourceFile(10)}
	h := newHarness(t, files)
	h.start(140, 40)

	// Across a chunk boundary with both chunks loaded: the whole range.
	h.openViewer("big.txt", 990)
	h.must("Ln 990/3500")
	h.press("V", "pgdown", "pgdown", "pgdown")
	if got, want := h.m.Selection(), selOf("big.txt", 990, 1095); got != want {
		t.Fatalf("selection = %d-%d (%d text lines), want %d-%d", got.StartLine, got.EndLine,
			strings.Count(got.Text, "\n")+1, want.StartLine, want.EndLine)
	}
	h.must("big.txt:990-1095 (106 lines)")

	// Jumping to the end skips the chunk in between: the selection stops at
	// the lines it has instead of claiming lines it never read.
	h.openViewer("big.txt", 2)
	h.must("Ln 2/3500")
	h.press("V", "G")
	h.waitFor("line 3500 of the file")
	if got, want := h.m.Selection(), selOf("big.txt", 3001, 3500); got != want {
		t.Fatalf("selection = %d-%d (%d text lines), want %d-%d", got.StartLine, got.EndLine,
			strings.Count(got.Text, "\n")+1, want.StartLine, want.EndLine)
	}
	h.must("big.txt:3001-3500 (500 lines)")

	// With the cursor's own lines gone there is no selection to report.
	delete(h.viewer.chunks, 3)
	if s := h.m.Selection(); !s.Empty() {
		t.Errorf("selection without loaded lines = %+v", s)
	}
	h.must("Ln 3500/3500")
}

func TestViewerSendsItsSelectionToTheAgent(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.openViewer("src/main.go", 2)
	h.must("Ln 2/120")

	// With nothing selected, a says how to select, in the viewer's footer.
	h.press("a")
	h.must("Select lines first")
	h.must("esc back · V select")
	if len(h.sent) != 0 {
		t.Fatalf("sent without a selection: %+v", h.sent)
	}

	h.press("V", "j", "a")
	h.must("src/main.go:2-3")
	h.must("2 lines selected")
	h.typeText("why")
	h.press("enter")
	want := selOf("src/main.go", 2, 3)
	if len(h.sent) != 1 || h.sent[0].sel != want || h.sent[0].comment != "why" {
		t.Fatalf("sent = %+v, want %+v with comment %q", h.sent, want, "why")
	}
	h.must("Sent src/main.go:2-3")

	// o, view the current file, is the viewer's own business: it does not
	// reopen the diff's file over the one on screen.
	h.openViewer("README.md", 1)
	h.press("o")
	if h.viewer.path != "README.md" {
		t.Errorf("o in the viewer opened %q", h.viewer.path)
	}
}

func TestViewerMouse(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.openViewer("src/main.go", 1)
	x0, y0, _, _ := h.m.PanelRect() // the viewer sits in the diff pane
	h.must("Ln 1/120")
	h.mouse(tea.MouseWheelMsg{X: x0 + 10, Y: y0 + 10, Button: tea.MouseWheelDown})
	h.mouse(tea.MouseWheelMsg{X: x0 + 10, Y: y0 + 10, Button: tea.MouseWheelDown})
	h.mustNot("   1 package main")
	h.must("Ln 7/120") // the cursor follows the window
	h.mouse(tea.MouseWheelMsg{X: x0 + 10, Y: y0 + 10, Button: tea.MouseWheelUp})
	h.mouse(tea.MouseWheelMsg{X: x0 + 10, Y: y0 + 10, Button: tea.MouseWheelLeft}) // ignored
	h.mouse(tea.MouseWheelMsg{X: x0 + 10, Y: y0 + 10, Button: tea.MouseWheelUp})
	h.must("package main")

	// Click puts the cursor on a line; a plain click makes no selection.
	h.mouse(tea.MouseClickMsg{X: x0 + 20, Y: y0 + 6, Button: tea.MouseLeft}) // row 5 of the text = line 5
	h.mouse(tea.MouseReleaseMsg{X: x0 + 20, Y: y0 + 6, Button: tea.MouseLeft})
	h.must("Ln 6/120")
	if !h.m.Selection().Empty() {
		t.Error("a click should not select")
	}
	// Drag selects a range.
	h.mouse(tea.MouseClickMsg{X: x0 + 20, Y: y0 + 4, Button: tea.MouseLeft})
	h.mouse(tea.MouseMotionMsg{X: x0 + 20, Y: y0 + 8, Button: tea.MouseLeft})
	h.mouse(tea.MouseReleaseMsg{X: x0 + 20, Y: y0 + 8, Button: tea.MouseLeft})
	if s := h.m.Selection(); s.StartLine != 4 || s.EndLine != 8 {
		t.Errorf("drag selection = %+v", s)
	}
	// Dragging past the bottom edge scrolls and keeps extending.
	h.mouse(tea.MouseClickMsg{X: x0 + 20, Y: y0 + 37, Button: tea.MouseLeft})
	h.mouse(tea.MouseMotionMsg{X: x0 + 20, Y: y0 + 38, Button: tea.MouseLeft})
	h.mouse(tea.MouseMotionMsg{X: x0 + 20, Y: y0 + 39, Button: tea.MouseLeft})
	h.mouse(tea.MouseMotionMsg{X: x0 + 20, Y: 0, Button: tea.MouseLeft})
	h.mouse(tea.MouseReleaseMsg{X: x0 + 20, Y: 0, Button: tea.MouseLeft})
	if h.m.Selection().Empty() {
		t.Error("edge drag should leave a selection")
	}
	// Clicks off the text, right clicks and stray motion do nothing.
	before := h.m.Selection()
	h.mouse(tea.MouseClickMsg{X: x0 + 20, Y: 0, Button: tea.MouseLeft}) // title row
	h.mouse(tea.MouseMotionMsg{X: x0 + 20, Y: y0 + 5, Button: tea.MouseLeft})
	h.mouse(tea.MouseReleaseMsg{X: x0 + 20, Y: y0 + 5, Button: tea.MouseLeft})
	h.mouse(tea.MouseClickMsg{X: x0 + 20, Y: y0 + 5, Button: tea.MouseRight})
	if h.m.Selection() != before {
		t.Error("stray mouse input changed the selection")
	}
}

func TestViewerLoadsChunksLazily(t *testing.T) {
	files := map[string][]string{"huge.txt": sourceFile(10000), "src/main.go": sourceFile(10)}
	h := newHarness(t, files)
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("huge.txt")
	h.typeText("huge")
	h.waitFor("huge.txt")
	h.press("enter")
	h.waitFor("Ln 1/10000")
	if n := len(h.files.FileCalls); n > 2 {
		t.Fatalf("opening a 10000-line file made %d engine calls: %v", n, h.files.FileCalls)
	}
	h.press("G")
	h.waitFor("line 10000 of the file")
	h.must("Ln 10000/10000")
	h.press("g")
	h.waitFor("Ln 1/10000")
	// Chunks far from the window are dropped.
	for i := 0; i < 10; i++ {
		h.press("pgdown")
	}
	h.press("G", "ctrl+u")
	if len(h.viewer.chunks) > chunksKept+3 {
		t.Errorf("%d chunks cached", len(h.viewer.chunks))
	}
	// A slow chunk shows a placeholder until it arrives.
	if line, ok := h.viewer.line(9999999); ok || line != "" {
		t.Errorf("line beyond the file = %q, %v", line, ok)
	}
}

func TestViewerStates(t *testing.T) {
	files := map[string][]string{"src/main.go": sourceFile(10), "empty.txt": {}}
	h := newHarness(t, files)
	h.start(140, 40)

	h.files.FileErr = &engine.UnsupportedError{Msg: "binary file"}
	h.press("o")
	h.waitFor("Cannot show src/main.go: cannot show file: binary file")
	h.press("esc")
	h.files.FileErr = nil

	h.openViewer("empty.txt", 1)
	h.waitFor("Empty file")

	// The engine can say a file is an image or has been deleted.
	h.viewer.hb.nav = stateNav{engine.FileChunk{Image: true}}
	h.openViewer("pic.png", 1)
	h.waitFor("Image file not shown")
	h.viewer.hb.nav = stateNav{engine.FileChunk{Deleted: true}}
	h.openViewer("gone.go", 1)
	h.waitFor("This file was deleted")

	// Loading is visible until the first chunk lands.
	h.viewer.hb.nav = stateNav{}
	h.viewer.open("x", 1, "")
	if msg := h.viewer.message(); msg != "Loading…" {
		t.Errorf("message = %q", msg)
	}
}

// stateNav answers every File call with one fixed chunk.
type stateNav struct{ chunk engine.FileChunk }

func (stateNav) Find(_ context.Context, _ string, _ int) (engine.FindResponse, error) {
	return engine.FindResponse{}, nil
}
func (stateNav) Search(_ context.Context, _ engine.SearchOpts) (engine.SearchResponse, error) {
	return engine.SearchResponse{}, nil
}
func (s stateNav) File(_ context.Context, path string, _, _ int) (engine.FileChunk, error) {
	c := s.chunk
	c.Path = path
	return c, nil
}

func TestViewerReloadErrorKeepsText(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.openViewer("src/main.go", 1)
	h.must("Ln 1/120")
	h.send(chunkMsg{gen: h.viewer.gen, index: 5, err: fmt.Errorf("boom")})
	h.must("could not load more of the file: boom")
	h.send(chunkMsg{gen: h.viewer.gen - 1, index: 0, chunk: engine.FileChunk{Total: 1, Lines: []string{"stale"}}})
	h.mustNot("stale")
	h.must("package main")
}

func TestViewerRefreshBeforeFirstChunkStillLoads(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	first := h.viewer.open("src/main.go", 1, "")
	h.m.OpenPanel(viewerID)
	// The editor exits before the first chunk lands; that chunk then arrives
	// late, for a load the refresh replaced.
	h.send(app.RefreshMsg{})
	h.run(first)
	h.waitFor("Ln 1/120")
	h.must("package main")
}
