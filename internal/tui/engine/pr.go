package engine

import "context"

// This file is the pull request side of the engine seam. It has its own small
// interface, PRAPI, instead of growing Client, so reviewing a pull request
// never touches what every other feature reads. The HTTP implementation is in
// pr_http.go and the in-memory fake in pr_fake.go.

// PRSummary is one open pull request in the repository's list.
type PRSummary struct {
	Number int
	Title  string
	Author string
	URL    string
	Draft  bool
	// Review is GitHub's review decision: "approved", "changes requested",
	// "review required", or "" when the repository has no review rule.
	Review string
}

// PRList is the repository's open pull requests, newest first. It holds only
// the newest page; More says GitHub has older ones that are not in it.
type PRList struct {
	PRs  []PRSummary
	More bool
}

// PRInfo describes the pull request a review session has open.
type PRInfo struct {
	Number      int
	Title       string
	Author      string
	URL         string
	Base        string // the branch it merges into
	Head        string // the branch it comes from
	HeadOwner   string // owner of the repository Head is in: a fork's, not the base's
	HeadSHA     string
	State       string
	Merged      bool
	ReadOnly    bool   // no forge token: nothing can be posted
	WriteAccess bool   // the token may approve and merge
	Warning     string // why the diff may be empty, when the merge base is unknown
}

// PRForge says how the session authenticates to the forge, so a missing
// token can be answered with the exact step that fixes it.
type PRForge struct {
	Label    string // "GitHub"
	HasToken bool
	Source   string // settings, env, gh or session
	Hint     string // where a token is picked up from
	CLI      string // a CLI login the engine also reads, e.g. "gh auth login"
}

// PRComment is a review comment already posted on the pull request, anchored
// to one line of one file. Line is 0 for a comment on the whole file.
type PRComment struct {
	ID   int64
	Path string
	Line int
	Old  bool // the line is on the old side of the diff
	// Outdated: the line was changed after the comment was written, so Line
	// is its number in the commit the comment was made on, not in the head.
	Outdated bool
	// Commit is the commit the forge counts a non-outdated Line in;
	// OriginalCommit and OriginalLine are where the comment was written.
	// All are empty when the forge does not say.
	Commit         string
	OriginalCommit string
	OriginalLine   int
	ReplyTo        int64
	Author         string
	Body           string
	URL            string
}

// PRDraft is a review comment that has not been submitted yet. The engine
// holds drafts until the review is submitted.
type PRDraft struct {
	ID   int64
	Path string
	Line int
	Old  bool
	Body string
}

// Review verdicts accepted by PRAPI.Submit.
const (
	VerdictApprove        = "APPROVE"
	VerdictRequestChanges = "REQUEST_CHANGES"
	VerdictComment        = "COMMENT"
)

// MergeText is a commit title and message the merge will use.
type MergeText struct {
	Title   string
	Message string
}

// PRMergeStatus says whether the pull request can merge now and with what.
type PRMergeStatus struct {
	State      string   // clean, unstable, conflicts, behind, blocked, draft, unknown, closed, merged
	Reason     string   // the forge's own explanation, when it gives one
	Methods    []string // merge, squash, rebase: the ones the repository allows
	CanMerge   bool     // the state allows it and the token has the rights
	Stale      bool     // the forge holds commits this checkout has not seen
	Rewritten  bool     // the checkout was rebased but not pushed
	InProgress string   // a git operation unfinished in the checkout, if any
	Base       string
	Defaults   map[string]MergeText // suggested message per method
}

// PRAPI is everything the terminal UI asks of one pull request review
// session. List works on any engine; the rest need an engine that has a
// pull request open.
type PRAPI interface {
	// List returns the newest of the repository's open pull requests.
	List(ctx context.Context) (PRList, error)
	// Info describes the open pull request.
	Info(ctx context.Context) (PRInfo, error)
	// Forge says how the engine authenticates to the forge.
	Forge(ctx context.Context) (PRForge, error)
	// Comments returns the inline review comments already on the forge.
	Comments(ctx context.Context) ([]PRComment, error)
	// Drafts returns the comments waiting for the review to be submitted.
	Drafts(ctx context.Context) ([]PRDraft, error)
	// AddDraft keeps a comment until the review is submitted.
	AddDraft(ctx context.Context, d PRDraft) (PRDraft, error)
	// DeleteDraft drops a draft.
	DeleteDraft(ctx context.Context, id int64) error
	// Submit sends every draft with a verdict (one of the Verdict constants)
	// and an optional summary.
	Submit(ctx context.Context, verdict, body string) error
	// MergeStatus reports mergeability live from the forge.
	MergeStatus(ctx context.Context) (PRMergeStatus, error)
	// Merge merges with the given method and message. A merge the forge
	// refuses comes back as an error carrying the forge's reason.
	Merge(ctx context.Context, method string, msg MergeText) error
}
