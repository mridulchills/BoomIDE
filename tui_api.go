package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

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

// handleTUIBranch describes the current branch against the repository's
// default branch: the merge-base, HEAD, and the files changed between them.
// A file's own diff is then read with /api/diff?base=<mergeBase>&ref=<head>.
// available is false (200) when there is no default branch to compare with.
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
		resp["reason"] = "no default branch (main or master) found"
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

// gitDefaultBranchRef names the ref the current branch is compared with: the
// remote default branch (origin/HEAD) when known, else origin/main,
// origin/master, main or master, whichever exists. "" when none does. The
// remote-tracking ref is preferred because a local main is often stale.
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
// the commits since the merge-base (newest first), how far the branch and the
// base have moved apart, and where the branch stands against its upstream. The
// terminal UI polls it, so it only reads refs and one bounded log.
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
		return graphUnavailable(spec.name, "no default branch (main or master) found")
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
	commits := gitGraphCommits(root, mergeBase+"..HEAD", spec.limit)
	resp := map[string]any{
		"available": true, "branch": spec.name, "head": head,
		"base": spec.base, "baseHead": baseHead, "mergeBase": mergeBase,
		"ahead": ahead, "behind": behind, "commits": commits,
		"more": max(ahead-len(commits), 0),
	}
	if spec.upstreamRev != "" {
		if up := gitRevParse(root, spec.upstreamRev); up != "" {
			resp["upstream"] = spec.upstream
			resp["upstreamAhead"], resp["upstreamBehind"] = gitAheadBehindRef(root, up)
			pushed := gitRevSet(root, up+"..HEAD", spec.limit)
			for i := range commits {
				commits[i].Unpushed = pushed[commits[i].Hash]
			}
		}
	}
	return resp
}

// gitGraphCommits lists the commits in rng, newest first, at most limit.
func gitGraphCommits(root, rng string, limit int) []graphCommit {
	out, err := gitCmd(root, "log", fmt.Sprintf("-n%d", limit),
		"--format=%H%x1f%h%x1f%s%x1f%an%x1f%cr%x1f%P", rng).Output()
	commits := []graphCommit{}
	if err != nil {
		return commits
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\x1f")
		if len(f) < 6 {
			continue
		}
		commits = append(commits, graphCommit{Hash: f[0], Short: f[1], Subject: f[2], Author: f[3], Date: f[4],
			Merge: len(strings.Fields(f[5])) > 1})
	}
	return commits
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

var tuiBases = struct {
	sync.Mutex
	chosen map[string]string // root + NUL + branch -> ref
	auto   map[string]autoBase
}{chosen: map[string]string{}, auto: map[string]autoBase{}}

// autoBase caches the automatic choice for one state of the refs, so polling
// the graph does not rerun a rev-list per remote branch every time.
type autoBase struct{ key, ref string }

// preferredBases orders ties: the conventional default branches first.
var preferredBases = []string{"main", "master", "dev", "develop"}

// gitBaseOptions lists the branches HEAD could be based on, best first: the
// fewest commits on the branch since the merge-base, ties going to origin/HEAD,
// then the conventional names, then alphabetically. The current branch's own
// refs (and its same-named remote twin) are left out, since they would always
// win; an upstream with another name, such as origin/main for a branch cut from
// it, is the likeliest base there is.
func gitBaseOptions(root string) []baseOption {
	refs, _ := gitRefTips(root)
	cur := gitCurrentBranch(root)
	remoteHead := ""
	if out, err := gitCmd(root, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD").Output(); err == nil {
		remoteHead = strings.TrimSpace(string(out))
	}
	var opts []baseOption
	for _, r := range refs {
		if cur != "HEAD" && (r == cur || strings.HasSuffix(r, "/"+cur)) {
			continue
		}
		a, b := gitAheadBehindRef(root, r)
		opts = append(opts, baseOption{Ref: r, Ahead: a, Behind: b})
	}
	rank := func(ref string) int {
		if ref == remoteHead {
			return -1
		}
		name := ref[strings.LastIndex(ref, "/")+1:]
		for i, p := range preferredBases {
			if name == p {
				return i
			}
		}
		return len(preferredBases)
	}
	// A branch that contains HEAD (strictly ahead of it) is a child, not a base,
	// unless nothing else is left: a branch already merged into main keeps main.
	var parents []baseOption
	for _, o := range opts {
		if o.Ahead > 0 || o.Behind == 0 {
			parents = append(parents, o)
		}
	}
	if len(parents) > 0 {
		opts = parents
	}
	sort.SliceStable(opts, func(i, j int) bool {
		a, b := opts[i], opts[j]
		if a.Ahead != b.Ahead {
			return a.Ahead < b.Ahead
		}
		if ra, rb := rank(a.Ref), rank(b.Ref); ra != rb {
			return ra < rb
		}
		// Remote refs before local ones, then by name.
		if ar, br := strings.Contains(a.Ref, "/"), strings.Contains(b.Ref, "/"); ar != br {
			return ar
		}
		return a.Ref < b.Ref
	})
	return opts
}

// gitRefTips lists every branch ref to consider (remote ones, and local ones
// that have no remote twin) and a key that changes when any of them moves.
func gitRefTips(root string) (refs []string, key string) {
	out, err := gitCmd(root, "for-each-ref", "--format=%(objectname) %(refname)", "refs/remotes", "refs/heads").Output()
	if err != nil {
		return nil, ""
	}
	type tip struct{ sha, short string }
	var remote, local []tip
	var sb strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		sha, name, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		sb.WriteString(line + "\n")
		switch {
		case strings.HasPrefix(name, "refs/remotes/"):
			s := strings.TrimPrefix(name, "refs/remotes/")
			if !strings.HasSuffix(s, "/HEAD") {
				remote = append(remote, tip{sha, s})
			}
		case strings.HasPrefix(name, "refs/heads/"):
			local = append(local, tip{sha, strings.TrimPrefix(name, "refs/heads/")})
		}
	}
	for _, r := range remote {
		refs = append(refs, r.short)
	}
	for _, l := range local {
		twin := false
		for _, r := range remote {
			if strings.HasSuffix(r.short, "/"+l.short) {
				twin = true
				break
			}
		}
		if !twin {
			refs = append(refs, l.short)
		}
	}
	return refs, sb.String()
}

