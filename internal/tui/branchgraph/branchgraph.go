// Package branchgraph lays out the branch graph panel: the checked-out branch
// against its base, its commits since the merge-base drawn as one line of
// nodes (newest first), and where it stands against its upstream.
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

// The line kinds, in the order they appear.
const (
	KindBranch   Kind = iota // branch name, base, ahead and behind
	KindUpstream             // the upstream and how far apart they are
	KindNote                 // a sentence: why there is no graph, nothing ahead
	KindCommit               // one commit
	KindMore                 // "N more commits" past the listed ones
	KindBase                 // the merge-base, where the branch meets the base
	KindIncoming             // commits the base has that the branch does not
)

// Line is one row of the panel.
type Line struct {
	Kind   Kind
	Commit int // index into Graph.Commits for KindCommit, else -1
}

// Lines flattens a graph into the panel's rows.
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
	for i := range g.Commits {
		out = append(out, Line{Kind: KindCommit, Commit: i})
	}
	if g.More > 0 {
		out = append(out, Line{Kind: KindMore, Commit: -1})
	}
	out = append(out, Line{Kind: KindBase, Commit: -1})
	if g.Behind > 0 {
		out = append(out, Line{Kind: KindIncoming, Commit: -1})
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
	if commit == len(lines)-1-trailing(lines) {
		bottom = len(lines) - 1 // the last commit brings the merge-base into view
	}
	if top < scroll {
		scroll = top
	}
	if bottom >= scroll+height {
		scroll = max(bottom-height+1, top)
	}
	return min(max(scroll, 0), max(len(lines)-height, 0))
}

// trailing counts the rows after the last commit (the "more" row, the
// merge-base and the incoming count).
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
	for y := 0; y < p.Height; y++ {
		i := p.Scroll + y
		if i >= len(lines) {
			out = append(out, pad("", p.Width, th.Mantle))
			continue
		}
		out = append(out, row(g, lines[i], p, th))
	}
	return out
}

func row(g engine.Graph, l Line, p Params, th theme.Theme) string {
	bg := th.Mantle
	w := p.Width
	switch l.Kind {
	case KindBranch:
		s := theme.Paint(" "+orHead(g.Name), th.Lavender, bg, true) +
			theme.Paint(" → ", th.Overlay, bg, false) + theme.Paint(g.Base, th.Blue, bg, false) +
			counts(g.Ahead, g.Behind, th, bg)
		return pad(ansi.Truncate(s, w, "…"), w, bg)
	case KindUpstream:
		s := theme.Paint("   upstream ", th.Overlay, bg, false) + theme.Paint(g.Upstream, th.Teal, bg, false)
		if g.UpAhead == 0 && g.UpBehind == 0 {
			s += theme.Paint(" ✓", th.Green, bg, false)
		} else {
			s += counts(g.UpAhead, g.UpBehind, th, bg)
		}
		return pad(ansi.Truncate(s, w, "…"), w, bg)
	case KindNote:
		text := " " + Note(g)
		return pad(ansi.Truncate(theme.Paint(text, th.Subtext, bg, false), w, "…"), w, bg)
	case KindMore:
		s := theme.Paint(fmt.Sprintf(" ┊ … %d more", g.More), th.Overlay, bg, false)
		return pad(ansi.Truncate(s, w, "…"), w, bg)
	case KindBase:
		s := theme.Paint(" ◆ ", th.Blue, bg, true) + theme.Paint(g.Base, th.Blue, bg, false) +
			theme.Paint("  merge-base "+short(g.MergeBase), th.Overlay, bg, false)
		return pad(ansi.Truncate(s, w, "…"), w, bg)
	case KindIncoming:
		noun := "commits"
		if g.Behind == 1 {
			noun = "commit"
		}
		s := theme.Paint(fmt.Sprintf("   ↓ %d new %s on %s", g.Behind, noun, g.Base), th.Peach, bg, false)
		return pad(ansi.Truncate(s, w, "…"), w, bg)
	}
	return commitRow(g, l.Commit, l.Commit == p.Cursor, p, th)
}

func commitRow(g engine.Graph, i int, cursor bool, p Params, th theme.Theme) string {
	c := g.Commits[i]
	bg := th.Mantle
	if cursor {
		bg = th.Surface0
		if p.Focused {
			bg = th.Surface1
		}
	}
	glyph, gfg := "●", th.Blue
	switch {
	case c.Merge:
		glyph = "◎"
	}
	if g.Upstream != "" {
		if c.Unpushed {
			gfg = th.Peach
		} else {
			gfg, glyph = th.Green, map[bool]string{true: "◎", false: "○"}[c.Merge]
		}
	}
	head := theme.Paint(" "+glyph+" ", gfg, bg, true) + theme.Paint(c.Short, th.Yellow, bg, false) + theme.Paint(" ", nil, bg, false)
	if i == 0 {
		head += theme.Paint("HEAD ", th.Crust, th.Mauve, true) + theme.Paint(" ", nil, bg, false)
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

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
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
