package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestHTTPFind(t *testing.T) {
	mux := http.NewServeMux()
	var gotQ, gotLimit string
	mux.HandleFunc("/api/find", func(w http.ResponseWriter, r *http.Request) {
		gotQ, gotLimit = r.URL.Query().Get("q"), r.URL.Query().Get("limit")
		fmt.Fprint(w, `{"results":[{"path":"src/main.go","name":"main.go","pos":[4,5]}],"indexing":true}`)
	})
	c := serve(t, mux)
	r, err := c.Find(context.Background(), "mn", 20)
	if err != nil {
		t.Fatal(err)
	}
	if gotQ != "mn" || gotLimit != "20" {
		t.Errorf("sent q=%q limit=%q", gotQ, gotLimit)
	}
	if !r.Indexing || len(r.Results) != 1 || r.Results[0].Path != "src/main.go" || r.Results[0].Name != "main.go" {
		t.Errorf("response = %+v", r)
	}
	if got := r.Results[0].Pos; len(got) != 2 || got[0] != 4 {
		t.Errorf("pos = %v", got)
	}
}

func TestHTTPFindErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/find", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) })
	c := serve(t, mux)
	_, err := c.Find(context.Background(), "x", 5)
	var se *StatusError
	if !errors.As(err, &se) || se.Status != 500 || se.Error() == "" {
		t.Errorf("err = %v", err)
	}

	bad := serve(t, http.NewServeMux()) // 404 for everything
	if _, err := bad.Find(context.Background(), "x", 5); err == nil {
		t.Error("404 should be an error")
	}
	mux2 := http.NewServeMux()
	mux2.HandleFunc("/api/find", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `not json`) })
	if _, err := serve(t, mux2).Find(context.Background(), "x", 5); err == nil {
		t.Error("bad JSON should be an error")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Find(cancelled, "x", 5); err == nil {
		t.Error("cancelled context should fail")
	}
	if _, err := NewHTTP("http://127.0.0.1:1", nil).Find(context.Background(), "x", 1); err == nil {
		t.Error("unreachable engine should fail")
	}
}

func TestHTTPSearch(t *testing.T) {
	mux := http.NewServeMux()
	var got map[string]string
	mux.HandleFunc("/api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		got = map[string]string{"q": q.Get("q"), "re": q.Get("re"), "case": q.Get("case"), "word": q.Get("word"), "glob": q.Get("glob")}
		fmt.Fprint(w, `{"results":[{"path":"a.go","matches":[{"line":3,"pre":"func ","mid":"Foo","post":"()"},{"line":9,"pre":"","mid":"Foo","post":""}]}],"files":1,"total":2,"truncated":true}`)
	})
	c := serve(t, mux)
	r, err := c.Search(context.Background(), SearchOpts{Query: "Foo", Regex: true, Word: true, Glob: "*.go"})
	if err != nil {
		t.Fatal(err)
	}
	if got["q"] != "Foo" || got["re"] != "1" || got["word"] != "1" || got["case"] != "" || got["glob"] != "*.go" {
		t.Errorf("sent %v", got)
	}
	if r.Total != 2 || !r.Truncated || len(r.Files) != 1 || len(r.Files[0].Hits) != 2 {
		t.Fatalf("response = %+v", r)
	}
	if h := r.Files[0].Hits[0]; h.Line != 3 || h.Text() != "func Foo()" || h.Mid != "Foo" {
		t.Errorf("hit = %+v", h)
	}
	if _, err := c.Search(context.Background(), SearchOpts{Query: "x", Case: true}); err != nil || got["case"] != "1" {
		t.Errorf("case flag: %v %v", err, got)
	}
}

func TestHTTPSearchErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/search", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("q") {
		case "(":
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":"error parsing regexp: missing closing )"}`)
		case "junk":
			fmt.Fprint(w, `junk`)
		default:
			http.Error(w, "down", 503)
		}
	})
	c := serve(t, mux)
	_, err := c.Search(context.Background(), SearchOpts{Query: "(", Regex: true})
	var iq *InvalidQueryError
	if !errors.As(err, &iq) || iq.Msg != "error parsing regexp: missing closing )" || iq.Error() == "" {
		t.Errorf("invalid regex err = %v", err)
	}
	var se *StatusError
	if _, err := c.Search(context.Background(), SearchOpts{Query: "x"}); !errors.As(err, &se) || se.Status != 503 {
		t.Errorf("503 err = %v", err)
	}
	if _, err := c.Search(context.Background(), SearchOpts{Query: "junk"}); err == nil {
		t.Error("bad JSON should fail")
	}
	if _, err := NewHTTP("http://127.0.0.1:1", nil).Search(context.Background(), SearchOpts{Query: "x"}); err == nil {
		t.Error("unreachable engine should fail")
	}
}

