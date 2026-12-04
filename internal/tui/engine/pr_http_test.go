package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func prServer(t *testing.T, mux *http.ServeMux) *PRHTTP {
	t.Helper()
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return NewPRHTTP(ts.URL+"/", nil)
}

func TestPRHTTPReads(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tui/pr/list", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"prs":[{"number":7,"title":"Fix it","author":"ann","url":"https://github.com/o/r/pull/7","draft":true,"review":"approved"}],"more":true}`)
	})
	mux.HandleFunc("/api/pr/meta", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"number":7,"title":"Fix it","author":"ann","base":"main","head":"fix","headOwner":"ana","state":"open","merged":false,
			"writeAccess":true,"readOnly":false,"diffBaseWarning":"w","headSHA":"abc","url":"u"}`)
	})
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"forge":{"info":{"label":"GitHub","tokenHint":"set GITHUB_TOKEN"},"hasToken":false,"source":"","setup":{"cli":"gh auth login"}}}`)
	})
	mux.HandleFunc("/api/pr/existing-comments", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"issueComments":[{"id":1,"body":"top"}],"reviewComments":[
			{"id":5,"path":"a.go","line":3,"side":"RIGHT","author":"bob","body":"hm","url":"u5"},
			{"id":6,"path":"a.go","line":2,"side":"LEFT","inReplyTo":5,"outdated":true,"commitId":"c2","originalCommitId":"c1","originalLine":4,"author":"ann","body":"re"}]}`)
	})
	mux.HandleFunc("/api/pr/comments", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"comments":[{"id":9,"path":"b.go","line":4,"side":"LEFT","body":"draft"}]}`)
	})
	mux.HandleFunc("/api/pr/merge-status", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":{"state":"clean","reason":"","methods":["squash","merge"]},"canMerge":true,"stale":true,
			"rewritten":true,"inProgress":"rebase","base":"main",
			"defaults":{"squash":{"title":"T (#7)","message":"* a"},"merge":{"title":"M","message":"b"}}}`)
	})
	c := prServer(t, mux)
	ctx := context.Background()

	list, err := c.List(ctx)
	if err != nil || len(list.PRs) != 1 || list.PRs[0] != (PRSummary{7, "Fix it", "ann", "https://github.com/o/r/pull/7", true, "approved"}) || !list.More {
		t.Fatalf("List = %+v, %v", list, err)
	}
	info, err := c.Info(ctx)
	want := PRInfo{Number: 7, Title: "Fix it", Author: "ann", URL: "u", Base: "main", Head: "fix", HeadOwner: "ana", HeadSHA: "abc",
		State: "open", WriteAccess: true, Warning: "w"}
	if err != nil || info != want {
		t.Fatalf("Info = %+v, %v", info, err)
	}
	f, err := c.Forge(ctx)
	if err != nil || f != (PRForge{Label: "GitHub", Hint: "set GITHUB_TOKEN", CLI: "gh auth login"}) {
		t.Fatalf("Forge = %+v, %v", f, err)
	}
	cs, err := c.Comments(ctx)
	if err != nil || len(cs) != 2 {
		t.Fatalf("Comments = %+v, %v", cs, err)
	}
	if cs[0] != (PRComment{ID: 5, Path: "a.go", Line: 3, Author: "bob", Body: "hm", URL: "u5"}) {
		t.Errorf("comment 0 = %+v", cs[0])
	}
	if !cs[1].Old || cs[1].ReplyTo != 5 || !cs[1].Outdated || cs[0].Outdated {
		t.Errorf("comment 1 = %+v, want old side reply to 5", cs[1])
	}
	if cs[1].Commit != "c2" || cs[1].OriginalCommit != "c1" || cs[1].OriginalLine != 4 {
		t.Errorf("comment 1 commits = %+v, want c2, c1 and original line 4", cs[1])
	}
	ds, err := c.Drafts(ctx)
	if err != nil || len(ds) != 1 || ds[0] != (PRDraft{9, "b.go", 4, true, "draft"}) {
		t.Fatalf("Drafts = %+v, %v", ds, err)
	}
	st, err := c.MergeStatus(ctx)
	if err != nil || st.State != "clean" || !st.CanMerge || !st.Stale || !st.Rewritten || st.InProgress != "rebase" || st.Base != "main" {
		t.Fatalf("MergeStatus = %+v, %v", st, err)
	}
	if len(st.Methods) != 2 || st.Methods[0] != "squash" || st.Defaults["squash"] != (MergeText{"T (#7)", "* a"}) {
		t.Errorf("methods/defaults = %+v", st)
	}
}

// The engine accepts a state-changing request only from its own origin, so
// every write must carry an Origin that matches the address it was sent to.
func TestPRHTTPWritesCarryOriginAndBody(t *testing.T) {
	type seen struct {
		method, origin, query string
		body                  map[string]any
	}
	got := map[string]seen{}
	mux := http.NewServeMux()
	record := func(path, reply string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			got[path] = seen{r.Method, r.Header.Get("Origin"), r.URL.RawQuery, body}
			fmt.Fprint(w, reply)
		})
	}
	record("/api/pr/comments", `{"id":11,"path":"a.go","line":8,"side":"LEFT","body":"x"}`)
	record("/api/pr/comments/delete", `{"ok":true}`)
	record("/api/pr/submit", `{"ok":true}`)
	record("/api/pr/merge", `{"ok":true}`)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	c := NewPRHTTP(ts.URL, nil)
	ctx := context.Background()

	d, err := c.AddDraft(ctx, PRDraft{Path: "a.go", Line: 8, Old: true, Body: "x"})
	if err != nil || d != (PRDraft{11, "a.go", 8, true, "x"}) {
		t.Fatalf("AddDraft = %+v, %v", d, err)
	}
	if _, err := c.AddDraft(ctx, PRDraft{Path: "a.go", Line: 9, Body: "y"}); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteDraft(ctx, 11); err != nil {
		t.Fatal(err)
	}
	if err := c.Submit(ctx, VerdictRequestChanges, "sum"); err != nil {
		t.Fatal(err)
	}
	if err := c.Merge(ctx, "squash", MergeText{"T", "M"}); err != nil {
		t.Fatal(err)
	}
	for path, s := range got {
		if s.method != http.MethodPost || s.origin != ts.URL {
			t.Errorf("%s: method %q origin %q, want POST from %q", path, s.method, s.origin, ts.URL)
		}
	}
	if got["/api/pr/comments/delete"].query != "id=11" {
		t.Errorf("delete query = %q", got["/api/pr/comments/delete"].query)
	}
	if b := got["/api/pr/submit"].body; b["event"] != "REQUEST_CHANGES" || b["body"] != "sum" {
		t.Errorf("submit body = %v", b)
	}
	if b := got["/api/pr/merge"].body; b["method"] != "squash" || b["title"] != "T" || b["message"] != "M" {
		t.Errorf("merge body = %v", b)
	}
	// The last AddDraft was a new-side comment: RIGHT.
	if b := got["/api/pr/comments"].body; b["side"] != "RIGHT" || b["line"] != float64(9) {
		t.Errorf("draft body = %v", b)
	}
}

func TestPRHTTPErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tui/pr/list", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"run gh auth login"}`)
	})
	mux.HandleFunc("/api/pr/meta", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "plain failure", http.StatusBadGateway)
	})
	mux.HandleFunc("/api/pr/merge", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
	})
	mux.HandleFunc("/api/pr/existing-comments", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `not json`) })
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"forge":null}`) })
	c := prServer(t, mux)
	ctx := context.Background()

	if _, err := c.List(ctx); err == nil || err.Error() != "run gh auth login" {
		t.Errorf("List error = %v, want the engine's message", err)
	}
	if _, err := c.Info(ctx); err == nil || !strings.Contains(err.Error(), "plain failure") {
		t.Errorf("Info error = %v", err)
	}
	if err := c.Merge(ctx, "merge", MergeText{}); err == nil || !strings.Contains(err.Error(), "409") {
		t.Errorf("Merge error = %v, want the status", err)
	}
	if _, err := c.Comments(ctx); err == nil {
		t.Error("bad JSON should fail")
	}
	if _, err := c.Forge(ctx); err == nil {
		t.Error("a workspace with no forge should fail")
	}
	if _, err := c.Drafts(ctx); err == nil {
		t.Error("a missing route should fail")
	}
	if err := c.Submit(ctx, VerdictComment, ""); err == nil {
		t.Error("a missing route should fail")
	}
	if err := c.DeleteDraft(ctx, 1); err == nil {
		t.Error("a missing route should fail")
	}
	if _, err := c.MergeStatus(ctx); err == nil {
		t.Error("a missing route should fail")
	}
	if _, err := c.AddDraft(ctx, PRDraft{}); err == nil {
		t.Error("a missing route should fail")
	}
	down := NewPRHTTP("http://127.0.0.1:1", nil)
	if _, err := down.List(ctx); err == nil {
		t.Error("an unreachable engine should fail")
	}
	if err := (&PRHTTP{base: "http://bad host", hc: &http.Client{}}).Merge(ctx, "merge", MergeText{}); err == nil {
		t.Error("an invalid URL should fail")
	}
}

func TestPRHTTPStripsForgeControlCharacters(t *testing.T) {
	// A title that ends the window-title sequence early and writes the
	// clipboard, once with C0 controls and once with their C1 forms.
	const evil = `fix\u0007\u001b]52;c;aGk=\u0007\u009d0;x\u009c`
	const clean = "fix]52;c;aGk=0;x"
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tui/pr/list", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"prs":[{"number":7,"title":"%s","author":"%s","url":"%s","review":"%s"}]}`, evil, evil, evil, evil)
	})
	mux.HandleFunc("/api/pr/meta", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"number":7,"title":"%s","author":"%s","base":"%s","head":"%s","diffBaseWarning":"%s"}`, evil, evil, evil, evil, evil)
	})
	mux.HandleFunc("/api/pr/existing-comments", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"reviewComments":[{"id":5,"path":"%s","line":3,"author":"%s","body":"one\r\n%s\tend"}]}`, evil, evil, evil)
	})
	mux.HandleFunc("/api/pr/comments", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"comments":[{"id":9,"path":"%s","line":4,"body":"%s"}]}`, evil, evil)
	})
	mux.HandleFunc("/api/pr/merge-status", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"status":{"reason":"%s"},"base":"%s","defaults":{"squash":{"title":"%s","message":"%s"}}}`, evil, evil, evil, evil)
	})
	mux.HandleFunc("/api/pr/submit", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprintf(w, `{"error":"%s"}`, evil)
	})
	mux.HandleFunc("/api/pr/merge", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, "bad \x1b]0;t\x07 gateway")
	})
	c := prServer(t, mux)
	ctx := context.Background()

	list, err := c.List(ctx)
	if err != nil || list.PRs[0] != (PRSummary{7, clean, clean, clean, false, clean}) {
		t.Errorf("List = %+v, %v", list, err)
	}
	info, err := c.Info(ctx)
	if err != nil || info != (PRInfo{Number: 7, Title: clean, Author: clean, Base: clean, Head: clean, Warning: clean}) {
		t.Errorf("Info = %+v, %v", info, err)
	}
	cs, err := c.Comments(ctx)
	if err != nil || cs[0] != (PRComment{ID: 5, Path: clean, Line: 3, Author: clean, Body: "one\n" + clean + "\tend"}) {
		t.Errorf("Comments = %+v, %v", cs, err)
	}
	ds, err := c.Drafts(ctx)
	if err != nil || ds[0] != (PRDraft{ID: 9, Path: clean, Line: 4, Body: clean}) {
		t.Errorf("Drafts = %+v, %v", ds, err)
	}
	st, err := c.MergeStatus(ctx)
	if err != nil || st.Reason != clean || st.Base != clean || st.Defaults["squash"] != (MergeText{clean, clean}) {
		t.Errorf("MergeStatus = %+v, %v", st, err)
	}
	if err := c.Submit(ctx, VerdictComment, ""); err == nil || err.Error() != clean {
		t.Errorf("Submit error = %q", err)
	}
	if err := c.Merge(ctx, "merge", MergeText{}); err == nil || err.Error() != "bad ]0;t gateway" {
		t.Errorf("Merge error = %q", err)
	}
}

