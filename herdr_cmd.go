package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"px0/internal/tui/herdr"
)

// runHerdr implements `px0 herdr <command>`. The only command is toggle, which
// a herdr key binding runs (see docs/internals/terminal-ui.md).
func runHerdr(args []string) {
	exe, err := os.Executable()
	if err != nil {
		fatal(err)
	}
	bin := herdrBin(os.Getenv)
	if err := herdrCommand(args, os.Getenv, herdr.NewCLI(herdr.ExecRunner(bin), herdr.UnixSocket(os.Getenv("HERDR_SOCKET_PATH"))), exe, os.Stderr); err != nil {
		fatal(err)
	}
}

// herdrBin is the herdr binary to run: the one herdr names in HERDR_BIN_PATH
// for its custom commands, else herdr from PATH.
func herdrBin(getenv func(string) string) string {
	if b := getenv("HERDR_BIN_PATH"); b != "" {
		return b
	}
	return "herdr"
}

// herdrCommand runs `px0 herdr` with the given arguments. getenv supplies the
// pane herdr exposes to its key commands: HERDR_ACTIVE_PANE_ID,
// HERDR_ACTIVE_TAB_ID and HERDR_ACTIVE_PANE_CWD, falling back to HERDR_PANE_ID
// when run by hand in a pane. exe is the px0 binary to start in the new pane.
// A failed toggle also shows its error as a herdr notification.
func herdrCommand(args []string, getenv func(string) string, c herdr.Client, exe string, out io.Writer) error {
	if len(args) == 0 || args[0] != "toggle" {
		return fmt.Errorf("usage: boomide herdr toggle [--pane <id>] [--cwd <dir>]")
	}
	fs := flag.NewFlagSet("boomide herdr toggle", flag.ContinueOnError)
	fs.SetOutput(out)
	pane := fs.String("pane", firstNonEmpty(getenv("HERDR_ACTIVE_PANE_ID"), getenv("HERDR_PANE_ID")), "pane to open BoomIDE beside (default: the active pane)")
	cwd := fs.String("cwd", "", "directory BoomIDE reviews (default: where the pane's foreground process works, else the pane's working directory)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	res, err := herdr.Toggle(c, herdr.Active{Pane: *pane, Tab: getenv("HERDR_ACTIVE_TAB_ID"), CWD: *cwd, PaneCWD: getenv("HERDR_ACTIVE_PANE_CWD")}, exe)
	if err != nil {
		return errors.Join(err, c.Notify("BoomIDE", err.Error()))
	}
	fmt.Fprintf(out, "%s %s\n", res.Kind, res.Pane)
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
