package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/diffview"
	"px0/internal/tui/engine"
	"px0/internal/tui/filelist"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
)

// key resolves a key press through the keymap and runs the action. While a
// panel is open it owns the keyboard, except that ctrl+c always quits.
func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if m.notice.kind != NoticeBusy {
		m.notice = notice{}
	}
	m.hover = nil
	g := m.gMove
	m.gMove = nil
	if m.panel != nil {
		if k == "ctrl+c" {
			return m.run(keymap.Quit)
		}
		if !m.paneOpen() {
			return m.panel.Update(msg, m)
		}
		// A panel in the diff pane owns the keyboard while the diff pane has
		// focus, except for the focus and layout keys. With focus on the file
		// list or the branch graph the keys are the app's own.
		if m.focus == keymap.Diff {
			if act, ok := m.keys.Lookup(m.focus, k); ok && frameAction(act) {
				return m.run(act)
			}
			return m.panel.Update(msg, m)
		}
	}
	if g != nil && k == "d" && m.focus == keymap.Diff && m.cfg.GoToDef != nil {
		// gd: g already jumped to the top; undo that and open the definition.
		m.setCursor(g.cursor)
		m.dScroll = g.scroll
		m.clampAll()
		return m.defKey()
	}
	act, ok := m.keys.Lookup(m.focus, k)
	if !ok {
		return nil
	}
	if act == keymap.DiffTop && m.focus == keymap.Diff {
		m.gMove = &gStart{m.dCursor, m.dScroll}
	}
	return m.run(act)
}

// run executes an action: configured overrides first, then built-ins, then
// "panel:<id>".
func (m *Model) run(a keymap.Action) tea.Cmd {
	if fn, ok := m.actions[a]; ok {
		return fn(m)
	}
	if id, ok := strings.CutPrefix(string(a), "panel:"); ok {
		m.OpenPanel(id)
		return nil
	}
	half := max(m.lay.diffH/2, 1)
	switch a {
	case keymap.Quit:
		m.cancel()
		return tea.Quit
	case keymap.Help:
		m.OpenPanel("help")
	case keymap.OverlayClose:
		m.ClosePanel()
	case keymap.FocusToggle:
		switch {
		case !m.lay.hasList():
			m.focus = keymap.Diff
		case m.focus == keymap.Files && m.lay.hasGraph():
			m.focus = keymap.Graph
		case m.focus == keymap.Files || m.focus == keymap.Graph:
			m.focus = keymap.Diff
		default:
			m.focus = keymap.Files
		}
	case keymap.GraphToggle:
		return m.toggleGraph()
	case keymap.GraphDown:
		m.moveGraph(1)
	case keymap.GraphUp:
		m.moveGraph(-1)
	case keymap.GraphFirst:
		m.moveGraph(-len(m.graph.Commits))
	case keymap.GraphLast:
		m.moveGraph(len(m.graph.Commits))
	case keymap.GraphPageDown:
		m.moveGraph(max(m.lay.graphRows()-1, 1))
	case keymap.GraphPageUp:
		m.moveGraph(-max(m.lay.graphRows()-1, 1))
	case keymap.GraphOpen:
		return m.openGraphCommit()
	case keymap.GraphBack:
		m.focus = keymap.Files
	case keymap.ViewToggle:
		u := !m.effUni
		m.unified = &u
		m.syncMode()
		m.clampAll()
	case keymap.ScrollLeft:
		m.hscroll(-hStep)
	case keymap.ScrollRight:
		m.hscroll(hStep)
	case keymap.ScrollReset:
		m.hscrollReset()
	case keymap.ListNarrow:
		m.resizeList(-listStep)
	case keymap.ListWiden:
		m.resizeList(listStep)
	case keymap.ListToggle:
		m.toggleList()
	case keymap.SplitOldNarr:
		m.resizeSplit(-splitStep)
	case keymap.SplitOldWide:
		m.resizeSplit(splitStep)
	case keymap.FileNext:
		return m.stepFile(1)
	case keymap.FilePrev:
		return m.stepFile(-1)
	case keymap.ListDown:
		return m.stepFile(1)
	case keymap.ListUp:
		return m.stepFile(-1)
	case keymap.ListFirst:
		if i := filelist.First(m.items); i >= 0 {
			return m.open(i)
		}
	case keymap.ListLast:
		if i := filelist.Last(m.items); i >= 0 {
			return m.open(i)
		}
	case keymap.ListOpen:
		if m.curKey != nil {
			m.focus = keymap.Diff
		}
	case keymap.DiffDown:
		m.moveCursor(1)
	case keymap.DiffUp:
		m.moveCursor(-1)
	case keymap.DiffHalfDown:
		m.moveCursor(half)
	case keymap.DiffHalfUp:
		m.moveCursor(-half)
	case keymap.DiffPageDown:
		m.moveCursor(max(m.lay.diffH-1, 1))
	case keymap.DiffPageUp:
		m.moveCursor(-max(m.lay.diffH-1, 1))
	case keymap.DiffTop:
		m.setCursor(0)
	case keymap.DiffBottom:
		m.setCursor(m.rows() - 1)
	case keymap.HunkNext:
		m.hunkJump(1)
	case keymap.HunkPrev:
		m.hunkJump(-1)
	case keymap.SideOld:
		m.setSide(selection.Old)
	case keymap.SideNew:
		m.setSide(selection.New)
	case keymap.SelectToggle:
		if m.selActive {
			m.clearSelection()
		} else {
			m.startSelection()
		}
	case keymap.DiffBack:
		if m.selActive {
			m.clearSelection()
		} else if m.lay.hasList() {
			m.focus = keymap.Files
		}
	}
	return nil
}

