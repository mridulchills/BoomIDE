package branchgraph

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

func sample() engine.Graph {
	h, b := engine.ClassHead, engine.ClassBase
	return engine.Graph{
		Available: true, Name: "feat/x", Head: "aaa1", Base: "origin/dev", BaseHead: "ddd4", MergeBase: "mmm5",
		Ahead: 3, Behind: 1, Upstream: "origin/feat/x", UpHead: "bbb2", UpAhead: 1,
		Commits: []engine.GraphCommit{
			{Hash: "ddd4", Short: "ddd4", Subject: "dev moves on", Author: "Dee", Date: "1 hour ago", Class: b, Incoming: true, Parents: []string{"mmm5"}},
			{Hash: "aaa1", Short: "aaa1", Subject: "fix the thing", Author: "Bob", Date: "2 hours ago", Unpushed: true, Class: h, Parents: []string{"bbb2"}},
			{Hash: "bbb2", Short: "bbb2", Subject: "merge dev", Author: "Amy", Date: "3 days ago", Merge: true, Class: h, Parents: []string{"ccc3", "mmm5"}},
			{Hash: "ccc3", Short: "ccc3", Subject: "start", Author: "Bob", Date: "2 weeks ago", Class: h, Parents: []string{"mmm5"}},
			{Hash: "mmm5", Short: "mmm5", Subject: "the merge-base", Author: "Cy", Date: "3 weeks ago", Class: b, Parents: []string{"nnn6"}},
			{Hash: "nnn6", Short: "nnn6", Subject: "older dev history", Author: "Cy", Date: "4 weeks ago", Class: b},
		},
	}
}

func plain(rows []string) string {
	for i := range rows {
		rows[i] = ansi.Strip(rows[i])
	}
	return strings.Join(rows, "\n")
}

func TestLinesOrderAndKinds(t *testing.T) {
	kinds := func(g engine.Graph) []Kind {
		var out []Kind
		for _, l := range Lines(g) {
			out = append(out, l.Kind)
		}
		return out
	}
	got := kinds(sample())
	want := []Kind{KindBranch, KindUpstream, KindCommit, KindCommit, KindCommit, KindCommit, KindCommit, KindCommit}
	if len(got) != len(want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("kinds = %v, want %v", got, want)
		}
	}
	g := sample()
	g.Upstream, g.More = "", 4
	// The branch's commits left out show after its last listed one (ccc3).
	if got := kinds(g); got[1] != KindCommit || got[5] != KindGap || got[6] != KindCommit || Lines(g)[5].Commit != 3 {
		t.Errorf("no upstream, more: %v", got)
	}
	g.Commits = nil
	if got := kinds(g); got[1] != KindNote {
		t.Errorf("no commits: %v", got)
	}
	if got := kinds(engine.Graph{Reason: "no default branch"}); len(got) != 1 || got[0] != KindNote {
		t.Errorf("unavailable: %v", got)
	}
}

func TestMoveIndexAndLocate(t *testing.T) {
	g := sample()
	if Move(g, -1, 1) != 0 || Move(g, -1, -1) != 0 {
		t.Error("from no cursor a step lands on the first commit")
	}
	if Move(g, 0, -5) != 0 || Move(g, 1, 9) != 5 || Move(g, 0, 1) != 1 {
		t.Error("moves clamp to the list")
	}
	if Move(engine.Graph{}, 0, 1) != -1 {
		t.Error("an empty graph has no cursor")
	}
	if IndexOf(g, "bbb2") != 2 || IndexOf(g, "zzz") != -1 || IndexOf(g, "") != -1 {
		t.Error("IndexOf")
	}
	lines := Lines(g)
	if LineOf(lines, 2) != 4 || LineOf(lines, 7) != -1 {
		t.Errorf("LineOf = %d", LineOf(lines, 2))
	}
	if i, ok := Locate(lines, 0, 3); !ok || i != 1 {
		t.Errorf("Locate = %d %v", i, ok)
	}
	if _, ok := Locate(lines, 0, 0); ok {
		t.Error("the summary row is not a commit")
	}
	if _, ok := Locate(lines, 0, -1); ok {
		t.Error("above the panel")
	}
	if i, ok := Locate(lines, 1, 2); !ok || i != 1 {
		t.Errorf("Locate with scroll = %d %v", i, ok)
	}
}

