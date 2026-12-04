package prreview

import (
	"context"
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

type (
	// textMsg carries the code a comment is about, read for the hand-off.
	textMsg struct {
		seq  int
		item entry
		text string
	}
	deletedMsg struct {
		seq int
		err error
	}
)

// entry is one row of the comment list: a posted comment or a draft.
type entry struct {
	draft bool
	id    int64
	path  string
	line  int
	old   bool
	// outdated: line is not counted in the checkout's commit but in commit
	// (when the forge says which), where the comment was written.
	outdated bool
	commit   string
	who      string
	body     string
}

// ref names where the comment is: path:line, or just the path for a comment on
// the whole file, and "(outdated)" for one whose line is not in this checkout.
func (e entry) ref() string {
	switch {
	case e.line <= 0:
		return e.path + " (file)"
	case e.outdated:
		return fmt.Sprintf("%s:%d (outdated)", e.path, e.line)
	}
	return fmt.Sprintf("%s:%d", e.path, e.line)
}

// current reports whether the comment points at a line of the current diff.
func (e entry) current() bool { return e.line > 0 && !e.outdated }

// commentsPanel lists the pull request's review comments and drafts. d deletes
// a draft; Enter or f hands the highlighted comment and its code location to
// the agent.
type commentsPanel struct {
	r      *Reviewer
	seq    int
	a      *active
	items  []entry
	cursor int
	scroll int
	busy   bool
	err    string
}

func (*commentsPanel) ID() string { return panelComments }

// start fills the list and puts the cursor on the comment nearest what the
// reviewer is looking at: one on the selected lines, else the first in the open
// file, else the first.
func (p *commentsPanel) start(a *active, path string, sel selection.Selection) {
	p.seq++
	p.a, p.busy, p.err = a, false, ""
	posted, drafts := a.store.all()
	p.items = p.items[:0]
	for _, c := range posted {
		p.items = append(p.items, entry{id: c.ID, path: c.Path, line: c.Line, old: c.Old, outdated: c.Outdated, commit: c.Commit, who: "@" + c.Author, body: c.Body})
	}
	for _, d := range drafts {
		p.items = append(p.items, entry{draft: true, id: d.ID, path: d.Path, line: d.Line, old: d.Old, who: "draft", body: d.Body})
	}
	sort.SliceStable(p.items, func(i, j int) bool {
		if p.items[i].path != p.items[j].path {
			return p.items[i].path < p.items[j].path
		}
		return p.items[i].line < p.items[j].line
	})
	p.cursor, p.scroll = 0, 0
	inFile := false
	for i, e := range p.items {
		if e.path == path && !inFile {
			p.cursor, inFile = i, true
		}
		if !sel.Empty() && e.current() && e.path == sel.Path && e.line >= sel.StartLine && e.line <= sel.EndLine {
			p.cursor = i
			break
		}
	}
}

func (p *commentsPanel) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch m := msg.(type) {
	case textMsg:
		if m.seq != p.seq {
			return nil
		}
		return p.handOff(m, h)
	case deletedMsg:
		if m.seq != p.seq {
			return nil
		}
		p.busy = false
		if m.err != nil {
			p.err = m.err.Error()
			return nil
		}
		p.refill()
		return func() tea.Msg { return app.NoticeMsg{Text: "Draft deleted", Reload: true} }
	case tea.KeyPressMsg:
		return p.key(m, h)
	}
	return nil
}

// refill rebuilds the rows after a draft went away, keeping the cursor in range.
func (p *commentsPanel) refill() {
	cur := p.cursor
	p.start(p.a, "", selection.Selection{})
	p.cursor = min(cur, max(len(p.items)-1, 0))
}

func (p *commentsPanel) key(k tea.KeyPressMsg, h app.Host) tea.Cmd {
	if p.busy {
		return nil
	}
	switch act := p.r.overlayKey(k.String()); act {
	case keymap.OverlayClose:
		h.ClosePanel()
		return nil
	case keymap.OverlayDown:
		p.cursor = min(p.cursor+1, max(len(p.items)-1, 0))
		return nil
	case keymap.OverlayUp:
		p.cursor = max(p.cursor-1, 0)
		return nil
	}
	if p.cursor >= len(p.items) {
		return nil
	}
	it := p.items[p.cursor]
	switch k.String() {
	case "enter", "f":
		if it.draft {
			p.err = "a draft is not on GitHub yet: submit the review first, or press d to delete it"
			return nil
		}
		return p.readText(it)
	case "d":
		if !it.draft {
			p.err = "only your own drafts can be deleted here"
			return nil
		}
		return p.deleteDraft(it)
	}
	return nil
}

// readText fetches the commented line's code, then hands off in Update (on the
// update goroutine, where the host may be used).
func (p *commentsPanel) readText(it entry) tea.Cmd {
	p.busy, p.err = true, ""
	seq, cl := p.seq, p.a.sess.Client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), callLimit)
		defer cancel()
		return textMsg{seq, it, lineText(ctx, cl, it)}
	}
}