func (m *Model) setSide(s selection.Side) {
	if m.effUni {
		return // the unified view has one column
	}
	m.dSide = s
	if m.selActive {
		m.refreshSelection()
	}
}

// hasDiffRows reports whether a diff is drawn, so its column divider exists.
func (m *Model) hasDiffRows() bool {
	return m.cur != nil && m.cur.model != nil && !m.cur.model.Binary && len(m.cur.model.Side) > 0
}

// diffParams is the frame description shared by rendering and hit-testing.
func (m *Model) diffParams() diffview.Params {
	p := diffview.Params{Unified: m.effUni, Width: m.lay.diffW, Height: m.lay.diffH, Scroll: m.dScroll, LeftW: m.lay.leftW, HScroll: m.dHScroll, Cursor: -1}
	if m.focus == keymap.Diff || m.selActive {
		p.Cursor = m.dCursor
	}
	if m.selActive {
		p.Sel, p.SelLo, p.SelHi, p.SelSide = true, min(m.selAnchor, m.selHead), max(m.selAnchor, m.selHead), m.dSide
	}
	p.Underline = m.hover
	return p
}

func (m *Model) click(ev tea.Mouse) tea.Cmd {
	if ev.Button != tea.MouseLeft || (m.panel != nil && !m.paneOpen()) {
		return nil
	}
	m.hover = nil
	if m.paneOpen() && m.inPane(ev.X, ev.Y) {
		m.focus = keymap.Diff // the panel handles the click itself
		return nil
	}
	switch {
	case m.lay.onListDivider(ev.X, ev.Y):
		m.divDrag = listDivider
	case m.lay.onGraphDivider(ev.X, ev.Y):
		m.divDrag = graphDivider
	case m.lay.inGraph(ev.X, ev.Y):
		return m.graphClick(ev.Y)
	case !m.effUni && m.hasDiffRows() && m.lay.onColDivider(ev.X, ev.Y):
		m.divDrag = colDivider
	case m.lay.inList(ev.X, ev.Y):
		m.focus = keymap.Files
		if i, ok := filelist.Locate(m.items, m.fScroll, ev.Y-m.lay.bodyTop); ok {
			return m.open(i)
		}
	case m.lay.inDiff(ev.X, ev.Y):
		m.focus = keymap.Diff
		if m.cur == nil || m.cur.model == nil {
			return nil
		}
		if cmd, ok := m.defClick(ev); ok {
			return cmd
		}
		m.noteClick(ev)
		hit, ok := diffview.Locate(m.cur.model, m.diffParams(), ev.X-m.lay.diffX, ev.Y-m.lay.diffTop)
		if !ok {
			return nil
		}
		m.clearSelection()
		m.dSide = hit.Side
		m.setCursor(hit.Row)
		m.dragging = true
		m.selAnchor, m.selHead = hit.Row, hit.Row
	}
	return nil
}

