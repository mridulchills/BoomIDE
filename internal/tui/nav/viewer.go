package nav

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/codeview"
	"px0/internal/tui/diffmodel"
	"px0/internal/tui/engine"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

const (
	// chunkLines is how many lines one engine call asks for. The viewer keeps
	// only the chunks near the viewport, so a huge file costs what its visible
	// window costs.
	chunkLines  = 1000
	fileTimeout = 15 * time.Second
	// chunksKept bounds the chunk cache; far chunks are dropped.
	chunksKept = 6
)

// chunkMsg carries a finished /api/file call back to the viewer.
type chunkMsg struct {
	gen   int
	index int
	chunk engine.FileChunk
	err   error
}

// viewer is the file viewer: any file, in the diff pane, with line numbers and
// syntax colors, loaded a chunk at a time and drawn for the viewport only.
// Its selection is a selection.Selection, so features that act on a selection
// work on it as they do in a diff: a global key another feature binds (such
// as `a`, send to the agent) runs that feature's action here too.
type viewer struct {
	hb *hub

	path   string
	origin string // panel to return to on esc; "" for the main screen
	gen    int    // numbers loads; answers for an older file are dropped

	loaded  bool
	total   int
	lang    string
	deleted bool
	image   bool
	err     string
	notice  string
	chunks  map[int][]string
	loading map[int]bool
	want    int // 0-based line to show when the first chunk arrives

	cur, top  int
	selActive bool
	anchor    int
	dragging  bool
	dragMoved bool
	w, h      int // size drawn last

	// Go to definition: the word under the pointer while alt or ctrl is
	// held (underlined), the last plain click, and a pending g.
	hover    *codeview.Underline
	clickOK  bool
	clickRow int
	clickCol int
	gMove    *gStart
}

// gStart is where g, which jumps to the top at once, began, and the cursor
// line's text then: a d right after it undoes the jump and opens the
// definition (gd), even if loading the top dropped that line's chunk.
type gStart struct {
	cur, top int
	line     string
}

func newViewer(hb *hub) *viewer {
	return &viewer{hb: hb, chunks: map[int][]string{}, loading: map[int]bool{}, w: 80, h: 24}
}

func (*viewer) ID() string { return viewerID }

// InPane implements app.InPane: the viewer replaces the diff in the diff pane
// and leaves the file list and the branch graph on screen.
func (*viewer) InPane() bool { return true }

// open points the viewer at path, 1-based line, remembering origin for esc.
// Opening a file this way starts a new trail: the places jumped from are
// forgotten.
func (v *viewer) open(path string, line int, origin string) tea.Cmd {
	v.hb.back = nil
	return v.reload(path, line, origin)
}

// openKeep is open that keeps the back stack, for jumps and for walking back.
func (v *viewer) openKeep(path string, line int, origin string) tea.Cmd {
	if path == v.path && v.loaded && !v.deleted && !v.image && v.err == "" {
		// The same file is on screen: move within it instead of reloading.
		v.origin = origin
		v.notice, v.hover, v.clickOK, v.selActive = "", nil, false, false
		v.want = max(line-1, 0)
		v.cur = min(v.want, max(v.total-1, 0))
		v.top = max(v.cur-v.bodyH()/2, 0)
		v.clamp()
		return v.ensure()
	}
	return v.reload(path, line, origin)
}

// reload shows path from the start: nothing of the file on screen is reused.
func (v *viewer) reload(path string, line int, origin string) tea.Cmd {
	v.hover, v.clickOK, v.gMove = nil, false, nil
	v.gen++
	v.path, v.origin = path, origin
	v.loaded, v.total, v.lang, v.deleted, v.image, v.err, v.notice = false, 0, "", false, false, "", ""
	v.chunks, v.loading = map[int][]string{}, map[int]bool{}
	v.want = max(line-1, 0)
	v.cur, v.top = v.want, 0
	v.selActive, v.dragging, v.dragMoved = false, false, false
	return v.ensure()
}

