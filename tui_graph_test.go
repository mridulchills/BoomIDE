package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/branchgraph"
	"px0/internal/tui/engine"
	"px0/internal/tui/gitactions"
	"px0/internal/tui/keymap"
	"px0/internal/tui/nav"
	"px0/internal/tui/prreview"
	"px0/internal/tui/theme"
)

func httpGetJSON(t *testing.T, url string) map[string]any {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func httpStatus(t *testing.T, method, url string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// commitOn makes a commit that changes file name.
func (e *gitEnv) commitOn(name, msg string) {
	e.t.Helper()
	e.file(name, msg+"\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", msg)
}

// ownCommits are the graph's commits that belong to the branch alone.
func ownCommits(g engine.Graph) []engine.GraphCommit {
	var out []engine.GraphCommit
	for _, c := range g.Commits {
		if c.Class == engine.ClassHead {
			out = append(out, c)
		}
	}
	return out
}

func TestTUIGraphWithoutUpstream(t *testing.T) {
	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f1.txt", "feature one")
	e.commitOn("f2.txt", "feature two")
	e.git("checkout", "-q", "main")
	e.commitOn("m.txt", "main moves")
	e.git("checkout", "-q", "feature")
	g, err := e.client().Graph(ctx(t))
	if err != nil || !g.Available {
		t.Fatalf("graph = %+v, %v", g, err)
	}
	if g.Name != "feature" || g.Base != "main" || g.Ahead != 2 || g.Behind != 1 || g.Upstream != "" || g.More != 0 {
		t.Errorf("graph = %+v", g)
	}
	// One list: the branch's two commits, the commit main gained since, and
	// main's history under the merge-base.
	bySubject := map[string]engine.GraphCommit{}
	for _, c := range g.Commits {
		bySubject[c.Subject] = c
		if c.Unpushed || c.Merge || len(c.Hash) != 40 || c.Short == "" || c.Author != "t" || c.Date == "" {
			t.Errorf("commit = %+v", c)
		}
	}
	if len(g.Commits) != 4 || len(bySubject) != 4 {
		t.Fatalf("commits = %+v", g.Commits)
	}
	two, one, moved, init := bySubject["feature two"], bySubject["feature one"], bySubject["main moves"], bySubject["init"]
	if two.Class != engine.ClassHead || one.Class != engine.ClassHead || moved.Class != engine.ClassBase || !moved.Incoming ||
		init.Class != engine.ClassBase || init.Incoming || len(init.Parents) != 0 {
		t.Errorf("classes: %+v %+v %+v %+v", two, one, moved, init)
	}
	if len(two.Parents) != 1 || two.Parents[0] != one.Hash || one.Parents[0] != init.Hash || moved.Parents[0] != init.Hash {
		t.Errorf("parents: %+v %+v %+v", two, one, moved)
	}
	if g.Head != two.Hash || g.BaseHead != moved.Hash || g.MergeBase != init.Hash || g.UpHead != "" {
		t.Errorf("shas = %+v", g)
	}
}

func TestTUIGraphWithUpstreamMarksUnpushedCommits(t *testing.T) {
	e, _ := remoteEnv(t)
	e.git("checkout", "-q", "-b", "topic")
	e.commitOn("t1.txt", "pushed one")
	e.git("push", "-q", "-u", "origin", "topic")
	e.commitOn("t2.txt", "local two")
	e.commitOn("t3.txt", "local three")
	c := e.client()
	g, err := c.Graph(ctx(t))
	if err != nil || !g.Available || g.Base != "origin/main" || g.Upstream != "origin/topic" {
		t.Fatalf("graph = %+v, %v", g, err)
	}
	if g.UpAhead != 2 || g.UpBehind != 0 || g.Ahead != 3 || len(g.Commits) != 4 {
		t.Errorf("counts = %+v", g)
	}
	want := []bool{true, true, false, false}
	for i, cm := range g.Commits {
		if cm.Unpushed != want[i] {
			t.Errorf("commit %d (%s) unpushed = %v", i, cm.Subject, cm.Unpushed)
		}
	}
	// A merge commit is flagged.
	e.git("checkout", "-q", "-b", "side", "origin/main")
	e.commitOn("s.txt", "side")
	e.git("checkout", "-q", "topic")
	e.git("merge", "-q", "--no-ff", "-m", "merge side", "side")
	g, _ = c.Graph(ctx(t))
	if !g.Commits[0].Merge || g.Commits[0].Subject != "merge side" {
		t.Errorf("merge not flagged: %+v", g.Commits[0])
	}
}

func TestTUIGraphLimitsCommitsAndCountsTheRest(t *testing.T) {
	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	for i := 0; i < 3; i++ {
		e.commitOn("m.txt", "m"+string(rune('0'+i)))
	}
	e.git("checkout", "-q", "-b", "long")
	for i := 0; i < 5; i++ {
		e.commitOn("f.txt", "c"+string(rune('0'+i)))
	}
	base, stop, err := startTUIEngine(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	// The branch's newest 3 commits and the base's newest 3 under the
	// merge-base; the branch's other 2 are counted.
	resp := httpGetJSON(t, base+"/api/tui/graph?limit=3")
	var subjects []string
	for _, c := range resp["commits"].([]any) {
		subjects = append(subjects, c.(map[string]any)["subject"].(string))
	}
	if int(resp["ahead"].(float64)) != 5 || int(resp["more"].(float64)) != 2 ||
		strings.Join(subjects, " ") != "c4 c3 c2 m2 m1 m0" {
		t.Errorf("resp = %v", resp)
	}
	resp = httpGetJSON(t, base+"/api/tui/graph?limit=junk")
	if len(resp["commits"].([]any)) != 9 {
		t.Errorf("a bad limit falls back to the default: %v", resp)
	}
}

func TestTUIGraphKeepsTheBranchsCommitsWhenTheBaseMovedALot(t *testing.T) {
	e := newGitEnv(t)
	at := int64(1767225600)
	commit := func(msg string) {
		at += 60
		t.Setenv("GIT_COMMITTER_DATE", fmt.Sprintf("%d +0000", at))
		e.git("commit", "-q", "--allow-empty", "-m", msg)
	}
	commit("init")
	e.git("checkout", "-q", "-b", "feature")
	for i := 0; i < 3; i++ {
		commit(fmt.Sprintf("own %d", i))
	}
	// main gains 120 commits, all newer than the branch's.
	e.git("checkout", "-q", "main")
	for i := 0; i < 120; i++ {
		commit(fmt.Sprintf("main %d", i))
	}
	e.git("checkout", "-q", "feature")
	g, err := e.client().Graph(ctx(t))
	if err != nil || !g.Available || g.Base != "main" || g.Ahead != 3 || g.Behind != 120 {
		t.Fatalf("graph = %+v, %v", g, err)
	}
	own := ownCommits(g)
	if len(own) != 3 || own[0].Hash != g.Head || own[0].Subject != "own 2" || own[2].Subject != "own 0" {
		t.Errorf("own commits = %+v", own)
	}
	incoming, history := 0, 0
	row := map[string]int{}
	for i, c := range g.Commits {
		row[c.Hash] = i
		switch {
		case c.Class == engine.ClassBase && c.Incoming:
			incoming++
		case c.Class == engine.ClassBase:
			history++
		}
	}
	// The base's new commits are cut at the limit; the merge-base still shows
	// under them.
	if incoming != 100 || history != 1 || g.More != 0 {
		t.Errorf("incoming %d, history %d, more %d", incoming, history, g.More)
	}
	if i, ok := row[g.MergeBase]; !ok || i != len(g.Commits)-1 {
		t.Errorf("merge-base at %d (%v) of %d", i, ok, len(g.Commits))
	}
	for i, c := range g.Commits {
		for _, p := range c.Parents {
			if j, ok := row[p]; ok && j <= i {
				t.Errorf("%s is listed before its child %s", g.Commits[j].Subject, c.Subject)
			}
		}
	}
	// In the panel the base lane shows the 20 commits left out right after its
	// last listed one, runs beside the branch's commits and meets the branch's
	// lane at the merge-base.
	lines := branchgraph.Lines(g)
	panel := branchgraph.Render(g, lines, branchgraph.Params{Width: 100, Height: len(lines)}, theme.Mocha())
	for k := range panel {
		panel[k] = ansi.Strip(panel[k])
	}
	at20 := branchgraph.LineOf(lines, row[g.Commits[99].Hash])
	if g.Commits[99].Subject != "main 20" || !strings.HasPrefix(panel[at20+1], "   ┊  … 20 more base commits") {
		t.Fatalf("no gap after the last listed base commit:\n%s", strings.Join(panel[at20-1:], "\n"))
	}
	if own2 := panel[at20+2]; !strings.HasPrefix(own2, " ● │") || !strings.Contains(own2, "own 2") {
		t.Errorf("the branch's tip beside the base lane: %q", own2)
	}
	if mb := panel[branchgraph.LineOf(lines, row[g.MergeBase])]; !strings.HasPrefix(mb, " ○─╯") {
		t.Errorf("the lanes do not meet at the merge-base: %q", mb)
	}
}

func TestTUIGraphUnavailable(t *testing.T) {
	// No default branch.
	e := newGitEnv(t)
	e.git("checkout", "-q", "-b", "dev")
	e.commitOn("a.txt", "init")
	g, err := e.client().Graph(ctx(t))
	if err != nil || g.Available || g.Reason == "" || g.Name != "dev" {
		t.Errorf("graph = %+v, %v", g, err)
	}
	// No commits at all.
	e2 := newGitEnv(t)
	g, err = e2.client().Graph(ctx(t))
	if err != nil || g.Available || !strings.Contains(g.Reason, "no") {
		t.Errorf("empty repo: %+v, %v", g, err)
	}
	// Not a repository.
	dir := t.TempDir()
	base, stop, err := startTUIEngine(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	g, err = engine.NewHTTP(base, nil).Graph(ctx(t))
	if err != nil || g.Available || g.Reason != "not a git repository" {
		t.Errorf("not git: %+v, %v", g, err)
	}
	resp := httpGetJSON(t, base+"/api/tui/graph")
	if resp["available"] != false {
		t.Errorf("resp = %v", resp)
	}
}

func TestTUIGraphBaseIsTheBranchItWasCutFrom(t *testing.T) {
	e, _ := remoteEnv(t)
	// dev is main plus two commits, pushed.
	e.git("checkout", "-q", "-b", "dev")
	e.commitOn("d1.txt", "dev one")
	e.commitOn("d2.txt", "dev two")
	e.git("push", "-q", "-u", "origin", "dev")
	// A branch cut from dev must show dev, not main.
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f.txt", "feature work")
	c := e.client()
	g, err := c.Graph(ctx(t))
	if err != nil || !g.Available || g.Base != "origin/dev" || g.Ahead != 1 || len(ownCommits(g)) != 1 || ownCommits(g)[0].Subject != "feature work" {
		t.Fatalf("graph = %+v, %v", g, err)
	}
	b, err := c.Branch(ctx(t))
	if err != nil || b.Base != "origin/dev" || len(b.Files) != 1 || b.Files[0].Path != "f.txt" {
		t.Errorf("B must use the same base: %+v, %v", b, err)
	}
	// A branch cut from main (older than dev) shows main.
	e.git("checkout", "-q", "-b", "hotfix", "origin/main")
	e.commitOn("h.txt", "hotfix")
	if g, _ = c.Graph(ctx(t)); g.Base != "origin/main" || g.Ahead != 1 {
		t.Errorf("hotfix graph = %+v", g)
	}
	// On the default branch itself the default branch is the base, even though
	// dev is closer.
	e.git("checkout", "-q", "main")
	if g, _ = c.Graph(ctx(t)); g.Base != "origin/main" || g.Ahead != 0 {
		t.Errorf("main graph = %+v", g)
	}
}

func TestTUIGraphBaseTiesGoToTheRemoteDefault(t *testing.T) {
	e, _ := remoteEnv(t)
	// dev and main point at the same commit: origin/HEAD (main) wins.
	e.git("push", "-q", "origin", "main:dev")
	e.git("fetch", "-q", "origin")
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f.txt", "work")
	g, err := e.client().Graph(ctx(t))
	if err != nil || g.Base != "origin/main" {
		t.Errorf("graph = %+v, %v", g, err)
	}
	// With origin/HEAD gone the conventional name order decides: main first.
	e.git("remote", "set-head", "origin", "-d")
	if g, _ = e.client().Graph(ctx(t)); g.Base != "origin/main" {
		t.Errorf("without origin/HEAD: %+v", g)
	}
}

func TestTUIGraphBaseWorksWithOnlyLocalBranches(t *testing.T) {
	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	e.git("checkout", "-q", "-b", "dev")
	e.commitOn("d.txt", "dev")
	e.git("checkout", "-q", "-b", "topic")
	e.commitOn("t.txt", "topic")
	g, err := e.client().Graph(ctx(t))
	if err != nil || g.Base != "dev" || g.Ahead != 1 {
		t.Errorf("graph = %+v, %v", g, err)
	}
}

func TestTUIGraphBaseOfStackedBranches(t *testing.T) {
	e, _ := remoteEnv(t)
	e.git("checkout", "-q", "-b", "feat")
	e.commitOn("f1.txt", "feat one")
	// feat2 is cut from feat and goes its own way.
	e.git("checkout", "-q", "-b", "feat2", "feat")
	e.commitOn("g.txt", "feat2 own")
	e.git("checkout", "-q", "feat")
	e.commitOn("f2.txt", "feat two")
	c := e.client()
	cx := ctx(t)
	// feat2 is nearer than main, but feat was not cut from it.
	g, err := c.Graph(cx)
	if err != nil || g.Base != "origin/main" || g.Ahead != 2 {
		t.Fatalf("feat graph = %+v, %v", g, err)
	}
	// feat2's reflog says it was created from feat.
	e.git("checkout", "-q", "feat2")
	if g, _ = c.Graph(cx); g.Base != "feat" || g.Ahead != 1 || len(ownCommits(g)) != 1 || ownCommits(g)[0].Subject != "feat2 own" {
		t.Errorf("feat2 graph = %+v", g)
	}
	if b, _ := c.Branch(cx); b.Base != "feat" {
		t.Errorf("B must use the same base: %+v", b)
	}

	// An integration branch cut from a commit, so its base is ranked: staging
	// was cut from one of dev's own commits and has moved on. It is dev's
	// child, not its base.
	e.git("checkout", "-q", "-b", "dev", strings.TrimSpace(e.git("rev-parse", "main")))
	e.commitOn("d1.txt", "dev one")
	e.git("checkout", "-q", "-b", "staging")
	e.commitOn("s1.txt", "staging one")
	e.git("checkout", "-q", "dev")
	e.commitOn("d2.txt", "dev two")
	if g, _ = c.Graph(cx); g.Base != "origin/main" || g.Ahead != 2 {
		t.Errorf("dev graph = %+v", g)
	}
	e.git("checkout", "-q", "staging")
	if g, _ = c.Graph(cx); g.Base != "dev" || g.Ahead != 1 || g.Behind != 1 {
		t.Errorf("staging graph = %+v", g)
	}
}

func TestTUIGraphBaseOfABranchCutWithoutAStartPoint(t *testing.T) {
	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	e.git("checkout", "-q", "-b", "dev")
	e.commitOn("d.txt", "dev one")
	e.git("checkout", "-q", "-b", "feat-a")
	for i := 1; i <= 3; i++ {
		e.commitOn(fmt.Sprintf("a%d.txt", i), fmt.Sprintf("feat-a %d", i))
	}
	// feat-b is stacked on feat-a; its reflog only says "Created from HEAD".
	e.git("checkout", "-q", "-b", "feat-b")
	e.commitOn("b1.txt", "feat-b 1")
	e.commitOn("b2.txt", "feat-b 2")
	c := e.client()
	cx := ctx(t)
	g, err := c.Graph(cx)
	if err != nil || g.Base != "feat-a" || g.Ahead != 2 || len(ownCommits(g)) != 2 || ownCommits(g)[1].Subject != "feat-b 1" {
		t.Fatalf("feat-b graph = %+v, %v", g, err)
	}
	if b, _ := c.Branch(cx); b.Base != "feat-a" || len(b.Files) != 2 {
		t.Errorf("B must use the same base: %+v", b)
	}
	e.git("checkout", "-q", "feat-a")
	if g, _ = c.Graph(cx); g.Base != "dev" || g.Ahead != 3 {
		t.Errorf("feat-a graph = %+v", g)
	}
}

func TestTUIGraphBaseFromAStaleLocalBranch(t *testing.T) {
	e, _ := remoteEnv(t)
	// origin/main is one commit ahead of the local main.
	e.commitOn("m.txt", "main moves")
	e.git("push", "-q", "origin", "main")
	e.git("reset", "-q", "--hard", "HEAD~1")
	e.git("checkout", "-q", "-b", "feat", "main")
	e.commitOn("f.txt", "feat work")
	// The agent rebases onto origin/main: the stale local main must not claim
	// main's commit as the branch's.
	e.git("rebase", "-q", "origin/main")
	g, err := e.client().Graph(ctx(t))
	if err != nil || g.Base != "origin/main" || g.Ahead != 1 || len(ownCommits(g)) != 1 || ownCommits(g)[0].Subject != "feat work" {
		t.Errorf("graph = %+v, %v", g, err)
	}
}

func TestTUIGraphBaseOfAMergedBranch(t *testing.T) {
	e, _ := remoteEnv(t)
	e.git("checkout", "-q", "-b", "other")
	e.commitOn("o.txt", "other work")
	e.git("checkout", "-q", "main")
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f1.txt", "feature one")
	e.commitOn("f2.txt", "feature two")
	// feature is merged into main with a merge commit.
	e.git("checkout", "-q", "main")
	e.git("merge", "-q", "--no-ff", "-m", "merge feature", "feature")
	e.git("push", "-q", "origin", "main")
	e.git("checkout", "-q", "feature")
	c := e.client()
	g, err := c.Graph(ctx(t))
	if err != nil || g.Base != "origin/main" || g.Ahead != 0 || g.Behind != 1 {
		t.Errorf("merged graph = %+v, %v", g, err)
	}
	if b, _ := c.Branch(ctx(t)); b.Base != "origin/main" || len(b.Files) != 0 {
		t.Errorf("merged B = %+v", b)
	}
}

func TestTUIGraphBaseIsKeptWhileTheBranchMovesForward(t *testing.T) {
	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	e.git("checkout", "-q", "-b", "dev")
	e.commitOn("d1.txt", "dev one")
	e.git("checkout", "-q", "main")
	e.commitOn("m.txt", "main one")
	// Cut from a commit, so the base is ranked.
	e.git("checkout", "-q", "-b", "feature", strings.TrimSpace(e.git("rev-parse", "dev")))
	e.commitOn("f.txt", "feature work")
	c := e.client()
	cx := ctx(t)
	if g, err := c.Graph(cx); err != nil || g.Base != "dev" || g.Ahead != 1 {
		t.Fatalf("graph = %+v, %v", g, err)
	}
	// Merging main leaves the branch 3 commits ahead of both, a tie main
	// would win; but the branch only moved forward, so the base stays.
	e.git("merge", "-q", "--no-ff", "-m", "merge main", "main")
	if g, _ := c.Graph(cx); g.Base != "dev" || g.Ahead != 3 {
		t.Errorf("after moving forward = %+v", g)
	}
	// A candidate moving ranks them again.
	e.git("checkout", "-q", "dev")
	e.commitOn("d2.txt", "dev two")
	e.git("checkout", "-q", "feature")
	if g, _ := c.Graph(cx); g.Base != "main" || g.Ahead != 3 {
		t.Errorf("after dev moved = %+v", g)
	}
}

func TestTUIBaseChoiceIsRememberedPerBranch(t *testing.T) {
	e, _ := remoteEnv(t)
	e.git("checkout", "-q", "-b", "dev")
	e.commitOn("d1.txt", "dev one")
	e.git("push", "-q", "-u", "origin", "dev")
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f.txt", "feature")
	e.git("checkout", "-q", "-b", "other", "origin/main")
	e.commitOn("o.txt", "other")
	c := e.client()
	cx := ctx(t)

	// On `other` (cut from main): list the options, best first.
	bs, err := c.Bases(cx)
	if err != nil || bs.Branch != "other" || bs.Current != "origin/main" || bs.Chosen || len(bs.Options) < 2 {
		t.Fatalf("bases = %+v, %v", bs, err)
	}
	if bs.Options[0].Ref != "origin/main" || bs.Options[0].Ahead != 1 {
		t.Errorf("best option = %+v", bs.Options[0])
	}
	for _, o := range bs.Options {
		if o.Ref == "other" || o.Ref == "origin/HEAD" || strings.HasSuffix(o.Ref, "/other") {
			t.Errorf("the branch itself is not a base: %+v", o)
		}
	}
	if err := c.SetBase(cx, "origin/dev"); err != nil {
		t.Fatal(err)
	}
	g, _ := c.Graph(cx)
	if g.Base != "origin/dev" || g.Ahead != 1 || g.Behind != 1 {
		t.Errorf("after choosing: %+v", g)
	}
	if bs, _ = c.Bases(cx); !bs.Chosen || bs.Current != "origin/dev" {
		t.Errorf("bases after choosing = %+v", bs)
	}
	if b, _ := c.Branch(cx); b.Base != "origin/dev" {
		t.Errorf("B ignores the choice: %+v", b)
	}
	// Another branch keeps its own base.
	e.git("checkout", "-q", "feature")
	if g, _ = c.Graph(cx); g.Base != "origin/dev" || g.Ahead != 1 {
		t.Errorf("feature graph = %+v", g)
	}
	if bs, _ = c.Bases(cx); bs.Chosen {
		t.Errorf("the choice leaked to another branch: %+v", bs)
	}
	// Back on `other` the choice is still there.
	e.git("checkout", "-q", "other")
	if g, _ = c.Graph(cx); g.Base != "origin/dev" {
		t.Errorf("choice forgotten: %+v", g)
	}
	// "" returns to the automatic choice.
	if err := c.SetBase(cx, ""); err != nil {
		t.Fatal(err)
	}
	if g, _ = c.Graph(cx); g.Base != "origin/main" {
		t.Errorf("after reset: %+v", g)
	}
	// A ref that is not a branch is refused; a choice that stops resolving is ignored.
	if err := c.SetBase(cx, "--upload-pack=x"); err == nil {
		t.Error("an arbitrary ref was accepted")
	}
	if err := c.SetBase(cx, "origin/dev"); err != nil {
		t.Fatal(err)
	}
	e.git("update-ref", "-d", "refs/remotes/origin/dev")
	if g, _ = c.Graph(cx); g.Base != "origin/main" {
		t.Errorf("a vanished choice: %+v", g)
	}
}

func TestTUIBasesRejectsOtherMethodsAndPullRequests(t *testing.T) {
	e, _ := remoteEnv(t)
	base, stop, err := startTUIEngine(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if code := httpStatus(t, "PUT", base+"/api/tui/bases"); code != 405 {
		t.Errorf("PUT = %d", code)
	}
	if code := httpStatus(t, "POST", base+"/api/tui/graph"); code != 405 {
		t.Errorf("POST graph = %d", code)
	}
	// A POST without the engine's Origin is refused like every state change.
	if code := httpStatus(t, "POST", base+"/api/tui/bases"); code != 400 && code != 403 {
		t.Errorf("POST without a body = %d", code)
	}
}

func TestTUIGraphInAPullRequestReview(t *testing.T) {
	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	mainSHA := strings.TrimSpace(e.git("rev-parse", "HEAD"))
	e.git("update-ref", "refs/px0/base/7", mainSHA)
	e.git("checkout", "-q", "-b", "pr-branch")
	e.commitOn("p1.txt", "pr one")
	e.commitOn("p2.txt", "pr two")
	prHead := strings.TrimSpace(e.git("rev-parse", "HEAD"))
	e.commitOn("mine.txt", "my fix on top")
	e.git("checkout", "-q", "--detach")
	// main moves on, which the PR does not have.
	e.git("update-ref", "refs/px0/base/7", mainSHA)

	pr := &prSession{
		target:   PRTarget{Owner: "o", Repo: "r"},
		meta:     PRMeta{Number: 7, BaseRef: "main", HeadRef: "pr-branch", HeadSHA: prHead},
		diffBase: mainSHA,
	}
	base, stop, err := serveTUIEngine(e.dir, pr)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := engine.NewHTTP(base, nil)
	g, err := c.Graph(ctx(t))
	if err != nil || !g.Available {
		t.Fatalf("graph = %+v, %v", g, err)
	}
	if g.Name != "pr-branch" || g.Base != "main" || g.MergeBase != mainSHA || g.Ahead != 3 || len(ownCommits(g)) != 3 {
		t.Errorf("graph = %+v", g)
	}
	if g.Upstream != "PR #7 head" || g.UpAhead != 1 || g.UpBehind != 0 {
		t.Errorf("upstream = %q ahead %d behind %d", g.Upstream, g.UpAhead, g.UpBehind)
	}
	if !ownCommits(g)[0].Unpushed || ownCommits(g)[1].Unpushed || ownCommits(g)[0].Subject != "my fix on top" {
		t.Errorf("commits = %+v", g.Commits)
	}
	// A pull request's base is fixed.
	if _, err := c.Bases(ctx(t)); err == nil || !strings.Contains(err.Error(), "fixed") {
		t.Errorf("bases in a PR: %v", err)
	}
	// Without a resolvable base the graph says so.
	e.git("update-ref", "-d", "refs/px0/base/7")
	if g, _ = c.Graph(ctx(t)); g.Available || !strings.Contains(g.Reason, "main") {
		t.Errorf("no base ref: %+v", g)
	}
}

// graphScreen is e.screen() with the branch graph panel on and a quick timer.
func (e *gitEnv) graphScreen() *tuiScreen {
	e.t.Helper()
	return e.graphScreenWith(fakePROpener{})
}

// graphScreenWith is graphScreen with opener opening the pull requests.
func (e *gitEnv) graphScreenWith(opener prreview.Opener) *tuiScreen {
	e.t.Helper()
	client := e.client()
	sw := engine.NewSwitch(client)
	reviewer := prreview.New(prreview.Config{Switch: sw, Opener: opener})
	cfg := app.Config{Engine: sw, Graph: sw, PollInterval: -1, RefreshInterval: 150 * time.Millisecond}
	installTUIFeatures(&cfg, client, reviewer)
	s := &tuiScreen{t: e.t, m: app.New(cfg), reviewer: reviewer, msgs: make(chan tea.Msg, 64)}
	e.t.Cleanup(s.m.Close)
	e.t.Cleanup(reviewer.Close)
	s.send(tea.WindowSizeMsg{Width: 200, Height: 40})
	s.run(s.m.Init())
	return s
}

func TestTUIGraphAndBranchViewFollowCommitsWithoutAKeyPress(t *testing.T) {
	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	e.git("checkout", "-q", "-b", "dev")
	e.commitOn("d.txt", "dev work")
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f1.txt", "first feature commit")
	s := e.graphScreen()
	s.waitFor("first feature commit")
	s.waitFor("feature → dev")

	// B opens the branch view; then the agent commits twice more.
	s.press("B")
	s.waitFor("feature vs dev")
	s.waitFor("f1.txt")
	e.commitOn("f2.txt", "second feature commit")
	s.waitFor("second feature") // the graph
	s.waitFor("f2.txt")         // the B view, which was already open
	e.commitOn("f3.txt", "third feature commit")
	s.waitFor("f3.txt")
	s.waitFor("↑3")

	// The agent switches branches: the graph follows.
	e.git("checkout", "-q", "dev")
	s.waitFor("dev → main")
}

// enginePROpener serves tuiTestPR through a real engine at base.
type enginePROpener struct{ base string }

func (o enginePROpener) Open(_ context.Context, url string, _ func(string)) (prreview.Session, error) {
	if url != tuiTestPR {
		return prreview.Session{}, fmt.Errorf("unknown pull request %s", url)
	}
	api := &engine.FakePR{PR: engine.PRInfo{Number: 7, Title: "Add pr", Base: "main", Head: "pr-branch", WriteAccess: true}}
	return prreview.Session{Client: engine.NewHTTP(o.base, nil), API: api, Close: func() {}}, nil
}

func TestTUIGraphShowsAnOpenPullRequest(t *testing.T) {
	pe := newGitEnv(t)
	pe.commitOn("a.txt", "init")
	mainSHA := strings.TrimSpace(pe.git("rev-parse", "HEAD"))
	pe.git("update-ref", "refs/px0/base/7", mainSHA)
	pe.git("checkout", "-q", "-b", "pr-branch")
	pe.commitOn("p1.txt", "pr one")
	prHead := strings.TrimSpace(pe.git("rev-parse", "HEAD"))
	pe.commitOn("mine.txt", "my fix on top")
	pe.git("checkout", "-q", "--detach")
	pr := &prSession{
		target:   PRTarget{Owner: "o", Repo: "r"},
		meta:     PRMeta{Number: 7, BaseRef: "main", HeadRef: "pr-branch", HeadSHA: prHead},
		diffBase: mainSHA,
	}
	prBase, stop, err := serveTUIEngine(pe.dir, pr)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f.txt", "local feature commit")
	s := e.graphScreenWith(enginePROpener{prBase})
	s.waitFor("local feature commit")
	if _, err := s.reviewer.Open(ctx(t), tuiTestPR, nil); err != nil {
		t.Fatal(err)
	}
	s.waitFor("pr-branch → main")
	s.waitFor("my fix on top")
	s.waitFor("upstream PR #7 head ↑1")
	// Its commits open from the pull request's checkout, which the local
	// repository does not have.
	s.send(tea.KeyPressMsg{Code: tea.KeyTab})
	s.send(tea.KeyPressMsg{Code: tea.KeyEnter})
	s.waitFor("1 files +1")
}

func TestTUIGraphFollowsAPullRequestSwitch(t *testing.T) {
	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f.txt", "local feature commit")
	s := e.graphScreen()
	s.waitFor("local feature commit")
	// The fake pull request's engine cannot draw a graph: the panel says so
	// instead of showing the local branch under a pull request.
	if _, err := s.reviewer.Open(ctx(t), tuiTestPR, nil); err != nil {
		t.Fatal(err)
	}
	s.waitFor("No graph")
}

func TestTUIFetchMovesTheBaseLaneAndNothingElse(t *testing.T) {
	e, bare := remoteEnv(t)
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f.txt", "feature work")
	c := e.client()
	cx := ctx(t)
	g, err := c.Graph(cx)
	if err != nil || g.Base != "origin/main" || g.Behind != 0 || len(g.Commits) != 2 {
		t.Fatalf("graph = %+v, %v", g, err)
	}
	// Someone else lands a commit on main. Until a fetch, nothing sees it, however
	// long the graph is read.
	pushToMain(t, bare, "main moves on")
	if g, _ = c.Graph(cx); g.Behind != 0 || len(g.Commits) != 2 {
		t.Fatalf("the graph moved without a fetch: %+v", g)
	}
	branchBefore := strings.TrimSpace(e.git("rev-parse", "HEAD"))

	msg, err := c.Fetch(cx)
	if err != nil || msg != "fetched origin" {
		t.Fatalf("fetch = %q, %v", msg, err)
	}
	g, _ = c.Graph(cx)
	if g.Behind != 1 || g.Ahead != 1 || len(g.Commits) != 3 {
		t.Fatalf("after the fetch: %+v", g)
	}
	var moved engine.GraphCommit
	for _, cm := range g.Commits {
		if cm.Subject == "main moves on" {
			moved = cm
		}
	}
	if !moved.Incoming || moved.Class != engine.ClassBase || moved.Hash != g.BaseHead {
		t.Errorf("the new base commit: %+v", moved)
	}
	if strings.TrimSpace(e.git("rev-parse", "HEAD")) != branchBefore || strings.TrimSpace(e.git("branch", "--show-current")) != "feature" {
		t.Error("a fetch moved the branch")
	}
	if _, err := os.Stat(filepath.Join(e.dir, "m.txt")); err == nil {
		t.Error("a fetch touched the working tree")
	}
}

func TestTUIFetchRefusals(t *testing.T) {
	e := newGitEnv(t)
	e.commitOn("a.txt", "init")
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f.txt", "feature work")
	_, err := e.client().Fetch(ctx(t))
	if err == nil || !strings.Contains(err.Error(), "local branch") {
		t.Errorf("a local base has no remote to fetch: %v", err)
	}
	r, _ := remoteEnv(t)
	r.git("remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	if _, err := r.client().Fetch(ctx(t)); err == nil || !strings.Contains(err.Error(), "git fetch origin") {
		t.Errorf("a fetch that fails shows git's reason: %v", err)
	}
	// GET is not a fetch.
	base, stop, err := startTUIEngine(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if got := httpStatus(t, http.MethodGet, base+"/api/tui/fetch"); got == http.StatusOK {
		t.Errorf("GET /api/tui/fetch = %d", got)
	}
}

// pushToMain lands a commit with msg on bare's main from another clone.
func pushToMain(t *testing.T, bare, msg string) {
	t.Helper()
	other := t.TempDir()
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if out, err := exec.Command("git", "clone", "-q", bare, other).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	run(other, "config", "user.email", "o@o")
	run(other, "config", "user.name", "o")
	if err := os.WriteFile(filepath.Join(other, "m.txt"), []byte(msg+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(other, "add", "-A")
	run(other, "commit", "-q", "-m", msg)
	run(other, "push", "-q", "origin", "main")
}

func TestTUIFetchIsRefusedInAPullRequestReview(t *testing.T) {
	e, bare := remoteEnv(t)
	e.git("checkout", "-q", "-b", "feature")
	e.commitOn("f.txt", "feature work")
	pushToMain(t, bare, "main moves on")
	originMain := func() string { return strings.TrimSpace(e.git("rev-parse", "origin/main")) }
	before := originMain()
	s := e.graphScreen()
	s.waitFor("feature work")
	if _, err := s.reviewer.Open(ctx(t), tuiTestPR, nil); err != nil {
		t.Fatal(err)
	}
	s.send(tea.KeyPressMsg{Code: tea.KeyTab})
	s.press("F")
	s.waitFor("No fetch in a pull request review")
	if originMain() != before {
		t.Fatal("a pull request review fetched the local repository")
	}
	// Back on the local changes the same key fetches.
	s.reviewer.Leave()
	s.press("F")
	s.waitFor("Fetched: fetched origin")
	if originMain() == before {
		t.Error("the fetch did not move origin/main")
	}
}

func TestTUIGraphKeysHideNoGlobalKey(t *testing.T) {
	e := newGitEnv(t)
	client := e.client()
	sw := engine.NewSwitch(client)
	reviewer := prreview.New(prreview.Config{Switch: sw})
	cfg := app.Config{Engine: sw, Graph: sw}
	installTUIFeatures(&cfg, client, reviewer)
	nav.Install(&cfg, sw)
	fetchKeys := 0
	for _, sec := range cfg.Keys.Help(keymap.Graph) {
		for _, b := range sec.Bindings {
			for _, k := range b.Keys {
				if a, ok := cfg.Keys.Lookup(keymap.Global, k); ok {
					t.Errorf("graph key %q (%s) hides the global %s", k, b.Action, a)
				}
				if got, _ := cfg.Keys.Lookup(keymap.Graph, k); got == gitactions.Fetch {
					fetchKeys++
				}
			}
		}
	}
	if fetchKeys == 0 {
		t.Error("the graph has no fetch key")
	}
}
