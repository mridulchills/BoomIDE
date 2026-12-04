package nav

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

type appHost = app.Host

func TestInputEditing(t *testing.T) {
	var in input
	typ := func(s string) {
		for _, r := range s {
			in.edit(keyMsg(string(r)))
		}
	}
	typ("hello world")
	if in.Value() != "hello world" {
		t.Fatalf("value = %q", in.Value())
	}
	steps := []struct {
		key     string
		want    string
		changed bool
	}{
		{"backspace", "hello worl", true},
		{"left", "hello worl", false},
		{"delete", "hello wor", true},
		{"ctrl+a", "hello wor", false},
		{"delete", "ello wor", true},
		{"backspace", "ello wor", false}, // at the start
		{"ctrl+e", "ello wor", false},
		{"delete", "ello wor", false}, // at the end
		{"ctrl+w", "ello ", true},
		{"ctrl+w", "", true},
		{"ctrl+w", "", false},
	}
	for _, s := range steps {
		changed, handled := in.edit(keyMsg(s.key))
		if !handled || changed != s.changed || in.Value() != s.want {
			t.Errorf("%s: value=%q changed=%v handled=%v, want %q %v", s.key, in.Value(), changed, handled, s.want, s.changed)
		}
	}
	typ("abc def")
	in.edit(keyMsg("left"))
	in.edit(keyMsg("left"))
	in.edit(keyMsg("right"))
	if changed, _ := in.edit(keyMsg("ctrl+u")); !changed || in.Value() != "f" {
		t.Errorf("ctrl+u -> %q", in.Value())
	}
	if changed, _ := in.edit(keyMsg("ctrl+u")); changed {
		t.Error("ctrl+u at the start changes nothing")
	}
	in.Set("x y")
	in.edit(keyMsg("home"))
	in.edit(keyMsg("end"))
	if _, handled := in.edit(keyMsg("enter")); handled {
		t.Error("enter belongs to the panel")
	}
	if _, handled := in.edit(keyMsg("cmd+p")); handled {
		t.Error("chords belong to the panel")
	}
	if changed, handled := in.edit(tea.KeyPressMsg{Code: 'a', Text: "\x01"}); changed && handled && in.Value() != "x y" {
		t.Errorf("control text inserted: %q", in.Value())
	}
	if in.paste("a\nb\t c") && in.Value() != "x ya b  c" {
		t.Errorf("paste = %q", in.Value())
	}
	if in.paste("") {
		t.Error("empty paste changes nothing")
	}
	in.Set("")
	if !in.paste("\x1b[1mbold\x07") || in.Value() != "[1mbold" {
		t.Errorf("pasted control characters kept: %q", in.Value())
	}
	if in.paste("\x1b\x07") {
		t.Error("a paste of control characters only changes nothing")
	}
}

func TestInputView(t *testing.T) {
	th := theme.Mocha()
	var in input
	in.Set(strings.Repeat("abcdefghij", 5))
	for _, focused := range []bool{true, false} {
		v := in.view(20, focused, th)
		if w := ansi.StringWidth(v); w != 20 {
			t.Errorf("width %d", w)
		}
		if !strings.HasPrefix(ansi.Strip(v), "❯ ") || !strings.Contains(ansi.Strip(v), "j") {
			t.Errorf("long text should scroll to the cursor: %q", ansi.Strip(v))
		}
	}
	in.edit(keyMsg("ctrl+a"))
	if v := ansi.Strip(in.view(20, true, th)); !strings.Contains(v, "abc") {
		t.Errorf("cursor at start should show the start: %q", v)
	}
	in.Set("")
	if w := ansi.StringWidth(in.view(1, true, th)); w < 2 {
		t.Errorf("tiny width = %d", w)
	}
}

func TestListMovement(t *testing.T) {
	var l list
	skip := func(i int) bool { return i%3 != 0 } // rows 0,3,6.. are headers
	l.move(1, 0, nil)
	if l.cur != 0 {
		t.Fatal("empty list")
	}
	l.goTo(false, 9, skip)
	if l.cur != 1 {
		t.Errorf("first selectable = %d", l.cur)
	}
	l.move(1, 9, skip)
	l.move(1, 9, skip) // 2 then 4 (3 is a header)
	if l.cur != 4 {
		t.Errorf("cur = %d", l.cur)
	}
	l.move(-2, 9, skip) // 2 then 1
	l.move(-1, 9, skip) // at the first selectable: stays
	if l.cur != 1 {
		t.Errorf("cur = %d", l.cur)
	}
	l.goTo(true, 9, skip)
	if l.cur != 8 {
		t.Errorf("last selectable = %d", l.cur)
	}
	l.move(5, 9, skip)
	if l.cur != 8 {
		t.Errorf("past the end = %d", l.cur)
	}
	l.cur = 3
	l.clamp(9, skip)
	if l.cur != 1 {
		t.Errorf("clamp onto a header = %d", l.cur)
	}
	l.cur = 50
	l.clamp(9, skip)
	if l.cur != 8 {
		t.Errorf("clamp past the end = %d", l.cur)
	}
	l.clamp(0, skip)
	if l.cur != 0 || l.top != 0 {
		t.Errorf("clamp empty = %+v", l)
	}

	l.cur, l.top = 20, 0
	l.ensure(5, 100)
	if l.top != 16 {
		t.Errorf("top = %d", l.top)
	}
	l.cur = 2
	l.ensure(5, 100)
	if l.top != 2 {
		t.Errorf("top = %d", l.top)
	}
	l.ensure(0, 100) // no room: untouched
	l.scroll(1000, 5, 100)
	if l.top != 95 {
		t.Errorf("scroll end = %d", l.top)
	}
	l.scroll(-1000, 5, 100)
	if l.top != 0 {
		t.Errorf("scroll start = %d", l.top)
	}
	l.reset()
}