// tuiBaseRef is the ref the current branch is compared with: the reviewer's
// choice while it still resolves, else the most likely base. "" when there is
// nothing to compare with.
func tuiBaseRef(root string) string {
	cur := gitCurrentBranch(root)
	k := root + "\x00" + cur
	tuiBases.Lock()
	chosen := tuiBases.chosen[k]
	tuiBases.Unlock()
	if chosen != "" && gitRevParse(root, chosen) != "" {
		return chosen
	}
	def := gitDefaultBranchRef(root)
	// On the default branch itself the default branch is the base.
	if def != "" && cur != "HEAD" && (cur == def || strings.HasSuffix(def, "/"+cur)) {
		return def
	}
	_, refKey := gitRefTips(root)
	key := gitRevParse(root, "HEAD") + "\n" + gitUpstreamRef(root) + "\n" + refKey
	tuiBases.Lock()
	if a, ok := tuiBases.auto[k]; ok && a.key == key {
		tuiBases.Unlock()
		return a.ref
	}
	tuiBases.Unlock()
	ref := def
	if opts := gitBaseOptions(root); len(opts) > 0 {
		ref = opts[0].Ref
	}
	tuiBases.Lock()
	tuiBases.auto[k] = autoBase{key, ref}
	tuiBases.Unlock()
	return ref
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
	k := root + "\x00" + gitCurrentBranch(root)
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
		ok := body.Base == ""
		for _, o := range gitBaseOptions(root) {
			ok = ok || o.Ref == body.Base
		}
		if !ok {
			fail(w, http.StatusBadRequest, "not a branch that can be a base: "+body.Base)
			return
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
	opts := gitBaseOptions(root)
	if opts == nil {
		opts = []baseOption{}
	}
	cur := tuiBaseRef(root)
	writeJSON(w, map[string]any{"branch": gitCurrentBranch(root), "current": cur, "chosen": chosen != "" && chosen == cur, "bases": opts})
}
