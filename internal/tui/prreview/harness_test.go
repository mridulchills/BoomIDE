package prreview

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/selection"
)

// harness runs the real app with a Reviewer attached, the way Bubble Tea
// would: commands run off the update loop and their messages come back
// through it.
type harness struct {
	t    *testing.T
	m    *app.Model
	rv   *Reviewer
	sw   *engine.Switch
	sink *recordSink
	msgs chan tea.Msg
}

// recordSink is the app's agent Sink: it records what the real Model hands on.
type recordSink struct {
	sels     []selection.Selection
	comments []string
}

func (s *recordSink) Send(sel selection.Selection, comment string) error {
	s.sels = append(s.sels, sel)
	s.comments = append(s.comments, comment)
	return nil
}

// world is everything a test needs to look at after driving the UI.
type world struct {
	local    *engine.Fake
	localAPI *engine.FakePR
	pr       *engine.Fake
	prAPI    *engine.FakePR
	opener   *fakeOpener
}

const prURL = "https://github.com/o/r/pull/7"

func prDiff() engine.FileDiff {
	return engine.FileDiff{Path: "a.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: []engine.Row{
		{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "package a"},
		{Kind: engine.Add, NewLine: 2, Text: "func A() {}"},
		{Kind: engine.Add, NewLine: 3, Text: "// end"},
	}}}}
}

func newWorld() *world {
	w := &world{}
	w.local = engine.NewFake(engine.Meta{Name: "localrepo", Git: true, Ready: true},
		engine.Snapshot{Git: true, Branch: "main", Changes: []engine.Change{{Path: "local.go", Group: engine.Unstaged, Status: "M"}}},
		map[engine.Key]engine.FileDiff{{Path: "local.go", Group: engine.Unstaged}: {Path: "local.go", Hunks: []engine.Hunk{{
			OldStart: 1, NewStart: 1, Rows: []engine.Row{{Kind: engine.Add, NewLine: 1, Text: "local change"}}}}}})
	w.localAPI = &engine.FakePR{Summaries: []engine.PRSummary{
		{Number: 7, Title: "Add A", Author: "ann", URL: prURL, Review: "approved"},
		{Number: 8, Title: "Wip thing", Author: "bob", URL: "https://github.com/o/r/pull/8", Draft: true},
		{Number: 9, Title: "Needs work", Author: "cy", URL: "https://github.com/o/r/pull/9", Review: "changes requested"},
	}}
	w.pr = engine.NewFake(engine.Meta{Name: "px0-pr-123", Git: true, Ready: true},
		engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "a.go", Group: engine.Unstaged, Status: "M"}}},
		map[engine.Key]engine.FileDiff{{Path: "a.go", Group: engine.Unstaged}: prDiff()})
	w.prAPI = &engine.FakePR{
		PR:        engine.PRInfo{Number: 7, Title: "Add A", Author: "ann", Base: "main", Head: "add-a", HeadOwner: "o", HeadSHA: "abcdef1234567890", WriteAccess: true},
		ForgeInfo: engine.PRForge{Label: "GitHub", HasToken: true, Source: "gh", CLI: "gh auth login"},
		Existing:  []engine.PRComment{{ID: 5, Path: "a.go", Line: 2, Author: "bob", Body: "why not return an error?"}},
		Status: engine.PRMergeStatus{State: "clean", CanMerge: true, Methods: []string{"squash", "merge"}, Base: "main",
			Defaults: map[string]engine.MergeText{"squash": {Title: "Add A (#7)", Message: "* add func"}, "merge": {Title: "Merge #7", Message: "Add A"}}},
		Summaries: w.localAPI.Summaries,
	}
	w.opener = &fakeOpener{sessions: map[string]Session{prURL: {Client: w.pr, API: w.prAPI, Root: "/tmp/px0-pr-7"}}}
	return w
}

// fakeOpener hands out prepared sessions and counts how often each closed.
type fakeOpener struct {
	mu       sync.Mutex
	sessions map[string]Session
	err      error
	opened   []string
	closed   int
	gate     chan struct{} // when set, Open waits for it
	progress string
}

