package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"px0/internal/tui/engine"
	"px0/internal/tui/prreview"
)

// ghStub answers GitHub API calls from a table keyed "METHOD /path" and
// records every request it saw.
type ghStub struct {
	mu     sync.Mutex
	routes map[string]func(body []byte) (int, string)
	seen   map[string][]byte
	auth   map[string]string
}

func stubGitHub(t *testing.T, routes map[string]func(body []byte) (int, string)) *ghStub {
	t.Helper()
	s := &ghStub{routes: routes, seen: map[string][]byte{}, auth: map[string]string{}}
	orig := githubHTTPClient.Transport
	t.Cleanup(func() { githubHTTPClient.Transport = orig })
	githubHTTPClient.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		var body []byte
		if req.Body != nil {
			body, _ = io.ReadAll(req.Body)
		}
		key := req.Method + " " + req.URL.Path
		s.mu.Lock()
		s.seen[key] = body
		s.auth[key] = req.Header.Get("Authorization")
		fn := s.routes[key]
		s.mu.Unlock()
		code, reply := http.StatusNotFound, `{"message":"no route `+key+`"}`
		if fn != nil {
			code, reply = fn(body)
		}
		return &http.Response{StatusCode: code, Status: http.StatusText(code), Body: io.NopCloser(strings.NewReader(reply)), Header: make(http.Header)}, nil
	})
	return s
}

func (s *ghStub) body(key string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen[key]
}

// isolateAuth keeps the test away from the developer's settings and gh login.
func isolateAuth(t *testing.T, token string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("GITHUB_TOKEN", token)
	t.Setenv("GH_TOKEN", "")
	// A gh that is not logged in, ahead of any real one.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// workspaceWithRemote makes a repository whose origin is remote.
func workspaceWithRemote(t *testing.T, remote string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "-q", "-b", "main")
	if remote != "" {
		runGit(t, dir, "remote", "add", "origin", remote)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "init")
	return dir
}

const graphQLReply = `{"data":{"repository":{"pullRequests":{"pageInfo":{"hasNextPage":false},"nodes":[
 {"number":7,"title":"Add feature","url":"https://github.com/o/r/pull/7","isDraft":false,"reviewDecision":"CHANGES_REQUESTED","author":{"login":"ann"}},
 {"number":8,"title":"Ghost","url":"https://github.com/o/r/pull/8","isDraft":true,"reviewDecision":null,"author":null}]}}}}`

func TestTUIPRListEndpoint(t *testing.T) {
	if !gitInstalled() {
		t.Skip("git not installed")
	}
	isolateAuth(t, "tok")
	stub := stubGitHub(t, map[string]func([]byte) (int, string){
		"POST /graphql": func([]byte) (int, string) { return 200, graphQLReply },
	})
	root := workspaceWithRemote(t, "git@github.com:o/r.git")
	base, stop, err := startTUIEngine(root)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	api := engine.NewPRHTTP(base, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	list, err := api.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []engine.PRSummary{
		{Number: 7, Title: "Add feature", Author: "ann", URL: "https://github.com/o/r/pull/7", Review: "changes requested"},
		{Number: 8, Title: "Ghost", URL: "https://github.com/o/r/pull/8", Draft: true},
	}
	if prs := list.PRs; len(prs) != 2 || prs[0] != want[0] || prs[1] != want[1] || list.More {
		t.Fatalf("list = %+v", list)
	}
	if got := stub.auth["POST /graphql"]; got != "Bearer tok" {
		t.Errorf("authorization = %q", got)
	}
	var q struct {
		Variables map[string]string `json:"variables"`
	}
	if err := json.Unmarshal(stub.body("POST /graphql"), &q); err != nil || q.Variables["o"] != "o" || q.Variables["r"] != "r" {
		t.Errorf("query variables = %v (%v)", q.Variables, err)
	}

	// GitHub has older open pull requests than the page it returned.
	stubGitHub(t, map[string]func([]byte) (int, string){
		"POST /graphql": func([]byte) (int, string) {
			return 200, strings.Replace(graphQLReply, `"hasNextPage":false`, `"hasNextPage":true`, 1)
		},
	})
	if list, err := api.List(ctx); err != nil || len(list.PRs) != 2 || !list.More {
		t.Errorf("list with more pages = %+v %v", list, err)
	}
}

func TestBrowserServerDoesNotListPullRequests(t *testing.T) {
	s := NewServer(NewIndex(t.TempDir()), nil)
	t.Cleanup(s.gitWatcher.Stop)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tui/pr/list", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("browser server answered /api/tui/pr/list with %d, want 404", rec.Code)
	}
}

