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

	"px0/internal/tui"
	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/gitactions"
	"px0/internal/tui/handoff"
	"px0/internal/tui/herdr"
	"px0/internal/ui"
)

// runTUI implements `px0 tui [dir]`: the terminal review UI. It starts the
// same engine the browser UI uses on a loopback ephemeral port inside this
// process and hands the terminal UI only that address, so the UI reaches the
// engine through its public JSON API and never through its internals.
func runTUI(args []string) {
	dir, origin, err := parseTUIArgs(args, os.Stderr)
	if err != nil {
		os.Exit(2)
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
	client := engine.NewHTTP(baseURL, nil)
	cfg := app.Config{
		Engine: client,
		Sink:   herdr.NewSink(herdr.NewCLI(herdr.ExecRunner(herdrBin(os.Getenv)), herdr.UnixSocket(os.Getenv("HERDR_SOCKET_PATH"))), origin),
	}
	handoff.Install(&cfg)
	gitactions.Install(&cfg, client)
	runErr := tui.Run(tui.Options{App: cfg})
	stop()
	if runErr != nil {
		fatal(fmt.Errorf("tui: %w", runErr))
	}
}

// parseTUIArgs reads `px0 tui [--herdr-origin <pane>] [directory]`. The origin
// is the herdr pane of the agent px0 was opened from; `px0 herdr toggle` sets it.
func parseTUIArgs(args []string, out io.Writer) (dir, origin string, err error) {
	fs := flag.NewFlagSet("px0 tui", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&origin, "herdr-origin", "", "herdr pane id of the agent pane px0 was opened from (set by `px0 herdr toggle`)")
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
	}
	return "http://" + addr, stop, nil
}
