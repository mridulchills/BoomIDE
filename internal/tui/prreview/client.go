package prreview

import (
	"context"
	"errors"

	"px0/internal/tui/engine"
)

// noted is the engine client the app uses while a pull request is open. It
// forwards to the pull request's own engine and adds what the diff alone does
// not say: the review comments, as notes under their lines, and the pull
// request's name for the header.
type noted struct {
	engine.Client
	st   *store
	name string
}

// Meta implements engine.Client.
func (n *noted) Meta(ctx context.Context) (engine.Meta, error) {
	m, err := n.Client.Meta(ctx)
	if err == nil {
		m.Name = n.name
	}
	return m, err
}

// Diff implements engine.Client.
func (n *noted) Diff(ctx context.Context, path string, group engine.Group) (engine.FileDiff, error) {
	fd, err := n.Client.Diff(ctx, path, group)
	if err != nil {
		return fd, err
	}
	n.st.maybeRefresh()
	fd.Notes = n.st.notesFor(path)
	return fd, nil
}

func (n *noted) navigator() (engine.Navigator, error) {
	if nv, ok := n.Client.(engine.Navigator); ok {
		return nv, nil
	}
	return nil, errors.New("this pull request engine cannot navigate files")
}

// Find implements engine.Navigator against the pull request's own engine.
func (n *noted) Find(ctx context.Context, query string, limit int) (engine.FindResponse, error) {
	nv, err := n.navigator()
	if err != nil {
		return engine.FindResponse{}, err
	}
	return nv.Find(ctx, query, limit)
}

// Search implements engine.Navigator against the pull request's own engine.
func (n *noted) Search(ctx context.Context, opts engine.SearchOpts) (engine.SearchResponse, error) {
	nv, err := n.navigator()
	if err != nil {
		return engine.SearchResponse{}, err
	}
	return nv.Search(ctx, opts)
}

// File implements engine.Navigator against the pull request's own engine.
func (n *noted) File(ctx context.Context, path string, start, count int) (engine.FileChunk, error) {
	nv, err := n.navigator()
	if err != nil {
		return engine.FileChunk{}, err
	}
	return nv.File(ctx, path, start, count)
}

func (n *noted) commits() (engine.CommitSource, error) {
	if cs, ok := n.Client.(engine.CommitSource); ok {
		return cs, nil
	}
	return nil, engine.ErrNoGraph
}

// Graph implements engine.CommitSource against the pull request's own engine.
func (n *noted) Graph(ctx context.Context) (engine.Graph, error) {
	cs, err := n.commits()
	if err != nil {
		return engine.Graph{}, err
	}
	return cs.Graph(ctx)
}

// CommitFiles implements engine.CommitSource against the pull request's own engine.
func (n *noted) CommitFiles(ctx context.Context, sha string) ([]engine.CommitFile, error) {
	cs, err := n.commits()
	if err != nil {
		return nil, err
	}
	return cs.CommitFiles(ctx, sha)
}

// CommitInfo implements engine.CommitSource against the pull request's own engine.
func (n *noted) CommitInfo(ctx context.Context, sha string) (engine.CommitInfo, error) {
	cs, err := n.commits()
	if err != nil {
		return engine.CommitInfo{}, err
	}
	return cs.CommitInfo(ctx, sha)
}

// CommitDiff implements engine.CommitSource against the pull request's own engine.
func (n *noted) CommitDiff(ctx context.Context, sha, path string) (engine.FileDiff, error) {
	cs, err := n.commits()
	if err != nil {
		return engine.FileDiff{}, err
	}
	return cs.CommitDiff(ctx, sha, path)
}

// Bases implements engine.CommitSource against the pull request's own engine.
func (n *noted) Bases(ctx context.Context) (engine.Bases, error) {
	cs, err := n.commits()
	if err != nil {
		return engine.Bases{}, err
	}
	return cs.Bases(ctx)
}

// SetBase implements engine.CommitSource against the pull request's own engine.
func (n *noted) SetBase(ctx context.Context, ref string) error {
	cs, err := n.commits()
	if err != nil {
		return err
	}
	return cs.SetBase(ctx, ref)
}

var _ engine.CommitSource = (*noted)(nil)
