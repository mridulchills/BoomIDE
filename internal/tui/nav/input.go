package nav

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/theme"
)

// input is a one-line text field: typing, deleting, moving, pasting. It is
// deliberately small; the panels own everything else about their query box.
type input struct {
	text []rune
	pos  int
}

func (in *input) Value() string { return string(in.text) }

func (in *input) Set(s string) {
	in.text = []rune(s)
	in.pos = len(in.text)
}

// insert adds s at the cursor, control characters dropped, and reports
// whether the text changed.
func (in *input) insert(s string) bool {
	rs := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	in.text = append(in.text[:in.pos], append(rs, in.text[in.pos:]...)...)
	in.pos += len(rs)
	return len(rs) > 0
}

// edit applies a key press. changed reports that the text changed; handled
// that the key belonged to the field (so the caller should not act on it).
func (in *input) edit(k tea.KeyPressMsg) (changed, handled bool) {
	if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModMeta) == 0 {
		return in.insert(k.Text), true
	}
	switch k.String() {
	case "backspace":
		if in.pos > 0 {
			in.text = append(in.text[:in.pos-1], in.text[in.pos:]...)
			in.pos--
			return true, true
		}
		return false, true
	case "delete":
		if in.pos < len(in.text) {
			in.text = append(in.text[:in.pos], in.text[in.pos+1:]...)
			return true, true
		}
		return false, true
	case "left":
		in.pos = max(in.pos-1, 0)
		return false, true
	case "right":
		in.pos = min(in.pos+1, len(in.text))
		return false, true
	case "ctrl+a", "home":
		in.pos = 0
		return false, true
	case "ctrl+e", "end":
		in.pos = len(in.text)
		return false, true
	case "ctrl+u":
		changed = in.pos > 0
		in.text = in.text[in.pos:]
		in.pos = 0
		return changed, true
	case "ctrl+w":
		start := in.pos
		for start > 0 && unicode.IsSpace(in.text[start-1]) {
			start--
		}
		for start > 0 && !unicode.IsSpace(in.text[start-1]) {
			start--
		}
		changed = start < in.pos
		in.text = append(in.text[:start], in.text[in.pos:]...)
		in.pos = start
		return changed, true
	}
	return false, false
}

// paste inserts pasted text (newlines become spaces) and reports whether the
// field changed.
func (in *input) paste(s string) bool {
	return in.insert(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s))
}

// view draws the field in width cells: a prompt, the text with a block cursor
// when focused, scrolled so the cursor stays in view.
func (in *input) view(width int, focused bool, th theme.Theme) string {
	prompt := theme.Paint("❯ ", th.Mauve, th.Mantle, true)
	room := max(width-2, 1)
	rs := in.text
	pos := in.pos
	// Scroll horizontally so the cursor cell is visible.
	start := 0
	for ansi.StringWidth(string(rs[start:pos]))+1 > room {
		start++
	}
	rs, pos = rs[start:], pos-start
	before, at, after := string(rs[:pos]), " ", ""
	if pos < len(rs) {
		at, after = string(rs[pos]), string(rs[pos+1:])
	}
	cur := theme.Paint(at, th.Crust, th.Text, false)
	if !focused {
		cur = theme.Paint(at, th.Text, th.Mantle, false)
	}
	body := theme.Paint(before, th.Text, th.Mantle, false) + cur + theme.Paint(after, th.Text, th.Mantle, false)
	body = ansi.Truncate(body, room, "")
	return prompt + body + theme.Paint(strings.Repeat(" ", max(room-ansi.StringWidth(body), 0)), nil, th.Mantle, false)
}
