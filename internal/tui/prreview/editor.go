package prreview

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/theme"
)

// editor is the small multi-line text box the comment and review panels use.
// It holds text and a cursor, handles the keys a text box needs, and draws
// itself wrapped to a width. It does no I/O.
type editor struct {
	text []rune
	pos  int // cursor, as an index into text
}

// Value returns the text.
func (e *editor) Value() string { return string(e.text) }

// Reset empties the editor.
func (e *editor) Reset() { e.text, e.pos = nil, 0 }

// Insert adds s at the cursor. Line endings become "\n", tabs become spaces,
// and other control characters are dropped, so pasted text cannot corrupt the
// screen.
func (e *editor) Insert(s string) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	var in []rune
	for _, r := range s {
		switch {
		case r == '\t':
			in = append(in, ' ', ' ', ' ', ' ')
		case r == '\n' || !unicode.IsControl(r):
			in = append(in, r)
		}
	}
	e.text = append(e.text[:e.pos], append(in, e.text[e.pos:]...)...)
	e.pos += len(in)
}

// HandleKey applies a key press and reports whether the editor used it.
// Enter, Esc and Tab are left to the panel.
func (e *editor) HandleKey(k tea.KeyPressMsg) bool {
	switch s := k.String(); s {
	case "backspace":
		if e.pos > 0 {
			e.text = append(e.text[:e.pos-1], e.text[e.pos:]...)
			e.pos--
		}
	case "delete":
		if e.pos < len(e.text) {
			e.text = append(e.text[:e.pos], e.text[e.pos+1:]...)
		}
	case "left":
		e.pos = max(e.pos-1, 0)
	case "right":
		e.pos = min(e.pos+1, len(e.text))
	case "home", "ctrl+a":
		e.pos = e.lineStart()
	case "end", "ctrl+e":
		e.pos = e.lineEnd()
	case "ctrl+j", "alt+enter", "shift+enter":
		e.Insert("\n")
	case "ctrl+u":
		e.Reset()
	case "ctrl+w":
		from := e.pos
		for from > 0 && unicode.IsSpace(e.text[from-1]) {
			from--
		}
		for from > 0 && !unicode.IsSpace(e.text[from-1]) {
			from--
		}
		e.text = append(e.text[:from], e.text[e.pos:]...)
		e.pos = from
	default:
		if k.Text == "" || k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) != 0 {
			return false
		}
		e.Insert(k.Text)
	}
	return true
}

func (e *editor) lineStart() int {
	i := e.pos
	for i > 0 && e.text[i-1] != '\n' {
		i--
	}
	return i
}

func (e *editor) lineEnd() int {
	i := e.pos
	for i < len(e.text) && e.text[i] != '\n' {
		i++
	}
	return i
}

// View draws the text wrapped to width, with the cursor as a block. When mask
// is true every character shows as a dot, for secrets.
func (e *editor) View(width int, th theme.Theme, mask bool) []string {
	width = max(width, 2)
	var rows []string
	var line strings.Builder
	used := 0
	flush := func() {
		rows = append(rows, line.String())
		line.Reset()
		used = 0
	}
	put := func(r rune, cursor bool) {
		w := max(ansi.StringWidth(string(r)), 1)
		if used+w > width {
			flush()
		}
		if cursor {
			line.WriteString(theme.Paint(string(r), th.Crust, th.Mauve, false))
		} else {
			line.WriteString(string(r))
		}
		used += w
	}
	for i, r := range e.text {
		if r == '\n' {
			if i == e.pos {
				put(' ', true)
			}
			flush()
			continue
		}
		if mask {
			r = '•'
		}
		put(r, i == e.pos)
	}
	if e.pos == len(e.text) {
		put(' ', true)
	}
	flush()
	return rows
}
