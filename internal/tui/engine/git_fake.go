package engine

import (
	"context"
	"fmt"
	"sync"
)

// Call is one recorded GitFake invocation.
type Call struct {
	Op     string // "stage", "unstage", "hunk", "commit", "push", "pull", ...
	Path   string
	Hunk   string
	Action HunkAction
	Text   string // commit message, or sha
}

// GitFake is an in-memory Git for tests. Set the exported fields before use;
// every action is recorded in Calls and fails with Err[op] when that is set.
type GitFake struct {
	mu sync.Mutex

	Err          map[string]error // by op name
	Message      string           // returned by SuggestMessage
	PullMessage  string
	FetchMessage string
	UnpushedList Unpushed
	Files        map[string][]CommitFile // by sha
	Infos        map[string]CommitInfo
	Diffs        map[string]FileDiff // by sha+"\x00"+path; BranchDiffs by path
	BranchInfo   Branch
	BranchDiffs  map[string]FileDiff
	GraphInfo    Graph // returned by Graph
	BasesInfo    Bases // returned by Bases
	// Block, when set, makes the named op wait for the channel to close, so
	// tests can observe the in-flight state.
	Block map[string]chan struct{}

	calls []Call
}

// Calls returns a copy of the recorded calls.
func (f *GitFake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

func (f *GitFake) do(ctx context.Context, c Call) error {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	err := f.Err[c.Op]
	block := f.Block[c.Op]
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

// Stage implements Git.
func (f *GitFake) Stage(ctx context.Context, path string) error {
	return f.do(ctx, Call{Op: "stage", Path: path})
}

// Unstage implements Git.
func (f *GitFake) Unstage(ctx context.Context, path string) error {
	return f.do(ctx, Call{Op: "unstage", Path: path})
}

// ApplyHunk implements Git.
func (f *GitFake) ApplyHunk(ctx context.Context, path, hunk string, action HunkAction) error {
	return f.do(ctx, Call{Op: "hunk", Path: path, Hunk: hunk, Action: action})
}

// SuggestMessage implements Git.
func (f *GitFake) SuggestMessage(ctx context.Context) (string, error) {
	if err := f.do(ctx, Call{Op: "suggest"}); err != nil {
		return "", err
	}
	return f.Message, nil
}

// Commit implements Git.
func (f *GitFake) Commit(ctx context.Context, message string) error {
	return f.do(ctx, Call{Op: "commit", Text: message})
}

// Push implements Git.
func (f *GitFake) Push(ctx context.Context) error { return f.do(ctx, Call{Op: "push"}) }

// Pull implements Git.
func (f *GitFake) Pull(ctx context.Context) (string, error) {
	if err := f.do(ctx, Call{Op: "pull"}); err != nil {
		return "", err
	}
	return f.PullMessage, nil
}

// Fetch implements Git.
func (f *GitFake) Fetch(ctx context.Context) (string, error) {
	if err := f.do(ctx, Call{Op: "fetch"}); err != nil {
		return "", err
	}
	return f.FetchMessage, nil
}

// Unpushed implements Git.
func (f *GitFake) Unpushed(ctx context.Context) (Unpushed, error) {
	if err := f.do(ctx, Call{Op: "unpushed"}); err != nil {
		return Unpushed{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.UnpushedList, nil
}

// CommitFiles implements Git.
func (f *GitFake) CommitFiles(ctx context.Context, sha string) ([]CommitFile, error) {
	if err := f.do(ctx, Call{Op: "commitfiles", Text: sha}); err != nil {
		return nil, err
	}
	return f.Files[sha], nil
}

// CommitInfo implements Git.
func (f *GitFake) CommitInfo(ctx context.Context, sha string) (CommitInfo, error) {
	if err := f.do(ctx, Call{Op: "commitinfo", Text: sha}); err != nil {
		return CommitInfo{}, err
	}
	return f.Infos[sha], nil
}

// CommitDiff implements Git.
func (f *GitFake) CommitDiff(ctx context.Context, sha, path string) (FileDiff, error) {
	if err := f.do(ctx, Call{Op: "commitdiff", Text: sha, Path: path}); err != nil {
		return FileDiff{}, err
	}
	d, ok := f.Diffs[sha+"\x00"+path]
	if !ok {
		return FileDiff{}, fmt.Errorf("no diff for %s in %s", path, sha)
	}
	return d, nil
}

// Branch implements Git.
func (f *GitFake) Branch(ctx context.Context) (Branch, error) {
	if err := f.do(ctx, Call{Op: "branch"}); err != nil {
		return Branch{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.BranchInfo, nil
}

// BranchDiff implements Git.
func (f *GitFake) BranchDiff(ctx context.Context, _ Branch, path string) (FileDiff, error) {
	if err := f.do(ctx, Call{Op: "branchdiff", Path: path}); err != nil {
		return FileDiff{}, err
	}
	d, ok := f.BranchDiffs[path]
	if !ok {
		return FileDiff{}, fmt.Errorf("no branch diff for %s", path)
	}
	return d, nil
}

// Graph implements CommitSource.
func (f *GitFake) Graph(ctx context.Context) (Graph, error) {
	if err := f.do(ctx, Call{Op: "graph"}); err != nil {
		return Graph{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.GraphInfo, nil
}

// Bases implements CommitSource.
func (f *GitFake) Bases(ctx context.Context) (Bases, error) {
	if err := f.do(ctx, Call{Op: "bases"}); err != nil {
		return Bases{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.BasesInfo, nil
}

// SetBase implements CommitSource; it records the call and, like the engine,
// makes ref the base Bases reports.
func (f *GitFake) SetBase(ctx context.Context, ref string) error {
	if err := f.do(ctx, Call{Op: "setbase", Text: ref}); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.BasesInfo.Current, f.BasesInfo.Chosen = ref, ref != ""
	return nil
}

// SetGraph replaces the graph later Graph calls return.
func (f *GitFake) SetGraph(g Graph) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.GraphInfo = g
}

// SetBranch replaces the branch comparison later Branch calls return.
func (f *GitFake) SetBranch(b Branch) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.BranchInfo = b
}

// SetUnpushed replaces the list later Unpushed calls return.
func (f *GitFake) SetUnpushed(u Unpushed) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.UnpushedList = u
}

var (
	_ Git          = (*GitFake)(nil)
	_ CommitSource = (*GitFake)(nil)
)
