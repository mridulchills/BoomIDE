package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// prCallTimeout bounds one PR call; the engine itself talks to the forge with
// its own 15 s and 30 s limits.
const prCallTimeout = 45 * time.Second

// PRHTTP is the production PRAPI. It speaks px0's existing pull request JSON
// API (/api/pr/*, /api/meta) plus /api/tui/pr/list for the open-PR list.
type PRHTTP struct {
	base string
	hc   *http.Client
}

// NewPRHTTP returns a PRAPI for the engine at base. A nil hc uses a plain
// client; per-call limits come from the context and prCallTimeout.
func NewPRHTTP(base string, hc *http.Client) *PRHTTP {
	if hc == nil {
		hc = &http.Client{}
	}
	return &PRHTTP{base: strings.TrimRight(base, "/"), hc: hc}
}

// call performs one request and decodes a JSON reply into out when out is
// non-nil. Writes carry the Origin header the engine requires of every
// request that changes something. A non-200 reply becomes an error holding
// the engine's own message, which is the forge's reason.
func (p *PRHTTP) call(ctx context.Context, method, path string, q url.Values, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, prCallTimeout)
	defer cancel()
	u := p.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", p.base)
	}
	resp, err := p.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", errorText(resp))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// errorText extracts the engine's error message: its JSON {"error": "..."}
// reply, or the status line when the body is something else.
func errorText(resp *http.Response) string {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if s := bodyErrorText(raw); s != "" {
		return s
	}
	return resp.Status
}

// bodyErrorText is errorText for a body already read: the JSON error message
// or the trimmed body, empty when there is neither.
func bodyErrorText(raw []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error != "" {
		return StripControl(e.Error)
	}
	return StripControl(strings.TrimSpace(string(raw)))
}

// List implements PRAPI.
func (p *PRHTTP) List(ctx context.Context) (PRList, error) {
	var r struct {
		PRs []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
			Author string `json:"author"`
			URL    string `json:"url"`
			Draft  bool   `json:"draft"`
			Review string `json:"review"`
		} `json:"prs"`
		More bool `json:"more"`
	}
	if err := p.call(ctx, http.MethodGet, "/api/tui/pr/list", nil, nil, &r); err != nil {
		return PRList{}, err
	}
	out := PRList{PRs: make([]PRSummary, len(r.PRs)), More: r.More}
	for i, x := range r.PRs {
		out.PRs[i] = PRSummary{x.Number, StripControl(x.Title), StripControl(x.Author), StripControl(x.URL), x.Draft, StripControl(x.Review)}
	}
	return out, nil
}

// Info implements PRAPI.
func (p *PRHTTP) Info(ctx context.Context) (PRInfo, error) {
	var r struct {
		Number      int    `json:"number"`
		Title       string `json:"title"`
		Author      string `json:"author"`
		Base        string `json:"base"`
		Head        string `json:"head"`
		HeadOwner   string `json:"headOwner"`
		State       string `json:"state"`
		Merged      bool   `json:"merged"`
		WriteAccess bool   `json:"writeAccess"`
		ReadOnly    bool   `json:"readOnly"`
		Warning     string `json:"diffBaseWarning"`
		HeadSHA     string `json:"headSHA"`
		URL         string `json:"url"`
	}
	if err := p.call(ctx, http.MethodGet, "/api/pr/meta", nil, nil, &r); err != nil {
		return PRInfo{}, err
	}
	return PRInfo{Number: r.Number, Title: StripControl(r.Title), Author: StripControl(r.Author), URL: StripControl(r.URL),
		Base: StripControl(r.Base), Head: StripControl(r.Head), HeadOwner: StripControl(r.HeadOwner), HeadSHA: StripControl(r.HeadSHA), State: StripControl(r.State),
		Merged: r.Merged, ReadOnly: r.ReadOnly, WriteAccess: r.WriteAccess, Warning: StripControl(r.Warning)}, nil
}

// Forge implements PRAPI.
func (p *PRHTTP) Forge(ctx context.Context) (PRForge, error) {
	var r struct {
		Forge *struct {
			Info struct {
				Label     string `json:"label"`
				TokenHint string `json:"tokenHint"`
			} `json:"info"`
			HasToken bool   `json:"hasToken"`
			Source   string `json:"source"`
			Setup    struct {
				CLI string `json:"cli"`
			} `json:"setup"`
		} `json:"forge"`
	}
	if err := p.call(ctx, http.MethodGet, "/api/meta", nil, nil, &r); err != nil {
		return PRForge{}, err
	}
	if r.Forge == nil {
		return PRForge{}, fmt.Errorf("this repository is not on a forge BoomIDE knows")
	}
	f := r.Forge
	return PRForge{Label: f.Info.Label, HasToken: f.HasToken, Source: f.Source, Hint: f.Info.TokenHint, CLI: f.Setup.CLI}, nil
}

