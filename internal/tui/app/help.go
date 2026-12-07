package app

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/keymap"
	"px0/internal/tui/theme"
)

// helpPanel lists the keymap's documented bindings. It is generated from the
// same table that drives the keys, so it cannot drift from them.
type helpPanel struct {
	keys   *keymap.Map
	defs   bool // go to definition is on: say how to use it
	offset int
	total  int // lines in the full text, from the last View
	page   int // visible lines, from the last View
}

func (*helpPanel) ID() string { return "help" }

func (p *helpPanel) Update(msg tea.Msg, h Host) tea.Cmd {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch act, _ := p.keys.Lookup(keymap.Overlay, k.String()); act {
		case keymap.OverlayClose:
			p.offset = 0
			h.ClosePanel()
		case keymap.OverlayDown:
			p.offset = min(p.offset+1, max(p.total-p.page, 0))
		case keymap.OverlayUp:
			p.offset = max(p.offset-1, 0)
		}
	}
	return nil
}

var sectionTitle = map[keymap.Context]string{
	keymap.Global: "Anywhere",
	keymap.Files:  "File list",
	keymap.Diff:   "Diff",
	keymap.Graph:  "Branch graph",
}

func (p *helpPanel) View(width, height int, th theme.Theme) []string {
	var lines []string
	order := []keymap.Context{keymap.Global, keymap.Files, keymap.Graph, keymap.Diff}
	for _, c := range p.keys.Contexts() {
		if c != keymap.Overlay && !slices.Contains(order, c) {
			order = append(order, c) // contexts that later features registered
		}
	}
	for _, sec := range p.keys.Help(order...) {
		title := sectionTitle[sec.Context]
		if title == "" {
			title = p.keys.Title(sec.Context)
		}
		if title == "" {
			title = string(sec.Context)
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, theme.Paint(title, th.Lavender, nil, true))
		keyW := 0
		for _, b := range sec.Bindings {
			keyW = max(keyW, ansi.StringWidth(keymap.Label(b)))
		}
		for _, b := range sec.Bindings {
			label := keymap.Label(b)
			row := "  " + theme.Paint(label, th.Mauve, nil, false) +
				strings.Repeat(" ", keyW-ansi.StringWidth(label)+2) + b.Help
			lines = append(lines, ansi.Truncate(row, width, "…"))
		}
	}
	lines = append(lines, "", theme.Paint("Mouse: click a file, wheel to scroll (shift+wheel sideways), drag over diff lines to select, drag a divider to resize.", th.Subtext, nil, false))
	if p.defs {
		for _, l := range []string{
			"Definitions: alt+click or ctrl+click a word, or gd on a line.",
			"Hold alt or ctrl and move the pointer to underline what a click opens.",
			"cmd+click is not possible: a terminal never reports cmd with the mouse.",
		} {
			lines = append(lines, theme.Paint(l, th.Subtext, nil, false))
		}
	}
	p.total, p.page = len(lines), height
	if len(lines) > height {
		p.offset = min(p.offset, len(lines)-height)
		lines = lines[p.offset : p.offset+height]
	}
	return lines
}
