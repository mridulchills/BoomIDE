package nav

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/diffmodel"
	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

const (
	findLimit   = 100
	findTimeout = 10 * time.Second
	finderRows  = 14 // most result rows the panel shows
	wheelRows   = 3
	findRefresh = 500 * time.Millisecond // how often to ask again while the engine indexes
)

// findMsg carries a finished /api/find call back to the panel.
type findMsg struct {
	seq  int
	resp engine.FindResponse
	err  error
}

// findRefreshMsg asks the panel to run its query again while the engine
// indexes. seq is the call it follows; a newer call makes it stale.
type findRefreshMsg struct{ seq int }

// finder is the Cmd+P panel: a query box over live fuzzy results. Every key
// press starts a new engine call off the update loop and cancels the one
// before it, so typing never waits on a search; an answer that arrives for an
// older query is dropped. Enter while the current query's answer is on its way
// opens the top of that answer when it lands, never a result of an older query.
// While the engine is still indexing, the panel asks again every findRefresh
// until the engine is ready, so files the index adds appear on their own.
type finder struct {
	hb *hub

	q         input
	list      list
	res       []engine.FindResult
	indexing  bool
	err       string
	focusList bool

	seq          int // the latest engine call
	queried      int // seq of the call for the current text
	answered     int // seq of the last answer applied
	openOnAnswer bool
	cancel       context.CancelFunc
	listH        int // result rows drawn last
	asked        bool
}

func newFinder(hb *hub) *finder { return &finder{hb: hb, listH: finderRows} }

func (*finder) ID() string { return finderID }

// reset clears the panel for a fresh open and returns the command that lists
// files for the empty query.
func (f *finder) reset() tea.Cmd {
	f.q.Set("")
	f.list.reset()
	f.res, f.indexing, f.err, f.focusList, f.asked = nil, false, "", false, false
	return f.query()
}

// query starts the engine call for the current text. A pending Enter was
// for the text before, so it is dropped.
func (f *finder) query() tea.Cmd {
	f.openOnAnswer = false
	cmd := f.ask()
	f.queried = f.seq
	return cmd
}

// ask starts an engine call for the current text and cancels the one before.
func (f *finder) ask() tea.Cmd {
	f.seq++
	seq, q, nav := f.seq, f.q.Value(), f.hb.nav
	if f.cancel != nil {
		f.cancel()
	}
	ctx, cancel := f.hb.withTimeout(findTimeout)
	f.cancel = cancel
	return func() tea.Msg {
		defer cancel()
		r, err := nav.Find(ctx, q, findLimit)
		return findMsg{seq, r, err}
	}
}

func (f *finder) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch msg := msg.(type) {
	case findMsg:
		if msg.seq != f.seq {
			return nil // an answer to an older call
		}
		f.asked, f.answered = true, msg.seq
		if msg.err != nil {
			f.err, f.res, f.openOnAnswer = msg.err.Error(), nil, false
			f.list.reset()
			return nil
		}
		// A refresh can insert better matches above the selected row; keep the
		// cursor on the file the reviewer chose, not on the same index. Only a
		// refresh (an ask that query did not start) does this: the answer to an
		// edited query starts at the top, as the list reset left it.
		prev := ""
		if msg.seq != f.queried && f.list.cur >= 0 && f.list.cur < len(f.res) {
			prev = f.res[f.list.cur].Path
		}
		f.err, f.res, f.indexing = "", msg.resp.Results, msg.resp.Indexing
		for i, r := range f.res {
			if prev != "" && r.Path == prev {
				f.list.cur = i
				break
			}
		}
		f.list.clamp(len(f.res), nil)
		f.list.ensure(f.listH, len(f.res))
		open := f.openOnAnswer
		f.openOnAnswer = false
		if open && f.list.cur >= 0 && f.list.cur < len(f.res) {
			return f.accept(f.list.cur, h)
		}
		return f.resume() // nothing to open: keep asking while indexing
	case findRefreshMsg:
		if msg.seq == f.seq && f.indexing {
			return f.ask()
		}
	case tea.PasteMsg:
		if f.q.paste(msg.Content) {
			f.list.reset()
			return f.query()
		}
	case tea.MouseWheelMsg:
		f.wheel(msg.Mouse())
	case tea.MouseClickMsg:
		if m := msg.Mouse(); m.Button == tea.MouseLeft {
			return f.click(m, h)
		}
	case tea.KeyPressMsg:
		return f.key(msg, h)
	}
	return nil
}

func (f *finder) key(k tea.KeyPressMsg, h app.Host) tea.Cmd {
	if !f.focusList {
		if changed, handled := f.q.edit(k); handled {
			if changed {
				f.list.reset()
				return f.query()
			}
			return nil
		}
	}
	act := f.hb.route(CtxPicker, k.String())
	if f.focusList {
		if a := f.hb.route(CtxPickerList, k.String()); strings.HasPrefix(string(a), "picker.") {
			act = a
		}
	}
	if cmd, ok := f.hb.global(act, h); ok {
		return cmd
	}
	n := len(f.res)
	if f.pending() {
		n = 0
	}
	switch act {
	case PickClose:
		h.ClosePanel()
	case PickAccept:
		if f.pending() {
			f.openOnAnswer = true
			return nil
		}
		return f.accept(f.list.cur, h)
	case PickNext:
		f.list.move(1, n, nil)
	case PickPrev:
		f.list.move(-1, n, nil)
	case PickPgDown:
		f.list.move(f.listH, n, nil)
	case PickPgUp:
		f.list.move(-f.listH, n, nil)
	case PickFirst:
		f.list.goTo(false, n, nil)
	case PickLast:
		f.list.goTo(true, n, nil)
	case PickFocus:
		f.focusList = !f.focusList
	case PickInput:
		f.focusList = false
	}
	f.list.ensure(f.listH, n)
	return nil
}

