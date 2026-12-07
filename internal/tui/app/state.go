package app

import (
	"reflect"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/diffmodel"
	"px0/internal/tui/diffview"
	"px0/internal/tui/engine"
	"px0/internal/tui/filelist"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
)

// listHeight is the file list's visible rows.
func (m *Model) listHeight() int { return m.lay.listH }

// applySnapshot installs a new change list. The open file stays open while it
// is still listed; if it vanished (committed, reverted) the nearest file opens
// instead; with nothing open yet the first file opens.
func (m *Model) applySnapshot(s engine.Snapshot) tea.Cmd {
	m.snap = s
	m.items = m.buildItems()
	m.listLong = filelist.Longest(m.items)
	m.clampAll()

	if m.curKey != nil {
		if i := filelist.Index(m.items, *m.curKey); i >= 0 {
			m.cursor = i
			m.fScroll = filelist.EnsureVisible(m.items, m.fScroll, i, m.listHeight())
			return m.loadDiff(*m.curKey)
		}
	}
	// The open file is gone, or nothing was open.
	at := m.cursor
	if m.curKey == nil {
		at = 0
	}
	i := filelist.Nearest(m.items, max(at, 0))
	if i < 0 {
		m.curKey, m.cur, m.cursor = nil, nil, -1
		m.fScroll = 0
		m.clearSelection()
		return nil
	}
	return m.open(i)
}

// open selects the file at item index i and asks for its diff.
func (m *Model) open(i int) tea.Cmd {
	if m.paneOpen() {
		m.panel = nil // a file chosen in the list replaces what the pane shows
	}
	m.cursor = i
	m.fScroll = filelist.EnsureVisible(m.items, m.fScroll, i, m.listHeight())
	k := m.items[i].Change.Key()
	if m.curKey != nil && *m.curKey == k {
		return m.loadDiff(k)
	}
	m.curKey = &k
	m.cur = nil
	m.dScroll, m.dCursor, m.dHScroll = 0, 0, 0
	m.clearSelection()
	return m.loadDiff(k)
}

// applyDiff installs a loaded diff if it is still the one wanted, and only
// disturbs the view when its content actually changed. A failed reload keeps
// the diff already shown.
func (m *Model) applyDiff(d diffMsg) {
	if d.seq <= m.diffAns {
		return // older than an answer already handled
	}
	m.diffAns = d.seq
	if m.curKey == nil || *m.curKey != d.key {
		return // a stale answer for a file no longer open
	}
	if m.cur != nil && m.cur.key == d.key && m.cur.err == nil && (d.err != nil || reflect.DeepEqual(m.cur.raw, d.fd)) {
		return
	}
	l := &loaded{key: d.key, raw: d.fd, err: d.err}
	if d.err == nil {
		l.model = diffmodel.New(d.fd)
		for _, h := range d.fd.Hunks {
			for _, r := range h.Rows {
				switch r.Kind {
				case engine.Add:
					l.add++
				case engine.Del:
					l.del++
				}
			}
		}
	}
	m.cur = l
	m.hover, m.clickOK = nil, false
	m.clearSelection()
	m.syncMode()
	m.clampAll()
}

// rows is the open diff's row count in the mode being drawn.
func (m *Model) rows() int {
	if m.cur == nil || m.cur.model == nil {
		return 0
	}
	return m.cur.model.Rows(m.effUni)
}

// wantUnified is the mode that should be drawn: the reviewer's choice once
// made, otherwise unified only when the pane is too narrow for two columns.
func (m *Model) wantUnified() bool {
	if m.unified != nil {
		return *m.unified
	}
	return m.lay.diffW < diffview.MinSideBySide
}

// syncMode switches the drawn mode if it should change, translating the
// cursor and scroll so the reviewer stays on the same line.
func (m *Model) syncMode() {
	want := m.wantUnified()
	if want == m.effUni {
		return
	}
	if m.cur != nil && m.cur.model != nil {
		line, old := m.lineAt(m.dCursor)
		topLine, topOld := m.lineAt(m.dScroll)
		m.effUni = want
		m.dCursor = m.rowOf(line, old)
		m.dScroll = m.rowOf(topLine, topOld)
	} else {
		m.effUni = want
	}
	m.clearSelection()
}

