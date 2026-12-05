package gitactions

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
)

func graphOf(hashes ...string) engine.Graph {
	g := engine.Graph{Available: true, Name: "feat", Base: "origin/dev", MergeBase: "9f8e7d6c5b4a", Ahead: len(hashes)}
	for _, h := range hashes {
		g.Commits = append(g.Commits, engine.GraphCommit{Hash: h, Short: h[:4], Subject: "subject " + h, Author: "Ann", Date: "1 hour ago"})
	}
	return g
}

// newGraphUI is newUI with the branch graph panel on and timers fast enough to
// test refreshing, still slower than settle's quiet window.
func newGraphUI(t *testing.T, g engine.Graph) *ui {
	t.Helper()
	old := listRefresh
	listRefresh = 120 * time.Millisecond
	t.Cleanup(func() { listRefresh = old })
	snap := engine.Snapshot{Git: true, Branch: "feat", Changes: []engine.Change{
		{Path: "b.go", Group: engine.Staged, Status: "M"},
		{Path: "a.go", Group: engine.Unstaged, Status: "M"},
	}}
	ef := engine.NewFake(engine.Meta{Name: "repo", Git: true, Ready: true}, snap, map[engine.Key]engine.FileDiff{
		{Path: "b.go", Group: engine.Staged}:   {Path: "b.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows("c+c", 1)}}},
		{Path: "a.go", Group: engine.Unstaged}: twoHunks(),
	})
	gf := &engine.GitFake{Err: map[string]error{}, Block: map[string]chan struct{}{}, GraphInfo: g}
	cfg := app.Config{Engine: ef, Graph: gf, PollInterval: -1, RefreshInterval: 120 * time.Millisecond}
	Install(&cfg, gf)
	u := &ui{t: t, m: app.New(cfg), msgs: make(chan tea.Msg, 64), gf: gf, ef: ef}
	t.Cleanup(u.m.Close)
	u.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	u.run(u.m.Init())
	u.settle()
	return u
}

func (u *ui) pump(d time.Duration) {
	end := time.After(d)
	for {
		select {
		case msg := <-u.msgs:
			u.send(msg)
		case <-end:
			return
		}
	}
}

func (u *ui) eventually(substr string) {
	u.t.Helper()
	for i := 0; i < 60; i++ {
		if strings.Contains(u.screen(), substr) {
			return
		}
		u.pump(60 * time.Millisecond)
	}
	u.t.Fatalf("screen never showed %q:\n%s", substr, u.screen())
}

func (u *ui) eventuallyNot(substr string) {
	u.t.Helper()
	for i := 0; i < 60; i++ {
		if !strings.Contains(u.screen(), substr) {
			return
		}
		u.pump(60 * time.Millisecond)
	}
	u.t.Fatalf("screen still shows %q:\n%s", substr, u.screen())
}

func TestGraphEnterOpensTheCommitLikeL(t *testing.T) {
	u := newGraphUI(t, graphOf("aaaa1111", "bbbb2222"))
	u.gf.Files = map[string][]engine.CommitFile{"bbbb2222": {{Path: "x.go", Status: "A"}, {Path: "y.go", Status: "M"}}}
	u.gf.Infos = map[string]engine.CommitInfo{"bbbb2222": {Short: "bbbb", Author: "Ann", Date: "2 hours ago", Files: 2, Insertions: 3, Deletions: 1}}
	u.gf.Diffs = map[string]engine.FileDiff{"bbbb2222\x00x.go": {Path: "x.go", Hunks: []engine.Hunk{{NewStart: 1, Rows: rows("+", 1)}}}}
	u.must("subject aaaa1111")
	u.key("tab", "j", "enter")
	u.must("subject bbbb2222") // the commit's title
	u.must("x.go")
	u.must("y.go")
	u.must("added")
	if c := u.calls("commitfiles"); len(c) == 0 || c[0].Text != "bbbb2222" {
		t.Errorf("commitfiles = %+v", c)
	}
	if c := u.calls("commitdiff"); len(c) == 0 || c[0].Text != "bbbb2222" || c[0].Path != "x.go" {
		t.Errorf("commitdiff = %+v", c)
	}
	u.must("2 files +3")
	// esc returns to the working-tree changes, as for L.
	u.key("esc") // opening a commit leaves focus on the file list
	u.must("Staged 1")
	u.mustNot("▾ subject bbbb")
}

func TestGraphCommitReadErrorsAreShown(t *testing.T) {
	u := newGraphUI(t, graphOf("aaaa1111"))
	u.gf.Err["commitfiles"] = errors.New("bad object")
	u.key("tab", "enter")
	u.must("Cannot read aaaa: bad object")
	u.gf.Err = map[string]error{}
	u.key("enter")
	u.must("aaaa changed no files")
}

func TestGraphCommitsReadThroughTheGraphSourceNotLocalGit(t *testing.T) {
	// A pull request's commits live in the engine the graph came from.
	src := &engine.GitFake{Err: map[string]error{}, GraphInfo: graphOf("aaaa1111"),
		Files: map[string][]engine.CommitFile{"aaaa1111": {{Path: "pr.go", Status: "M"}}},
		Diffs: map[string]engine.FileDiff{"aaaa1111\x00pr.go": {Path: "pr.go", Hunks: []engine.Hunk{{NewStart: 1, Rows: rows("+", 1)}}}}}
	local := &engine.GitFake{Err: map[string]error{}}
	ef := engine.NewFake(engine.Meta{Name: "repo", Git: true, Ready: true}, engine.Snapshot{Git: true, Branch: "feat"}, nil)
	cfg := app.Config{Engine: ef, Graph: src, PollInterval: -1, RefreshInterval: -1}
	Install(&cfg, local)
	u := &ui{t: t, m: app.New(cfg), msgs: make(chan tea.Msg, 64), gf: src, ef: ef}
	t.Cleanup(u.m.Close)
	u.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	u.run(u.m.Init())
	u.settle()
	u.key("tab", "enter")
	u.must("pr.go")
	if len(local.Calls()) != 0 {
		t.Errorf("local git was asked: %+v", local.Calls())
	}
}

func TestBranchViewRefreshesWhenTheAgentCommits(t *testing.T) {
	u := newGraphUI(t, graphOf("aaaa1111"))
	u.gf.SetBranch(engine.Branch{Available: true, Name: "feat", Base: "origin/dev", Head: "h1", MergeBase: "m1",
		Files: []engine.CommitFile{{Path: "one.go", Status: "M"}, {Path: "two.go", Status: "M"}}})
	u.gf.BranchDiffs = map[string]engine.FileDiff{"one.go": {Path: "one.go"}, "two.go": {Path: "two.go"}, "three.go": {Path: "three.go"}}
	u.key("B")
	u.must("feat vs origin/dev")
	u.key("j") // on two.go
	u.must("two.go")

	// The agent commits three.go on the branch. Nothing is pressed.
	u.gf.SetBranch(engine.Branch{Available: true, Name: "feat", Base: "origin/dev", Head: "h2", MergeBase: "m1",
		Files: []engine.CommitFile{{Path: "one.go", Status: "M"}, {Path: "three.go", Status: "A"}, {Path: "two.go", Status: "M"}}})
	u.eventually("three.go")
	u.must("feat vs origin/dev 3")
	if n := len(u.calls("branchdiff")); n < 3 {
		t.Errorf("branchdiff calls = %d", n)
	}
	last := u.calls("branchdiff")
	if last[len(last)-1].Path != "two.go" {
		t.Errorf("the cursor left two.go: %+v", last[len(last)-1])
	}

	// A failed read, or a branch that can no longer be compared, keeps the view.
	u.gf.Err["branch"] = errors.New("git exploded")
	u.pump(400 * time.Millisecond)
	u.must("three.go")
	u.gf.Err = map[string]error{}
	u.gf.SetBranch(engine.Branch{Reason: "no default branch"})
	u.pump(400 * time.Millisecond)
	u.must("three.go")

	// esc leaves it; the timer then reads nothing more.
	u.key("esc")
	u.must("Staged 1")
	n := len(u.calls("branch"))
	u.gf.SetBranch(engine.Branch{Available: true, Name: "feat", Base: "origin/dev", Head: "h3", Files: []engine.CommitFile{{Path: "late.go"}}})
	u.pump(500 * time.Millisecond)
	u.mustNot("late.go")
	if got := len(u.calls("branch")); got != n {
		t.Errorf("branch read %d more times after leaving the view", got-n)
	}
}

func TestUnpushedPanelRefreshesAndKeepsTheCursor(t *testing.T) {
	u := newGraphUI(t, graphOf("aaaa1111"))
	u.gf.SetUnpushed(commitList())
	u.key("L", "j") // on first commit
	u.must("2 commits ahead of origin/feat")

	// The agent commits again: the list grows, the cursor stays on the commit.
	l := commitList()
	l.Commits = append([]engine.Commit{{Hash: "cccc3333", Short: "cccc333", Subject: "third commit", Author: "Ann", Date: "now"}}, l.Commits...)
	u.gf.SetUnpushed(l)
	u.eventually("third commit")
	u.must("3 commits ahead of origin/feat")
	u.key("enter") // opens the commit under the cursor
	if c := u.calls("commitfiles"); len(c) == 0 || c[len(c)-1].Text != "bbbb2222" {
		t.Errorf("the cursor moved off the first commit: %+v", c)
	}
}

func TestUnpushedPanelRefreshEdgeCases(t *testing.T) {
	u := newGraphUI(t, graphOf("aaaa1111"))
	u.gf.SetUnpushed(commitList())
	u.key("L")
	// A failed read keeps the list.
	u.gf.Err["unpushed"] = errors.New("engine down")
	u.pump(400 * time.Millisecond)
	u.must("2 commits ahead")
	u.gf.Err = map[string]error{}
	// The cursor's commit vanishes (a rebase): it stays inside the list.
	u.key("j")
	u.gf.SetUnpushed(engine.Unpushed{Upstream: "origin/feat", Commits: commitList().Commits[:1]})
	u.eventually("1 commits ahead")
	// Everything is pushed: the panel closes and says so.
	u.gf.SetUnpushed(engine.Unpushed{Upstream: "origin/feat"})
	u.eventuallyNot("commits ahead")
	u.must("No unpushed commits: the branch matches origin/feat")
	// Timers of a closed panel do nothing.
	u.pump(300 * time.Millisecond)
	u.mustNot("commits ahead")

	// A timer of an earlier opening is ignored.
	p := &commitsPanel{gen: 3}
	if cmd := p.Update(unpushedTick{gen: 2}, nil); cmd != nil {
		t.Error("stale tick ran")
	}
	if cmd := p.Update(unpushedRead{gen: 2}, nil); cmd != nil || p.busy {
		t.Error("stale read applied")
	}
	p.busy = true
	if cmd := p.Update(unpushedTick{gen: 3}, nil); cmd == nil {
		t.Error("a tick while reading must reschedule")
	}
}

func TestBasePickerSwitchesTheBase(t *testing.T) {
	u := newGraphUI(t, graphOf("aaaa1111"))
	u.gf.BasesInfo = engine.Bases{Branch: "feat", Current: "origin/dev", Options: []engine.BaseOption{
		{Ref: "origin/dev", Ahead: 1}, {Ref: "origin/main", Ahead: 4, Behind: 2}, {Ref: "origin/release", Ahead: 9}}}
	u.key("b")
	u.must("Base of feat: origin/dev (chosen automatically)")
	u.must("origin/main")
	u.must("↑4 ↓2")
	u.key("j", "enter")
	if c := u.calls("setbase"); len(c) != 1 || c[0].Text != "origin/main" {
		t.Fatalf("setbase = %+v", c)
	}
	u.must("Base is now origin/main")
	before := len(u.calls("graph"))
	g := graphOf("aaaa1111")
	g.Base = "origin/main"
	u.gf.SetGraph(g)
	u.eventually("feat → origin/main")
	if len(u.calls("graph")) <= before {
		t.Error("choosing a base does not re-read the graph")
	}

	// The cursor starts on the base in use, and it shows as the choice.
	u.key("b")
	u.must("(your choice)")
	u.must("✓ origin/main")
	u.key("G", "k", "g", "j", "esc")
	u.mustNot("Base of feat")
	// a returns to the automatic choice.
	u.key("b", "a")
	if c := u.calls("setbase"); len(c) != 2 || c[1].Text != "" {
		t.Fatalf("setbase = %+v", c)
	}
	u.must("chosen automatically again")
}

func TestBasePickerErrors(t *testing.T) {
	u := newGraphUI(t, graphOf("aaaa1111"))
	u.gf.Err["bases"] = errors.New("engine down")
	u.key("b")
	u.must("Cannot list branches: engine down")
	u.gf.Err = map[string]error{}
	u.key("b")
	u.must("No other branch to use as a base")
	u.gf.BasesInfo = engine.Bases{Branch: "feat", Current: "origin/dev", Options: []engine.BaseOption{{Ref: "origin/dev"}, {Ref: "origin/main"}}}
	u.gf.Err["setbase"] = errors.New("not a branch")
	u.key("b", "j", "enter")
	u.must("Cannot set the base: not a branch")
	u.key("b", "esc")
	u.key("b", "b") // b closes it too
	u.mustNot("Base of feat")
}

func TestBasePickerWithoutASource(t *testing.T) {
	f := &feature{}
	if cmd := f.openBases(nil); cmd != nil {
		t.Error("no source, no read")
	}
}

func TestPickerKeyIsListedInHelp(t *testing.T) {
	u := newGraphUI(t, graphOf("aaaa1111"))
	u.key("?")
	u.must("choose the base branch")
}

func TestFetchInTheGraphMovesTheBaseLane(t *testing.T) {
	u := newGraphUI(t, graphOf("aaaa1111"))
	u.key("F") // only the graph panel has the key
	if n := len(u.calls("fetch")); n != 0 {
		t.Fatalf("fetch ran from the file list: %d", n)
	}
	u.key("tab")
	u.gf.FetchMessage = "fetched origin"
	before := len(u.calls("graph"))
	u.key("F")
	u.must("Fetched: fetched origin")
	if n := len(u.calls("fetch")); n != 1 {
		t.Fatalf("fetch calls = %d", n)
	}
	// The graph is read again, and shows the commit the base gained.
	g := graphOf("aaaa1111")
	g.Behind = 1
	u.gf.SetGraph(g)
	u.eventually("↓1")
	if len(u.calls("graph")) <= before {
		t.Error("a fetch does not re-read the graph")
	}
	// A failure shows the engine's text and leaves the key usable.
	u.gf.Err["fetch"] = errors.New("fatal: could not read from remote repository")
	u.key("F")
	u.must("Fetch failed: fatal: could not read from remote repository")
	u.gf.Err["fetch"] = nil
	u.key("F")
	if n := len(u.calls("fetch")); n != 3 {
		t.Errorf("fetch calls = %d", n)
	}
	// Nothing fetches by itself.
	u.pump(400 * time.Millisecond)
	if n := len(u.calls("fetch")); n != 3 {
		t.Errorf("a background fetch ran: %d", n)
	}
}
