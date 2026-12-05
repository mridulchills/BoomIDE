package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder serves a mux and records every request's method, path and body.
type recorder struct {
	mu   sync.Mutex
	reqs []string
}

func (r *recorder) add(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, s)
}

func (r *recorder) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.reqs...)
}

// post handles an engine POST endpoint: it checks the Origin header the
// engine demands, records the JSON body, and answers body (or status+err).
func (r *recorder) post(mux *http.ServeMux, path string, status int, body string) {
	mux.HandleFunc(path, func(w http.ResponseWriter, req *http.Request) {
		data, _ := io.ReadAll(req.Body)
		origin := req.Header.Get("Origin")
		if req.Method != http.MethodPost || origin != "http://"+req.Host || req.Header.Get("Content-Type") != "application/json" {
			http.Error(w, fmt.Sprintf("bad request: %s origin=%q", req.Method, origin), http.StatusForbidden)
			return
		}
		r.add(path + " " + strings.TrimSpace(string(data)))
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	})
}

func TestPostEndpoints(t *testing.T) {
	rec := &recorder{}
	mux := http.NewServeMux()
	for _, p := range []string{"/api/git/stage", "/api/git/unstage", "/api/git/hunk", "/api/tui/commit", "/api/git/push"} {
		rec.post(mux, p, 200, `{"ok":true}`)
	}
	rec.post(mux, "/api/git/pull", 200, `{"ok":true,"message":"pulled the latest changes"}`)
	rec.post(mux, "/api/tui/fetch", 200, `{"ok":true,"message":"fetched origin"}`)
	c := serve(t, mux)
	ctx := context.Background()

	if err := c.Stage(ctx, "a.go"); err != nil {
		t.Fatal(err)
	}
	if err := c.Unstage(ctx, "b.go"); err != nil {
		t.Fatal(err)
	}
	if err := c.ApplyHunk(ctx, "a.go", "@@ -1 +1 @@\n-x\n+y", HunkUnstage); err != nil {
		t.Fatal(err)
	}
	if err := c.Commit(ctx, "feat: x\n\nbody"); err != nil {
		t.Fatal(err)
	}
	if err := c.Push(ctx); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Pull(ctx)
	if err != nil || msg != "pulled the latest changes" {
		t.Fatalf("pull = %q, %v", msg, err)
	}
	if msg, err := c.Fetch(ctx); err != nil || msg != "fetched origin" {
		t.Fatalf("fetch = %q, %v", msg, err)
	}
	want := []string{
		`/api/git/stage {"path":"a.go"}`,
		`/api/git/unstage {"path":"b.go"}`,
		`/api/git/hunk {"action":"unstage","hunk":"@@ -1 +1 @@\n-x\n+y","path":"a.go"}`,
		`/api/tui/commit {"message":"feat: x\n\nbody"}`,
		`/api/git/push {}`,
		`/api/git/pull {}`,
		`/api/tui/fetch {}`,
	}
	got := rec.all()
	if len(got) != len(want) {
		t.Fatalf("requests = %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("request %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestPostErrorText(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/git/push", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, `{"error":" ! [rejected] master -> master (fetch first) "}`)
	})
	mux.HandleFunc("/api/git/pull", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "plain refusal", http.StatusConflict)
	})
	mux.HandleFunc("/api/git/stage", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/api/git/unstage", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "not json") })
	c := serve(t, mux)
	ctx := context.Background()
	if err := c.Push(ctx); err == nil || err.Error() != "! [rejected] master -> master (fetch first)" {
		t.Errorf("push error = %v", err)
	}
	if _, err := c.Pull(ctx); err == nil || err.Error() != "plain refusal" {
		t.Errorf("pull error = %v", err)
	}
	if err := c.Stage(ctx, "a"); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("stage error = %v", err)
	}
	// An OK answer that is not JSON still counts as done when nothing is read.
	if err := c.Unstage(ctx, "a"); err != nil {
		t.Errorf("unstage = %v", err)
	}
	if _, err := c.Pull(ctx); err == nil {
		t.Error("pull against a refusing server succeeded")
	}
	dead := NewHTTP("http://127.0.0.1:1", nil)
	if err := dead.Push(ctx); err == nil {
		t.Error("push to a dead address succeeded")
	}
	if err := c.post(ctx, "/x", make(chan int), nil); err == nil {
		t.Error("unencodable body accepted")
	}
	if err := c.post(ctx, "/x\x7f", nil, nil); err == nil {
		t.Error("bad url accepted")
	}
}

