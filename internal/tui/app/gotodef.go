package app

import (
	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/codeview"
	"px0/internal/tui/diffview"
	"px0/internal/tui/engine"
	"px0/internal/tui/selection"
)

// Go to definition: the gestures and the hover underline. The lookup itself
// is not here: the app only finds the word and hands it to Config.GoToDef,
// which the navigation feature installs.
//
// A terminal cannot report cmd+click (Ghostty and most terminals never encode
// the super key in a mouse report), so the gestures are alt+click, ctrl+click
// and the keys `gd`. The underline follows the pointer while alt or ctrl is
// held; no modifier-only event exists, so it appears on the first motion.

// DefRequest names a word whose definition the reviewer asked for.
type DefRequest struct {
	Path string // workspace path of the file the word is in
	Word string
	// Qual is the name before a dot: `pkg` in `pkg.Word`; "_" when the dot
	// follows a call or an index.
	Qual string
	// Line is the 1-based line of the word in the file as it is on disk, or 0
	// when that is not known (a word in the old side of a diff). The engine
	// uses it to find which variable a `x.Word` selector starts from.
	Line int
}

// DefFunc handles a definition request: it looks the word up and opens the
// answer. It returns the command that does so off the update loop.
type DefFunc func(h Host, r DefRequest) tea.Cmd

// Hoverer is implemented by a Panel that follows the pointer while no button
// is held, such as the code viewer drawing an underline.
type Hoverer interface {
	// WantsMotion reports whether the panel needs motion with no button
	// held, so the app asks the terminal for it (mouse mode 1003).
	WantsMotion() bool
	// Hover moves the panel's hover state to the pointer and reports whether
	// what the panel draws changed.
	Hover(m tea.Mouse, h Host) bool
}

// DefMod is the set of modifiers that turn a click into go to definition.
const DefMod = tea.ModAlt | tea.ModCtrl

// defState is the app state go to definition needs.
type defState struct {
	hover *diffview.Underline // the word under the pointer, nil for none

	// The last plain click in the diff text, so `gd` can use the word the
	// reviewer clicked on that row.
	clickOK   bool
	clickRow  int
	clickSide selection.Side
	clickCol  int

	// g jumps to the top at once; if d follows, the jump is undone and the
	// definition is opened instead. gMove remembers where g started.
	gMove *gStart
}

type gStart struct{ cursor, scroll int }

// wantsMotion reports whether the screen needs pointer motion with no button
// held: the code viewer, or a diff on screen when definitions can be opened.
func (m *Model) wantsMotion() bool {
	if m.panel != nil {
		h, ok := m.panel.(Hoverer)
		return ok && h.WantsMotion()
	}
	return m.cfg.GoToDef != nil && m.hasDiffRows()
}

// MotionFilter drops pointer motion that changes nothing, before it reaches
// the update loop, so moving the mouse over a screen with hover mode on does
// not redraw it. Install it with tea.WithFilter.
func MotionFilter(model tea.Model, msg tea.Msg) tea.Msg {
	mm, ok := msg.(tea.MouseMotionMsg)
	if !ok || mm.Button != tea.MouseNone {
		return msg
	}
	if m, ok := model.(*Model); ok && !m.hoverMotion(mm.Mouse()) {
		return nil
	}
	return msg
}

// hoverMotion follows the pointer with no button held and reports whether the
// screen has to be redrawn. Calling it again for the same event is harmless.
func (m *Model) hoverMotion(ev tea.Mouse) bool {
	if m.panel != nil {
		if h, ok := m.panel.(Hoverer); ok {
			return h.Hover(ev, m)
		}
		return false
	}
	var want *diffview.Underline
	if m.cfg.GoToDef != nil && ev.Mod&DefMod != 0 && m.lay.inDiff(ev.X, ev.Y) && m.cur != nil && m.cur.model != nil {
		if th, ok := diffview.TextAt(m.cur.model, m.diffParams(), ev.X-m.lay.diffX, ev.Y-m.lay.diffTop); ok {
			if t, ok := codeview.TokenAt(th.Text, th.Col); ok {
				want = &diffview.Underline{Row: th.Row, Side: th.Side, Start: t.Start, End: t.End}
			}
		}
	}
	if (m.hover == nil) == (want == nil) && (want == nil || *m.hover == *want) {
		return false
	}
	m.hover = want
	return true
}

