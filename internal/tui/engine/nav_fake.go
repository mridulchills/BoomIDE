package engine

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// NavFake is an in-memory Navigator for tests. Files maps a path to its lines
// (plain text; File returns them unchanged, so a test can embed token markup,
// and their text without markup as Raw).
type NavFake struct {
	mu    sync.Mutex
	Files map[string][]string

	FindDelay   time.Duration // each Find waits this long (or until ctx ends)
	FindErr     error
	SearchErr   error
	FileErr     error
	Indexing    bool
	FindQueries []string // every query Find received, in order
	FileCalls   [][2]int // start, count of every File call

	// Defs answers Definition: the key is "Word" or "Qual.Word"; the
	// qualified form is tried first. DefQueries records every call.
	Defs       map[string]DefResponse
	DefErr     error
	DefDelay   time.Duration
	DefQueries []DefQuery
}

// NewNavFake returns a NavFake serving files.
func NewNavFake(files map[string][]string) *NavFake { return &NavFake{Files: files} }

var markup = regexp.MustCompile(`</?i( class=[a-z]+)?>`)

func (f *NavFake) paths() []string {
	ps := make([]string, 0, len(f.Files))
	for p := range f.Files {
		ps = append(ps, p)
	}
	sort.Strings(ps)
	return ps
}

// Find implements Navigator: paths containing the query's letters in order,
// shorter paths first.
func (f *NavFake) Find(ctx context.Context, query string, limit int) (FindResponse, error) {
	f.mu.Lock()
	f.FindQueries = append(f.FindQueries, query)
	delay, err, indexing := f.FindDelay, f.FindErr, f.Indexing
	paths := f.paths()
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return FindResponse{}, ctx.Err()
		}
	}
	if err != nil {
		return FindResponse{}, err
	}
	out := FindResponse{Indexing: indexing}
	for _, p := range paths {
		if pos, ok := subsequence(strings.ToLower(p), strings.ToLower(strings.ReplaceAll(query, " ", ""))); ok {
			out.Results = append(out.Results, FindResult{Path: p, Name: p[strings.LastIndex(p, "/")+1:], Pos: pos})
		}
	}
	sort.SliceStable(out.Results, func(i, j int) bool { return len(out.Results[i].Path) < len(out.Results[j].Path) })
	if limit > 0 && len(out.Results) > limit {
		out.Results = out.Results[:limit]
	}
	return out, nil
}

func subsequence(s, q string) ([]int, bool) {
	var pos []int
	i := 0
	for j := 0; j < len(s) && i < len(q); j++ {
		if s[j] == q[i] {
			pos = append(pos, j)
			i++
		}
	}
	return pos, i == len(q)
}

// Search implements Navigator over the fake files: substring, or regexp when
// opts.Regex is set (a bad pattern is an *InvalidQueryError).
func (f *NavFake) Search(_ context.Context, o SearchOpts) (SearchResponse, error) {
	f.mu.Lock()
	err := f.SearchErr
	paths := f.paths()
	f.mu.Unlock()
	if err != nil {
		return SearchResponse{}, err
	}
	if o.Query == "" {
		return SearchResponse{}, nil
	}
	pat := o.Query
	if !o.Regex {
		pat = regexp.QuoteMeta(pat)
	}
	if o.Word {
		pat = `\b` + pat + `\b`
	}
	if !o.Case {
		pat = "(?i)" + pat
	}
	re, rerr := regexp.Compile(pat)
	if rerr != nil {
		return SearchResponse{}, &InvalidQueryError{Msg: rerr.Error()}
	}
	var out SearchResponse
	for _, p := range paths {
		fh := FileHits{Path: p}
		for i, line := range f.Files[p] {
			line = markup.ReplaceAllString(line, "") // search sees the file's text, not its token markup
			if loc := re.FindStringIndex(line); loc != nil {
				fh.Hits = append(fh.Hits, Hit{Line: i + 1, Pre: line[:loc[0]], Mid: line[loc[0]:loc[1]], Post: line[loc[1]:]})
			}
		}
		if len(fh.Hits) > 0 {
			out.Files = append(out.Files, fh)
			out.Total += len(fh.Hits)
		}
	}
	return out, nil
}

// File implements Navigator.
func (f *NavFake) File(_ context.Context, path string, start, count int) (FileChunk, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.FileCalls = append(f.FileCalls, [2]int{start, count})
	if f.FileErr != nil {
		return FileChunk{}, f.FileErr
	}
	lines, ok := f.Files[path]
	if !ok {
		return FileChunk{}, fmt.Errorf("no such file %s", path)
	}
	start = min(max(start, 0), len(lines))
	end := min(start+count, len(lines))
	raw := make([]string, 0, end-start)
	for _, l := range lines[start:end] {
		raw = append(raw, html.UnescapeString(markup.ReplaceAllString(l, "")))
	}
	return FileChunk{Path: path, Total: len(lines), Start: start, Lines: append([]string(nil), lines[start:end]...), Raw: raw}, nil
}

// DefCalls returns a copy of every DefQuery received so far.
func (f *NavFake) DefCalls() []DefQuery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]DefQuery(nil), f.DefQueries...)
}

// FileCallCount is how many File calls were made so far.
func (f *NavFake) FileCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.FileCalls)
}

// Definition implements Definer from the Defs table.
func (f *NavFake) Definition(ctx context.Context, q DefQuery) (DefResponse, error) {
	f.mu.Lock()
	f.DefQueries = append(f.DefQueries, q)
	err, delay := f.DefErr, f.DefDelay
	r, ok := f.Defs[q.Qual+"."+q.Word]
	if !ok {
		r = f.Defs[q.Word]
	}
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return DefResponse{}, ctx.Err()
		}
	}
	return r, err
}

var (
	_ Navigator = (*NavFake)(nil)
	_ Definer   = (*NavFake)(nil)
)
