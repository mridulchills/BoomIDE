package nav

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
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

func TestEditHonoursEditorEnvWithArguments(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.env["EDITOR"] = "vim -u NONE"
	openMain(h)
	h.press("e")
	wantArgs := []string{"vim", "-u", "NONE", "+40", filepath.Join(h.root, "src/main.go")}
	if len(h.execd) != 1 || !reflect.DeepEqual(h.execd[0].Args, wantArgs) {
		t.Fatalf("command = %v, want %v", h.execd, wantArgs)
	}
}

func TestEditMissingEditorIsReportedInFooter(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.found = map[string]bool{}
	openMain(h)
	h.press("e")
	h.waitFor(`editor "nvim" not found: install it or set $EDITOR`)
	if len(h.execd) != 0 {
		t.Fatal("no editor should have started")
	}
	h.env["EDITOR"] = "emacs"
	h.press("j")
	h.press("e")
	h.waitFor(`editor "emacs" not found`)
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
	e := newEditor(Options{
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "/bin/x", nil },
		Exec: func(c *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
			return func() tea.Msg { m := cb(os.ErrClosed); got = &m; return m }
		},
	})
	cmd, msg := e.run(dir, "a.go", 0) // line 0: no +N argument
	if msg != "" || cmd == nil {
		t.Fatalf("run = %v, %q", cmd, msg)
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
	if d.getenv == nil || d.lookPath == nil || d.exec == nil {
		t.Error("defaults not set")
	}
}