// defClick opens the definition of the word under a modifier click in the
// diff. ok is false when the click is not on an identifier, so the caller
// treats it as an ordinary click.
func (m *Model) defClick(ev tea.Mouse) (tea.Cmd, bool) {
	if m.cfg.GoToDef == nil || ev.Mod&DefMod == 0 || m.cur == nil || m.cur.model == nil || m.curKey == nil {
		return nil, false
	}
	th, ok := diffview.TextAt(m.cur.model, m.diffParams(), ev.X-m.lay.diffX, ev.Y-m.lay.diffTop)
	if !ok {
		return nil, false
	}
	t, ok := codeview.TokenAt(th.Text, th.Col)
	if !ok {
		return nil, false
	}
	m.clearSelection()
	m.dSide = th.Side
	m.setCursor(th.Row)
	m.hover = nil
	return m.cfg.GoToDef(m, DefRequest{Path: m.curKey.Path, Word: t.Word, Qual: t.Qual, Line: m.diskLine(th.Row, th.Side)}), true
}

// noteClick remembers where a plain click landed in the diff text.
func (m *Model) noteClick(ev tea.Mouse) {
	m.clickOK = false
	if m.cur == nil || m.cur.model == nil {
		return
	}
	if th, ok := diffview.TextAt(m.cur.model, m.diffParams(), ev.X-m.lay.diffX, ev.Y-m.lay.diffTop); ok {
		m.clickOK, m.clickRow, m.clickSide, m.clickCol = true, th.Row, th.Side, th.Col
	}
}

// cursorText is the code text on the diff cursor's row and side.
func (m *Model) cursorText() (string, bool) {
	if m.cur == nil || m.cur.model == nil || m.dCursor < 0 || m.dCursor >= m.rows() {
		return "", false
	}
	if m.effUni {
		r := m.cur.model.Uni[m.dCursor]
		return r.Text, r.Header == "" && r.Note == ""
	}
	r := m.cur.model.Side[m.dCursor]
	if r.Header != "" || r.Note != "" {
		return "", false
	}
	c := r.Right
	if m.dSide == selection.Old {
		c = r.Left
	}
	return c.Text, c.Present
}

// defKey opens the definition of the word on the cursor row: the word the
// reviewer last clicked on that row, else the row's first call.
func (m *Model) defKey() tea.Cmd {
	if m.cfg.GoToDef == nil || m.curKey == nil {
		return nil
	}
	text, ok := m.cursorText()
	if !ok {
		return Notify("no code on this line")
	}
	var t codeview.Token
	found := false
	if m.clickOK && m.clickRow == m.dCursor && (m.effUni || m.clickSide == m.dSide) {
		t, found = codeview.TokenAt(text, m.clickCol)
	}
	if !found {
		t, found = codeview.Primary(text)
	}
	if !found {
		return Notify("no name on this line to look up")
	}
	return m.cfg.GoToDef(m, DefRequest{Path: m.curKey.Path, Word: t.Word, Qual: t.Qual, Line: m.diskLine(m.dCursor, m.dSide)})
}

// diskLine is the line number, in the file as it is on disk, of a diff row's
// code on a side; 0 when the row has no such line (a deleted line, or the old
// side of a changed one), because old line numbers do not match the file.
func (m *Model) diskLine(row int, side selection.Side) int {
	if m.cur == nil || m.cur.model == nil || row < 0 {
		return 0
	}
	if m.effUni {
		if row >= len(m.cur.model.Uni) {
			return 0
		}
		return m.cur.model.Uni[row].NewLine
	}
	if row >= len(m.cur.model.Side) {
		return 0
	}
	r := m.cur.model.Side[row]
	if r.Right.Present && (side != selection.Old || r.Left.Kind == engine.Context) {
		return r.Right.Line
	}
	return 0
}
