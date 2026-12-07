// Package codeview draws source lines with line numbers and syntax colors into
// terminal rows. It renders only the rows that fit the viewport, so the cost
// of a frame does not depend on the size of the file.
//
// Lines arrive in the engine's token markup (HTML-escaped text, each syntax
// token wrapped as <i class=NAME>...</i>); Parse turns one into spans.
package codeview

import (
	"image/color"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

// TabWidth is how many columns a tab stop spans.
const TabWidth = 4

// Span is a run of text with one syntax class ("" for plain text).
type Span struct {
	Text  string
	Class string
}

var (
	unescape = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
	escape   = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

// Parse splits one line of token markup into spans. Markup it does not
// recognise is treated as text, so a malformed line never loses content.
func Parse(markup string) []Span {
	var out []Span
	for len(markup) > 0 {
		i := strings.Index(markup, "<i class=")
		if i < 0 {
			break
		}
		gt := strings.IndexByte(markup[i:], '>')
		end := strings.Index(markup, "</i>")
		if gt < 0 || end < i+gt {
			break
		}
		if i > 0 {
			out = append(out, Span{Text: unescape.Replace(markup[:i])})
		}
		class := strings.Trim(markup[i+len("<i class="):i+gt], `"`)
		out = append(out, Span{Text: unescape.Replace(markup[i+gt+1 : end]), Class: class})
		markup = markup[end+len("</i>"):]
	}
	if markup != "" {
		out = append(out, Span{Text: unescape.Replace(markup)})
	}
	return out
}

// Plain returns a line's text without markup, as the file holds it.
func Plain(markup string) string {
	var b strings.Builder
	for _, s := range Parse(markup) {
		b.WriteString(s.Text)
	}
	return b.String()
}

// Align returns the markup to draw for the lines raw holds: a line's markup
// where its text is that raw line, else the raw line without colors. The
// engine's highlighter breaks lines at a lone carriage return as well as at a
// newline, which pushes the markup of every later line down; raw is cut on
// newlines only, as line numbers count, so it decides what each line says.
func Align(markup, raw []string) []string {
	out := make([]string, len(raw))
	for i, r := range raw {
		if i < len(markup) && Plain(markup[i]) == r {
			out[i] = markup[i]
		} else {
			out[i] = escape.Replace(r)
		}
	}
	return out
}

// ClassColor maps a syntax class to its Catppuccin color; plain text gets the
// theme's text color.
func ClassColor(class string, th theme.Theme) color.Color {
	switch class {
	case "k":
		return th.Mauve
	case "kt", "nc":
		return th.Yellow
	case "na", "nf":
		return th.Blue
	case "nt":
		return th.Mauve
	case "nd", "cp":
		return th.Pink
	case "no", "m":
		return th.Peach
	case "np":
		return th.Teal
	case "nb":
		return th.Red
	case "nv":
		return th.Rosewater
	case "s":
		return th.Green
	case "o":
		return th.Sky
	case "p":
		return th.Subtext
	case "c":
		return th.Overlay
	case "gi":
		return th.Green
	case "gd", "err":
		return th.Red
	case "gh", "gs":
		return th.Lavender
	}
	return th.Text
}

// Params describes one frame.
type Params struct {
	Width, Height int
	Total         int // lines in the file
	Scroll        int // index of the first visible line
	Cursor        int // highlighted line, or -1
	// Selected lines SelLo..SelHi inclusive; Sel is false when none.
	Sel          bool
	SelLo, SelHi int
	// Line returns line i's markup; ok is false while it is not loaded yet.
	Line func(i int) (markup string, ok bool)
	// Underline, when set, underlines display columns Start..End (exclusive)
	// of the text of line Underline.Line: the word that can be opened.
	Underline *Underline
}

// Underline marks one word of one line.
type Underline struct {
	Line       int // 0-based line
	Start, End int // display columns in the text, End exclusive
}

// GutterWidth is the width of the line-number column for a file of total
// lines: the digits plus a one-column margin on each side.
func GutterWidth(total int) int { return len(strconv.Itoa(max(total, 1))) + 2 }

// Render returns Params.Height rows, each exactly Params.Width cells wide.
func Render(p Params, th theme.Theme) []string {
	g := GutterWidth(p.Total)
	out := make([]string, 0, p.Height)
	for y := 0; y < p.Height; y++ {
		i := p.Scroll + y
		if i >= p.Total {
			out = append(out, theme.Paint(strings.Repeat(" ", p.Width), nil, th.Base, false))
			continue
		}
		bg := color.Color(th.Base)
		switch {
		case p.Sel && i >= p.SelLo && i <= p.SelHi:
			bg = th.SelectBg
		case i == p.Cursor:
			bg = th.CursorBg
		}
		numFg := th.GutterFg
		if i == p.Cursor {
			numFg = th.Mauve
		}
		num := strconv.Itoa(i + 1)
		head := theme.Paint(" "+strings.Repeat(" ", g-2-len(num))+num+" ", numFg, bg, i == p.Cursor)
		var body string
		if markup, ok := p.Line(i); ok {
			ul := [2]int{}
			if u := p.Underline; u != nil && u.Line == i {
				ul = [2]int{u.Start, u.End}
			}
			body = lineBody(Parse(markup), p.Width-g, bg, th, ul)
		} else {
			body = theme.Paint(pad("…", p.Width-g), th.Overlay, bg, false)
		}
		out = append(out, ansi.Truncate(head+body, p.Width, ""))
	}
	return out
}

func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(w-ansi.StringWidth(s), 0))
}

