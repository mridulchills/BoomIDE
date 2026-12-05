package gitactions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

// ui runs the real app with the git actions installed over fakes, the way
// Bubble Tea would: commands execute off the update loop and their messages
// come back through it.
type ui struct {
	t    *testing.T
	m    *app.Model
	msgs chan tea.Msg
	gf   *engine.GitFake
	ef   *engine.Fake
}

func rows(kinds string, start int) []engine.Row {
	var out []engine.Row
	line := start
	for _, k := range kinds {
		switch k {
		case 'c':
			out = append(out, engine.Row{Kind: engine.Context, OldLine: line, NewLine: line, Text: "ctx"})
			line++
		case '+':
			out = append(out, engine.Row{Kind: engine.Add, NewLine: line, Text: "added"})
			line++
		case '-':
			out = append(out, engine.Row{Kind: engine.Del, OldLine: line, Text: "gone"})
		}
	}
	return out
}

func twoHunks() engine.FileDiff {
	return engine.FileDiff{Path: "a.go", Hunks: []engine.Hunk{
		{OldStart: 1, NewStart: 1, Rows: rows("c-++c", 1)},
		{OldStart: 40, NewStart: 41, Rows: rows("c+c", 40)},
	}}
}

func newUI(t *testing.T) *ui {
	t.Helper()
	snap := engine.Snapshot{Git: true, Branch: "feat", Ahead: 2, Changes: []engine.Change{
		{Path: "b.go", Group: engine.Staged, Status: "M"},
		{Path: "a.go", Group: engine.Unstaged, Status: "M"},
		{Path: "new.txt", Group: engine.Untracked, Status: "U"},
	}}
	ef := engine.NewFake(engine.Meta{Name: "repo", Git: true, Ready: true}, snap, map[engine.Key]engine.FileDiff{
		{Path: "b.go", Group: engine.Staged}:       {Path: "b.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows("c+c", 1)}}},
		{Path: "a.go", Group: engine.Unstaged}:     twoHunks(),
		{Path: "new.txt", Group: engine.Untracked}: {Path: "new.txt", Hunks: []engine.Hunk{{NewStart: 1, Rows: rows("++", 1)}}},
	})
	gf := &engine.GitFake{Err: map[string]error{}, Block: map[string]chan struct{}{}}
	cfg := app.Config{Engine: ef, PollInterval: -1}
	Install(&cfg, gf)
	u := &ui{t: t, m: app.New(cfg), msgs: make(chan tea.Msg, 64), gf: gf, ef: ef}
	t.Cleanup(u.m.Close)
	u.send(tea.WindowSizeMsg{Width: 140, Height: 30})
	u.run(u.m.Init())
	u.settle()
	return u
}

func (u *ui) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if msg == nil {
			return
		}
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				u.run(c)
			}
			return
		}
		u.msgs <- msg
	}()
}

func (u *ui) send(msg tea.Msg) {
	_, cmd := u.m.Update(msg)
	u.run(cmd)
}

func (u *ui) settle() {
	for {
		select {
		case msg := <-u.msgs:
			u.send(msg)
		case <-time.After(60 * time.Millisecond):
			return
		}
	}
}

func (u *ui) key(keys ...string) {
	u.t.Helper()
	for _, s := range keys {
		var k tea.KeyPressMsg
		switch s {
		case "enter":
			k = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			k = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			k = tea.KeyPressMsg{Code: tea.KeyTab}
		case "down":
			k = tea.KeyPressMsg{Code: tea.KeyDown}
		case "backspace":
			k = tea.KeyPressMsg{Code: tea.KeyBackspace}
		case "pgdown":
			k = tea.KeyPressMsg{Code: tea.KeyPgDown}
		case "pgup":
			k = tea.KeyPressMsg{Code: tea.KeyPgUp}
		case "ctrl+d":
			k = tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
		case "super+enter":
			k = tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModSuper}
		case "ctrl+s":
			k = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
		case "space":
			k = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		default:
			k = tea.KeyPressMsg{Code: []rune(s)[0], Text: s}
		}
		u.send(k)
		u.settle()
	}
}

