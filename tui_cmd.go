package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"px0/internal/tui"
	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/ui"
)

// runTUI implements `px0 tui [dir]`: the terminal review UI. It starts the
// same engine the browser UI uses on a loopback ephemeral port inside this
// process and hands the terminal UI only that address, so the UI reaches the
// engine through its public JSON API and never through its internals.
func runTUI(args []string) {
	dir := "."
	if len(args) > 0 {
		dir = args[0]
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
	runErr := tui.Run(tui.Options{App: app.Config{Engine: engine.NewHTTP(baseURL, nil)}})
	stop()
	if runErr != nil {
		fatal(fmt.Errorf("tui: %w", runErr))
	}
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
