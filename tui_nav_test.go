package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"px0/internal/tui/codeview"
	"px0/internal/tui/engine"
)

// TestTUINavigationOverHTTP drives the real engine through the navigation
// client: fuzzy find, workspace search and file reads, as `px0 tui` uses them.
func TestTUINavigationOverHTTP(t *testing.T) {
	root := tuiRepo(t)
	if err := os.WriteFile(filepath.Join(root, "code.go"), []byte("package main\n\nfunc Hello() string {\n\treturn \"a < b\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "blob.bin"), []byte{0, 1, 2, 0, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	base, stop, err := startTUIEngine(root)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := engine.NewHTTP(base, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// The index builds in the background; the engine reports when it is done.
	var found engine.FindResponse
	for {
		if found, err = c.Find(ctx, "code", 20); err != nil {
			t.Fatal(err)
		}
		if len(found.Results) > 0 && !found.Indexing {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("index never became ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if found.Results[0].Path != "code.go" || len(found.Results[0].Pos) == 0 {
		t.Errorf("find = %+v", found.Results)
	}
	if all, _ := c.Find(ctx, "", 100); len(all.Results) < 4 {
		t.Errorf("empty query should list files: %+v", all.Results)
	}

	res, err := c.Search(ctx, engine.SearchOpts{Query: "two"})
	if err != nil || res.Total != 1 || len(res.Files) != 1 || res.Files[0].Path != "a.txt" {
		t.Fatalf("search = %+v, %v", res, err)
	}
	if h := res.Files[0].Hits[0]; h.Line != 2 || h.Mid != "TWO" || h.Text() != "TWO" {
		t.Errorf("hit = %+v", h)
	}
	if res, err := c.Search(ctx, engine.SearchOpts{Query: "two", Case: true}); err != nil || res.Total != 0 {
		t.Errorf("case-sensitive search = %+v, %v", res, err)
	}
	if res, err := c.Search(ctx, engine.SearchOpts{Query: "nothingmatchesthis"}); err != nil || res.Total != 0 || len(res.Files) != 0 {
		t.Errorf("zero results = %+v, %v", res, err)
	}
	var bad *engine.InvalidQueryError
	if _, err := c.Search(ctx, engine.SearchOpts{Query: "(", Regex: true}); !errors.As(err, &bad) || bad.Msg == "" {
		t.Errorf("invalid regex err = %v", err)
	}

	chunk, err := c.File(ctx, "code.go", 0, 100)
	if err != nil || chunk.Total != 6 || chunk.Lang == "" || len(chunk.Lines) != 6 { // the final newline leaves an empty last line
		t.Fatalf("file = %+v, %v", chunk, err)
	}
	if !strings.Contains(chunk.Lines[0], "<i class=") || !strings.Contains(chunk.Lines[3], "a &lt; b") {
		t.Errorf("lines are not token markup: %q / %q", chunk.Lines[0], chunk.Lines[3])
	}
	if tail, err := c.File(ctx, "code.go", 3, 100); err != nil || tail.Start != 3 || len(tail.Lines) != 3 {
		t.Errorf("window = %+v, %v", tail, err)
	}
	var unsupported *engine.UnsupportedError
	if _, err := c.File(ctx, "blob.bin", 0, 10); !errors.As(err, &unsupported) {
		t.Errorf("binary file err = %v", err)
	}
	if _, err := c.File(ctx, "missing.go", 0, 10); err == nil {
		t.Error("a missing file should fail")
	}
}

// TestTUISearchHitLineMatchesFileLine checks the contract the search panel
// relies on when it opens a hit in the viewer: line N of /api/search is line N
// of the file as the viewer draws it, even in a file with a lone carriage
// return (a progress log or classic Mac line ending), and the file keeps
// every line.
func TestTUISearchHitLineMatchesFileLine(t *testing.T) {
	root := tuiRepo(t)
	if err := os.WriteFile(filepath.Join(root, "progress.go"), []byte("package main\n\n// progress 10%\rprogress 100%\nvar zebraNeedle = 1\n// tail\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base, stop, err := startTUIEngine(root)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := engine.NewHTTP(base, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var res engine.SearchResponse
	for {
		if res, err = c.Search(ctx, engine.SearchOpts{Query: "zebraNeedle"}); err != nil {
			t.Fatal(err)
		}
		if res.Total > 0 {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("search never found the file")
		}
		time.Sleep(20 * time.Millisecond)
	}
	hit := res.Files[0].Hits[0]
	if res.Files[0].Path != "progress.go" || hit.Line != 4 {
		t.Fatalf("search = %+v", res)
	}
	chunk, err := c.File(ctx, "progress.go", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	lines := codeview.Align(chunk.Lines, chunk.Raw)
	if chunk.Total != 6 || len(lines) != chunk.Total {
		t.Fatalf("file total = %d, lines = %d", chunk.Total, len(lines))
	}
	if got := codeview.Plain(lines[hit.Line-1]); !strings.Contains(got, "zebraNeedle") {
		t.Errorf("file line %d = %q, want the search hit", hit.Line, got)
	}
	if got := codeview.Plain(lines[4]); got != "// tail" {
		t.Errorf("last text line = %q, want it kept", got)
	}
	if !strings.Contains(lines[0], "<i class=") {
		t.Errorf("a line before the carriage return lost its colors: %q", lines[0])
	}
}

// TestTUINavigationFollowsThePullRequestEngine checks the routing `px0 tui`
// relies on for navigation during a pull request review: nav reads through
// the same engine.Switch the reviewer swaps, so once a pull request engine is
// swapped in, find, search, file reads and the editor's root come from the
// pull request checkout, and swapping back returns them to the workspace.
// Both engines are real in-process engines; the pull request one is served
// exactly as tuiPROpener serves a checkout (serveTUIEngine with a prSession).
func TestTUINavigationFollowsThePullRequestEngine(t *testing.T) {
	local := tuiRepo(t)
	if err := os.WriteFile(filepath.Join(local, "localonly.go"), []byte("package main\n\nvar localNeedle = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	prRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", prRoot, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(prRoot, "base.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	mergeBase := git("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(prRoot, "prfile.go"), []byte("package main\n\n// pull request change\nvar prNeedle = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "pr change")
	pr := &prSession{
		target:   PRTarget{Owner: "o", Repo: "r", Number: 7},
		meta:     PRMeta{Number: 7, BaseRef: "main", HeadRef: "feature", HeadSHA: git("rev-parse", "HEAD")},
		diffBase: mergeBase,
		worktree: prRoot,
	}

	localBase, stopLocal, err := startTUIEngine(local)
	if err != nil {
		t.Fatal(err)
	}
	defer stopLocal()
	prBase, stopPR, err := serveTUIEngine(pr.Root(), pr)
	if err != nil {
		t.Fatal(err)
	}
	defer stopPR()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// findReady asks until the current engine has finished indexing.
	findReady := func(c engine.Navigator, q string) engine.FindResponse {
		t.Helper()
		for {
			r, err := c.Find(ctx, q, 20)
			if err != nil {
				t.Fatal(err)
			}
			if !r.Indexing {
				return r
			}
			if ctx.Err() != nil {
				t.Fatal("index never became ready")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	paths := func(r engine.FindResponse) []string {
		var out []string
		for _, f := range r.Results {
			out = append(out, f.Path)
		}
		return out
	}

	sw := engine.NewSwitch(engine.NewHTTP(localBase, nil))
	if got := paths(findReady(sw, "localonly")); len(got) != 1 || got[0] != "localonly.go" {
		t.Fatalf("local find = %v", got)
	}
	if m, err := sw.Meta(ctx); err != nil || m.Root != local {
		t.Fatalf("local root = %q, %v; want %q", m.Root, err, local)
	}

	// What prreview does when a pull request opens.
	sw.Swap(engine.NewHTTP(prBase, nil))
	if got := paths(findReady(sw, "prfile")); len(got) != 1 || got[0] != "prfile.go" {
		t.Errorf("find during the pull request = %v, want prfile.go", got)
	}
	if got := paths(findReady(sw, "localonly")); len(got) != 0 {
		t.Errorf("find during the pull request still lists workspace files: %v", got)
	}
	res, err := sw.Search(ctx, engine.SearchOpts{Query: "prNeedle"})
	if err != nil || res.Total != 1 || res.Files[0].Path != "prfile.go" || res.Files[0].Hits[0].Line != 4 {
		t.Errorf("search during the pull request = %+v, %v", res, err)
	}
	if res, err := sw.Search(ctx, engine.SearchOpts{Query: "localNeedle"}); err != nil || res.Total != 0 {
		t.Errorf("search during the pull request found workspace text: %+v, %v", res, err)
	}
	if chunk, err := sw.File(ctx, "prfile.go", 0, 100); err != nil || chunk.Total != 5 {
		t.Errorf("file during the pull request = %+v, %v", chunk, err)
	}
	if _, err := sw.File(ctx, "localonly.go", 0, 100); err == nil {
		t.Error("a workspace-only file should not be readable during the pull request")
	}
	if m, err := sw.Meta(ctx); err != nil || m.Root != prRoot {
		t.Errorf("editor root during the pull request = %q, %v; want %q", m.Root, err, prRoot)
	}

	// Closing the pull request swaps the workspace back in.
	sw.Swap(engine.NewHTTP(localBase, nil))
	if got := paths(findReady(sw, "localonly")); len(got) != 1 || got[0] != "localonly.go" {
		t.Errorf("find after the pull request closed = %v", got)
	}
	if m, err := sw.Meta(ctx); err != nil || m.Root != local {
		t.Errorf("root after the pull request closed = %q, %v; want %q", m.Root, err, local)
	}
}
