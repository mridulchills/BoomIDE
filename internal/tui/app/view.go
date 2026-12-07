package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/branchgraph"
	"px0/internal/tui/diffview"
	"px0/internal/tui/engine"
	"px0/internal/tui/filelist"
	"px0/internal/tui/keymap"
	"px0/internal/tui/theme"
)

// View implements tea.Model.
func (m *Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	// Motion with no button held is only asked for where something follows
	// the pointer; everywhere else the cheaper button-held mode is enough.
	v.MouseMode = tea.MouseModeCellMotion
	if m.wantsMotion() {
		v.MouseMode = tea.MouseModeAllMotion
	}
	v.BackgroundColor = m.th.Base
	v.ForegroundColor = m.th.Text
	v.WindowTitle = "BoomIDE " + m.meta.Name
	// Super (Cmd) chords arrive only when the terminal reports them via the
	// kitty keyboard protocol; plain terminals keep working with single keys.
	v.KeyboardEnhancements.ReportAlternateKeys = true
	return v
}

func (m *Model) render() string {
	if m.w == 0 || m.h == 0 {
		return ""
	}
	if m.w < 20 || m.h < 5 {
		return "BoomIDE: window too small"
	}
	rows := make([]string, 0, m.h)
	rows = append(rows, m.header())

	list := filelist.Render(m.items, filelist.Params{
		Width: m.lay.listW, Height: m.lay.listH, Scroll: m.fScroll, Cursor: m.cursor, Focused: m.focus == keymap.Files, HScroll: m.fHScroll,
	}, m.th)
	if m.lay.hasGraph() {
		list = append(list, m.graphPane()...)
	}
	var right []string
	if m.paneOpen() {
		right = m.panelPane()
	} else {
		right = m.rightPane()
	}
	sep := theme.Paint("│", m.th.Surface1, m.th.Base, false)
	for y := 0; y < m.lay.bodyH; y++ {
		if m.lay.hasList() {
			rows = append(rows, list[y]+sep+right[y])
		} else {
			rows = append(rows, right[y])
		}
	}
	rows = append(rows, m.footer())

	if m.panel != nil && !m.paneOpen() {
		rows = m.overlay(rows)
	}
	return strings.Join(rows, "\n")
}

// panelPane draws the open in-pane panel where the diff pane is: lay.bodyH
// rows, each diffW wide.
func (m *Model) panelPane() []string {
	th := m.th
	w, h := m.lay.diffW, m.lay.bodyH
	inner := m.panel.View(w, h, th)
	blank := theme.Paint(strings.Repeat(" ", w), nil, th.Base, false)
	rows := make([]string, h)
	for i := range rows {
		rows[i] = blank
		if i < len(inner) {
			line := ansi.Truncate(inner[i], w, "")
			rows[i] = line + theme.Paint(strings.Repeat(" ", max(w-ansi.StringWidth(line), 0)), nil, th.Base, false)
		}
	}
	return rows
}

// graphPane is the branch graph panel under the file list: a title row and
// graphRows rows, each listW wide.
func (m *Model) graphPane() []string {
	w, h := m.lay.listW, m.lay.graphRows()
	g := m.graph
	if !m.gLoaded {
		g = engine.Graph{Reason: "reading…"}
		if m.gFailed != "" {
			g.Reason = m.gFailed
		}
	}
	lines := m.gLines
	if !m.gLoaded {
		lines = branchgraph.Lines(g)
	}
	rows := []string{branchgraph.Header(w, m.focus == keymap.Graph, m.th)}
	return append(rows, branchgraph.Render(g, lines, branchgraph.Params{
		Width: w, Height: h, Scroll: m.gScroll, Cursor: m.gCursor, Focused: m.focus == keymap.Graph,
	}, m.th)...)
}

func (m *Model) header() string {
	th := m.th
	left := theme.Paint(" BoomIDE ", th.Crust, th.Mauve, true)
	name := m.meta.Name
	if name == "" {
		name = "…"
	}
	text := " " + name
	if m.snap.Branch != "" {
		text += "  " + m.snap.Branch
		if m.snap.Ahead > 0 {
			text += fmt.Sprintf(" ↑%d", m.snap.Ahead)
		}
		if m.snap.Behind > 0 {
			text += fmt.Sprintf(" ↓%d", m.snap.Behind)
		}
	}
	right := fmt.Sprintf("%d changed ", len(m.snap.Changes))
	room := m.w - ansi.StringWidth(left) - ansi.StringWidth(right)
	text = ansi.Truncate(text, max(room, 0), "…")
	gap := max(room-ansi.StringWidth(text), 0)
	return left + theme.Paint(text+strings.Repeat(" ", gap)+right, th.Subtext, th.Crust, false)
}

func (m *Model) footer() string {
	th := m.th
	hints := " q quit · ? help · tab focus · v " + map[bool]string{true: "split view", false: "unified view"}[m.effUni] + " · shift+←/→ scroll · < > size"
	right := ""
	switch {
	case m.notice.text != "":
		right = m.noticeText()
	case m.err != "":
		right = theme.Paint(m.err, th.Red, th.Crust, false)
	case !m.selection.Empty():
		right = theme.Paint(fmt.Sprintf("%s (%d lines) ", m.selection.Ref(), m.selection.Lines()), th.Mauve, th.Crust, true)
	}
	rw := ansi.StringWidth(right)
	hints = ansi.Truncate(hints, max(m.w-rw, 0), "…")
	gap := max(m.w-ansi.StringWidth(hints)-rw, 0)
	return theme.Paint(hints+strings.Repeat(" ", gap), th.Overlay, th.Crust, false) + right
}

