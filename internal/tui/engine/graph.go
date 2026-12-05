package engine

import (
	"context"
	"errors"
	"net/url"
)

// GraphCommit is one commit of the branch graph.
type GraphCommit struct {
	Hash     string // full SHA
	Short    string
	Subject  string
	Author   string
	Date     string // relative, "2 hours ago"
	Merge    bool   // more than one parent
	Unpushed bool   // not on the upstream branch; always false without one
	Parents  []string
	Class    Class // whose history the commit belongs to
	Incoming bool  // a base commit the branch does not have
}

// Class says whose history a graph commit belongs to, which is what colours
// its lane.
type Class string

// The commit classes.
const (
	ClassHead   Class = "head"   // the branch's own commits, not on the base
	ClassBase   Class = "base"   // reachable from the base: its new commits and the history under the merge-base
	ClassRemote Class = "remote" // only the upstream has it
)

// Commit returns the commit as the commit lists show it.
func (c GraphCommit) Commit() Commit {
	return Commit{Hash: c.Hash, Short: c.Short, Subject: c.Subject, Author: c.Author, Date: c.Date}
}

// Graph is the current branch drawn against its base: the branch's commits
// since the merge-base, the base's commits the branch lacks, the upstream's
// own commits and the base's history under the merge-base, newest first, with
// how far the branch and the base have moved apart and how the branch stands
// against its upstream.
type Graph struct {
	Available bool   // false when there is nothing to draw; see Reason
	Reason    string // why not available
	Name      string // current branch, "HEAD" when detached
	Head      string // full SHA
	Base      string // the ref compared with, e.g. "origin/main"
	BaseHead  string // full SHA of Base
	MergeBase string // full SHA
	Ahead     int    // commits on the branch that the base does not have
	Behind    int    // commits on the base that the branch does not have
	Upstream  string // tracking branch, "" when none
	UpHead    string // full SHA of Upstream, "" when none
	UpAhead   int    // commits the branch has that Upstream does not
	UpBehind  int    // commits Upstream has that the branch does not
	Commits   []GraphCommit
	More      int // the branch's commits past its listed ones (Ahead minus them); the base's are Behind minus its Incoming ones
}

// BaseOption is a branch the current branch could be based on.
type BaseOption struct {
	Ref    string
	Ahead  int // commits the current branch has that Ref does not
	Behind int // commits Ref has that the current branch does not
}

// Bases lists the branches that can be the base, best first.
type Bases struct {
	Branch  string // the current branch
	Current string // the base in use
	Chosen  bool   // Current is the reviewer's choice, not the automatic one
	Options []BaseOption
}

// CommitSource reads the commit graph and the files of a commit. The terminal
// UI's graph panel depends on it alone, so a client that follows the engine
// (local workspace or pull request) can serve it without the git actions.
type CommitSource interface {
	// Graph reads the branch graph.
	Graph(ctx context.Context) (Graph, error)
	// CommitFiles lists what one commit changed, CommitInfo describes it and
	// CommitDiff reads one file's diff in it.
	CommitFiles(ctx context.Context, sha string) ([]CommitFile, error)
	CommitInfo(ctx context.Context, sha string) (CommitInfo, error)
	CommitDiff(ctx context.Context, sha, path string) (FileDiff, error)
	// Bases lists the branches the graph's base can be. SetBase chooses one
	// for the current branch for the session; "" returns to the automatic
	// choice. A pull request's base is fixed and both fail there.
	Bases(ctx context.Context) (Bases, error)
	SetBase(ctx context.Context, ref string) error
}

// Bases implements CommitSource.
func (h *HTTP) Bases(ctx context.Context) (Bases, error) {
	var r struct {
		Branch  string `json:"branch"`
		Current string `json:"current"`
		Chosen  bool   `json:"chosen"`
		Bases   []struct {
			Ref    string `json:"ref"`
			Ahead  int    `json:"ahead"`
			Behind int    `json:"behind"`
		} `json:"bases"`
	}
	if err := h.getJSON(ctx, "/api/tui/bases", nil, &r); err != nil {
		return Bases{}, err
	}
	b := Bases{Branch: r.Branch, Current: r.Current, Chosen: r.Chosen}
	for _, o := range r.Bases {
		b.Options = append(b.Options, BaseOption(o))
	}
	return b, nil
}

