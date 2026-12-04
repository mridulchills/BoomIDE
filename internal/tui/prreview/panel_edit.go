package prreview

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

type (
	draftMsg struct {
		seq int
		d   engine.PRDraft
		n   int // drafts now waiting
		err error
	}
	submitMsg struct {
		seq     int
		verdict string
		sent    int
		err     error
	}
)

// commentPanel is the box that takes the text of an inline comment on the
// selected lines. Saving keeps it as a draft until the review is submitted.
type commentPanel struct {
	r    *Reviewer
	seq  int
	sel  selection.Selection
	ed   editor
	busy bool
	err  string
}

func (*commentPanel) ID() string { return panelComment }

func (p *commentPanel) start(sel selection.Selection) {
	p.seq++
	p.sel, p.busy, p.err = sel, false, ""
	p.ed.Reset()
}

// anchor is where the comment hangs: GitHub takes one line, so a range
// comments on its last line.
func (p *commentPanel) anchor() (line int, old bool) {
	return p.sel.EndLine, p.sel.Side == selection.Old
}

func (p *commentPanel) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch m := msg.(type) {
	case draftMsg:
		if m.seq != p.seq {
			return nil
		}
		p.busy = false
		if m.err != nil {
			p.err = m.err.Error()
			return nil
		}
		h.ClosePanel()
		return func() tea.Msg {
			return app.NoticeMsg{Text: fmt.Sprintf("Draft saved on %s (%d waiting: A approve, X request changes)", p.sel.Ref(), m.n), Reload: true}
		}
	case tea.PasteMsg:
		if !p.busy {
			p.ed.Insert(m.Content)
		}
	case tea.KeyPressMsg:
		if p.busy {
			return nil
		}
		switch m.String() {
		case "esc":
			h.ClosePanel()
		case "enter":
			return p.save()
		default:
			p.ed.HandleKey(m)
		}
	}
	return nil
}

func (p *commentPanel) save() tea.Cmd {
	body := p.ed.Value()
	if trimmed(body) == "" {
		p.err = "write a comment first"
		return nil
	}
	a := p.r.active()
	if a == nil {
		p.err = notReviewing
		return nil
	}
	p.busy, p.err = true, ""
	seq, path := p.seq, p.sel.Path
	line, old := p.anchor()
	st := a.store
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), callLimit)
		defer cancel()
		d, err := st.addDraft(ctx, engine.PRDraft{Path: path, Line: line, Old: old, Body: trimmed(body)})
		_, n := st.counts()
		return draftMsg{seq, d, n, err}
	}
}

func (p *commentPanel) View(width, height int, th theme.Theme) []string {
	side := "new"
	if p.sel.Side == selection.Old {
		side = "old"
	}
	line, _ := p.anchor()
	lines := []string{
		theme.Paint("Comment on "+p.sel.Ref(), th.Lavender, nil, true),
		theme.Paint(fmt.Sprintf("Attaches to line %d (%s side). Kept as a draft until you submit the review.", line, side), th.Subtext, nil, false),
		"",
	}
	lines = append(lines, p.ed.View(width, th, false)...)
	if p.err != "" {
		lines = append(lines, "", theme.Paint(p.err, th.Red, nil, false))
	}
	hint := "enter save draft · ctrl+j newline · esc cancel"
	if p.busy {
		hint = "saving…"
	}
	return append(lines, "", theme.Paint(hint, th.Overlay, nil, false))
}

// verdictOrder is the order tab cycles review verdicts in.
var verdictOrder = []string{engine.VerdictApprove, engine.VerdictRequestChanges, engine.VerdictComment}

var verdictLabel = map[string]string{
	engine.VerdictApprove: "Approve", engine.VerdictRequestChanges: "Request changes", engine.VerdictComment: "Comment",
}

// submitPanel sends the review: every draft with a verdict and an optional
// summary.
type submitPanel struct {
	r       *Reviewer
	seq     int
	a       *active
	verdict string
	ed      editor
	busy    bool
	err     string
}

func (*submitPanel) ID() string { return panelSubmit }

