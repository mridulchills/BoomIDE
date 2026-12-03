package handoff

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/herdr"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

type sent struct {
	sel     selection.Selection
	comment string
}

// recorder is a selection.Sink that remembers what it was sent.
type recorder struct {
	got []sent
	err error
}

func (r *recorder) Send(sel selection.Selection, comment string) error {
	r.got = append(r.got, sent{sel, comment})
	return r.err
}

// screen runs an app.Model the way Bubble Tea does: commands run off the
// update loop and their messages come back through it.
type screen struct {
	t    *testing.T
	m    *app.Model
	msgs chan tea.Msg
}

func diff() engine.FileDiff {
	rows := []engine.Row{{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "package main"}}
	for i := 2; i <= 6; i++ {
		rows = append(rows, engine.Row{Kind: engine.Add, NewLine: i, Text: "added line"})
	}
	return engine.FileDiff{Path: "a.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows}}}
}

func newScreen(t *testing.T, sink selection.Sink) *screen {
	t.Helper()
	snap := engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "a.go", Group: engine.Unstaged, Status: "M"}}}
	fake := engine.NewFake(engine.Meta{Name: "demo", Git: true, Ready: true}, snap,
		map[engine.Key]engine.FileDiff{{Path: "a.go", Group: engine.Unstaged}: diff()})
	cfg := app.Config{Engine: fake, Sink: sink, PollInterval: -1}
	Install(&cfg)
	s := &screen{t: t, m: app.New(cfg), msgs: make(chan tea.Msg, 64)}
	t.Cleanup(s.m.Close)
	s.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	s.run(s.m.Init())
	s.settle()
	return s
}

func (s *screen) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				s.run(c)
			}
			return
		}
		if msg != nil {
			s.msgs <- msg
		}
	}()
}

func (s *screen) send(msg tea.Msg) {
	_, cmd := s.m.Update(msg)
	s.run(cmd)
}

func (s *screen) settle() {
	for {
		select {
		case msg := <-s.msgs:
			s.send(msg)
		case <-time.After(40 * time.Millisecond):
			return
		}
	}
}

func (s *screen) key(keys ...string) {
	s.t.Helper()
	for _, k := range keys {
		s.send(keyMsg(k))
		s.settle()
	}
}

func (s *screen) typeText(text string) {
	for _, r := range text {
		s.key(string(r))
	}
}

func keyMsg(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "delete":
		return tea.KeyPressMsg{Code: tea.KeyDelete}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+w":
		return tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}
	case "ctrl+a":
		return tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
	case "ctrl+e":
		return tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

func (s *screen) text() string { return ansi.Strip(s.m.View().Content) }

func (s *screen) must(substr string) {
	s.t.Helper()
	if !strings.Contains(s.text(), substr) {
		s.t.Fatalf("screen lacks %q:\n%s", substr, s.text())
	}
}

func (s *screen) mustNot(substr string) {
	s.t.Helper()
	if strings.Contains(s.text(), substr) {
		s.t.Fatalf("screen has %q:\n%s", substr, s.text())
	}
}

// selectLines selects the first two diff rows after the context line.
func (s *screen) selectLines() { s.key("enter", "j", "j", "V", "j") }

func TestSendWithComment(t *testing.T) {
	r := &recorder{}
	s := newScreen(t, r)
	s.selectLines()
	s.key("a")
	s.must("send-to-agent")
	s.must("a.go:2-3")
	s.must("2 lines selected")
	s.typeText("fix this")
	s.must("> fix this")
	s.key("enter")

	if len(r.got) != 1 {
		t.Fatalf("sink got %d sends", len(r.got))
	}
	g := r.got[0]
	if g.sel.Path != "a.go" || g.sel.StartLine != 2 || g.sel.EndLine != 3 || g.comment != "fix this" {
		t.Errorf("sent %+v", g)
	}
	s.mustNot("send-to-agent")
	s.must("Sent a.go:2-3. Press Enter in the agent pane")
}

func TestSendWithoutComment(t *testing.T) {
	r := &recorder{}
	s := newScreen(t, r)
	s.selectLines()
	s.key("a", "enter")
	if len(r.got) != 1 || r.got[0].comment != "" {
		t.Errorf("sent %+v", r.got)
	}
}

func TestSendFailureIsShown(t *testing.T) {
	r := &recorder{err: errors.New("agent pane w1:p1 is gone")}
	s := newScreen(t, r)
	s.selectLines()
	s.key("a", "enter")
	s.must("Agent pane w1:p1 is gone")
	s.mustNot("Sent a.go")
}

// With the herdr sink px0 runs with, the code is typed into the origin pane
// and the footer asks for Enter there only when a coding agent runs in it.
func TestSendToHerdrNeedsAnAgentInTheOriginPane(t *testing.T) {
	f := &herdr.Fake{Procs: map[string][]herdr.Process{"w1:p1": {{Argv: []string{"-zsh"}}}}}
	s := newScreen(t, herdr.NewSink(f, "w1:p1"))
	s.selectLines()
	s.key("a", "enter")
	s.must("No coding agent is running in pane w1:p1")
	s.mustNot("Press Enter in the agent pane")
	if len(f.Texts) != 0 {
		t.Fatalf("typed %q into a shell", f.Texts)
	}

	f.Procs["w1:p1"] = []herdr.Process{{Argv: []string{"claude"}}}
	s.key("a", "enter")
	s.must("Sent a.go:2-3. Press Enter in the agent pane")
	if len(f.Texts["w1:p1"]) != 1 {
		t.Errorf("typed %q", f.Texts)
	}
}

