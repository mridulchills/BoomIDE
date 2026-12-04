package prreview

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
)

func TestListAndOpenPullRequest(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.wantScreen("local.go", "localrepo")

	h.key("R")
	h.wantScreen("Open pull requests", "#7", "Add A", "ann", "✓ approved", "Wip thing", "draft", "✗ changes", "Needs work")
	h.wantNoScreen("Local changes (leave", "showing newest")
	h.key("esc")
	h.wantNoScreen("Open pull requests")

	h.key("R", "down", "up", "enter")
	if len(w.opener.opened) != 1 || w.opener.opened[0] != prURL {
		t.Fatalf("opened = %v", w.opener.opened)
	}
	// The diff is the pull request's, with the existing comment under its line.
	h.wantScreen("PR #7 Add A", "a.go", "func A() {}", "▌ @bob", "▌ why not return an error?", "Opened PR #7 Add A")
	h.wantNoScreen("local.go")
	if info, ok := h.rv.Active(); !ok || info.Number != 7 {
		t.Errorf("Active = %+v %v", info, ok)
	}
}

func TestListShowsProgressAndCancel(t *testing.T) {
	w := newWorld()
	w.opener.gate = make(chan struct{})
	w.opener.progress = "Fetching PR #7 head"
	h := newHarness(t, w)
	h.key("R", "enter")
	h.wantScreen("Opening #7 Add A", "esc cancel")
	h.key("j") // keys other than esc do nothing while opening
	h.key("esc")
	h.wantNoScreen("Opening #7")
	close(w.opener.gate)
	h.settle()
	if _, ok := h.rv.Active(); ok {
		t.Error("a cancelled open must not leave a pull request active")
	}
	if w.opener.closedCount() != 1 {
		t.Errorf("the session that arrived after cancel must be closed, closed = %d", w.opener.closedCount())
	}
	h.wantScreen("local.go")
}

func TestListShowsProgressText(t *testing.T) {
	w := newWorld()
	w.opener.gate = make(chan struct{})
	h := newHarness(t, w)
	h.key("R", "enter")
	h.rvProgress("Computing merge base")
	h.send(progressMsg{seq: h.rv.list.seq})
	h.wantScreen("Computing merge base")
	close(w.opener.gate)
	h.settle()
}

func (h *harness) rvProgress(s string) { h.rv.list.progress.set(s) }

func TestListSaysWhenGitHubHasMore(t *testing.T) {
	w := newWorld()
	w.localAPI.Summaries = nil
	for i := 100; i > 50; i-- {
		w.localAPI.Summaries = append(w.localAPI.Summaries, engine.PRSummary{Number: i, Title: fmt.Sprintf("pr %d", i), URL: fmt.Sprintf("u%d", i)})
	}
	w.localAPI.More = true
	h := newHarness(t, w)
	h.key("R")
	h.wantScreen("showing newest 50 open PRs", "#100", "pr 100")
	for range 49 {
		h.key("j")
	}
	h.wantScreen("showing newest 50 open PRs", "#51", "pr 51")
}

func TestOpenFailureStaysInList(t *testing.T) {
	w := newWorld()
	w.opener.err = errors.New("git fetch PR head: authentication failed")
	h := newHarness(t, w)
	h.key("R", "enter")
	h.wantScreen("Open pull requests", "authentication failed", "Wip thing")
	if _, ok := h.rv.Active(); ok {
		t.Error("nothing should be open")
	}
	h.key("esc")
	h.wantScreen("local.go")
}

func TestListErrorsShowTheStep(t *testing.T) {
	w := newWorld()
	w.localAPI.ListErr = errors.New("px0 has no GitHub token, and listing pull requests needs one. Run `gh auth login` in a shell, then press R again.")
	h := newHarness(t, w)
	h.key("R")
	h.wantScreen("gh auth login", "press R again")

	// An empty repository is said plainly, not left blank.
	w2 := newWorld()
	w2.localAPI.Summaries = nil
	h2 := newHarness(t, w2)
	h2.key("R")
	h2.wantScreen("No open pull requests")

	// No pull request source at all.
	w3 := newWorld()
	h3 := newHarness(t, w3)
	h3.rv.cfg.Local = nil
	h3.key("R")
	h3.wantScreen("no pull request source")
}