// load requests chunk i unless it is present or on its way.
func (v *viewer) load(i int) tea.Cmd {
	if i < 0 || v.chunks[i] != nil || v.loading[i] {
		return nil
	}
	v.loading[i] = true
	gen, path, nav := v.gen, v.path, v.hb.nav
	ctx, cancel := v.hb.withTimeout(fileTimeout)
	return func() tea.Msg {
		defer cancel()
		c, err := nav.File(ctx, path, i*chunkLines, chunkLines)
		return chunkMsg{gen, i, c, err}
	}
}

// ensure loads the chunks under the viewport (and the next one, so scrolling
// down does not stall) and drops chunks far from it. Until the first chunk
// has landed it asks for that one only, unless loading it failed.
func (v *viewer) ensure() tea.Cmd {
	if !v.loaded {
		if v.err != "" {
			return nil
		}
		return v.load(v.want / chunkLines)
	}
	body := v.bodyH()
	first, last := v.top/chunkLines, (v.top+body)/chunkLines+1
	var cmds []tea.Cmd
	for i := first; i <= last && i*chunkLines < v.total; i++ {
		if c := v.load(i); c != nil {
			cmds = append(cmds, c)
		}
	}
	if len(v.chunks) > chunksKept {
		for i := range v.chunks {
			if i < first-1 || i > last+1 {
				delete(v.chunks, i)
			}
		}
	}
	return tea.Batch(cmds...)
}

func (v *viewer) bodyH() int { return max(v.h-2, 1) }

func (v *viewer) line(i int) (string, bool) {
	c, ok := v.chunks[i/chunkLines]
	if !ok || i%chunkLines >= len(c) {
		return "", false
	}
	return c[i%chunkLines], true
}

func (v *viewer) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch msg := msg.(type) {
	case chunkMsg:
		return v.chunkArrived(msg)
	case app.NoticeMsg:
		v.notice = msg.Text
	case app.RefreshMsg:
		// The file may have changed on disk: reload what is on screen.
		v.gen++
		v.chunks, v.loading = map[int][]string{}, map[int]bool{}
		if msg.Notice != "" {
			v.notice = msg.Notice
		}
		return v.ensure()
	case tea.MouseWheelMsg:
		return v.wheel(msg.Mouse())
	case tea.MouseClickMsg:
		if m := msg.Mouse(); m.Button == tea.MouseLeft {
			return v.click(m, h)
		}
	case tea.MouseMotionMsg:
		if m := msg.Mouse(); m.Button == tea.MouseNone {
			v.Hover(m, h)
			return nil
		}
		return v.drag(msg.Mouse(), h)
	case tea.MouseReleaseMsg:
		if v.dragging {
			v.dragging = false
			if !v.dragMoved {
				v.selActive = false
			}
			v.dragMoved = false
		}
	case tea.KeyPressMsg:
		return v.key(msg, h)
	}
	return nil
}

func (v *viewer) chunkArrived(m chunkMsg) tea.Cmd {
	if m.gen != v.gen {
		return nil
	}
	delete(v.loading, m.index)
	if m.err != nil {
		if !v.loaded {
			v.err = m.err.Error()
		} else {
			v.notice = "could not load more of the file: " + m.err.Error()
		}
		return nil
	}
	c := m.chunk
	v.lang, v.deleted, v.image = c.Lang, c.Deleted, c.Image
	v.total = c.Total
	v.chunks[m.index] = codeview.Align(c.Lines, c.Raw)
	if !v.loaded {
		v.loaded = true
		v.cur = min(v.want, max(v.total-1, 0))
		v.top = max(v.cur-v.bodyH()/2, 0)
	}
	v.clamp()
	return v.ensure()
}

// clamp keeps cursor and scroll inside the file.
func (v *viewer) clamp() {
	v.cur = min(max(v.cur, 0), max(v.total-1, 0))
	v.top = min(max(v.top, 0), max(v.total-v.bodyH(), 0))
}

