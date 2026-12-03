// Package filelist lays out the changed-files panel: group headings with
// status-lettered files beneath them. Like diffview it is pure: it turns a
// snapshot and a viewport into rows, and rows back into items.
package filelist

import (
	"image/color"
	"path"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

// Item is one row of the panel: a group heading or a changed file.
type Item struct {
	Header bool
	Group  engine.Group
	Count  int           // headings only: files in the group
	Title  string        // headings only: replaces the group's name when set
	Change engine.Change // files only
}

// Items flattens a snapshot into rows, omitting empty groups.
func Items(s engine.Snapshot) []Item {
	var out []Item
	for _, g := range engine.Groups {
		n := s.Count(g)
		if n == 0 {
			continue
		}
		out = append(out, Item{Header: true, Group: g, Count: n})
		for _, c := range s.Changes {
			if c.Group == g {
				out = append(out, Item{Group: g, Change: c})
			}
		}
	}
	return out
}

// Titled flattens an arbitrary list of files under one heading called title.
// The app uses it for views that are not the working-tree changes, such as one
// commit's files; every change should carry the same group.
func Titled(title string, g engine.Group, changes []engine.Change) []Item {
	out := make([]Item, 0, len(changes)+1)
	out = append(out, Item{Header: true, Group: g, Count: len(changes), Title: title})
	for _, c := range changes {
		out = append(out, Item{Group: g, Change: c})
	}
	return out
}

// Index returns the position of the file with key k, or -1.
func Index(items []Item, k engine.Key) int {
	for i, it := range items {
		if !it.Header && it.Change.Key() == k {
			return i
		}
	}
	return -1
}

// Move returns the file row reached by stepping delta file rows from i,
// skipping headings and clamping at the ends. It returns i unchanged when
// there are no file rows.
func Move(items []Item, i, delta int) int {
	step := 1
	if delta < 0 {
		step = -1
	}
	for ; delta != 0; delta -= step {
		j := i + step
		for j >= 0 && j < len(items) && items[j].Header {
			j += step
		}
		if j < 0 || j >= len(items) {
			break
		}
		i = j
	}
	return i
}

// First returns the first file row, or -1.
func First(items []Item) int {
	for i, it := range items {
		if !it.Header {
			return i
		}
	}
	return -1
}

// Last returns the last file row, or -1.
func Last(items []Item) int {
	for i := len(items) - 1; i >= 0; i-- {
		if !items[i].Header {
			return i
		}
	}
	return -1
}

// Nearest returns the file row closest to position i, preferring later rows;
// it is how the cursor lands when the selected file leaves the list.
func Nearest(items []Item, i int) int {
	i = min(max(i, 0), len(items)-1)
	for d := 0; d < len(items); d++ {
		for _, j := range []int{i + d, i - d} {
			if j >= 0 && j < len(items) && !items[j].Header {
				return j
			}
		}
	}
	return -1
}

// EnsureVisible returns a scroll offset that keeps row cursor inside a
// viewport of height rows, moving as little as possible. A file row whose
// heading sits just above it brings the heading into view too.
func EnsureVisible(items []Item, scroll, cursor, height int) int {
	if height <= 0 || cursor < 0 {
		return 0
	}
	top := cursor
	if cursor > 0 && items[cursor-1].Header {
		top = cursor - 1
	}
	if top < scroll {
		scroll = top
	}
	if cursor >= scroll+height {
		scroll = cursor - height + 1
	}
	return max(scroll, 0)
}

// Params describes one frame.
type Params struct {
	Width   int
	Height  int
	Scroll  int
	Cursor  int // item index of the selected file, or -1
	Focused bool
}

// Render returns Params.Height rows, each exactly Params.Width cells wide.
func Render(items []Item, p Params, th theme.Theme) []string {
	out := make([]string, 0, p.Height)
	for y := 0; y < p.Height; y++ {
		i := p.Scroll + y
		switch {
		case i >= len(items):
			out = append(out, theme.Paint(strings.Repeat(" ", p.Width), nil, th.Mantle, false))
		case items[i].Header:
			out = append(out, header(items[i], p.Width, th))
		default:
			out = append(out, file(items[i].Change, p.Width, i == p.Cursor, p.Focused, th))
		}
	}
	return out
}

func pad(s string, width int, bg color.Color, th theme.Theme) string {
	if w := ansi.StringWidth(s); w < width {
		s += theme.Paint(strings.Repeat(" ", width-w), nil, bg, false)
	}
	return s
}

func header(it Item, width int, th theme.Theme) string {
	name := it.Title
	if name == "" {
		name = it.Group.String()
	}
	t := ansi.Truncate("▾ "+name+" "+strconv.Itoa(it.Count), width, "…")
	return pad(theme.Paint(t, th.Lavender, th.Mantle, true), width, th.Mantle, th)
}

// StatusColor picks the letter's color.
func StatusColor(st string, th theme.Theme) color.Color {
	switch st {
	case "A":
		return th.Green
	case "D", "!":
		return th.Red
	case "R", "C":
		return th.Mauve
	case "U":
		return th.Teal
	}
	return th.Yellow
}

func file(c engine.Change, width int, cursor, focused bool, th theme.Theme) string {
	bg := th.Mantle
	if cursor {
		bg = th.Surface0
		if focused {
			bg = th.Surface1
		}
	}
	st := c.Status
	if st == "" {
		st = "M"
	}
	head := theme.Paint("  "+st+" ", StatusColor(st, th), bg, true)
	room := width - 4
	if room <= 0 {
		return pad(ansi.Truncate(head, width, ""), width, bg, th)
	}
	name := path.Base(c.Path)
	dir := path.Dir(c.Path)
	nameT := ansi.Truncate(name, room, "…")
	body := theme.Paint(nameT, th.Text, bg, cursor)
	if left := room - ansi.StringWidth(nameT) - 2; dir != "." && left > 1 {
		body += theme.Paint("  "+ansi.Truncate(dir, left, "…"), th.Overlay, bg, false)
	}
	return pad(head+body, width, bg, th)
}

// Locate returns the item under row y of the panel, if it is a file.
func Locate(items []Item, scroll, y int) (int, bool) {
	i := scroll + y
	if y < 0 || i < 0 || i >= len(items) || items[i].Header {
		return -1, false
	}
	return i, true
}
