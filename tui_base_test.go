package main

import (
	"context"
	"strings"
	"testing"
)

// stubPRBase replaces the pull request lookup for one test and clears the
// lookup cache.
func stubPRBase(t *testing.T, f func(root, cur string) string) {
	t.Helper()
	old := prBaseLookup
	prBaseLookup = func(_ context.Context, root, cur string) string { return f(root, cur) }
	tuiBases.Lock()
	tuiBases.prBase = map[string]prBaseEntry{}
	tuiBases.Unlock()
	t.Cleanup(func() {
		prBaseLookup = old
		tuiBases.Lock()
		tuiBases.prBase = map[string]prBaseEntry{}
		tuiBases.Unlock()
	})
}

func commitFile(e *gitEnv, name, msg string) {
	e.file(name, msg+"\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", msg)
}

// stackEnv builds main <- parent <- child, with parent also on origin.
func stackEnv(t *testing.T) *gitEnv {
	e, _ := remoteEnv(t)
	e.git("checkout", "-q", "-b", "parent")
	commitFile(e, "p.txt", "parent work")
	e.git("push", "-q", "origin", "parent")
	e.git("checkout", "-q", "-b", "child")
	commitFile(e, "c.txt", "child work")
	return e
}

func TestBaseOfOpenPullRequestRanksFirst(t *testing.T) {
	e := stackEnv(t)
	// Make the creation point unhelpful: a reflog that names no branch.
	e.git("checkout", "-q", "--detach")
	e.git("branch", "-q", "-f", "child", "HEAD")
	e.git("checkout", "-q", "child")
	stubPRBase(t, func(_, cur string) string {
		if cur == "child" {
			return "parent"
		}
		return ""
	})
	if got := tuiBaseRef(e.dir); got != "origin/parent" {
		t.Fatalf("base = %q, want origin/parent", got)
	}
	found := false
	for _, o := range gitBaseOptions(e.dir, "child", true) {
		found = found || o.Ref == "origin/parent"
	}
	if !found {
		t.Errorf("origin/parent missing from the base picker")
	}
}

func TestPullRequestBaseFallsBackToLocalBranch(t *testing.T) {
	e := newGitEnv(t)
	commitFile(e, "a.txt", "init")
	e.git("checkout", "-q", "-b", "parent")
	commitFile(e, "p.txt", "parent")
	e.git("checkout", "-q", "-b", "child")
	commitFile(e, "c.txt", "child")
	stubPRBase(t, func(_, _ string) string { return "parent" })
	opts := gitBaseOptions(e.dir, "child", true)
	if len(opts) == 0 || opts[0].Ref != "parent" {
		t.Fatalf("options = %+v, want parent first", opts)
	}
}

func TestChosenBaseBeatsPullRequestBase(t *testing.T) {
	e := stackEnv(t)
	stubPRBase(t, func(_, _ string) string { return "parent" })
	tuiBases.Lock()
	tuiBases.chosen[e.dir+"\x00child"] = "origin/main"
	tuiBases.Unlock()
	t.Cleanup(func() {
		tuiBases.Lock()
		delete(tuiBases.chosen, e.dir+"\x00child")
		tuiBases.Unlock()
	})
	if got := tuiBaseRef(e.dir); got != "origin/main" {
		t.Fatalf("base = %q, want the chosen origin/main", got)
	}
}

func TestDetachedCreationPointResolvesToBranch(t *testing.T) {
	e := stackEnv(t)
	e.git("checkout", "-q", "--detach", "origin/parent")
	e.git("checkout", "-q", "-b", "stacked")
	commitFile(e, "s.txt", "stacked work")
	stubPRBase(t, func(_, _ string) string { return "" })
	// Reflog of the branch: Created from HEAD; HEAD was detached at origin/parent.
	if log := e.git("reflog", "show", "--format=%gs", "stacked"); !strings.Contains(log, "Created from HEAD") {
		t.Fatalf("reflog = %q", log)
	}
	opts := gitBaseOptions(e.dir, "stacked", true)
	if len(opts) == 0 || (opts[0].Ref != "parent" && opts[0].Ref != "origin/parent") {
		t.Fatalf("options = %+v, want the parent branch first", opts)
	}
}

func TestNoPullRequestLookupLeavesRankingUnchanged(t *testing.T) {
	e := stackEnv(t)
	stubPRBase(t, func(_, _ string) string { return "" })
	// child was created from parent by name: unchanged behaviour.
	if got := tuiBaseRef(e.dir); got != "parent" && got != "origin/parent" {
		t.Fatalf("base = %q", got)
	}
	// A branch cut from main still compares with the remote default.
	e.git("checkout", "-q", "main")
	e.git("checkout", "-q", "-b", "topic")
	commitFile(e, "t.txt", "topic")
	if got := tuiBaseRef(e.dir); got != "origin/main" {
		t.Fatalf("base = %q, want origin/main", got)
	}
}

func TestPullRequestLookupIsCached(t *testing.T) {
	e := stackEnv(t)
	n := 0
	stubPRBase(t, func(_, _ string) string { n++; return "" })
	for i := 0; i < 3; i++ {
		gitBaseOptions(e.dir, "child", true)
	}
	if n != 1 {
		t.Errorf("lookups = %d, want 1", n)
	}
}
