package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

// Host is what panels and actions may ask of the running app. It is the whole
// extension surface: features added later (file finder, search, staging,
// agent hand-off) are built from a Panel, an ActionFunc and a keymap.Binding,
// never by editing the core views.
type Host interface {
	// Selection is the current diff selection (empty when none).
	Selection() selection.Selection
	// Current is the changed file whose diff is open.
	Current() (engine.Change, bool)
	// Snapshot is the latest change list.
	Snapshot() engine.Snapshot
	// OpenPanel shows the registered panel with the given id, if any.
	OpenPanel(id string)
	// ClosePanel dismisses the open panel.
	ClosePanel()
	// SendSelection hands the current selection to the configured Sink with
	// no comment.
	SendSelection() error
	// SendToAgent hands sel and the reviewer's comment to the configured
	// Sink. The selection is passed in so a panel can send what was selected
	// when it opened, even if the diff has refreshed since.
	SendToAgent(sel selection.Selection, comment string) error
}

// ActionFunc runs a named action. Bind it to keys with keymap.Binding.
type ActionFunc func(h Host) tea.Cmd

// Panel is a modal view drawn over the main screen while open. Bind the
// action "panel:<ID>" to a key to open it; it receives every message until it
// calls Host.ClosePanel. The built-in help overlay is a Panel.
type Panel interface {
	ID() string
	// Update handles a message (key presses included) while the panel is open.
	Update(msg tea.Msg, h Host) tea.Cmd
	// View renders the panel's body for the given interior size.
	View(width, height int, th theme.Theme) []string
}

// Config configures the app.
type Config struct {
	Engine  engine.Client
	Keys    *keymap.Map                  // nil uses keymap.Default
	Theme   *theme.Theme                 // nil uses theme.Mocha
	Sink    selection.Sink               // nil uses selection.Noop
	Panels  []Panel                      // extra panels, opened with "panel:<id>"
	Actions map[keymap.Action]ActionFunc // extra actions, or overrides of built-ins
	// PollInterval is how often the open file's diff is re-read, since the
	// engine's change stream only fires when the file list changes. Zero uses
	// the default; negative disables polling.
	PollInterval time.Duration
	// Graph, when set, shows the branch graph panel in the lower half of the
	// file list pane. It follows the engine (local workspace or pull request).
	Graph engine.CommitSource
	// RefreshInterval is how often the graph and a refreshable file view are
	// re-read. Zero uses the default; negative disables the timer, leaving
	// the reads that follow changes on the engine's change stream.
	RefreshInterval time.Duration
	// OpenCommit opens a commit chosen in the graph: its files and diffs in
	// the file list. The git feature installs it.
	OpenCommit func(h Host, c engine.Commit) tea.Cmd
	// GoToDef opens the definition of a word the reviewer alt+clicked,
	// ctrl+clicked or asked for with gd in the diff. Nil turns the gestures
	// off. The navigation feature installs it.
	GoToDef DefFunc
}
