package nav

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/handoff"
	"px0/internal/tui/selection"
)

// harness runs a real app.Model with navigation installed, the way Bubble Tea
// would: commands run off the update loop and their messages come back
// through it.
type harness struct {
	t     testing.TB
	m     *app.Model
	msgs  chan tea.Msg
	files *engine.NavFake
	eng   *engine.Fake
	root  string
	execd []*exec.Cmd     // commands handed to the "terminal"
	found map[string]bool // binaries that exist
	sent  []sent          // what reached the agent sink

	finder *finder
	search *search
	viewer *viewer
}

// sent is one hand-off to the agent.
type sent struct {
	sel     selection.Selection
	comment string
}

// Send implements selection.Sink.
func (h *harness) Send(sel selection.Selection, comment string) error {
	h.sent = append(h.sent, sent{sel, comment})
	return nil
}

func sourceFile(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d of the file", i+1)
	}
	lines[0] = "<i class=k>package</i> main"
	return lines
}

func newHarness(t testing.TB, files map[string][]string) *harness {
	t.Helper()
	return newHarnessDiff(t, files, engine.FileDiff{Path: "src/main.go", Hunks: []engine.Hunk{{OldStart: 40, NewStart: 40, Rows: []engine.Row{
		{Kind: engine.Context, OldLine: 40, NewLine: 40, Text: "keep"},
		{Kind: engine.Add, NewLine: 41, Text: "added"},
	}}}})
}

// newHarnessDiff is newHarness with the diff of src/main.go chosen.
func newHarnessDiff(t testing.TB, files map[string][]string, diff engine.FileDiff) *harness {
	t.Helper()
	root := t.TempDir()
	for p := range files {
		abs := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	snap := engine.Snapshot{Git: true, Branch: "main", Changes: []engine.Change{
		{Path: "src/main.go", Group: engine.Unstaged, Status: "M"},
		{Path: "gone.go", Group: engine.Unstaged, Status: "D"},
	}}
	eng := engine.NewFake(engine.Meta{Name: "demo", Root: root, Git: true, Ready: true}, snap, map[engine.Key]engine.FileDiff{
		{Path: "src/main.go", Group: engine.Unstaged}: diff,
		{Path: "gone.go", Group: engine.Unstaged}:     {Path: "gone.go"},
	})
	h := &harness{t: t, msgs: make(chan tea.Msg, 256), files: engine.NewNavFake(files), eng: eng, root: root,
		found: map[string]bool{"nvim": true}}
	cfg := app.Config{Engine: eng, PollInterval: -1, Sink: h}
	handoff.Install(&cfg) // as px0 tui does
	InstallWith(&cfg, h.files, Options{
		LookPath: func(b string) (string, error) {
			if h.found[b] {
				return "/usr/bin/" + b, nil
			}
			return "", fmt.Errorf("%s: not found", b)
		},
		Exec: func(c *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
			h.execd = append(h.execd, c)
			return func() tea.Msg { return cb(nil) }
		},
	})
	for _, p := range cfg.Panels {
		switch p := p.(type) {
		case *finder:
			h.finder = p
		case *search:
			h.search = p
		case *viewer:
			h.viewer = p
		}
	}
	h.m = app.New(cfg)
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

// settle delivers messages until the model has been quiet for a moment.
func (h *harness) settle() {
	for {
		select {
		case msg := <-h.msgs:
			h.send(msg)
		case <-time.After(60 * time.Millisecond):
			return
		}
	}
}

// waitFor delivers messages until the screen shows substr.
func (h *harness) waitFor(substr string) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	for !strings.Contains(h.screen(), substr) {
		select {
		case msg := <-h.msgs:
			h.send(msg)
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			h.t.Fatalf("screen never showed %q:\n%s", substr, h.screen())
		}
	}
}

func (h *harness) start(w, ht int) {
	h.send(tea.WindowSizeMsg{Width: w, Height: ht})
	h.run(h.m.Init())
	h.settle()
}

func (h *harness) screen() string { return ansi.Strip(h.m.View().Content) }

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
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "delete":
		return tea.KeyPressMsg{Code: tea.KeyDelete}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+n":
		return tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl}
	case "ctrl+p":
		return tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
	case "ctrl+d":
		return tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+w":
		return tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}
	case "ctrl+a":
		return tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
	case "ctrl+e":
		return tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}
	case "alt+r":
		return tea.KeyPressMsg{Code: 'r', Mod: tea.ModAlt}
	case "alt+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModAlt}
	case "alt+w":
		return tea.KeyPressMsg{Code: 'w', Mod: tea.ModAlt}
	case "cmd+p":
		return tea.KeyPressMsg{Code: 'p', Mod: tea.ModSuper}
	case "cmd+shift+f":
		return tea.KeyPressMsg{Code: 'f', Mod: tea.ModSuper | tea.ModShift}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

// press sends one key and lets the model settle.
func (h *harness) press(keys ...string) {
	h.t.Helper()
	for _, k := range keys {
		h.send(keyMsg(k))
	}
	h.settle()
}

// typeText sends text one character at a time.
func (h *harness) typeText(s string) {
	for _, r := range s {
		h.send(keyMsg(string(r)))
	}
	h.settle()
}

func (h *harness) mouse(msg tea.Msg) { h.send(msg); h.settle() }

// openViewer shows path in the viewer directly, as the finder would.
func (h *harness) openViewer(path string, line int) {
	h.t.Helper()
	cmd := h.viewer.open(path, line, "")
	h.m.OpenPanel(viewerID)
	h.run(cmd)
	h.settle()
}
