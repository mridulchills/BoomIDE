package nav

import (
	"context"
	"errors"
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
	searchDebounce = 150 * time.Millisecond
	searchTimeout  = 30 * time.Second
	searchRows     = 18
)

type (
	// searchDueMsg fires when typing has paused long enough to search.
	searchDueMsg struct{ seq int }
	// searchMsg carries a finished /api/search call back to the panel.
	searchMsg struct {
		seq  int
		resp engine.SearchResponse
		err  error
	}
)

// srow is one displayed row: a file header or one of its matches.
type srow struct {
	file int // index into resp.Files
	hit  int // index into that file's Hits; -1 for the header
}

func (r srow) header() bool { return r.hit < 0 }

// search is the Cmd+Shift+F panel: a query box over workspace matches grouped
// by file. Typing waits a moment, then searches off the update loop; a newer
// query cancels the older call and its late answer is dropped. Enter while a
// search is pending opens the first match of its answer when it lands.
type search struct {
	hb *hub

	q                input
	regex, cs, whole bool
	list             list
	resp             engine.SearchResponse
	rows             []srow
	state            searchState
	err              string // why the search failed or the query is invalid
	invalid          bool   // the engine rejected the query itself
	focusList        bool
	openOnAnswer     bool
	seq              int
	cancel           context.CancelFunc
	listH            int
}

type searchState int

const (
	searchIdle    searchState = iota // empty query
	searchPending                    // waiting for an answer
	searchDone
)

func newSearch(hb *hub) *search { return &search{hb: hb, listH: searchRows} }

func (*search) ID() string { return searchID }

func (s *search) reset() {
	s.q.Set("")
	s.clear()
	s.focusList = false
}

// clear drops results and cancels any call in flight.
func (s *search) clear() {
	s.seq++
	if s.cancel != nil {
		s.cancel()
	}
	s.resp, s.rows, s.state, s.err, s.invalid, s.openOnAnswer = engine.SearchResponse{}, nil, searchIdle, "", false, false
	s.list.reset()
}

func (s *search) selectable(i int) bool { return !s.rows[i].header() }

// changed reacts to a new query or option: nothing for an empty query,
// otherwise a debounced search. A pending Enter was for the search before, so
// it is dropped.
func (s *search) changed() tea.Cmd {
	s.openOnAnswer = false
	if strings.TrimSpace(s.q.Value()) == "" {
		s.clear()
		return nil
	}
	s.seq++
	seq := s.seq
	s.state = searchPending
	return tea.Tick(searchDebounce, func(time.Time) tea.Msg { return searchDueMsg{seq} })
}

// run starts the engine call for the current query.
func (s *search) run() tea.Cmd {
	seq, nav := s.seq, s.hb.nav
	opts := engine.SearchOpts{Query: s.q.Value(), Regex: s.regex, Case: s.cs, Word: s.whole}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := s.hb.withTimeout(searchTimeout)
	s.cancel = cancel
	return func() tea.Msg {
		defer cancel()
		r, err := nav.Search(ctx, opts)
		return searchMsg{seq, r, err}
	}
}

func (s *search) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch msg := msg.(type) {
	case searchDueMsg:
		if msg.seq == s.seq {
			return s.run()
		}
	case searchMsg:
		if msg.seq != s.seq {
			return nil
		}
		s.state = searchDone
		s.err, s.invalid = "", false
		s.resp, s.rows = engine.SearchResponse{}, nil
		if msg.err != nil {
			s.openOnAnswer = false
			var iq *engine.InvalidQueryError
			s.invalid = errors.As(msg.err, &iq)
			s.err = msg.err.Error()
			if s.invalid {
				s.err = iq.Msg
			}
			return nil
		}
		s.resp = msg.resp
		for fi, f := range s.resp.Files {
			s.rows = append(s.rows, srow{fi, -1})
			for hi := range f.Hits {
				s.rows = append(s.rows, srow{fi, hi})
			}
		}
		s.list.top = 0
		s.list.cur = 0
		s.list.clamp(len(s.rows), s.selectable)
		s.scrollToCursor()
		if s.openOnAnswer {
			s.openOnAnswer = false
			return s.accept(s.list.cur, h)
		}
	case tea.PasteMsg:
		if s.q.paste(msg.Content) {
			return s.changed()
		}
	case tea.MouseWheelMsg:
		switch msg.Mouse().Button {
		case tea.MouseWheelUp:
			s.list.scroll(-wheelRows, s.listH, len(s.rows))
		case tea.MouseWheelDown:
			s.list.scroll(wheelRows, s.listH, len(s.rows))
		}
	case tea.MouseClickMsg:
		if m := msg.Mouse(); m.Button == tea.MouseLeft {
			return s.click(m, h)
		}
	case tea.KeyPressMsg:
		return s.key(msg, h)
	}
	return nil
}

