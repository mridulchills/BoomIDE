package gitactions

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/textedit"
	"px0/internal/tui/theme"
)

// commitPanel is the modal where a commit message is written. It opens
// prefilled with a message a coding agent wrote for the staged changes; the
// reviewer may edit it, and an empty message is refused.
type commitPanel struct {
	f *feature

	ed      *textedit.Editor
	staged  int
	gen     int  // numbers openings, so a late answer for an old one is dropped
	loading bool // the agent is still writing
	saving  bool // the commit call is in flight
	err     string
	cancel  context.CancelFunc
}

// ID implements app.Panel.
func (*commitPanel) ID() string { return "commit" }

// openCommit starts a commit: it refuses when nothing is staged, otherwise
// shows the panel and asks the agent for a message.
func (f *feature) openCommit(h app.Host) tea.Cmd {
	n := h.Snapshot().Count(engine.Staged)
	if n == 0 {
		notify(h, app.NoticeInfo, "Nothing staged to commit (s stages the file or hunk)")
		return nil
	}
	p := f.commit
	if p.cancel != nil {
		p.cancel()
	}
	p.gen++
	gen := p.gen
	p.ed, p.staged = textedit.New(""), n
	p.loading, p.saving, p.err = true, false, ""
	ctx, cancel := context.WithTimeout(context.Background(), suggestTimeout)
	p.cancel = cancel
	h.OpenPanel(p.ID())
	return func() (msg tea.Msg) {
		defer func() {
			if r := recover(); r != nil {
				msg = p.suggested(gen, "", fmt.Errorf("internal error: %v", r))
			}
		}()
		text, err := f.git.SuggestMessage(ctx)
		return p.suggested(gen, text, err)
	}
}

// suggested applies the agent's answer, unless the panel moved on or the
// reviewer already typed something of their own.
func (p *commitPanel) suggested(gen int, text string, err error) tea.Msg {
	return app.Callback(func(app.Host) tea.Cmd {
		if gen != p.gen || !p.loading {
			return nil
		}
		p.loading = false
		switch {
		case err != nil:
			p.err = "AI message unavailable: " + flatten(err.Error()) + ". Write one yourself."
		case p.ed.Empty():
			p.ed.SetText(text)
		}
		return nil
	})
}

// Update implements app.Panel.
func (p *commitPanel) Update(msg tea.Msg, h app.Host) tea.Cmd {
	if p.ed == nil {
		h.ClosePanel()
		return nil
	}
	switch m := msg.(type) {
	case tea.PasteMsg:
		if !p.saving {
			p.err = ""
			p.ed.Insert(m.Content)
		}
	case tea.KeyPressMsg:
		return p.key(m, h)
	}
	return nil
}

func (p *commitPanel) key(k tea.KeyPressMsg, h app.Host) tea.Cmd {
	key := k.String()
	switch key {
	case "esc":
		p.close(h)
		return nil
	case "cmd+enter", "super+enter", "ctrl+enter", "ctrl+s":
		return p.confirm(h)
	}
	if p.saving {
		return nil
	}
	p.err = ""
	if p.ed.Press(key) {
		return nil
	}
	if k.Mod == 0 || k.Mod == tea.ModShift {
		if t := k.Key().Text; t != "" {
			p.ed.Insert(t)
		} else if key == "space" {
			p.ed.Insert(" ")
		}
	}
	return nil
}

func (p *commitPanel) close(h app.Host) {
	p.gen++ // drop any answer still on its way
	if p.cancel != nil {
		p.cancel()
	}
	p.loading, p.saving = false, false
	h.ClosePanel()
}

// confirm commits the message in the editor.
func (p *commitPanel) confirm(h app.Host) tea.Cmd {
	if p.saving {
		return nil
	}
	message := strings.TrimSpace(p.ed.Text())
	if message == "" {
		p.err = "The commit message is empty."
		return nil
	}
	if h.Snapshot().Count(engine.Staged) == 0 {
		p.err = "Nothing is staged any more."
		return nil
	}
	p.saving, p.err = true, ""
	gen := p.gen
	subject, _, _ := strings.Cut(message, "\n")
	return async(quickTimeout, func(ctx context.Context) func(app.Host) tea.Cmd {
		err := p.f.git.Commit(ctx, message)
		return func(h app.Host) tea.Cmd {
			if gen != p.gen {
				// The panel was closed while committing: say how it went there.
				if err != nil {
					notify(h, app.NoticeError, "Commit failed: "+err.Error())
				} else {
					notify(h, app.NoticeInfo, "Committed: "+subject)
				}
				return reload(h)
			}
			p.saving = false
			if err != nil {
				p.err = "Commit failed: " + flatten(err.Error())
				return nil
			}
			p.close(h)
			notify(h, app.NoticeInfo, "Committed: "+subject)
			return reload(h)
		}
	})
}

func reload(h app.Host) tea.Cmd {
	if wb, ok := workbench(h); ok {
		return wb.Reload()
	}
	return nil
}

// View implements app.Panel.
func (p *commitPanel) View(width, height int, th theme.Theme) []string {
	if p.ed == nil {
		return nil
	}
	var out []string
	plural := "files"
	if p.staged == 1 {
		plural = "file"
	}
	out = append(out, theme.Paint(fmt.Sprintf("Commit %d staged %s", p.staged, plural), th.Lavender, nil, true))
	switch {
	case p.saving:
		out = append(out, theme.Paint("⟳ Committing…", th.Yellow, nil, false))
	case p.loading:
		out = append(out, theme.Paint("⟳ Writing a message with your coding agent… (you can type your own)", th.Yellow, nil, false))
	case p.err != "":
		out = append(out, theme.Paint(ansi.Truncate(p.err, width, "…"), th.Red, nil, false))
	default:
		out = append(out, theme.Paint("Edit the message, then commit.", th.Subtext, nil, false))
	}
	edH := max(min(height-5, 10), 3)
	out = append(out, "")
	out = append(out, p.ed.Render(width, edH, th)...)
	out = append(out, "", theme.Paint("⌘⏎ / ctrl+s commit · esc cancel", th.Overlay, nil, false))
	return out
}