// lineText reads the text of the line a comment is on from the pull request's
// diff. It is best effort: "" when the line is not in the diff.
func lineText(ctx context.Context, cl engine.Client, it entry) string {
	if !it.current() {
		return ""
	}
	snap, err := cl.Changes(ctx)
	if err != nil {
		return ""
	}
	for _, c := range snap.Changes {
		if c.Path != it.path {
			continue
		}
		fd, err := cl.Diff(ctx, c.Path, c.Group)
		if err != nil {
			return ""
		}
		for _, hk := range fd.Hunks {
			for _, r := range hk.Rows {
				switch {
				case it.old && r.Kind != engine.Add && r.OldLine == it.line:
					return r.Text
				case !it.old && r.Kind != engine.Del && r.NewLine == it.line:
					return r.Text
				}
			}
		}
		return ""
	}
	return ""
}

// handOff builds the selection for the comment's file and line and gives it,
// with the comment, to the agent through the host's SendToAgent.
func (p *commentsPanel) handOff(m textMsg, h app.Host) tea.Cmd {
	p.busy = false
	side := selection.New
	if m.item.old {
		side = selection.Old
	}
	sel := selection.Selection{Path: m.item.path, Side: side, StartLine: m.item.line, EndLine: m.item.line, Text: m.text}
	switch {
	case m.item.line <= 0:
		sel = selection.Selection{Path: m.item.path, FileOnly: true, Note: "comment on the whole file"}
	case m.item.outdated:
		// The code at this line number is not what the reviewer saw, so no
		// code is sent: only where the comment was written.
		from := "another commit"
		if c := shortSHA(m.item.commit); c != "" {
			from = "commit " + c
		}
		sel.Text = ""
		sel.Note = "outdated comment: the line number is in " + from + ", not in the PR checkout, whose code there differs"
	}
	if err := h.SendToAgent(sel, m.item.who+": "+m.item.body); err != nil {
		p.err = "agent: " + err.Error()
		return nil
	}
	h.ClosePanel()
	ref := m.item.ref()
	return func() tea.Msg { return app.NoticeMsg{Text: "Sent " + ref + " to the agent"} }
}

func (p *commentsPanel) deleteDraft(it entry) tea.Cmd {
	p.busy, p.err = true, ""
	seq, st := p.seq, p.a.store
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), callLimit)
		defer cancel()
		return deletedMsg{seq, st.deleteDraft(ctx, it.id)}
	}
}

func (p *commentsPanel) View(width, height int, th theme.Theme) []string {
	lines := []string{theme.Paint(fmt.Sprintf("Review comments on #%d", p.a.info.Number), th.Lavender, nil, true), ""}
	if len(p.items) == 0 {
		lines = append(lines, theme.Paint("No review comments yet.", th.Subtext, nil, false))
	}
	room := max(height-len(lines)-4, 1)
	if p.cursor < p.scroll {
		p.scroll = p.cursor
	} else if p.cursor >= p.scroll+room {
		p.scroll = p.cursor - room + 1
	}
	for i := p.scroll; i < min(p.scroll+room, len(p.items)); i++ {
		e := p.items[i]
		fg := th.Yellow
		if e.draft {
			fg = th.Teal
		}
		text := fmt.Sprintf("%-28s %-10s %s", ansi.Truncate(e.ref(), 28, "…"), ansi.Truncate(e.who, 10, "…"), firstLine(e.body))
		text = ansi.Truncate(text, width-1, "…")
		if i == p.cursor {
			text = "▌" + text
			lines = append(lines, theme.Paint(text+strings.Repeat(" ", max(width-ansi.StringWidth(text), 0)), th.Text, th.CursorBg, true))
		} else {
			lines = append(lines, theme.Paint(" "+text, fg, nil, false))
		}
	}
	if p.err != "" {
		lines = append(lines, "", theme.Paint(ansi.Truncate(p.err, width, "…"), th.Red, nil, false))
	}
	hint := "j/k move · f/enter send to agent · d delete draft · esc close"
	if p.busy {
		hint = "working…"
	}
	return append(lines, "", theme.Paint(hint, th.Overlay, nil, false))
}

// messagePanel shows a short text the reviewer must read in full: why a
// write is refused, and the step that fixes it.
type messagePanel struct {
	title, text string
}

func (p *messagePanel) set(title, text string) { p.title, p.text = title, text }

func (*messagePanel) ID() string { return panelMessage }

func (p *messagePanel) Update(msg tea.Msg, h app.Host) tea.Cmd {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "esc", "enter", "q":
			h.ClosePanel()
		}
	}
	return nil
}

func (p *messagePanel) View(width, height int, th theme.Theme) []string {
	lines := []string{theme.Paint(p.title, th.Lavender, nil, true), ""}
	lines = append(lines, strings.Split(ansi.Wrap(p.text, max(width, 10), ""), "\n")...)
	return append(lines, "", theme.Paint("esc close", th.Overlay, nil, false))
}

func trimmed(s string) string { return strings.TrimSpace(s) }
