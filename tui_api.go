package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"px0/internal/render"
)

// This file holds the four read-only endpoints (and the base choice) `px0 tui` needs that the browser
// UI's API does not already offer; tui_commit.go holds its two commit
// endpoints. Everything else the terminal UI does (stage, push, pull, unpushed
// commits, per-commit files and diffs) goes through the existing endpoints.

// registerTUIRoutes mounts the terminal UI's additive endpoints.
func (s *Server) registerTUIRoutes() {
	s.mux.HandleFunc(s.routePath("/api/tui/pr/list"), s.handleTUIPRList)
	s.mux.HandleFunc(s.routePath("/api/tui/diff"), s.handleTUIDiff)
	s.mux.HandleFunc(s.routePath("/api/tui/branch"), s.handleTUIBranch)
	s.mux.HandleFunc(s.routePath("/api/tui/graph"), s.handleTUIGraph)
	s.mux.HandleFunc(s.routePath("/api/tui/bases"), s.handleTUIBases)
	s.mux.HandleFunc(s.routePath("/api/tui/fetch"), s.handleTUIFetch)
	s.mux.HandleFunc(s.routePath("/api/tui/commit"), s.handleTUICommit)
	s.mux.HandleFunc(s.routePath("/api/tui/commit-message"), s.handleTUICommitMessage)
}

// handleTUIDiff returns one file's diff for a single side of the index, which
// /api/diff cannot: it always compares the working tree against HEAD, so a file
// that is staged and then edited again shows the same combined diff in both
// the Staged and Unstaged groups.
//
//	side=staged    the index against HEAD            (git diff --cached)
//	side=unstaged  the working tree against the index (git diff)
//
// The response has the same shape as /api/diff so one parser reads both.
func (s *Server) handleTUIDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	// The two sides only split a diff against HEAD. An engine that compares
	// against another base (a pull request's merge base) answers 404, so the
	// client falls back to /api/diff, which knows that base.
	if s.pr != nil || s.getDiffBase() != "HEAD" {
		fail(w, http.StatusNotFound, "per-side diffs need the working tree against HEAD")
		return
	}
	_, rel, ok := s.resolvePath(r.URL.Query().Get("path"))
	if !ok {
		fail(w, http.StatusBadRequest, "bad path")
		return
	}
	side := r.URL.Query().Get("side")
	if side != "staged" && side != "unstaged" {
		fail(w, http.StatusBadRequest, "side must be staged or unstaged")
		return
	}
	diff := gitDiffIndexSide(s.ix.Root(), rel, side == "staged")
	writeJSON(w, map[string]any{
		"path":      rel,
		"side":      side,
		"diff":      diff,
		"hunks":     render.HighlightDiff(rel, diff),
		"available": diff != "",
	})
}

