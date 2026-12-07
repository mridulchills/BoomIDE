package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// defRecorder is a Config.GoToDef that records its requests.
type defRecorder struct{ reqs []DefRequest }

func (r *defRecorder) fn(_ Host, req DefRequest) tea.Cmd {
	r.reqs = append(r.reqs, req)
	return nil
}

// locate is the screen position of the n-th rune of the first row with substr.
func locate(h *harness, substr string, n int) (int, int) {
	h.t.Helper()
	for y, row := range strings.Split(h.screen(), "\n") {
		if i := strings.Index(row, substr); i >= 0 {
			return len([]rune(row[:i])) + n, y
		}
	}
	h.t.Fatalf("screen lacks %q:\n%s", substr, h.screen())
	return 0, 0
}

func TestMotionFilterDropsMotionThatChangesNothing(t *testing.T) {
	rec := &defRecorder{}
	h := newHarness(t, fixture(), Config{GoToDef: rec.fn})
	h.start(140, 30)
	x, y := locate(h, `return "hello, dear " + name`, 0)

	idle := tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseNone}
	if got := MotionFilter(h.m, idle); got != nil {
		t.Errorf("motion with no modifier and nothing underlined reached the update loop: %v", got)
	}
	// A key, a click, a drag and a wheel are never dropped.
	for _, msg := range []tea.Msg{
		tea.KeyPressMsg{Code: 'j', Text: "j"},
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft}, // dragging
		tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown},
		tea.WindowSizeMsg{Width: 100, Height: 30},
	} {
		if got := MotionFilter(h.m, msg); got == nil {
			t.Errorf("%T was dropped", msg)
		}
	}
	// With alt held over a name the underline changes: let it through once.
	nx, ny := locate(h, "line 5", 2)
	hov := tea.MouseMotionMsg{X: nx, Y: ny, Button: tea.MouseNone, Mod: tea.ModAlt}
	if got := MotionFilter(h.m, hov); got == nil {
		t.Fatal("motion that underlines a word was dropped")
	}
	if h.m.hover == nil {
		t.Fatal("no word is underlined after hovering a name")
	}
	// The same word again changes nothing: dropped.
	again := tea.MouseMotionMsg{X: nx - 1, Y: ny, Button: tea.MouseNone, Mod: tea.ModAlt}
	if got := MotionFilter(h.m, again); got != nil {
		t.Errorf("motion inside the same word reached the update loop: %v", got)
	}
	// Letting go of the modifier clears it: one more through, then idle.
	off := tea.MouseMotionMsg{X: nx - 1, Y: ny, Button: tea.MouseNone}
	if got := MotionFilter(h.m, off); got == nil {
		t.Error("clearing the underline was dropped")
	}
	if got := MotionFilter(h.m, off); got != nil {
		t.Error("idle motion after clearing was not dropped")
	}
	// Not the app model: pass everything.
	if got := MotionFilter(nil, idle); got == nil {
		t.Error("a foreign model's motion was dropped")
	}
}

func TestAltClickInDiffAsksForTheDefinition(t *testing.T) {
	rec := &defRecorder{}
	h := newHarness(t, fixture(), Config{GoToDef: rec.fn})
	h.start(140, 30)
	x, y := locate(h, `return "hello, dear " + name`, 0)
	// "name" is the last word of the new line.
	h.mouse(tea.MouseClickMsg{X: x + len(`return "hello, dear " + `) + 1, Y: y, Button: tea.MouseLeft, Mod: tea.ModAlt})
	if len(rec.reqs) != 1 || rec.reqs[0].Word != "name" || rec.reqs[0].Path != "a.go" || rec.reqs[0].Qual != "" {
		t.Fatalf("requests = %+v", rec.reqs)
	}
	// A plain click, and ctrl+click on a string, ask nothing more... the
	// string case: "hello" is inside quotes.
	h.mouse(tea.MouseClickMsg{X: x + 10, Y: y, Button: tea.MouseLeft})
	h.mouse(tea.MouseClickMsg{X: x + 10, Y: y, Button: tea.MouseLeft, Mod: tea.ModCtrl})
	if len(rec.reqs) != 1 {
		t.Fatalf("requests = %+v", rec.reqs)
	}
}

func TestGestureOffWithoutAHandler(t *testing.T) {
	h := newHarness(t, fixture(), Config{})
	h.start(140, 30)
	x, y := locate(h, `return "hello, dear " + name`, 0)
	h.mouse(tea.MouseClickMsg{X: x + len(`return "hello, dear " + `) + 1, Y: y, Button: tea.MouseLeft, Mod: tea.ModAlt})
	if h.m.hover != nil {
		t.Error("hover state without a handler")
	}
	if got := h.m.View().MouseMode; got != tea.MouseModeCellMotion {
		t.Errorf("mouse mode %v without a handler, want cell motion", got)
	}
	h.key("tab")
	h.key("g")
	h.key("d") // nothing bound to do anything
}

func TestMouseModeNeedsAllMotionOnlyWithHover(t *testing.T) {
	rec := &defRecorder{}
	h := newHarness(t, fixture(), Config{GoToDef: rec.fn})
	h.start(140, 30)
	if got := h.m.View().MouseMode; got != tea.MouseModeAllMotion {
		t.Errorf("diff on screen: mode %v", got)
	}
	h.key("?") // the help overlay has no hover
	if got := h.m.View().MouseMode; got != tea.MouseModeCellMotion {
		t.Errorf("help open: mode %v", got)
	}
}

func TestGDInTheDiffUndoesTheJumpToTop(t *testing.T) {
	rec := &defRecorder{}
	h := newHarness(t, fixture(), Config{GoToDef: rec.fn})
	h.start(140, 30)
	h.key("tab")
	h.key("j")
	h.key("j")
	h.key("l")
	want := h.m.dCursor
	h.key("g")
	if h.m.dCursor != 0 {
		t.Fatalf("g did not jump to the top: %d", h.m.dCursor)
	}
	h.key("d")
	if h.m.dCursor != want {
		t.Errorf("gd left the cursor at %d, want %d", h.m.dCursor, want)
	}
	if len(rec.reqs) != 1 {
		t.Fatalf("requests = %+v", rec.reqs)
	}
	// d without a g before it does nothing; g, then another key, then d too.
	h.key("d")
	h.key("g")
	h.key("j")
	h.key("d")
	if len(rec.reqs) != 1 {
		t.Errorf("stray d asked for a definition: %+v", rec.reqs)
	}
}

func TestGDInTheDiffKeepsTheSelection(t *testing.T) {
	rec := &defRecorder{}
	h := newHarness(t, fixture(), Config{GoToDef: rec.fn})
	h.start(140, 30)
	h.key("tab")
	for range 4 {
		h.key("j")
	}
	h.key("V")
	h.key("j")
	want := h.m.Selection()
	if want.Empty() {
		t.Fatal("no selection to keep")
	}
	h.key("g")
	h.key("d")
	if len(rec.reqs) != 1 {
		t.Fatalf("requests = %+v", rec.reqs)
	}
	if got := h.m.Selection(); got != want {
		t.Errorf("gd changed the selection to %+v, want %+v", got, want)
	}
}