// pending reports whether the answer for the current query has not landed.
func (f *finder) pending() bool { return f.answered < f.queried }

// resume schedules the next ask while the last answer was still indexing.
// The panel only gets messages while open, so returning to it from the viewer
// resumes too.
func (f *finder) resume() tea.Cmd {
	if !f.indexing || f.pending() {
		return nil
	}
	seq := f.seq
	return tea.Tick(findRefresh, func(time.Time) tea.Msg { return findRefreshMsg{seq} })
}

// accept opens result i in the viewer.
func (f *finder) accept(i int, h app.Host) tea.Cmd {
	if i < 0 || i >= len(f.res) {
		return nil
	}
	cmd := f.hb.viewer.open(f.res[i].Path, 1, finderID)
	h.OpenPanel(viewerID)
	return cmd
}

func (f *finder) wheel(m tea.Mouse) {
	switch m.Button {
	case tea.MouseWheelUp:
		f.list.scroll(-wheelRows, f.listH, len(f.res))
	case tea.MouseWheelDown:
		f.list.scroll(wheelRows, f.listH, len(f.res))
	}
}

// resultRow maps a mouse position to a result index, or -1.
func (f *finder) resultRow(m tea.Mouse, h app.Host) int {
	g, ok := h.(app.Geometry)
	if !ok {
		return -1
	}
	x0, y0, w, _ := g.PanelRect()
	row := m.Y - y0 - 2 // the query and a rule come first
	if m.X < x0 || m.X >= x0+w || row < 0 || row >= f.listH || f.list.top+row >= len(f.res) {
		return -1
	}
	return f.list.top + row
}

func (f *finder) click(m tea.Mouse, h app.Host) tea.Cmd {
	if f.pending() {
		return nil
	}
	if i := f.resultRow(m, h); i >= 0 {
		f.list.cur = i
		return f.accept(i, h)
	}
	return nil
}

func (f *finder) View(width, height int, th theme.Theme) []string {
	f.listH = min(max(height-3, 1), finderRows)
	f.list.ensure(f.listH, len(f.res))
	rows := []string{
		f.q.view(width, !f.focusList, th),
		theme.Paint(strings.Repeat("─", width), th.Surface1, th.Mantle, false),
	}
	for y := 0; y < f.listH; y++ {
		i := f.list.top + y
		if i >= len(f.res) {
			rows = append(rows, theme.Paint(strings.Repeat(" ", width), nil, th.Mantle, false))
			continue
		}
		rows = append(rows, finderRow(f.res[i], width, i == f.list.cur, f.focusList, th))
	}
	rows = append(rows, f.status(width, th))
	return rows
}

func (f *finder) status(width int, th theme.Theme) string {
	var text string
	fg := th.Subtext
	switch {
	case f.err != "":
		text, fg = "error: "+f.err, th.Red
	case !f.asked:
		text = "searching…"
	case len(f.res) == 0 && f.indexing:
		text = "indexing the workspace… results will appear as it finishes"
	case len(f.res) == 0:
		text = "no files match"
	default:
		text = fmt.Sprintf("%d of %d shown", f.list.cur+1, len(f.res))
		if f.indexing {
			text += " · still indexing"
		}
	}
	text += "  ·  ⏎ open · tab results · esc close"
	text = ansi.Truncate(diffmodel.ExpandTabs(text), width, "…")
	return theme.Paint(text+strings.Repeat(" ", max(width-ansi.StringWidth(text), 0)), fg, th.Mantle, false)
}

// finderRow draws one result: the file name bright, its folder dim, the
// characters the query matched in Mauve.
func finderRow(r engine.FindResult, width int, cursor, listFocus bool, th theme.Theme) string {
	bg := th.Mantle
	if cursor {
		bg = th.CursorBg
	}
	marker := "  "
	if cursor {
		marker = "▸ "
		if !listFocus {
			marker = "› "
		}
	}
	matched := map[int]bool{}
	for _, p := range r.Pos {
		matched[p] = true
	}
	baseAt := strings.LastIndexByte(r.Path, '/') + 1
	var sb strings.Builder
	sb.WriteString(theme.Paint(marker, th.Mauve, bg, true))
	// Group runs of equal style so a row costs a handful of Paint calls.
	runStart, runKind := 0, -1
	flush := func(end int) {
		if end <= runStart {
			return
		}
		seg := diffmodel.ExpandTabs(r.Path[runStart:end])
		switch runKind {
		case 2:
			sb.WriteString(theme.Paint(seg, th.Mauve, bg, true))
		case 1:
			sb.WriteString(theme.Paint(seg, th.Text, bg, cursor))
		default:
			sb.WriteString(theme.Paint(seg, th.Subtext, bg, false))
		}
	}
	for i := range r.Path {
		kind := 0
		if i >= baseAt {
			kind = 1
		}
		if matched[i] {
			kind = 2
		}
		if kind != runKind {
			flush(i)
			runStart, runKind = i, kind
		}
	}
	flush(len(r.Path))
	line := ansi.Truncate(sb.String(), width, "…")
	return line + theme.Paint(strings.Repeat(" ", max(width-ansi.StringWidth(line), 0)), nil, bg, false)
}

var _ app.Panel = (*finder)(nil)