func TestFinderRowHighlightsMatches(t *testing.T) {
	th := theme.Mocha()
	r := engine.FindResult{Path: "src/app/main.go", Name: "main.go", Pos: []int{4, 8}}
	for _, cursor := range []bool{false, true} {
		for _, listFocus := range []bool{false, true} {
			row := finderRow(r, 40, cursor, listFocus, th)
			if w := ansi.StringWidth(row); w != 40 {
				t.Errorf("width %d", w)
			}
			plain := ansi.Strip(row)
			if !strings.Contains(plain, "src/app/main.go") {
				t.Errorf("row = %q", plain)
			}
		}
	}
	// A narrow row is cut, never wrapped.
	if w := ansi.StringWidth(finderRow(r, 10, false, false, th)); w != 10 {
		t.Errorf("narrow width %d", w)
	}
	if got := ansi.Strip(finderRow(r, 40, true, true, th)); !strings.HasPrefix(got, "▸ ") {
		t.Errorf("cursor marker = %q", got)
	}
	if got := ansi.Strip(finderRow(r, 40, true, false, th)); !strings.HasPrefix(got, "› ") {
		t.Errorf("input-focus marker = %q", got)
	}
}

func TestPlural(t *testing.T) {
	if plural(1, "match", "matches") != "match" || plural(2, "match", "matches") != "matches" || plural(0, "file", "files") != "files" {
		t.Error("plural")
	}
}

func TestPanelsIgnoreUnrelatedMessages(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	for _, p := range []interface {
		Update(tea.Msg, appHost) tea.Cmd
	}{h.finder, h.search, h.viewer} {
		if cmd := p.Update(struct{}{}, h.m); cmd != nil {
			t.Errorf("%T reacted to an unknown message", p)
		}
	}
	// Stale or wrong-file answers are dropped.
	h.finder.Update(findMsg{seq: -1, resp: engine.FindResponse{Results: []engine.FindResult{{Path: "x"}}}}, h.m)
	if len(h.finder.res) != 0 {
		t.Error("stale find answer applied")
	}
	h.viewer.Update(chunkMsg{gen: -1}, h.m)
	if h.viewer.loaded {
		t.Error("stale chunk applied")
	}
	// A failed first chunk of a finder query shows the error.
	h.finder.reset()
	h.finder.Update(findMsg{seq: h.finder.seq, err: fmt.Errorf("nope")}, h.m)
	if h.finder.err != "nope" {
		t.Errorf("err = %q", h.finder.err)
	}
	// Accepting out-of-range rows does nothing.
	if cmd := h.finder.accept(5, h.m); cmd != nil {
		t.Error("accept past the results")
	}
	if cmd := h.search.accept(0, h.m); cmd != nil {
		t.Error("accept with no results")
	}
	// Without geometry, clicks are ignored rather than guessed.
	if i := h.finder.resultRow(tea.Mouse{X: 1, Y: 1}, noGeometry{h.m}); i != -1 {
		t.Errorf("row = %d", i)
	}
	if cmd := h.search.click(tea.Mouse{X: 1, Y: 1}, noGeometry{h.m}); cmd != nil {
		t.Error("search click without geometry")
	}
	h.search.Update(tea.PasteMsg{Content: ""}, h.m)
	h.finder.wheel(tea.Mouse{Button: tea.MouseLeft})
}

func TestViewerViewSizes(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.openViewer("src/main.go", 60)
	th := theme.Mocha()
	for _, size := range [][2]int{{80, 24}, {20, 5}, {10, 3}, {200, 3}} {
		rows := h.viewer.View(size[0], size[1], th)
		if len(rows) != max(size[1]-2, 1)+2 {
			t.Errorf("size %v: %d rows", size, len(rows))
		}
	}
	h.viewer.View(80, 24, th)
	// A line past the end of a short file is clamped.
	h.openViewer("src/util/text.go", 500)
	if h.viewer.cur != 3 {
		t.Errorf("cursor = %d, want the last line", h.viewer.cur)
	}
	h.must("Ln 4/4")
	h.mustNot("Ln 0/")
	if v := h.viewer; v.Selection().Lines() != 0 {
		t.Error("no selection yet")
	}
	h.press("V")
	h.press("V")
	v := h.viewer
	v.path = ""
	if !v.Selection().Empty() {
		t.Error("selection without a file")
	}
}

type noGeometry struct{ appHost }
