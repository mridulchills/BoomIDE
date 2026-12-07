// Package diffview draws a diffmodel.Model into terminal rows and maps screen
// positions back to rows. It renders only the rows that fit the viewport, so
// cost is independent of diff size.
package diffview

import (
	"image/color"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/diffmodel"
	"px0/internal/tui/engine"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

// MinSideBySide is the narrowest diff pane that still gives each column room
// to read; narrower panes default to the unified view.
const MinSideBySide = 60

// Params describes one frame.
type Params struct {
	Unified bool
	Width   int
	Height  int
	Scroll  int // index of the first visible row
	// LeftW is the old column's width in the side-by-side view; 0 splits the
	// pane in half. HScroll is how many cells the text is scrolled sideways:
	// both columns share it, so matching lines stay aligned.
	LeftW   int
	HScroll int
	Cursor  int // highlighted row, or -1
	// Selected rows lo..hi (inclusive) on Side; Sel is false when none.
	Sel     bool
	SelLo   int
	SelHi   int
	SelSide selection.Side
	// Underline, when set, underlines one word: the one that can be opened.
	Underline *Underline
}

// Underline marks a word of the text of one cell.
type Underline struct {
	Row        int
	Side       selection.Side // which column, in the side-by-side view
	Start, End int            // display columns in the cell's text, End exclusive
}

// span returns the underlined columns of the cell at row on side, or the
// empty range.
func (u *Underline) span(row int, side selection.Side, unified bool) [2]int {
	if u == nil || u.Row != row || !unified && u.Side != side {
		return [2]int{}
	}
	return [2]int{u.Start, u.End}
}

// Layout holds the column geometry of a frame, shared by Render and Locate.
type Layout struct {
	Unified bool
	Gutter  int // width of one line-number column, including its trailing space
	LeftW   int // side-by-side: width of the left column
	RightW  int // side-by-side: width of the right column
}

// LayoutFor computes the geometry for a model at a pane width, with the two
// side-by-side columns of equal width.
func LayoutFor(m *diffmodel.Model, width int, unified bool) Layout {
	return LayoutWith(m, width, unified, 0)
}

// LayoutWith is LayoutFor with the old column leftW cells wide; 0 means half.
func LayoutWith(m *diffmodel.Model, width int, unified bool, leftW int) Layout {
	g := len(strconv.Itoa(max(m.MaxLine, 1))) + 1
	l := Layout{Unified: unified, Gutter: g}
	if !unified {
		if leftW <= 0 {
			leftW = (width - 1) / 2
		}
		l.LeftW = min(max(leftW, 0), max(width-1, 0))
		l.RightW = max(width-1-l.LeftW, 0)
	}
	return l
}

// MaxScroll is the furthest a pane of the given width can scroll sideways: far
// enough to read the end of the longest line in the narrower column, and of
// the longest hunk header or note.
func MaxScroll(m *diffmodel.Model, width int, unified bool, leftW int) int {
	lay := LayoutWith(m, width, unified, leftW)
	textW := width - 2*lay.Gutter - 2
	if !unified {
		textW = min(lay.LeftW, lay.RightW) - lay.Gutter - 2
	}
	return max(m.MaxText-max(textW, 1), m.MaxWide-width, 0)
}

// Render returns Params.Height rows, each exactly Params.Width cells wide.
func Render(m *diffmodel.Model, p Params, th theme.Theme) []string {
	lay := LayoutWith(m, p.Width, p.Unified, p.LeftW)
	out := make([]string, 0, p.Height)
	n := m.Rows(p.Unified)
	for y := 0; y < p.Height; y++ {
		i := p.Scroll + y
		if i >= n {
			out = append(out, blank(p.Width, th))
			continue
		}
		selected := p.Sel && i >= p.SelLo && i <= p.SelHi
		cursor := i == p.Cursor
		var row string
		if p.Unified {
			row = unifiedRow(m.Uni[i], lay, p.Width, p.HScroll, cursor, selected, p.Underline.span(i, selection.New, true), th)
		} else {
			row = sideRow(m.Side[i], lay, p.Width, p.HScroll, cursor, selected, p.SelSide, p.Underline, i, th)
		}
		// Panes too narrow for their own gutters must still not overflow.
		out = append(out, ansi.Truncate(row, p.Width, ""))
	}
	return out
}

func blank(w int, th theme.Theme) string {
	return theme.Paint(strings.Repeat(" ", w), nil, th.Base, false)
}

// headerRow draws a hunk header; with the cursor on it (where tab, n/N and g
// land) it switches to the bold Mauve cursor accent on the cursor background.
func headerRow(text string, width, off int, cursor bool, th theme.Theme) string {
	t := clip(" "+text, off, width)
	pad := width - ansi.StringWidth(t)
	fg, bg := th.Blue, th.HunkBg
	if cursor {
		fg, bg = th.Mauve, th.CursorBg
	}
	return theme.Paint(t+strings.Repeat(" ", max(pad, 0)), fg, bg, cursor)
}

// noteRow draws a row of note text across the whole pane: yellow for a posted
// review comment, teal for a draft, on a dark wash so it reads apart from code.
func noteRow(text string, kind engine.NoteKind, width, off int, cursor bool, th theme.Theme) string {
	fg := th.Yellow
	if kind == engine.NoteDraft {
		fg = th.Teal
	}
	bg := th.Mantle
	if cursor {
		bg = th.CursorBg
	}
	t := clip(" "+text, off, width)
	return theme.Paint(t+strings.Repeat(" ", max(width-ansi.StringWidth(t), 0)), fg, bg, false)
}

func kindColors(k engine.RowKind, th theme.Theme) (bg, emph, sign color.Color, mark string) {
	switch k {
	case engine.Add:
		return th.AddBg, th.AddEmphBg, th.Green, "+"
	case engine.Del:
		return th.DelBg, th.DelEmphBg, th.Red, "-"
	}
	return th.Base, th.Base, th.Overlay, " "
}

// cell draws one side: gutter, sign and text, exactly width cells.
func cell(c diffmodel.Cell, gutter, width, off int, cursor, selected bool, ul [2]int, th theme.Theme) string {
	if !c.Present {
		return theme.Paint(strings.Repeat(" ", width), nil, th.Mantle, false)
	}
	bg, emph, sign, mark := kindColors(c.Kind, th)
	textBg := bg
	if selected {
		textBg, emph = th.SelectBg, th.Surface2
	}
	num := lineNo(c.Line, gutter)
	numFg := th.GutterFg
	if cursor {
		numFg = th.Mauve
	}
	head := theme.Paint(num, numFg, bg, cursor) + theme.Paint(mark+" ", sign, textBg, true)
	return head + text(c.Text, c.Emph, width-gutter-2, off, textBg, emph, ul, th)
}

func lineNo(n, gutter int) string {
	if n <= 0 {
		return strings.Repeat(" ", gutter)
	}
	s := strconv.Itoa(n)
	return strings.Repeat(" ", max(gutter-1-len(s), 0)) + s + " "
}

func sideRow(r diffmodel.SideRow, lay Layout, width, off int, cursor, selected bool, side selection.Side, u *Underline, row int, th theme.Theme) string {
	if r.Header != "" {
		return headerRow(r.Header, width, off, cursor, th)
	}
	if r.Note != "" {
		return noteRow(r.Note, r.NoteKind, width, off, cursor, th)
	}
	left := cell(r.Left, lay.Gutter, lay.LeftW, off, cursor && side == selection.Old, selected && side == selection.Old, u.span(row, selection.Old, false), th)
	right := cell(r.Right, lay.Gutter, lay.RightW, off, cursor && side == selection.New, selected && side == selection.New, u.span(row, selection.New, false), th)
	div := theme.Paint("│", th.Surface1, th.Base, false)
	return left + div + right
}

func unifiedRow(r diffmodel.UnifiedRow, lay Layout, width, off int, cursor, selected bool, ul [2]int, th theme.Theme) string {
	if r.Header != "" {
		return headerRow(r.Header, width, off, cursor, th)
	}
	if r.Note != "" {
		return noteRow(r.Note, r.NoteKind, width, off, cursor, th)
	}
	bg, emph, sign, mark := kindColors(r.Kind, th)
	textBg := bg
	if selected {
		textBg, emph = th.SelectBg, th.Surface2
	}
	numFg := th.GutterFg
	if cursor {
		numFg = th.Mauve
	}
	nums := lineNo(r.OldLine, lay.Gutter) + lineNo(r.NewLine, lay.Gutter)
	head := theme.Paint(nums, numFg, bg, cursor) + theme.Paint(mark+" ", sign, textBg, true)
	return head + text(r.Text, r.Emph, width-2*lay.Gutter-2, off, textBg, emph, ul, th)
}

// clip returns the part of plain text s that shows at width cells when
// scrolled off cells: "‹" leads it when text is hidden on the left and "›"
// ends it when text is hidden on the right.
func clip(s string, off, width int) string {
	total := ansi.StringWidth(s)
	if off <= 0 && total <= width {
		return s
	}
	if width <= 0 {
		return ""
	}
	lead, start := "", max(off, 0)
	if off > 0 {
		lead, start, width = "‹", off+1, width-1
	}
	more := total > start+width
	if more {
		width--
	}
	body := ""
	if width > 0 {
		body = ansi.Cut(s, start, start+width)
		if ansi.StringWidth(body) > width {
			body = " " + ansi.Cut(s, start+1, start+width)
		}
	}
	if more && width >= 0 {
		body += "›"
	}
	return lead + body
}

// text draws s into exactly width cells, scrolled off cells sideways: padded
// with the background if short, with emphasized spans brighter. A dim "‹"
// marks text hidden on the left and "›" text hidden on the right.
func text(s string, emph []diffmodel.Span, width, off int, bg, emphBg color.Color, ul [2]int, th theme.Theme) string {
	if width <= 0 {
		return ""
	}
	var sb strings.Builder
	total := ansi.StringWidth(s)
	used, start := 0, max(off, 0)
	if off > 0 && total > 0 {
		sb.WriteString(theme.Paint("‹", th.Overlay, bg, false))
		used, start = 1, off+1
	}
	more := total > start+width-used
	limit := width
	if more {
		limit--
	}
	runStart, runEmph, runUnder := -1, false, false
	flush := func(end int) {
		if runStart >= 0 && end > runStart {
			b := bg
			if runEmph {
				b = emphBg
			}
			if runUnder {
				sb.WriteString(theme.PaintUnderline(s[runStart:end], th.Text, b, false))
			} else {
				sb.WriteString(theme.Paint(s[runStart:end], th.Text, b, false))
			}
		}
	}
	end, col := len(s), 0
	tc := 0 // column of the rune in the whole text, before any scrolling
	for i, r := range s {
		w := ansi.StringWidth(string(r))
		under := tc >= ul[0] && tc < ul[1]
		tc += w
		if col < start {
			col += w
			if col > start { // a wide rune straddles the left edge
				gap := max(min(col-start, limit-used), 0)
				sb.WriteString(theme.Paint(strings.Repeat(" ", gap), nil, bg, false))
				used += gap
			}
			continue
		}
		if used+w > limit {
			end = i
			break
		}
		e := inSpan(emph, i)
		if runStart < 0 {
			runStart, runEmph, runUnder = i, e, under
		} else if e != runEmph || under != runUnder {
			flush(i)
			runStart, runEmph, runUnder = i, e, under
		}
		used += w
	}
	flush(end)
	if more && used < width {
		sb.WriteString(theme.Paint("›", th.Overlay, bg, false))
		used++
	}
	if used < width {
		sb.WriteString(theme.Paint(strings.Repeat(" ", width-used), nil, bg, false))
	}
	return sb.String()
}

func inSpan(spans []diffmodel.Span, i int) bool {
	for _, sp := range spans {
		if i >= sp.Start && i < sp.End {
			return true
		}
	}
	return false
}

// Hit is a screen position resolved to a diff row and side.
type Hit struct {
	Row  int
	Side selection.Side
}

// Locate maps a position inside the diff pane (x, y relative to its top-left)
// to a row and side. ok is false below the last row. In the unified view the
// side follows the row: deletions are Old, everything else New.
func Locate(m *diffmodel.Model, p Params, x, y int) (Hit, bool) {
	i := p.Scroll + y
	if y < 0 || i < 0 || i >= m.Rows(p.Unified) {
		return Hit{}, false
	}
	if p.Unified {
		side := selection.New
		if m.Uni[i].Kind == engine.Del && m.Uni[i].Header == "" {
			side = selection.Old
		}
		return Hit{i, side}, true
	}
	lay := LayoutWith(m, p.Width, false, p.LeftW)
	side := selection.New
	if x < lay.LeftW {
		side = selection.Old
	}
	return Hit{i, side}, true
}

// TextHit is a screen position resolved to the code text under it.
type TextHit struct {
	Row  int
	Side selection.Side
	Text string // the cell's text, tabs expanded
	Col  int    // display column in Text, after sideways scrolling
}

// TextAt maps a position inside the diff pane (x, y relative to its top-left)
// to the code text drawn there. ok is false on a header, a note, a blank
// half, a gutter, the scroll markers, and outside the rows.
func TextAt(m *diffmodel.Model, p Params, x, y int) (TextHit, bool) {
	hit, ok := Locate(m, p, x, y)
	if !ok {
		return TextHit{}, false
	}
	lay := LayoutWith(m, p.Width, p.Unified, p.LeftW)
	var txt string
	var x0, w int // where the text starts and how many cells it has
	switch {
	case p.Unified:
		r := m.Uni[hit.Row]
		if r.Header != "" || r.Note != "" {
			return TextHit{}, false
		}
		txt, x0, w = r.Text, 2*lay.Gutter+2, p.Width-2*lay.Gutter-2
	default:
		r := m.Side[hit.Row]
		if r.Header != "" || r.Note != "" {
			return TextHit{}, false
		}
		c, cellX, cellW := r.Right, lay.LeftW+1, lay.RightW
		if hit.Side == selection.Old {
			c, cellX, cellW = r.Left, 0, lay.LeftW
		}
		if !c.Present {
			return TextHit{}, false
		}
		txt, x0, w = c.Text, cellX+lay.Gutter+2, cellW-lay.Gutter-2
	}
	c := x - x0
	if c < 0 || c >= w {
		return TextHit{}, false
	}
	if p.HScroll > 0 && c == 0 {
		return TextHit{}, false // the cell shows the "‹" marker, not text
	}
	col := p.HScroll + c
	if col >= ansi.StringWidth(txt) {
		return TextHit{}, false
	}
	return TextHit{Row: hit.Row, Side: hit.Side, Text: txt, Col: col}, true
}

// Clamp limits head to the hunk that holds anchor, so the rows between them
// never cross a hunk header and a selection stays one contiguous range.
func Clamp(m *diffmodel.Model, unified bool, anchor, head int) int {
	n := m.Rows(unified)
	header := func(i int) bool {
		if unified {
			return m.Uni[i].Header != ""
		}
		return m.Side[i].Header != ""
	}
	for i := max(anchor+1, 0); i <= head && i < n; i++ {
		if header(i) {
			return i - 1
		}
	}
	for i := min(anchor, n-1); i > head && i >= 0; i-- {
		if header(i) {
			return i
		}
	}
	return head
}

// Extract builds the Selection for rows anchor..head (inclusive, either
// order) on side, limited to anchor's hunk (see Clamp). Rows with no line on
// that side (headers, the blank half of a change) are skipped. The result is
// empty when no row qualifies.
func Extract(m *diffmodel.Model, unified bool, anchor, head int, side selection.Side) selection.Selection {
	head = Clamp(m, unified, anchor, head)
	lo, hi := min(anchor, head), max(anchor, head)
	sel := selection.Selection{Path: m.Path, Side: side}
	var lines []string
	add := func(line int, text string) {
		if line <= 0 {
			return
		}
		if sel.StartLine == 0 {
			sel.StartLine = line
		}
		sel.EndLine = line
		lines = append(lines, text)
	}
	n := m.Rows(unified)
	for i := max(lo, 0); i <= hi && i < n; i++ {
		switch {
		case unified:
			r := m.Uni[i]
			if side == selection.Old {
				add(r.OldLine, r.Text)
			} else {
				add(r.NewLine, r.Text)
			}
		case side == selection.Old:
			c := m.Side[i].Left
			if c.Present {
				add(c.Line, c.Text)
			}
		default:
			c := m.Side[i].Right
			if c.Present {
				add(c.Line, c.Text)
			}
		}
	}
	if len(lines) == 0 {
		return selection.Selection{}
	}
	sel.Text = strings.Join(lines, "\n")
	return sel
}
