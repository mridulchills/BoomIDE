package engine

import (
	"context"
	"errors"
	"sync"
)

// Switch is a Client that forwards to another Client which can be replaced
// while the UI runs. It lets the terminal UI move between the local workspace
// and a pull request without the app knowing: after Swap, every call goes to
// the new client and every open change stream continues from it, starting with
// the new client's snapshot.
type Switch struct {
	mu      sync.Mutex
	cur     Client
	gen     int
	swapped chan struct{} // closed, then replaced, on every Swap
}

// NewSwitch returns a Switch that starts out forwarding to c.
func NewSwitch(c Client) *Switch {
	return &Switch{cur: c, swapped: make(chan struct{})}
}

// Current returns the client calls are forwarded to.
func (s *Switch) Current() Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// Swap makes c the client every later call, and every open stream, uses.
func (s *Switch) Swap(c Client) {
	s.mu.Lock()
	s.cur = c
	s.gen++
	close(s.swapped)
	s.swapped = make(chan struct{})
	s.mu.Unlock()
}

// view is the client, its generation and the channel that closes on the next
// Swap, read together so they agree.
func (s *Switch) view() (Client, int, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur, s.gen, s.swapped
}

// Meta implements Client.
func (s *Switch) Meta(ctx context.Context) (Meta, error) { return s.Current().Meta(ctx) }

// Changes implements Client.
func (s *Switch) Changes(ctx context.Context) (Snapshot, error) { return s.Current().Changes(ctx) }

// Diff implements Client.
func (s *Switch) Diff(ctx context.Context, path string, group Group) (FileDiff, error) {
	return s.Current().Diff(ctx, path, group)
}

// errNoNav is returned by the Navigator methods when the current client cannot
// find, search or read files.
var errNoNav = errors.New("this engine cannot navigate files")

func (s *Switch) navigator() (Navigator, error) {
	if n, ok := s.Current().(Navigator); ok {
		return n, nil
	}
	return nil, errNoNav
}

// Find implements Navigator by forwarding to the current client.
func (s *Switch) Find(ctx context.Context, query string, limit int) (FindResponse, error) {
	n, err := s.navigator()
	if err != nil {
		return FindResponse{}, err
	}
	return n.Find(ctx, query, limit)
}

// Search implements Navigator by forwarding to the current client.
func (s *Switch) Search(ctx context.Context, opts SearchOpts) (SearchResponse, error) {
	n, err := s.navigator()
	if err != nil {
		return SearchResponse{}, err
	}
	return n.Search(ctx, opts)
}

// File implements Navigator by forwarding to the current client.
func (s *Switch) File(ctx context.Context, path string, start, count int) (FileChunk, error) {
	n, err := s.navigator()
	if err != nil {
		return FileChunk{}, err
	}
	return n.File(ctx, path, start, count)
}

// Definition implements Definer by forwarding to the current client.
func (s *Switch) Definition(ctx context.Context, q DefQuery) (DefResponse, error) {
	if d, ok := s.Current().(Definer); ok {
		return d.Definition(ctx, q)
	}
	return DefResponse{}, errNoNav
}

// Subscribe implements Client. The first subscription failure is returned
// as an error, as the underlying client reports it; a failure after a Swap
// arrives on the stream, which stays open until ctx ends.
func (s *Switch) Subscribe(ctx context.Context) (<-chan Update, error) {
	c, gen, swapped := s.view()
	inner, cancel := context.WithCancel(ctx)
	in, err := c.Subscribe(inner)
	if err != nil {
		cancel()
		return nil, err
	}
	out := make(chan Update, 1)
	go s.forward(ctx, out, cancel, in, gen, swapped)
	return out, nil
}

// forward relays updates from in to out. When the switch is swapped it
// cancels the old stream and subscribes to the new client; updates still in
// flight from the old one are dropped.
func (s *Switch) forward(ctx context.Context, out chan<- Update, cancel context.CancelFunc,
	in <-chan Update, gen int, swapped <-chan struct{}) {
	defer close(out)
	for {
		select {
		case <-ctx.Done():
			cancel()
			return
		case <-swapped:
			cancel()
			var c Client
			c, gen, swapped = s.view()
			var inner context.Context
			inner, cancel = context.WithCancel(ctx)
			var err error
			if in, err = c.Subscribe(inner); err != nil {
				in = nil
				if !send(ctx, out, Update{Err: err}) {
					cancel()
					return
				}
			}
		case u, ok := <-in:
			if !ok {
				in = nil // wait for a swap or for ctx to end
				continue
			}
			if !s.current(gen) {
				continue
			}
			if !send(ctx, out, u) {
				cancel()
				return
			}
		}
	}
}

// current reports whether gen is still the live generation.
func (s *Switch) current(gen int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen == gen
}

var _ Client = (*Switch)(nil)