func TestSuggestMessage(t *testing.T) {
	old := jobPoll
	jobPoll = time.Millisecond
	defer func() { jobPoll = old }()

	var polls int
	rec := &recorder{}
	mux := http.NewServeMux()
	rec.post(mux, "/api/tui/commit-message", 200, `{"id":7,"running":true}`)
	mux.HandleFunc("/api/agent/job", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id") != "7" {
			t.Errorf("job id = %q", r.URL.Query().Get("id"))
		}
		polls++
		if polls < 3 {
			fmt.Fprint(w, `{"running":true}`)
			return
		}
		fmt.Fprint(w, "{\"running\":false,\"stdout\":\"```\\nfeat: add thing\\n\\nWhy.\\n```\"}")
	})
	c := serve(t, mux)
	msg, err := c.SuggestMessage(context.Background())
	if err != nil || msg != "feat: add thing\n\nWhy." || polls != 3 {
		t.Fatalf("msg = %q, polls = %d, err = %v", msg, polls, err)
	}
}

func TestSuggestMessageFailures(t *testing.T) {
	old := jobPoll
	jobPoll = time.Millisecond
	defer func() { jobPoll = old }()

	cases := []struct {
		name, job, want string
	}{
		{"agent error", `{"running":false,"error":"exit 1","harness":"claude"}`, "claude: exit 1"},
		{"agent error without name", `{"running":false,"error":"exit 1"}`, "agent: exit 1"},
		{"lost job", `{"idle":true}`, "lost"},
		{"empty", `{"running":false,"stdout":"  ","log":""}`, "empty message"},
	}
	for _, tc := range cases {
		mux := http.NewServeMux()
		(&recorder{}).post(mux, "/api/tui/commit-message", 200, `{"id":1}`)
		mux.HandleFunc("/api/agent/job", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tc.job) })
		_, err := serve(t, mux).SuggestMessage(context.Background())
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}

	// Falls back to the log when stdout is empty.
	mux := http.NewServeMux()
	(&recorder{}).post(mux, "/api/tui/commit-message", 200, `{"id":1}`)
	mux.HandleFunc("/api/agent/job", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"running":false,"log":"\"fix: x\""}`)
	})
	if msg, err := serve(t, mux).SuggestMessage(context.Background()); err != nil || msg != "fix: x" {
		t.Errorf("log fallback = %q, %v", msg, err)
	}

	// The start itself failing (no agent configured) and a failing poll.
	mux = http.NewServeMux()
	(&recorder{}).post(mux, "/api/tui/commit-message", 400, `{"error":"no coding agent selected"}`)
	if _, err := serve(t, mux).SuggestMessage(context.Background()); err == nil || err.Error() != "no coding agent selected" {
		t.Errorf("start error = %v", err)
	}
	mux = http.NewServeMux()
	(&recorder{}).post(mux, "/api/tui/commit-message", 200, `{"id":1}`)
	if _, err := serve(t, mux).SuggestMessage(context.Background()); err == nil {
		t.Error("poll against a missing endpoint succeeded")
	}

	// Cancelling while the job runs returns promptly.
	mux = http.NewServeMux()
	(&recorder{}).post(mux, "/api/tui/commit-message", 200, `{"id":1}`)
	mux.HandleFunc("/api/agent/job", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"running":true}`) })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	jobPoll = time.Hour
	if _, err := serve(t, mux).SuggestMessage(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled err = %v", err)
	}
}

