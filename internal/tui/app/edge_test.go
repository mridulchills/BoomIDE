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

// brokenEngine fails the calls its fields name.
type brokenEngine struct {
	*engine.Fake
	changes, subscribe bool
}

func (b *brokenEngine) Changes(ctx context.Context) (engine.Snapshot, error) {
	if b.changes {
		return engine.Snapshot{}, errors.New("changes failed")
	}
	return b.Fake.Changes(ctx)
}

func (b *brokenEngine) Subscribe(ctx context.Context) (<-chan engine.Snapshot, error) {
	if b.subscribe {
		return nil, errors.New("subscribe failed")
	}
	return b.Fake.Subscribe(ctx)
}

func TestEngineCallFailures(t *testing.T) {
	// The change stream is primary: a failing one-off Changes() is never asked.
	h := newHarness(t, &brokenEngine{Fake: fixture(), changes: true}, Config{})
	h.start(140, 24)
	h.must("a.go")

	// With both failing the reviewer sees why.
	h = newHarness(t, &brokenEngine{Fake: fixture(), changes: true, subscribe: true}, Config{})
	h.start(140, 24)
	if s := h.screen(); !(contains(s, "changes failed") || contains(s, "subscribe failed")) {
		t.Fatalf("no error shown:\n%s", s)
	}
	h.must("No changes")

	h = newHarness(t, &brokenEngine{Fake: fixture(), subscribe: true}, Config{})
	h.start(140, 24)
	h.must("subscribe failed")
	// The fallback one-off read still gave the reviewer a working UI.
	h.must("a.go")
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

func TestPollTickDelivers(t *testing.T) {
	m := New(Config{Engine: fixture(), PollInterval: 5 * time.Millisecond})
	defer m.Close()
	select {
	case msg := <-func() chan tea.Msg { c := make(chan tea.Msg, 1); go func() { c <- m.tick()() }(); return c }():
		if _, ok := msg.(pollMsg); !ok {
			t.Fatalf("tick delivered %T", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tick never fired")
	}
}

func TestStateGuards(t *testing.T) {
	m := New(Config{Engine: fixture(), PollInterval: -1})
	defer m.Close()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 24})

	if _, ok := m.Current(); ok {
		t.Error("Current with nothing open")
	}
	if cmd := m.stepFile(1); cmd != nil {
		t.Error("stepFile on an empty list")
	}
	// No diff loaded: movement, jumps, selection and mouse are inert.
	m.setCursor(5)
	m.hunkJump(1)
	m.hunkJump(-1)
	m.startSelection()
	m.refreshSelection()
	if !m.Selection().Empty() {
		t.Error("selection without a diff")
	}
	if got := m.sideAtCursor(); got != m.dSide {
		t.Errorf("side = %v", got)
	}
	m.Update(click(m.lay.diffX+3, m.lay.diffTop+1))
	m.Update(move(m.lay.diffX+3, m.lay.diffTop+2))
	m.drag(tea.Mouse{X: 50, Y: 5})
	m.release()
	if m.rows() != 0 {
		t.Error("rows without a diff")
	}

	// With a diff: edge lookups.
	m.applySnapshot(engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "a.go", Group: engine.Staged, Status: "A"}}})
	m.applyDiff(diffMsg{key: engine.Key{Path: "a.go", Group: engine.Staged}, fd: goDiff("a.go")})
	if line, _ := m.lineAt(1 << 20); line != 0 {
		t.Errorf("lineAt past the end = %d", line)
	}
	if got := m.rowOf(0, false); got != 0 {
		t.Errorf("rowOf(0) = %d", got)
	}
	if got := m.rowOf(99999, false); got != 0 {
		t.Errorf("rowOf(missing) = %d", got)
	}
	if line, old := m.lineAt(0); line != 1 || old { // header row looks ahead to line 1
		t.Errorf("lineAt(header) = %d,%v", line, old)
	}
	// Opening the already-open file just reloads it.
	if cmd := m.open(m.cursor); cmd == nil {
		t.Error("re-open should reload")
	}
	// The side of the unified header row is the new side.
	m.unified = true
	m.syncMode()
	m.dCursor = 0
	if m.sideAtCursor() != 0 {
		t.Error("unified header row side")
	}
	// A unified deletion row with a selection active is old-side.
	m.dCursor = 2
	if m.sideAtCursor() != 1 {
		t.Error("unified deletion side")
	}
	// A diff of only deletions: lineAt falls back to old lines.
	m.applyDiff(diffMsg{key: engine.Key{Path: "a.go", Group: engine.Staged}, fd: engine.FileDiff{Hunks: []engine.Hunk{{OldStart: 5, Rows: []engine.Row{{Kind: engine.Del, OldLine: 5, Text: "x"}}}}}})
	if line, old := m.lineAt(1); line != 5 || !old {
		t.Errorf("lineAt(del only, unified) = %d,%v", line, old)
	}
	m.unified = false
	m.syncMode()
	if line, old := m.lineAt(1); line != 5 || !old {
		t.Errorf("lineAt(del only, split) = %d,%v", line, old)
	}
	if got := m.rowOf(5, true); got != 1 {
		t.Errorf("rowOf(old 5) = %d", got)
	}
	m.unified = true
	m.syncMode()
	if got := m.rowOf(5, true); got != 1 {
		t.Errorf("rowOf(old 5, unified) = %d", got)
	}
	// Unknown action names are ignored.
	if cmd := m.run(keymap.Action("no.such.action")); cmd != nil {
		t.Error("unknown action ran something")
	}
}

func TestKeyOnUnboundFocus(t *testing.T) {
	m := New(Config{Engine: fixture(), PollInterval: -1})
	defer m.Close()
	m.focus = "elsewhere"
	if _, cmd := m.Update(keyMsg("j")); cmd != nil {
		t.Error("unbound context handled a key")
	}
}
