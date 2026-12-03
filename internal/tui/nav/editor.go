package nav

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
)

// defaultEditor runs when $EDITOR is not set.
const defaultEditor = "nvim"

// editor starts an external editor in the same terminal. px0 never edits
// files itself; this is the whole of the hand-off.
type editor struct {
	getenv   func(string) string
	lookPath func(string) (string, error)
	exec     func(*exec.Cmd, tea.ExecCallback) tea.Cmd
}

func newEditor(o Options) editor {
	e := editor{getenv: o.Getenv, lookPath: o.LookPath, exec: o.Exec}
	if e.getenv == nil {
		e.getenv = os.Getenv
	}
	if e.lookPath == nil {
		e.lookPath = exec.LookPath
	}
	if e.exec == nil {
		e.exec = tea.ExecProcess
	}
	return e
}

// run returns the command that suspends the UI, runs $EDITOR on path at line
// and asks the app to refresh when it exits. If the editor cannot run (not
// installed, file gone) it returns a footer message instead.
func (e editor) run(root, path string, line int) (tea.Cmd, string) {
	parts := strings.Fields(e.getenv("EDITOR"))
	if len(parts) == 0 {
		parts = []string{defaultEditor}
	}
	if _, err := e.lookPath(parts[0]); err != nil {
		return nil, fmt.Sprintf("editor %q not found: install it or set $EDITOR", parts[0])
	}
	abs := path
	if !filepath.IsAbs(abs) && root != "" {
		abs = filepath.Join(root, path)
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, fmt.Sprintf("%s is not on disk, nothing to edit", path)
	}
	args := parts[1:]
	if line > 0 {
		args = append(append([]string(nil), args...), fmt.Sprintf("+%d", line))
	}
	cmd := exec.Command(parts[0], append(args, abs)...)
	if root != "" {
		cmd.Dir = root
	}
	return e.exec(cmd, func(err error) tea.Msg {
		if err != nil {
			return app.RefreshMsg{Notice: fmt.Sprintf("%s exited: %v", parts[0], err)}
		}
		return app.RefreshMsg{}
	}), ""
}
