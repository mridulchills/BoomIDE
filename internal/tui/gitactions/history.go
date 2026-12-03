package gitactions

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

// commitsPanel lists the commits the branch is ahead of its upstream by and
// opens one of them as a file view.
type commitsPanel struct {
	f        *feature
	upstream string
	commits  []engine.Commit
	cursor   int
	offset   int
	page     int // visible rows, from the last View
}

// ID implements app.Panel.
func (*commitsPanel) ID() string { return "unpushed" }

// openUnpushed reads the unpushed commits and shows them.
func (f *feature) openUnpushed(h app.Host) tea.Cmd {
	notify(h, app.NoticeBusy, "Reading unpushed commits…")
	return async(quickTimeout, func(ctx context.Context) func(app.Host) tea.Cmd {
		u, err := f.git.Unpushed(ctx)
		return func(h app.Host) tea.Cmd {
			switch {
			case err != nil:
				notify(h, app.NoticeError, "Cannot read commits: "+err.Error())
			case u.Upstream == "":
				notify(h, app.NoticeInfo, "No upstream branch is configured, so nothing counts as unpushed")
			case len(u.Commits) == 0:
				notify(h, app.NoticeInfo, "No unpushed commits: the branch matches "+u.Upstream)
			default:
				p := f.commits
				p.upstream, p.commits, p.cursor, p.offset = u.Upstream, u.Commits, 0, 0
				notify(h, app.NoticeInfo, "")
				h.OpenPanel(p.ID())
			}
			return nil
		}
	})
}

// Update implements app.Panel.
func (p *commitsPanel) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch m := msg.(type) {
	case tea.MouseWheelMsg:
		switch m.Mouse().Button {
		case tea.MouseWheelUp:
			p.move(-1)
		case tea.MouseWheelDown:
			p.move(1)
		}
	case tea.KeyPressMsg:
		switch k := m.String(); k {
		case "esc", "q", "l":
			h.ClosePanel()
		case "j", "down":
			p.move(1)
		case "k", "up":
			p.move(-1)
		case "g", "home":
			p.move(-len(p.commits))
		case "G", "end":
			p.move(len(p.commits))
		case "pgdown", "ctrl+d":
			p.move(max(p.page-1, 1))
		case "pgup", "ctrl+u":
			p.move(-max(p.page-1, 1))
		case "enter", "right":
			if p.cursor < len(p.commits) {
				h.ClosePanel()
				return p.f.openCommitFiles(h, p.commits[p.cursor])
			}
		}
	}
	return nil
}

func (p *commitsPanel) move(d int) {
	if len(p.commits) == 0 {
		return
	}
	p.cursor = min(max(p.cursor+d, 0), len(p.commits)-1)
	if p.page > 0 {
		switch {
		case p.cursor < p.offset:
			p.offset = p.cursor
		case p.cursor >= p.offset+p.page:
			p.offset = p.cursor - p.page + 1
		}
	}
}

// View implements app.Panel.
func (p *commitsPanel) View(width, height int, th theme.Theme) []string {
	rows := max(height-3, 1)
	p.page = rows
	p.move(0)
	out := []string{theme.Paint(fmt.Sprintf("%d commits ahead of %s", len(p.commits), p.upstream), th.Lavender, nil, true), ""}
	for i := p.offset; i < len(p.commits) && i < p.offset+rows; i++ {
		c := p.commits[i]
		mark, fg := "  ", th.Text
		if i == p.cursor {
			mark, fg = "▸ ", th.Mauve
		}
		line := mark + theme.Paint(c.Short, th.Yellow, nil, false) + " " +
			theme.Paint(c.Subject, fg, nil, i == p.cursor) + theme.Paint("  "+c.Author+", "+c.Date, th.Overlay, nil, false)
		out = append(out, ansi.Truncate(line, width, "…"))
	}
	for len(out) < rows+2 {
		out = append(out, "")
	}
	return append(out, theme.Paint("⏎ open · j/k move · esc close", th.Overlay, nil, false))
}

// openCommitFiles lists a commit's files and shows them, each with the diff
// that commit made to it.
func (f *feature) openCommitFiles(h app.Host, c engine.Commit) tea.Cmd {
	notify(h, app.NoticeBusy, "Reading "+c.Short+"…")
	return async(quickTimeout, func(ctx context.Context) func(app.Host) tea.Cmd {
		files, err := f.git.CommitFiles(ctx, c.Hash)
		info, infoErr := f.git.CommitInfo(ctx, c.Hash)
		return func(h app.Host) tea.Cmd {
			wb, ok := workbench(h)
			switch {
			case !ok:
				return nil
			case err != nil:
				notify(h, app.NoticeError, "Cannot read "+c.Short+": "+err.Error())
				return nil
			case len(files) == 0:
				notify(h, app.NoticeInfo, c.Short+" changed no files")
				return nil
			}
			text := c.Short + " " + c.Author + ", " + c.Date
			if infoErr == nil {
				text = fmt.Sprintf("%s %s, %s · %d files +%d −%d", info.Short, info.Author, info.Date, info.Files, info.Insertions, info.Deletions)
			}
			wb.Notify(app.NoticeInfo, flatten(text))
			return wb.ShowFiles(app.FileView{
				Title: c.Short + " " + c.Subject,
				Files: changes(files),
				Diff: func(ctx context.Context, path string) (engine.FileDiff, error) {
					return f.git.CommitDiff(ctx, c.Hash, path)
				},
			})
		}
	})
}

// openBranch compares the current branch with the default branch.
func (f *feature) openBranch(h app.Host) tea.Cmd {
	notify(h, app.NoticeBusy, "Comparing with the default branch…")
	return async(quickTimeout, func(ctx context.Context) func(app.Host) tea.Cmd {
		b, err := f.git.Branch(ctx)
		return func(h app.Host) tea.Cmd {
			wb, ok := workbench(h)
			switch {
			case !ok:
				return nil
			case err != nil:
				notify(h, app.NoticeError, "Cannot compare branches: "+err.Error())
				return nil
			case !b.Available:
				notify(h, app.NoticeInfo, "Cannot compare branches: "+b.Reason)
				return nil
			case len(b.Files) == 0:
				notify(h, app.NoticeInfo, fmt.Sprintf("%s has no changes against %s", b.Name, b.Base))
				return nil
			}
			wb.Notify(app.NoticeInfo, flatten(fmt.Sprintf("%s vs %s (esc returns to your changes)", b.Name, b.Base)))
			return wb.ShowFiles(app.FileView{
				Title: fmt.Sprintf("%s vs %s", orDetached(b.Name), b.Base),
				Files: changes(b.Files),
				Diff: func(ctx context.Context, path string) (engine.FileDiff, error) {
					return f.git.BranchDiff(ctx, b, path)
				},
			})
		}
	})
}

func orDetached(name string) string {
	if name == "" || name == "HEAD" {
		return "HEAD"
	}
	return name
}

// changes converts a commit's files to the file list's entries.
func changes(files []engine.CommitFile) []engine.Change {
	out := make([]engine.Change, len(files))
	for i, f := range files {
		st := strings.ToUpper(f.Status)
		if st == "T" || st == "" {
			st = "M"
		}
		out[i] = engine.Change{Path: f.Path, Status: st}
	}
	return out
}
