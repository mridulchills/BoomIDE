// Package gitactions adds git to the terminal UI: stage and unstage files,
// hunks and selected lines, commit with an AI-written message, push and pull,
// browse the commits that are not pushed yet, and review the current branch
// against its base branch.
//
// It is built entirely from the app's extension points. Install registers the
// keys, actions and panels on an app.Config; nothing in the core views knows
// about git. Everything it does to the repository goes through engine.Git.
package gitactions

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
)

// The actions Install registers.
const (
	StageFile   keymap.Action = "git.stage-file"
	UnstageFile keymap.Action = "git.unstage-file"
	StageHunk   keymap.Action = "git.stage-hunk"
	UnstageHunk keymap.Action = "git.unstage-hunk"
	Commit      keymap.Action = "git.commit"
	Push        keymap.Action = "git.push"
	Pull        keymap.Action = "git.pull"
	Fetch       keymap.Action = "git.fetch"
	Unpushed    keymap.Action = "git.unpushed"
	Branch      keymap.Action = "git.branch"
	Back        keymap.Action = "git.back"
	ChooseBase  keymap.Action = "git.base"
)

// Timeouts for the engine calls. A push or pull talks to the network, so it
// gets the longest; writing a message waits on a coding agent.
const (
	quickTimeout   = 30 * time.Second
	networkTimeout = 5 * time.Minute
	suggestTimeout = 3 * time.Minute
)

// feature is the state the git actions share. It is only touched from the
// app's update loop, so it needs no lock.
type feature struct {
	git     engine.Git
	syncing bool // a push or pull is in flight
	commit  *commitPanel
	commits *commitsPanel
	bases   *basePanel
	// src reads the branch graph's commits. It follows the engine, so in a pull
	// review it reads the pull request's checkout; git acts on the local one.
	src engine.CommitSource
}

// Install adds the git keys, actions and panels to cfg. A nil cfg.Keys is
// replaced with keymap.Default() first; existing Actions and Panels are kept.
func Install(cfg *app.Config, g engine.Git) {
	f := &feature{git: g}
	f.commit = &commitPanel{f: f}
	f.commits = &commitsPanel{f: f}
	f.bases = &basePanel{f: f}
	f.src = cfg.Graph
	if f.src == nil {
		f.src, _ = g.(engine.CommitSource)
	}
	cfg.OpenCommit = f.openGraphCommit

	if cfg.Keys == nil {
		cfg.Keys = keymap.Default()
	}
	for _, b := range []keymap.Binding{
		{Keys: []string{"s"}, Action: StageFile, Context: keymap.Files, Help: "stage the file"},
		{Keys: []string{"u"}, Action: UnstageFile, Context: keymap.Files, Help: "unstage the file"},
		{Keys: []string{"esc"}, Action: Back, Context: keymap.Files, Help: "back to your changes (from a commit or branch view)"},
		{Keys: []string{"L"}, Action: Unpushed, Context: keymap.Files, Help: "review unpushed commits"},
		{Keys: []string{"s"}, Action: StageHunk, Context: keymap.Diff, Help: "stage the hunk, or the selected lines"},
		{Keys: []string{"u"}, Action: UnstageHunk, Context: keymap.Diff, Help: "unstage the hunk, or the selected lines"},
		{Keys: []string{"c", "cmd+enter"}, Action: Commit, Context: keymap.Global, Help: "commit staged changes"},
		{Keys: []string{"P"}, Action: Push, Context: keymap.Global, Help: "push the branch"},
		{Keys: []string{"U"}, Action: Pull, Context: keymap.Global, Help: "pull (fast-forward only)"},
		{Keys: []string{"F"}, Action: Fetch, Context: keymap.Graph, Help: "fetch the base's remote, so the base lane shows its new commits"},
		{Keys: []string{"b"}, Action: ChooseBase, Context: keymap.Global, Help: "choose the base branch the graph and B compare with"},
		{Keys: []string{"B"}, Action: Branch, Context: keymap.Global, Help: "review this branch against its base branch"},
	} {
		cfg.Keys.Register(b)
	}

	actions := map[keymap.Action]app.ActionFunc{
		StageFile:   f.stageFile,
		UnstageFile: f.unstageFile,
		StageHunk:   f.stageHunk,
		UnstageHunk: f.unstageHunk,
		Commit:      f.openCommit,
		Push:        f.push,
		Pull:        f.pull,
		Fetch:       f.fetch,
		Unpushed:    f.openUnpushed,
		Branch:      f.openBranch,
		Back:        f.back,
		ChooseBase:  f.openBases,
	}
	if cfg.Actions == nil {
		cfg.Actions = map[keymap.Action]app.ActionFunc{}
	}
	for a, fn := range actions {
		cfg.Actions[a] = fn
	}
	cfg.Panels = append(cfg.Panels, f.commit, f.commits, f.bases)
}

// workbench returns the app's Workbench, which every real Host is.
func workbench(h app.Host) (app.Workbench, bool) {
	wb, ok := h.(app.Workbench)
	return wb, ok
}

func notify(h app.Host, kind app.NoticeKind, text string) {
	if wb, ok := workbench(h); ok {
		wb.Notify(kind, flatten(text))
	}
}

// flatten makes engine and git output, which can span lines, fit the footer.
func flatten(s string) string { return strings.Join(strings.Fields(s), " ") }

// async runs work off the UI goroutine under a timeout. work does the slow
// call and returns what to apply, which runs back on the app's goroutine.
// A panic in work shows in the footer instead of crashing the UI.
func async(timeout time.Duration, work func(ctx context.Context) func(h app.Host) tea.Cmd) tea.Cmd {
	return func() (msg tea.Msg) {
		defer func() {
			if r := recover(); r != nil {
				msg = app.Callback(func(h app.Host) tea.Cmd {
					notify(h, app.NoticeError, fmt.Sprint("internal error: ", r))
					return nil
				})
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		return app.Callback(work(ctx))
	}
}

// back leaves a commit or branch view for the working-tree changes.
func (f *feature) back(h app.Host) tea.Cmd {
	wb, ok := workbench(h)
	if !ok {
		return nil
	}
	cmd, was := wb.ShowChanges()
	if !was {
		return nil
	}
	return cmd
}
