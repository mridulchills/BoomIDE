package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestHTTPGraphAndBases(t *testing.T) {
	var posted string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tui/graph", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("limit") != "100" {
			t.Errorf("limit = %q", r.URL.Query().Get("limit"))
		}
		w.Write([]byte(`{"available":true,"branch":"feat","head":"h","base":"origin/dev","baseHead":"bh","mergeBase":"mb",
			"ahead":2,"behind":1,"upstream":"origin/feat","upstreamHead":"uh","upstreamAhead":1,"upstreamBehind":3,"more":4,
			"commits":[{"hash":"aaa","short":"aa","subject":"s","author":"A","date":"now","merge":true,"unpushed":true,"parents":["bbb","ccc"],"class":"head","incoming":false}]}`))
	})
	mux.HandleFunc("/api/tui/bases", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if r.Header.Get("Origin") == "" {
				t.Error("a POST without Origin")
			}
			buf := make([]byte, 200)
			n, _ := r.Body.Read(buf)
			posted = string(buf[:n])
			w.Write([]byte(`{"ok":true}`))
			return
		}
		w.Write([]byte(`{"branch":"feat","current":"origin/dev","chosen":true,"bases":[{"ref":"origin/dev","ahead":1,"behind":2}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h := NewHTTP(srv.URL, nil)

	g, err := h.Graph(context.Background())
	want := Graph{Available: true, Name: "feat", Head: "h", Base: "origin/dev", BaseHead: "bh", MergeBase: "mb", Ahead: 2, Behind: 1,
		Upstream: "origin/feat", UpHead: "uh", UpAhead: 1, UpBehind: 3, More: 4,
		Commits: []GraphCommit{{Hash: "aaa", Short: "aa", Subject: "s", Author: "A", Date: "now", Merge: true, Unpushed: true, Parents: []string{"bbb", "ccc"}, Class: ClassHead}}}
	if err != nil || !reflect.DeepEqual(g, want) {
		t.Errorf("graph = %+v, %v", g, err)
	}
	if c := g.Commits[0].Commit(); c.Hash != "aaa" || c.Subject != "s" || c.Author != "A" {
		t.Errorf("commit = %+v", c)
	}
	b, err := h.Bases(context.Background())
	if err != nil || b.Branch != "feat" || b.Current != "origin/dev" || !b.Chosen || len(b.Options) != 1 || b.Options[0].Behind != 2 {
		t.Errorf("bases = %+v, %v", b, err)
	}
	if err := h.SetBase(context.Background(), "origin/main"); err != nil || posted == "" {
		t.Errorf("setbase: %v %q", err, posted)
	}
}

func TestSwitchForwardsTheGraphAndReportsEnginesWithoutOne(t *testing.T) {
	ctx := context.Background()
	gf := &GitFake{GraphInfo: Graph{Available: true, Name: "x"}, BasesInfo: Bases{Current: "main"},
		Files: map[string][]CommitFile{"s": {{Path: "p"}}}, Infos: map[string]CommitInfo{"s": {Short: "s"}},
		Diffs: map[string]FileDiff{"s\x00p": {Path: "p"}}}
	// A GitFake is a Client? It is not: wrap one that is also a CommitSource.
	both := struct {
		Client
		CommitSource
	}{NewFake(Meta{}, Snapshot{}, nil), gf}
	sw := NewSwitch(both)
	if g, err := sw.Graph(ctx); err != nil || g.Name != "x" {
		t.Errorf("graph = %+v, %v", g, err)
	}
	if b, err := sw.Bases(ctx); err != nil || b.Current != "main" {
		t.Errorf("bases = %+v, %v", b, err)
	}
	if err := sw.SetBase(ctx, "dev"); err != nil {
		t.Error(err)
	}
	if f, err := sw.CommitFiles(ctx, "s"); err != nil || len(f) != 1 {
		t.Errorf("files = %+v, %v", f, err)
	}
	if i, err := sw.CommitInfo(ctx, "s"); err != nil || i.Short != "s" {
		t.Errorf("info = %+v, %v", i, err)
	}
	if d, err := sw.CommitDiff(ctx, "s", "p"); err != nil || d.Path != "p" {
		t.Errorf("diff = %+v, %v", d, err)
	}

	// After a swap to an engine that cannot draw one, every call says so.
	sw.Swap(NewFake(Meta{}, Snapshot{}, nil))
	if _, err := sw.Graph(ctx); !errors.Is(err, ErrNoGraph) {
		t.Errorf("graph err = %v", err)
	}
	if _, err := sw.Bases(ctx); !errors.Is(err, ErrNoGraph) {
		t.Errorf("bases err = %v", err)
	}
	if err := sw.SetBase(ctx, "x"); !errors.Is(err, ErrNoGraph) {
		t.Errorf("setbase err = %v", err)
	}
	if _, err := sw.CommitFiles(ctx, "s"); !errors.Is(err, ErrNoGraph) {
		t.Errorf("files err = %v", err)
	}
	if _, err := sw.CommitInfo(ctx, "s"); !errors.Is(err, ErrNoGraph) {
		t.Errorf("info err = %v", err)
	}
	if _, err := sw.CommitDiff(ctx, "s", "p"); !errors.Is(err, ErrNoGraph) {
		t.Errorf("diff err = %v", err)
	}
}

func TestGitFakeGraphAndBases(t *testing.T) {
	gf := &GitFake{Err: map[string]error{"graph": errors.New("boom"), "bases": errors.New("boom2"), "setbase": errors.New("boom3")}}
	ctx := context.Background()
	if _, err := gf.Graph(ctx); err == nil {
		t.Error("graph err")
	}
	if _, err := gf.Bases(ctx); err == nil {
		t.Error("bases err")
	}
	if err := gf.SetBase(ctx, "x"); err == nil {
		t.Error("setbase err")
	}
	gf.Err = nil
	if err := gf.SetBase(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	if b, _ := gf.Bases(ctx); b.Current != "dev" || !b.Chosen {
		t.Errorf("bases = %+v", b)
	}
	gf.SetBranch(Branch{Name: "b"})
	gf.SetUnpushed(Unpushed{Upstream: "u"})
	if b, _ := gf.Branch(ctx); b.Name != "b" {
		t.Error("SetBranch")
	}
	if u, _ := gf.Unpushed(ctx); u.Upstream != "u" {
		t.Error("SetUnpushed")
	}
}
