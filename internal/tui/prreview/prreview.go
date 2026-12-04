// Package prreview adds GitHub pull request review to the terminal UI: open a
// pull request by URL or from the repository's open-PR list, read its diff
// with the existing comments in place, draft inline comments, approve,
// request changes, merge, and hand a review comment to the coding agent.
//
// It is built only from the app's extension points (keymap bindings, actions,
// panels, Host) and the engine's PR interface. Its one core hook is
// engine.FileDiff.Notes, which is how comments reach the diff view; the
// diff itself still comes from the engine, scoped to the pull request's merge
// base by the engine's own PR session.
package prreview

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
)

// Actions this package registers, and the keys it binds them to.
const (
	ActList           keymap.Action = "pr.list"
	ActComment        keymap.Action = "pr.comment"
	ActApprove        keymap.Action = "pr.approve"
	ActRequestChanges keymap.Action = "pr.request-changes"
	ActMerge          keymap.Action = "pr.merge"
	ActComments       keymap.Action = "pr.comments"
	ActFix            keymap.Action = "pr.fix"
)

// Panel ids.
const (
	panelList     = "pr-list"
	panelComment  = "pr-comment"
	panelSubmit   = "pr-submit"
	panelMerge    = "pr-merge"
	panelComments = "pr-comments"
	panelMessage  = "pr-message"
)

// Opener starts the engine for one pull request. The command that hosts the
// engine implements it; tests use a fake.
type Opener interface {
	// Open checks out the pull request at url and serves it. progress, when
	// not nil, is told what is happening ("Fetching PR #4…").
	Open(ctx context.Context, url string, progress func(string)) (Session, error)
}

// Session is one open pull request: a client for its scoped diff, its PR
// API, and the function that releases it.
type Session struct {
	Client engine.Client
	API    engine.PRAPI
	// Root is the directory the pull request is checked out in. Paths in the
	// diff and in comments are relative to it; it is told to the agent.
	Root  string
	Close func()
}

// Config wires a Reviewer.
type Config struct {
	// Switch is the app's engine. It holds the local workspace's client when
	// the Reviewer is created; the Reviewer swaps pull requests in and out.
	Switch *engine.Switch
	// Local lists the open pull requests of the local workspace's repository.
	Local engine.PRAPI
	// Opener opens a pull request.
	Opener Opener
}

// active is the pull request under review.
type active struct {
	info  engine.PRInfo
	forge engine.PRForge
	sess  Session
	store *store
}

// Reviewer owns the pull request review state: which pull request is open,
// its comments and drafts, and the panels that act on them.
type Reviewer struct {
	cfg  Config
	home engine.Client
	keys *keymap.Map

	mu  sync.Mutex
	cur *active
	// opens are the Open calls in flight: Close cancels them and waits, so a
	// checkout still running when the program ends is released, not left in
	// the user's repository.
	opens   sync.WaitGroup
	cancels map[*struct{}]context.CancelFunc

	list     *listPanel
	comment  *commentPanel
	submit   *submitPanel
	merge    *mergePanel
	comments *commentsPanel
	message  *messagePanel
}

// New returns a Reviewer for cfg.
func New(cfg Config) *Reviewer {
	r := &Reviewer{cfg: cfg, keys: keymap.Default()}
	if cfg.Switch != nil {
		r.home = cfg.Switch.Current()
	}
	r.list = &listPanel{r: r}
	r.comment = &commentPanel{r: r}
	r.submit = &submitPanel{r: r}
	r.merge = &mergePanel{r: r}
	r.comments = &commentsPanel{r: r}
	r.message = &messagePanel{}
	return r
}

