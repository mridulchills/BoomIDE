// Package tui is the entry point of px0's terminal UI: it wires an engine
// client to the app model and runs it in the terminal.
//
// The package, and everything under it, depends only on the engine.Client
// interface; the command that hosts the engine lives next to main.
package tui

import (
	"fmt"
	"io"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
)

// Options configure Run beyond the app's own Config.
type Options struct {
	App app.Config
	// In and Out replace the terminal, for tests. Nil uses stdin and stdout.
	In  io.Reader
	Out io.Writer
	// Size fixes the initial window size, for tests with no terminal.
	Width, Height int
}

// Run shows the UI until the reviewer quits.
func Run(o Options) error {
	if o.App.Engine == nil {
		return fmt.Errorf("tui: no engine client")
	}
	model := app.New(o.App)
	defer model.Close()

	// Motion with no button held is only reported on screens that follow the
	// pointer; the filter drops the reports that would change nothing.
	opts := []tea.ProgramOption{tea.WithFilter(app.MotionFilter)}
	if o.In != nil {
		opts = append(opts, tea.WithInput(o.In))
	}
	if o.Out != nil {
		opts = append(opts, tea.WithOutput(o.Out))
	}
	if o.Width > 0 && o.Height > 0 {
		opts = append(opts, tea.WithWindowSize(o.Width, o.Height))
	}
	_, err := tea.NewProgram(model, opts...).Run()
	return err
}
