package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

// viewPanel is a fullscreen panel with a selection of its own.
type viewPanel struct {
	sel   selection.Selection
	got   []tea.Msg
	sizeW int
	sizeH int
}

func (*viewPanel) ID() string       { return "viewpanel" }
func (*viewPanel) Fullscreen() bool { return true }
func (p *viewPanel) Update(msg tea.Msg, h Host) tea.Cmd {
	p.got = append(p.got, msg)
	if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == "esc" {
		h.ClosePanel()
	}
	return nil
}
func (p *viewPanel) View(w, h int, th theme.Theme) []string {
	p.sizeW, p.sizeH = w, h
	return []string{"FULLSCREEN-PANEL", "second row"}
}
func (p *viewPanel) Selection() selection.Selection { return p.sel }

func TestFullscreenPanelOwnsTheScreen(t *testing.T) {
	p := &viewPanel{}
	h := newHarness(t, fixture(), Config{Panels: []Panel{p}})
	h.start(100, 24)
	h.m.OpenPanel("viewpanel")
	h.must("FULLSCREEN-PANEL")
	h.mustNot("Staged") // the file list is covered
	h.mustNot("╭")      // and there is no box
	if p.sizeW != 100 || p.sizeH != 24 {
		t.Errorf("panel size = %dx%d", p.sizeW, p.sizeH)
	}
	if x, y, w, hh := h.m.PanelRect(); x != 0 || y != 0 || w != 100 || hh != 24 {
		t.Errorf("rect = %d,%d %dx%d", x, y, w, hh)
	}
	if lines := len(h.screen()); lines == 0 {
		t.Error("empty screen")
	}
	h.key("esc")
	h.must("Staged")
}

func TestBoxedPanelRectIsItsInterior(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(100, 30)
	h.key("?")
	h.screen() // the rectangle is recorded when the panel is drawn
	x, y, w, hh := h.m.PanelRect()
	if x <= 3 || y < 1 || w <= 0 || hh <= 0 || x+w > 100 || y+hh > 30 {
		t.Errorf("rect = %d,%d %dx%d", x, y, w, hh)
	}
	// The rectangle starts where the first interior row is drawn.
	if got := h.line(y); len(got) < x || got[:x] == "" {
		t.Errorf("row %d = %q", y, got)
	}
}

func TestPanelSelectionReplacesDiffSelection(t *testing.T) {
	sink := &recordSink{}
	p := &viewPanel{sel: selection.Selection{Path: "f.go", StartLine: 3, EndLine: 4, Text: "x\ny"}}
	h := newHarness(t, fixture(), Config{Panels: []Panel{p}, Sink: sink})
	h.start(120, 30)
	h.key("tab")
	h.key("j")
	h.key("V") // a diff selection exists
	if h.m.Selection().Path != "a.go" {
		t.Fatalf("diff selection = %+v", h.m.Selection())
	}
	h.m.OpenPanel("viewpanel")
	if got := h.m.Selection(); got.Path != "f.go" {
		t.Errorf("panel selection = %+v", got)
	}
	if err := h.m.SendSelection(); err != nil || len(sink.got) != 1 || sink.got[0].Path != "f.go" {
		t.Errorf("sent %+v, %v", sink.got, err)
	}
	h.m.ClosePanel()
	if h.m.Selection().Path != "a.go" {
		t.Error("diff selection should be back")
	}
}

func TestLocationIsFileAndCursorLine(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	if _, _, ok := h.m.Location(); ok {
		t.Error("nothing is open yet")
	}
	h.start(140, 30)
	path, line, ok := h.m.Location()
	if !ok || path != "a.go" || line != 1 { // on the hunk header, the first line of the hunk
		t.Errorf("location = %q %d %v", path, line, ok)
	}
	h.key("tab")
	h.key("j")
	h.key("j")
	if _, line, _ := h.m.Location(); line != 2 {
		t.Errorf("line = %d, want 2", line)
	}
}

func TestLocationOnOldOnlyRowsIsACurrentFileLine(t *testing.T) {
	first := []engine.Row{{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "package main"}}
	for i := 2; i <= 21; i++ {
		first = append(first, engine.Row{Kind: engine.Add, NewLine: i, Text: "added"})
	}
	second := []engine.Row{
		{Kind: engine.Del, OldLine: 50, Text: "gone 1"},
		{Kind: engine.Del, OldLine: 51, Text: "gone 2"},
		{Kind: engine.Context, OldLine: 52, NewLine: 72, Text: "kept"},
		{Kind: engine.Del, OldLine: 53, Text: "last line, gone"},
	}
	c := engine.Change{Path: "d.go", Group: engine.Unstaged, Status: "M"}
	diff := engine.FileDiff{Path: "d.go", Hunks: []engine.Hunk{
		{OldStart: 1, NewStart: 1, Rows: first},
		{OldStart: 50, NewStart: 72, Rows: second},
	}}
	f := engine.NewFake(engine.Meta{Name: "demo", Root: "/demo", Git: true, Ready: true},
		engine.Snapshot{Git: true, Changes: []engine.Change{c}}, map[engine.Key]engine.FileDiff{c.Key(): diff})
	h := newHarness(t, f, Config{})
	h.start(140, 30)
	h.key("tab")
	for _, mode := range []string{"side-by-side", "unified"} {
		check := func(where string) {
			t.Helper()
			if path, line, ok := h.m.Location(); !ok || path != "d.go" || line != 72 {
				t.Errorf("%s, %s: location = %q %d %v, want d.go 72", mode, where, path, line, ok)
			}
		}
		h.key("g")
		h.key("n")
		check("second hunk header")
		h.key("j")
		check("first deletion")
		h.key("G")
		check("deletion at the end of the file")
		h.key("v")
	}
}

func TestRefreshAndNoticeMessages(t *testing.T) {
	f := fixture()
	p := &viewPanel{}
	h := newHarness(t, f, Config{Panels: []Panel{p}})
	h.start(140, 30)
	before := f.DiffHits
	h.m.OpenPanel("viewpanel")
	h.mouse(RefreshMsg{Notice: "editor exited: boom"})
	if f.DiffHits <= before {
		t.Error("RefreshMsg should re-read the open diff")
	}
	if len(p.got) == 0 {
		t.Error("the open panel should receive RefreshMsg")
	}
	h.m.ClosePanel()
	h.must("editor exited: boom")
	h.mouse(NoticeMsg{Text: "hello notice"}) // a newer notice replaces it
	h.must("hello notice")
	h.mustNot("editor exited")
}

func TestHelpIncludesLaterContexts(t *testing.T) {
	keys := keymap.Default()
	keys.Register(keymap.Binding{Keys: []string{"x"}, Action: "x.do", Context: "extra", Help: "do the extra thing"})
	keys.Register(keymap.Binding{Keys: []string{"y"}, Action: "y.do", Context: "titled", Help: "do the titled thing"})
	keys.SetTitle("titled", "A Titled Section")
	h := newHarness(t, fixture(), Config{Keys: keys})
	h.start(100, 90)
	h.key("?")
	h.must("extra")
	h.must("do the extra thing")
	h.must("A Titled Section")
	h.must("do the titled thing")
	h.mustNot("overlay")
}
