package prreview

import (
	"context"
	"fmt"
	"image/color"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/theme"
)

const progressTick = 200 * time.Millisecond

type (
	listMsg struct {
		seq  int
		list engine.PRList
		err  error
	}
	openedMsg struct {
		seq  int
		info engine.PRInfo
		err  error
	}
	progressMsg struct{ seq int }
)

// listPanel shows the repository's open pull requests and opens the chosen
// one. When a pull request is already open, its first row leaves review and
// returns to the local changes.
type listPanel struct {
	r *Reviewer

	seq     int
	loading bool
	err     string
	prs     []engine.PRSummary
	more    bool // GitHub has older open pull requests than prs
	cursor  int
	scroll  int

	opening  string // what is being opened, "" when idle
	cancel   context.CancelFunc
	progress progressText
}

// progressText is a string several goroutines share.
type progressText struct {
	mu sync.Mutex
	s  string
}

func (p *progressText) set(s string) { p.mu.Lock(); p.s = engine.StripControl(s); p.mu.Unlock() }
func (p *progressText) get() string  { p.mu.Lock(); defer p.mu.Unlock(); return p.s }

func (*listPanel) ID() string { return panelList }

// leaving reports whether the first row is "back to local changes".
func (p *listPanel) leaving() bool { return p.r.active() != nil }

func (p *listPanel) rows() int {
	n := len(p.prs)
	if p.leaving() {
		n++
	}
	return n
}

// start resets the panel and loads the list. The caller opens the panel.
func (p *listPanel) start() tea.Cmd {
	if p.cancel != nil {
		p.cancel()
	}
	p.seq++
	seq := p.seq
	p.loading, p.err, p.prs, p.more, p.cursor, p.scroll, p.opening, p.cancel = true, "", nil, false, 0, 0, "", nil
	api := p.r.listAPI()
	return func() tea.Msg {
		if api == nil {
			return listMsg{seq: seq, err: fmt.Errorf("no pull request source for this workspace")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), callLimit)
		defer cancel()
		list, err := api.List(ctx)
		return listMsg{seq, list, err}
	}
}

func (p *listPanel) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch m := msg.(type) {
	case listMsg:
		if m.seq != p.seq {
			return nil
		}
		p.loading = false
		if m.err != nil {
			p.err = m.err.Error()
			return nil
		}
		p.prs, p.more = m.list.PRs, m.list.More
		if p.leaving() && len(p.prs) > 0 {
			p.cursor = 1 // the open pull request is already shown; start on the next
			if p.cursor >= p.rows() {
				p.cursor = 0
			}
		}
	case progressMsg:
		if m.seq == p.seq && p.opening != "" {
			return p.tick()
		}
	case openedMsg:
		if m.seq != p.seq {
			return nil
		}
		p.opening, p.cancel = "", nil
		if m.err != nil {
			p.err = engine.StripControl(m.err.Error())
			return nil
		}
		h.ClosePanel()
		return func() tea.Msg {
			return app.NoticeMsg{Text: fmt.Sprintf("Opened PR #%d %s", m.info.Number, m.info.Title), Reload: true}
		}
	case tea.KeyPressMsg:
		return p.key(msg.(tea.KeyPressMsg), h)
	}
	return nil
}

func (p *listPanel) key(k tea.KeyPressMsg, h app.Host) tea.Cmd {
	act := p.r.overlayKey(k.String())
	if p.opening != "" {
		if act == keymap.OverlayClose {
			p.cancel()
			p.seq++ // the answer is no longer wanted
			p.opening, p.cancel = "", nil
		}
		return nil
	}
	switch act {
	case keymap.OverlayClose:
		h.ClosePanel()
	case keymap.OverlayDown:
		p.cursor = min(p.cursor+1, max(p.rows()-1, 0))
	case keymap.OverlayUp:
		p.cursor = max(p.cursor-1, 0)
	default:
		if k.String() == "enter" {
			return p.choose(h)
		}
	}
	return nil
}