func (p *submitPanel) start(a *active, verdict string) {
	p.seq++
	p.a, p.busy, p.err = a, false, ""
	p.ed.Reset()
	p.verdict = verdict
	if !a.info.WriteAccess {
		p.verdict = engine.VerdictComment // GitHub only lets writers approve or block
	}
}

// canVerdict reports whether the token's rights allow v.
func (p *submitPanel) canVerdict(v string) bool {
	return v == engine.VerdictComment || p.a.info.WriteAccess
}

func (p *submitPanel) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch m := msg.(type) {
	case submitMsg:
		if m.seq != p.seq {
			return nil
		}
		p.busy = false
		if m.err != nil {
			p.err = m.err.Error()
			return nil
		}
		h.ClosePanel()
		return func() tea.Msg {
			return app.NoticeMsg{Text: fmt.Sprintf("%s: PR #%d (%d comments sent)", verdictDone[m.verdict], p.a.info.Number, m.sent), Reload: true}
		}
	case tea.PasteMsg:
		if !p.busy {
			p.ed.Insert(m.Content)
		}
	case tea.KeyPressMsg:
		if p.busy {
			return nil
		}
		switch m.String() {
		case "esc":
			h.ClosePanel()
		case "tab":
			p.cycle()
		case "enter":
			return p.send()
		default:
			p.ed.HandleKey(m)
		}
	}
	return nil
}

var verdictDone = map[string]string{
	engine.VerdictApprove: "Approved", engine.VerdictRequestChanges: "Requested changes", engine.VerdictComment: "Review sent",
}

// cycle moves to the next verdict the token may use.
func (p *submitPanel) cycle() {
	for i, v := range verdictOrder {
		if v != p.verdict {
			continue
		}
		for j := 1; j <= len(verdictOrder); j++ {
			if next := verdictOrder[(i+j)%len(verdictOrder)]; p.canVerdict(next) {
				p.verdict = next
				return
			}
		}
	}
}

func (p *submitPanel) send() tea.Cmd {
	body := trimmed(p.ed.Value())
	_, drafts := p.a.store.counts()
	if p.verdict != engine.VerdictApprove && body == "" && drafts == 0 {
		p.err = "this verdict needs a summary or at least one draft comment"
		return nil
	}
	p.busy, p.err = true, ""
	seq, verdict, st := p.seq, p.verdict, p.a.store
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), callLimit)
		defer cancel()
		n, err := st.submit(ctx, verdict, body)
		return submitMsg{seq, verdict, n, err}
	}
}

func (p *submitPanel) View(width, height int, th theme.Theme) []string {
	_, drafts := p.a.store.counts()
	lines := []string{
		theme.Paint(fmt.Sprintf("Submit review of #%d %s", p.a.info.Number, p.a.info.Title), th.Lavender, nil, true),
		theme.Paint(fmt.Sprintf("%d draft comment(s) will be sent with it.", drafts), th.Subtext, nil, false),
		"",
	}
	row := "Verdict: "
	for _, v := range verdictOrder {
		label := verdictLabel[v]
		switch {
		case v == p.verdict:
			row += theme.Paint(" "+label+" ", th.Crust, th.Mauve, true) + " "
		case !p.canVerdict(v):
			row += theme.Paint(" "+label+" ", th.Surface2, nil, false) + " "
		default:
			row += theme.Paint(" "+label+" ", th.Subtext, nil, false) + " "
		}
	}
	lines = append(lines, row)
	if !p.a.info.WriteAccess {
		lines = append(lines, theme.Paint("No write access here: GitHub only allows comment reviews.", th.Yellow, nil, false))
	}
	lines = append(lines, "", theme.Paint("Summary (optional):", th.Subtext, nil, false))
	lines = append(lines, p.ed.View(width, th, false)...)
	if p.err != "" {
		lines = append(lines, "", theme.Paint(p.err, th.Red, nil, false))
	}
	hint := "enter submit · tab verdict · ctrl+j newline · esc cancel"
	if p.busy {
		hint = "submitting…"
	}
	return append(lines, "", theme.Paint(hint, th.Overlay, nil, false))
}
