package gitactions

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/hunkpatch"
)

const leaveViewHint = "esc returns to your changes"

// target is the file an action applies to.
func (f *feature) target(h app.Host) (wb app.Workbench, c engine.Change, ok bool) {
	wb, isWB := workbench(h)
	if !isWB {
		return nil, engine.Change{}, false
	}
	c, ok = h.Current()
	if !ok {
		notify(h, app.NoticeInfo, "No change is open (to stage, "+leaveViewHint+")")
	}
	return wb, c, ok
}

// stageFile stages the open file: whatever is not in the index yet.
func (f *feature) stageFile(h app.Host) tea.Cmd {
	_, c, ok := f.target(h)
	if !ok {
		return nil
	}
	if c.Group == engine.Staged {
		notify(h, app.NoticeInfo, c.Path+" is already staged (u unstages it)")
		return nil
	}
	return f.fileOp(h, "Staged "+c.Path, func(ctx context.Context) error { return f.git.Stage(ctx, c.Path) })
}

// unstageFile takes the open file out of the index.
func (f *feature) unstageFile(h app.Host) tea.Cmd {
	_, c, ok := f.target(h)
	if !ok {
		return nil
	}
	if c.Group != engine.Staged {
		notify(h, app.NoticeInfo, c.Path+" is not staged")
		return nil
	}
	return f.fileOp(h, "Unstaged "+c.Path, func(ctx context.Context) error { return f.git.Unstage(ctx, c.Path) })
}

// stageHunk stages the hunk under the cursor, or only the selected lines.
func (f *feature) stageHunk(h app.Host) tea.Cmd {
	return f.hunkOp(h, engine.HunkStage)
}

// unstageHunk is stageHunk's inverse, for the Staged group.
func (f *feature) unstageHunk(h app.Host) tea.Cmd {
	return f.hunkOp(h, engine.HunkUnstage)
}

func (f *feature) hunkOp(h app.Host, action engine.HunkAction) tea.Cmd {
	wb, c, ok := f.target(h)
	if !ok {
		return nil
	}
	verb, done := "stage", "Staged"
	if action == engine.HunkUnstage {
		verb, done = "unstage", "Unstaged"
	}
	switch {
	case c.Group == engine.Untracked && action == engine.HunkStage:
		// A new file has no index entry to patch: it goes in whole.
		return f.fileOp(h, "Staged new file "+c.Path, func(ctx context.Context) error { return f.git.Stage(ctx, c.Path) })
	case c.Group == engine.Staged && action == engine.HunkStage:
		notify(h, app.NoticeInfo, "These changes are already staged (u unstages them)")
		return nil
	case c.Group != engine.Staged && action == engine.HunkUnstage:
		notify(h, app.NoticeInfo, "These changes are not staged")
		return nil
	}
	t, ok := wb.DiffTarget()
	if !ok || t.Hunk < 0 || t.Hunk >= len(t.Diff.Hunks) {
		notify(h, app.NoticeInfo, "Move the cursor onto a hunk to "+verb+" it")
		return nil
	}
	patch, any := hunkpatch.Build(t.Diff.Hunks[t.Hunk], t.Rows, action)
	if !any {
		notify(h, app.NoticeInfo, "The selection has no changed lines to "+verb+" (V selects lines)")
		return nil
	}
	what := fmt.Sprintf("%s hunk %d of %d in %s", done, t.Hunk+1, len(t.Diff.Hunks), c.Path)
	if t.Rows != nil {
		what = fmt.Sprintf("%s %d changed line(s) in %s", done, len(t.Rows), c.Path)
	}
	return f.fileOp(h, what, func(ctx context.Context) error {
		return f.git.ApplyHunk(ctx, c.Path, patch, action)
	})
}

// fileOp runs a staging call and then refreshes the change list; success or
// the engine's error shows in the footer.
func (f *feature) fileOp(h app.Host, success string, call func(ctx context.Context) error) tea.Cmd {
	notify(h, app.NoticeBusy, "Working…")
	return async(quickTimeout, func(ctx context.Context) func(app.Host) tea.Cmd {
		err := call(ctx)
		return func(h app.Host) tea.Cmd {
			if err != nil {
				notify(h, app.NoticeError, err.Error())
			} else {
				notify(h, app.NoticeInfo, success)
			}
			return reload(h) // an error may still have changed the index
		}
	})
}
