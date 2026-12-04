package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"px0/internal/settings"
)

// The terminal UI commits only what the reviewer staged. The browser's
// /api/git/commit and /api/git/commit-message stage every change when the
// index is empty; these two refuse instead, so a file list that lags the index
// can never turn a commit into `git add -A`.

// errTUINothingStaged is the refusal both endpoints give for an empty index.
const errTUINothingStaged = "nothing is staged; stage changes before committing"

// tuiStagedOrFail returns the staged files, or refuses with 409 when there
// are none.
func (s *Server) tuiStagedOrFail(w http.ResponseWriter) ([]string, bool) {
	files := gitStagedFiles(s.ix.Root())
	if len(files) == 0 {
		fail(w, http.StatusConflict, errTUINothingStaged)
		return nil, false
	}
	return files, true
}

// handleTUICommit commits what is staged (POST {message}).
func (s *Server) handleTUICommit(w http.ResponseWriter, r *http.Request) {
	if !localPost(w, r) {
		return
	}
	var body struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil || strings.TrimSpace(body.Message) == "" {
		fail(w, http.StatusBadRequest, "message is required")
		return
	}
	if _, ok := s.tuiStagedOrFail(w); !ok {
		return
	}
	if err := gitCommit(s.ix.Root(), strings.TrimSpace(body.Message)); err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	if s.gitWatcher != nil {
		s.gitWatcher.Trigger()
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleTUICommitMessage starts the selected coding harness writing a commit
// message for the staged diff, with the same prompt and
// git.commitMessageInstruction setting as the browser. It returns the agent
// job, which the client polls through /api/agent/job.
func (s *Server) handleTUICommitMessage(w http.ResponseWriter, r *http.Request) {
	if !localPost(w, r) {
		return
	}
	if !s.agentOrFail(w) {
		return
	}
	files, ok := s.tuiStagedOrFail(w)
	if !ok {
		return
	}
	root := s.ix.Root()
	instruction := ""
	if cfg := settings.Read(); cfg.GitCommitMessageInstruction != nil {
		instruction = strings.TrimSpace(*cfg.GitCommitMessageInstruction)
	}
	job, err := s.agent.StartPrompt("commit message", commitMessagePrompt(files, gitStagedStat(root), gitStagedDiff(root), instruction))
	if err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, errAgentNone) {
			code = http.StatusBadRequest
		}
		fail(w, code, err.Error())
		return
	}
	writeJSON(w, job)
}