// lineAt names the source line a row stands for: its new-side line, or its
// old-side line (old = true) for a deletion.
func (m *Model) lineAt(row int) (line int, old bool) {
	mod := m.cur.model
	// Headers have no line; look forward to the first row that has one.
	for i := row; i < mod.Rows(m.effUni); i++ {
		if m.effUni {
			r := mod.Uni[i]
			if r.NewLine > 0 {
				return r.NewLine, false
			}
			if r.OldLine > 0 {
				return r.OldLine, true
			}
			continue
		}
		r := mod.Side[i]
		if r.Right.Present && r.Right.Line > 0 {
			return r.Right.Line, false
		}
		if r.Left.Present && r.Left.Line > 0 {
			return r.Left.Line, true
		}
	}
	return 0, false
}

// rowOf finds the row showing the given line in the mode now drawn.
func (m *Model) rowOf(line int, old bool) int {
	mod := m.cur.model
	if line == 0 {
		return 0
	}
	for i := 0; i < mod.Rows(m.effUni); i++ {
		var l int
		if m.effUni {
			r := mod.Uni[i]
			l = r.NewLine
			if old {
				l = r.OldLine
			}
		} else {
			r := mod.Side[i]
			c := r.Right
			if old {
				c = r.Left
			}
			if c.Present {
				l = c.Line
			}
		}
		if l == line {
			return i
		}
	}
	return 0
}

// clampAll keeps scroll and cursor inside their ranges after anything resized.
func (m *Model) clampAll() {
	n := m.rows()
	m.dCursor = min(max(m.dCursor, 0), max(n-1, 0))
	m.dScroll = min(max(m.dScroll, 0), max(n-m.lay.diffH, 0))
	m.fScroll = min(max(m.fScroll, 0), max(len(m.items)-m.listHeight(), 0))
	m.gScroll = min(max(m.gScroll, 0), max(len(m.gLines)-m.lay.graphRows(), 0))
	m.fHScroll = min(max(m.fHScroll, 0), filelist.MaxScroll(m.listLong, m.lay.listW))
	limit := 0
	if m.cur != nil && m.cur.model != nil {
		limit = diffview.MaxScroll(m.cur.model, m.lay.diffW, m.effUni, m.lay.leftW)
	}
	m.dHScroll = min(max(m.dHScroll, 0), limit)
}

// relayout recomputes the geometry from the window and the reviewer's sizes,
// and keeps the view consistent with it.
func (m *Model) relayout() {
	m.lay = layoutFor(m.w, m.h, m.sz)
	if m.graphWanted() {
		m.lay = m.lay.withGraph(m.sz.graphH)
	}
	if m.lay.listW == 0 && m.focus == keymap.Files {
		m.focus = keymap.Diff // a hidden list cannot hold focus
	}
	if !m.lay.hasGraph() && m.focus == keymap.Graph {
		m.focus = keymap.Files // a hidden graph cannot hold focus
		if !m.lay.hasList() {
			m.focus = keymap.Diff
		}
	}
	m.syncMode()
	m.clampAll()
}

// hscroll scrolls the focused pane sideways by delta cells.
func (m *Model) hscroll(delta int) {
	if m.focus == keymap.Files {
		m.fHScroll += delta
	} else {
		m.dHScroll += delta
	}
	m.clampAll()
}

// hscrollAt scrolls the pane under screen position (x, y) by delta cells.
func (m *Model) hscrollAt(x, y, delta int) {
	switch {
	case m.lay.inList(x, y):
		m.fHScroll += delta
	case m.lay.inDiff(x, y):
		m.dHScroll += delta
	}
	m.clampAll()
}

// hscrollReset scrolls the focused pane back to its first column.
func (m *Model) hscrollReset() {
	if m.focus == keymap.Files {
		m.fHScroll = 0
	} else {
		m.dHScroll = 0
	}
}

