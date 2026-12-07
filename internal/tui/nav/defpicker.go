package nav

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/diffmodel"
	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

const defRows = 12 // most candidate rows the picker shows

// defPicker lists the places a name is declared when there is more than one,
// best first: path:line and the declaring line, like a search result.
type defPicker struct {
	hb *hub

	word       string
	defs       []engine.Definition
	fromViewer bool
	list       list
	listH      int
}

func newDefPicker(hb *hub) *defPicker { return &defPicker{hb: hb, listH: defRows} }

func (*defPicker) ID() string { return defsID }

// InPane implements app.InPane: the picker is drawn in the diff pane.
func (*defPicker) InPane() bool { return true }

func (p *defPicker) show(word string, defs []engine.Definition, fromViewer bool) {
	p.word, p.defs, p.fromViewer = word, defs, fromViewer
	p.list.reset()
}

// close dismisses the picker and shows what was under it.
func (p *defPicker) close(h app.Host) {
	h.ClosePanel()
	if p.fromViewer {
		h.OpenPanel(viewerID)
	}
}

func (p *defPicker) accept(i int, h app.Host) tea.Cmd {
	if i < 0 || i >= len(p.defs) {
		return nil
	}
	return p.hb.jump(h, p.fromViewer, p.defs[i])
}

func (p *defPicker) Update(msg tea.Msg, h app.Host) tea.Cmd {
	n := len(p.defs)
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		switch msg.Mouse().Button {
		case tea.MouseWheelUp:
			p.list.scroll(-wheelRows, p.listH, n)
		case tea.MouseWheelDown:
			p.list.scroll(wheelRows, p.listH, n)
		}
	case tea.MouseClickMsg:
		m := msg.Mouse()
		if g, ok := h.(app.Geometry); ok && m.Button == tea.MouseLeft {
			x0, y0, w, _ := g.PanelRect()
			row := m.Y - y0 - 1 // the title row comes first
			if m.X >= x0 && m.X < x0+w && row >= 0 && row < p.listH && p.list.top+row < n {
				p.list.cur = p.list.top + row
				return p.accept(p.list.cur, h)
			}
		}
	case tea.KeyPressMsg:
		switch act := p.hb.route(CtxPicker, msg.String()); {
		case act == PickClose || msg.String() == "q":
			p.close(h)
		case act == PickAccept:
			return p.accept(p.list.cur, h)
		case act == PickNext || msg.String() == "j":
			p.list.move(1, n, nil)
		case act == PickPrev || msg.String() == "k":
			p.list.move(-1, n, nil)
		case act == PickPgDown:
			p.list.move(p.listH, n, nil)
		case act == PickPgUp:
			p.list.move(-p.listH, n, nil)
		case msg.String() == "g" || msg.String() == "home":
			p.list.goTo(false, n, nil)
		case msg.String() == "G" || msg.String() == "end":
			p.list.goTo(true, n, nil)
		}
		p.list.ensure(p.listH, n)
	}
	return nil
}

func (p *defPicker) View(width, height int, th theme.Theme) []string {
	p.listH = min(max(height-2, 1), defRows)
	p.list.ensure(p.listH, len(p.defs))
	title := fmt.Sprintf(" %d definitions of %s", len(p.defs), p.word)
	rows := []string{theme.Paint(padTo(ansi.Truncate(title, width, "…"), width), th.Text, th.Mantle, true)}
	for y := 0; y < p.listH; y++ {
		i := p.list.top + y
		if i >= len(p.defs) {
			rows = append(rows, theme.Paint(strings.Repeat(" ", width), nil, th.Mantle, false))
			continue
		}
		rows = append(rows, defRow(p.defs[i], width, i == p.list.cur, th))
	}
	hint := " ⏎ open · j/k move · esc cancel"
	return append(rows, theme.Paint(padTo(ansi.Truncate(hint, width, "…"), width), th.Overlay, th.Mantle, false))
}

func padTo(s string, w int) string { return s + strings.Repeat(" ", max(w-ansi.StringWidth(s), 0)) }

func defRow(d engine.Definition, width int, cursor bool, th theme.Theme) string {
	bg := th.Mantle
	marker := "  "
	if cursor {
		bg, marker = th.CursorBg, "▸ "
	}
	loc := fmt.Sprintf("%s:%d", d.Path, d.Line)
	text := strings.TrimSpace(diffmodel.ExpandTabs(d.Text))
	line := theme.Paint(marker, th.Mauve, bg, true) + theme.Paint(loc, th.Text, bg, cursor)
	room := width - ansi.StringWidth(marker) - ansi.StringWidth(loc) - 2
	if room > 4 && text != "" {
		line += theme.Paint("  "+ansi.Truncate(text, room, "…"), th.Subtext, bg, false)
	}
	line = ansi.Truncate(line, width, "…")
	return line + theme.Paint(strings.Repeat(" ", max(width-ansi.StringWidth(line), 0)), nil, bg, false)
}

var (
	_ app.Panel  = (*defPicker)(nil)
	_ app.InPane = (*defPicker)(nil)
)