func TestTUIPRListEndpointFailures(t *testing.T) {
	if !gitInstalled() {
		t.Skip("git not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list := func(t *testing.T, remote string) error {
		t.Helper()
		base, stop, err := startTUIEngine(workspaceWithRemote(t, remote))
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		_, err = engine.NewPRHTTP(base, nil).List(ctx)
		return err
	}
	mustFail := func(t *testing.T, remote, want string) {
		t.Helper()
		err := list(t, remote)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to contain %q", err, want)
		}
	}

	t.Run("no token names the step", func(t *testing.T) {
		isolateAuth(t, "")
		stubGitHub(t, nil)
		mustFail(t, "https://github.com/o/r.git", "gh auth login")
		mustFail(t, "https://github.com/o/r.git", "GITHUB_TOKEN")
	})
	t.Run("no remote", func(t *testing.T) {
		isolateAuth(t, "tok")
		mustFail(t, "", "not on a forge")
	})
	t.Run("not github", func(t *testing.T) {
		isolateAuth(t, "tok")
		mustFail(t, "https://gitlab.com/o/r.git", "GitHub pull requests only")
	})
	t.Run("github errors", func(t *testing.T) {
		isolateAuth(t, "tok")
		stubGitHub(t, map[string]func([]byte) (int, string){"POST /graphql": func([]byte) (int, string) { return 502, "bad gateway" }})
		mustFail(t, "https://github.com/o/r.git", "Bad Gateway")
		stubGitHub(t, map[string]func([]byte) (int, string){"POST /graphql": func([]byte) (int, string) { return 200, `{"errors":[{"message":"rate limited"}]}` }})
		mustFail(t, "https://github.com/o/r.git", "rate limited")
		stubGitHub(t, map[string]func([]byte) (int, string){"POST /graphql": func([]byte) (int, string) { return 200, `{"data":{"repository":null}}` }})
		mustFail(t, "https://github.com/o/r.git", "not found")
		stubGitHub(t, map[string]func([]byte) (int, string){"POST /graphql": func([]byte) (int, string) { return 200, `not json` }})
		mustFail(t, "https://github.com/o/r.git", "list pull requests")
	})
}

func TestTUIPROpenerRejectsWhatItCannotOpen(t *testing.T) {
	o := tuiPROpener{cwd: t.TempDir()}
	for _, c := range []struct{ url, want string }{
		{"not a url", "not a pull request URL"},
		{"https://gitlab.com/g/p/-/merge_requests/3", "GitHub pull requests only"},
	} {
		if _, err := o.Open(context.Background(), c.url, nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Open(%q) error = %v, want %q", c.url, err, c.want)
		}
	}
	isolateAuth(t, "tok")
	stubGitHub(t, nil) // every API call is a 404
	if _, err := o.Open(context.Background(), "https://github.com/o/r/pull/7", nil); err == nil {
		t.Error("a pull request GitHub does not know should fail")
	}
}