func (s *search) key(k tea.KeyPressMsg, h app.Host) tea.Cmd {
	if !s.focusList {
		if changed, handled := s.q.edit(k); handled {
			if changed {
				return s.changed()
			}
			return nil
		}
	}
	act := s.hb.route(CtxSearch, k.String())
	if act != SearchRegex && act != SearchCase && act != SearchWord {
		act = s.hb.route(CtxPicker, k.String())
	}
	if s.focusList {
		if a := s.hb.route(CtxPickerList, k.String()); strings.HasPrefix(string(a), "picker.") {
			act = a
		}
	}
	if cmd, ok := s.hb.global(act, h); ok {
		return cmd
	}
	n := len(s.rows)
	switch act {
	case PickClose:
		h.ClosePanel()
		return nil
	case PickAccept:
		if s.state == searchPending {
			s.openOnAnswer = true
			return nil
		}
		return s.accept(s.list.cur, h)
	case PickNext:
		s.list.move(1, n, s.selectable)
	case PickPrev:
		s.list.move(-1, n, s.selectable)
	case PickPgDown:
		s.list.move(s.listH, n, s.selectable)
	case PickPgUp:
		s.list.move(-s.listH, n, s.selectable)
	case PickFirst:
		s.list.goTo(false, n, s.selectable)
	case PickLast:
		s.list.goTo(true, n, s.selectable)
	case PickFocus:
		s.focusList = !s.focusList
	case PickInput:
		s.focusList = false
	case SearchRegex:
		s.regex = !s.regex
		return s.optionChanged()
	case SearchCase:
		s.cs = !s.cs
		return s.optionChanged()
	case SearchWord:
		s.whole = !s.whole
		return s.optionChanged()
	}
	s.scrollToCursor()
	return nil
}

// optionChanged re-runs the search at once (an option is one key press, not
// typing, so there is nothing to wait for).
func (s *search) optionChanged() tea.Cmd {
	if cmd := s.changed(); cmd != nil {
		return s.run()
	}
	return nil
}

// scrollToCursor scrolls the window so the cursor row, and the file header
// above it when the cursor is on a file's first match, are visible.
func (s *search) scrollToCursor() {
	s.list.ensure(s.listH, len(s.rows))
	if c := s.list.cur; c > 0 && c < len(s.rows) && s.rows[c-1].header() && s.list.top > c-1 {
		s.list.top = c - 1
	}
}

// accept opens match i in the viewer at its line.
func (s *search) accept(i int, h app.Host) tea.Cmd {
	if i < 0 || i >= len(s.rows) || s.rows[i].header() {
		return nil
	}
	r := s.rows[i]
	f := s.resp.Files[r.file]
	cmd := s.hb.viewer.open(f.Path, f.Hits[r.hit].Line, searchID)
	h.OpenPanel(viewerID)
	return cmd
}

func (s *search) click(m tea.Mouse, h app.Host) tea.Cmd {
	g, ok := h.(app.Geometry)
	if !ok || s.state == searchPending {
		return nil
	}
	x0, y0, w, _ := g.PanelRect()
	row := m.Y - y0 - 2 // the query and the summary come first
	i := s.list.top + row
	if m.X < x0 || m.X >= x0+w || row < 0 || row >= s.listH || i >= len(s.rows) || s.rows[i].header() {
		return nil
	}
	s.list.cur = i
	return s.accept(i, h)
}