func TestHTTPFile(t *testing.T) {
	mux := http.NewServeMux()
	var gotStart, gotCount, gotRaw string
	mux.HandleFunc("/api/file", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		gotStart, gotCount, gotRaw = q.Get("start"), q.Get("count"), q.Get("raw")
		switch q.Get("path") {
		case "bin.dat":
			w.WriteHeader(415)
			fmt.Fprint(w, `{"error":"binary file"}`)
		case "gone.go":
			fmt.Fprint(w, `{"path":"gone.go","total":0,"deleted":true,"lines":[]}`)
		case "pic.png":
			fmt.Fprint(w, `{"path":"pic.png","image":true,"size":10}`)
		case "missing":
			w.WriteHeader(404)
			fmt.Fprint(w, `{"error":"no such file"}`)
		default:
			fmt.Fprint(w, `{"path":"a.go","lang":"go","total":500,"start":100,"lines":["<i class=k>func</i> x()","y"],"raw":["func x()","y"]}`)
		}
	})
	c := serve(t, mux)
	ch, err := c.File(context.Background(), "a.go", 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	if gotStart != "100" || gotCount != "2" || gotRaw != "1" || ch.Total != 500 || ch.Start != 100 || ch.Lang != "go" || len(ch.Lines) != 2 {
		t.Errorf("chunk = %+v (sent %s,%s,%s)", ch, gotStart, gotCount, gotRaw)
	}
	if len(ch.Raw) != 2 || ch.Raw[0] != "func x()" {
		t.Errorf("raw = %q", ch.Raw)
	}
	if ch, _ := c.File(context.Background(), "gone.go", 0, 10); !ch.Deleted {
		t.Errorf("deleted file = %+v", ch)
	}
	if ch, _ := c.File(context.Background(), "pic.png", 0, 10); !ch.Image {
		t.Errorf("image = %+v", ch)
	}
	var ue *UnsupportedError
	if _, err := c.File(context.Background(), "bin.dat", 0, 10); !errors.As(err, &ue) || ue.Msg != "binary file" || ue.Error() == "" {
		t.Errorf("binary err = %v", err)
	}
	var se *StatusError
	if _, err := c.File(context.Background(), "missing", 0, 10); !errors.As(err, &se) || se.Status != 404 {
		t.Errorf("missing err = %v", err)
	}
	if _, err := NewHTTP("http://127.0.0.1:1", nil).File(context.Background(), "a", 0, 1); err == nil {
		t.Error("unreachable engine should fail")
	}
	bad := http.NewServeMux()
	bad.HandleFunc("/api/file", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{`) })
	if _, err := serve(t, bad).File(context.Background(), "a", 0, 1); err == nil {
		t.Error("bad JSON should fail")
	}
}

func TestBodyErrorText(t *testing.T) {
	if got := bodyErrorText([]byte(`{"error":"x"}`)); got != "x" {
		t.Errorf("got %q", got)
	}
	if got := bodyErrorText([]byte("  plain \n")); got != "plain" {
		t.Errorf("got %q", got)
	}
}

func TestNavFake(t *testing.T) {
	f := NewNavFake(map[string][]string{
		"src/main.go": {"package main", "<i class=k>func</i> Main() {}", "// main &amp; more"},
		"README.md":   {"# readme"},
		"a/b/c.go":    {"x"},
	})
	ctx := context.Background()
	r, _ := f.Find(ctx, "mn", 10)
	if len(r.Results) != 1 || r.Results[0].Path != "src/main.go" || r.Results[0].Name != "main.go" {
		t.Errorf("find mn = %+v", r)
	}
	if r, _ := f.Find(ctx, "", 2); len(r.Results) != 2 {
		t.Errorf("limit: %d", len(r.Results))
	}
	f.Indexing = true
	if r, _ := f.Find(ctx, "x", 5); !r.Indexing {
		t.Error("indexing flag lost")
	}
	f.FindErr = errors.New("down")
	if _, err := f.Find(ctx, "x", 5); err == nil {
		t.Error("FindErr ignored")
	}
	f.FindErr = nil
	f.FindDelay = time.Hour
	cctx, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if _, err := f.Find(cctx, "x", 5); err == nil {
		t.Error("delayed Find should honour ctx")
	}
	if len(f.FindQueries) != 5 {
		t.Errorf("queries = %v", f.FindQueries)
	}

	s, _ := f.Search(ctx, SearchOpts{Query: "main"})
	if s.Total != 3 || len(s.Files) != 1 {
		t.Errorf("search = %+v", s)
	}
	if s, _ := f.Search(ctx, SearchOpts{Query: "main", Case: true, Word: true}); s.Total != 2 {
		t.Errorf("case+word = %+v", s)
	}
	if s, _ := f.Search(ctx, SearchOpts{Query: "fu.c", Regex: true}); s.Total != 1 {
		t.Errorf("regex = %+v", s)
	}
	if s, _ := f.Search(ctx, SearchOpts{}); s.Total != 0 {
		t.Errorf("empty query = %+v", s)
	}
	var iq *InvalidQueryError
	if _, err := f.Search(ctx, SearchOpts{Query: "(", Regex: true}); !errors.As(err, &iq) {
		t.Errorf("bad regex err = %v", err)
	}
	f.SearchErr = errors.New("x")
	if _, err := f.Search(ctx, SearchOpts{Query: "a"}); err == nil {
		t.Error("SearchErr ignored")
	}

	ch, err := f.File(ctx, "src/main.go", 1, 5)
	if err != nil || ch.Total != 3 || ch.Start != 1 || len(ch.Lines) != 2 {
		t.Errorf("file = %+v, %v", ch, err)
	}
	if len(ch.Raw) != 2 || ch.Raw[0] != "func Main() {}" || ch.Raw[1] != "// main & more" {
		t.Errorf("raw = %q", ch.Raw)
	}
	if _, err := f.File(ctx, "nope", 0, 1); err == nil {
		t.Error("missing file should fail")
	}
	f.FileErr = errors.New("x")
	if _, err := f.File(ctx, "README.md", 0, 1); err == nil {
		t.Error("FileErr ignored")
	}
	if len(f.FileCalls) != 3 {
		t.Errorf("calls = %v", f.FileCalls)
	}
}

func BenchmarkNavFakeFind(b *testing.B) {
	files := map[string][]string{}
	for i := 0; i < 2000; i++ {
		files[fmt.Sprintf("pkg%d/file%d.go", i%40, i)] = nil
	}
	f := NewNavFake(files)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = f.Find(context.Background(), "p1f9", 50)
	}
}
