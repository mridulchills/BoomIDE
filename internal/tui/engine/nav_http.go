package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// navGet fetches a JSON endpoint and returns its body and status, leaving the
// caller to interpret non-200 answers (a bad regex is a 400 with a reason).
func (h *HTTP) navGet(ctx context.Context, path string, q url.Values) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := h.hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return body, resp.StatusCode, err
}

// errorText pulls the message out of the engine's {"error": "..."} answer.
func errorText(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return e.Error
	}
	return strings.TrimSpace(string(body))
}

// Find implements Navigator over /api/find.
func (h *HTTP) Find(ctx context.Context, query string, limit int) (FindResponse, error) {
	body, status, err := h.navGet(ctx, "/api/find", url.Values{"q": {query}, "limit": {strconv.Itoa(limit)}})
	if err != nil {
		return FindResponse{}, err
	}
	if status != http.StatusOK {
		return FindResponse{}, &StatusError{Path: "/api/find", Status: status, Msg: errorText(body)}
	}
	var r struct {
		Results []struct {
			Path string `json:"path"`
			Name string `json:"name"`
			Pos  []int  `json:"pos"`
		} `json:"results"`
		Indexing bool `json:"indexing"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return FindResponse{}, err
	}
	out := FindResponse{Indexing: r.Indexing, Results: make([]FindResult, len(r.Results))}
	for i, x := range r.Results {
		out.Results[i] = FindResult{Path: x.Path, Name: x.Name, Pos: x.Pos}
	}
	return out, nil
}

// Search implements Navigator over /api/search.
func (h *HTTP) Search(ctx context.Context, o SearchOpts) (SearchResponse, error) {
	q := url.Values{"q": {o.Query}}
	for k, on := range map[string]bool{"re": o.Regex, "case": o.Case, "word": o.Word} {
		if on {
			q.Set(k, "1")
		}
	}
	if o.Glob != "" {
		q.Set("glob", o.Glob)
	}
	body, status, err := h.navGet(ctx, "/api/search", q)
	if err != nil {
		return SearchResponse{}, err
	}
	switch status {
	case http.StatusOK:
	case http.StatusBadRequest:
		return SearchResponse{}, &InvalidQueryError{Msg: errorText(body)}
	default:
		return SearchResponse{}, &StatusError{Path: "/api/search", Status: status, Msg: errorText(body)}
	}
	var r struct {
		Results []struct {
			Path    string `json:"path"`
			Matches []struct {
				Line int    `json:"line"`
				Pre  string `json:"pre"`
				Mid  string `json:"mid"`
				Post string `json:"post"`
			} `json:"matches"`
		} `json:"results"`
		Total     int  `json:"total"`
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return SearchResponse{}, err
	}
	out := SearchResponse{Total: r.Total, Truncated: r.Truncated}
	for _, f := range r.Results {
		fh := FileHits{Path: f.Path}
		for _, m := range f.Matches {
			fh.Hits = append(fh.Hits, Hit{Line: m.Line, Pre: m.Pre, Mid: m.Mid, Post: m.Post})
		}
		out.Files = append(out.Files, fh)
	}
	return out, nil
}

// File implements Navigator over /api/file.
func (h *HTTP) File(ctx context.Context, path string, start, count int) (FileChunk, error) {
	body, status, err := h.navGet(ctx, "/api/file", url.Values{
		"path": {path}, "start": {strconv.Itoa(start)}, "count": {strconv.Itoa(count)}, "raw": {"1"},
	})
	if err != nil {
		return FileChunk{}, err
	}
	switch status {
	case http.StatusOK:
	case http.StatusUnsupportedMediaType:
		return FileChunk{}, &UnsupportedError{Msg: errorText(body)}
	default:
		return FileChunk{}, &StatusError{Path: "/api/file", Status: status, Msg: errorText(body)}
	}
	var r struct {
		Path    string   `json:"path"`
		Lang    string   `json:"lang"`
		Total   int      `json:"total"`
		Start   int      `json:"start"`
		Lines   []string `json:"lines"`
		Raw     []string `json:"raw"`
		Deleted bool     `json:"deleted"`
		Image   bool     `json:"image"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return FileChunk{}, err
	}
	return FileChunk{Path: r.Path, Lang: r.Lang, Total: r.Total, Start: r.Start, Lines: r.Lines, Raw: r.Raw, Deleted: r.Deleted, Image: r.Image}, nil
}

// StatusError is an engine answer other than success.
type StatusError struct {
	Path   string
	Status int
	Msg    string
}

func (e *StatusError) Error() string {
	return "engine " + e.Path + ": " + strconv.Itoa(e.Status) + " " + e.Msg
}

var _ Navigator = (*HTTP)(nil)
