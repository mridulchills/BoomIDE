package engine

import "context"

// This file is the git-actions half of the engine seam. It is a separate
// interface from Client on purpose: features that only read (the file list,
// the diff) never need these, and the HTTP type implements both.

// HunkAction says what to do with a hunk patch.
type HunkAction string

// The hunk actions the engine's /api/git/hunk accepts that the terminal UI
// uses. It never discards.
const (
	HunkStage   HunkAction = "stage"
	HunkUnstage HunkAction = "unstage"
)

// Commit is one commit in a list.
type Commit struct {
	Hash    string // full SHA, what follow-up calls pass back
	Short   string
	Subject string
	Author  string
	Date    string // relative, "2 hours ago"
}

// Unpushed is the commits the current branch has that its tracking branch
// does not, newest first.
type Unpushed struct {
	Upstream string // the tracking branch, e.g. "origin/main"; "" when none
	Commits  []Commit
}

// CommitInfo is one commit's metadata.
type CommitInfo struct {
	Hash       string
	Short      string
	Subject    string
	Message    string // full message, subject line included
	Author     string
	Date       string
	Files      int
	Insertions int
	Deletions  int
}

// CommitFile is one path a commit (or a branch comparison) changed.
type CommitFile struct {
	Path   string
	Status string // M A D R C T
	From   string // previous path, renames and copies only
	Add    int
	Del    int
	Binary bool
}

// Branch is the current branch measured against its base branch from their
// merge-base.
type Branch struct {
	Available bool   // false when there is nothing to compare with; see Reason
	Reason    string // why not available
	Name      string // current branch
	Base      string // the base branch ref compared with, e.g. "origin/dev"
	MergeBase string // full SHA
	Head      string // full SHA
	Files     []CommitFile
}

// Git is every git action the terminal UI performs.
type Git interface {
	// Stage adds a whole file to the index; Unstage removes it from the index
	// and keeps the working tree.
	Stage(ctx context.Context, path string) error
	Unstage(ctx context.Context, path string) error
	// ApplyHunk stages or unstages one hunk patch of path. The patch starts at
	// its "@@" line.
	ApplyHunk(ctx context.Context, path, hunk string, action HunkAction) error

	// SuggestMessage has the configured coding agent write a commit message for
	// what is staged. It blocks until the agent finishes or ctx ends.
	SuggestMessage(ctx context.Context) (string, error)
	// Commit commits what is staged with message. Neither it nor
	// SuggestMessage stages anything: with an empty index both fail.
	Commit(ctx context.Context, message string) error

	// Push publishes the current branch (never forced). Pull fast-forwards it
	// (never merges) and returns the engine's one-line result.
	Push(ctx context.Context) error
	Pull(ctx context.Context) (string, error)
	// Fetch updates the remote the branch graph's base lives on, without
	// touching the branch or the working tree.
	Fetch(ctx context.Context) (string, error)

	// Unpushed lists commits ahead of the tracking branch. CommitFiles lists
	// what one changed, CommitInfo describes it, CommitDiff reads one file's
	// diff in it.
	Unpushed(ctx context.Context) (Unpushed, error)
	CommitFiles(ctx context.Context, sha string) ([]CommitFile, error)
	CommitInfo(ctx context.Context, sha string) (CommitInfo, error)
	CommitDiff(ctx context.Context, sha, path string) (FileDiff, error)

	// Branch compares the current branch with its base branch; BranchDiff
	// reads one file's diff between the merge-base and HEAD.
	Branch(ctx context.Context) (Branch, error)
	BranchDiff(ctx context.Context, b Branch, path string) (FileDiff, error)
}
