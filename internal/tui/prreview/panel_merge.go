package prreview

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

type (
	statusMsg struct {
		seq int
		st  engine.PRMergeStatus
		err error
	}
	mergedMsg struct {
		seq int
		err error
	}
)

// Merge states the forge reports that still allow a merge.
const (
	stateClean    = "clean"
	stateUnstable = "unstable"
)

// mergePanel shows whether the pull request can merge and the message the
// merge will use, asks for confirmation, then merges.
type mergePanel struct {
	r       *Reviewer
	seq     int
	a       *active
	loading bool
	busy    bool
	confirm bool
	err     string
	st      engine.PRMergeStatus
	method  int
}

func (*mergePanel) ID() string { return panelMerge }

// start loads the live merge status. The caller opens the panel.
func (p *mergePanel) start(a *active) tea.Cmd {
	p.seq++
	seq := p.seq
	p.a, p.loading, p.busy, p.confirm, p.err, p.st, p.method = a, true, false, false, "", engine.PRMergeStatus{}, 0
	api := a.sess.API
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), callLimit)
		defer cancel()
		st, err := api.MergeStatus(ctx)
		return statusMsg{seq, st, err}
	}
}

// refusal says why the pull request cannot be merged now, or "" when it can.
// It is checked here as well as by the forge so the reason is clear and
// nothing is sent that would only be refused.
func (p *mergePanel) refusal() string {
	st := p.st
	switch {
	case st.State == "merged":
		return "This pull request is already merged."
	case st.State == "closed":
		return "This pull request is closed."
	case st.State == "draft":
		return "This pull request is still a draft. Mark it ready for review on GitHub first."
	case st.State == "conflicts":
		return "GitHub reports merge conflicts with " + orBase(st.Base) + ". Resolve them first."
	case st.State == "behind":
		return "The branch is behind " + orBase(st.Base) + " and the repository requires it up to date."
	case st.State == "unknown":
		return "GitHub is still working out whether this can merge. Close this and press M again in a few seconds."
	case st.State == "blocked":
		reason := st.Reason
		if reason == "" {
			reason = "required reviews or checks are missing"
		}
		return "GitHub reports the pull request not mergeable: " + reason + "."
	case st.State != stateClean && st.State != stateUnstable:
		return fmt.Sprintf("GitHub reports the pull request not mergeable (state %q).", st.State)
	case st.Stale:
		return "The pull request has new commits since it was opened here. Open it again (R) and review them first."
	case st.Rewritten:
		return "This checkout was rebased but not pushed, so GitHub would merge the old commits."
	case st.InProgress != "":
		return "A " + st.InProgress + " is in progress in the checkout. Finish or abort it first."
	case !st.CanMerge:
		return "Your token cannot merge here (it needs push access to the repository)."
	case len(st.Methods) == 0:
		return "The repository allows no merge method."
	}
	return ""
}

func orBase(b string) string {
	if b == "" {
		return "the base branch"
	}
	return b
}

func (p *mergePanel) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch m := msg.(type) {
	case statusMsg:
		if m.seq != p.seq {
			return nil
		}
		p.loading = false
		if m.err != nil {
			p.err = m.err.Error()
			return nil
		}
		p.st = m.st
	case mergedMsg:
		if m.seq != p.seq {
			return nil
		}
		p.busy, p.confirm = false, false
		if m.err != nil {
			p.err = m.err.Error()
			return nil
		}
		h.ClosePanel()
		method := p.methodName()
		return func() tea.Msg {
			return app.NoticeMsg{Text: fmt.Sprintf("Merged PR #%d (%s)", p.a.info.Number, method), Reload: true}
		}
	case tea.KeyPressMsg:
		return p.key(m.String(), h)
	}
	return nil
}

func (p *mergePanel) methodName() string {
	if len(p.st.Methods) == 0 {
		return ""
	}
	return p.st.Methods[p.method%len(p.st.Methods)]
}

func (p *mergePanel) key(k string, h app.Host) tea.Cmd {
	if p.busy {
		return nil
	}
	if p.confirm {
		if k == "y" {
			return p.merge()
		}
		p.confirm = false
		return nil
	}
	switch k {
	case "esc", "q":
		h.ClosePanel()
	case "tab":
		if n := len(p.st.Methods); n > 0 {
			p.method = (p.method + 1) % n
		}
	case "enter":
		if !p.loading && p.err == "" && p.refusal() == "" {
			p.confirm = true
		}
	}
	return nil
}

func (p *mergePanel) merge() tea.Cmd {
	p.busy, p.err = true, ""
	seq, method := p.seq, p.methodName()
	msg := p.st.Defaults[method]
	api := p.a.sess.API
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*callLimit)
		defer cancel()
		return mergedMsg{seq, api.Merge(ctx, method, msg)}
	}
}

func (p *mergePanel) View(width, height int, th theme.Theme) []string {
	lines := []string{theme.Paint(fmt.Sprintf("Merge #%d %s", p.a.info.Number, p.a.info.Title), th.Lavender, nil, true)}
	if p.loading {
		return append(lines, "", theme.Paint("Asking GitHub…", th.Subtext, nil, false))
	}
	if p.err != "" {
		lines = append(lines, "")
		lines = append(lines, wrapStyled(p.err, width, th.Red)...)
		return append(lines, "", theme.Paint("esc close", th.Overlay, nil, false))
	}
	lines = append(lines, theme.Paint(fmt.Sprintf("%s → %s   state: %s", p.a.info.Head, orBase(p.st.Base), p.st.State), th.Subtext, nil, false))
	if why := p.refusal(); why != "" {
		lines = append(lines, "")
		lines = append(lines, wrapStyled("Cannot merge. "+why, width, th.Red)...)
		return append(lines, "", theme.Paint("esc close", th.Overlay, nil, false))
	}
	if p.st.State == stateUnstable {
		lines = append(lines, theme.Paint("Some non-required checks are failing.", th.Yellow, nil, false))
	}
	row := "Method: "
	for i, m := range p.st.Methods {
		if i == p.method%len(p.st.Methods) {
			row += theme.Paint(" "+m+" ", th.Crust, th.Mauve, true) + " "
		} else {
			row += theme.Paint(" "+m+" ", th.Subtext, nil, false) + " "
		}
	}
	lines = append(lines, "", row)
	if msg, ok := p.st.Defaults[p.methodName()]; ok && (msg.Title != "" || msg.Message != "") {
		lines = append(lines, "", theme.Paint("Commit message:", th.Subtext, nil, false), theme.Paint(ansi.Truncate(msg.Title, width, "…"), th.Text, nil, true))
		lines = append(lines, strings.Split(ansi.Wrap(msg.Message, max(width, 10), ""), "\n")...)
	}
	hint := "enter merge… · tab method · esc cancel"
	switch {
	case p.busy:
		hint = "merging…"
	case p.confirm:
		lines = append(lines, "", theme.Paint(fmt.Sprintf("Merge #%d into %s with %s? This cannot be undone.", p.a.info.Number, orBase(p.st.Base), p.methodName()), th.Yellow, nil, true))
		hint = "y merge · any other key back"
	}
	return append(lines, "", theme.Paint(hint, th.Overlay, nil, false))
}
