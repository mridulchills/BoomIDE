// Package handoff is the "send to agent" feature of the terminal UI: the key
// `a` asks for a comment on the selected lines and sends both to the coding
// agent through the app's selection.Sink.
//
// It is built only from the app's extension points (a keymap binding, an
// action and a panel), so the core views know nothing about it. Install wires
// it into an app.Config.
package handoff

import (
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

const (
	// Key sends the selection to the agent.
	Key = "a"
	// Action is the keymap action Install binds Key to.
	Action keymap.Action = "agent.send"
	// PanelID is the comment prompt's panel id; its title is shown on screen.
	PanelID = "send-to-agent"

	noSelection = "Select lines first (drag, or V then j/k), then press a"
)

// Install adds the feature to cfg: the key, its action and the comment panel.
// cfg.Keys is created from the defaults when nil.
func Install(cfg *app.Config) {
	if cfg.Keys == nil {
		cfg.Keys = keymap.Default()
	}
	cfg.Keys.Register(keymap.Binding{Keys: []string{Key}, Action: Action, Context: keymap.Global,
		Help: "send the selection and a comment to the agent"})
	p := &prompt{}
	cfg.Panels = append(cfg.Panels, p)
	if cfg.Actions == nil {
		cfg.Actions = map[keymap.Action]app.ActionFunc{}
	}
	cfg.Actions[Action] = p.open
}

// prompt is the comment box. It is a single line; Enter sends, Esc cancels.
type prompt struct {
	sel  selection.Selection // what was selected when the box opened
	text []rune
	pos  int // cursor, as an index into text
}

func (*prompt) ID() string { return PanelID }

// open is the action behind the key: with nothing selected it explains how to
// select, otherwise it opens the box for the current selection.
func (p *prompt) open(h app.Host) tea.Cmd {
	sel := h.Selection()
	if sel.Empty() {
		return app.Notify(noSelection)
	}
	p.sel, p.text, p.pos = sel, nil, 0
	h.OpenPanel(PanelID)
	return nil
}

// Update implements app.Panel.
func (p *prompt) Update(msg tea.Msg, h app.Host) tea.Cmd {
	switch m := msg.(type) {
	case tea.PasteMsg:
		p.insert(m.Content)
	case tea.KeyPressMsg:
		return p.key(m, h)
	}
	return nil
}

func (p *prompt) key(m tea.KeyPressMsg, h app.Host) tea.Cmd {
	switch k := m.String(); k {
	case "esc":
		h.ClosePanel()
	case "enter":
		h.ClosePanel()
		if err := h.SendToAgent(p.sel, strings.TrimSpace(string(p.text))); err != nil {
			return app.NotifyError(upperFirst(err.Error()))
		}
		return app.Notify("Sent " + p.sel.Ref() + ". Press Enter in the agent pane")
	case "left":
		p.pos = max(p.pos-1, 0)
	case "right":
		p.pos = min(p.pos+1, len(p.text))
	case "home", "ctrl+a":
		p.pos = 0
	case "end", "ctrl+e":
		p.pos = len(p.text)
	case "backspace":
		if p.pos > 0 {
			p.text = append(p.text[:p.pos-1], p.text[p.pos:]...)
			p.pos--
		}
	case "delete":
		if p.pos < len(p.text) {
			p.text = append(p.text[:p.pos], p.text[p.pos+1:]...)
		}
	case "ctrl+u":
		p.text, p.pos = p.text[p.pos:], 0
	case "ctrl+w":
		start := p.pos
		for start > 0 && p.text[start-1] == ' ' {
			start--
		}
		for start > 0 && p.text[start-1] != ' ' {
			start--
		}
		p.text = append(p.text[:start], p.text[p.pos:]...)
		p.pos = start
	default:
		p.insert(m.Text)
	}
	return nil
}

// insert adds typed or pasted text at the cursor. Line breaks become spaces:
// the comment is one line.
func (p *prompt) insert(s string) {
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s)
	rs := []rune(s)
	if len(rs) == 0 {
		return
	}
	tail := append([]rune(nil), p.text[p.pos:]...)
	p.text = append(append(p.text[:p.pos], rs...), tail...)
	p.pos += len(rs)
}

// View implements app.Panel.
func (p *prompt) View(width, height int, th theme.Theme) []string {
	lines := []string{
		theme.Paint(ansi.Truncate(p.sel.Ref(), width, "…"), th.Mauve, nil, true),
		theme.Paint(plural(p.sel.Lines(), "line")+" selected"+sideNote(p.sel), th.Subtext, nil, false),
		"",
		theme.Paint("Comment (optional):", th.Subtext, nil, false),
		p.field(width, th),
		"",
		theme.Paint("enter send · esc cancel", th.Overlay, nil, false),
	}
	return lines[:min(len(lines), max(height, 0))]
}

// field draws the text with a block cursor, scrolled so the cursor shows.
func (p *prompt) field(width int, th theme.Theme) string {
	room := max(width-2, 1) // "> " prefix
	start := max(p.pos-room+1, 0)
	end := min(start+room, len(p.text))
	before := string(p.text[start:p.pos])
	at, after := " ", ""
	if p.pos < len(p.text) {
		at = string(p.text[p.pos])
		after = string(p.text[p.pos+1 : end])
	}
	return theme.Paint("> ", th.Mauve, nil, true) + before + theme.Paint(at, th.Crust, th.Text, false) + after
}

func sideNote(s selection.Selection) string {
	if s.Side == selection.Old {
		return " (old version)"
	}
	return ""
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// upperFirst capitalizes the first letter: Go error strings are lower case,
// footer messages read as sentences.
func upperFirst(s string) string {
	for i, r := range s {
		return string(unicode.ToUpper(r)) + s[i+len(string(r)):]
	}
	return s
}