func (u *ui) typeText(s string) {
	for _, r := range s {
		u.key(string(r))
	}
}

func (u *ui) screen() string { return ansi.Strip(u.m.View().Content) }

func (u *ui) must(substr string) {
	u.t.Helper()
	if s := u.screen(); !strings.Contains(s, substr) {
		u.t.Fatalf("screen lacks %q:\n%s", substr, s)
	}
}

func (u *ui) mustNot(substr string) {
	u.t.Helper()
	if s := u.screen(); strings.Contains(s, substr) {
		u.t.Fatalf("screen has %q:\n%s", substr, s)
	}
}

func (u *ui) calls(op string) []engine.Call {
	var out []engine.Call
	for _, c := range u.gf.Calls() {
		if c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

func TestStageAndUnstageFile(t *testing.T) {
	u := newUI(t)
	u.key("s") // b.go is open and already staged
	u.must("b.go is already staged")
	if len(u.calls("stage")) != 0 {
		t.Error("staged an already staged file")
	}
	u.key("j", "s") // a.go
	u.must("Staged a.go")
	if c := u.calls("stage"); len(c) != 1 || c[0].Path != "a.go" {
		t.Errorf("stage calls = %+v", c)
	}
	u.key("u")
	u.must("a.go is not staged")
	u.key("[", "u") // back to the staged b.go
	u.must("Unstaged b.go")
	if c := u.calls("unstage"); len(c) != 1 || c[0].Path != "b.go" {
		t.Errorf("unstage calls = %+v", c)
	}
}

func TestStageFileFailureShowsInFooter(t *testing.T) {
	u := newUI(t)
	u.gf.Err["stage"] = errors.New("fatal: index.lock exists")
	u.key("j", "s")
	u.must("fatal: index.lock exists")
	u.key("x") // any key clears the notice
	u.mustNot("index.lock")
}

func TestStageHunkAndLines(t *testing.T) {
	u := newUI(t)
	u.key("j", "tab") // a.go, diff focus: cursor on the first hunk header
	u.key("s")
	u.must("Staged hunk 1 of 2 in a.go")
	c := u.calls("hunk")
	if len(c) != 1 || c[0].Action != engine.HunkStage || c[0].Path != "a.go" {
		t.Fatalf("hunk calls = %+v", c)
	}
	want := "@@ -1,3 +1,4 @@\n ctx\n-gone\n+added\n+added\n ctx"
	if c[0].Hunk != want {
		t.Errorf("patch = %q", c[0].Hunk)
	}

	// The second hunk, by jumping to it with n.
	u.key("n", "s")
	u.must("Staged hunk 2 of 2")
	if c = u.calls("hunk"); len(c) != 2 || !strings.HasPrefix(c[1].Hunk, "@@ -40,2 +41,3 @@") {
		t.Errorf("second patch = %+v", c)
	}
}

func TestStageSelectedLines(t *testing.T) {
	u := newUI(t)
	u.key("j", "tab", "j", "j", "V", "j", "s")
	// Rows: header, ctx, -gone|+added, |+added: the selection covers the
	// replaced pair only after moving down twice then once more.
	cs := u.calls("hunk")
	if len(cs) != 1 {
		t.Fatalf("hunk calls = %+v\n%s", cs, u.screen())
	}
	if !strings.Contains(u.screen(), "changed line(s) in a.go") {
		t.Errorf("no line summary:\n%s", u.screen())
	}
	if !strings.Contains(cs[0].Hunk, "-gone") || !strings.Contains(cs[0].Hunk, "+added") {
		t.Errorf("patch lacks the selected change: %q", cs[0].Hunk)
	}
}

func TestSelectionWithoutChangedLines(t *testing.T) {
	u := newUI(t)
	u.key("j", "tab", "j", "V", "s") // header, then the context row only
	u.must("no changed lines")
	if len(u.calls("hunk")) != 0 {
		t.Error("applied a patch for a context-only selection")
	}
}

func TestHunkKeysByGroup(t *testing.T) {
	u := newUI(t)
	u.key("tab", "s") // staged b.go: already staged
	u.must("already staged")
	u.key("u")
	if c := u.calls("hunk"); len(c) != 1 || c[0].Action != engine.HunkUnstage {
		t.Fatalf("unstage hunk calls = %+v", c)
	}
	u.key("tab", "j", "tab", "u") // a.go is not staged
	u.must("not staged")
	u.key("tab", "j", "tab", "s") // new.txt: no hunks to patch, staged whole
	u.must("Staged new file new.txt")
	if c := u.calls("stage"); len(c) != 1 || c[0].Path != "new.txt" {
		t.Errorf("stage calls = %+v", c)
	}
}

func TestHunkWithNothingUnderCursor(t *testing.T) {
	u := newUI(t)
	u.key("j") // a.go
	// The file turns out to be binary: there are no hunks to patch.
	u.ef.Set(engine.Key{Path: "a.go", Group: engine.Unstaged}, engine.FileDiff{Path: "a.go", Binary: true})
	snap, _ := u.ef.Changes(context.Background())
	u.ef.Push(snap)
	u.settle()
	u.key("tab", "s")
	u.must("Move the cursor onto a hunk")
	if len(u.calls("hunk")) != 0 {
		t.Error("applied a hunk to a binary file")
	}
}

func TestCommitNothingStaged(t *testing.T) {
	u := newUI(t)
	u.ef.Push(engine.Snapshot{Git: true, Branch: "feat", Changes: []engine.Change{{Path: "a.go", Group: engine.Unstaged, Status: "M"}}})
	u.settle()
	u.key("c")
	u.must("Nothing staged to commit")
	u.mustNot("Commit 1 staged")
	if len(u.calls("suggest")) != 0 || len(u.calls("commit")) != 0 {
		t.Error("committed or asked for a message with nothing staged")
	}
}

func TestCommitWithAIMessage(t *testing.T) {
	u := newUI(t)
	u.gf.Message = "feat: add b\n\nbecause b"
	block := make(chan struct{})
	u.gf.Block["suggest"] = block
	u.key("c")
	u.must("Commit 1 staged file")
	u.must("Writing a message with your coding agent")
	close(block)
	u.settle()
	u.must("feat: add b")
	u.mustNot("Writing a message")
	// Edit: append to the last line, then commit with the Cmd chord.
	u.typeText("!")
	u.send(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModSuper})
	u.settle()
	c := u.calls("commit")
	if len(c) != 1 || c[0].Text != "feat: add b\n\nbecause b!" {
		t.Fatalf("commit calls = %+v\n%s", c, u.screen())
	}
	u.mustNot("Commit 1 staged")
	u.must("Committed: feat: add b")
}

func TestCommitRefusesEmptyMessage(t *testing.T) {
	u := newUI(t)
	u.gf.Message = "x"
	u.key("c")
	u.key("backspace", "ctrl+s")
	u.must("The commit message is empty")
	if len(u.calls("commit")) != 0 {
		t.Error("committed an empty message")
	}
	u.typeText("wip")
	u.key("ctrl+s")
	if c := u.calls("commit"); len(c) != 1 || c[0].Text != "wip" {
		t.Errorf("commit calls = %+v", c)
	}
}

func TestCommitAgentFailureLeavesManualEntry(t *testing.T) {
	u := newUI(t)
	u.gf.Err["suggest"] = errors.New("no coding agent is configured")
	u.key("c")
	u.must("AI message unavailable: no coding agent is configured")
	u.typeText("mine")
	u.must("mine")
	u.mustNot("AI message unavailable") // typing clears the notice
	u.key("ctrl+s")
	if c := u.calls("commit"); len(c) != 1 || c[0].Text != "mine" {
		t.Errorf("commit calls = %+v", c)
	}
}

func TestCommitFailureKeepsPanel(t *testing.T) {
	u := newUI(t)
	u.gf.Message = "msg"
	u.gf.Err["commit"] = errors.New("hook rejected the commit")
	u.key("c", "ctrl+s")
	u.must("Commit failed: hook rejected the commit")
	u.must("Commit 1 staged file")
	delete(u.gf.Err, "commit")
	u.key("ctrl+s")
	u.mustNot("Commit 1 staged")
	u.must("Committed: msg")
}

func TestCommitCancelAndLateAnswer(t *testing.T) {
	u := newUI(t)
	u.gf.Message = "late"
	block := make(chan struct{})
	u.gf.Block["suggest"] = block
	u.key("c", "esc")
	u.mustNot("Commit 1 staged")
	close(block)
	u.settle()
	u.mustNot("late")
	u.gf.Block["suggest"] = nil
	u.key("c") // reopening starts clean
	u.must("late")
}

func TestCommitTypingBeforeAgentAnswers(t *testing.T) {
	u := newUI(t)
	u.gf.Message = "agent message"
	block := make(chan struct{})
	u.gf.Block["suggest"] = block
	u.key("c")
	u.typeText("my own")
	u.send(tea.PasteMsg{Content: " pasted"})
	u.key("space")
	close(block)
	u.settle()
	u.must("my own pasted")
	u.mustNot("agent message")
}

func TestPushAndPull(t *testing.T) {
	u := newUI(t)
	block := make(chan struct{})
	u.gf.Block["push"] = block
	u.key("P")
	u.must("Pushing…")
	u.key("U") // refused while the push runs
	u.must("Another push or pull is still running")
	close(block)
	u.settle()
	u.must("Pushed")
	if len(u.calls("push")) != 1 || len(u.calls("pull")) != 0 {
		t.Errorf("calls = %+v", u.gf.Calls())
	}

	u.gf.PullMessage = "pulled the latest changes"
	u.key("U")
	u.must("Pulled: pulled the latest changes")
}

func TestPushFailureShowsEngineText(t *testing.T) {
	u := newUI(t)
	u.gf.Err["push"] = errors.New("! [rejected]  feat -> feat (fetch first)\nerror: failed to push some refs")
	u.key("P")
	u.must("Push failed: ! [rejected] feat -> feat (fetch first) error: failed to push some refs")
	u.gf.Err["pull"] = errors.New("commit or discard your local changes before pulling")
	u.key("U")
	u.must("Pull failed: commit or discard your local changes before pulling")
	u.key("P") // a failed push does not leave the guard stuck
	if len(u.calls("push")) != 2 {
		t.Errorf("push calls = %d", len(u.calls("push")))
	}
}

type panicGit struct{ *engine.GitFake }

func (panicGit) Push(context.Context) error { panic("boom") }

func TestPanicShowsInFooterInsteadOfCrashing(t *testing.T) {
	ef := engine.NewFake(engine.Meta{Name: "repo", Git: true, Ready: true}, engine.Snapshot{Git: true}, nil)
	cfg := app.Config{Engine: ef, PollInterval: -1}
	Install(&cfg, panicGit{&engine.GitFake{}})
	u := &ui{t: t, m: app.New(cfg), msgs: make(chan tea.Msg, 64)}
	t.Cleanup(u.m.Close)
	u.send(tea.WindowSizeMsg{Width: 140, Height: 30})
	u.run(u.m.Init())
	u.settle()
	u.key("P")
	u.must("internal error: boom")
}

func commitList() engine.Unpushed {
	return engine.Unpushed{Upstream: "origin/feat", Commits: []engine.Commit{
		{Hash: "aaaa1111", Short: "aaaa111", Subject: "second commit", Author: "Ann", Date: "1 hour ago"},
		{Hash: "bbbb2222", Short: "bbbb222", Subject: "first commit", Author: "Bob", Date: "2 hours ago"},
	}}
}

func TestUnpushedCommitsView(t *testing.T) {
	u := newUI(t)
	u.gf.UnpushedList = commitList()
	u.gf.Files = map[string][]engine.CommitFile{
		"bbbb2222": {{Path: "x.go", Status: "A"}, {Path: "y.go", Status: "M"}, {Path: "z.go", Status: "T"}},
	}
	u.gf.Infos = map[string]engine.CommitInfo{"bbbb2222": {Short: "bbbb222", Author: "Bob", Date: "2 hours ago", Files: 3, Insertions: 10, Deletions: 2}}
	u.gf.Diffs = map[string]engine.FileDiff{
		"bbbb2222\x00x.go": {Path: "x.go", Hunks: []engine.Hunk{{NewStart: 1, Rows: rows("+++", 1)}}},
		"bbbb2222\x00y.go": {Path: "y.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: rows("c-+", 1)}}},
	}
	u.key("L")
	u.must("2 commits ahead of origin/feat")
	u.must("second commit")
	u.key("j", "k", "j") // second commit
	u.key("G", "g", "j")
	u.key("enter")
	u.must("bbbb222 first commit")
	u.must("x.go")
	u.must("bbbb222 Bob, 2 hours ago · 3 files +10 −2")
	u.must("added") // x.go's diff
	// Walk the files; each diff reads through the commit.
	u.key("j")
	u.must("gone")
	if c := u.calls("commitdiff"); len(c) < 2 || c[0].Text != "bbbb2222" {
		t.Errorf("commitdiff calls = %+v", c)
	}
	// Staging in a commit view is refused.
	u.key("s")
	u.must("No change is open")
	if len(u.calls("stage")) != 0 {
		t.Error("staged from a commit view")
	}
	u.key("esc")
	u.must("Staged 1")
	u.must("b.go")
	u.mustNot("bbbb222 first commit")
	u.key("esc") // already back: nothing happens
	u.must("b.go")
}

func TestUnpushedNoticesAndErrors(t *testing.T) {
	u := newUI(t)
	u.key("L")
	u.must("No upstream branch is configured")
	u.gf.UnpushedList = engine.Unpushed{Upstream: "origin/feat"}
	u.key("L")
	u.must("No unpushed commits: the branch matches origin/feat")
	u.gf.Err["unpushed"] = errors.New("engine down")
	u.key("L")
	u.must("Cannot read commits: engine down")
}

func TestLowercaseLStillFocusesTheDiff(t *testing.T) {
	u := newUI(t)
	u.gf.UnpushedList = commitList()
	u.key("j", "l") // a.go, then focus its diff
	u.mustNot("commits ahead")
	if len(u.calls("unpushed")) != 0 {
		t.Error("l read the unpushed commits")
	}
	u.key("s")
	u.must("Staged hunk 1 of 2 in a.go")
}

func TestUnpushedPanelKeysAndWheel(t *testing.T) {
	u := newUI(t)
	u.gf.UnpushedList = commitList()
	u.gf.Files = map[string][]engine.CommitFile{"aaaa1111": {{Path: "q.go", Status: "M"}}}
	u.gf.Diffs = map[string]engine.FileDiff{"aaaa1111\x00q.go": {Path: "q.go", Hunks: []engine.Hunk{{NewStart: 1, Rows: rows("+", 1)}}}}
	u.key("L", "esc")
	u.mustNot("commits ahead")
	u.key("L", "down", "pgdown", "pgup", "ctrl+d")
	u.send(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	u.send(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	u.send(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	u.settle()
	u.key("enter")
	u.must("aaaa111 second commit")
	u.must("q.go")
	u.gf.Err["commitfiles"] = errors.New("bad sha")
	u.key("L", "enter")
	u.must("Cannot read aaaa111: bad sha")
	delete(u.gf.Err, "commitfiles")
	u.gf.Files["aaaa1111"] = nil
	u.key("L", "enter")
	u.must("aaaa111 changed no files")
}

func TestBranchView(t *testing.T) {
	u := newUI(t)
	u.gf.BranchInfo = engine.Branch{Available: true, Name: "feat", Base: "origin/main", MergeBase: "m", Head: "h",
		Files: []engine.CommitFile{{Path: "pkg/new.go", Status: "A"}, {Path: "pkg/old.go", Status: "D"}}}
	u.gf.BranchDiffs = map[string]engine.FileDiff{
		"pkg/new.go": {Path: "pkg/new.go", Hunks: []engine.Hunk{{NewStart: 1, Rows: rows("++", 1)}}},
		"pkg/old.go": {Path: "pkg/old.go", Hunks: []engine.Hunk{{OldStart: 1, Rows: rows("-", 1)}}},
	}
	u.key("B")
	u.must("feat vs origin/main")
	u.must("new.go")
	u.must("added")
	u.key("]")
	u.must("gone")
	u.key("tab", "esc", "esc")
	u.mustNot("feat vs origin/main")
	u.must("Unstaged")
}

func TestBranchViewUnavailable(t *testing.T) {
	u := newUI(t)
	u.gf.BranchInfo = engine.Branch{Reason: "no default branch (main or master) found"}
	u.key("B")
	u.must("Cannot compare branches: no default branch")
	u.gf.BranchInfo = engine.Branch{Available: true, Name: "main", Base: "origin/main"}
	u.key("B")
	u.must("main has no changes against origin/main")
	u.gf.Err["branch"] = errors.New("git exploded")
	u.key("B")
	u.must("Cannot compare branches: git exploded")
	u.gf.Err = map[string]error{}
	u.gf.BranchInfo = engine.Branch{Available: true, Base: "origin/main", Files: []engine.CommitFile{{Path: "a", Status: "M"}}}
	u.gf.BranchDiffs = map[string]engine.FileDiff{"a": {Path: "a"}}
	u.key("B")
	u.must("HEAD vs origin/main")
}

func TestInstallPreservesConfigAndRegistersHelp(t *testing.T) {
	custom := func(app.Host) tea.Cmd { return nil }
	keys := keymap.Default()
	cfg := app.Config{Keys: keys, Actions: map[keymap.Action]app.ActionFunc{"x": custom}, Panels: nil}
	Install(&cfg, &engine.GitFake{})
	if cfg.Keys != keys || cfg.Actions["x"] == nil || len(cfg.Panels) != 3 {
		t.Fatalf("config = %+v", cfg)
	}
	want := map[keymap.Context]map[string]keymap.Action{
		keymap.Files:  {"s": StageFile, "u": UnstageFile, "esc": Back, "L": Unpushed, "l": keymap.ListOpen},
		keymap.Diff:   {"s": StageHunk, "u": UnstageHunk, "l": keymap.SideNew},
		keymap.Graph:  {"F": Fetch, "j": keymap.GraphDown},
		keymap.Global: {"c": Commit, "super+enter": Commit, "P": Push, "U": Pull, "B": Branch, "b": ChooseBase},
	}
	for ctx, keys := range want {
		for k, act := range keys {
			if got, ok := cfg.Keys.Lookup(ctx, k); !ok || got != act {
				t.Errorf("%s %s = %q, %v; want %q", ctx, k, got, ok, act)
			}
		}
	}
	// The core keys it must not touch still mean what they did.
	for _, k := range []string{"q", "?", "j", "k", "g", "G", "n", "N", "V", "v", "tab", "[", "]"} {
		if got, _ := cfg.Keys.Lookup(keymap.Diff, k); string(got) == "" || strings.HasPrefix(string(got), "git.") {
			t.Errorf("core key %q resolves to %q", k, got)
		}
	}
	u := newUI(t)
	u.send(tea.WindowSizeMsg{Width: 140, Height: 70})
	u.key("?")
	for _, h := range []string{"stage the file", "commit staged changes", "push the branch", "pull (fast-forward only)", "review unpushed commits", "review this branch", "fetch the base's remote"} {
		u.must(h)
	}
}

func TestInstallCreatesDefaults(t *testing.T) {
	var cfg app.Config
	Install(&cfg, &engine.GitFake{})
	if cfg.Keys == nil || cfg.Actions == nil {
		t.Fatalf("config = %+v", cfg)
	}
}

func BenchmarkChanges(b *testing.B) {
	files := make([]engine.CommitFile, 5000)
	for i := range files {
		files[i] = engine.CommitFile{Path: "pkg/file.go", Status: "M"}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		changes(files)
	}
}

func BenchmarkFlatten(b *testing.B) {
	text := strings.Repeat("! [rejected] feat -> feat (fetch first)\nerror: failed to push some refs\n", 20)
	for i := 0; i < b.N; i++ {
		flatten(text)
	}
}

// bareHost is a Host that is not a Workbench: every action must decline it
// quietly rather than panic.
type bareHost struct{ snap engine.Snapshot }

func (bareHost) Selection() selection.Selection                { return selection.Selection{} }
func (bareHost) Current() (engine.Change, bool)                { return engine.Change{Path: "a.go"}, true }
func (b bareHost) Snapshot() engine.Snapshot                   { return b.snap }
func (bareHost) OpenPanel(string)                              {}
func (bareHost) ClosePanel()                                   {}
func (bareHost) SendSelection() error                          { return nil }
func (bareHost) SendToAgent(selection.Selection, string) error { return nil }

func TestActionsDeclineAHostWithoutAWorkbench(t *testing.T) {
	var cfg app.Config
	Install(&cfg, &engine.GitFake{Err: map[string]error{}})
	h := bareHost{}
	for _, a := range []keymap.Action{StageFile, UnstageFile, StageHunk, UnstageHunk, Back} {
		if cmd := cfg.Actions[a](h); cmd != nil {
			t.Errorf("%s returned a command for a host without a workbench", a)
		}
	}
	// The async actions still run; applying their results is a no-op.
	for _, a := range []keymap.Action{Unpushed, Branch} {
		cmd := cfg.Actions[a](h)
		cb, ok := cmd().(app.Callback)
		if !ok {
			t.Fatalf("%s did not return a callback", a)
		}
		if next := cb(h); next != nil {
			t.Errorf("%s: callback returned %v", a, next)
		}
	}
	if reload(h) != nil {
		t.Error("reload without a workbench returned a command")
	}
}

type panicSuggest struct{ *engine.GitFake }

func (panicSuggest) SuggestMessage(context.Context) (string, error) { panic("boom") }

func TestCommitSurvivesAPanickingAgent(t *testing.T) {
	ef := engine.NewFake(engine.Meta{Name: "repo", Git: true, Ready: true},
		engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "a.go", Group: engine.Staged, Status: "M"}}},
		map[engine.Key]engine.FileDiff{{Path: "a.go", Group: engine.Staged}: {Path: "a.go"}})
	cfg := app.Config{Engine: ef, PollInterval: -1}
	Install(&cfg, panicSuggest{&engine.GitFake{Err: map[string]error{}}})
	u := &ui{t: t, m: app.New(cfg), msgs: make(chan tea.Msg, 64)}
	t.Cleanup(u.m.Close)
	u.send(tea.WindowSizeMsg{Width: 140, Height: 30})
	u.run(u.m.Init())
	u.settle()
	u.key("c")
	u.must("AI message unavailable: internal error: boom")
}

func TestCommitInFlightIgnoresKeysAndSurvivesClose(t *testing.T) {
	u := newUI(t)
	u.gf.Message = "feat: slow"
	gate := make(chan struct{})
	u.gf.Block["commit"] = gate
	u.key("c")
	u.key("ctrl+s")
	u.must("Committing…")
	u.typeText("zzz") // ignored while the commit runs
	u.send(tea.PasteMsg{Content: "pasted"})
	u.key("ctrl+s") // a second confirm does not commit twice
	u.mustNot("zzz")
	u.mustNot("pasted")
	u.key("esc") // leave while it runs
	u.mustNot("Committing…")
	close(gate)
	u.settle()
	u.must("Committed: feat: slow")
	if n := len(u.calls("commit")); n != 1 {
		t.Errorf("commit calls = %d", n)
	}

	// The same, ending in failure after the panel is gone.
	u.gf.Block["commit"] = make(chan struct{})
	gate2 := u.gf.Block["commit"]
	u.gf.Err["commit"] = errors.New("hook said no")
	u.key("c")
	u.key("ctrl+s")
	u.key("esc")
	close(gate2)
	u.settle()
	u.must("Commit failed: hook said no")
}

func TestCommitNothingStagedAnyMore(t *testing.T) {
	u := newUI(t)
	u.gf.Message = "msg"
	u.key("c")
	u.ef.Push(engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "a.go", Group: engine.Unstaged, Status: "M"}}})
	u.settle()
	u.key("ctrl+s")
	u.must("Nothing is staged any more.")
	if len(u.calls("commit")) != 0 {
		t.Error("committed with nothing staged")
	}
}

