package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"px0/internal/settings"
	"px0/internal/tui/engine"
	"px0/internal/tui/prreview"
)

// tui_pr.go is what `px0 tui` needs from the engine to review pull requests:
// an opener that checks a PR out and serves it on its own loopback engine, and
// the one endpoint the existing PR API lacks, the list of open PRs.

// registerTUIRoutes adds the endpoints that exist only for the terminal UI.
func (s *Server) registerTUIRoutes() {
	s.mux.HandleFunc(s.routePath("/api/tui/pr/list"), s.handleTUIPRList)
}

// tuiPROpener opens pull requests for the terminal UI. Each one is checked out
// exactly as `px0 <pr-url>` does it (worktree of a local clone when there is
// one, otherwise a shallow clone) and served by its own in-process engine, so
// the UI reads its merge-base diff and uses its /api/pr endpoints unchanged.
type tuiPROpener struct{ cwd string }

// Open implements prreview.Opener.
func (o tuiPROpener) Open(ctx context.Context, rawURL string, progress func(string)) (prreview.Session, error) {
	provider, target, ok := DetectPRURL(strings.TrimSpace(rawURL))
	if !ok {
		return prreview.Session{}, fmt.Errorf("not a pull request URL (expected https://github.com/owner/repo/pull/123)")
	}
	if provider.Name() != "github" {
		return prreview.Session{}, fmt.Errorf("boomide tui reviews GitHub pull requests only")
	}
	if _, err := exec.LookPath("git"); err != nil {
		return prreview.Session{}, fmt.Errorf("git is required for pull request review")
	}
	cloneDir := o.cwd
	if top, _ := findPRRemote(cloneDir, target.Owner, target.Repo); top == "" {
		st := &wbStore{path: workbenchStorePath()}
		if known := knownClone(st.Load(), target.Owner+"/"+target.Repo); known != "" {
			cloneDir = known
		}
	}
	pr, err := checkoutPR(ctx, provider, target, cloneDir, progress)
	if err != nil {
		return prreview.Session{}, err
	}
	base, stop, err := serveTUIEngine(pr.Root(), pr)
	if err != nil {
		pr.Close()
		return prreview.Session{}, err
	}
	return prreview.Session{
		Client: engine.NewHTTP(base, nil),
		API:    engine.NewPRHTTP(base, nil),
		Root:   pr.Root(),
		Close:  func() { stop(); pr.Close() },
	}, nil
}

// prListQuery asks GitHub for a repository's newest open pull requests with
// their review decision, which the REST list does not carry, and whether there
// are older ones.
const prListQuery = `query($o:String!,$r:String!){repository(owner:$o,name:$r){pullRequests(states:OPEN,first:50,orderBy:{field:CREATED_AT,direction:DESC}){pageInfo{hasNextPage} nodes{number title url isDraft reviewDecision author{login}}}}}`

// tuiPRSummary is one open pull request in the list reply.
type tuiPRSummary struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Author string `json:"author"`
	URL    string `json:"url"`
	Draft  bool   `json:"draft"`
	Review string `json:"review"`
}

// handleTUIPRList lists the open pull requests of the repository this engine
// serves: the PR's own repository during a review, otherwise the workspace's
// origin. Always live from GitHub; a missing token is answered with the step
// that fixes it.
func (s *Server) handleTUIPRList(w http.ResponseWriter, r *http.Request) {
	provider, target, ok := s.forgeTarget()
	if !ok {
		fail(w, http.StatusBadRequest, "this workspace's git remote is not on a forge BoomIDE knows")
		return
	}
	if provider.Name() != "github" {
		fail(w, http.StatusBadRequest, "boomide tui lists GitHub pull requests only")
		return
	}
	owner, repo := target.Owner, target.Repo
	if owner == "" || repo == "" {
		root := s.ix.Root()
		_, path, found := remoteHostPath(gitRemoteURL(root, gitCurrentBranch(root)))
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if !found || len(parts) != 2 {
			fail(w, http.StatusBadRequest, "cannot tell which GitHub repository this workspace belongs to (no origin remote)")
			return
		}
		owner, repo = parts[0], parts[1]
	}
	token := ""
	if s.pr != nil {
		token = s.pr.getToken()
	} else {
		token, _ = provider.ResolveToken(settings.Read(), target)
	}
	if token == "" {
		fail(w, http.StatusUnauthorized, "BoomIDE has no GitHub token, and listing pull requests needs one. Run `gh auth login` in a shell (BoomIDE reads that login), or set GITHUB_TOKEN, then press R again.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	prs, more, err := listOpenPRs(ctx, owner, repo, token)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]any{"prs": prs, "more": more})
}

// listOpenPRs reads the newest open pull requests of owner/repo. more says
// GitHub has older open pull requests than the ones returned.
func listOpenPRs(ctx context.Context, owner, repo, token string) (prs []tuiPRSummary, more bool, err error) {
	resp, err := githubRequest(ctx, http.MethodPost, "/graphql", token, map[string]any{
		"query": prListQuery, "variables": map[string]string{"o": owner, "r": repo},
	})
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("github: list pull requests: %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var r struct {
		Data struct {
			Repository *struct {
				PullRequests struct {
					PageInfo struct {
						HasNextPage bool `json:"hasNextPage"`
					} `json:"pageInfo"`
					Nodes []struct {
						Number         int    `json:"number"`
						Title          string `json:"title"`
						URL            string `json:"url"`
						IsDraft        bool   `json:"isDraft"`
						ReviewDecision string `json:"reviewDecision"`
						Author         *struct {
							Login string `json:"login"`
						} `json:"author"`
					} `json:"nodes"`
				} `json:"pullRequests"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, false, fmt.Errorf("github: list pull requests: %w", err)
	}
	if len(r.Errors) > 0 {
		return nil, false, fmt.Errorf("github: list pull requests: %s", r.Errors[0].Message)
	}
	if r.Data.Repository == nil {
		return nil, false, fmt.Errorf("github: repository %s/%s not found (or the token cannot see it)", owner, repo)
	}
	out := []tuiPRSummary{}
	for _, n := range r.Data.Repository.PullRequests.Nodes {
		s := tuiPRSummary{Number: n.Number, Title: n.Title, URL: n.URL, Draft: n.IsDraft,
			Review: strings.ToLower(strings.ReplaceAll(n.ReviewDecision, "_", " "))}
		if n.Author != nil {
			s.Author = n.Author.Login
		}
		out = append(out, s)
	}
	return out, r.Data.Repository.PullRequests.PageInfo.HasNextPage, nil
}
