// Package branchgraph lays out the branch graph panel: the checked-out branch
// against its base, drawn the way VS Code's Source Control Graph draws it. The
// commits are one list, newest first, in coloured lanes: the branch's own
// commits in one colour, the base's (the commits the branch lacks and the
// history under the merge-base) in another, the upstream's in a third, with the
// lanes splitting where the branch left the base. Ref labels mark the tips.
//
// Like filelist it is pure: it turns an engine.Graph and a viewport into rows,
// and rows back into commits. The app owns the state (cursor, scroll) and the
// reads.
package branchgraph

import (
	"fmt"
	"image/color"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

// Kind says what a line of the panel is.
type Kind int

// The line kinds.
const (
	KindBranch   Kind = iota // branch name, base, ahead and behind
	KindUpstream             // the upstream and how far apart they are
	KindNote                 // a sentence: why there is no graph, nothing ahead
	KindCommit               // one commit
	KindGap                  // "N more commits" of the branch or the base that are not listed
)

// Line is one row of the panel.
type Line struct {
	Kind Kind
	// Commit indexes Graph.Commits: the commit of a KindCommit line, the one a
	// KindGap line follows; -1 otherwise.
	Commit int
}

// Lines flattens a graph into the panel's rows. When the branch's own commits
// or the base's new ones are cut, a gap row follows the last listed one, in its
// lane, on its way to the merge-base.
func Lines(g engine.Graph) []Line {
	if !g.Available {
		return []Line{{Kind: KindNote, Commit: -1}}
	}
	out := []Line{{Kind: KindBranch, Commit: -1}}
	if g.Upstream != "" {
		out = append(out, Line{Kind: KindUpstream, Commit: -1})
	}
	if len(g.Commits) == 0 {
		out = append(out, Line{Kind: KindNote, Commit: -1})
	}
	gap := gaps(g)
	for i := range g.Commits {
		out = append(out, Line{Kind: KindCommit, Commit: i})
		if gap[i] > 0 {
			out = append(out, Line{Kind: KindGap, Commit: i})
		}
	}
	return out
}

// gaps maps a commit to how many commits of its part are left out after it:
// the branch's own past its last listed one (Graph.More) and the base's new
// ones past its last listed one (Graph.Behind minus those listed).
func gaps(g engine.Graph) map[int]int {
	lastOwn, lastIn, listedIn := -1, -1, 0
	for i, c := range g.Commits {
		switch {
		case c.Class == engine.ClassHead:
			lastOwn = i
		case c.Incoming:
			lastIn, listedIn = i, listedIn+1
		}
	}
	out := map[int]int{}
	if lastOwn >= 0 && g.More > 0 {
		out[lastOwn] = g.More
	}
	if lastIn >= 0 && g.Behind > listedIn {
		out[lastIn] = g.Behind - listedIn
	}
	return out
}

// LineOf returns the row showing commit i, or -1.
func LineOf(lines []Line, commit int) int {
	for y, l := range lines {
		if l.Kind == KindCommit && l.Commit == commit {
			return y
		}
	}
	return -1
}

// IndexOf returns the position of the commit with the given hash, or -1.
func IndexOf(g engine.Graph, hash string) int {
	if hash == "" {
		return -1
	}
	for i, c := range g.Commits {
		if c.Hash == hash {
			return i
		}
	}
	return -1
}

// Move returns the commit reached by stepping delta commits from i, clamped
// to the list. From -1 (no cursor) a step down lands on the first commit.
func Move(g engine.Graph, i, delta int) int {
	if len(g.Commits) == 0 {
		return -1
	}
	if i < 0 {
		if delta < 0 {
			return 0
		}
		i = -1
	}
	return min(max(i+delta, 0), len(g.Commits)-1)
}

// EnsureVisible returns a scroll offset that keeps the row of commit i inside
// a viewport of height rows, moving as little as possible. The first commit
// brings the summary rows above it into view too.
func EnsureVisible(lines []Line, scroll, commit, height int) int {
	y := LineOf(lines, commit)
	if height <= 0 || y < 0 {
		return max(min(scroll, len(lines)-height), 0)
	}
	top, bottom := y, y
	if commit == 0 {
		top = 0
	}
	if y == len(lines)-1-trailing(lines) {
		bottom = len(lines) - 1 // the last commit brings the rows after it into view
	}
	if top < scroll {
		scroll = top
	}
	if bottom >= scroll+height {
		scroll = min(bottom-height+1, top)
	}
	return min(max(scroll, 0), max(len(lines)-height, 0))
}

// trailing counts the rows after the last commit (a gap row).
func trailing(lines []Line) int {
	n := 0
	for i := len(lines) - 1; i >= 0 && lines[i].Kind != KindCommit; i-- {
		n++
	}
	return n
}

// Params describes one frame.
type Params struct {
	Width   int
	Height  int
	Scroll  int
	Cursor  int // commit index, or -1
	Focused bool
}

// Locate returns the commit under row y of the panel, if the row is one.
func Locate(lines []Line, scroll, y int) (int, bool) {
	i := scroll + y
	if y < 0 || i < 0 || i >= len(lines) || lines[i].Kind != KindCommit {
		return -1, false
	}
	return lines[i].Commit, true
}

// Header is the panel's title row: the strip the file list ends in, which the
// reviewer drags to resize the panel.
func Header(width int, focused bool, th theme.Theme) string {
	fg := th.Overlay
	if focused {
		fg = th.Mauve
	}
	title := ansi.Truncate(" ⎇ Branch graph", width, "…")
	return pad(theme.Paint(title, fg, th.Surface0, true), width, th.Surface0)
}

func pad(s string, width int, bg color.Color) string {
	if w := ansi.StringWidth(s); w < width {
		s += theme.Paint(strings.Repeat(" ", width-w), nil, bg, false)
	}
	return s
}

// Render returns Params.Height rows, each exactly Params.Width cells wide.
func Render(g engine.Graph, lines []Line, p Params, th theme.Theme) []string {
	out := make([]string, 0, p.Height)
	rows := Layout(g)
	for y := 0; y < p.Height; y++ {
		i := p.Scroll + y
		if i >= len(lines) {
			out = append(out, pad("", p.Width, th.Mantle))
			continue
		}
		out = append(out, row(g, rows, lines[i], p, th))
	}
	return out
}

func row(g engine.Graph, rows []Row, l Line, p Params, th theme.Theme) string {
	bg := th.Mantle
	w := p.Width
	switch l.Kind {
	case KindBranch:
		s := theme.Paint(" "+orHead(g.Name), ClassColor(engine.ClassHead, th), bg, true) +
			theme.Paint(" → ", th.Overlay, bg, false) + theme.Paint(g.Base, ClassColor(engine.ClassBase, th), bg, false) +
			counts(g.Ahead, g.Behind, th, bg)
		return pad(ansi.Truncate(s, w, "…"), w, bg)
	case KindUpstream:
		s := theme.Paint("   upstream ", th.Overlay, bg, false) + theme.Paint(g.Upstream, ClassColor(engine.ClassRemote, th), bg, false)
		if g.UpAhead == 0 && g.UpBehind == 0 {
			s += theme.Paint(" ✓", th.Green, bg, false)
		} else {
			s += counts(g.UpAhead, g.UpBehind, th, bg)
		}
		return pad(ansi.Truncate(s, w, "…"), w, bg)
	case KindNote:
		text := " " + Note(g)
		return pad(ansi.Truncate(theme.Paint(text, th.Subtext, bg, false), w, "…"), w, bg)
	case KindGap:
		what := "base commits"
		if g.Commits[l.Commit].Class == engine.ClassHead {
			what = "commits"
		}
		s := " "
		if l.Commit < len(rows) {
			s += cells(rows[l.Commit].Gap, -1, "", bg, th)
		}
		s += theme.Paint(fmt.Sprintf(" … %d more %s", gaps(g)[l.Commit], what), th.Overlay, bg, false)
		return pad(ansi.Truncate(s, w, "…"), w, bg)
	}
	return commitRow(g, rows, l.Commit, l.Commit == p.Cursor, p, th)
}

func commitRow(g engine.Graph, rows []Row, i int, cursor bool, p Params, th theme.Theme) string {
	c := g.Commits[i]
	bg := th.Mantle
	if cursor {
		bg = th.Surface0
		if p.Focused {
			bg = th.Surface1
		}
	}
	head := " " + Gutter(g, rows, i, bg, th) + " " + theme.Paint(c.Short, th.Yellow, bg, false) + theme.Paint(" ", nil, bg, false)
	for _, l := range Labels(g, c) {
		head += Chip(l, p.Width < wideLabels, th) + theme.Paint(" ", nil, bg, false)
	}
	room := p.Width - ansi.StringWidth(head)
	subject := strings.Join(strings.Fields(engine.StripControl(c.Subject)), " ")
	age, author := ShortAge(c.Date), strings.Join(strings.Fields(engine.StripControl(c.Author)), " ")
	tail := ""
	switch {
	case room >= ansi.StringWidth(subject)+2+len(age)+2+ansi.StringWidth(author) && author != "":
		tail = age + "  " + author
	case room >= ansi.StringWidth(subject)+1+len(age) && age != "":
		tail = age
	case room >= 24 && age != "":
		tail = age
	}
	if tail != "" {
		room -= ansi.StringWidth(tail) + 1
	}
	body := theme.Paint(ansi.Truncate(subject, max(room, 0), "…"), th.Text, bg, cursor)
	line := head + body
	if tail != "" {
		gap := max(p.Width-ansi.StringWidth(line)-ansi.StringWidth(tail)-1, 1)
		line += theme.Paint(strings.Repeat(" ", gap)+tail+" ", th.Overlay, bg, false)
	}
	return pad(ansi.Truncate(line, p.Width, ""), p.Width, bg)
}

// ClassColor is the colour of a history, as VS Code's graph tells its refs
// apart: the branch's own lane in blue, the upstream's in purple, the base's in
// orange.
func ClassColor(c engine.Class, th theme.Theme) color.Color {
	switch c {
	case engine.ClassHead:
		return th.Blue
	case engine.ClassRemote:
		return th.Mauve
	}
	return th.Peach
}

// Gutter draws commit i's lanes from rows, the Layout of g. The node's shape tells the histories apart
// without colour: ● the branch's and the upstream's commits, ○ the base's,
// ◎ a merge.
func Gutter(g engine.Graph, rows []Row, i int, bg color.Color, th theme.Theme) string {
	if i < 0 || i >= len(rows) {
		return ""
	}
	return cells(rows[i].Cells, rows[i].Node, Glyph(g.Commits[i]), bg, th)
}

// cells paints a lane gutter, with glyph as the node in lane node (-1: none).
func cells(cs []Cell, node int, glyph string, bg color.Color, th theme.Theme) string {
	var sb strings.Builder
	for j, cell := range cs {
		ch := string(cell.R)
		bold := false
		if j == 2*node {
			ch, bold = glyph, true
		}
		if cell.R == ' ' {
			sb.WriteString(theme.Paint(ch, nil, bg, false))
			continue
		}
		sb.WriteString(theme.Paint(ch, ClassColor(cell.Class, th), bg, bold))
	}
	return sb.String()
}

// Glyph is the node character of a commit.
func Glyph(c engine.GraphCommit) string {
	switch {
	case c.Merge:
		return "◎"
	case c.Class == engine.ClassBase:
		return "○"
	}
	return "●"
}

// Label is a ref shown on a tip commit.
type Label struct {
	Name  string
	Class engine.Class // head: the branch, remote: its upstream, base: the base
	Here  bool         // the checked-out branch: HEAD points at it
}

// Labels lists the refs whose tip is commit c: the checked-out branch, its
// upstream and the base, in that order.
func Labels(g engine.Graph, c engine.GraphCommit) []Label {
	var out []Label
	if c.Hash == g.Head && g.Head != "" {
		out = append(out, Label{Name: orHead(g.Name), Class: engine.ClassHead, Here: true})
	}
	// An upstream that is the base itself (`git checkout -b feat origin/main`)
	// is labelled once, as the base.
	if c.Hash == g.UpHead && g.UpHead != "" && g.Upstream != "" && g.Upstream != g.Base {
		out = append(out, Label{Name: g.Upstream, Class: engine.ClassRemote})
	}
	if c.Hash == g.BaseHead && g.BaseHead != "" && g.Base != "" {
		out = append(out, Label{Name: g.Base, Class: engine.ClassBase})
	}
	return out
}

// wideLabels is the panel width from which the checked-out branch's label says
// "HEAD →"; narrower panels keep the room for the subject.
const wideLabels = 64

// Chip paints a ref label: its history's colour as the background, so it stays
// legible as a tag when the terminal has no colour (the brackets show it).
func Chip(l Label, compact bool, th theme.Theme) string {
	name := engine.StripControl(l.Name)
	if l.Here && !compact {
		name = "HEAD → " + name
	}
	return theme.Paint("["+name+"]", th.Crust, ClassColor(l.Class, th), true)
}

// Note is the sentence shown instead of commits: why there is no graph, or
// that the branch has nothing the base lacks.
func Note(g engine.Graph) string {
	switch {
	case !g.Available && g.Reason != "":
		return "No graph: " + g.Reason
	case !g.Available:
		return "No graph yet"
	}
	return "No commits ahead of " + g.Base
}

func counts(ahead, behind int, th theme.Theme, bg color.Color) string {
	s := ""
	if ahead > 0 {
		s += theme.Paint(fmt.Sprintf(" ↑%d", ahead), th.Green, bg, false)
	}
	if behind > 0 {
		s += theme.Paint(fmt.Sprintf(" ↓%d", behind), th.Peach, bg, false)
	}
	return s
}

func orHead(name string) string {
	if name == "" {
		return "HEAD"
	}
	return name
}

// ShortAge compacts git's relative dates: "2 hours ago" is "2h", "3 weeks
// ago" "3w", "1 year, 2 months ago" "1y". Text it does not recognize is
// returned unchanged.
func ShortAge(date string) string {
	f := strings.Fields(strings.TrimSuffix(strings.TrimSpace(date), " ago"))
	if len(f) < 2 {
		return date
	}
	unit := strings.TrimSuffix(strings.TrimSuffix(f[1], ","), "s")
	short := map[string]string{"second": "s", "minute": "m", "hour": "h", "day": "d", "week": "w", "month": "mo", "year": "y"}[unit]
	if short == "" {
		return date
	}
	return f[0] + short
}
