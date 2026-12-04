package herdr

import (
	"fmt"
	"os"
	"strings"
)

// OriginFlag is the `px0 tui` flag that names the pane px0 was opened from.
// Toggle reads it back from the running px0's command line, so the toggle
// keeps no state of its own.
const OriginFlag = "--herdr-origin"

// Active is the pane Cmd+E was pressed in.
type Active struct {
	Pane string // pane id
	Tab  string // tab id; found from the pane list when empty
	CWD  string // directory px0 reviews, set by the caller; wins over everything else
	// PaneCWD is the working directory herdr reports for the pane. It is the
	// fallback when CWD is empty and the pane's foreground process has no
	// usable directory. The new pane inherits the pane's directory when both
	// are empty.
	PaneCWD string
}

// Kind says what Toggle did.
type Kind string

// The things Toggle does.
const (
	Opened        Kind = "opened"         // started px0 in a new pane
	FocusedViewer Kind = "focused-px0"    // moved focus to the px0 pane
	FocusedOrigin Kind = "focused-origin" // moved focus back to the agent pane
)

// Outcome is the result of Toggle.
type Outcome struct {
	Kind Kind
	Pane string // the pane that now has focus
}

// Toggle is what Cmd+E does. If the active pane's tab already has a px0 pane,
// it moves focus between that pane and the pane px0 was opened from, by pane
// id, so it works from any pane in the tab and after the origin was split.
// Otherwise it splits the active pane to the right,
// half width, and starts px0 there in the pane's working directory,
// remembering the active pane as its origin.
// When px0 exits its shell exits and herdr closes the pane. px0 is the path of
// the px0 binary to start.
func Toggle(c Client, a Active, px0 string) (Outcome, error) {
	if a.Pane == "" {
		return Outcome{}, fmt.Errorf("no active pane: run this from a herdr key binding or pass the pane id")
	}
	panes, err := c.Panes()
	if err != nil {
		return Outcome{}, err
	}
	tab := a.Tab
	for _, p := range panes {
		if tab == "" && p.ID == a.Pane {
			tab = p.TabID
		}
	}
	if tab == "" {
		return Outcome{}, fmt.Errorf("pane %s not found", a.Pane)
	}

	viewer, origin, found := findViewer(c, panes, tab)
	switch {
	case !found:
		p, err := c.Split(a.Pane, openCWD(c, a))
		if err != nil {
			return Outcome{}, err
		}
		if err := c.Run(p.ID, startCommand(px0, a.Pane)); err != nil {
			return Outcome{}, fmt.Errorf("start BoomIDE in pane %s: %w", p.ID, err)
		}
		return Outcome{Opened, p.ID}, nil
	case a.Pane != viewer:
		if err := c.Focus(viewer); err != nil {
			return Outcome{}, err
		}
		return Outcome{FocusedViewer, viewer}, nil
	}
	if !hasPane(panes, tab, origin) {
		return Outcome{}, fmt.Errorf("the pane BoomIDE was opened from (%s) is gone", origin)
	}
	if err := c.Focus(origin); err != nil {
		return Outcome{}, err
	}
	return Outcome{FocusedOrigin, origin}, nil
}

// openCWD is the directory px0 opens in: the explicit one, else the working
// directory of the pane's foreground process, else the pane's own. The pane's
// directory can be a clean primary checkout while its agent works in another
// git worktree, so the agent's directory comes first.
func openCWD(c Client, a Active) string {
	if a.CWD != "" {
		return a.CWD
	}
	if procs, err := c.Processes(a.Pane); err == nil {
		if d := foregroundCWD(procs); d != "" {
			return d
		}
	}
	return a.PaneCWD
}

// foregroundCWD is the working directory of the foreground process group
// leader, else of the first process with a usable one. A directory that does
// not exist is not usable.
func foregroundCWD(procs []Process) string {
	for _, p := range procs {
		if p.PID != 0 && p.PID == p.PGID && isDir(p.CWD) {
			return p.CWD
		}
	}
	for _, p := range procs {
		if isDir(p.CWD) {
			return p.CWD
		}
	}
	return ""
}

func isDir(path string) bool {
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// findViewer finds the px0 pane in tab and the origin recorded on its command
// line. A pane whose processes cannot be read (it may be closing) is skipped.
func findViewer(c Client, panes []Pane, tab string) (viewer, origin string, found bool) {
	for _, p := range panes {
		if p.TabID != tab {
			continue
		}
		procs, err := c.Processes(p.ID)
		if err != nil {
			continue
		}
		for _, proc := range procs {
			if o, ok := originOf(proc.Argv); ok {
				return p.ID, o, true
			}
		}
	}
	return "", "", false
}

// originOf reports the origin pane if argv is `px0 tui --herdr-origin <id> ...`.
func originOf(argv []string) (string, bool) {
	if len(argv) < 2 || argv[1] != "tui" {
		return "", false
	}
	for i := 2; i < len(argv); i++ {
		if v, ok := strings.CutPrefix(argv[i], OriginFlag+"="); ok && v != "" {
			return v, true
		}
		if argv[i] == OriginFlag && i+1 < len(argv) && argv[i+1] != "" {
			return argv[i+1], true
		}
	}
	return "", false
}

func hasPane(panes []Pane, tab, id string) bool {
	for _, p := range panes {
		if p.TabID == tab && p.ID == id {
			return true
		}
	}
	return false
}

// startCommand is typed into the new pane's shell. It replaces the shell with
// a small sh wrapper, so it works in any shell and the pane closes when px0
// exits. If px0 fails, the wrapper holds the pane open until Enter so the
// error stays readable.
func startCommand(px0, origin string) string {
	script := shQuote(px0) + " tui " + OriginFlag + " " + shQuote(origin) +
		`; s=$?; [ "$s" = 0 ] || { printf '\nBoomIDE exited with status %s. Press Enter to close. ' "$s"; read -r _; }`
	return "exec sh -c " + shQuote(script)
}

// shQuote quotes s for a POSIX shell.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
