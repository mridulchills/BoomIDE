package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

func serve(t *testing.T, mux *http.ServeMux) *HTTP {
	t.Helper()
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return NewHTTP(ts.URL+"/", nil)
}

const statusJSON = `{"git":true,"branch":"main","ahead":2,"behind":1,
 "statuses":{"a.go":"M","b.go":"A","c.go":"D","new.txt":"U","d/e.go":"M"},
 "staged":{"b.go":true,"c.go":true,"d/e.go":true},
 "partial":{"d/e.go":true}}`

func TestHTTPMetaAndChanges(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"name":"repo","root":"/r","git":true,"ready":true}`)
	})
	mux.HandleFunc("/api/git/refresh", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, statusJSON) })
	c := serve(t, mux)

	m, err := c.Meta(context.Background())
	if err != nil || m != (Meta{"repo", "/r", true, true}) {
		t.Fatalf("meta = %+v, %v", m, err)
	}
	s, err := c.Changes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !s.Git || s.Branch != "main" || s.Ahead != 2 || s.Behind != 1 {
		t.Errorf("header = %+v", s)
	}
	want := []Change{
		{"b.go", Staged, "A"}, {"c.go", Staged, "D"}, {"d/e.go", Staged, "M"},
		{"a.go", Unstaged, "M"}, {"d/e.go", Unstaged, "M"},
		{"new.txt", Untracked, "U"},
	}
	if len(s.Changes) != len(want) {
		t.Fatalf("changes = %v", s.Changes)
	}
	for i, w := range want {
		if s.Changes[i] != w {
			t.Errorf("change[%d] = %v, want %v", i, s.Changes[i], w)
		}
	}
}

func TestHTTPErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "kaboom", 500) })
	mux.HandleFunc("/api/git/refresh", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "not json") })
	c := serve(t, mux)
	ctx := context.Background()
	if _, err := c.Meta(ctx); err == nil || !strings.Contains(err.Error(), "kaboom") {
		t.Errorf("Meta err = %v", err)
	}
	if _, err := c.Changes(ctx); err == nil {
		t.Error("Changes accepted bad json")
	}
	if _, err := c.Diff(ctx, "x", Unstaged); err == nil {
		t.Error("Diff accepted a 404")
	}
	if _, err := c.Diff(ctx, "x", Untracked); err == nil {
		t.Error("untracked Diff accepted a 404")
	}
	if _, err := c.Subscribe(ctx); err == nil {
		t.Error("Subscribe accepted a 404")
	}
	dead := NewHTTP("http://127.0.0.1:1", nil)
	if _, err := dead.Meta(ctx); err == nil {
		t.Error("unreachable engine gave no error")
	}
	if _, err := dead.get(ctx, "/\x7f", nil, ""); err == nil {
		t.Error("bad url accepted")
	}
}

func TestHTTPDiff(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/diff", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("path") {
		case "bin.png":
			fmt.Fprint(w, `{"diff":"Binary files a/bin.png and b/bin.png differ\n","hunks":[]}`)
		case "empty.go":
			fmt.Fprint(w, `{"diff":"","hunks":[]}`)
		default:
			fmt.Fprint(w, `{"diff":"x","hunks":[{"oldStart":3,"newStart":3,"section":"func f()","rows":[
				{"type":"ctx","oldLine":3,"newLine":3,"text":"keep"},
				{"type":"del","oldLine":4,"text":"old"},
				{"type":"add","newLine":4,"text":"new","html":"<b>new</b>"}]}]}`)
		}
	})
	c := serve(t, mux)
	ctx := context.Background()

	fd, err := c.Diff(ctx, "a.go", Unstaged)
	if err != nil || fd.Binary || len(fd.Hunks) != 1 {
		t.Fatalf("diff = %+v, %v", fd, err)
	}
	h := fd.Hunks[0]
	if h.OldStart != 3 || h.NewStart != 3 || h.Section != "func f()" || len(h.Rows) != 3 {
		t.Fatalf("hunk = %+v", h)
	}
	wantRows := []Row{{Context, 3, 3, "keep"}, {Del, 4, 0, "old"}, {Add, 0, 4, "new"}}
	for i, r := range wantRows {
		if h.Rows[i] != r {
			t.Errorf("row[%d] = %+v, want %+v", i, h.Rows[i], r)
		}
	}
	if fd, _ := c.Diff(ctx, "bin.png", Staged); !fd.Binary {
		t.Error("binary diff not flagged")
	}
	if fd, _ := c.Diff(ctx, "empty.go", Staged); fd.Binary || len(fd.Hunks) != 0 {
		t.Errorf("empty diff = %+v", fd)
	}
}

func TestHTTPUntrackedDiff(t *testing.T) {
	files := map[string]string{
		"t.txt":   "one\ntwo\r\nthree\n",
		"nonl.go": "solo",
		"e.txt":   "",
		"b.bin":   "ab\x00cd",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/raw", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, files[r.URL.Query().Get("path")])
	})
	c := serve(t, mux)
	ctx := context.Background()

	fd, err := c.Diff(ctx, "t.txt", Untracked)
	if err != nil || len(fd.Hunks) != 1 || len(fd.Hunks[0].Rows) != 3 {
		t.Fatalf("diff = %+v, %v", fd, err)
	}
	if r := fd.Hunks[0].Rows[1]; r != (Row{Add, 0, 2, "two"}) {
		t.Errorf("row = %+v (CR should be stripped)", r)
	}
	if fd, _ := c.Diff(ctx, "nonl.go", Untracked); len(fd.Hunks[0].Rows) != 1 {
		t.Errorf("no-newline file = %+v", fd)
	}
	if fd, _ := c.Diff(ctx, "e.txt", Untracked); len(fd.Hunks) != 0 || fd.Binary {
		t.Errorf("empty file = %+v", fd)
	}
	if fd, _ := c.Diff(ctx, "b.bin", Untracked); !fd.Binary || len(fd.Hunks) != 0 {
		t.Errorf("binary file = %+v", fd)
	}
	big := AllAdded("big", []byte(strings.Repeat("x", 9000)+"\x00"))
	if big.Binary {
		t.Error("a NUL past the probe window must not mark the file binary")
	}
}

func sseEvent(w http.ResponseWriter, name, data string) {
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data)
	w.(http.Flusher).Flush()
}

func TestHTTPSubscribe(t *testing.T) {
	var conns atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/git/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		n := conns.Add(1)
		fmt.Fprint(w, ": comment\n\n")
		sseEvent(w, "metrics", `{}`)
		sseEvent(w, "git-status", fmt.Sprintf(`{"git":true,"branch":"b%d","statuses":{"a.go":"M"}}`, n))
		sseEvent(w, "git-status", `not json`)
		if n == 1 {
			return // drop the stream: the client must reconnect
		}
		<-r.Context().Done()
	})
	old := reconnectDelay
	reconnectDelay = 10 * time.Millisecond
	defer func() { reconnectDelay = old }()
	c := serve(t, mux)

	ctx, cancel := context.WithCancel(context.Background())
	ch, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Each connection: a snapshot, then the malformed event reported as an
	// error. The first connection's clean end is re-dialed without an error.
	for _, branch := range []string{"b1", "b2"} {
		u := next(t, ch)
		if u.Err != nil || u.Snapshot.Branch != branch || len(u.Snapshot.Changes) != 1 {
			t.Fatalf("update = %+v, want branch %s", u, branch)
		}
		if u := next(t, ch); u.Err == nil || !strings.Contains(u.Err.Error(), "bad git-status event") {
			t.Fatalf("malformed event not reported: %+v", u)
		}
	}
	cancel()
	drainClosed(t, ch)
}

func next(t *testing.T, ch <-chan Update) Update {
	t.Helper()
	select {
	case u, ok := <-ch:
		if !ok {
			t.Fatal("stream closed")
		}
		return u
	case <-time.After(3 * time.Second):
		t.Fatal("no update")
	}
	return Update{}
}

// drainClosed reads until the channel closes, failing if it stays open.
func drainClosed(t *testing.T, ch <-chan Update) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("channel not closed after cancel")
		}
	}
}

func TestSubscribeDeliversEventsOverEightMiB(t *testing.T) {
	path := strings.Repeat("p", 9<<20)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/git/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sseEvent(w, "git-status", `{"git":true,"statuses":{"`+path+`":"U"}}`)
		<-r.Context().Done()
	})
	c := serve(t, mux)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u := next(t, ch)
	if u.Err != nil || len(u.Snapshot.Changes) != 1 || len(u.Snapshot.Changes[0].Path) != len(path) {
		t.Fatalf("large event: err=%v changes=%d", u.Err, len(u.Snapshot.Changes))
	}
}

func TestPumpReadErrors(t *testing.T) {
	ctx := context.Background()
	c := NewHTTP("http://x", nil)
	out := make(chan Update, 4)
	frame := "event: git-status\r\ndata: {\"git\":true,\"branch\":\"crlf\"}\r\n\r\n"
	boom := errors.New("connection reset")
	if err := c.pump(ctx, io.MultiReader(strings.NewReader(frame), iotest.ErrReader(boom)), out); !errors.Is(err, boom) {
		t.Fatalf("read error = %v, want %v", err, boom)
	}
	if u := <-out; u.Err != nil || u.Snapshot.Branch != "crlf" {
		t.Fatalf("CRLF frame = %+v", u)
	}
	if err := c.pump(ctx, strings.NewReader(frame), out); err != nil {
		t.Fatalf("clean end = %v", err)
	}
}

func TestSubscribeCancelWhileReconnecting(t *testing.T) {
	var up atomic.Bool
	up.Store(true)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/git/stream", func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			http.Error(w, "down", 503)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sseEvent(w, "git-status", `{"git":true}`)
	})
	old := reconnectDelay
	reconnectDelay = 5 * time.Millisecond
	defer func() { reconnectDelay = old }()
	c := serve(t, mux)
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	up.Store(false) // the stream ended and every redial now fails
	if u := next(t, ch); u.Err != nil {
		t.Fatalf("first update = %+v", u)
	}
	if u := next(t, ch); u.Err == nil || !strings.Contains(u.Err.Error(), "503") {
		t.Fatalf("failed redial not reported: %+v", u)
	}
	time.Sleep(40 * time.Millisecond) // unread failures pile up behind the buffer
	cancel()
	drainClosed(t, ch)
}

func TestPumpStopsWhenConsumerGone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan Update) // unbuffered and never read
	done := make(chan struct{})
	go func() {
		NewHTTP("http://x", nil).pump(ctx, strings.NewReader("event: git-status\ndata: {\"git\":true}\n\n"), out)
		close(done)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pump did not stop")
	}
}

func BenchmarkPayloadSnapshot(b *testing.B) {
	p := statusPayload{Git: true, Statuses: map[string]string{}, Staged: map[string]bool{}, Partial: map[string]bool{}}
	for i := 0; i < 5000; i++ {
		path := fmt.Sprintf("dir%d/file%d.go", i%50, i)
		p.Statuses[path] = "M"
		if i%3 == 0 {
			p.Staged[path] = true
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = p.snapshot()
	}
}

func BenchmarkAllAdded(b *testing.B) {
	data := []byte(strings.Repeat("some line of source code here\n", 20000))
	b.SetBytes(int64(len(data)))
	for i := 0; i < b.N; i++ {
		_ = AllAdded("big.txt", data)
	}
}
