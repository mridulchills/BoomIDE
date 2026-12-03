package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"px0/internal/tui"
	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/handoff"
	"px0/internal/tui/herdr"
	"px0/internal/tui/nav"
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
	nav.Install(&cfg, client) // file finder, workspace search, file viewer, editor hand-off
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

// startTUIEngine serves the engine for root on a loopback ephemeral port and
// returns its base URL and a function that shuts it down. The workspace is
// indexed in the background so the first frame never waits on a big tree; the
// engine announces readiness on its change stream.
func startTUIEngine(root string) (baseURL string, stop func(), err error) {
	ln, addr, err := listen("127.0.0.1", 0)
	if err != nil {
		return "", nil, err
	}
	ix := NewIndex(root)
	pxSrv := NewServer(ix, nil)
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