// rightPane is the diff pane: a title row and lm.diffH rows, each diffW wide.
func (m *Model) rightPane() []string {
	rows := make([]string, 0, m.lay.bodyH)
	rows = append(rows, m.diffTitle())
	body := m.diffBody()
	if body == nil {
		body = m.message("")
	}
	return append(rows, body...)
}

func (m *Model) diffTitle() string {
	th := m.th
	w := m.lay.diffW
	if m.curKey == nil {
		return theme.Paint(strings.Repeat(" ", w), nil, th.Mantle, false)
	}
	stat := ""
	if m.cur != nil && m.cur.model != nil {
		stat = theme.Paint(fmt.Sprintf("+%d ", m.cur.add), th.Green, th.Mantle, true) + theme.Paint(fmt.Sprintf("-%d ", m.cur.del), th.Red, th.Mantle, true)
	}
	statW := ansi.StringWidth(stat)
	name := ansi.Truncate(" "+m.curKey.Path, max(w-statW, 0), "…")
	gap := max(w-ansi.StringWidth(name)-statW, 0)
	return theme.Paint(name+strings.Repeat(" ", gap), th.Text, th.Mantle, true) + stat
}

// diffBody renders the diff rows, or a centered message when there is no diff
// to show; nil means "blank".
func (m *Model) diffBody() []string {
	th := m.th
	switch {
	case m.curKey == nil && m.meta.Name != "" && !m.meta.Ready:
		return m.message("Scanning workspace…")
	case m.curKey == nil && !m.meta.Git && m.meta.Name != "":
		return m.message("Not a git repository")
	case m.curKey == nil && len(m.snap.Changes) == 0:
		return m.message("No changes")
	case m.curKey == nil:
		return nil
	case m.cur == nil:
		return m.message("Loading…")
	case m.cur.err != nil:
		return m.message("Cannot load diff: " + m.cur.err.Error())
	case m.cur.model.Binary:
		return m.message("Binary file not shown")
	case len(m.cur.model.Side) == 0:
		return m.message("No textual changes")
	}
	return diffview.Render(m.cur.model, m.diffParams(), th)
}

// message centers text in a diff-pane-sized block.
func (m *Model) message(text string) []string {
	th := m.th
	w, h := m.lay.diffW, m.lay.diffH
	rows := make([]string, h)
	blank := theme.Paint(strings.Repeat(" ", w), nil, th.Base, false)
	for i := range rows {
		rows[i] = blank
	}
	if h == 0 {
		return rows
	}
	text = ansi.Truncate(text, w, "…")
	pad := max((w-ansi.StringWidth(text))/2, 0)
	line := strings.Repeat(" ", pad) + text
	line += strings.Repeat(" ", max(w-ansi.StringWidth(line), 0))
	rows[h/2] = theme.Paint(line, th.Subtext, th.Base, false)
	return rows
}

// overlay draws the open panel in a bordered box centered over rows.
func (m *Model) overlay(rows []string) []string {
	th := m.th
	if full, ok := m.panel.(Fullscreen); ok && full.Fullscreen() {
		return m.fullscreen(m.panel)
	}
	boxW := min(max(m.w*3/5, 44), m.w-4)
	inner := m.panel.View(boxW-4, m.h-4, th)
	boxH := min(max(len(inner)+2, 5), m.h-2)
	box := make([]string, 0, boxH)
	edge := func(s string) string { return theme.Paint(s, th.Surface2, th.Mantle, false) }
	title := " " + m.panel.ID() + " "
	top := "╭" + title + strings.Repeat("─", max(boxW-2-len(title), 0)) + "╮"
	box = append(box, edge(top))
	for i := 0; i < boxH-2; i++ {
		line := ""
		if i < len(inner) {
			line = inner[i]
		}
		line = ansi.Truncate(line, boxW-4, "")
		pad := strings.Repeat(" ", max(boxW-4-ansi.StringWidth(line), 0))
		box = append(box, edge("│")+theme.Paint("  ", nil, th.Mantle, false)+line+theme.Paint(pad+"  ", nil, th.Mantle, false)+edge("│"))
	}
	box = append(box, edge("╰"+strings.Repeat("─", boxW-2)+"╯"))

	x := (m.w - boxW) / 2
	y := (m.h - boxH) / 2
	m.panelX, m.panelY, m.panelW, m.panelH = x+3, y+1, boxW-4, boxH-2
	for i, b := range box {
		if y+i >= len(rows) {
			break
		}
		row := rows[y+i]
		rows[y+i] = ansi.Cut(row, 0, x) + b + ansi.Cut(row, x+boxW, m.w)
	}
	return rows
}

// fullscreen draws a Fullscreen panel over the whole window.
func (m *Model) fullscreen(p Panel) []string {
	th := m.th
	inner := p.View(m.w, m.h, th)
	m.panelX, m.panelY, m.panelW, m.panelH = 0, 0, m.w, m.h
	blank := theme.Paint(strings.Repeat(" ", m.w), nil, th.Base, false)
	rows := make([]string, m.h)
	for i := range rows {
		rows[i] = blank
		if i < len(inner) {
			rows[i] = ansi.Truncate(inner[i], m.w, "")
		}
	}
	return rows
}