// Comments implements PRAPI.
func (p *PRHTTP) Comments(ctx context.Context) ([]PRComment, error) {
	var r struct {
		Review []struct {
			ID         int64  `json:"id"`
			Path       string `json:"path"`
			Line       int    `json:"line"`
			Side       string `json:"side"`
			InReplyTo  int64  `json:"inReplyTo"`
			Outdated   bool   `json:"outdated"`
			Commit     string `json:"commitId"`
			OrigCommit string `json:"originalCommitId"`
			OrigLine   int    `json:"originalLine"`
			Author     string `json:"author"`
			Body       string `json:"body"`
			URL        string `json:"url"`
		} `json:"reviewComments"`
	}
	if err := p.call(ctx, http.MethodGet, "/api/pr/existing-comments", nil, nil, &r); err != nil {
		return nil, err
	}
	out := make([]PRComment, len(r.Review))
	for i, c := range r.Review {
		out[i] = PRComment{ID: c.ID, Path: StripControl(c.Path), Line: c.Line, Old: strings.EqualFold(c.Side, "LEFT"), Outdated: c.Outdated,
			Commit: StripControl(c.Commit), OriginalCommit: StripControl(c.OrigCommit), OriginalLine: c.OrigLine,
			ReplyTo: c.InReplyTo, Author: StripControl(c.Author), Body: StripControl(c.Body), URL: StripControl(c.URL)}
	}
	return out, nil
}

type draftJSON struct {
	ID   int64  `json:"id,omitempty"`
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side"`
	Body string `json:"body"`
}

func (d draftJSON) draft() PRDraft {
	return PRDraft{ID: d.ID, Path: StripControl(d.Path), Line: d.Line, Old: strings.EqualFold(d.Side, "LEFT"), Body: StripControl(d.Body)}
}

// Drafts implements PRAPI.
func (p *PRHTTP) Drafts(ctx context.Context) ([]PRDraft, error) {
	var r struct {
		Comments []draftJSON `json:"comments"`
	}
	if err := p.call(ctx, http.MethodGet, "/api/pr/comments", nil, nil, &r); err != nil {
		return nil, err
	}
	out := make([]PRDraft, len(r.Comments))
	for i, c := range r.Comments {
		out[i] = c.draft()
	}
	return out, nil
}

// AddDraft implements PRAPI.
func (p *PRHTTP) AddDraft(ctx context.Context, d PRDraft) (PRDraft, error) {
	side := "RIGHT"
	if d.Old {
		side = "LEFT"
	}
	var r draftJSON
	err := p.call(ctx, http.MethodPost, "/api/pr/comments", nil, draftJSON{Path: d.Path, Line: d.Line, Side: side, Body: d.Body}, &r)
	if err != nil {
		return PRDraft{}, err
	}
	return r.draft(), nil
}

// DeleteDraft implements PRAPI.
func (p *PRHTTP) DeleteDraft(ctx context.Context, id int64) error {
	return p.call(ctx, http.MethodPost, "/api/pr/comments/delete", url.Values{"id": {strconv.FormatInt(id, 10)}}, struct{}{}, nil)
}

// Submit implements PRAPI.
func (p *PRHTTP) Submit(ctx context.Context, verdict, body string) error {
	return p.call(ctx, http.MethodPost, "/api/pr/submit", nil, map[string]string{"event": verdict, "body": body}, nil)
}

// MergeStatus implements PRAPI.
func (p *PRHTTP) MergeStatus(ctx context.Context) (PRMergeStatus, error) {
	var r struct {
		Status struct {
			State   string   `json:"state"`
			Reason  string   `json:"reason"`
			Methods []string `json:"methods"`
		} `json:"status"`
		CanMerge   bool                         `json:"canMerge"`
		Stale      bool                         `json:"stale"`
		Rewritten  bool                         `json:"rewritten"`
		InProgress string                       `json:"inProgress"`
		Base       string                       `json:"base"`
		Defaults   map[string]map[string]string `json:"defaults"`
	}
	if err := p.call(ctx, http.MethodGet, "/api/pr/merge-status", nil, nil, &r); err != nil {
		return PRMergeStatus{}, err
	}
	st := PRMergeStatus{State: r.Status.State, Reason: StripControl(r.Status.Reason), Methods: r.Status.Methods, CanMerge: r.CanMerge,
		Stale: r.Stale, Rewritten: r.Rewritten, InProgress: r.InProgress, Base: StripControl(r.Base), Defaults: map[string]MergeText{}}
	for m, d := range r.Defaults {
		st.Defaults[m] = MergeText{Title: StripControl(d["title"]), Message: StripControl(d["message"])}
	}
	return st, nil
}

// Merge implements PRAPI.
func (p *PRHTTP) Merge(ctx context.Context, method string, msg MergeText) error {
	return p.call(ctx, http.MethodPost, "/api/pr/merge", nil,
		map[string]string{"method": method, "title": msg.Title, "message": msg.Message}, nil)
}

var _ PRAPI = (*PRHTTP)(nil)
