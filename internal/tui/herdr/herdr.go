// Package herdr connects px0's terminal UI to the herdr terminal multiplexer:
// it opens px0 beside an agent's pane (and moves focus between the two) and
// types the reviewer's selected code into the agent's prompt.
//
// Everything herdr-specific sits behind the small Client interface. The logic
// (Toggle, Sink, FormatMessage) is tested against Fake; CLI is the one
// implementation that runs the herdr command, and its commands are listed in
// docs/internals/terminal-ui.md.
package herdr

import "fmt"

// Pane is a herdr pane as far as px0 cares.
type Pane struct {
	ID    string // "w1:p2"
	TabID string // "w1:t1"
	CWD   string // the pane's working directory
}

// Process is a process in a pane's foreground.
type Process struct {
	Argv []string
}

// Client is what px0 needs from herdr.
type Client interface {
	// Panes lists every pane in the session.
	Panes() ([]Pane, error)
	// Processes lists the foreground processes of a pane.
	Processes(pane string) ([]Process, error)
	// Split opens a new pane to the right of from, half its width, in cwd,
	// and focuses it.
	Split(from, cwd string) (Pane, error)
	// Run types a command into a pane's shell and presses Enter.
	Run(pane, command string) error
	// SendText types text into a pane without pressing Enter.
	SendText(pane, text string) error
	// Focus moves focus from the pane from to the pane to. herdr moves focus
	// only by direction, so it fails when to is not next to from.
	Focus(from, to string) error
	// Notify shows a herdr notification.
	Notify(title, body string) error
}

// notNextTo is the error Focus returns when to is not next to from.
func notNextTo(from, to string) error {
	return fmt.Errorf("pane %s is not next to pane %s: herdr moves focus only between neighboring panes", to, from)
}

// Error is an error reported by herdr itself.
type Error struct {
	Code    string // for example "pane_not_found"
	Message string
}

// Error implements error.
func (e *Error) Error() string {
	if e.Message == "" {
		return "herdr: " + e.Code
	}
	return fmt.Sprintf("herdr: %s (%s)", e.Message, e.Code)
}

// Codes of herdr errors that px0 acts on.
const CodePaneNotFound = "pane_not_found"
