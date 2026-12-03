package prreview

import (
	"context"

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