func TestEnsureVisible(t *testing.T) {
	lines := Lines(sample()) // 8 rows
	if got := EnsureVisible(lines, 0, 1, 3); got != 1 {
		t.Errorf("scrolls down by the smallest amount to show the commit: %d", got)
	}
	more := sample()
	more.More, more.Commits = 2, more.Commits[:4]
	if got := EnsureVisible(Lines(more), 0, 3, 3); got != 4 {
		t.Errorf("the last commit brings the gap row after it into view: %d", got)
	}
	if got := EnsureVisible(lines, 4, 0, 3); got != 0 {
		t.Errorf("the first commit brings the summary into view: %d", got)
	}
	if got := EnsureVisible(lines, 3, 1, 4); got != 3 {
		t.Errorf("a visible commit does not move the view: %d", got)
	}
	if got := EnsureVisible(lines, 9, -1, 4); got != 4 {
		t.Errorf("scroll is clamped: %d", got)
	}

	long := sample()
	long.Behind, long.Commits = 0, nil
	for i := 0; i < 10; i++ {
		long.Commits = append(long.Commits, engine.GraphCommit{Hash: string(rune('a' + i))})
	}
	ll := Lines(long) // branch, upstream, 10 commits
	if got := EnsureVisible(ll, 0, 3, 5); got != 1 {
		t.Errorf("one step past the bottom scrolls one row, not a page: %d", got)
	}
	if got := EnsureVisible(ll, 1, 9, 5); got != len(ll)-5 {
		t.Errorf("the last commit is the last row: %d", got)
	}
}

func TestRenderWidthsAndContent(t *testing.T) {
	th := theme.Mocha()
	g := sample()
	lines := Lines(g)
	for _, w := range []int{14, 22, 30, 42, 80} {
		rows := Render(g, lines, Params{Width: w, Height: 9, Cursor: 1, Focused: true}, th)
		if len(rows) != 9 {
			t.Fatalf("rows = %d", len(rows))
		}
		for i, r := range rows {
			if got := ansi.StringWidth(r); got != w {
				t.Errorf("width %d row %d is %d wide: %q", w, i, got, ansi.Strip(r))
			}
		}
	}
	wide := plain(Render(g, lines, Params{Width: 80, Height: 9, Cursor: 0}, th))
	for _, want := range []string{"feat/x → origin/dev ↑3 ↓1", "upstream origin/feat/x ↑1", "[HEAD → feat/x]", "[origin/dev]", "[origin/feat/x]",
		"aaa1", "fix the thing", "2h", "Bob", "◎", "○", "●", "╯"} {
		if !strings.Contains(wide, want) {
			t.Errorf("wide panel lacks %q:\n%s", want, wide)
		}
	}
	narrow := plain(Render(g, lines, Params{Width: 22, Height: 9, Cursor: 0}, th))
	for _, l := range strings.Split(narrow, "\n") {
		if strings.Contains(l, "aaa1") && strings.Contains(l, "Bob") {
			t.Errorf("a narrow row with a long subject drops the author:\n%s", narrow)
		}
	}
	if !strings.Contains(narrow, "aaa1") {
		t.Errorf("a narrow panel keeps the sha:\n%s", narrow)
	}
	// Scrolled: the first rows are gone, rows past the end are blank.
	rows := Render(g, lines, Params{Width: 40, Height: 3, Scroll: 5}, th)
	if s := plain(rows); !strings.Contains(s, "mmm5") || strings.Contains(s, "feat/x") {
		t.Errorf("scrolled view:\n%s", s)
	}
}

func TestRenderWithoutUpstreamAndUnavailable(t *testing.T) {
	th := theme.Mocha()
	g := sample()
	g.Upstream = ""
	s := plain(Render(g, Lines(g), Params{Width: 60, Height: 8}, th))
	if strings.Contains(s, "upstream") || strings.Contains(s, "[origin/feat/x]") || !strings.Contains(s, "[origin/dev]") {
		t.Errorf("no upstream:\n%s", s)
	}
	g.Upstream, g.UpAhead = "origin/feat/x", 0
	if s := plain(Render(g, Lines(g), Params{Width: 60, Height: 3}, th)); !strings.Contains(s, "origin/feat/x ✓") {
		t.Errorf("in sync with the upstream:\n%s", s)
	}
	un := engine.Graph{Reason: "no default branch (main or master) found"}
	if s := plain(Render(un, Lines(un), Params{Width: 60, Height: 2}, th)); !strings.Contains(s, "No graph: no default branch") {
		t.Errorf("unavailable:\n%s", s)
	}
	if Note(engine.Graph{}) != "No graph yet" || Note(engine.Graph{Available: true, Base: "main"}) != "No commits ahead of main" {
		t.Error("Note")
	}
	empty := engine.Graph{Available: true, Name: "", Base: "main", MergeBase: "abc"}
	if s := plain(Render(empty, Lines(empty), Params{Width: 50, Height: 4}, th)); !strings.Contains(s, "HEAD → main") || !strings.Contains(s, "No commits ahead of main") {
		t.Errorf("on the base:\n%s", s)
	}
	more := sample()
	more.More = 12
	if s := plain(Render(more, Lines(more), Params{Width: 50, Height: 9}, th)); !strings.Contains(s, "… 12 more commits") {
		t.Errorf("more:\n%s", s)
	}
}