func (v *viewer) key(k tea.KeyPressMsg, h app.Host) tea.Cmd {
	v.notice, v.hover = "", nil
	g := v.gMove
	v.gMove = nil
	if g != nil && k.String() == "d" {
		// gd: g already jumped to the top; undo that and open the definition.
		v.cur, v.top = g.cur, g.top
		v.clamp()
		return tea.Batch(v.ensure(), v.defKey(h, g.line))
	}
	act := v.hb.route(CtxViewer, k.String())
	if act == ViewTop {
		line, _ := v.line(v.cur)
		v.gMove = &gStart{v.cur, v.top, line}
	}
	if cmd, ok := v.hb.global(act, h); ok {
		return cmd
	}
	half := max(v.bodyH()/2, 1)
	switch act {
	case ActEdit:
		return v.edit()
	case ViewBack:
		if v.selActive {
			v.selActive = false
			return nil
		}
		if e, ok := v.hb.popBack(); ok {
			return v.openKeep(e.path, e.line, e.origin)
		}
		h.ClosePanel()
		if v.origin != "" {
			h.OpenPanel(v.origin)
		}
		if v.origin == finderID {
			return v.hb.finder.resume()
		}
		return nil
	case ViewDown:
		return v.moveTo(v.cur + 1)
	case ViewUp:
		return v.moveTo(v.cur - 1)
	case ViewHalfDown:
		return v.moveTo(v.cur + half)
	case ViewHalfUp:
		return v.moveTo(v.cur - half)
	case ViewPgDown:
		return v.moveTo(v.cur + max(v.bodyH()-1, 1))
	case ViewPgUp:
		return v.moveTo(v.cur - max(v.bodyH()-1, 1))
	case ViewTop:
		return v.moveTo(0)
	case ViewBottom:
		return v.moveTo(v.total - 1)
	case ViewSelect:
		if v.selActive {
			v.selActive = false
		} else if v.total > 0 {
			v.selActive, v.anchor = true, v.cur
		}
	default:
		if fn, ok := v.hb.actions[act]; ok && act != ActOpen {
			return fn(h)
		}
	}
	return nil
}

// moveTo puts the cursor on line i, scrolling to keep it visible.
func (v *viewer) moveTo(i int) tea.Cmd {
	v.cur = min(max(i, 0), max(v.total-1, 0))
	body := v.bodyH()
	switch {
	case v.cur < v.top:
		v.top = v.cur
	case v.cur >= v.top+body:
		v.top = v.cur - body + 1
	}
	v.clamp()
	return v.ensure()
}

// edit hands the terminal to the editor on this file at the cursor line.
func (v *viewer) edit() tea.Cmd {
	if v.path == "" {
		return nil
	}
	cmd, msg := v.hb.edit(v.path, v.cur+1)
	if msg != "" {
		v.notice = msg
		return nil
	}
	return cmd
}

func (v *viewer) wheel(m tea.Mouse) tea.Cmd {
	d := wheelRows
	switch m.Button {
	case tea.MouseWheelUp:
		d = -wheelRows
	case tea.MouseWheelDown:
	default:
		return nil
	}
	v.top += d
	v.clamp()
	if !v.selActive { // keep the cursor, and so `e`, on a line you can see
		v.cur = min(max(v.cur, v.top), v.top+v.bodyH()-1)
		v.clamp()
	}
	return v.ensure()
}

// bodyLine maps a screen row to a file line; ok is false outside the text.
func (v *viewer) bodyLine(m tea.Mouse, h app.Host) (int, bool) {
	y0 := 0
	if g, ok := h.(app.Geometry); ok {
		_, y0, _, _ = g.PanelRect()
	}
	row := m.Y - y0 - 1 // the title row comes first
	if row < 0 || row >= v.bodyH() || v.top+row >= v.total {
		return 0, false
	}
	return v.top + row, true
}

func (v *viewer) click(m tea.Mouse, h app.Host) tea.Cmd {
	v.hover = nil
	i, ok := v.bodyLine(m, h)
	if !ok {
		return nil
	}
	if m.Mod&app.DefMod != 0 {
		if t, ok := v.tokenAt(m, h); ok {
			v.cur, v.selActive, v.dragging = i, false, false
			return v.lookup(h, t)
		}
	}
	v.cur, v.anchor = i, i
	v.selActive, v.dragging, v.dragMoved = false, true, false
	v.clickOK, v.clickRow = false, i
	if t, ok := v.tokenAt(m, h); ok {
		v.clickOK, v.clickCol = true, t.Start
	}
	return nil
}

