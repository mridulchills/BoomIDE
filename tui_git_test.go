package main

import (
	"context"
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
	"px0/internal/tui/engine"
	"px0/internal/tui/hunkpatch"
	"px0/internal/tui/prreview"
)

// gitEnv is a temporary repository with a helper to run git in it.
type gitEnv struct {
	t    *testing.T
	dir  string
	git  func(args ...string) string
	file func(name, body string)
}

func newGitEnv(t *testing.T) *gitEnv {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &gitEnv{t: t, dir: dir}
	e.git = func(args ...string) string {
		t.Helper()
		var out []byte
		var err error
		// The engine refreshes status in the background and briefly holds
		// index.lock; retry instead of racing it.
		for try := 0; try < 50; try++ {
			cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
			out, err = cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "index.lock") {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	e.file = func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e.git("init", "-q", "-b", "main")
	e.git("config", "user.email", "t@t")
	e.git("config", "user.name", "t")
	return e
}

// client starts the real engine over the repository and returns the same HTTP
// client `px0 tui` uses.
func (e *gitEnv) client() *engine.HTTP {
	e.t.Helper()
	base, stop, err := startTUIEngine(e.dir)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(stop)
	return engine.NewHTTP(base, nil)
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

func rowTexts(fd engine.FileDiff, kind engine.RowKind) []string {
	var out []string
	for _, h := range fd.Hunks {
		for _, r := range h.Rows {
			if r.Kind == kind {
				out = append(out, r.Text)
			}
		}
	}
	return out
}

func TestTUIDiffSidesOfAStagedThenEditedFile(t *testing.T) {
	e := newGitEnv(t)
	e.file("a.txt", "one\ntwo\nthree\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	e.file("a.txt", "one\nTWO\nthree\n")
	e.git("add", "a.txt")
	e.file("a.txt", "one\nTWO\nTHREE\n")
	c := e.client()
	cx := ctx(t)

	staged, err := c.Diff(cx, "a.txt", engine.Staged)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rowTexts(staged, engine.Add), ","); got != "TWO" {
		t.Errorf("staged additions = %q, want only the staged edit", got)
	}
	unstaged, err := c.Diff(cx, "a.txt", engine.Unstaged)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rowTexts(unstaged, engine.Add), ","); got != "THREE" {
		t.Errorf("unstaged additions = %q, want only the later edit", got)
	}
	if got := strings.Join(rowTexts(unstaged, engine.Del), ","); got != "three" {
		t.Errorf("unstaged deletions = %q", got)
	}

	snap, err := c.Changes(cx)
	if err != nil || snap.Count(engine.Staged) != 1 || snap.Count(engine.Unstaged) != 1 {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
}

func TestTUIStageAndUnstageFilesAndCommit(t *testing.T) {
	e := newGitEnv(t)
	e.file("a.txt", "one\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	e.file("a.txt", "one\ntwo\n")
	e.file("b.txt", "new\n")
	c := e.client()
	cx := ctx(t)

	if err := c.Stage(cx, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if got := e.git("diff", "--cached", "--name-only"); strings.TrimSpace(got) != "a.txt" {
		t.Fatalf("staged = %q", got)
	}
	if err := c.Unstage(cx, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if got := e.git("diff", "--cached", "--name-only"); strings.TrimSpace(got) != "" {
		t.Fatalf("staged after unstage = %q", got)
	}
	if err := c.Stage(cx, "b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := c.Commit(cx, "add b\n\nwhy"); err != nil {
		t.Fatal(err)
	}
	if got := e.git("log", "-1", "--format=%B"); !strings.HasPrefix(got, "add b\n\nwhy") {
		t.Errorf("commit message = %q", got)
	}
	if got := e.git("show", "--name-only", "--format=", "HEAD"); strings.TrimSpace(got) != "b.txt" {
		t.Errorf("commit contents = %q (a.txt must stay out)", got)
	}
	if err := c.Commit(cx, "   "); err == nil {
		t.Error("an empty message was accepted")
	}
}

func TestTUICommitRefusesAnEmptyIndex(t *testing.T) {
	isolateSettings(t)
	e := newGitEnv(t)
	e.file("a.txt", "one\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	e.file("a.txt", "two\n")
	e.file("new.txt", "untracked\n")
	script := writeHarness(t, "echo 'feat: everything'\n")
	m, err := newAgentManager(e.dir, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Select(script + " {prompt}"); err != nil {
		t.Fatal(err)
	}
	c := e.client()
	cx := ctx(t)

	if _, err := c.SuggestMessage(cx); err == nil || err.Error() != errTUINothingStaged {
		t.Errorf("suggest with an empty index = %v", err)
	}
	if err := c.Commit(cx, "feat: everything"); err == nil || err.Error() != errTUINothingStaged {
		t.Errorf("commit with an empty index = %v", err)
	}
	if got := e.git("diff", "--cached", "--name-only"); strings.TrimSpace(got) != "" {
		t.Errorf("staged = %q, want nothing", got)
	}
	if got := e.git("rev-list", "--count", "HEAD"); strings.TrimSpace(got) != "1" {
		t.Errorf("commits = %q, want 1", got)
	}
	if got := e.git("status", "--porcelain"); !strings.Contains(got, " M a.txt") || !strings.Contains(got, "?? new.txt") {
		t.Errorf("status = %q", got)
	}
}

// pickRows selects the rows of hunk 0 of fd whose text is in want.
func pickRows(fd engine.FileDiff, want ...string) map[int]bool {
	picked := map[int]bool{}
	for i, r := range fd.Hunks[0].Rows {
		for _, w := range want {
			if r.Kind != engine.Context && r.Text == w {
				picked[i] = true
			}
		}
	}
	return picked
}

func TestTUIStageHunksAndSelectedLines(t *testing.T) {
	e := newGitEnv(t)
	var lines []string
	for i := 1; i <= 30; i++ {
		lines = append(lines, "line"+string(rune('a'+i%26))+strings.Repeat("x", i))
	}
	base := strings.Join(lines, "\n") + "\n"
	e.file("f.txt", base)
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	edited := append([]string(nil), lines...)
	edited[1] = "CHANGED-EARLY"
	edited[27] = "CHANGED-LATE"
	e.file("f.txt", strings.Join(edited, "\n")+"\n")
	c := e.client()
	cx := ctx(t)

	fd, err := c.Diff(cx, "f.txt", engine.Unstaged)
	if err != nil || len(fd.Hunks) != 2 {
		t.Fatalf("diff = %+v, %v", fd, err)
	}
	// Stage the second hunk only.
	patch, ok := hunkpatch.Build(fd.Hunks[1], nil, engine.HunkStage)
	if !ok {
		t.Fatal("no patch")
	}
	if err := c.ApplyHunk(cx, "f.txt", patch, engine.HunkStage); err != nil {
		t.Fatal(err)
	}
	cached := e.git("diff", "--cached", "-U0")
	if !strings.Contains(cached, "+CHANGED-LATE") || strings.Contains(cached, "CHANGED-EARLY") {
		t.Fatalf("cached diff after staging hunk 2:\n%s", cached)
	}
	// The Staged group now shows exactly that hunk, the Unstaged group the other.
	sd, _ := c.Diff(cx, "f.txt", engine.Staged)
	ud, _ := c.Diff(cx, "f.txt", engine.Unstaged)
	if got := rowTexts(sd, engine.Add); len(got) != 1 || got[0] != "CHANGED-LATE" {
		t.Errorf("staged group adds %v", got)
	}
	if got := rowTexts(ud, engine.Add); len(got) != 1 || got[0] != "CHANGED-EARLY" {
		t.Errorf("unstaged group adds %v", got)
	}
	// Unstage it again.
	patch, _ = hunkpatch.Build(sd.Hunks[0], nil, engine.HunkUnstage)
	if err := c.ApplyHunk(cx, "f.txt", patch, engine.HunkUnstage); err != nil {
		t.Fatal(err)
	}
	if got := e.git("diff", "--cached"); strings.TrimSpace(got) != "" {
		t.Fatalf("index not clean after unstaging the hunk:\n%s", got)
	}

	// Single lines: a block that replaces two lines with three new ones.
	e.git("checkout", "--", "f.txt")
	block := append([]string(nil), lines...)
	block = append(block[:9], append([]string{"new1", "new2", "new3"}, block[11:]...)...)
	e.file("f.txt", strings.Join(block, "\n")+"\n")
	fd, err = c.Diff(cx, "f.txt", engine.Unstaged)
	if err != nil || len(fd.Hunks) != 1 {
		t.Fatalf("block diff = %+v, %v", fd, err)
	}
	// Stage the deletion of the first old line and the addition of new2 only.
	oldFirst := lines[9]
	patch, ok = hunkpatch.Build(fd.Hunks[0], pickRows(fd, oldFirst, "new2"), engine.HunkStage)
	if !ok {
		t.Fatal("no partial patch")
	}
	if err := c.ApplyHunk(cx, "f.txt", patch, engine.HunkStage); err != nil {
		t.Fatalf("partial stage: %v\n%s", err, patch)
	}
	cached = e.git("diff", "--cached", "-U0")
	for _, want := range []string{"-" + oldFirst, "+new2"} {
		if !strings.Contains(cached, want) {
			t.Errorf("cached diff lacks %q:\n%s", want, cached)
		}
	}
	for _, not := range []string{"+new1", "+new3", "-" + lines[10]} {
		if strings.Contains(cached, not) {
			t.Errorf("cached diff has %q:\n%s", not, cached)
		}
	}
	// And unstage just one of those lines again (the addition).
	sd, _ = c.Diff(cx, "f.txt", engine.Staged)
	patch, ok = hunkpatch.Build(sd.Hunks[0], pickRows(sd, "new2"), engine.HunkUnstage)
	if !ok {
		t.Fatal("no partial unstage patch")
	}
	if err := c.ApplyHunk(cx, "f.txt", patch, engine.HunkUnstage); err != nil {
		t.Fatalf("partial unstage: %v\n%s", err, patch)
	}
	cached = e.git("diff", "--cached", "-U0")
	if strings.Contains(cached, "new2") || !strings.Contains(cached, "-"+oldFirst) {
		t.Errorf("cached diff after unstaging new2:\n%s", cached)
	}
	// A bad patch is an error, not a panic.
	if err := c.ApplyHunk(cx, "f.txt", "not a hunk", engine.HunkStage); err == nil {
		t.Error("garbage hunk accepted")
	}
}

// remoteEnv is a repository with a bare origin it tracks.
func remoteEnv(t *testing.T) (*gitEnv, string) {
	t.Helper()
	e := newGitEnv(t)
	bare, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", bare).CombinedOutput(); err != nil {
		t.Fatalf("bare init: %v\n%s", err, out)
	}
	e.file("a.txt", "one\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	e.git("remote", "add", "origin", bare)
	e.git("push", "-q", "-u", "origin", "main")
	e.git("remote", "set-head", "origin", "main")
	return e, bare
}

func TestTUIUnpushedCommitsAndPush(t *testing.T) {
	e, bare := remoteEnv(t)
	e.file("a.txt", "one\ntwo\n")
	e.file("n.txt", "new\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "second: two files")
	e.file("a.txt", "one\ntwo\nthree\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "third")
	c := e.client()
	cx := ctx(t)

	u, err := c.Unpushed(cx)
	if err != nil || u.Upstream != "origin/main" || len(u.Commits) != 2 || u.Commits[0].Subject != "third" || u.Commits[1].Subject != "second: two files" {
		t.Fatalf("unpushed = %+v, %v", u, err)
	}
	second := u.Commits[1]
	files, err := c.CommitFiles(cx, second.Hash)
	if err != nil || len(files) != 2 {
		t.Fatalf("files = %+v, %v", files, err)
	}
	byPath := map[string]engine.CommitFile{}
	for _, f := range files {
		byPath[f.Path] = f
	}
	if byPath["n.txt"].Status != "A" || byPath["a.txt"].Status != "M" || byPath["a.txt"].Add != 1 {
		t.Errorf("files = %+v", files)
	}
	info, err := c.CommitInfo(cx, second.Hash)
	if err != nil || info.Subject != "second: two files" || info.Files != 2 {
		t.Errorf("info = %+v, %v", info, err)
	}
	// Each file's diff is what that commit changed, not the working tree.
	fd, err := c.CommitDiff(cx, second.Hash, "a.txt")
	if err != nil || strings.Join(rowTexts(fd, engine.Add), ",") != "two" {
		t.Errorf("commit diff = %+v, %v", fd, err)
	}

	if err := c.Push(cx); err != nil {
		t.Fatal(err)
	}
	local := strings.TrimSpace(e.git("rev-parse", "HEAD"))
	remote, _ := exec.Command("git", "-C", bare, "rev-parse", "main").Output()
	if strings.TrimSpace(string(remote)) != local {
		t.Errorf("remote main = %s, want %s", remote, local)
	}
	if u, _ = c.Unpushed(cx); len(u.Commits) != 0 {
		t.Errorf("still unpushed: %+v", u)
	}
}

func TestTUIPullFastForwardsAndRefusesDivergence(t *testing.T) {
	e, bare := remoteEnv(t)
	other := filepath.Join(t.TempDir(), "other")
	if out, err := exec.Command("git", "clone", "-q", bare, other).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	otherGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", other, "-c", "user.email=o@o", "-c", "user.name=o"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(other, "remote.txt"), []byte("r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	otherGit("add", "-A")
	otherGit("commit", "-q", "-m", "from elsewhere")
	otherGit("push", "-q")

	c := e.client()
	cx := ctx(t)
	msg, err := c.Pull(cx)
	if err != nil || msg == "" {
		t.Fatalf("pull = %q, %v", msg, err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "remote.txt")); err != nil {
		t.Errorf("pull did not bring the file: %v", err)
	}

	// Diverge: a local commit and a new remote commit. Pull must refuse
	// rather than merge, and push must fail with git's own text, not force.
	e.file("mine.txt", "m\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "mine")
	if err := os.WriteFile(filepath.Join(other, "again.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	otherGit("add", "-A")
	otherGit("commit", "-q", "-m", "again")
	otherGit("push", "-q")
	if _, err := c.Pull(cx); err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Errorf("diverged pull error = %v", err)
	}
	err = c.Push(cx)
	if err == nil {
		t.Fatal("a non-fast-forward push succeeded")
	}
	if !strings.Contains(err.Error(), "rejected") && !strings.Contains(err.Error(), "failed to push") {
		t.Errorf("push error lacks git's text: %v", err)
	}
	if remoteLog, _ := exec.Command("git", "-C", bare, "log", "--format=%s", "main").Output(); strings.Contains(string(remoteLog), "mine") {
		t.Error("the diverged push reached the remote")
	}

	// A dirty tree is refused with the engine's message.
	e.file("a.txt", "dirty\n")
	if _, err := c.Pull(cx); err == nil {
		t.Error("pull with local changes succeeded")
	}
}

func TestTUIBranchAgainstDefaultBranch(t *testing.T) {
	e := newGitEnv(t)
	e.file("a.txt", "one\n")
	e.file("keep.txt", "keep\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	e.git("checkout", "-q", "-b", "feature")
	e.file("a.txt", "one\ntwo\n")
	e.file("added.txt", "added\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "feature work")
	e.git("rm", "-q", "keep.txt")
	e.git("commit", "-q", "-m", "drop keep")
	// main moves on: its change must not show up in the branch comparison.
	e.git("checkout", "-q", "main")
	e.file("main-only.txt", "m\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "main moves")
	e.git("checkout", "-q", "feature")
	c := e.client()
	cx := ctx(t)

	b, err := c.Branch(cx)
	if err != nil || !b.Available || b.Name != "feature" || b.Base != "main" {
		t.Fatalf("branch = %+v, %v", b, err)
	}
	got := map[string]string{}
	for _, f := range b.Files {
		got[f.Path] = f.Status
	}
	want := map[string]string{"a.txt": "M", "added.txt": "A", "keep.txt": "D"}
	if len(got) != len(want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	for p, s := range want {
		if got[p] != s {
			t.Errorf("%s = %q, want %q", p, got[p], s)
		}
	}
	fd, err := c.BranchDiff(cx, b, "a.txt")
	if err != nil || strings.Join(rowTexts(fd, engine.Add), ",") != "two" {
		t.Errorf("branch diff = %+v, %v", fd, err)
	}
	gone, err := c.BranchDiff(cx, b, "keep.txt")
	if err != nil || strings.Join(rowTexts(gone, engine.Del), ",") != "keep" {
		t.Errorf("deleted file diff = %+v, %v", gone, err)
	}

	// On the default branch itself there is nothing to compare.
	e.git("checkout", "-q", "main")
	if b, err = c.Branch(cx); err != nil || !b.Available || len(b.Files) != 0 {
		t.Errorf("on main: %+v, %v", b, err)
	}
}

func TestTUIBranchPrefersTheRemoteDefaultBranch(t *testing.T) {
	e, _ := remoteEnv(t)
	e.git("checkout", "-q", "-b", "topic")
	e.file("t.txt", "t\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "topic")
	b, err := e.client().Branch(ctx(t))
	if err != nil || !b.Available || b.Base != "origin/main" || len(b.Files) != 1 || b.Files[0].Path != "t.txt" {
		t.Errorf("branch = %+v, %v", b, err)
	}
}

func TestTUIBranchWithoutADefaultBranch(t *testing.T) {
	e := newGitEnv(t)
	e.git("checkout", "-q", "-b", "dev")
	e.file("a.txt", "one\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	b, err := e.client().Branch(ctx(t))
	if err != nil || b.Available || b.Reason == "" || b.Name != "dev" {
		t.Errorf("branch = %+v, %v", b, err)
	}
}

func TestTUIBranchOutsideAGitRepository(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base, stop, err := startTUIEngine(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := engine.NewHTTP(base, nil)
	b, err := c.Branch(ctx(t))
	if err != nil || b.Available || b.Reason == "" {
		t.Errorf("branch = %+v, %v", b, err)
	}
	if _, err := c.Unpushed(ctx(t)); err != nil {
		t.Errorf("unpushed outside git: %v", err)
	}
}

func TestTUIEndpointValidation(t *testing.T) {
	e := newGitEnv(t)
	e.file("a.txt", "one\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	base, stop, err := startTUIEngine(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	status := func(method, path string) int {
		req, _ := http.NewRequestWithContext(ctx(t), method, base+path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	for path, want := range map[string]int{
		"/api/tui/diff?path=a.txt&side=staged":   200,
		"/api/tui/diff?path=a.txt&side=unstaged": 200,
		"/api/tui/diff?path=a.txt":               400,
		"/api/tui/diff?path=a.txt&side=both":     400,
		"/api/tui/diff?path=../x&side=staged":    400,
	} {
		if got := status("GET", path); got != want {
			t.Errorf("GET %s = %d, want %d", path, got, want)
		}
	}
	if got := status("POST", "/api/tui/diff?path=a.txt&side=staged"); got != http.StatusMethodNotAllowed {
		t.Errorf("POST diff = %d", got)
	}
	if got := status("POST", "/api/tui/branch"); got != http.StatusMethodNotAllowed {
		t.Errorf("POST branch = %d", got)
	}
}

// tuiScreen runs the terminal UI over the real engine with the features
// `px0 tui` installs, and pumps its commands the way Bubble Tea would. Its
// reviewer opens tuiTestPR as a fake pull request.
type tuiScreen struct {
	t        *testing.T
	m        *app.Model
	reviewer *prreview.Reviewer
	msgs     chan tea.Msg
}

const tuiTestPR = "https://github.com/o/r/pull/7"

// fakePROpener serves tuiTestPR from memory: one unstaged file, pr.go.
type fakePROpener struct{}

func (fakePROpener) Open(_ context.Context, url string, _ func(string)) (prreview.Session, error) {
	if url != tuiTestPR {
		return prreview.Session{}, fmt.Errorf("unknown pull request %s", url)
	}
	client := engine.NewFake(engine.Meta{Name: "pr", Git: true, Ready: true},
		engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "pr.go", Group: engine.Unstaged, Status: "M"}}},
		map[engine.Key]engine.FileDiff{{Path: "pr.go", Group: engine.Unstaged}: {Path: "pr.go", Hunks: []engine.Hunk{{
			OldStart: 1, NewStart: 1, Rows: []engine.Row{{Kind: engine.Add, NewLine: 1, Text: "package pr"}}}}}})
	api := &engine.FakePR{PR: engine.PRInfo{Number: 7, Title: "Add pr", Base: "main", Head: "add-pr", WriteAccess: true}}
	return prreview.Session{Client: client, API: api, Close: func() {}}, nil
}

func (e *gitEnv) screen() *tuiScreen {
	e.t.Helper()
	client := e.client()
	sw := engine.NewSwitch(client)
	reviewer := prreview.New(prreview.Config{Switch: sw, Opener: fakePROpener{}})
	cfg := app.Config{Engine: sw, PollInterval: -1}
	installTUIFeatures(&cfg, client, reviewer)
	s := &tuiScreen{t: e.t, m: app.New(cfg), reviewer: reviewer, msgs: make(chan tea.Msg, 64)}
	e.t.Cleanup(s.m.Close)
	e.t.Cleanup(reviewer.Close)
	s.send(tea.WindowSizeMsg{Width: 200, Height: 40})
	s.run(s.m.Init())
	return s
}

func (s *tuiScreen) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				s.run(c)
			}
			return
		}
		if msg != nil {
			s.msgs <- msg
		}
	}()
}

func (s *tuiScreen) send(msg tea.Msg) {
	_, cmd := s.m.Update(msg)
	s.run(cmd)
}

func (s *tuiScreen) press(key string) {
	s.send(tea.KeyPressMsg{Code: []rune(key)[0], Text: key})
}

// waitFor applies the UI's messages until the screen shows text.
func (s *tuiScreen) waitFor(text string) {
	s.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		screen := ansi.Strip(s.m.View().Content)
		if strings.Contains(screen, text) {
			return
		}
		select {
		case msg := <-s.msgs:
			s.send(msg)
		case <-deadline:
			s.t.Fatalf("screen never showed %q:\n%s", text, screen)
		}
	}
}

func stagedChange(t *testing.T) *gitEnv {
	e := newGitEnv(t)
	e.file("a.txt", "one\n")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	e.file("a.txt", "two\n")
	e.git("add", "-A")
	return e
}

func TestTUICommitMessageFromTheSelectedHarness(t *testing.T) {
	isolateSettings(t)
	e := stagedChange(t)
	script := writeHarness(t, "echo 'feat: change a'\n")
	m, err := newAgentManager(e.dir, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Select(script + " {prompt}"); err != nil {
		t.Fatal(err)
	}
	s := e.screen()
	s.waitFor("a.txt")
	s.press("c")
	s.waitFor("Commit 1 staged file")
	s.waitFor("feat: change a")
	s.waitFor("Edit the message, then commit.")
}

func TestTUICommitWithoutAHarnessFallsBackToTyping(t *testing.T) {
	isolateSettings(t)
	s := stagedChange(t).screen()
	s.waitFor("a.txt")
	s.press("c")
	s.waitFor("AI message unavailable: " + errAgentNone.Error() + ". Write one yourself.")
}

func TestTUICommitKeyInTheDiff(t *testing.T) {
	isolateSettings(t)
	s := stagedChange(t).screen()
	s.waitFor("a.txt")
	s.press("l") // focus the diff
	s.press("c")
	s.waitFor("Commit 1 staged file")
}

func TestTUICommentKeyInAPullRequestDiff(t *testing.T) {
	isolateSettings(t)
	s := stagedChange(t).screen()
	s.waitFor("a.txt")
	if _, err := s.reviewer.Open(ctx(t), tuiTestPR, nil); err != nil {
		t.Fatal(err)
	}
	s.waitFor("pr.go")
	s.press("l") // focus the diff
	s.press("c")
	s.waitFor("select lines first")
	if screen := ansi.Strip(s.m.View().Content); strings.Contains(screen, "staged file") {
		t.Fatalf("c opened the commit panel in a pull request diff:\n%s", screen)
	}
}

// An agent edits and stages files in the folder BoomIDE watches, in a repository
// with many files, and does not commit. The terminal UI's change stream must
// carry both the staged and the unstaged changes while HEAD stays where it is,
// without a key press or a commit moving anything.
func TestTUIStreamShowsUncommittedChangesWithoutACommit(t *testing.T) {
	e := newGitEnv(t)
	for i := 0; i < 1500; i++ {
		dir := fmt.Sprintf("pkg%d/sub%d", i%60, i%7)
		if err := os.MkdirAll(filepath.Join(e.dir, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		e.file(fmt.Sprintf("%s/f%d.go", dir, i), "package p\n")
	}
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "init")
	head := strings.TrimSpace(e.git("rev-parse", "HEAD"))

	c := e.client()
	cx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ch, err := c.Subscribe(cx)
	if err != nil {
		t.Fatal(err)
	}
	// Let the engine finish indexing: it reports the clean tree first.
	if _, err := c.Changes(cx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)

	e.file("pkg1/sub1/f1.go", "package p\n// unstaged edit\n")
	e.file("pkg2/sub2/f2.go", "package p\n// staged edit\n")
	e.git("add", "pkg2/sub2/f2.go")
	e.file("pkg3/sub3/staged_new.go", "package p\n")
	e.git("add", "pkg3/sub3/staged_new.go")

	want := map[engine.Change]bool{
		{Path: "pkg1/sub1/f1.go", Group: engine.Unstaged, Status: "M"}:       true,
		{Path: "pkg2/sub2/f2.go", Group: engine.Staged, Status: "M"}:         true,
		{Path: "pkg3/sub3/staged_new.go", Group: engine.Staged, Status: "A"}: true,
	}
	deadline := time.After(8 * time.Second)
	for {
		select {
		case u := <-ch:
			if u.Err != nil {
				continue
			}
			got := 0
			for _, ch := range u.Snapshot.Changes {
				if want[ch] {
					got++
				}
			}
			if got == len(want) {
				if now := strings.TrimSpace(e.git("rev-parse", "HEAD")); now != head {
					t.Fatalf("HEAD moved: %s -> %s", head, now)
				}
				return
			}
		case <-deadline:
			t.Fatalf("uncommitted changes never reached the stream; HEAD still %s", head)
		}
	}
}
