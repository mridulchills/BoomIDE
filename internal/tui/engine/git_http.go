package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// jobPoll is how often SuggestMessage re-reads the agent job.
var jobPoll = 400 * time.Millisecond

// post sends a JSON POST the way the browser does: the engine refuses state
// changes whose Origin is not its own address.
func (h *HTTP) post(ctx context.Context, path string, body, out any) error {
	var buf bytes.Buffer
	if body == nil {
		body = struct{}{}
	}
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.base+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", h.base)
	resp, err := h.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return errors.New(errorText(data, resp.Status))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// errorText pulls the message out of the engine's {"error": ...} body, falling
// back to the raw text, then to the status line.
func errorText(body []byte, status string) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && strings.TrimSpace(e.Error) != "" {
		return strings.TrimSpace(e.Error)
	}
	if t := strings.TrimSpace(string(body)); t != "" {
		return t
	}
	return status
}

// Stage implements Git.
func (h *HTTP) Stage(ctx context.Context, path string) error {
	return h.post(ctx, "/api/git/stage", map[string]string{"path": path}, nil)
}

// Unstage implements Git.
func (h *HTTP) Unstage(ctx context.Context, path string) error {
	return h.post(ctx, "/api/git/unstage", map[string]string{"path": path}, nil)
}

// ApplyHunk implements Git.
func (h *HTTP) ApplyHunk(ctx context.Context, path, hunk string, action HunkAction) error {
	return h.post(ctx, "/api/git/hunk", map[string]string{"path": path, "hunk": hunk, "action": string(action)}, nil)
}

// Commit implements Git.
func (h *HTTP) Commit(ctx context.Context, message string) error {
	return h.post(ctx, "/api/tui/commit", map[string]string{"message": message}, nil)
}

// Push implements Git. The engine never forces outside a PR session, and the
// terminal UI never starts one.
func (h *HTTP) Push(ctx context.Context) error {
	return h.post(ctx, "/api/git/push", nil, nil)
}

// Pull implements Git.
func (h *HTTP) Pull(ctx context.Context) (string, error) {
	var r struct {
		Message string `json:"message"`
	}
	if err := h.post(ctx, "/api/git/pull", nil, &r); err != nil {
		return "", err
	}
	return r.Message, nil
}

// SuggestMessage implements Git: it starts the engine's commit-message agent
// job and polls it to completion.
func (h *HTTP) SuggestMessage(ctx context.Context) (string, error) {
	var job struct {
		ID int64 `json:"id"`
	}
	if err := h.post(ctx, "/api/tui/commit-message", nil, &job); err != nil {
		return "", err
	}
	for {
		var j struct {
			Idle    bool   `json:"idle"`
			Running bool   `json:"running"`
			Error   string `json:"error"`
			Harness string `json:"harness"`
			Stdout  string `json:"stdout"`
			Log     string `json:"log"`
		}
		if err := h.getJSON(ctx, "/api/agent/job", url.Values{"id": {fmt.Sprint(job.ID)}}, &j); err != nil {
			return "", err
		}
		switch {
		case j.Idle:
			return "", errors.New("the message job was lost")
		case j.Running:
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(jobPoll):
			}
			continue
		case j.Error != "":
			who := j.Harness
			if who == "" {
				who = "agent"
			}
			return "", fmt.Errorf("%s: %s", who, j.Error)
		}
		msg := CleanMessage(j.Stdout)
		if msg == "" {
			msg = CleanMessage(j.Log)
		}
		if msg == "" {
			return "", errors.New("the agent returned an empty message")
		}
		return msg, nil
	}
}

var (
	fenceRe  = regexp.MustCompile("(?s)```[a-zA-Z0-9_-]*\r?\n(.*?)\r?\n```")
	fence2Re = regexp.MustCompile("(?s)^```(.*?)```$")
)

