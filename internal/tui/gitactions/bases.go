package gitactions

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

// basePanel lists the branches the current branch could be based on, so the
// reviewer can switch the base the branch graph and the B view compare with.
// The choice is remembered for the session, per repository and branch.
type basePanel struct {
	f      *feature
	bases  engine.Bases
	cursor int
	offset int
	page   int
}

// ID implements app.Panel.
func (*basePanel) ID() string { return "base" }

// openBases reads the candidate bases and shows them.
func (f *feature) openBases(h app.Host) tea.Cmd {
	if f.src == nil {
		notify(h, app.NoticeError, "This engine cannot list branches")
		return nil
	}
	notify(h, app.NoticeBusy, "Listing branches…")
	return async(quickTimeout, func(ctx context.Context) func(app.Host) tea.Cmd {
		b, err := f.src.Bases(ctx)
		return func(h app.Host) tea.Cmd {
			switch {
			case err != nil:
				notify(h, app.NoticeError, "Cannot list branches: "+err.Error())
			case len(b.Options) == 0:
				notify(h, app.NoticeInfo, "No other branch to use as a base")
			default:
				p := f.bases
				p.bases, p.cursor, p.offset = b, 0, 0
				for i, o := range b.Options {
					if o.Ref == b.Current {
						p.cursor = i
					}
				}
				notify(h, app.NoticeInfo, "")
				h.OpenPanel(p.ID())
			}
			return nil
		}
	})
}

// Update implements app.Panel.
func (p *basePanel) Update(msg tea.Msg, h app.Host) tea.Cmd {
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
		case "esc", "q", "b":
			h.ClosePanel()
		case "j", "down":
			p.move(1)
		case "k", "up":
			p.move(-1)
		case "g", "home":
			p.move(-len(p.bases.Options))
		case "G", "end":
			p.move(len(p.bases.Options))
		case "enter":
			if p.cursor < len(p.bases.Options) {
				h.ClosePanel()
				return p.choose(p.bases.Options[p.cursor].Ref)
			}
		case "a":
			h.ClosePanel()
			return p.choose("")
		}
	}
	return nil
}

// choose makes ref the base ("" is the automatic choice) and re-reads what
// shows it.
func (p *basePanel) choose(ref string) tea.Cmd {
	f := p.f
	return async(quickTimeout, func(ctx context.Context) func(app.Host) tea.Cmd {
		err := f.src.SetBase(ctx, ref)
		return func(h app.Host) tea.Cmd {
			if err != nil {
				notify(h, app.NoticeError, "Cannot set the base: "+err.Error())
				return nil
			}
			if ref == "" {
				notify(h, app.NoticeInfo, "The base is chosen automatically again")
			} else {
				notify(h, app.NoticeInfo, "Base is now "+ref)
			}
			if wb, ok := workbench(h); ok {
				return wb.RefreshNow()
			}
			return nil
		}
	})
}

func (p *basePanel) move(d int) {
	n := len(p.bases.Options)
	if n == 0 {
		return
	}
	p.cursor = min(max(p.cursor+d, 0), n-1)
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
func (p *basePanel) View(width, height int, th theme.Theme) []string {
	rows := max(height-4, 1)
	p.page = rows
	p.move(0)
	how := "chosen automatically"
	if p.bases.Chosen {
		how = "your choice"
	}
	out := []string{theme.Paint(fmt.Sprintf("Base of %s: %s (%s)", p.bases.Branch, p.bases.Current, how), th.Lavender, nil, true), ""}
	for i := p.offset; i < len(p.bases.Options) && i < p.offset+rows; i++ {
		o := p.bases.Options[i]
		mark, fg := "  ", th.Text
		if i == p.cursor {
			mark, fg = "▸ ", th.Mauve
		}
		cur := " "
		if o.Ref == p.bases.Current {
			cur = theme.Paint("✓", th.Green, nil, true)
		}
		line := mark + cur + " " + theme.Paint(o.Ref, fg, nil, i == p.cursor) +
			theme.Paint(fmt.Sprintf("  ↑%d ↓%d", o.Ahead, o.Behind), th.Overlay, nil, false)
		out = append(out, ansi.Truncate(line, width, "…"))
	}
	for len(out) < rows+2 {
		out = append(out, "")
	}
	return append(out, theme.Paint("⏎ use as base · a automatic · j/k move · esc close", th.Overlay, nil, false))
}