func TestOpenerTextCannotDriveTheTerminal(t *testing.T) {
	w := newWorld()
	w.opener.err = errors.New("git clone PR head: remote: \x1b]52;c;aGk=\x07denied\u009d0;x\u009c")
	h := newHarness(t, w)
	h.key("R", "enter")
	h.wantScreen("remote: ]52;c;aGk=denied0;x")
	if raw := h.m.View().Content; strings.Contains(raw, "\x1b]") || strings.Contains(raw, "\x07") || strings.ContainsRune(raw, 0x9d) {
		t.Errorf("open error reached the terminal with its control characters: %q", raw)
	}

	h.rvProgress("Cloning \x1b]0;pwned\x07 head")
	if got := h.rv.list.progress.get(); got != "Cloning ]0;pwned head" {
		t.Errorf("progress = %q", got)
	}
}

func TestEnterWhileTheListLoadsDoesNotLeave(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.openPR()

	h.send(keyMsg("R"))
	h.send(keyMsg("enter")) // the list has not arrived yet
	h.settle()
	if _, ok := h.rv.Active(); !ok {
		t.Fatal("enter on the loading list left the pull request")
	}
	h.wantScreen("Local changes (leave this pull request)", "reviewing #7", "Wip thing")
}

func TestLeavePullRequestFromList(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.openPR()

	h.key("R")
	h.wantScreen("Local changes (leave this pull request)", "reviewing #7")
	h.key("up", "enter") // the cursor starts on the first pull request; the row above leaves
	h.wantScreen("local.go", "localrepo", "Back to local changes")
	if _, ok := h.rv.Active(); ok {
		t.Error("leaving should end the review")
	}
	if w.opener.closedCount() < 1 {
		t.Error("the pull request session should be closed")
	}
}

func TestOpeningAnotherPullRequestClosesTheFirst(t *testing.T) {
	w := newWorld()
	second := engine.NewFake(engine.Meta{Name: "other", Git: true, Ready: true}, engine.Snapshot{Git: true}, nil)
	w.opener.sessions["https://github.com/o/r/pull/8"] = Session{Client: second, API: &engine.FakePR{PR: engine.PRInfo{Number: 8, Title: "Wip thing"}}}
	h := newHarness(t, w)
	h.openPR()
	h.key("R", "down", "enter") // the cursor starts on the first pull request, below the "leave" row
	h.wantScreen("PR #8 Wip thing")
	if w.opener.closedCount() != 1 {
		t.Errorf("first session should be closed, closed = %d", w.opener.closedCount())
	}
}

func TestCommentFlow(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)

	// Not reviewing yet.
	h.key("tab", "c")
	h.wantScreen("not reviewing a pull request")
	h.key("tab")

	h.openPR()
	h.key("tab", "c")
	h.wantScreen("select lines first")
	h.key("j", "V", "j") // lines 1..2 selected
	h.key("c")
	h.wantScreen("Comment on a.go:1-2", "Attaches to line 2 (new side)", "enter save draft")

	h.key("enter")
	h.wantScreen("write a comment first")

	h.typeText("use errors.Is")
	h.key("ctrl+j")
	h.typeText("here")
	h.wantScreen("use errors.Is", "here")
	h.key("enter")
	if len(w.prAPI.Calls) == 0 {
		t.Fatal("no calls")
	}
	h.wantNoScreen("Comment on a.go")
	h.wantScreen("Draft saved on a.go:1-2 (1 waiting")
	d, _ := w.prAPI.Drafts(context.Background())
	if len(d) != 1 || d[0].Path != "a.go" || d[0].Line != 2 || d[0].Old || d[0].Body != "use errors.Is\nhere" {
		t.Fatalf("drafts = %+v", d)
	}
	// The draft shows in the diff straight away, in its own color of note.
	h.wantScreen("▌ draft", "▌ use errors.Is", "▌ here")
}

