package nav

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
)

func TestEditFromDiffOpensEditorAtLineAndRefreshes(t *testing.T) {
	h := newHarness(t, projectFiles())
	openMain(h)
	diffBefore := h.eng.DiffHits
	h.press("tab", "j", "j") // cursor on new line 41
	h.press("e")
	if len(h.execd) != 1 {
		t.Fatalf("editor runs = %d", len(h.execd))
	}
	c := h.execd[0]
	wantArgs := []string{"nvim", "+41", filepath.Join(h.root, "src/main.go")}
	if !reflect.DeepEqual(c.Args, wantArgs) || c.Dir != h.root {
		t.Errorf("command = %v in %q, want %v in %q", c.Args, c.Dir, wantArgs, h.root)
	}
	// When the editor exits the change list and the open diff are re-read.
	h.settle()
	if h.eng.DiffHits <= diffBefore {
		t.Errorf("diff was not refreshed: %d -> %d", diffBefore, h.eng.DiffHits)
	}
}

func TestEditMissingEditorIsReportedInFooter(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.found = map[string]bool{}
	openMain(h)
	h.press("e")
	h.waitFor(`editor "nvim" not found: install Neovim to edit files`)
	if len(h.execd) != 0 {
		t.Fatal("no editor should have started")
	}
}

func TestEditDeletedFileIsReported(t *testing.T) {
	h := newHarness(t, projectFiles())
	openMain(h)
	if err := os.Remove(filepath.Join(h.root, "gone.go")); err != nil {
		t.Fatal(err)
	}
	h.press("j") // gone.go is the second change
	h.waitFor("gone.go")
	h.press("e")
	h.waitFor("gone.go is not on disk, nothing to edit")
	if len(h.execd) != 0 {
		t.Fatal("editor started for a missing file")
	}
}

func TestEditFromViewerUsesCursorLineAndReloads(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.openViewer("src/main.go", 1)
	h.must("Ln 1/120")
	h.press("j", "j", "j")
	calls := len(h.files.FileCalls)
	h.press("e")
	if len(h.execd) != 1 || h.execd[0].Args[1] != "+4" {
		t.Fatalf("command = %v", h.execd)
	}
	h.settle()
	if len(h.files.FileCalls) <= calls {
		t.Error("the viewer did not reload the file after the editor exited")
	}
	h.must("Ln 4/120") // position kept across the reload
	h.found = map[string]bool{}
	h.press("e")
	h.must(`editor "nvim" not found`)
	h.press("j")
	h.mustNot("not found")
	h.viewer.path = ""
	if cmd := h.viewer.edit(); cmd != nil {
		t.Error("edit with no file should do nothing")
	}
}

func TestEditorRunDirect(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var got *tea.Msg
	var ran *exec.Cmd
	e := newEditor(Options{
		LookPath: func(string) (string, error) { return "/bin/x", nil },
		Exec: func(c *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
			ran = c
			return func() tea.Msg { m := cb(os.ErrClosed); got = &m; return m }
		},
	})
	cmd, msg := e.run(dir, "a.go", 1)
	if msg != "" || cmd == nil {
		t.Fatalf("run = %v, %q", cmd, msg)
	}
	if want := []string{"nvim", "+1", filepath.Join(dir, "a.go")}; !reflect.DeepEqual(ran.Args, want) {
		t.Errorf("command = %v, want %v", ran.Args, want)
	}
	r := cmd().(app.RefreshMsg)
	if !strings.Contains(r.Notice, "nvim exited") || got == nil {
		t.Errorf("failed editor should be reported: %+v", r)
	}
	// An absolute path ignores the root.
	abs := filepath.Join(dir, "a.go")
	if _, msg := e.run("/nowhere", abs, 3); msg != "" {
		t.Errorf("absolute path: %q", msg)
	}
	// The real defaults are in place when nothing is injected.
	d := newEditor(Options{})
	if d.lookPath == nil || d.exec == nil {
		t.Error("defaults not set")
	}
}

// metaCounter counts the engine's Meta calls.
type metaCounter struct {
	engine.Client
	n int
}

func (c *metaCounter) Meta(ctx context.Context) (engine.Meta, error) {
	c.n++
	return c.Client.Meta(ctx)
}

// The workspace root follows the engine: after the app switches to a pull
// request, the editor must run in the pull request's worktree.
func TestEditAsksTheEngineForTheRootEachTime(t *testing.T) {
	h := newHarness(t, projectFiles())
	openMain(h)
	mc := &metaCounter{Client: h.eng}
	h.viewer.hb.eng = mc
	h.press("e")
	h.press("e")
	if mc.n != 2 {
		t.Errorf("Meta calls = %d, want 2", mc.n)
	}
	if len(h.execd) != 2 || h.execd[1].Dir != h.root {
		t.Fatalf("commands = %v", h.execd)
	}
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "src", "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sw := engine.NewSwitch(mc)
	h.viewer.hb.eng = sw
	sw.Swap(engine.NewFake(engine.Meta{Root: other}, engine.Snapshot{}, nil))
	h.press("e")
	if n := len(h.execd); n != 3 || h.execd[n-1].Dir != other {
		t.Fatalf("after switch, commands = %v, want dir %s", h.execd, other)
	}
}