// CleanMessage strips what agents wrap a commit message in: a code fence or a
// pair of quotes.
func CleanMessage(text string) string {
	t := strings.TrimSpace(text)
	if m := fenceRe.FindStringSubmatch(t); m != nil {
		t = strings.TrimSpace(m[1])
	} else if m := fence2Re.FindStringSubmatch(t); m != nil {
		t = strings.TrimSpace(m[1])
	}
	if len(t) >= 2 && (t[0] == '"' && t[len(t)-1] == '"' || t[0] == '\'' && t[len(t)-1] == '\'') {
		t = strings.TrimSpace(t[1 : len(t)-1])
	}
	return t
}

// Unpushed implements Git.
func (h *HTTP) Unpushed(ctx context.Context) (Unpushed, error) {
	var r struct {
		Upstream string `json:"upstream"`
		Commits  []struct {
			Hash    string `json:"hash"`
			Short   string `json:"short"`
			Subject string `json:"subject"`
			Author  string `json:"author"`
			Date    string `json:"date"`
		} `json:"commits"`
	}
	if err := h.getJSON(ctx, "/api/unpushed", url.Values{"limit": {"200"}}, &r); err != nil {
		return Unpushed{}, err
	}
	u := Unpushed{Upstream: r.Upstream}
	for _, c := range r.Commits {
		u.Commits = append(u.Commits, Commit{c.Hash, c.Short, c.Subject, c.Author, c.Date})
	}
	return u, nil
}

type commitFileJSON struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	From   string `json:"from"`
	Add    int    `json:"add"`
	Del    int    `json:"del"`
	Binary bool   `json:"binary"`
}

func commitFiles(in []commitFileJSON) []CommitFile {
	out := make([]CommitFile, len(in))
	for i, f := range in {
		out[i] = CommitFile(f)
	}
	return out
}

// CommitFiles implements Git.
func (h *HTTP) CommitFiles(ctx context.Context, sha string) ([]CommitFile, error) {
	var r struct {
		Files []commitFileJSON `json:"files"`
	}
	if err := h.getJSON(ctx, "/api/commitfiles", url.Values{"sha": {sha}}, &r); err != nil {
		return nil, err
	}
	return commitFiles(r.Files), nil
}

// CommitInfo implements Git.
func (h *HTTP) CommitInfo(ctx context.Context, sha string) (CommitInfo, error) {
	var r struct {
		Hash       string `json:"hash"`
		Short      string `json:"short"`
		Subject    string `json:"subject"`
		Message    string `json:"message"`
		Author     string `json:"author"`
		Date       string `json:"date"`
		Files      int    `json:"files"`
		Insertions int    `json:"insertions"`
		Deletions  int    `json:"deletions"`
	}
	if err := h.getJSON(ctx, "/api/commitdetail", url.Values{"sha": {sha}}, &r); err != nil {
		return CommitInfo{}, err
	}
	return CommitInfo(r), nil
}

// CommitDiff implements Git: the change the commit made to path.
func (h *HTTP) CommitDiff(ctx context.Context, sha, path string) (FileDiff, error) {
	return h.readDiff(ctx, "/api/diff", url.Values{"path": {path}, "ref": {sha}}, path)
}

// Branch implements Git.
func (h *HTTP) Branch(ctx context.Context) (Branch, error) {
	var r struct {
		Available bool             `json:"available"`
		Reason    string           `json:"reason"`
		Branch    string           `json:"branch"`
		Base      string           `json:"base"`
		MergeBase string           `json:"mergeBase"`
		Head      string           `json:"head"`
		Files     []commitFileJSON `json:"files"`
	}
	if err := h.getJSON(ctx, "/api/tui/branch", nil, &r); err != nil {
		return Branch{}, err
	}
	return Branch{Available: r.Available, Reason: r.Reason, Name: r.Branch, Base: r.Base,
		MergeBase: r.MergeBase, Head: r.Head, Files: commitFiles(r.Files)}, nil
}

// BranchDiff implements Git.
func (h *HTTP) BranchDiff(ctx context.Context, b Branch, path string) (FileDiff, error) {
	return h.readDiff(ctx, "/api/diff", url.Values{"path": {path}, "base": {b.MergeBase}, "ref": {b.Head}}, path)
}

var _ Git = (*HTTP)(nil)