// SetBase implements CommitSource.
func (h *HTTP) SetBase(ctx context.Context, ref string) error {
	return h.post(ctx, "/api/tui/bases", map[string]string{"base": ref}, nil)
}

// Graph implements CommitSource.
func (h *HTTP) Graph(ctx context.Context) (Graph, error) {
	var r struct {
		Available bool   `json:"available"`
		Reason    string `json:"reason"`
		Branch    string `json:"branch"`
		Head      string `json:"head"`
		Base      string `json:"base"`
		BaseHead  string `json:"baseHead"`
		MergeBase string `json:"mergeBase"`
		Ahead     int    `json:"ahead"`
		Behind    int    `json:"behind"`
		Upstream  string `json:"upstream"`
		UpHead    string `json:"upstreamHead"`
		UpAhead   int    `json:"upstreamAhead"`
		UpBehind  int    `json:"upstreamBehind"`
		More      int    `json:"more"`
		Commits   []struct {
			Hash     string   `json:"hash"`
			Short    string   `json:"short"`
			Subject  string   `json:"subject"`
			Author   string   `json:"author"`
			Date     string   `json:"date"`
			Merge    bool     `json:"merge"`
			Unpushed bool     `json:"unpushed"`
			Parents  []string `json:"parents"`
			Class    Class    `json:"class"`
			Incoming bool     `json:"incoming"`
		} `json:"commits"`
	}
	if err := h.getJSON(ctx, "/api/tui/graph", url.Values{"limit": {"100"}}, &r); err != nil {
		return Graph{}, err
	}
	g := Graph{Available: r.Available, Reason: r.Reason, Name: r.Branch, Head: r.Head, Base: r.Base,
		BaseHead: r.BaseHead, MergeBase: r.MergeBase, Ahead: r.Ahead, Behind: r.Behind,
		Upstream: r.Upstream, UpHead: r.UpHead, UpAhead: r.UpAhead, UpBehind: r.UpBehind, More: r.More}
	for _, c := range r.Commits {
		g.Commits = append(g.Commits, GraphCommit(c))
	}
	return g, nil
}

var _ CommitSource = (*HTTP)(nil)

// ErrNoGraph is what a Switch answers while its client cannot draw a graph, so
// the panel can stop showing the previous engine's.
var ErrNoGraph = errors.New("this engine cannot draw a branch graph")

func (s *Switch) source() (CommitSource, error) {
	if c, ok := s.Current().(CommitSource); ok {
		return c, nil
	}
	return nil, ErrNoGraph
}

// Graph implements CommitSource by forwarding to the current client, so the
// graph follows the UI between the local workspace and a pull request.
func (s *Switch) Graph(ctx context.Context) (Graph, error) {
	c, err := s.source()
	if err != nil {
		return Graph{}, err
	}
	return c.Graph(ctx)
}

// CommitFiles implements CommitSource by forwarding to the current client.
func (s *Switch) CommitFiles(ctx context.Context, sha string) ([]CommitFile, error) {
	c, err := s.source()
	if err != nil {
		return nil, err
	}
	return c.CommitFiles(ctx, sha)
}

// CommitInfo implements CommitSource by forwarding to the current client.
func (s *Switch) CommitInfo(ctx context.Context, sha string) (CommitInfo, error) {
	c, err := s.source()
	if err != nil {
		return CommitInfo{}, err
	}
	return c.CommitInfo(ctx, sha)
}

// CommitDiff implements CommitSource by forwarding to the current client.
func (s *Switch) CommitDiff(ctx context.Context, sha, path string) (FileDiff, error) {
	c, err := s.source()
	if err != nil {
		return FileDiff{}, err
	}
	return c.CommitDiff(ctx, sha, path)
}

// Bases implements CommitSource by forwarding to the current client.
func (s *Switch) Bases(ctx context.Context) (Bases, error) {
	c, err := s.source()
	if err != nil {
		return Bases{}, err
	}
	return c.Bases(ctx)
}

// SetBase implements CommitSource by forwarding to the current client.
func (s *Switch) SetBase(ctx context.Context, ref string) error {
	c, err := s.source()
	if err != nil {
		return err
	}
	return c.SetBase(ctx, ref)
}

var _ CommitSource = (*Switch)(nil)