func TestCleanMessage(t *testing.T) {
	for in, want := range map[string]string{
		"  plain  ":                        "plain",
		"```\nfix: a\n```":                 "fix: a",
		"```text\nfix: a\n\nbody\n```":     "fix: a\n\nbody",
		"Here:\n```\nfix: a\n```\nThanks.": "fix: a",
		"```fix: a```":                     "fix: a",
		`"fix: a"`:                         "fix: a",
		"'fix: a'":                         "fix: a",
		`"`:                                `"`,
		"":                                 "",
	} {
		if got := CleanMessage(in); got != want {
			t.Errorf("CleanMessage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadEndpoints(t *testing.T) {
	var queries []string
	mux := http.NewServeMux()
	note := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			queries = append(queries, r.URL.Path+"?"+r.URL.Query().Encode())
			h(w, r)
		}
	}
	mux.HandleFunc("/api/unpushed", note(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"available":true,"upstream":"origin/feat","commits":[{"hash":"aaa","short":"a","subject":"s","author":"Ann","date":"now"}]}`)
	}))
	mux.HandleFunc("/api/commitfiles", note(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"sha":"aaa","files":[{"path":"x.go","status":"R","from":"w.go","add":3,"del":1},{"path":"img.png","status":"A","binary":true}]}`)
	}))
	mux.HandleFunc("/api/commitdetail", note(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"hash":"aaa","short":"a","subject":"s","message":"s\n\nb","author":"Ann","date":"now","files":2,"insertions":4,"deletions":1}`)
	}))
	diff := func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"diff":"x","hunks":[{"oldStart":1,"newStart":1,"section":"f","rows":[{"type":"ctx","oldLine":1,"newLine":1,"text":"a"},{"type":"del","oldLine":2,"text":"b"},{"type":"add","newLine":2,"text":"c"}]}]}`)
	}
	mux.HandleFunc("/api/diff", note(diff))
	mux.HandleFunc("/api/tui/branch", note(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"available":true,"branch":"feat","base":"origin/main","mergeBase":"mb","head":"hd","files":[{"path":"n.go","status":"A"}]}`)
	}))
	c := serve(t, mux)
	ctx := context.Background()

	u, err := c.Unpushed(ctx)
	if err != nil || u.Upstream != "origin/feat" || len(u.Commits) != 1 || u.Commits[0] != (Commit{"aaa", "a", "s", "Ann", "now"}) {
		t.Fatalf("unpushed = %+v, %v", u, err)
	}
	files, err := c.CommitFiles(ctx, "aaa")
	if err != nil || len(files) != 2 || files[0] != (CommitFile{"x.go", "R", "w.go", 3, 1, false}) || !files[1].Binary {
		t.Fatalf("files = %+v, %v", files, err)
	}
	info, err := c.CommitInfo(ctx, "aaa")
	if err != nil || info.Files != 2 || info.Insertions != 4 || info.Message != "s\n\nb" || info.Author != "Ann" {
		t.Fatalf("info = %+v, %v", info, err)
	}
	fd, err := c.CommitDiff(ctx, "aaa", "x.go")
	if err != nil || fd.Path != "x.go" || len(fd.Hunks) != 1 || fd.Hunks[0].Rows[1].Kind != Del || fd.Hunks[0].Rows[2].Kind != Add {
		t.Fatalf("diff = %+v, %v", fd, err)
	}
	b, err := c.Branch(ctx)
	if err != nil || !b.Available || b.Name != "feat" || b.Base != "origin/main" || b.MergeBase != "mb" || b.Head != "hd" || len(b.Files) != 1 {
		t.Fatalf("branch = %+v, %v", b, err)
	}
	if _, err := c.BranchDiff(ctx, b, "n.go"); err != nil {
		t.Fatal(err)
	}
	wantQ := []string{
		"/api/unpushed?limit=200",
		"/api/commitfiles?sha=aaa",
		"/api/commitdetail?sha=aaa",
		"/api/diff?path=x.go&ref=aaa",
		"/api/tui/branch?",
		"/api/diff?base=mb&path=n.go&ref=hd",
	}
	for i, w := range wantQ {
		if i >= len(queries) || queries[i] != w {
			t.Errorf("query %d = %q, want %q", i, queries[i], w)
		}
	}

	empty := serve(t, http.NewServeMux())
	if _, err := empty.Unpushed(ctx); err == nil {
		t.Error("Unpushed on a 404 succeeded")
	}
	if _, err := empty.CommitFiles(ctx, "a"); err == nil {
		t.Error("CommitFiles on a 404 succeeded")
	}
	if _, err := empty.CommitInfo(ctx, "a"); err == nil {
		t.Error("CommitInfo on a 404 succeeded")
	}
	if _, err := empty.Branch(ctx); err == nil {
		t.Error("Branch on a 404 succeeded")
	}
}

func TestDiffReadsEachSideOfTheIndex(t *testing.T) {
	var seen []string
	mux := http.NewServeMux()
	body := func(text string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			seen = append(seen, r.URL.Path+"?"+r.URL.Query().Encode())
			fmt.Fprintf(w, `{"diff":"x","hunks":[{"oldStart":1,"newStart":1,"rows":[{"type":"add","newLine":1,"text":%q}]}]}`, text)
		}
	}
	mux.HandleFunc("/api/tui/diff", func(w http.ResponseWriter, r *http.Request) {
		body(r.URL.Query().Get("side"))(w, r)
	})
	mux.HandleFunc("/api/diff", body("combined"))
	c := serve(t, mux)
	ctx := context.Background()

	// A slice, not a map: the request order below depends on the loop order.
	for _, tc := range []struct {
		g    Group
		want string
	}{{Staged, "staged"}, {Unstaged, "unstaged"}} {
		fd, err := c.Diff(ctx, "a.go", tc.g)
		if err != nil || fd.Hunks[0].Rows[0].Text != tc.want {
			t.Errorf("%s diff = %+v, %v", tc.g, fd, err)
		}
	}
	if len(seen) != 2 || seen[0] != "/api/tui/diff?path=a.go&side=staged" || seen[1] != "/api/tui/diff?path=a.go&side=unstaged" {
		t.Errorf("requests = %q", seen)
	}
}

func TestDiffFallsBackOnlyWhenTheEndpointIsMissing(t *testing.T) {
	// An engine without /api/tui/diff (404) still shows the combined diff.
	old := http.NewServeMux()
	old.HandleFunc("/api/diff", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"diff":"x","hunks":[{"oldStart":1,"newStart":1,"rows":[{"type":"add","newLine":1,"text":"combined"}]}]}`)
	})
	fd, err := serve(t, old).Diff(context.Background(), "a.go", Staged)
	if err != nil || fd.Hunks[0].Rows[0].Text != "combined" {
		t.Errorf("fallback = %+v, %v", fd, err)
	}
	// Any other failure is reported, not hidden.
	broken := http.NewServeMux()
	broken.HandleFunc("/api/tui/diff", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "git exploded", http.StatusBadGateway)
	})
	broken.HandleFunc("/api/diff", func(w http.ResponseWriter, r *http.Request) { t.Error("fell back after a 502") })
	if _, err := serve(t, broken).Diff(context.Background(), "a.go", Unstaged); err == nil || !strings.Contains(err.Error(), "git exploded") {
		t.Errorf("err = %v", err)
	}
	// A transport failure is not a 404 either.
	ts := httptest.NewServer(http.NewServeMux())
	ts.Close()
	if _, err := NewHTTP(ts.URL, nil).Diff(context.Background(), "a.go", Staged); err == nil {
		t.Error("dead server succeeded")
	}
}

