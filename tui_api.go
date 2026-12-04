package main

import (
	"net/http"
	"strings"

	"px0/internal/render"
)

// This file holds the two read-only endpoints `px0 tui` needs that the browser
// UI's API does not already offer; tui_commit.go holds its two commit
// endpoints. Everything else the terminal UI does (stage, push, pull, unpushed
// commits, per-commit files and diffs) goes through the existing endpoints.

// registerTUIRoutes mounts the terminal UI's additive endpoints.
func (s *Server) registerTUIRoutes() {
	s.mux.HandleFunc(s.routePath("/api/tui/pr/list"), s.handleTUIPRList)
	s.mux.HandleFunc(s.routePath("/api/tui/diff"), s.handleTUIDiff)
	s.mux.HandleFunc(s.routePath("/api/tui/branch"), s.handleTUIBranch)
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
	base := gitDefaultBranchRef(root)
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