func (o *fakeOpener) Open(ctx context.Context, url string, progress func(string)) (Session, error) {
	if o.gate != nil {
		select {
		case <-o.gate:
		case <-ctx.Done():
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened = append(o.opened, url)
	if o.err != nil {
		return Session{}, o.err
	}
	if progress != nil && o.progress != "" {
		progress(o.progress)
	}
	s, ok := o.sessions[url]
	if !ok {
		return Session{}, errors.New("unknown pull request")
	}
	s.Close = func() { o.mu.Lock(); o.closed++; o.mu.Unlock() }
	return s, nil
}

func (o *fakeOpener) closedCount() int { o.mu.Lock(); defer o.mu.Unlock(); return o.closed }

func newHarness(t *testing.T, w *world) *harness {
	t.Helper()
	sw := engine.NewSwitch(w.local)
	rv := New(Config{Switch: sw, Local: w.localAPI, Opener: w.opener})
	sink := &recordSink{}
	cfg := app.Config{Engine: sw, PollInterval: -1, Sink: sink}
	rv.Extend(&cfg)
	h := &harness{t: t, m: app.New(cfg), rv: rv, sw: sw, sink: sink, msgs: make(chan tea.Msg, 64)}
	t.Cleanup(h.m.Close)
	t.Cleanup(rv.Close)
	h.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	h.run(h.m.Init())
	h.settle()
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

func (h *harness) settle() {
	for {
		select {
		case msg := <-h.msgs:
			h.send(msg)
		case <-time.After(30 * time.Millisecond):
			return
		}
	}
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
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "delete":
		return tea.KeyPressMsg{Code: tea.KeyDelete}
	case "ctrl+j":
		return tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}
	case "ctrl+a":
		return tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
	case "ctrl+e":
		return tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+w":
		return tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

func (h *harness) key(keys ...string) {
	h.t.Helper()
	for _, k := range keys {
		h.send(keyMsg(k))
		h.settle()
	}
}

// typeText types s one character at a time.
func (h *harness) typeText(s string) {
	h.t.Helper()
	for _, r := range s {
		if r == ' ' {
			h.send(keyMsg("space"))
		} else {
			h.send(keyMsg(string(r)))
		}
	}
	h.settle()
}

func (h *harness) screen() string { return ansi.Strip(h.m.View().Content) }

func (h *harness) wantScreen(parts ...string) {
	h.t.Helper()
	s := h.screen()
	for _, p := range parts {
		if !strings.Contains(s, p) {
			h.t.Errorf("screen lacks %q:\n%s", p, s)
		}
	}
}

func (h *harness) wantNoScreen(parts ...string) {
	h.t.Helper()
	s := h.screen()
	for _, p := range parts {
		if strings.Contains(s, p) {
			h.t.Errorf("screen should not show %q:\n%s", p, s)
		}
	}
}

// openPR gets to a reviewed pull request the way a person does: R, then Enter
// on the first row.
func (h *harness) openPR() {
	h.t.Helper()
	h.key("R", "enter")
	h.wantScreen("PR #7 Add A")
}

// selectLines focuses the diff and selects from the first code row down n rows.
func (h *harness) selectLines(down int) {
	h.t.Helper()
	h.key("tab", "j", "V")
	for i := 0; i < down; i++ {
		h.key("j")
	}
}

// agentHost is a Host that records what it is asked to send to the agent.
type agentHost struct {
	sentSel selection.Selection
	sentMsg string
	err     error
	opened  []string
	closed  int
}

func (a *agentHost) SendToAgent(sel selection.Selection, comment string) error {
	a.sentSel, a.sentMsg = sel, comment
	return a.err
}
func (a *agentHost) OpenPanel(id string)            { a.opened = append(a.opened, id) }
func (a *agentHost) ClosePanel()                    { a.closed++ }
func (a *agentHost) Selection() selection.Selection { return selection.Selection{} }
func (a *agentHost) Current() (engine.Change, bool) { return engine.Change{Path: "a.go"}, true }
func (a *agentHost) Snapshot() engine.Snapshot      { return engine.Snapshot{} }
func (a *agentHost) SendSelection() error           { return nil }