// Extend adds the Reviewer's keys, panels and actions to cfg. If cfg has no
// key map it gets the default one.
func (r *Reviewer) Extend(cfg *app.Config) {
	if cfg.Keys == nil {
		cfg.Keys = keymap.Default()
	}
	r.keys = cfg.Keys
	if cfg.Sink != nil {
		cfg.Sink = &contextSink{r: r, next: cfg.Sink}
	}
	for _, b := range []keymap.Binding{
		{Keys: []string{"R"}, Action: ActList, Context: keymap.Global, Help: "pull requests: list open ones, open one"},
		{Keys: []string{"c"}, Action: ActComment, Context: keymap.Diff, Help: "PR: comment on the selected lines"},
		{Keys: []string{"A"}, Action: ActApprove, Context: keymap.Global, Help: "PR: approve (sends drafts)"},
		{Keys: []string{"X"}, Action: ActRequestChanges, Context: keymap.Global, Help: "PR: request changes (sends drafts)"},
		{Keys: []string{"M"}, Action: ActMerge, Context: keymap.Global, Help: "PR: merge"},
		{Keys: []string{"C"}, Action: ActComments, Context: keymap.Global, Help: "PR: review comments and drafts (d deletes a draft)"},
		{Keys: []string{"f"}, Action: ActFix, Context: keymap.Global, Help: "PR: fix a review comment with the agent"},
	} {
		cfg.Keys.Register(b)
	}
	cfg.Panels = append(cfg.Panels, r.list, r.comment, r.submit, r.merge, r.comments, r.message)
	if cfg.Actions == nil {
		cfg.Actions = map[keymap.Action]app.ActionFunc{}
	}
	maps.Copy(cfg.Actions, map[keymap.Action]app.ActionFunc{
		ActList:           r.actList,
		ActComment:        r.actComment,
		ActApprove:        func(h app.Host) tea.Cmd { return r.actSubmit(h, engine.VerdictApprove) },
		ActRequestChanges: func(h app.Host) tea.Cmd { return r.actSubmit(h, engine.VerdictRequestChanges) },
		ActMerge:          r.actMerge,
		ActComments:       r.actComments,
		ActFix:            r.actComments,
	})
}

// contextSink adds the open pull request to every selection sent while one is
// open: a path in a pull request means the pull request's checkout, not the
// agent's own, and may be a different branch.
type contextSink struct {
	r    *Reviewer
	next selection.Sink
}

// Send implements selection.Sink.
func (s *contextSink) Send(sel selection.Selection, comment string) error {
	if a := s.r.active(); a != nil && sel.Context == "" {
		sel.Context = prContext(a)
	}
	return s.next.Send(sel, comment)
}

// prContext says which pull request, branches and commit a path belongs to,
// where that version is checked out, and where a fix goes: px0's checkout is
// removed when it leaves the pull request, so work done there is lost. The
// head is named owner:branch, since a fork's branch is not in the base's clone.
func prContext(a *active) string {
	in := a.info
	head := in.Head
	if in.HeadOwner != "" {
		head = in.HeadOwner + ":" + in.Head
	}
	line := fmt.Sprintf("PR #%d (%s -> %s", in.Number, head, in.Base)
	if sha := shortSHA(in.HeadSHA); sha != "" {
		line += ", head " + sha
	}
	line += ")"
	if a.sess.Root != "" {
		line += "\nPaths below are relative to the PR checkout " + a.sess.Root +
			", a temporary read-only reference that BoomIDE deletes when it leaves the PR"
	} else {
		line += "\nPaths below are in the PR's head version, which may differ from the local checkout"
	}
	return line + "\nMake any fix on the head branch " + head + " in your own checkout"
}

// shortSHA abbreviates a commit to the 7 characters git shows.
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// Active returns the pull request under review, if any.
func (r *Reviewer) Active() (engine.PRInfo, bool) {
	a := r.active()
	if a == nil {
		return engine.PRInfo{}, false
	}
	return a.info, true
}

func (r *Reviewer) active() *active {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cur
}

// Open opens the pull request at url and shows it in the app: the diff
// becomes the pull request's, with its comments in place. The pull request
// under review before it is released. If ctx ends first nothing changes.
func (r *Reviewer) Open(ctx context.Context, url string, progress func(string)) (engine.PRInfo, error) {
	if r.cfg.Opener == nil {
		return engine.PRInfo{}, errors.New("pull request review is not available")
	}
	r.mu.Lock()
	ctx, cancel := context.WithCancel(ctx)
	key := new(struct{})
	if r.cancels == nil {
		r.cancels = map[*struct{}]context.CancelFunc{}
	}
	r.cancels[key] = cancel
	r.opens.Add(1)
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.cancels, key)
		r.mu.Unlock()
		cancel()
		r.opens.Done()
	}()

	sess, err := r.cfg.Opener.Open(ctx, url, progress)
	if err != nil {
		return engine.PRInfo{}, err
	}
	fail := func(err error) (engine.PRInfo, error) {
		sess.Close()
		return engine.PRInfo{}, err
	}
	info, err := sess.API.Info(ctx)
	if err != nil {
		return fail(err)
	}
	a := &active{info: info, sess: sess, store: newStore(sess.API, info.HeadSHA)}
	if f, err := sess.API.Forge(ctx); err == nil {
		a.forge = f
	}
	// A comment list that cannot be read is not fatal: the diff is the point.
	_ = a.store.load(ctx)
	if err := ctx.Err(); err != nil {
		return fail(err)
	}

	r.mu.Lock()
	old := r.cur
	r.cur = a
	r.mu.Unlock()
	if r.cfg.Switch != nil {
		r.cfg.Switch.Swap(&noted{Client: sess.Client, st: a.store, name: fmt.Sprintf("PR #%d %s", info.Number, info.Title)})
	}
	if old != nil {
		old.sess.Close()
	}
	return info, nil
}