func TestGitFake(t *testing.T) {
	f := &GitFake{
		Err:     map[string]error{"push": errors.New("no")},
		Message: "m", PullMessage: "p",
		UnpushedList: Unpushed{Upstream: "u"},
		Files:        map[string][]CommitFile{"s": {{Path: "a"}}},
		Infos:        map[string]CommitInfo{"s": {Short: "s"}},
		Diffs:        map[string]FileDiff{"s\x00a": {Path: "a"}},
		BranchInfo:   Branch{Base: "b"},
		BranchDiffs:  map[string]FileDiff{"a": {Path: "a"}},
	}
	ctx := context.Background()
	if f.Stage(ctx, "a") != nil || f.Unstage(ctx, "a") != nil || f.ApplyHunk(ctx, "a", "h", HunkStage) != nil || f.Commit(ctx, "m") != nil {
		t.Error("plain ops failed")
	}
	if f.Push(ctx) == nil {
		t.Error("push should fail")
	}
	if m, err := f.SuggestMessage(ctx); m != "m" || err != nil {
		t.Errorf("suggest = %q, %v", m, err)
	}
	if m, err := f.Pull(ctx); m != "p" || err != nil {
		t.Errorf("pull = %q, %v", m, err)
	}
	f.FetchMessage = "fetched origin"
	if m, err := f.Fetch(ctx); m != "fetched origin" || err != nil {
		t.Errorf("fetch = %q, %v", m, err)
	}
	if u, _ := f.Unpushed(ctx); u.Upstream != "u" {
		t.Errorf("unpushed = %+v", u)
	}
	if fs, _ := f.CommitFiles(ctx, "s"); len(fs) != 1 {
		t.Errorf("files = %+v", fs)
	}
	if i, _ := f.CommitInfo(ctx, "s"); i.Short != "s" {
		t.Errorf("info = %+v", i)
	}
	if d, err := f.CommitDiff(ctx, "s", "a"); d.Path != "a" || err != nil {
		t.Errorf("diff = %+v, %v", d, err)
	}
	if _, err := f.CommitDiff(ctx, "s", "zz"); err == nil {
		t.Error("missing diff succeeded")
	}
	if b, _ := f.Branch(ctx); b.Base != "b" {
		t.Errorf("branch = %+v", b)
	}
	if d, err := f.BranchDiff(ctx, Branch{}, "a"); d.Path != "a" || err != nil {
		t.Errorf("branch diff = %+v, %v", d, err)
	}
	if _, err := f.BranchDiff(ctx, Branch{}, "zz"); err == nil {
		t.Error("missing branch diff succeeded")
	}
	if n := len(f.Calls()); n != 16 {
		t.Errorf("calls = %d", n)
	}

	// Every op surfaces its configured error, and Block waits for release.
	for _, op := range []string{"suggest", "pull", "fetch", "unpushed", "commitfiles", "commitinfo", "commitdiff", "branch", "branchdiff"} {
		f.Err[op] = errors.New(op)
	}
	if _, err := f.SuggestMessage(ctx); err == nil {
		t.Error("suggest")
	}
	if _, err := f.Pull(ctx); err == nil {
		t.Error("pull")
	}
	if _, err := f.Fetch(ctx); err == nil {
		t.Error("fetch")
	}
	if _, err := f.Unpushed(ctx); err == nil {
		t.Error("unpushed")
	}
	if _, err := f.CommitFiles(ctx, "s"); err == nil {
		t.Error("commitfiles")
	}
	if _, err := f.CommitInfo(ctx, "s"); err == nil {
		t.Error("commitinfo")
	}
	if _, err := f.CommitDiff(ctx, "s", "a"); err == nil {
		t.Error("commitdiff")
	}
	if _, err := f.Branch(ctx); err == nil {
		t.Error("branch")
	}
	if _, err := f.BranchDiff(ctx, Branch{}, "a"); err == nil {
		t.Error("branchdiff")
	}
	gate := make(chan struct{})
	f.Block = map[string]chan struct{}{"stage": gate}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.Stage(cctx, "a"); !errors.Is(err, context.Canceled) {
		t.Errorf("blocked stage = %v", err)
	}
	close(gate)
	if err := f.Stage(ctx, "a"); err != nil {
		t.Errorf("released stage = %v", err)
	}
}

func BenchmarkSuggestPoll(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tui/commit-message", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"id":1}`) })
	mux.HandleFunc("/api/agent/job", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"running":false,"stdout":"feat: x"}`)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	c := NewHTTP(ts.URL, nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.SuggestMessage(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCleanMessage(b *testing.B) {
	text := "Here you go:\n```\nfeat: add the thing\n\nBecause reasons.\n```\n"
	for i := 0; i < b.N; i++ {
		CleanMessage(text)
	}
}