func TestCommitPanelOpenedWithoutStateCloses(t *testing.T) {
	cfg := app.Config{Engine: engine.NewFake(engine.Meta{Name: "r", Git: true, Ready: true}, engine.Snapshot{Git: true}, nil), PollInterval: -1}
	Install(&cfg, &engine.GitFake{})
	cfg.Keys.Register(keymap.Binding{Keys: []string{"x"}, Action: "panel:commit", Context: keymap.Global})
	u := &ui{t: t, m: app.New(cfg), msgs: make(chan tea.Msg, 64)}
	t.Cleanup(u.m.Close)
	u.send(tea.WindowSizeMsg{Width: 140, Height: 30})
	u.run(u.m.Init())
	u.settle()
	u.key("x")
	u.mustNot("Commit ")
	if v := (&commitPanel{}).View(60, 20, theme.Mocha()); v != nil {
		t.Errorf("a panel with no state drew %v", v)
	}
}

func TestUnpushedPanelScrollsLongLists(t *testing.T) {
	u := newUI(t)
	var commits []engine.Commit
	for i := 0; i < 60; i++ {
		commits = append(commits, engine.Commit{Hash: fmt.Sprintf("%040d", i), Short: fmt.Sprintf("c%06d", i), Subject: fmt.Sprintf("commit number %d", i), Author: "A", Date: "now"})
	}
	u.gf.UnpushedList = engine.Unpushed{Upstream: "origin/feat", Commits: commits}
	u.key("L")
	u.must("60 commits ahead of origin/feat")
	u.must("commit number 0")
	u.key("G")
	u.must("commit number 59")
	u.mustNot("commit number 0 ")
	u.key("g")
	u.must("commit number 0")
	u.key("pgdown")
	u.key("pgdown")
	u.must("commit number 44") // scrolled past the first screen
	u.mustNot("commit number 3 ")
	u.key("pgup")
	u.key("pgup")
	u.must("commit number 3 ")
}

func TestCommitsPanelWithNothingListed(t *testing.T) {
	p := &commitsPanel{}
	p.move(3) // no panic on an empty list
	h := bareHost{}
	if cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter}, h); cmd != nil {
		t.Errorf("enter on an empty list returned %v", cmd)
	}
}