// Leave returns the app to the local workspace and releases the pull request.
func (r *Reviewer) Leave() {
	r.mu.Lock()
	old := r.cur
	r.cur = nil
	r.mu.Unlock()
	if old == nil {
		return
	}
	if r.cfg.Switch != nil && r.home != nil {
		r.cfg.Switch.Swap(r.home)
	}
	old.sess.Close()
}

// Close releases the open pull request without touching the app, cancels any
// open still in progress and waits until it has cleaned up. Call it when the
// program ends.
func (r *Reviewer) Close() {
	r.mu.Lock()
	old := r.cur
	r.cur = nil
	for _, c := range r.cancels {
		c()
	}
	r.mu.Unlock()
	r.opens.Wait()
	if old != nil {
		old.sess.Close()
	}
}

// listAPI is the PR API that can list pull requests: the open one's repository
// when reviewing, otherwise the local workspace's.
func (r *Reviewer) listAPI() engine.PRAPI {
	if a := r.active(); a != nil {
		return a.sess.API
	}
	return r.cfg.Local
}

// ---------------------------------------------------------------- actions

const notReviewing = "not reviewing a pull request: press R to open one"

// authStep is the exact thing to do when the engine has no forge token.
func authStep(f engine.PRForge) string {
	label := f.Label
	if label == "" {
		label = "GitHub"
	}
	step := f.Hint
	if f.CLI != "" {
		step = "run `" + f.CLI + "` in a shell (BoomIDE reads that login), or set GITHUB_TOKEN"
	}
	if step == "" {
		step = "run `gh auth login`, or set GITHUB_TOKEN"
	}
	return fmt.Sprintf("This pull request is open read-only because BoomIDE has no %s token.\n\nTo comment, review or merge: %s, then open the pull request again (R).", label, step)
}

// writable returns the open pull request, or the command that tells the
// reviewer why a write cannot happen: nothing is open, or there is no token.
func (r *Reviewer) writable(h app.Host) (*active, tea.Cmd) {
	a := r.active()
	if a == nil {
		return nil, app.NotifyError(notReviewing)
	}
	if a.info.ReadOnly {
		r.message.set("Read-only", authStep(a.forge))
		h.OpenPanel(panelMessage)
		return nil, nil
	}
	return a, nil
}

func (r *Reviewer) actList(h app.Host) tea.Cmd {
	h.OpenPanel(panelList)
	return r.list.start()
}

func (r *Reviewer) actComment(h app.Host) tea.Cmd {
	a, cmd := r.writable(h)
	if a == nil {
		return cmd
	}
	sel := h.Selection()
	if sel.Empty() {
		return app.NotifyError("select lines first (V, or drag with the mouse), then press c")
	}
	r.comment.start(sel)
	h.OpenPanel(panelComment)
	return nil
}

func (r *Reviewer) actSubmit(h app.Host, verdict string) tea.Cmd {
	a, cmd := r.writable(h)
	if a == nil {
		return cmd
	}
	r.submit.start(a, verdict)
	h.OpenPanel(panelSubmit)
	return nil
}

func (r *Reviewer) actMerge(h app.Host) tea.Cmd {
	a, cmd := r.writable(h)
	if a == nil {
		return cmd
	}
	h.OpenPanel(panelMerge)
	return r.merge.start(a)
}

func (r *Reviewer) actComments(h app.Host) tea.Cmd {
	a := r.active()
	if a == nil {
		return app.NotifyError(notReviewing)
	}
	cur, _ := h.Current()
	r.comments.start(a, cur.Path, h.Selection())
	h.OpenPanel(panelComments)
	return nil
}

// overlayKey resolves a key in the overlay context, so panels move and close
// the way the help overlay does.
func (r *Reviewer) overlayKey(k string) keymap.Action {
	act, _ := r.keys.Lookup(keymap.Overlay, k)
	return act
}

// firstLine trims s to its first line, for one-line summaries.
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}