// lineBody paints spans into exactly width cells: tabs expanded, other
// control characters dropped, long lines cut with an ellipsis, short ones
// padded with the background.
func lineBody(spans []Span, width int, bg color.Color, th theme.Theme, ul [2]int) string {
	if width <= 0 {
		return ""
	}
	var sb strings.Builder
	col := 0
	full := false
	for _, s := range spans {
		if full {
			break
		}
		var run strings.Builder
		under := false
		// flush paints the gathered run, underlined when it lies in the
		// marked word, so a click target is underlined cell for cell.
		flush := func() {
			if run.Len() == 0 {
				return
			}
			if under {
				sb.WriteString(theme.PaintUnderline(run.String(), ClassColor(s.Class, th), bg, false))
			} else {
				sb.WriteString(theme.Paint(run.String(), ClassColor(s.Class, th), bg, false))
			}
			run.Reset()
		}
		for _, r := range s.Text {
			if r != '\t' && engine.IsControl(r) {
				continue
			}
			w := 1
			ch := string(r)
			if r == '\t' {
				w = TabWidth - col%TabWidth
				ch = strings.Repeat(" ", w)
			} else if cw := ansi.StringWidth(ch); cw != 1 {
				w = cw
			}
			if col+w > width {
				full = true
				break
			}
			if u := col >= ul[0] && col < ul[1] && r != '\t'; u != under {
				flush()
				under = u
			}
			run.WriteString(ch)
			col += w
		}
		flush()
	}
	if full {
		// Trade the last cell for an ellipsis so cut lines are visibly cut.
		cut := ansi.Truncate(sb.String(), width-1, "")
		return cut + theme.Paint("…", th.Overlay, bg, false) + theme.Paint(strings.Repeat(" ", max(width-ansi.StringWidth(cut)-1, 0)), nil, bg, false)
	}
	return sb.String() + theme.Paint(strings.Repeat(" ", width-col), nil, bg, false)
}

// Locate returns the file line shown on viewport row y, if any.
func Locate(p Params, y int) (line int, ok bool) {
	i := p.Scroll + y
	if y < 0 || y >= p.Height || i < 0 || i >= p.Total {
		return 0, false
	}
	return i, true
}