func (s *search) View(width, height int, th theme.Theme) []string {
	s.listH = min(max(height-3, 1), searchRows)
	s.scrollToCursor()
	rows := []string{s.inputRow(width, th), s.summary(width, th)}
	for y := 0; y < s.listH; y++ {
		i := s.list.top + y
		if i >= len(s.rows) {
			rows = append(rows, theme.Paint(strings.Repeat(" ", width), nil, th.Mantle, false))
			continue
		}
		rows = append(rows, s.row(s.rows[i], i == s.list.cur, width, th))
	}
	hint := " ⏎ open · tab results · alt+r regex · alt+c case · alt+w word · esc close"
	hint = ansi.Truncate(hint, width, "…")
	return append(rows, theme.Paint(hint+strings.Repeat(" ", max(width-ansi.StringWidth(hint), 0)), th.Overlay, th.Mantle, false))
}

// inputRow is the query box with the option toggles at its right edge.
func (s *search) inputRow(width int, th theme.Theme) string {
	toggle := func(label string, on bool) string {
		if on {
			return theme.Paint(label, th.Crust, th.Mauve, true)
		}
		return theme.Paint(label, th.Overlay, th.Surface0, false)
	}
	opts := " " + toggle(" .* ", s.regex) + " " + toggle(" Aa ", s.cs) + " " + toggle(" ab ", s.whole)
	room := max(width-ansi.StringWidth(opts), 1)
	return s.q.view(room, !s.focusList, th) + opts
}

func (s *search) summary(width int, th theme.Theme) string {
	text, fg := "", th.Subtext
	q := s.q.Value()
	switch {
	case s.state == searchIdle:
		text = "type to search the workspace"
	case s.invalid:
		text, fg = "invalid regular expression: "+s.err, th.Red
	case s.err != "":
		text, fg = "search failed: "+s.err, th.Red
	case s.state == searchPending:
		text = "searching…"
	case len(s.resp.Files) == 0:
		text = fmt.Sprintf("no results for %q", q)
	default:
		text = fmt.Sprintf("%d %s in %d %s", s.resp.Total, plural(s.resp.Total, "match", "matches"), len(s.resp.Files), plural(len(s.resp.Files), "file", "files"))
		if s.resp.Truncated {
			text += " (limit reached: narrow the search)"
		}
		fg = th.Green
	}
	text = ansi.Truncate(" "+diffmodel.ExpandTabs(text), width, "…")
	return theme.Paint(text+strings.Repeat(" ", max(width-ansi.StringWidth(text), 0)), fg, th.Mantle, false)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// row draws a file header or a match: line number, then the line with the
// matched text highlighted.
func (s *search) row(r srow, cursor bool, width int, th theme.Theme) string {
	f := s.resp.Files[r.file]
	bg := th.Mantle
	if cursor {
		bg = th.CursorBg
	}
	var line string
	if r.header() {
		line = theme.Paint(" ▾ "+diffmodel.ExpandTabs(f.Path), th.Blue, bg, true) + theme.Paint(fmt.Sprintf("  %d", len(f.Hits)), th.Overlay, bg, false)
	} else {
		h := f.Hits[r.hit]
		num := fmt.Sprintf("%5d ", h.Line)
		marker := "   "
		if cursor {
			marker = " ▸ "
		}
		line = theme.Paint(marker, th.Mauve, bg, true) + theme.Paint(num, th.GutterFg, bg, false) +
			theme.Paint(diffmodel.ExpandTabs(h.Pre), th.Text, bg, false) +
			theme.Paint(diffmodel.ExpandTabs(h.Mid), th.Crust, th.Yellow, true) +
			theme.Paint(diffmodel.ExpandTabs(h.Post), th.Text, bg, false)
	}
	line = ansi.Truncate(line, width, "…")
	return line + theme.Paint(strings.Repeat(" ", max(width-ansi.StringWidth(line), 0)), nil, bg, false)
}

var _ app.Panel = (*search)(nil)
