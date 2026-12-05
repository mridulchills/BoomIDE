package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui"
	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/gitactions"
	"px0/internal/tui/handoff"
	"px0/internal/tui/herdr"
	"px0/internal/tui/nav"
	"px0/internal/tui/prreview"
	"px0/internal/ui"
)

// runTUI implements `px0 tui [directory | github-pr-url]`: the terminal review
// UI. It starts the same engine the browser UI uses on a loopback ephemeral
// port inside this process and hands the terminal UI only that address, so the
// UI reaches the engine through its public JSON API and never through its
// internals. A pull request URL opens that pull request for review; the
// current directory still serves the local changes it can switch back to.
func runTUI(args []string) {
	dir, origin, err := parseTUIArgs(args, os.Stderr)
	if err != nil {
		os.Exit(2)
	}
	prURL := ""
	if _, _, ok := DetectPRURL(dir); ok {
		dir, prURL = ".", dir
	}
	root, _, _, err := resolveTarget(dir)
	if err != nil {
		fatal(err)
	}
	ui.Quiet = true // the screen belongs to the TUI
	disableGitPrompts(root)

	baseURL, stop, err := startTUIEngine(root)
	if err != nil {
		fatal(err)
	}
	// The pull request reviewer swaps its engine in and out of the switch, so
	// the app keeps one client whether it shows local changes or a pull request.
	// Git actions always act on the local repository.
	local := engine.NewHTTP(baseURL, nil)
	sw := engine.NewSwitch(local)
	reviewer := prreview.New(prreview.Config{
		Switch: sw,
		Local:  engine.NewPRHTTP(baseURL, nil),
		Opener: tuiPROpener{cwd: root},
	})
	cfg := app.Config{
		Engine: sw,
		Graph:  sw, // the branch graph follows the engine: local workspace or pull request
		Sink:   herdr.NewSink(herdr.NewCLI(herdr.ExecRunner(herdrBin(os.Getenv)), herdr.UnixSocket(os.Getenv("HERDR_SOCKET_PATH"))), origin),
	}
	installTUIFeatures(&cfg, local, reviewer)
	handoff.Install(&cfg)
	reviewer.Extend(&cfg)
	nav.Install(&cfg, sw) // file finder, workspace search, file viewer, editor hand-off

	if prURL != "" {
		fmt.Fprintf(os.Stderr, "boomide: opening %s\n", prURL)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		_, err := reviewer.Open(ctx, prURL, func(msg string) { fmt.Fprintln(os.Stderr, "boomide:", msg) })
		cancel()
		if err != nil {
			reviewer.Close()
			stop()
			fatal(err)
		}
	}
	runErr := tui.Run(tui.Options{App: cfg})
	reviewer.Close()
	stop()
	if runErr != nil {
		fatal(fmt.Errorf("tui: %w", runErr))
	}
}

// installTUIFeatures adds the agent hand-off, the git actions on the local
// repository and pull request review to cfg. Git and review both bind `c` in
// the diff: it comments on the selection while a pull request is under review
// and commits otherwise. The graph's fetch is refused while a pull request is
// under review: the graph shows the pull request's base, and the git actions
// would fetch the local repository's.
func installTUIFeatures(cfg *app.Config, git engine.Git, reviewer *prreview.Reviewer) {
	handoff.Install(cfg)
	gitactions.Install(cfg, git)
	reviewer.Extend(cfg)
	comment, commit := cfg.Actions[prreview.ActComment], cfg.Actions[gitactions.Commit]
	cfg.Actions[prreview.ActComment] = func(h app.Host) tea.Cmd {
		if _, ok := reviewer.Active(); ok {
			return comment(h)
		}
		return commit(h)
	}
	fetch := cfg.Actions[gitactions.Fetch]
	cfg.Actions[gitactions.Fetch] = func(h app.Host) tea.Cmd {
		if _, ok := reviewer.Active(); ok {
			return app.NotifyError("No fetch in a pull request review: the graph shows the pull request's base")
		}
		return fetch(h)
	}
}

// parseTUIArgs reads `px0 tui [--herdr-origin <pane>] [directory | github-pr-url]`.
// The origin is the herdr pane of the agent px0 was opened from; `px0 herdr
// toggle` sets it.
func parseTUIArgs(args []string, out io.Writer) (dir, origin string, err error) {
	fs := flag.NewFlagSet("boomide tui", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&origin, "herdr-origin", "", "herdr pane id of the agent pane BoomIDE was opened from (set by `boomide herdr toggle`)")
	if err := fs.Parse(args); err != nil {
		return "", "", err
	}
	dir = "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	return dir, origin, nil
}

// disableGitPrompts makes git, and the ssh it runs, fail with an error instead
// of asking for a password or passphrase on the terminal the TUI is drawing on.
// An ssh the user chose for root (GIT_SSH_COMMAND, GIT_SSH or core.sshCommand)
// is left alone, since GIT_SSH_COMMAND would override it.
func disableGitPrompts(root string) {
	os.Setenv("GIT_TERMINAL_PROMPT", "0")
	if _, ok := os.LookupEnv("GIT_SSH_COMMAND"); ok {
		return
	}
	if _, ok := os.LookupEnv("GIT_SSH"); ok {
		return
	}
	if out, _ := gitCmd(root, "config", "--get", "core.sshCommand").Output(); strings.TrimSpace(string(out)) != "" {
		return
	}
	os.Setenv("GIT_SSH_COMMAND", "ssh -o BatchMode=yes")
}

// startTUIEngine serves the engine for root on a loopback ephemeral port and
// returns its base URL and a function that shuts it down. The workspace is
// indexed in the background so the first frame never waits on a big tree; the
// engine announces readiness on its change stream. The coding harness chosen
// in settings writes commit messages, as it does for the browser UI.
func startTUIEngine(root string) (baseURL string, stop func(), err error) {
	return serveTUIEngine(root, nil)
}

// serveTUIEngine is startTUIEngine for a workspace that may be a pull request
// checkout: with pr set the engine reviews it, diffing against its merge base.
func serveTUIEngine(root string, pr *prSession) (baseURL string, stop func(), err error) {
	agent, err := newAgentManager(root, "", nil)
	if err != nil {
		return "", nil, err
	}
	ln, addr, err := listen("127.0.0.1", 0)
	if err != nil {
		return "", nil, err
	}
	ix := NewIndex(root)
	pxSrv := NewServer(ix, nil)
	pxSrv.registerTUIRoutes()
	if pr != nil {
		pxSrv.SetPR(pr)
	}
	pxSrv.SetAgent(agent)
	srv := &http.Server{Handler: pxSrv}
	srv.RegisterOnShutdown(pxSrv.EndStreams)
	go srv.Serve(ln)
	go func() {
		ix.Build()
		pxSrv.gitWatcher.Trigger()
	}()
	stop = func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		pxSrv.gitWatcher.Stop()
	}
	return "http://" + addr, stop, nil
}
