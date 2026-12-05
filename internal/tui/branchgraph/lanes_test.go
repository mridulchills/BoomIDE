package branchgraph

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

const (
	hd = engine.ClassHead
	bs = engine.ClassBase
	rm = engine.ClassRemote
)

func gc(hash string, class engine.Class, parents ...string) engine.GraphCommit {
	return engine.GraphCommit{Hash: hash, Short: hash, Subject: hash, Class: class, Parents: parents, Merge: len(parents) > 1}
}

// shape draws the gutters of g as text, one line per commit, with the node
// glyphs the renderer uses and the trailing blanks cut.
func shape(g engine.Graph) []string {
	var out []string
	for i, r := range Layout(g) {
		var sb strings.Builder
		for j, c := range r.Cells {
			if j == 2*r.Node {
				sb.WriteString(Glyph(g.Commits[i]))
				continue
			}
			sb.WriteRune(c.R)
		}
		out = append(out, strings.TrimRight(sb.String(), " "))
	}
	return out
}

func expect(t *testing.T, name string, g engine.Graph, want ...string) {
	t.Helper()
	got := shape(g)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\ngot\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLayoutLinear(t *testing.T) {
	// One commit on top of origin/main, and the base's history below it.
	expect(t, "linear", engine.Graph{Head: "h1", Commits: []engine.GraphCommit{
		gc("h1", hd, "m1"), gc("m1", bs, "m2"), gc("m2", bs, "m3"),
	}}, "●", "○", "○")
}

func TestLayoutDivergedBase(t *testing.T) {
	// The base has two commits the branch lacks: its lane splits off to the
	// right of the branch's and the two meet at the merge-base.
	g := engine.Graph{Head: "h2", Commits: []engine.GraphCommit{
		gc("b2", bs, "b1"), gc("h2", hd, "h1"), gc("b1", bs, "mb"), gc("h1", hd, "mb"), gc("mb", bs, "o1"), gc("o1", bs),
	}}
	expect(t, "diverged", g,
		"  ○",
		"● │",
		"│ ○",
		"● │",
		"○─╯",
		"○",
	)
	rows := Layout(g)
	if rows[0].Node != 1 || rows[1].Node != 0 || rows[4].Node != 0 {
		t.Errorf("nodes: base tip in lane 1, branch in lane 0, merge-base back in lane 0: %d %d %d", rows[0].Node, rows[1].Node, rows[4].Node)
	}
	// The branch's lane is the branch's colour down to the merge-base; the
	// base's lane is the base's colour.
	if c := rows[3].Cells[2]; c.R != '│' || c.Class != bs {
		t.Errorf("base lane beside the branch's commit: %+v", c)
	}
	if c := rows[1].Cells[2]; c.R != '│' || c.Class != bs {
		t.Errorf("base lane beside the branch's tip: %+v", c)
	}
	if rows[1].Cells[0].Class != hd || rows[3].Cells[0].Class != hd {
		t.Error("the branch's nodes are the branch's colour")
	}
	if c := rows[4].Cells[2]; c.R != '╯' || c.Class != bs {
		t.Errorf("the base lane joins at the merge-base: %+v", c)
	}
	if c := rows[4].Cells[1]; c.R != '─' {
		t.Errorf("join stroke: %+v", c)
	}
	if rows[4].Cells[0].Class != bs || rows[5].Cells[0].Class != bs {
		t.Error("below the merge-base the lane is the base's colour")
	}
	// Base gains a commit: the next refresh adds it to the base's lane.
	g.Commits = append([]engine.GraphCommit{gc("b3", bs, "b2")}, g.Commits...)
	expect(t, "base gains a commit", g,
		"  ○",
		"  ○",
		"● │",
		"│ ○",
		"● │",
		"○─╯",
		"○",
	)
}

func TestLayoutMergeCommit(t *testing.T) {
	// A merge of the base into the branch: the second parent's lane joins the
	// base's lane, and the first parent continues the branch.
	g := engine.Graph{Head: "m", Commits: []engine.GraphCommit{
		gc("m", hd, "h1", "b1"), gc("h1", hd, "mb"), gc("b1", bs, "mb"), gc("mb", bs, "o1"), gc("o1", bs),
	}}
	expect(t, "merge", g, "◎─╮", "● │", "│ ○", "○─╯", "○")
	rows := Layout(g)
	if c := rows[0].Cells[2]; c.R != '╮' || c.Class != bs {
		t.Errorf("the merged-in lane takes the merged commit's colour: %+v", c)
	}
	// A merge whose second parent is already drawn joins that lane directly.
	g = engine.Graph{Head: "m", Commits: []engine.GraphCommit{
		gc("y", bs, "x"), gc("m", hd, "h1", "x"), gc("h1", hd, "mb"), gc("x", bs, "mb"), gc("mb", bs),
	}}
	expect(t, "merge into a drawn lane", g, "  ○", "◎─┤", "● │", "│ ○", "○─╯")
}

func TestLayoutNoUpstreamAndUpstreamAhead(t *testing.T) {
	// Without an upstream there is nothing but the branch and the base.
	g := engine.Graph{Head: "h1", Base: "main", BaseHead: "m1", Commits: []engine.GraphCommit{
		gc("h2", hd, "h1"), gc("h1", hd, "m1"), gc("m1", bs),
	}}
	g.Head = "h2"
	expect(t, "no upstream", g, "●", "●", "○")
	// Someone else pushed to the upstream: its commit gets its own lane that
	// joins the branch's where they diverged.
	g = engine.Graph{Head: "h1", Upstream: "origin/f", UpHead: "u1", Commits: []engine.GraphCommit{
		gc("u1", rm, "h0"), gc("h1", hd, "h0"), gc("h0", bs),
	}}
	expect(t, "upstream has a commit", g, "  ●", "● │", "○─╯")
	if c := Layout(g)[0].Cells[2]; c.Class != rm {
		t.Errorf("upstream lane colour: %+v", c)
	}
}

func TestLayoutEdges(t *testing.T) {
	if got := Layout(engine.Graph{}); len(got) != 0 {
		t.Errorf("no commits: %v", got)
	}
	// A tip that never reaches the checked-out commit draws no lane for it.
	expect(t, "head beyond the listed commits", engine.Graph{Head: "gone", Commits: []engine.GraphCommit{gc("b1", bs, "b0")}}, "  ○")
	// Many lanes are cut to the gutter width, every row the same width.
	g := engine.Graph{Head: "h"}
	var tips []string
	for i := 0; i < 9; i++ {
		tips = append(tips, string(rune('a'+i)))
	}
	g.Commits = append(g.Commits, gc("h", hd, append([]string{"p"}, tips...)...))
	for _, tp := range tips {
		g.Commits = append(g.Commits, gc(tp, bs))
	}
	for i, r := range Layout(g) {
		if len(r.Cells) != 2*maxLanes {
			t.Errorf("row %d is %d cells, want %d", i, len(r.Cells), 2*maxLanes)
		}
	}
}

func TestGutterWithoutColour(t *testing.T) {
	th := theme.Mocha()
	g := engine.Graph{Available: true, Head: "h1", Name: "feat", Base: "origin/main", BaseHead: "b1", Commits: []engine.GraphCommit{
		gc("b1", bs, "mb"), gc("h1", hd, "mb"), gc("mb", bs),
	}}
	rows := Layout(g)
	var plainRows []string
	for i := range g.Commits {
		s := Gutter(g, rows, i, th.Mantle, th)
		plainRows = append(plainRows, ansi.Strip(s))
		if ansi.StringWidth(s) != 4 {
			t.Errorf("gutter %d is %d wide", i, ansi.StringWidth(s))
		}
	}
	// Stripped of every colour the lanes still read: shapes tell the base's
	// commits (○) from the branch's (●).
	if strings.Join(plainRows, "|") != "  ○ |● │ |○─╯ " {
		t.Errorf("uncoloured gutters: %q", plainRows)
	}
	// And the colours differ per history when there are any.
	if ClassColor(hd, th) == ClassColor(bs, th) || ClassColor(rm, th) == ClassColor(bs, th) || ClassColor(rm, th) == ClassColor(hd, th) {
		t.Error("the branch, the base and the upstream need three colours")
	}
	row := Render(g, Lines(g), Params{Width: 80, Height: 5}, th)
	if !strings.Contains(plain(row), "[HEAD → feat]") {
		t.Errorf("ref labels: %s", plain(row))
	}
	if Labels(g, g.Commits[2]) != nil {
		t.Error("only tips carry labels")
	}
}
