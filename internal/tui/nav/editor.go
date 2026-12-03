package nav

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
)

// editorBin is the editor light edits run in: Neovim, in the same terminal.
const editorBin = "nvim"

// editor starts Neovim in the same terminal. px0 never edits files itself;
// this is the whole of the hand-off.
type editor struct {
	lookPath func(string) (string, error)
	exec     func(*exec.Cmd, tea.ExecCallback) tea.Cmd
}

func newEditor(o Options) editor {
	e := editor{lookPath: o.LookPath, exec: o.Exec}
	if e.lookPath == nil {
		e.lookPath = exec.LookPath
	}
	if e.exec == nil {
		e.exec = tea.ExecProcess
	}
	return e
}

// run returns the command that suspends the UI, runs nvim on path at line
// and asks the app to refresh when it exits. If nvim cannot run (not
// installed, file gone) it returns a footer message instead.
func (e editor) run(root, path string, line int) (tea.Cmd, string) {
	if _, err := e.lookPath(editorBin); err != nil {
		return nil, fmt.Sprintf("editor %q not found: install Neovim to edit files", editorBin)
	}
	abs := path
	if !filepath.IsAbs(abs) && root != "" {
		abs = filepath.Join(root, path)
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, fmt.Sprintf("%s is not on disk, nothing to edit", path)
	}
	cmd := exec.Command(editorBin, fmt.Sprintf("+%d", line), abs)
	if root != "" {
		cmd.Dir = root
	}
	return e.exec(cmd, func(err error) tea.Msg {
		if err != nil {
			return app.RefreshMsg{Notice: fmt.Sprintf("%s exited: %v", editorBin, err)}
		}
		return app.RefreshMsg{}
	}), ""
}