// TestTUIReviewsAPullRequestEndToEnd opens a pull request through the real
// opener, engine and HTTP clients, against a local clone standing in for the
// GitHub remote and a stubbed GitHub API.
func TestTUIReviewsAPullRequestEndToEnd(t *testing.T) {
	if !gitInstalled() {
		t.Skip("git not installed")
	}
	isolateAuth(t, "tok")

	// origin/o/r is the "GitHub" repository: main, plus a pull request head.
	origin := filepath.Join(t.TempDir(), "o", "r")
	if err := os.MkdirAll(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, origin, "init", "-q", "-b", "main")
	write := func(dir, name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(origin, "file.txt", "one\ntwo\nthree\n")
	runGit(t, origin, "add", "-A")
	runGit(t, origin, "commit", "-q", "-m", "init")
	runGit(t, origin, "checkout", "-q", "-b", "feature")
	write(origin, "file.txt", "one\nTWO\nthree\n")
	write(origin, "new.txt", "fresh\n")
	runGit(t, origin, "add", "-A")
	runGit(t, origin, "commit", "-q", "-m", "change")
	head := runGit(t, origin, "rev-parse", "HEAD")
	runGit(t, origin, "update-ref", "refs/pull/7/head", head)
	runGit(t, origin, "checkout", "-q", "main")

	work := filepath.Join(t.TempDir(), "work")
	if out, err := exec.Command("git", "clone", "-q", origin, work).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}

	prJSON := `{"number":7,"title":"Add feature","state":"open","merged":false,"draft":false,"user":{"login":"ann"},
		"base":{"ref":"main"},"head":{"ref":"feature","sha":"` + head + `","repo":{"full_name":"o/r"}},
		"mergeable":true,"mergeable_state":"clean"}`
	ok := func(reply string) func([]byte) (int, string) { return func([]byte) (int, string) { return 200, reply } }
	stub := stubGitHub(t, map[string]func([]byte) (int, string){
		"GET /repos/o/r/pulls/7":           ok(prJSON),
		"GET /repos/o/r":                   ok(`{"permissions":{"push":true},"allow_squash_merge":true,"allow_merge_commit":true,"allow_rebase_merge":false}`),
		"GET /repos/o/r/issues/7/comments": ok(`[]`),
		"GET /repos/o/r/pulls/7/comments":  ok(`[{"id":5,"body":"is TWO right?","path":"file.txt","line":2,"side":"RIGHT","user":{"login":"bob"}}]`),
		"POST /repos/o/r/pulls/7/reviews":  ok(`{}`),
		"PUT /repos/o/r/pulls/7/merge":     ok(`{"sha":"deadbeef","merged":true,"message":"merged"}`),
		"POST /graphql":                    ok(graphQLReply),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var progress []string
	var mu sync.Mutex
	sess, err := tuiPROpener{cwd: work}.Open(ctx, "https://github.com/o/r/pull/7", func(m string) { mu.Lock(); progress = append(progress, m); mu.Unlock() })
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			sess.Close()
		}
	}()
	mu.Lock()
	if len(progress) == 0 {
		t.Error("opening a pull request should report progress")
	}
	mu.Unlock()

	info, err := sess.API.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Number != 7 || info.Title != "Add feature" || info.Base != "main" || info.Head != "feature" || info.ReadOnly || !info.WriteAccess {
		t.Fatalf("info = %+v", info)
	}
	forge, err := sess.API.Forge(ctx)
	if err != nil || !forge.HasToken || forge.Label != "GitHub" {
		t.Fatalf("forge = %+v %v", forge, err)
	}

	// The engine scans in the background; wait for the pull request's files.
	var snap engine.Snapshot
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if snap, err = sess.Client.Changes(ctx); err == nil && len(snap.Changes) >= 2 {
			break
		}
	}
	paths := map[string]bool{}
	for _, c := range snap.Changes {
		paths[c.Path] = true
	}
	if !paths["file.txt"] || !paths["new.txt"] {
		t.Fatalf("the diff should be the pull request's own changes against its merge base, got %+v", snap.Changes)
	}
	var fileChange engine.Change
	for _, c := range snap.Changes {
		if c.Path == "file.txt" {
			fileChange = c
		}
	}
	fd, err := sess.Client.Diff(ctx, "file.txt", fileChange.Group)
	if err != nil || len(fd.Hunks) == 0 {
		t.Fatalf("diff = %+v %v", fd, err)
	}
	var added []string
	for _, h := range fd.Hunks {
		for _, r := range h.Rows {
			if r.Kind == engine.Add {
				added = append(added, r.Text)
			}
		}
	}
	if len(added) != 1 || added[0] != "TWO" {
		t.Errorf("added rows = %q", added)
	}

	comments, err := sess.API.Comments(ctx)
	if err != nil || len(comments) != 1 || comments[0].Path != "file.txt" || comments[0].Line != 2 || comments[0].Author != "bob" {
		t.Fatalf("comments = %+v %v", comments, err)
	}

	// Drafts live in the engine until the review is submitted.
	d, err := sess.API.AddDraft(ctx, engine.PRDraft{Path: "file.txt", Line: 2, Body: "yes, TWO"})
	if err != nil || d.ID == 0 {
		t.Fatalf("AddDraft = %+v %v", d, err)
	}
	if ds, _ := sess.API.Drafts(ctx); len(ds) != 1 || ds[0].Body != "yes, TWO" {
		t.Fatalf("drafts = %+v", ds)
	}
	if err := sess.API.Submit(ctx, engine.VerdictApprove, "looks good"); err != nil {
		t.Fatal(err)
	}
	var review struct {
		Event    string `json:"event"`
		Body     string `json:"body"`
		CommitID string `json:"commit_id"`
		Comments []struct {
			Path string `json:"path"`
			Line int    `json:"line"`
			Side string `json:"side"`
			Body string `json:"body"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(stub.body("POST /repos/o/r/pulls/7/reviews"), &review); err != nil {
		t.Fatal(err)
	}
	if review.Event != "APPROVE" || review.Body != "looks good" || review.CommitID != head ||
		len(review.Comments) != 1 || review.Comments[0].Path != "file.txt" || review.Comments[0].Side != "RIGHT" || review.Comments[0].Body != "yes, TWO" {
		t.Errorf("review sent = %+v", review)
	}
	if ds, _ := sess.API.Drafts(ctx); len(ds) != 0 {
		t.Errorf("submitting should clear the drafts: %+v", ds)
	}

	st, err := sess.API.MergeStatus(ctx)
	if err != nil || st.State != "clean" || !st.CanMerge || st.Stale || st.Rewritten || len(st.Methods) != 2 || st.Base != "main" {
		t.Fatalf("merge status = %+v %v", st, err)
	}
	if st.Defaults["squash"].Title != "Add feature (#7)" || !strings.Contains(st.Defaults["squash"].Message, "change") {
		t.Errorf("squash default = %+v", st.Defaults["squash"])
	}
	if err := sess.API.Merge(ctx, "squash", st.Defaults["squash"]); err != nil {
		t.Fatal(err)
	}
	var merge map[string]string
	if err := json.Unmarshal(stub.body("PUT /repos/o/r/pulls/7/merge"), &merge); err != nil ||
		merge["merge_method"] != "squash" || merge["sha"] != head || merge["commit_title"] != "Add feature (#7)" {
		t.Errorf("merge sent = %v (%v)", merge, err)
	}

	// The same pull request list is served from inside a review.
	list, err := sess.API.List(ctx)
	if err != nil || len(list.PRs) != 2 {
		t.Errorf("list = %+v %v", list, err)
	}

	// Through the reviewer the app sees the pull request's diff with its
	// comments attached, and leaving closes the checkout.
	root := workspaceWithRemote(t, "https://github.com/o/r.git")
	localBase, stopLocal, err := startTUIEngine(root)
	if err != nil {
		t.Fatal(err)
	}
	defer stopLocal()
	sw := engine.NewSwitch(engine.NewHTTP(localBase, nil))
	rv := prreview.New(prreview.Config{Switch: sw, Local: engine.NewPRHTTP(localBase, nil), Opener: tuiPROpener{cwd: work}})
	defer rv.Close()
	pinfo, err := rv.Open(ctx, "https://github.com/o/r/pull/7", nil)
	if err != nil || pinfo.Number != 7 {
		t.Fatalf("reviewer open = %+v %v", pinfo, err)
	}
	meta, _ := sw.Meta(ctx)
	if meta.Name != "PR #7 Add feature" {
		t.Errorf("meta name = %q", meta.Name)
	}
	snap, _ = sw.Changes(ctx)
	if len(snap.Changes) == 0 {
		time.Sleep(time.Second)
		snap, _ = sw.Changes(ctx)
	}
	var grp engine.Group
	for _, c := range snap.Changes {
		if c.Path == "file.txt" {
			grp = c.Group
		}
	}
	nd, err := sw.Diff(ctx, "file.txt", grp)
	if err != nil || len(nd.Notes) != 1 || nd.Notes[0].Head != "@bob" || nd.Notes[0].Line != 2 {
		t.Errorf("notes = %+v %v", nd.Notes, err)
	}
	wt := ""
	if m, err := sess.Client.Meta(ctx); err == nil {
		wt = m.Root
	}
	sess.Close()
	closed = true
	if wt != "" {
		if _, err := os.Stat(wt); err == nil {
			t.Error("closing the session should remove the checkout")
		}
	}
	rv.Leave()
}

func BenchmarkListOpenPRsDecode(b *testing.B) {
	orig := githubHTTPClient.Transport
	defer func() { githubHTTPClient.Transport = orig }()
	githubHTTPClient.Transport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(graphQLReply)), Header: make(http.Header)}, nil
	})
	for i := 0; i < b.N; i++ {
		if _, _, err := listOpenPRs(context.Background(), "o", "r", "tok"); err != nil {
			b.Fatal(err)
		}
	}
}