// resizeList changes the file list width by delta cells; the list reappears
// first when it was hidden.
func (m *Model) resizeList(delta int) {
	m.setListWidth(m.lay.listW + delta)
}

func (m *Model) setListWidth(w int) {
	m.sz.hidden = false
	m.sz.listW = max(w, 1)
	m.relayout()
}

// toggleList hides or shows the file list.
func (m *Model) toggleList() {
	m.sz.hidden = !m.sz.hidden
	m.relayout()
}

// resizeSplit moves the divider between the old and new columns by delta
// permille of the pane.
func (m *Model) resizeSplit(delta int) {
	m.setSplit(permilleFor(m.lay.diffW, m.lay.leftW) + delta)
}

func (m *Model) setSplit(permille int) {
	m.sz.split = min(max(permille, 1), 999)
	m.relayout()
}

// moveCursor moves the diff cursor by delta rows, scrolling to keep it in
// view and extending the selection when one is being made.
func (m *Model) moveCursor(delta int) {
	m.setCursor(m.dCursor + delta)
}

func (m *Model) setCursor(row int) {
	n := m.rows()
	if n == 0 {
		return
	}
	if m.selActive {
		row = diffview.Clamp(m.cur.model, m.effUni, m.selAnchor, row)
	}
	m.dCursor = min(max(row, 0), n-1)
	switch {
	case m.dCursor < m.dScroll:
		m.dScroll = m.dCursor
	case m.dCursor >= m.dScroll+m.lay.diffH:
		m.dScroll = m.dCursor - m.lay.diffH + 1
	}
	m.clampAll()
	if m.selActive {
		m.selHead = m.dCursor
		m.refreshSelection()
	}
}

// scroll moves the viewport without moving the cursor.
func (m *Model) scroll(delta int) {
	m.dScroll += delta
	m.clampAll()
}

// sideAtCursor is the column the keyboard cursor is on. In the unified view
// it follows the row: deletions are old, everything else new.
func (m *Model) sideAtCursor() selection.Side {
	if m.effUni && m.cur != nil && m.cur.model != nil && m.dCursor < len(m.cur.model.Uni) {
		if m.cur.model.Uni[m.dCursor].Kind == engine.Del {
			return selection.Old
		}
		return selection.New
	}
	return m.dSide
}

func (m *Model) startSelection() {
	m.selActive = true
	m.selAnchor, m.selHead = m.dCursor, m.dCursor
	m.dSide = m.sideAtCursor()
	m.refreshSelection()
}

func (m *Model) clearSelection() {
	m.selActive, m.dragging, m.dragMoved = false, false, false
	m.selection = selection.Selection{}
}

// refreshSelection recomputes the Selection value from the row range.
func (m *Model) refreshSelection() {
	if !m.selActive || m.cur == nil || m.cur.model == nil {
		m.selection = selection.Selection{}
		return
	}
	m.selection = diffview.Extract(m.cur.model, m.effUni, m.selAnchor, m.selHead, m.dSide)
}

// hunkJump moves the cursor to the next (dir > 0) or previous hunk header.
func (m *Model) hunkJump(dir int) {
	if m.cur == nil || m.cur.model == nil {
		return
	}
	hunks := m.cur.model.Hunks(m.effUni)
	if dir > 0 {
		for _, h := range hunks {
			if h > m.dCursor {
				m.setCursor(h)
				return
			}
		}
		return
	}
	for i := len(hunks) - 1; i >= 0; i-- {
		if hunks[i] < m.dCursor {
			m.setCursor(hunks[i])
			return
		}
	}
}

// stepFile opens the file delta positions from the open one.
func (m *Model) stepFile(delta int) tea.Cmd {
	if len(m.items) == 0 {
		return nil
	}
	from := m.cursor
	if from < 0 {
		from = filelist.First(m.items)
	}
	i := filelist.Move(m.items, from, delta)
	if i == m.cursor && m.curKey != nil {
		return nil
	}
	return m.open(i)
}