// request is the lookup for token t in the file on screen.
func (v *viewer) request(t codeview.Token) app.DefRequest {
	return app.DefRequest{Path: v.path, Word: t.Word, Qual: t.Qual, Line: v.cur + 1}
}

// tokenAt is the identifier under a mouse position, if any.
func (v *viewer) tokenAt(m tea.Mouse, h app.Host) (codeview.Token, bool) {
	i, ok := v.bodyLine(m, h)
	if !ok {
		return codeview.Token{}, false
	}
	markup, ok := v.line(i)
	if !ok {
		return codeview.Token{}, false
	}
	x0 := 0
	if g, ok := h.(app.Geometry); ok {
		x0, _, _, _ = g.PanelRect()
	}
	col := m.X - x0 - codeview.GutterWidth(v.total)
	if col < 0 {
		return codeview.Token{}, false
	}
	return codeview.TokenAt(codeview.Plain(markup), col)
}

// WantsMotion implements app.Hoverer: the viewer underlines under the pointer,
// so it needs motion reports with no button held.
func (v *viewer) WantsMotion() bool { return v.loaded && v.err == "" }

// Hover implements app.Hoverer. While alt or ctrl is held, the word under the
// pointer is underlined as the place a click opens; otherwise nothing is. It
// asks the engine nothing and reports a change only when the word changes.
func (v *viewer) Hover(m tea.Mouse, h app.Host) bool {
	var want *codeview.Underline
	if m.Mod&app.DefMod != 0 && v.WantsMotion() && !v.dragging {
		if i, ok := v.bodyLine(m, h); ok {
			if t, ok := v.tokenAt(m, h); ok {
				want = &codeview.Underline{Line: i, Start: t.Start, End: t.End}
			}
		}
	}
	if (v.hover == nil) == (want == nil) && (want == nil || *v.hover == *want) {
		return false
	}
	v.hover = want
	return true
}

// defKey opens the definition of the word on the cursor line, whose markup
// is given: the word last clicked on that line, else the line's first call.
func (v *viewer) defKey(h app.Host, markup string) tea.Cmd {
	text := codeview.Plain(markup)
	var t codeview.Token
	found := false
	if v.clickOK && v.clickRow == v.cur {
		t, found = codeview.TokenAt(text, v.clickCol)
	}
	if !found {
		t, found = codeview.Primary(text)
	}
	if !found {
		return app.Notify("no name on this line to look up")
	}
	return v.lookup(h, t)
}

// lookupDone removes the "looking up" notice once the answer is in.
func (v *viewer) lookupDone() {
	if strings.HasPrefix(v.notice, "looking up ") {
		v.notice = ""
	}
}

// lookup asks for the definition of t, from this file.
func (v *viewer) lookup(h app.Host, t codeview.Token) tea.Cmd {
	v.notice = "looking up " + t.Word + "…"
	return v.hb.lookup(h, v.request(t), true)
}

// drag extends the selection while the button is held, scrolling when the
// pointer leaves the text at the top or bottom.
func (v *viewer) drag(m tea.Mouse, h app.Host) tea.Cmd {
	if !v.dragging {
		return nil
	}
	y0 := 0
	if g, ok := h.(app.Geometry); ok {
		_, y0, _, _ = g.PanelRect()
	}
	row := m.Y - y0 - 1
	switch {
	case row < 0:
		v.top--
		row = 0
	case row >= v.bodyH():
		v.top++
		row = v.bodyH() - 1
	}
	v.clamp()
	v.cur = min(v.top+row, max(v.total-1, 0))
	v.dragMoved, v.selActive = true, true
	return v.ensure()
}

// selRange is the selected span of 0-based lines: from the cursor toward the
// anchor, as far as the lines are loaded, so the span and its text always
// agree. ok is false when nothing is selected or the cursor's line is not
// loaded.
func (v *viewer) selRange() (lo, hi int, ok bool) {
	if !v.selActive || v.path == "" || v.total == 0 {
		return 0, 0, false
	}
	if _, ok := v.line(v.cur); !ok {
		return 0, 0, false
	}
	lo, hi = v.cur, v.cur
	for lo > v.anchor {
		if _, ok := v.line(lo - 1); !ok {
			break
		}
		lo--
	}
	for hi < v.anchor {
		if _, ok := v.line(hi + 1); !ok {
			break
		}
		hi++
	}
	return lo, hi, true
}

