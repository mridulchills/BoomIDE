package app

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/diffmodel"
	"px0/internal/tui/engine"
	"px0/internal/tui/filelist"
	"px0/internal/tui/keymap"
	"px0/internal/tui/theme"
)

// Workbench is the part of the running app that features which change things
// (staging, committing, browsing history) need beyond Host. It is a separate
// interface so Host stays small; the running *Model implements both, and an
// ActionFunc or Panel reaches it with a type assertion on its Host.
type Workbench interface {
	Host
	// Notify shows text in the footer. Info and error notices vanish at the
	// next key press; a busy notice stays until another replaces it.
	Notify(kind NoticeKind, text string)
	// DiffTarget describes where the diff cursor and selection sit.
	DiffTarget() (DiffTarget, bool)
	// ShowFiles replaces the file list with v's files and opens the first.
	ShowFiles(v FileView) tea.Cmd
	// ShowChanges returns to the working-tree changes; false when already there.
	ShowChanges() (tea.Cmd, bool)
	// Reload re-reads the change list, and with it the open diff.
	Reload() tea.Cmd
	// RefreshNow re-reads the branch graph, when it is shown, and the open
	// refreshable file view without waiting for the next timer tick.
	RefreshNow() tea.Cmd
}

// Callback is a message that runs on the app's own goroutine with the Host. An
// async command returns one to apply its result, since nothing but the app's
// update loop may touch its state:
//
//	return func() tea.Msg {
//		res, err := slow()
//		return app.Callback(func(h app.Host) tea.Cmd { ... })
//	}
type Callback func(h Host) tea.Cmd

// NoticeKind says how a footer notice looks and how long it stays.
type NoticeKind int

// The notice kinds.
const (
	NoticeInfo NoticeKind = iota
	NoticeError
	NoticeBusy
)

type notice struct {
	kind NoticeKind
	text string
}

// ViewGroup is the group every file of a FileView carries, so its keys cannot
// collide with the working-tree changes.
const ViewGroup engine.Group = 100

// FileView is a list of files shown in place of the working-tree changes, each
// with a diff the view itself knows how to read: one commit's files, or the
// current branch against its base branch.
type FileView struct {
	Title string
	Files []engine.Change // Group is overwritten with ViewGroup
	Diff  func(ctx context.Context, path string) (engine.FileDiff, error)
	// Rev names the state the view was read at (a head SHA, say). Refresh
	// replaces the view only when Rev or the files differ.
	Rev string
	// Refresh, when set, re-reads the view. The app calls it on a timer while
	// the view is open and keeps the cursor on the same file when it is still
	// listed. A failed refresh keeps the view shown.
	Refresh func(ctx context.Context) (FileView, error)
}

// DiffTarget is where the diff cursor is: the open diff, the hunk the cursor
// sits in, and, when lines are selected, which of that hunk's rows they cover.
type DiffTarget struct {
	Diff engine.FileDiff
	Hunk int          // index into Diff.Hunks, -1 when the cursor is on no hunk
	Rows map[int]bool // indexes into Diff.Hunks[Hunk].Rows; nil when nothing is selected
}

var _ Workbench = (*Model)(nil)

// buildItems is the file list for the current snapshot or file view.
func (m *Model) buildItems() []filelist.Item {
	if m.fv == nil {
		return filelist.Items(m.snap)
	}
	files := make([]engine.Change, len(m.fv.Files))
	for i, f := range m.fv.Files {
		f.Group = ViewGroup
		files[i] = f
	}
	items := filelist.Titled(m.fv.Title, ViewGroup, files)
	if n := len(m.snap.Changes); n > 0 {
		// The working tree is not listed while a commit or branch is open, so say
		// that it has changes rather than let them look absent until a commit.
		items[0].Note = fmt.Sprintf("%d uncommitted (esc)", n)
	}
	return items
}

// Notify implements Workbench. It numbers the notice so the removal timer of
// an earlier timed notice (NoticeMsg) cannot clear it.
func (m *Model) Notify(kind NoticeKind, text string) {
	m.notice = notice{kind, text}
	m.noticeSeq++
}

// noticeText draws the notice for the footer, cut to fit one row.
func (m *Model) noticeText() string {
	th := m.th
	text := m.notice.text
	if m.notice.kind == NoticeBusy {
		text = "⟳ " + text
	}
	text = ansi.Truncate(text, max(m.w-2, 0), "…") + " "
	switch m.notice.kind {
	case NoticeError:
		return theme.Paint(text, th.Red, th.Crust, false)
	case NoticeBusy:
		return theme.Paint(text, th.Yellow, th.Crust, true)
	}
	return theme.Paint(text, th.Green, th.Crust, false)
}

// ShowFiles implements Workbench.
func (m *Model) ShowFiles(v FileView) tea.Cmd {
	m.fv = &v
	return m.resetList()
}

// ShowChanges implements Workbench.
func (m *Model) ShowChanges() (tea.Cmd, bool) {
	if m.fv == nil {
		return nil, false
	}
	m.fv = nil
	return m.resetList(), true
}

// resetList starts the list over from the top for whatever it now shows.
func (m *Model) resetList() tea.Cmd {
	m.curKey, m.cur, m.cursor = nil, nil, -1
	m.fScroll, m.dScroll, m.dCursor = 0, 0, 0
	m.clearSelection()
	m.focus = keymap.Files
	return m.applySnapshot(m.snap)
}

// Reload implements Workbench.
func (m *Model) Reload() tea.Cmd { return m.loadChanges() }

// DiffTarget implements Workbench.
func (m *Model) DiffTarget() (DiffTarget, bool) {
	if m.cur == nil || m.cur.model == nil || m.cur.err != nil {
		return DiffTarget{}, false
	}
	t := DiffTarget{Diff: m.cur.raw, Hunk: diffmodel.HunkAt(m.cur.model, m.effUni, m.dCursor)}
	if m.selActive {
		lo, hi := min(m.selAnchor, m.selHead), max(m.selAnchor, m.selHead)
		t.Hunk, t.Rows = diffmodel.Pick(m.cur.raw, m.cur.model, m.effUni, lo, hi)
	}
	return t, true
}
