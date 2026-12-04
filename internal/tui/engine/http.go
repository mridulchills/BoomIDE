package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxRaw caps how much of an untracked file is read to synthesize its diff.
const maxRaw = 4 << 20

// reconnectDelay is the pause before Subscribe re-dials a lost stream.
var reconnectDelay = 500 * time.Millisecond

// HTTP is the production Client: it talks to a px0 engine over its JSON API
// (/api/meta, /api/git/refresh, /api/tui/diff, /api/diff, /api/raw,
// /api/git/stream).
type HTTP struct {
	base string
	hc   *http.Client
}

// NewHTTP returns a client for the engine at base (for example
// "http://127.0.0.1:41234"). A nil hc uses a client with no overall timeout,
// since the change stream is long-lived; per-call deadlines come from ctx.
func NewHTTP(base string, hc *http.Client) *HTTP {
	if hc == nil {
		hc = &http.Client{}
	}
	return &HTTP{base: strings.TrimRight(base, "/"), hc: hc}
}

// httpError is a non-200 answer from the engine.
type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return e.msg }

func (h *HTTP) get(ctx context.Context, path string, q url.Values, accept string) (*http.Response, error) {
	u := h.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := h.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &httpError{code: resp.StatusCode, msg: fmt.Sprintf("engine %s: %s %s", path, resp.Status, strings.TrimSpace(string(msg)))}
	}
	return resp, nil
}

