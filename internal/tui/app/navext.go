package app

import "px0/internal/tui/selection"

// Optional extension surface for panels that act as views: the code viewer,
// the file finder and workspace search. Each is an interface a Panel or the
// Host may implement, so Host and Panel stay as small as they were.

// Fullscreen is implemented by a Panel that wants the whole screen instead of
// a bordered box. It draws everything itself, header and footer included, and
// its View is called with the full window size.
type Fullscreen interface {
	Fullscreen() bool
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

// Location implements Locator.
func (m *Model) Location() (string, int, bool) {
	if m.curKey == nil {
		return "", 0, false
	}
	line := 1
	if m.cur != nil && m.cur.model != nil && m.rows() > 0 {
		if l, _ := m.lineAt(m.dCursor); l > 0 {
			line = l
		}
	}
	return m.curKey.Path, line, true
}

// PanelRect implements Geometry.
func (m *Model) PanelRect() (x, y, w, h int) { return m.panelX, m.panelY, m.panelW, m.panelH }

var (
	_ Locator  = (*Model)(nil)
	_ Geometry = (*Model)(nil)
)
