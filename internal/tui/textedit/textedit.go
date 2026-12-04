// Package textedit is a small multi-line text buffer with a cursor, enough to
// write a commit message: typing, newlines, the arrow keys, home/end and
// deletion. It has no I/O and no terminal knowledge beyond drawing itself.
package textedit

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/theme"
)

// Editor is the buffer. The zero value is an empty editor.
type Editor struct {
	lines    [][]rune
	row, col int
}

// New returns an editor holding text with the cursor at its end.
func New(text string) *Editor {
	e := &Editor{}
	e.SetText(text)
	return e
}

// SetText replaces the content and puts the cursor at its end.
func (e *Editor) SetText(text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	e.lines = nil
	for _, l := range strings.Split(text, "\n") {
		e.lines = append(e.lines, []rune(l))
	}
	e.row = len(e.lines) - 1
	e.col = len(e.lines[e.row])
}

// Text returns the content with lines joined by newlines.
func (e *Editor) Text() string {
	parts := make([]string, len(e.lines))
	for i, l := range e.lines {
		parts[i] = string(l)
	}
	return strings.Join(parts, "\n")
}

// Empty reports whether the buffer holds nothing but whitespace.
func (e *Editor) Empty() bool { return strings.TrimSpace(e.Text()) == "" }

func (e *Editor) ensure() {
	if len(e.lines) == 0 {
		e.lines = [][]rune{{}}
	}
}

// Insert types s at the cursor. Newlines split the line; control characters
// other than newline and tab are dropped, and a tab is four spaces.
func (e *Editor) Insert(s string) {
	e.ensure()
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	for _, r := range s {
		switch {
		case r == '\n':
			line := e.lines[e.row]
			rest := append([]rune(nil), line[e.col:]...)
			e.lines[e.row] = line[:e.col:e.col]
			e.lines = append(e.lines, nil)
			copy(e.lines[e.row+2:], e.lines[e.row+1:])
			e.lines[e.row+1] = rest
			e.row++
			e.col = 0
		case r == '\t':
			e.Insert("    ")
		case r < 0x20 || r == 0x7f:
		default:
			line := e.lines[e.row]
			line = append(line, 0)
			copy(line[e.col+1:], line[e.col:])
			line[e.col] = r
			e.lines[e.row] = line
			e.col++
		}
	}
}

// Press handles a named key (as bubbletea reports it) and says whether the
// editor used it: enter, backspace, delete, left, right, up, down, home, end.
func (e *Editor) Press(key string) bool {
	e.ensure()
	switch key {
	case "enter":
		e.Insert("\n")
	case "backspace":
		switch {
		case e.col > 0:
			line := e.lines[e.row]
			e.lines[e.row] = append(line[:e.col-1], line[e.col:]...)
			e.col--
		case e.row > 0:
			prev := e.lines[e.row-1]
			e.col = len(prev)
			e.lines[e.row-1] = append(prev, e.lines[e.row]...)
			e.lines = append(e.lines[:e.row], e.lines[e.row+1:]...)
			e.row--
		}
	case "delete":
		line := e.lines[e.row]
		switch {
		case e.col < len(line):
			e.lines[e.row] = append(line[:e.col], line[e.col+1:]...)
		case e.row+1 < len(e.lines):
			e.lines[e.row] = append(line, e.lines[e.row+1]...)
			e.lines = append(e.lines[:e.row+1], e.lines[e.row+2:]...)
		}
	case "left":
		switch {
		case e.col > 0:
			e.col--
		case e.row > 0:
			e.row--
			e.col = len(e.lines[e.row])
		}
	case "right":
		switch {
		case e.col < len(e.lines[e.row]):
			e.col++
		case e.row+1 < len(e.lines):
			e.row++
			e.col = 0
		}
	case "up":
		if e.row > 0 {
			e.row--
			e.col = min(e.col, len(e.lines[e.row]))
		}
	case "down":
		if e.row+1 < len(e.lines) {
			e.row++
			e.col = min(e.col, len(e.lines[e.row]))
		}
	case "home":
		e.col = 0
	case "end":
		e.col = len(e.lines[e.row])
	default:
		return false
	}
	return true
}

// Render draws the buffer into exactly height rows of exactly width cells,
// scrolled so the cursor is visible, with the cursor cell inverted.
func (e *Editor) Render(width, height int, th theme.Theme) []string {
	e.ensure()
	if width <= 0 || height <= 0 {
		return nil
	}
	first := max(e.row-height+1, 0)
	x0 := max(e.col-width+2, 0)
	out := make([]string, height)
	for y := range out {
		i := first + y
		if i >= len(e.lines) {
			out[y] = theme.Paint(strings.Repeat(" ", width), nil, th.Mantle, false)
			continue
		}
		line := e.lines[i]
		var cells []string
		for x := x0; x < len(line) && len(cells) < width; x++ {
			cells = append(cells, theme.Paint(string(line[x]), th.Text, th.Mantle, false))
		}
		if i == e.row {
			at := e.col - x0
			if at < len(cells) {
				cells[at] = theme.Paint(string(line[e.col]), th.Mantle, th.Text, false)
			} else if at < width {
				cells = append(cells, theme.Paint(" ", th.Mantle, th.Text, false))
			}
		}
		s := strings.Join(cells, "")
		if w := ansi.StringWidth(s); w < width {
			s += theme.Paint(strings.Repeat(" ", width-w), nil, th.Mantle, false)
		}
		out[y] = s
	}
	return out
}