func TestCommentOnOldSideAndEscape(t *testing.T) {
	w := newWorld()
	w.pr.Set(engine.Key{Path: "a.go", Group: engine.Unstaged}, engine.FileDiff{Path: "a.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: []engine.Row{
		{Kind: engine.Del, OldLine: 1, Text: "old"}, {Kind: engine.Add, NewLine: 1, Text: "new"}}}}})
	h := newHarness(t, w)
	h.openPR()
	h.key("tab", "j", "h", "V", "c")
	h.wantScreen("Comment on a.go:1", "old side")
	h.typeText("no")
	h.key("esc")
	h.wantNoScreen("Comment on")
	h.key("c")
	h.wantScreen("Comment on a.go:1")
	h.typeText("gone")
	h.key("enter")
	d, _ := w.prAPI.Drafts(context.Background())
	if len(d) != 1 || !d[0].Old || d[0].Line != 1 {
		t.Fatalf("drafts = %+v", d)
	}
}

func TestCommentErrorIsShown(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.openPR()
	h.selectLines(1)
	w.prAPI.AddErr = errors.New("422 line is not part of the diff")
	h.key("c")
	h.typeText("x")
	h.key("enter")
	h.wantScreen("Comment on", "line is not part of the diff")
	h.key("j") // typing still works after the failure
	h.key("esc")
}

func TestReadOnlyShowsTheExactStep(t *testing.T) {
	w := newWorld()
	w.prAPI.PR.ReadOnly = true
	w.prAPI.ForgeInfo = engine.PRForge{Label: "GitHub", CLI: "gh auth login"}
	h := newHarness(t, w)
	h.openPR()
	h.selectLines(1)
	for _, k := range []string{"c", "A", "X", "M"} {
		h.key(k)
		h.wantScreen("Read-only", "has no GitHub", "gh auth login", "GITHUB_TOKEN", "again (R)")
		h.key("esc")
		h.wantNoScreen("Read-only")
	}
	if d, _ := w.prAPI.Drafts(context.Background()); len(d) != 0 {
		t.Error("nothing may be posted without a token")
	}
	// Without a CLI to name, the hint says where tokens come from.
	if s := authStep(engine.PRForge{Hint: "set GH_TOKEN"}); !strings.Contains(s, "set GH_TOKEN") {
		t.Errorf("authStep = %q", s)
	}
	if s := authStep(engine.PRForge{}); !strings.Contains(s, "gh auth login") || !strings.Contains(s, "GitHub token") {
		t.Errorf("authStep = %q", s)
	}
}

func TestApproveSendsDrafts(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.openPR()
	h.selectLines(1)
	h.key("c")
	h.typeText("nit")
	h.key("enter")

	h.key("A")
	h.wantScreen("Submit review of #7 Add A", "1 draft comment(s)", "Approve", "Request changes", "Comment")
	h.typeText("lgtm")
	h.key("enter")
	h.wantScreen("Approved: PR #7 (1 comments sent)")
	if len(w.prAPI.Submitted) != 1 {
		t.Fatalf("submitted = %+v", w.prAPI.Submitted)
	}
	s := w.prAPI.Submitted[0]
	if s.Verdict != engine.VerdictApprove || s.Body != "lgtm" || len(s.Drafts) != 1 || s.Drafts[0].Body != "nit" {
		t.Errorf("submission = %+v", s)
	}
	h.wantNoScreen("▌ draft") // drafts are gone from the diff once sent
}

func TestRequestChangesNeedsSomething(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.openPR()
	h.key("X")
	h.wantScreen("Submit review of #7")
	h.key("enter")
	h.wantScreen("needs a summary or at least one draft comment")
	h.key("tab") // request changes -> comment
	h.key("tab") // comment -> approve
	h.key("tab") // approve -> request changes
	h.typeText("please fix")
	h.key("enter")
	h.wantScreen("Requested changes: PR #7 (0 comments sent)")
	if got := w.prAPI.Submitted[0]; got.Verdict != engine.VerdictRequestChanges || got.Body != "please fix" {
		t.Errorf("submission = %+v", got)
	}

	// Approve with nothing at all is allowed.
	h.key("A", "enter")
	h.wantScreen("Approved: PR #7")
}