func TestCutLanesShowAGapAndMeetAtTheMergeBase(t *testing.T) {
	th := theme.Mocha()
	inc := func(hash, parent string) engine.GraphCommit {
		c := gc(hash, bs, parent)
		c.Incoming = true
		return c
	}
	render := func(g engine.Graph) []string {
		lines := Lines(g)
		return strings.Split(plain(Render(g, lines, Params{Width: 60, Height: len(lines)}, th)), "\n")
	}
	// The base gained 5 commits and only its newest 2 are listed: a gap row in
	// its lane stands for the other 3, and the lane meets the branch's at the
	// merge-base instead of running beside the history under it.
	g := engine.Graph{Available: true, Name: "feat", Head: "h2", Base: "main", BaseHead: "b5", MergeBase: "mb", Ahead: 2, Behind: 5,
		Commits: []engine.GraphCommit{inc("b5", "b4"), inc("b4", "b3"), gc("h2", hd, "h1"), gc("h1", hd, "mb"), gc("mb", bs, "o1"), gc("o1", bs)}}
	out := render(g)
	if len(out) != 8 || !strings.HasPrefix(out[3], "   ┊ ") || !strings.Contains(out[3], "… 3 more base commits") {
		t.Fatalf("no gap row after the last listed base commit:\n%s", strings.Join(out, "\n"))
	}
	if !strings.HasPrefix(out[4], " ● │  h2") || !strings.HasPrefix(out[6], " ○─╯  mb") || strings.Contains(out[7], "│") {
		t.Errorf("the base lane does not meet the branch at the merge-base:\n%s", strings.Join(out, "\n"))
	}
	// The branch's own commits cut the same way.
	g = engine.Graph{Available: true, Name: "feat", Head: "h3", Base: "main", BaseHead: "b1", MergeBase: "mb", Ahead: 7, Behind: 1, More: 5,
		Commits: []engine.GraphCommit{inc("b1", "mb"), gc("h3", hd, "h2"), gc("h2", hd, "h1"), gc("mb", bs)}}
	out = render(g)
	if len(out) != 6 || !strings.HasPrefix(out[4], " ┊ │ ") || !strings.Contains(out[4], "… 5 more commits") || !strings.HasPrefix(out[5], " ○─╯  mb") {
		t.Errorf("the branch's cut lane:\n%s", strings.Join(out, "\n"))
	}
}

func TestHeader(t *testing.T) {
	th := theme.Mocha()
	for _, focused := range []bool{true, false} {
		h := Header(30, focused, th)
		if ansi.StringWidth(h) != 30 || !strings.Contains(ansi.Strip(h), "Branch graph") {
			t.Errorf("header = %q", ansi.Strip(h))
		}
	}
	if ansi.StringWidth(Header(5, false, th)) != 5 {
		t.Error("a narrow header is cut")
	}
}

func TestShortAge(t *testing.T) {
	for in, want := range map[string]string{
		"2 hours ago": "2h", "1 minute ago": "1m", "45 seconds ago": "45s", "3 days ago": "3d", "2 weeks ago": "2w",
		"5 months ago": "5mo", "1 year, 2 months ago": "1y", "": "", "yesterday": "yesterday", "3 fortnights ago": "3 fortnights ago",
	} {
		if got := ShortAge(in); got != want {
			t.Errorf("ShortAge(%q) = %q, want %q", in, got, want)
		}
	}
}

func BenchmarkRender(b *testing.B) {
	g := sample()
	for i := 0; i < 200; i++ {
		g.Commits = append(g.Commits, g.Commits[0])
	}
	lines := Lines(g)
	th := theme.Mocha()
	for b.Loop() {
		Render(g, lines, Params{Width: 40, Height: 20, Cursor: 3}, th)
	}
}

// A branch made with `git checkout -b feat origin/main` tracks its base: the
// base's tip names the ref once, as the base, not once per role.
func TestUpstreamThatIsTheBaseIsLabelledOnce(t *testing.T) {
	th := theme.Mocha()
	g := sample()
	g.Base, g.Upstream, g.UpHead = "origin/dev", "origin/dev", g.BaseHead
	tip := g.Commits[0]
	if got := Labels(g, tip); len(got) != 1 || got[0].Name != "origin/dev" || got[0].Class != engine.ClassBase {
		t.Errorf("labels on the base tip: %+v", got)
	}
	s := plain(Render(g, Lines(g), Params{Width: 80, Height: 9}, th))
	if n := strings.Count(s, "[origin/dev]"); n != 1 {
		t.Errorf("[origin/dev] shown %d times:\n%s", n, s)
	}
}