// gitDiffIndexSide is `git diff [--cached] -- relpath`: the index against HEAD
// when cached, the working tree against the index otherwise. It fails quiet
// with an empty string, like the other diff helpers.
func gitDiffIndexSide(root, relpath string, cached bool) string {
	info := gitProbe(root)
	if !info.ok {
		return ""
	}
	args := []string{"diff", "--no-color", "--no-ext-diff"}
	if cached {
		args = append(args, "--cached")
	}
	out, err := gitCmdFor(info, root, append(args, "--", relpath)...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// handleTUIBranch describes the current branch against its base branch
// (tuiBaseRef): the merge-base, HEAD, and the files changed between them.
// A file's own diff is then read with /api/diff?base=<mergeBase>&ref=<head>.
// available is false (200) when there is no base branch to compare with.
func (s *Server) handleTUIBranch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	root := s.ix.Root()
	resp := map[string]any{"available": false, "files": []CommitFile{}}
	if !gitAvailable(root) {
		resp["reason"] = "not a git repository"
		writeJSON(w, resp)
		return
	}
	resp["branch"] = gitCurrentBranch(root)
	base := tuiBaseRef(root)
	if base == "" {
		resp["reason"] = "no base branch found"
		writeJSON(w, resp)
		return
	}
	head := gitRevParse(root, "HEAD")
	mergeBase := gitMergeBase(root, base, "HEAD")
	if head == "" || mergeBase == "" {
		resp["reason"] = "cannot find a common ancestor with " + base
		writeJSON(w, resp)
		return
	}
	files := gitRangeFiles(root, mergeBase, head)
	if files == nil {
		files = []CommitFile{}
	}
	resp["available"] = true
	resp["base"] = base
	resp["mergeBase"] = mergeBase
	resp["head"] = head
	resp["files"] = files
	writeJSON(w, resp)
}

// gitDefaultBranchRef names the repository's default branch, which is the
// base of that branch itself: the remote default branch (origin/HEAD) when
// known, else origin/main, origin/master, main or master, whichever exists. ""
// when none does. The remote-tracking ref is preferred because a local main is
// often stale.
func gitDefaultBranchRef(root string) string {
	if out, err := gitCmd(root, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD").Output(); err == nil {
		if ref := strings.TrimSpace(string(out)); ref != "" && gitRevParse(root, ref) != "" {
			return ref
		}
	}
	for _, ref := range []string{"origin/main", "origin/master", "main", "master"} {
		if gitRevParse(root, ref) != "" {
			return ref
		}
	}
	return ""
}

// gitRevParse resolves rev to a full commit SHA, or "" when it does not name
// a commit.
func gitRevParse(root, rev string) string {
	out, err := gitCmd(root, "rev-parse", "--verify", "--quiet", rev+"^{commit}").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// graphCommit is one commit of the branch graph.
type graphCommit struct {
	Hash     string `json:"hash"`
	Short    string `json:"short"`
	Subject  string `json:"subject"`
	Author   string `json:"author"`
	Date     string `json:"date"`
	Merge    bool   `json:"merge"`
	Unpushed bool   `json:"unpushed"`
	// Parents are the parent SHAs, first parent first; the terminal UI draws
	// the lanes from them.
	Parents []string `json:"parents"`
	// Class says whose history the commit belongs to: "head" (the branch's own
	// commits, not on the base), "base" (reachable from the base, including the
	// commits the branch lacks and the history under the merge-base) or
	// "remote" (only the upstream has it).
	Class string `json:"class"`
	// Incoming marks a base commit the branch does not have.
	Incoming bool  `json:"incoming,omitempty"`
	at       int64 // commit time, Unix seconds
}

// graphSpec says what a branch graph compares: the checked-out HEAD against
// base, and, when upstream is set, against that ref too.
type graphSpec struct {
	name          string // branch name shown; "HEAD" when detached
	base          string // label of the base
	baseRev       string // what git resolves for the base
	upstream      string // label of the upstream; "" when none
	upstreamRev   string // what git resolves for the upstream
	limit         int
	forceMergeSHA string // merge-base to use instead of computing one, when set
}

// handleTUIGraph describes the checked-out branch as a graph against its base:
// the branch's, the base's and the upstream's commits since the merge-base and
// the history under it (newest first), how far the branch and the base have
// moved apart, and where the branch stands against its upstream. The terminal
// UI polls it, so it only reads refs and bounded logs.
//
// In a pull request review the branch is the pull request's head, the base is
// its base branch, and the "upstream" is the head the forge holds, so the
// commits you added on top of the PR show as unpushed.
func (s *Server) handleTUIGraph(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	root := s.ix.Root()
	limit := 100
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n <= 200 {
		limit = n
	}
	if !gitAvailable(root) {
		writeJSON(w, graphUnavailable("", "not a git repository"))
		return
	}
	spec := graphSpec{name: gitCurrentBranch(root), limit: limit}
	if s.pr != nil {
		s.pr.mu.Lock()
		num, baseRef, headRef, mb, remote := s.pr.meta.Number, s.pr.meta.BaseRef, s.pr.meta.HeadRef, s.pr.diffBase, s.pr.remoteHead()
		srcRepo, srcRemote := s.pr.srcRepo, s.pr.srcRemote
		s.pr.mu.Unlock()
		spec.name = headRef
		spec.base, spec.baseRev = baseRef, prBaseRef(num)
		if gitRevParse(root, spec.baseRev) == "" && srcRepo != "" && srcRemote != "" {
			spec.baseRev = srcRemote + "/" + baseRef
		}
		if mb != "" && mb != "HEAD" {
			spec.forceMergeSHA = mb
		}
		if remote != "" {
			spec.upstream = fmt.Sprintf("PR #%d head", num)
			spec.upstreamRev = remote
		}
	} else {
		spec.baseRev = tuiBaseRef(root)
		spec.base = spec.baseRev
		if up := gitUpstreamRef(root); up != "" {
			spec.upstream, spec.upstreamRev = up, up
		}
	}
	writeJSON(w, gitBranchGraph(root, spec))
}

func graphUnavailable(branch, reason string) map[string]any {
	return map[string]any{"available": false, "reason": reason, "branch": branch, "commits": []graphCommit{}}
}

// gitBranchGraph reads the graph for spec. It is read-only and never fails: a
// ref that does not resolve makes the graph unavailable with the reason.
func gitBranchGraph(root string, spec graphSpec) map[string]any {
	if spec.baseRev == "" {
		return graphUnavailable(spec.name, "no base branch found")
	}
	head := gitRevParse(root, "HEAD")
	if head == "" {
		return graphUnavailable(spec.name, "no commits yet")
	}
	baseHead := gitRevParse(root, spec.baseRev)
	if baseHead == "" {
		return graphUnavailable(spec.name, "cannot resolve "+spec.base)
	}
	mergeBase := spec.forceMergeSHA
	if mergeBase == "" {
		mergeBase = gitMergeBase(root, spec.baseRev, "HEAD")
	}
	if mergeBase == "" {
		return graphUnavailable(spec.name, "cannot find a common ancestor with "+spec.base)
	}
	ahead, behind := gitAheadBehindRef(root, baseHead)
	upHead := ""
	if spec.upstreamRev != "" {
		upHead = gitRevParse(root, spec.upstreamRev)
	}
	// Each part of the graph has its own budget, so a base that moved a lot
	// cannot crowd out the branch's own commits: the branch's commits (those
	// the base lacks; in a pull request, those since its merge-base), the
	// base's commits the branch lacks, the upstream's own and the history
	// under the merge-base. Each walk stops at the merge-base or at a tip.
	ownSince := baseHead
	if spec.forceMergeSHA != "" {
		ownSince = spec.forceMergeSHA
	}
	own := gitGraphCommits(root, spec.limit, "head", "--topo-order", "HEAD", "^"+ownSince)
	incoming := gitGraphCommits(root, spec.limit, "base", "--topo-order", baseHead, "^HEAD")
	for i := range incoming {
		incoming[i].Incoming = true
	}
	var remote []graphCommit
	if upHead != "" {
		remote = gitGraphCommits(root, spec.limit, "remote", "--topo-order", upHead, "^HEAD", "^"+baseHead)
	}
	history := gitGraphCommits(root, spec.limit, "base", mergeBase)
	commits := topoOrder(slices.Concat(own, incoming, remote, history))
	resp := map[string]any{
		"available": true, "branch": spec.name, "head": head,
		"base": spec.base, "baseHead": baseHead, "mergeBase": mergeBase,
		"ahead": ahead, "behind": behind, "commits": commits,
		"more": max(ahead-len(own), 0),
	}
	if upHead != "" {
		resp["upstream"] = spec.upstream
		resp["upstreamHead"] = upHead
		resp["upstreamAhead"], resp["upstreamBehind"] = gitAheadBehindRef(root, upHead)
		pushed := gitRevSet(root, upHead+"..HEAD", graphSetCap)
		for i := range commits {
			commits[i].Unpushed = pushed[commits[i].Hash]
		}
	}
	return resp
}

// graphSetCap bounds the set of pushed commits the graph marks against.
const graphSetCap = 5000

// gitGraphCommits lists at most limit commits of git log's args, all of
// class.
func gitGraphCommits(root string, limit int, class string, args ...string) []graphCommit {
	args = append([]string{"log", fmt.Sprintf("-n%d", limit),
		"--format=%H%x1f%h%x1f%s%x1f%an%x1f%cr%x1f%ct%x1f%P"}, args...)
	out, err := gitCmd(root, args...).Output()
	commits := []graphCommit{}
	if err != nil {
		return commits
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\x1f")
		if len(f) < 7 {
			continue
		}
		at, _ := strconv.ParseInt(f[5], 10, 64)
		parents := strings.Fields(f[6])
		commits = append(commits, graphCommit{Hash: f[0], Short: f[1], Subject: f[2], Author: f[3], Date: f[4],
			Merge: len(parents) > 1, Parents: parents, Class: class, at: at})
	}
	return commits
}

// topoOrder orders commits newest first, never one before one of its
// children, so the lanes can be drawn row by row. Commits of the same age keep
// their order.
func topoOrder(commits []graphCommit) []graphCommit {
	listed := make(map[string]bool, len(commits))
	for _, c := range commits {
		listed[c.Hash] = true
	}
	children := map[string]int{}
	for _, c := range commits {
		for _, p := range c.Parents {
			if listed[p] {
				children[p]++
			}
		}
	}
	out := make([]graphCommit, 0, len(commits))
	done := make([]bool, len(commits))
	for range commits {
		next := -1
		for i, c := range commits {
			if !done[i] && children[c.Hash] == 0 && (next < 0 || c.at > commits[next].at) {
				next = i
			}
		}
		done[next] = true
		out = append(out, commits[next])
		for _, p := range commits[next].Parents {
			if listed[p] {
				children[p]--
			}
		}
	}
	return out
}

// gitRevSet is the set of commits in rng, at most limit of them.
func gitRevSet(root, rng string, limit int) map[string]bool {
	set := map[string]bool{}
	out, err := gitCmd(root, "rev-list", fmt.Sprintf("--max-count=%d", limit), rng).Output()
	if err != nil {
		return set
	}
	for _, h := range strings.Fields(string(out)) {
		set[h] = true
	}
	return set
}

// ---- base branch choice ----
//
// The branch graph and the B view compare the branch with the base it most
// likely came from, which is not always main: a branch cut from dev must show
// dev. The reviewer can override the choice; the override lives for the
// session, per repository (an engine serves one) and branch.

// baseOption is one branch the current branch could be based on.
type baseOption struct {
	Ref    string `json:"ref"`
	Ahead  int    `json:"ahead"`  // commits HEAD has that Ref does not
	Behind int    `json:"behind"` // commits Ref has that HEAD does not
}

// baseNames are the branch names, local or on any remote, that can be a base
// besides the branch's creation point and origin/HEAD. Their order breaks
// ties.
var baseNames = []string{"main", "master", "dev", "develop", "staging", "trunk"}

// baseScanTimeout bounds the git calls of one choice of the base.
const baseScanTimeout = 10 * time.Second

var tuiBases = struct {
	sync.Mutex
	chosen map[string]string // root + NUL + branch -> ref
	scan   sync.Mutex        // held while ranking, so one ranking runs at a time; guards ranked
	ranked map[string]baseRank
	prBase map[string]prBaseEntry // guarded by Mutex
}{chosen: map[string]string{}, ranked: map[string]baseRank{}, prBase: map[string]prBaseEntry{}}

// prBaseEntry is the last answer of the pull request lookup for one branch.
// name is "" when the branch has no open pull request or the lookup failed.
type prBaseEntry struct {
	name string
	at   time.Time
}

const (
	prBaseTimeout = 4 * time.Second  // bounds one lookup
	prBaseTTL     = 5 * time.Minute  // a found base is trusted this long
	prBaseMissTTL = 90 * time.Second // a miss or failure is retried after this
)

// prBaseLookup returns the base branch name of the open pull request whose head
// is branch cur, or "" when it cannot tell. It is a variable so tests can
// replace it.
var prBaseLookup = ghPRBase

// ghPRBase asks the gh CLI. A missing gh, no auth, no network or no pull
// request all give "".
func ghPRBase(ctx context.Context, root, cur string) string {
	gh, err := exec.LookPath("gh")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, prBaseTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, gh, "pr", "view", cur, "--json", "baseRefName", "--jq", ".baseRefName")
	c.Dir = root
	c.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	out, err := c.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// cachedPRBase is the base branch name of cur's pull request, looked up at most
// once per prBaseTTL (prBaseMissTTL after a miss) for each repository and branch.
func cachedPRBase(ctx context.Context, root, cur string) string {
	if cur == "" || cur == "HEAD" {
		return ""
	}
	k := root + "\x00" + cur
	tuiBases.Lock()
	e, ok := tuiBases.prBase[k]
	tuiBases.Unlock()
	if ok {
		ttl := prBaseMissTTL
		if e.name != "" {
			ttl = prBaseTTL
		}
		if time.Since(e.at) < ttl {
			return e.name
		}
	}
	name := prBaseLookup(ctx, root, cur)
	if ctx.Err() != nil {
		return ""
	}
	tuiBases.Lock()
	tuiBases.prBase[k] = prBaseEntry{name, time.Now()}
	tuiBases.Unlock()
	return name
}

// looksLikeSHA reports whether s can be an abbreviated or full commit id.
func looksLikeSHA(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// baseRank is the last ranking of one branch's bases. It holds while the
// candidates stay where they were and HEAD only moves forward, since new
// commits on the branch do not change which base is best.
type baseRank struct {
	head string // HEAD when ranked
	tips string // the candidates and their tips when ranked
	opts []baseOption
}

// baseCandidates is what the base of the current branch is chosen from.
type baseCandidates struct {
	prBase     map[string]bool // the base of its open pull request, with remote twins; ranked first
	created    map[string]bool // the branch it was created from, with its remote twins when it is local
	own        map[string]bool // the commits made on it, from its reflog
	remoteHead string          // origin/HEAD's target, "" when unset
	refs       []string        // every candidate
	tips       string          // changes when any candidate moves
}

// baseGit runs git for the base choice, bounded by ctx, and returns its
// trimmed output.
func baseGit(ctx context.Context, root string, args ...string) (string, error) {
	c := gitCmd(root, args...)
	out, err := exec.CommandContext(ctx, c.Path, c.Args[1:]...).Output()
	return strings.TrimSpace(string(out)), err
}

// gitBaseCandidates lists the branches branch cur can be based on: the base of
// its open pull request, the one it was created from (and those branches'
// remote twins; when it was created from a bare commit, the branches at that
// commit), origin/HEAD's target, and the local and remote branches named in
// baseNames, whichever exist. cur and its remote twins are left out.
func gitBaseCandidates(ctx context.Context, root, cur string) baseCandidates {
	c := baseCandidates{own: map[string]bool{}, created: map[string]bool{}, prBase: map[string]bool{}}
	created := ""
	var atCommit []string // refs at the commit it was created from, when that is not a branch name
	if cur != "" && cur != "HEAD" {
		if out, err := baseGit(ctx, root, "reflog", "show", "--format=%H %gs", "refs/heads/"+cur, "--"); err == nil && out != "" {
			lines := strings.Split(out, "\n")
			for _, l := range lines {
				if sha, msg, _ := strings.Cut(l, " "); strings.HasPrefix(msg, "commit") {
					c.own[sha] = true
				}
			}
			at, msg, _ := strings.Cut(lines[len(lines)-1], " ")
			if from, ok := strings.CutPrefix(msg, "branch: Created from "); ok {
				if from == "HEAD" {
					from = gitCheckoutSource(ctx, root, cur, at)
				}
				created = strings.TrimPrefix(strings.TrimPrefix(from, "refs/heads/"), "refs/remotes/")
			}
		}
	}
	if looksLikeSHA(created) {
		if sha, err := baseGit(ctx, root, "rev-parse", "--verify", "--quiet", created+"^{commit}"); err == nil && sha != "" {
			created = ""
			if out, err := baseGit(ctx, root, "for-each-ref", "--points-at", sha, "--format=%(refname)", "refs/heads", "refs/remotes"); err == nil {
				for _, r := range strings.Fields(out) {
					if !strings.HasSuffix(r, "/HEAD") {
						atCommit = append(atCommit, r)
					}
				}
			}
		}
	}
	pr := cachedPRBase(ctx, root, cur)
	if out, err := baseGit(ctx, root, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		c.remoteHead = out
	}
	args := []string{"for-each-ref", "--sort=refname", "--format=%(objectname) %(refname)"}
	named := map[string]bool{}
	for _, n := range baseNames {
		named[n] = true
		args = append(args, "refs/heads/"+n, "refs/remotes/*/"+n)
	}
	for _, r := range []string{created, c.remoteHead} {
		if r != "" {
			args = append(args, "refs/heads/"+r, "refs/remotes/"+r)
		}
	}
	if created != "" {
		args = append(args, "refs/remotes/*/"+created)
	}
	if pr != "" {
		args = append(args, "refs/heads/"+pr, "refs/remotes/*/"+pr)
	}
	atCreation := map[string]bool{}
	for _, r := range atCommit {
		args = append(args, r)
		atCreation[strings.TrimPrefix(strings.TrimPrefix(r, "refs/heads/"), "refs/remotes/")] = true
	}
	out, err := baseGit(ctx, root, args...)
	if err != nil {
		return c
	}
	seen := map[string]bool{}
	createdLocal := false // local branches sort before remote ones
	var tips strings.Builder
	for _, line := range strings.Split(out, "\n") {
		sha, full, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		short, name, remote := "", "", false
		if s, ok := strings.CutPrefix(full, "refs/heads/"); ok {
			short, name = s, s
		} else if s, ok := strings.CutPrefix(full, "refs/remotes/"); ok {
			_, name, _ = strings.Cut(s, "/")
			short, remote = s, true
		}
		fromCreated := created != "" && (short == created || remote && createdLocal && name == created) || atCreation[short]
		fromPR := pr != "" && name == pr
		if short == "" || seen[short] || !named[name] && short != c.remoteHead && !fromCreated && !fromPR {
			continue
		}
		if cur != "HEAD" && (short == cur || strings.HasSuffix(short, "/"+cur)) {
			continue
		}
		seen[short] = true
		if fromCreated {
			c.created[short] = true
			createdLocal = createdLocal || !remote
		}
		if fromPR {
			c.prBase[short] = true
		}
		tips.WriteString(sha + " " + short + "\n")
		c.refs = append(c.refs, short)
	}
	c.tips = tips.String()
	return c
}

// gitCheckoutSource names what HEAD's reflog says HEAD moved from when it
// moved to branch at commit sha ("checkout: moving from <X> to <branch>"),
// the earliest such move, which is the one that created the branch. "" when
// HEAD's reflog has none.
func gitCheckoutSource(ctx context.Context, root, branch, sha string) string {
	out, err := baseGit(ctx, root, "reflog", "show", "--format=%H %gs", "--fixed-strings", "--grep-reflog= to "+branch, "HEAD", "--")
	if err != nil {
		return ""
	}
	from := ""
	for _, l := range strings.Split(out, "\n") {
		h, msg, _ := strings.Cut(l, " ")
		if x, ok := strings.CutPrefix(msg, "checkout: moving from "); ok && h == sha {
			if src, ok := strings.CutSuffix(x, " to "+branch); ok {
				from = src
			}
		}
	}
	return from
}

// rankBases measures every candidate against HEAD and orders them best first:
// the base of the branch's open pull request (of it and its remote twins the
// one with the fewest commits ahead); the branch's creation point, or of it and its remote twins the one with the
// fewest commits ahead; then the candidates that can be a base before
// those that contain HEAD or meet it on one of the branch's own commits (a
// branch cut from this one, or one it was merged into); then the fewest
// commits ahead, ties going to origin/HEAD, then to baseNames order, remote
// refs before local ones, and by name. A candidate with no common history, or
// that git fails to measure, is left out.
func rankBases(ctx context.Context, root string, c baseCandidates) []baseOption {
	type ranked struct {
		baseOption
		base bool
	}
	var rs []ranked
	for _, ref := range c.refs {
		counts, err := baseGit(ctx, root, "rev-list", "--left-right", "--count", "HEAD..."+ref, "--")
		if err != nil {
			continue
		}
		mb, err := baseGit(ctx, root, "merge-base", "HEAD", ref)
		if err != nil {
			continue
		}
		var a, b int
		if _, err := fmt.Sscan(counts, &a, &b); err != nil {
			continue
		}
		rs = append(rs, ranked{baseOption{ref, a, b}, (a > 0 || b == 0) && !c.own[mb]})
	}
	order := func(ref string) int {
		if ref == c.remoteHead {
			return -1
		}
		if i := slices.Index(baseNames, ref[strings.LastIndex(ref, "/")+1:]); i >= 0 {
			return i
		}
		return len(baseNames)
	}
	sort.SliceStable(rs, func(i, j int) bool {
		x, y := rs[i], rs[j]
		if xp, yp := c.prBase[x.Ref], c.prBase[y.Ref]; xp != yp {
			return xp
		} else if xp && x.Ahead != y.Ahead {
			return x.Ahead < y.Ahead
		}
		xc, yc := c.created[x.Ref], c.created[y.Ref]
		if xc != yc {
			return xc
		}
		if xc && x.Ahead != y.Ahead {
			return x.Ahead < y.Ahead
		}
		if x.base != y.base {
			return x.base
		}
		if x.Ahead != y.Ahead {
			return x.Ahead < y.Ahead
		}
		if ox, oy := order(x.Ref), order(y.Ref); ox != oy {
			return ox < oy
		}
		if xr, yr := strings.Contains(x.Ref, "/"), strings.Contains(y.Ref, "/"); xr != yr {
			return xr
		}
		return x.Ref < y.Ref
	})
	opts := make([]baseOption, len(rs))
	for i, r := range rs {
		opts[i] = r.baseOption
	}
	return opts
}

// gitBaseOptions ranks the bases of branch cur, best first (see rankBases).
// One ranking runs at a time. The last one is reused while its candidates
// have not moved and HEAD has only moved forward, unless fresh asks for
// current counts.
func gitBaseOptions(root, cur string, fresh bool) []baseOption {
	ctx, cancel := context.WithTimeout(context.Background(), baseScanTimeout)
	defer cancel()
	c := gitBaseCandidates(ctx, root, cur)
	head, err := baseGit(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return nil
	}
	k := root + "\x00" + cur
	tuiBases.scan.Lock()
	defer tuiBases.scan.Unlock()
	if last, ok := tuiBases.ranked[k]; ok && !fresh && last.tips == c.tips {
		if last.head == head {
			return last.opts
		}
		if _, err := baseGit(ctx, root, "merge-base", "--is-ancestor", last.head, head); err == nil {
			last.head = head
			tuiBases.ranked[k] = last
			return last.opts
		}
	}
	opts := rankBases(ctx, root, c)
	if ctx.Err() == nil {
		tuiBases.ranked[k] = baseRank{head, c.tips, opts}
	}
	return opts
}

// tuiBaseRef is the ref the current branch is compared with: the reviewer's
// choice while it still resolves; on the default branch, the default branch;
// else the best of gitBaseOptions. "" when there is nothing to compare with.
func tuiBaseRef(root string) string {
	cur := gitCurrentBranch(root)
	tuiBases.Lock()
	chosen := tuiBases.chosen[root+"\x00"+cur]
	tuiBases.Unlock()
	if chosen != "" && gitRevParse(root, chosen) != "" {
		return chosen
	}
	def := gitDefaultBranchRef(root)
	if def != "" && cur != "HEAD" && (cur == def || strings.HasSuffix(def, "/"+cur)) {
		return def
	}
	if opts := gitBaseOptions(root, cur, false); len(opts) > 0 {
		return opts[0].Ref
	}
	return ""
}

// handleTUIBases lists the branches the reviewer can pick as the base, with
// the one in use and whether it was chosen. GET reads; POST {"base": ref}
// chooses, and an empty ref goes back to the automatic choice.
func (s *Server) handleTUIBases(w http.ResponseWriter, r *http.Request) {
	root := s.ix.Root()
	if s.pr != nil {
		fail(w, http.StatusConflict, "a pull request's base is fixed by the pull request")
		return
	}
	if !gitAvailable(root) {
		fail(w, http.StatusBadRequest, "not a git repository")
		return
	}
	cur := gitCurrentBranch(root)
	k := root + "\x00" + cur
	if r.Method == http.MethodPost {
		if !localPost(w, r) {
			return
		}
		var body struct {
			Base string `json:"base"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
			fail(w, http.StatusBadRequest, "bad request")
			return
		}
		if body.Base != "" {
			ctx, cancel := context.WithTimeout(r.Context(), baseScanTimeout)
			defer cancel()
			if !slices.Contains(gitBaseCandidates(ctx, root, cur).refs, body.Base) {
				fail(w, http.StatusBadRequest, "not a branch that can be a base: "+body.Base)
				return
			}
		}
		tuiBases.Lock()
		if body.Base == "" {
			delete(tuiBases.chosen, k)
		} else {
			tuiBases.chosen[k] = body.Base
		}
		tuiBases.Unlock()
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	tuiBases.Lock()
	chosen := tuiBases.chosen[k]
	tuiBases.Unlock()
	opts := gitBaseOptions(root, cur, true)
	if opts == nil {
		opts = []baseOption{}
	}
	current := tuiBaseRef(root)
	writeJSON(w, map[string]any{"branch": cur, "current": current, "chosen": chosen != "" && chosen == current, "bases": opts})
}

// handleTUIFetch fetches the remote the graph's base lives on, so the base
// lane moves when its remote did. It is the only thing that moves a remote ref
// without a push or pull, and it runs only when the reviewer asks. A base that
// is a local branch has no remote, and a pull request's base is fetched by the
// pull request session, so both are refused.
func (s *Server) handleTUIFetch(w http.ResponseWriter, r *http.Request) {
	if !localPost(w, r) {
		return
	}
	if s.pr != nil {
		fail(w, http.StatusConflict, "a pull request's base is updated by pulling (U)")
		return
	}
	root := s.ix.Root()
	if !gitAvailable(root) {
		fail(w, http.StatusBadRequest, "not a git repository")
		return
	}
	base := tuiBaseRef(root)
	remote := gitRemoteOfRef(root, base)
	if remote == "" {
		if base == "" {
			fail(w, http.StatusConflict, "no base branch to fetch")
		} else {
			fail(w, http.StatusConflict, base+" is a local branch: there is no remote to fetch")
		}
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", gitCmd(root, "fetch", "--no-tags", "--prune", remote).Args[1:]...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		fail(w, http.StatusBadGateway, "git fetch "+remote+": "+strings.TrimSpace(string(out)))
		return
	}
	if s.gitWatcher != nil {
		s.gitWatcher.Trigger()
	}
	writeJSON(w, map[string]any{"ok": true, "message": "fetched " + remote})
}

// gitRemoteOfRef returns the configured remote ref (e.g. "origin/main") lives
// on, or "" when ref is not a remote-tracking branch.
func gitRemoteOfRef(root, ref string) string {
	name, _, ok := strings.Cut(strings.TrimPrefix(ref, "refs/remotes/"), "/")
	if !ok || name == "" {
		return ""
	}
	out, err := gitCmd(root, "remote").Output()
	if err != nil {
		return ""
	}
	for _, r := range strings.Fields(string(out)) {
		if r == name {
			return name
		}
	}
	return ""
}