func TestNoSelectionShowsHint(t *testing.T) {
	r := &recorder{}
	s := newScreen(t, r)
	s.key("a")
	s.must("Select lines first")
	s.mustNot("send-to-agent")
	s.key("enter", "a") // a diff is open but nothing is selected
	s.must("Select lines first")
	if len(r.got) != 0 {
		t.Errorf("sent without a selection: %+v", r.got)
	}
}

func TestEscCancels(t *testing.T) {
	r := &recorder{}
	s := newScreen(t, r)
	s.selectLines()
	s.key("a")
	s.typeText("oops")
	s.key("esc")
	s.mustNot("send-to-agent")
	if len(r.got) != 0 {
		t.Errorf("esc sent: %+v", r.got)
	}
	// The box starts empty the next time.
	s.key("a")
	s.mustNot("oops")
}

func TestHelpListsTheKey(t *testing.T) {
	s := newScreen(t, &recorder{})
	s.key("?")
	s.must("send the selection and a comment to the agent")
}

func TestInstallKeepsExistingConfig(t *testing.T) {
	keys := keymap.Default()
	called := false
	cfg := app.Config{Keys: keys, Actions: map[keymap.Action]app.ActionFunc{"x": func(app.Host) tea.Cmd { called = true; return nil }}}
	Install(&cfg)
	if cfg.Keys != keys || len(cfg.Panels) != 1 || cfg.Panels[0].ID() != PanelID {
		t.Fatalf("cfg = %+v", cfg)
	}
	if act, ok := keys.Lookup(keymap.Files, Key); !ok || act != Action {
		t.Errorf("Lookup = %q, %v", act, ok)
	}
	cfg.Actions["x"](nil)
	if !called || cfg.Actions[Action] == nil {
		t.Error("existing actions must survive")
	}
}

// editing drives the prompt directly.
func TestEditing(t *testing.T) {
	var h app.Host // the prompt never touches the host while editing
	p := &prompt{sel: selection.Selection{Path: "a", StartLine: 1, EndLine: 1}}
	press := func(keys ...string) {
		for _, k := range keys {
			p.Update(keyMsg(k), h)
		}
	}
	state := func() string { return string(p.text) + "|" + string(rune('0'+p.pos)) }

	press("a", "b", "c", "d")
	if state() != "abcd|4" {
		t.Fatalf("typing: %s", state())
	}
	press("left", "left", "x")
	if state() != "abxcd|3" {
		t.Fatalf("insert: %s", state())
	}
	press("backspace")
	if state() != "abcd|2" {
		t.Fatalf("backspace: %s", state())
	}
	press("delete")
	if state() != "abd|2" {
		t.Fatalf("delete: %s", state())
	}
	press("home", "backspace", "delete")
	if state() != "bd|0" {
		t.Fatalf("home: %s", state())
	}
	press("end", "delete", "right", "ctrl+a", "left")
	if state() != "bd|0" {
		t.Fatalf("bounds: %s", state())
	}
	press("ctrl+e")
	if state() != "bd|2" {
		t.Fatalf("ctrl+e: %s", state())
	}
	press("space", "e", "f", "space", "space")
	press("ctrl+w")
	if state() != "bd |3" {
		t.Fatalf("ctrl+w: %s", state())
	}
	press("ctrl+w")
	if state() != "|0" {
		t.Fatalf("ctrl+w again: %s", state())
	}
	press("h", "i", "left", "ctrl+u")
	if state() != "i|0" {
		t.Fatalf("ctrl+u: %s", state())
	}

	// Pasted text joins into one line; other messages are ignored.
	p.Update(tea.PasteMsg{Content: "one\r\ntwo\nthree\tfour"}, h)
	if string(p.text) != "one two three fouri" {
		t.Errorf("paste: %q", p.text)
	}
	p.Update(tea.PasteMsg{Content: ""}, h)
	p.Update(struct{}{}, h)
}

func TestUpperFirst(t *testing.T) {
	for in, want := range map[string]string{"": "", "agent gone": "Agent gone", "Ünder": "Ünder", "é": "É"} {
		if got := upperFirst(in); got != want {
			t.Errorf("upperFirst(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestView(t *testing.T) {
	th := theme.Mocha()
	p := &prompt{sel: selection.Selection{Path: "a/very/long/path/to/some/file.go", Side: selection.Old, StartLine: 4, EndLine: 4}}
	for _, r := range "a comment longer than the box is wide, so the field must scroll" {
		p.insert(string(r))
	}
	lines := p.View(30, 20, th)
	text := ansi.Strip(strings.Join(lines, "\n"))
	for _, want := range []string{"(old version)", "1 line selected (old version)", "Comment (optional):", "enter send"} {
		if !strings.Contains(text, want) {
			t.Errorf("view lacks %q:\n%s", want, text)
		}
	}
	for _, l := range lines {
		if ansi.StringWidth(l) > 30 {
			t.Errorf("line wider than the box: %q", ansi.Strip(l))
		}
	}
	if !strings.Contains(text, "must scroll") {
		t.Errorf("the cursor end of the text must be visible:\n%s", text)
	}

	p.pos = 3 // cursor inside the text
	if got := ansi.Strip(p.field(30, th)); !strings.HasPrefix(got, "> ") {
		t.Errorf("field = %q", got)
	}
	if got := p.View(30, 2, th); len(got) != 2 {
		t.Errorf("a short box must truncate, got %d lines", len(got))
	}
}

func BenchmarkPromptView(b *testing.B) {
	th := theme.Mocha()
	p := &prompt{sel: selection.Selection{Path: "internal/tui/app/app.go", StartLine: 1, EndLine: 40}}
	p.insert(strings.Repeat("comment ", 20))
	for b.Loop() {
		_ = p.View(60, 12, th)
	}
}
