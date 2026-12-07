package app

import (
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
)

// Optional extension surface for panels that act as views: the code viewer,
// the file finder and workspace search. Each is an interface a Panel or the
// Host may implement, so Host and Panel stay as small as they were.

// Fullscreen is implemented by a Panel that wants the whole screen instead of
// a bordered box. It draws everything itself, header and footer included, and
// its View is called with the full window size.
type Fullscreen interface {
	Fullscreen() bool
}

// InPane is implemented by a Panel that draws in the diff pane only, in place
// of the diff. The file list and the branch graph stay on screen and keep their
// size and their mouse and focus keys: tab, the resize keys and a click on a
// file work as without the panel. The panel gets the keyboard while the diff
// pane has focus and the mouse inside the pane. Its View is called with the
// size of the whole pane, title row included. Opening another file from the
// list closes the panel.
type InPane interface {
	InPane() bool
}

// SelectionProvider is implemented by a Panel that has a selection of its own
// (the code viewer). While such a panel is open, Host.Selection and
// Host.SendSelection use it in place of the diff selection.
type SelectionProvider interface {
	Selection() selection.Selection
}

// Locator is implemented by the Host. It names the file and 1-based line the
// reviewer is looking at: the open diff's file and the line under the cursor.
type Locator interface {
	Location() (path string, line int, ok bool)
}

// Geometry is implemented by the Host. It reports where the open panel's
// content was last drawn, in screen cells, so a panel can turn a mouse
// position into one of its own rows.
type Geometry interface {
	PanelRect() (x, y, w, h int)
}

// RefreshMsg asks the app to re-read the change list and the open diff, for
// example after an external editor changed files. A non-empty Notice is shown
// in the footer as an error. Panels also receive it, so a viewer can reload
// its file.
type RefreshMsg struct{ Notice string }

// navState is the app state the extensions above need.
type navState struct {
	panelX, panelY int
	panelW, panelH int
}

// Location implements Locator. The line is always one of the current file:
// on a row that exists only in the old file (a deletion, or a hunk header
// above one) it is the nearest current-file line after the cursor, or else
// before it.
func (m *Model) Location() (string, int, bool) {
	if m.curKey == nil {
		return "", 0, false
	}
	if n := m.rows(); n > 0 {
		for i := m.dCursor; i < n; i++ {
			if l := m.newLineAt(i); l > 0 {
				return m.curKey.Path, l, true
			}
		}
		for i := min(m.dCursor, n) - 1; i >= 0; i-- {
			if l := m.newLineAt(i); l > 0 {
				return m.curKey.Path, l, true
			}
		}
	}
	return m.curKey.Path, 1, true
}

// newLineAt is the current-file line shown on row i, or 0 when the row has
// none (a header or a line only in the old file).
func (m *Model) newLineAt(i int) int {
	mod := m.cur.model
	if m.effUni {
		return mod.Uni[i].NewLine
	}
	if r := mod.Side[i].Right; r.Present {
		return r.Line
	}
	return 0
}

// PanelRect implements Geometry.
func (m *Model) PanelRect() (x, y, w, h int) {
	if m.paneOpen() {
		return m.lay.diffX, m.lay.bodyTop, m.lay.diffW, m.lay.bodyH
	}
	return m.panelX, m.panelY, m.panelW, m.panelH
}

// paneOpen reports whether the open panel draws in the diff pane only.
func (m *Model) paneOpen() bool {
	p, ok := m.panel.(InPane)
	return ok && p.InPane()
}

// inPane reports whether a screen position is over the diff pane, title row
// included.
func (m *Model) inPane(x, y int) bool {
	return x >= m.lay.diffX && x < m.lay.diffX+m.lay.diffW && y >= m.lay.bodyTop && y < m.lay.bodyTop+m.lay.bodyH
}

// frameAction reports whether a is a layout or focus action that keeps working
// while a panel owns the diff pane.
func frameAction(a keymap.Action) bool {
	switch a {
	case keymap.FocusToggle, keymap.ListNarrow, keymap.ListWiden, keymap.ListToggle, keymap.GraphToggle:
		return true
	}
	return false
}

var (
	_ Locator  = (*Model)(nil)
	_ Geometry = (*Model)(nil)
)
