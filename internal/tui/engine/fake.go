package engine

import (
	"context"
	"fmt"
	"sync"
)

// Fake is an in-memory Client for tests: set its fields, then call Push to
// emit a new snapshot to subscribers.
type Fake struct {
	mu       sync.Mutex
	meta     Meta
	snap     Snapshot
	diffs    map[Key]FileDiff
	subs     []chan Update
	DiffErr  error // returned by Diff when set
	DiffHits int   // number of Diff calls served
}

// NewFake returns a Fake serving the given state.
func NewFake(meta Meta, snap Snapshot, diffs map[Key]FileDiff) *Fake {
	if diffs == nil {
		diffs = map[Key]FileDiff{}
	}
	return &Fake{meta: meta, snap: snap, diffs: diffs}
}

// Meta implements Client.
func (f *Fake) Meta(context.Context) (Meta, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.meta, nil
}

// Changes implements Client.
func (f *Fake) Changes(context.Context) (Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap, nil
}

// Diff implements Client.
func (f *Fake) Diff(_ context.Context, path string, group Group) (FileDiff, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.DiffHits++
	if f.DiffErr != nil {
		return FileDiff{}, f.DiffErr
	}
	d, ok := f.diffs[Key{path, group}]
	if !ok {
		return FileDiff{}, fmt.Errorf("no diff for %s", path)
	}
	return d, nil
}

// Subscribe implements Client: the current snapshot first, then every Push
// and Fail.
func (f *Fake) Subscribe(ctx context.Context) (<-chan Update, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan Update, 16)
	ch <- Update{Snapshot: f.snap}
	f.subs = append(f.subs, ch)
	go func() {
		<-ctx.Done()
		f.mu.Lock()
		defer f.mu.Unlock()
		for i, s := range f.subs {
			if s == ch {
				f.subs = append(f.subs[:i], f.subs[i+1:]...)
				break
			}
		}
		close(ch)
	}()
	return ch, nil
}

// Set replaces a file's diff without notifying subscribers.
func (f *Fake) Set(k Key, d FileDiff) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.diffs[k] = d
}

// Push replaces the snapshot and sends it to every subscriber.
func (f *Fake) Push(s Snapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snap = s
	f.broadcast(Update{Snapshot: s})
}

// Fail sends a stream failure to every subscriber.
func (f *Fake) Fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.broadcast(Update{Err: err})
}

func (f *Fake) broadcast(u Update) {
	for _, ch := range f.subs {
		select {
		case ch <- u:
		default:
		}
	}
}