// choose acts on the row under the cursor.
func (p *listPanel) choose(h app.Host) tea.Cmd {
	if p.loading {
		return nil
	}
	i := p.cursor
	if p.leaving() {
		if i == 0 {
			p.r.Leave()
			h.ClosePanel()
			return func() tea.Msg { return app.NoticeMsg{Text: "Back to local changes", Reload: true} }
		}
		i--
	}
	if i < 0 || i >= len(p.prs) {
		return nil
	}
	pr := p.prs[i]
	p.seq++
	seq := p.seq
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.opening = fmt.Sprintf("#%d %s", pr.Number, pr.Title)
	p.err = ""
	p.progress.set("Starting…")
	open := func() tea.Msg {
		info, err := p.r.Open(ctx, pr.URL, p.progress.set)
		return openedMsg{seq, info, err}
	}
	return tea.Batch(open, p.tick())
}

func (p *listPanel) tick() tea.Cmd {
	seq := p.seq
	return tea.Tick(progressTick, func(time.Time) tea.Msg { return progressMsg{seq} })
}

var reviewLabel = map[string]string{
	"approved": "✓ approved", "changes requested": "✗ changes", "review required": "● review",
}

func (p *listPanel) View(width, height int, th theme.Theme) []string {
	title := theme.Paint("Open pull requests", th.Lavender, nil, true)
	if cur := p.r.active(); cur != nil {
		title += theme.Paint(fmt.Sprintf("   reviewing #%d", cur.info.Number), th.Subtext, nil, false)
	}
	lines := []string{title, ""}
	switch {
	case p.opening != "":
		lines = append(lines, theme.Paint("Opening "+p.opening, th.Text, nil, true), "", theme.Paint(ansi.Truncate(p.progress.get(), width, "…"), th.Subtext, nil, false),
			"", theme.Paint("esc cancel", th.Overlay, nil, false))
		return lines
	case p.loading:
		return append(lines, theme.Paint("Loading…", th.Subtext, nil, false))
	}
	if p.err != "" {
		lines = append(lines, wrapStyled(p.err, width, th.Red)...)
		lines = append(lines, "")
	}
	if p.more {
		lines = append(lines, theme.Paint(fmt.Sprintf("showing newest %d open PRs", len(p.prs)), th.Subtext, nil, false), "")
	}
	list := p.listRows(width, th)
	room := max(height-len(lines)-2, 1)
	if p.cursor < p.scroll {
		p.scroll = p.cursor
	} else if p.cursor >= p.scroll+room {
		p.scroll = p.cursor - room + 1
	}
	end := min(p.scroll+room, len(list))
	lines = append(lines, list[p.scroll:end]...)
	if len(p.prs) == 0 && p.err == "" {
		lines = append(lines, theme.Paint("No open pull requests", th.Subtext, nil, false))
	}
	return append(lines, "", theme.Paint("j/k move · enter open · esc close", th.Overlay, nil, false))
}

// listRows draws every row, the cursor row highlighted.
func (p *listPanel) listRows(width int, th theme.Theme) []string {
	var out []string
	mark := func(i int, s string) string {
		if i == p.cursor {
			return theme.Paint(ansi.Truncate("▌"+s, width, "…")+strings.Repeat(" ", max(width-ansi.StringWidth("▌"+s), 0)), th.Text, th.CursorBg, true)
		}
		return ansi.Truncate(" "+s, width, "…")
	}
	i := 0
	if p.leaving() {
		out = append(out, mark(0, "← Local changes (leave this pull request)"))
		i = 1
	}
	for _, pr := range p.prs {
		review := reviewLabel[pr.Review]
		if pr.Draft {
			review = "draft"
		}
		row := fmt.Sprintf("%5s  %-10s  %-14s  %s", fmt.Sprintf("#%d", pr.Number), review, ansi.Truncate(pr.Author, 14, "…"), pr.Title)
		out = append(out, mark(i, row))
		i++
	}
	return out
}

// wrapStyled word-wraps text to width and paints every line.
func wrapStyled(text string, width int, fg color.Color) []string {
	var out []string
	for l := range strings.SplitSeq(ansi.Wrap(text, max(width, 10), ""), "\n") {
		out = append(out, theme.Paint(l, fg, nil, false))
	}
	return out
}
