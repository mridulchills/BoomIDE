package main

import (
	"context"
	"errors"
	"os"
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