func TestSubmitWithoutWriteAccessOnlyComments(t *testing.T) {
	w := newWorld()
	w.prAPI.PR.WriteAccess = false
	h := newHarness(t, w)
	h.openPR()
	h.selectLines(1)
	h.key("c")
	h.typeText("q")
	h.key("enter")
	h.key("A")
	h.wantScreen("No write access here: GitHub only allows comment reviews")
	h.key("tab") // nothing else to cycle to
	h.key("enter")
	h.wantScreen("Review sent: PR #7 (1 comments sent)")
	if got := w.prAPI.Submitted[0].Verdict; got != engine.VerdictComment {
		t.Errorf("verdict = %q", got)
	}
}

func TestSubmitErrorIsShown(t *testing.T) {
	w := newWorld()
	w.prAPI.SubmitErr = errors.New("Can not approve your own pull request")
	h := newHarness(t, w)
	h.openPR()
	h.key("A", "enter")
	h.wantScreen("Submit review", "Can not approve your own pull request")
	h.key("esc")
	h.wantNoScreen("Submit review")
	h.key("A")
	h.send(keyMsg("ctrl+c"))
	h.settle()
}

func TestMergeFlow(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.openPR()
	h.key("M")
	h.wantScreen("Merge #7 Add A", "add-a → main", "state: clean", "Method:", "squash", "merge", "Commit message:", "Add A (#7)", "* add func")

	h.key("tab")
	h.wantScreen("Merge #7", "Commit message:", "Add A") // the merge method's own message
	h.key("tab")
	h.key("enter")
	h.wantScreen("Merge #7 into main with squash? This cannot be undone.", "y merge")
	h.key("n") // anything else goes back
	h.wantNoScreen("This cannot be undone")
	h.key("enter", "y")
	h.wantScreen("Merged PR #7 (squash)")
	if len(w.prAPI.Merged) != 1 || w.prAPI.Merged[0].Method != "squash" || w.prAPI.Merged[0].Msg.Title != "Add A (#7)" {
		t.Errorf("merged = %+v", w.prAPI.Merged)
	}
}

func TestMergeRefusals(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*engine.PRMergeStatus)
		want string
	}{
		{"conflicts", func(s *engine.PRMergeStatus) { s.State = "conflicts" }, "merge conflicts with main"},
		{"behind", func(s *engine.PRMergeStatus) { s.State = "behind" }, "behind main"},
		{"blocked", func(s *engine.PRMergeStatus) { s.State, s.Reason = "blocked", "approvals" }, "approvals"},
		{"blocked no reason", func(s *engine.PRMergeStatus) { s.State = "blocked" }, "required reviews or checks"},
		{"draft", func(s *engine.PRMergeStatus) { s.State = "draft" }, "still a draft"},
		{"unknown", func(s *engine.PRMergeStatus) { s.State = "unknown" }, "still working out"},
		{"merged", func(s *engine.PRMergeStatus) { s.State = "merged" }, "already merged"},
		{"closed", func(s *engine.PRMergeStatus) { s.State = "closed" }, "is closed"},
		{"odd state", func(s *engine.PRMergeStatus) { s.State = "weird" }, `weird`},
		{"stale", func(s *engine.PRMergeStatus) { s.Stale = true }, "new commits since it was opened"},
		{"rewritten", func(s *engine.PRMergeStatus) { s.Rewritten = true }, "rebased but not pushed"},
		{"in progress", func(s *engine.PRMergeStatus) { s.InProgress = "rebase" }, "rebase is in progress"},
		{"no rights", func(s *engine.PRMergeStatus) { s.CanMerge = false }, "token cannot merge"},
		{"no methods", func(s *engine.PRMergeStatus) { s.Methods = nil }, "allows no merge method"},
		{"no base", func(s *engine.PRMergeStatus) { s.State, s.Base = "conflicts", "" }, "the base branch"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld()
			c.mod(&w.prAPI.Status)
			h := newHarness(t, w)
			h.openPR()
			h.key("M")
			h.wantScreen("Cannot merge.", c.want)
			h.key("enter")
			h.wantNoScreen("This cannot be undone")
			h.key("esc")
			if len(w.prAPI.Merged) != 0 {
				t.Error("a refused merge must send nothing")
			}
		})
	}
}