// Selection implements app.SelectionProvider: the selected lines of the file.
func (v *viewer) Selection() selection.Selection {
	lo, hi, ok := v.selRange()
	if !ok {
		return selection.Selection{}
	}
	lines := make([]string, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		m, _ := v.line(i)
		lines = append(lines, codeview.Plain(m))
	}
	return selection.Selection{Path: v.path, Side: selection.New, StartLine: lo + 1, EndLine: hi + 1, Text: strings.Join(lines, "\n")}
}

func (v *viewer) View(width, height int, th theme.Theme) []string {
	v.w, v.h = width, height
	v.clamp()
	rows := []string{v.title(width, th)}
	body := max(height-2, 1)
	if msg := v.message(); msg != "" {
		rows = append(rows, centered(msg, width, body, th)...)
	} else {
		lo, hi, sel := v.selRange()
		rows = append(rows, codeview.Render(codeview.Params{
			Width: width, Height: body, Total: v.total, Scroll: v.top, Cursor: v.cur,
			Sel: sel, SelLo: lo, SelHi: hi, Line: v.line, Underline: v.hover,
		}, th)...)
	}
	return append(rows, v.footer(width, th))
}

// message is what to show instead of text, or "" when there is text.
func (v *viewer) message() string {
	switch {
	case v.err != "":
		return "Cannot show " + v.path + ": " + v.err
	case !v.loaded:
		return "Loading…"
	case v.image:
		return "Image file not shown"
	case v.deleted:
		return "This file was deleted; its diff is in the changes list"
	case v.total == 0:
		return "Empty file"
	}
	return ""
}

func centered(text string, width, height int, th theme.Theme) []string {
	rows := make([]string, height)
	blank := theme.Paint(strings.Repeat(" ", width), nil, th.Base, false)
	for i := range rows {
		rows[i] = blank
	}
	text = ansi.Truncate(diffmodel.ExpandTabs(text), width, "…")
	pad := max((width-ansi.StringWidth(text))/2, 0)
	line := strings.Repeat(" ", pad) + text
	rows[height/2] = theme.Paint(line+strings.Repeat(" ", max(width-ansi.StringWidth(line), 0)), th.Subtext, th.Base, false)
	return rows
}

func (v *viewer) title(width int, th theme.Theme) string {
	right := ""
	if v.loaded && v.total > 0 {
		right = fmt.Sprintf("%s  %d lines ", v.lang, v.total)
		right = strings.TrimLeft(right, " ")
	}
	name := ansi.Truncate(" "+diffmodel.ExpandTabs(v.path), max(width-ansi.StringWidth(right)-1, 0), "…")
	gap := strings.Repeat(" ", max(width-ansi.StringWidth(name)-ansi.StringWidth(right), 0))
	return theme.Paint(name+gap+right, th.Text, th.Mantle, true)
}

func (v *viewer) footer(width int, th theme.Theme) string {
	hints := " esc back · V select · e edit · gd or alt+click definition · ⌘P files · ⌘⇧F search"
	right, fg := "", th.Mauve
	sel := v.Selection()
	switch {
	case v.notice != "":
		right, fg = v.notice+" ", th.Peach
	case !sel.Empty():
		right = fmt.Sprintf("%s (%d lines) ", sel.Ref(), sel.Lines())
	case v.loaded && v.total > 0:
		right, fg = fmt.Sprintf("Ln %d/%d ", v.cur+1, v.total), th.Subtext
	}
	right = diffmodel.ExpandTabs(right)
	rw := ansi.StringWidth(right)
	hints = ansi.Truncate(hints, max(width-rw, 0), "…")
	gap := strings.Repeat(" ", max(width-ansi.StringWidth(hints)-rw, 0))
	return theme.Paint(hints+gap, th.Overlay, th.Crust, false) + theme.Paint(right, fg, th.Crust, true)
}

var (
	_ app.Panel             = (*viewer)(nil)
	_ app.InPane            = (*viewer)(nil)
	_ app.SelectionProvider = (*viewer)(nil)
	_ app.Hoverer           = (*viewer)(nil)
)