func TestFakePR(t *testing.T) {
	ctx := context.Background()
	f := &FakePR{Summaries: []PRSummary{{Number: 1}}, More: true, PR: PRInfo{Number: 1}, ForgeInfo: PRForge{Label: "GitHub"},
		Existing: []PRComment{{ID: 3}}, Status: PRMergeStatus{State: "clean"}}
	if s, _ := f.List(ctx); len(s.PRs) != 1 || !s.More {
		t.Error("List")
	}
	if i, _ := f.Info(ctx); i.Number != 1 {
		t.Error("Info")
	}
	if g, _ := f.Forge(ctx); g.Label != "GitHub" {
		t.Error("Forge")
	}
	if c, _ := f.Comments(ctx); len(c) != 1 {
		t.Error("Comments")
	}
	if s, _ := f.MergeStatus(ctx); s.State != "clean" {
		t.Error("MergeStatus")
	}
	a, _ := f.AddDraft(ctx, PRDraft{Path: "a"})
	b, _ := f.AddDraft(ctx, PRDraft{Path: "b"})
	if a.ID == b.ID {
		t.Error("draft ids must differ")
	}
	if err := f.DeleteDraft(ctx, a.ID); err != nil {
		t.Error(err)
	}
	if err := f.DeleteDraft(ctx, 99); err == nil {
		t.Error("deleting an unknown draft should fail")
	}
	if err := f.Submit(ctx, VerdictApprove, "ok"); err != nil || len(f.Submitted) != 1 || len(f.Submitted[0].Drafts) != 1 {
		t.Errorf("Submit = %v %+v", err, f.Submitted)
	}
	if d, _ := f.Drafts(ctx); len(d) != 0 {
		t.Error("Submit should drop the drafts")
	}
	if err := f.Merge(ctx, "squash", MergeText{Title: "t"}); err != nil || len(f.Merged) != 1 {
		t.Error("Merge")
	}
	boom := errors.New("boom")
	f.ListErr, f.InfoErr, f.ForgeErr, f.CommentsErr, f.DraftsErr = boom, boom, boom, boom, boom
	f.AddErr, f.DeleteErr, f.SubmitErr, f.StatusErr, f.MergeErr = boom, boom, boom, boom, boom
	if _, err := f.List(ctx); err != boom {
		t.Error("ListErr")
	}
	if _, err := f.Info(ctx); err != boom {
		t.Error("InfoErr")
	}
	if _, err := f.Forge(ctx); err != boom {
		t.Error("ForgeErr")
	}
	if _, err := f.Comments(ctx); err != boom {
		t.Error("CommentsErr")
	}
	if _, err := f.Drafts(ctx); err != boom {
		t.Error("DraftsErr")
	}
	if _, err := f.AddDraft(ctx, PRDraft{}); err != boom {
		t.Error("AddErr")
	}
	if err := f.DeleteDraft(ctx, 1); err != boom {
		t.Error("DeleteErr")
	}
	if err := f.Submit(ctx, "", ""); err != boom {
		t.Error("SubmitErr")
	}
	if _, err := f.MergeStatus(ctx); err != boom {
		t.Error("StatusErr")
	}
	if err := f.Merge(ctx, "", MergeText{}); err != boom {
		t.Error("MergeErr")
	}
	if len(f.Calls) == 0 {
		t.Error("calls should be recorded")
	}
}

func BenchmarkPRHTTPComments(b *testing.B) {
	mux := http.NewServeMux()
	var sb strings.Builder
	sb.WriteString(`{"reviewComments":[`)
	for i := 0; i < 200; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `{"id":%d,"path":"f%d.go","line":%d,"side":"RIGHT","author":"a","body":"text"}`, i, i%10, i+1)
	}
	sb.WriteString(`]}`)
	body := sb.String()
	mux.HandleFunc("/api/pr/existing-comments", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
	ts := httptest.NewServer(mux)
	defer ts.Close()
	c := NewPRHTTP(ts.URL, nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Comments(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}