func TestUnstableMergeWarnsButAllows(t *testing.T) {
	w := newWorld()
	w.prAPI.Status.State = "unstable"
	h := newHarness(t, w)
	h.openPR()
	h.key("M")
	h.wantScreen("Some non-required checks are failing", "Method:")
	h.key("enter", "y")
	h.wantScreen("Merged PR #7")
}

func TestMergeErrorsAreShown(t *testing.T) {
	w := newWorld()
	w.prAPI.StatusErr = errors.New("github is down")
	h := newHarness(t, w)
	h.openPR()
	h.key("M")
	h.wantScreen("github is down")
	h.key("enter") // nothing to confirm
	h.key("esc")

	w2 := newWorld()
	w2.prAPI.MergeErr = errors.New("the PR has new commits since this checkout; pull and review them, then merge")
	h2 := newHarness(t, w2)
	h2.openPR()
	h2.key("M", "enter", "y")
	h2.wantScreen("new commits since this checkout")
	h2.key("q")
	h2.wantNoScreen("Merge #7")
}

func TestFixSendsTheCommentToTheAgent(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.key("f")
	h.wantScreen("not reviewing a pull request")
	h.wantNoScreen("Review comments on")
	h.openPR()
	h.key("f")
	h.wantScreen("Review comments on #7", "a.go:2", "@bob", "f/enter send to agent")
	h.key("enter")
	h.wantScreen("Sent a.go:2 to the agent")
	h.wantNoScreen("Review comments on")
	want := selection.Selection{Path: "a.go", Side: selection.New, StartLine: 2, EndLine: 2, Text: "func A() {}", Context: wantContext}
	if len(h.sink.sels) != 1 || h.sink.sels[0] != want || h.sink.comments[0] != "@bob: why not return an error?" {
		t.Errorf("sink got %+v %q", h.sink.sels, h.sink.comments)
	}
}

// wantContext is what the agent is told about pull request 7 in newWorld.
const wantContext = "PR #7 (o:add-a -> main, head abcdef1)\n" +
	"Paths below are relative to the PR checkout /tmp/px0-pr-7, a temporary read-only reference that BoomIDE deletes when it leaves the PR\n" +
	"Make any fix on the head branch o:add-a in your own checkout"

// A fork's branch is not in the reviewer's clone, and may share its name with
// a branch that is: the agent must be told whose branch the fix goes on.
func TestContextNamesTheForkThatHoldsTheHeadBranch(t *testing.T) {
	w := newWorld()
	w.prAPI.PR.Head, w.prAPI.PR.HeadOwner = "main", "contributor"
	h := newHarness(t, w)
	h.openPR()
	if err := h.m.SendToAgent(selection.Selection{Path: "a.go", StartLine: 2, EndLine: 2, Text: "func A() {}"}, "hi"); err != nil {
		t.Fatal(err)
	}
	want := "PR #7 (contributor:main -> main, head abcdef1)\n" +
		"Paths below are relative to the PR checkout /tmp/px0-pr-7, a temporary read-only reference that BoomIDE deletes when it leaves the PR\n" +
		"Make any fix on the head branch contributor:main in your own checkout"
	if got := h.sink.sels[0].Context; got != want {
		t.Errorf("context = %q\nwant      %q", got, want)
	}
}