func (h *HTTP) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	resp, err := h.get(ctx, path, q, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

// Meta implements Client.
func (h *HTTP) Meta(ctx context.Context) (Meta, error) {
	var m struct {
		Name  string `json:"name"`
		Root  string `json:"root"`
		Git   bool   `json:"git"`
		Ready bool   `json:"ready"`
	}
	if err := h.getJSON(ctx, "/api/meta", nil, &m); err != nil {
		return Meta{}, err
	}
	return Meta{Name: m.Name, Root: m.Root, Git: m.Git, Ready: m.Ready}, nil
}

// statusPayload is the part of the engine's git-status event the UI reads.
type statusPayload struct {
	Git      bool              `json:"git"`
	Statuses map[string]string `json:"statuses"`
	Staged   map[string]bool   `json:"staged"`
	Partial  map[string]bool   `json:"partial"`
	Branch   string            `json:"branch"`
	Ahead    int               `json:"ahead"`
	Behind   int               `json:"behind"`
}

// snapshot converts the engine's per-path maps into grouped changes.
func (p statusPayload) snapshot() Snapshot {
	s := Snapshot{Git: p.Git, Branch: p.Branch, Ahead: p.Ahead, Behind: p.Behind}
	for path, st := range p.Statuses {
		switch {
		case st == "U":
			s.Changes = append(s.Changes, Change{path, Untracked, st})
		case p.Staged[path]:
			s.Changes = append(s.Changes, Change{path, Staged, st})
			if p.Partial[path] {
				s.Changes = append(s.Changes, Change{path, Unstaged, "M"})
			}
		default:
			s.Changes = append(s.Changes, Change{path, Unstaged, st})
		}
	}
	SortChanges(s.Changes)
	return s
}

// Changes implements Client.
func (h *HTTP) Changes(ctx context.Context) (Snapshot, error) {
	var p statusPayload
	if err := h.getJSON(ctx, "/api/git/refresh", nil, &p); err != nil {
		return Snapshot{}, err
	}
	return p.snapshot(), nil
}

// Diff implements Client. The Staged group reads the index against HEAD and
// the Unstaged group the working tree against the index, so a file that was
// staged and then edited shows each half in its own group. An engine without
// those views (404) falls back to the combined working-tree diff.
func (h *HTTP) Diff(ctx context.Context, path string, group Group) (FileDiff, error) {
	if group == Untracked {
		return h.untrackedDiff(ctx, path)
	}
	if group == Staged || group == Unstaged {
		side := map[Group]string{Staged: "staged", Unstaged: "unstaged"}[group]
		fd, err := h.readDiff(ctx, "/api/tui/diff", url.Values{"path": {path}, "side": {side}}, path)
		var he *httpError
		if err == nil || !errors.As(err, &he) || he.code != http.StatusNotFound {
			return fd, err
		}
	}
	return h.readDiff(ctx, "/api/diff", url.Values{"path": {path}}, path)
}

// readDiff fetches a diff endpoint's response and converts its hunks.
func (h *HTTP) readDiff(ctx context.Context, endpoint string, q url.Values, path string) (FileDiff, error) {
	var d struct {
		Diff  string `json:"diff"`
		Hunks []struct {
			OldStart int    `json:"oldStart"`
			NewStart int    `json:"newStart"`
			Section  string `json:"section"`
			Rows     []struct {
				Type    string `json:"type"`
				OldLine int    `json:"oldLine"`
				NewLine int    `json:"newLine"`
				Text    string `json:"text"`
			} `json:"rows"`
		} `json:"hunks"`
	}
	if err := h.getJSON(ctx, endpoint, q, &d); err != nil {
		return FileDiff{}, err
	}
	fd := FileDiff{Path: path, Binary: len(d.Hunks) == 0 && strings.Contains(d.Diff, "Binary files")}
	for _, hk := range d.Hunks {
		out := Hunk{OldStart: hk.OldStart, NewStart: hk.NewStart, Section: hk.Section}
		for _, r := range hk.Rows {
			row := Row{OldLine: r.OldLine, NewLine: r.NewLine, Text: r.Text}
			switch r.Type {
			case "add":
				row.Kind = Add
			case "del":
				row.Kind = Del
			}
			out.Rows = append(out.Rows, row)
		}
		fd.Hunks = append(fd.Hunks, out)
	}
	return fd, nil
}

// untrackedDiff reads the file and presents it as one all-added hunk, since
// git has no diff for a file it does not track.
func (h *HTTP) untrackedDiff(ctx context.Context, path string) (FileDiff, error) {
	resp, err := h.get(ctx, "/api/raw", url.Values{"path": {path}}, "")
	if err != nil {
		return FileDiff{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRaw))
	if err != nil {
		return FileDiff{}, err
	}
	return AllAdded(path, data), nil
}

// AllAdded builds the diff of a file that has no previous version.
func AllAdded(path string, data []byte) FileDiff {
	fd := FileDiff{Path: path}
	probe := data
	if len(probe) > 8000 {
		probe = probe[:8000]
	}
	if bytes.IndexByte(probe, 0) >= 0 {
		fd.Binary = true
		return fd
	}
	if len(data) == 0 {
		return fd
	}
	text := strings.TrimSuffix(string(data), "\n")
	lines := strings.Split(text, "\n")
	hunk := Hunk{OldStart: 0, NewStart: 1, Rows: make([]Row, len(lines))}
	for i, l := range lines {
		hunk.Rows[i] = Row{Kind: Add, NewLine: i + 1, Text: strings.TrimSuffix(l, "\r")}
	}
	fd.Hunks = []Hunk{hunk}
	return fd
}

// Subscribe implements Client over /api/git/stream (Server-Sent Events). The
// engine sends the current status on connect and again whenever it changes.
// A lost stream is re-dialed until ctx ends; read and dial failures are sent
// as errors along the way.
func (h *HTTP) Subscribe(ctx context.Context) (<-chan Update, error) {
	resp, err := h.get(ctx, "/api/git/stream", nil, "text/event-stream")
	if err != nil {
		return nil, err
	}
	out := make(chan Update, 1)
	go func() {
		defer close(out)
		for {
			err = h.pump(ctx, resp.Body, out)
			resp.Body.Close()
			for {
				if ctx.Err() != nil {
					return
				}
				if err != nil && !send(ctx, out, Update{Err: fmt.Errorf("change stream: %w", err)}) {
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(reconnectDelay):
				}
				if resp, err = h.get(ctx, "/api/git/stream", nil, "text/event-stream"); err == nil {
					break
				}
			}
		}
	}()
	return out, nil
}

// send delivers u unless ctx ends first.
func send(ctx context.Context, out chan<- Update, u Update) bool {
	select {
	case out <- u:
		return true
	case <-ctx.Done():
		return false
	}
}

// pump reads SSE frames from r, forwarding each git-status event, until the
// stream ends (nil), a read fails (its error) or ctx ends. Lines have no
// length limit, since one event carries the whole status.
func (h *HTTP) pump(ctx context.Context, r io.Reader, out chan<- Update) error {
	br := bufio.NewReader(r)
	var event string
	var data []string
	for {
		line, err := br.ReadString('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		switch {
		case line == "":
			if event == "git-status" && len(data) > 0 {
				var p statusPayload
				var u Update
				if err := json.Unmarshal([]byte(strings.Join(data, "\n")), &p); err != nil {
					u.Err = fmt.Errorf("change stream: bad git-status event: %w", err)
				} else {
					u.Snapshot = p.snapshot()
				}
				if !send(ctx, out, u) {
					return nil
				}
			}
			event, data = "", nil
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[len("event:"):])
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(line[len("data:"):], " "))
		}
	}
}

var _ Client = (*HTTP)(nil)