// drag extends the selection while the button is held, scrolling when the
// pointer leaves the pane at the top or bottom.
func (m *Model) drag(ev tea.Mouse) {
	switch m.divDrag {
	case listDivider:
		m.setListWidth(ev.X)
		return
	case colDivider:
		m.setSplit(permilleFor(m.lay.diffW, ev.X-m.lay.diffX))
		return
	case graphDivider:
		m.setGraphHeight(ev.Y)
		return
	}
	if !m.dragging || m.cur == nil || m.cur.model == nil {
		return
	}
	y := ev.Y - m.lay.diffTop
	switch {
	case y < 0:
		m.scroll(-1)
		y = 0
	case y >= m.lay.diffH:
		m.scroll(1)
		y = m.lay.diffH - 1
	}
	p := m.diffParams()
	hit, ok := diffview.Locate(m.cur.model, p, 0, y)
	if !ok {
		// Past the last row: extend to it.
		hit.Row = m.rows() - 1
	}
	m.dragMoved = true
	m.selActive = true
	m.selHead = diffview.Clamp(m.cur.model, m.effUni, m.selAnchor, hit.Row)
	m.dCursor = m.selHead
	m.refreshSelection()
}

func (m *Model) release() {
	m.divDrag = noDivider
	if !m.dragging {
		return
	}
	m.dragging = false
	if !m.dragMoved {
		m.selActive = false
	}
	m.dragMoved = false
}

func (m *Model) wheel(ev tea.Mouse) {
	if m.panel != nil && (!m.paneOpen() || m.inPane(ev.X, ev.Y)) {
		return // the panel scrolls itself
	}
	m.hover = nil
	d := wheelStep
	switch ev.Button {
	case tea.MouseWheelUp:
		d = -wheelStep
	case tea.MouseWheelDown:
	case tea.MouseWheelLeft:
		m.hscrollAt(ev.X, ev.Y, -wheelHStep)
		return
	case tea.MouseWheelRight:
		m.hscrollAt(ev.X, ev.Y, wheelHStep)
		return
	default:
		return
	}
	if ev.Mod&tea.ModShift != 0 { // shift+wheel scrolls sideways
		m.hscrollAt(ev.X, ev.Y, d/wheelStep*wheelHStep)
		return
	}
	switch {
	case m.lay.inList(ev.X, ev.Y):
		m.fScroll += d
		m.clampAll()
	case m.lay.inGraph(ev.X, ev.Y):
		m.gScroll += d
		m.clampAll()
	case m.lay.inDiff(ev.X, ev.Y):
		m.scroll(d)
	}
}

// Host implementation.

// Selection implements Host.
func (m *Model) Selection() selection.Selection {
	if sp, ok := m.panel.(SelectionProvider); ok {
		return sp.Selection()
	}
	return m.selection
}

// Current implements Host.
func (m *Model) Current() (engine.Change, bool) {
	if m.curKey == nil {
		return engine.Change{}, false
	}
	return m.snap.Find(*m.curKey)
}

// Snapshot implements Host.
func (m *Model) Snapshot() engine.Snapshot { return m.snap }

// OpenPanel implements Host. A panel that draws in the diff pane takes the
// focus.
func (m *Model) OpenPanel(id string) {
	if p, ok := m.panels[id]; ok {
		m.panel = p
		if m.paneOpen() {
			m.focus = keymap.Diff
		}
	}
}

// ClosePanel implements Host.
func (m *Model) ClosePanel() { m.panel = nil }

// SendSelection implements Host.
func (m *Model) SendSelection() error { return m.SendToAgent(m.Selection(), "") }

// SendToAgent implements Host.
func (m *Model) SendToAgent(sel selection.Selection, comment string) error {
	return m.sink.Send(sel, comment)
}

var _ Host = (*Model)(nil)