// refreshAfterPush makes the forge return comments after a push, moves the
// store's clock past commentTTL and reads a diff, which refreshes the comments
// in the background the way the app's own diff reads do, then waits for it.
func refreshAfterPush(t *testing.T, h *harness, w *world, comments []engine.PRComment) {
	t.Helper()
	w.prAPI.Existing = comments
	st := h.rv.active().store
	st.mu.Lock()
	later := st.now().Add(commentTTL + time.Second)
	st.now = func() time.Time { return later }
	st.mu.Unlock()
	if _, err := h.sw.Diff(context.Background(), "a.go", engine.Unstaged); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st.mu.Lock()
		done := st.fetched.Equal(later) && !st.refreshing
		st.mu.Unlock()
		if done {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the comments were not refreshed")
}

// A push to another file moves GitHub's commit_id to the new head, where the
// comment's line is the same; the line already known in the checkout stays.
func TestCommentRefreshAfterAPushToAnotherFileKeepsTheLine(t *testing.T) {
	const head, pushed = "abcdef1234567890", "fedcba9876543210"
	w := newWorld()
	w.prAPI.Existing = []engine.PRComment{
		{ID: 5, Path: "a.go", Line: 2, Commit: head, OriginalCommit: "0123456", OriginalLine: 1, Author: "bob", Body: "why not return an error?"},
	}
	h := newHarness(t, w)
	h.openPR()
	refreshAfterPush(t, h, w, []engine.PRComment{
		{ID: 5, Path: "a.go", Line: 2, Commit: pushed, OriginalCommit: "0123456", OriginalLine: 1, Author: "bob", Body: "why not return an error?"},
	})
	fd, err := h.sw.Diff(context.Background(), "a.go", engine.Unstaged)
	if err != nil {
		t.Fatal(err)
	}
	if len(fd.Notes) != 1 || fd.Notes[0].Line != 2 {
		t.Fatalf("notes after the refresh = %+v, want bob's at line 2", fd.Notes)
	}
	h.key("f")
	h.wantNoScreen("(outdated)")
	h.key("enter")
	want := selection.Selection{Path: "a.go", Side: selection.New, StartLine: 2, EndLine: 2, Text: "func A() {}", Context: wantContext}
	if len(h.sink.sels) != 1 || h.sink.sels[0] != want {
		t.Fatalf("bob's comment sent as %+v", h.sink.sels)
	}
}

// After the author pushes, GitHub counts lines in the new head, but the
// checkout stays at the head it was opened at. The 60-second comment refresh
// must keep each line counted in the checkout's commit, or mark the comment
// outdated, never move it to a line of the new head.
func TestCommentRefreshAfterAPushKeepsTheCheckoutsLines(t *testing.T) {
	const head, pushed = "abcdef1234567890", "fedcba9876543210"
	w := newWorld()
	w.prAPI.Existing = []engine.PRComment{
		{ID: 5, Path: "a.go", Line: 2, Commit: head, OriginalCommit: head, OriginalLine: 2, Author: "bob", Body: "why not return an error?"},
	}
	h := newHarness(t, w)
	h.openPR()
	h.wantScreen("▌ why not return an error?")

	// The push adds 10 lines above bob's line; ann comments on the new head.
	refreshAfterPush(t, h, w, []engine.PRComment{
		{ID: 5, Path: "a.go", Line: 12, Commit: pushed, OriginalCommit: head, OriginalLine: 2, Author: "bob", Body: "why not return an error?"},
		{ID: 6, Path: "a.go", Line: 3, Commit: pushed, OriginalCommit: pushed, OriginalLine: 3, Author: "ann", Body: "pushed line"},
	})
	fd, err := h.sw.Diff(context.Background(), "a.go", engine.Unstaged)
	if err != nil {
		t.Fatal(err)
	}
	if len(fd.Notes) != 1 || fd.Notes[0].Line != 2 || fd.Notes[0].Head != "@bob" {
		t.Fatalf("notes after the refresh = %+v, want only bob's at line 2", fd.Notes)
	}

	h.key("f")
	h.wantScreen("a.go:2", "a.go:3 (outdated)")
	h.wantNoScreen("a.go:12")
	h.key("enter")
	want := selection.Selection{Path: "a.go", Side: selection.New, StartLine: 2, EndLine: 2, Text: "func A() {}", Context: wantContext}
	if len(h.sink.sels) != 1 || h.sink.sels[0] != want {
		t.Fatalf("bob's comment sent as %+v", h.sink.sels)
	}
	h.key("f", "j", "enter")
	got := h.sink.sels[1]
	if got.StartLine != 3 || got.Text != "" || !strings.Contains(got.Note, "outdated") || !strings.Contains(got.Note, "fedcba9") {
		t.Errorf("ann's comment on the pushed head sent as %+v, want line 3 of fedcba9 and no code", got)
	}
}

func TestFixOfOutdatedAndFileCommentsDoesNotClaimALine(t *testing.T) {
	w := newWorld()
	w.prAPI.Existing = []engine.PRComment{
		{ID: 5, Path: "a.go", Line: 12, Outdated: true, Author: "bob", Body: "old spot"},
		{ID: 6, Path: "a.go", Line: 0, Author: "cy", Body: "whole file"},
	}
	h := newHarness(t, w)
	h.openPR()
	h.wantNoScreen("old spot") // an outdated comment is not drawn at a line of the current diff
	h.key("f")
	h.wantScreen("a.go (file)", "a.go:12 (outdated)")
	h.wantNoScreen("a.go:0")
	h.key("enter") // sorted by line: the file-level comment is first
	if len(h.sink.sels) != 1 || h.sink.sels[0].Ref() != "a.go" || !h.sink.sels[0].FileOnly || h.sink.sels[0].Text != "" || h.sink.sels[0].Context != wantContext {
		t.Fatalf("file comment sent as %+v", h.sink.sels)
	}
	h.key("f", "j", "enter")
	got := h.sink.sels[1]
	if got.StartLine != 12 || got.Text != "" || !strings.Contains(got.Note, "outdated") || got.Context != wantContext {
		t.Errorf("outdated comment sent as %+v", got)
	}
}

func TestAIncludesThePullRequestOnlyWhileOneIsOpen(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	sel := selection.Selection{Path: "local.go", StartLine: 1, EndLine: 1, Text: "x"}
	if err := h.m.SendToAgent(sel, "hi"); err != nil || h.sink.sels[0].Context != "" {
		t.Fatalf("outside a PR: %+v %v", h.sink.sels, err)
	}
	h.openPR()
	if err := h.m.SendToAgent(sel, "hi"); err != nil || h.sink.sels[1].Context != wantContext {
		t.Fatalf("in a PR: %+v %v", h.sink.sels, err)
	}
}

func TestCommentsPanelListsAndDeletesDrafts(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.key("C")
	h.wantScreen("not reviewing a pull request")
	h.wantNoScreen("Review comments on")

	h.openPR()
	a := h.rv.active()
	if _, err := a.store.addDraft(context.Background(), engine.PRDraft{Path: "a.go", Line: 3, Body: "my draft"}); err != nil {
		t.Fatal(err)
	}
	// C lists the comments and drafts.
	h.key("C")
	h.wantScreen("Review comments on #7", "a.go:2", "@bob", "why not return an error?", "a.go:3", "draft", "my draft", "d delete draft")

	// d deletes the draft.
	h.key("j", "d")
	h.wantScreen("Draft deleted")
	if _, drafts := a.store.counts(); drafts != 0 {
		t.Errorf("drafts = %d", drafts)
	}
	h.wantNoScreen("my draft")
	h.key("esc")
	h.wantNoScreen("Review comments on")
}

func TestHelpListsTheKeys(t *testing.T) {
	h := newHarness(t, newWorld())
	h.key("?")
	h.wantScreen("pull requests: list open ones", "PR: approve", "PR: request changes", "PR: merge", "PR: review comments and drafts", "PR: fix a review comment")
	for _, k := range []string{"R", "c", "A", "X", "M", "C", "f"} {
		found := false
		for _, sec := range h.rv.keys.Help(keymap.Global, keymap.Diff) {
			for _, b := range sec.Bindings {
				for _, bk := range b.Keys {
					found = found || bk == k
				}
			}
		}
		if !found {
			t.Errorf("key %q is not in the help", k)
		}
	}
}
