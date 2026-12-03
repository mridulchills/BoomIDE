package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"time"
)

// Runner runs one herdr command with the given arguments and returns its
// standard output. A failed command returns an error, an *Error when herdr
// said why.
type Runner func(args ...string) ([]byte, error)

// CLI is the Client that talks to herdr by running its command line. The
// commands it runs are, in order of use:
//
//	herdr pane list
//	herdr pane process-info --pane <id>
//	herdr pane split <from> --direction right --ratio 0.5 --focus [--cwd <dir>]
//	herdr pane run <pane> <command>
//	herdr pane send-text <pane> <text>
//	herdr pane neighbor --pane <from> --direction <dir>
//	herdr pane focus --pane <from> --direction <dir>
//	herdr notification show <title> --body=<text>
type CLI struct{ run Runner }

// NewCLI returns a Client that runs commands through r.
func NewCLI(r Runner) *CLI { return &CLI{run: r} }

// commandTimeout bounds one herdr command so a hung server cannot hang px0.
const commandTimeout = 10 * time.Second

// ExecRunner runs the herdr binary at bin. It inherits the environment, which
// carries herdr's socket path when px0 runs inside herdr.
func ExecRunner(bin string) Runner {
	return func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			if e := parseError(stderr.Bytes()); e != nil {
				return nil, e
			}
			if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("herdr not found (%s): %w", bin, err)
			}
			return nil, fmt.Errorf("herdr %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
		return stdout.Bytes(), nil
	}
}

// parseError reads herdr's JSON error from standard error.
func parseError(b []byte) *Error {
	var v struct {
		Error struct{ Code, Message string }
	}
	if json.Unmarshal(bytes.TrimSpace(b), &v) != nil || v.Error.Code == "" {
		return nil
	}
	return &Error{Code: v.Error.Code, Message: v.Error.Message}
}

type paneJSON struct {
	PaneID string `json:"pane_id"`
	TabID  string `json:"tab_id"`
	CWD    string `json:"cwd"`
}

func (p paneJSON) pane() Pane { return Pane{ID: p.PaneID, TabID: p.TabID, CWD: p.CWD} }

// call runs a command and decodes its JSON answer into out.
func (c *CLI) call(out any, args ...string) error {
	b, err := c.run(args...)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("herdr %s: unreadable answer: %w", args[0], err)
	}
	return nil
}

// Panes implements Client.
func (c *CLI) Panes() ([]Pane, error) {
	var v struct {
		Result struct{ Panes []paneJSON }
	}
	if err := c.call(&v, "pane", "list"); err != nil {
		return nil, err
	}
	panes := make([]Pane, len(v.Result.Panes))
	for i, p := range v.Result.Panes {
		panes[i] = p.pane()
	}
	return panes, nil
}

// Processes implements Client.
func (c *CLI) Processes(pane string) ([]Process, error) {
	var v struct {
		Result struct {
			ProcessInfo struct {
				ForegroundProcesses []struct{ Argv []string } `json:"foreground_processes"`
			} `json:"process_info"`
		}
	}
	if err := c.call(&v, "pane", "process-info", "--pane", pane); err != nil {
		return nil, err
	}
	var out []Process
	for _, p := range v.Result.ProcessInfo.ForegroundProcesses {
		out = append(out, Process{Argv: p.Argv})
	}
	return out, nil
}

// Split implements Client.
func (c *CLI) Split(from, cwd string) (Pane, error) {
	args := []string{"pane", "split", from, "--direction", "right", "--ratio", "0.5", "--focus"}
	if cwd != "" {
		args = append(args, "--cwd", cwd)
	}
	var v struct {
		Result struct{ Pane paneJSON }
	}
	if err := c.call(&v, args...); err != nil {
		return Pane{}, err
	}
	if v.Result.Pane.PaneID == "" {
		return Pane{}, errors.New("herdr pane split: no pane in the answer")
	}
	return v.Result.Pane.pane(), nil
}

// Run implements Client.
func (c *CLI) Run(pane, command string) error {
	return c.call(nil, "pane", "run", pane, command)
}

// SendText implements Client.
func (c *CLI) SendText(pane, text string) error {
	return c.call(nil, "pane", "send-text", pane, text)
}

// Focus implements Client. herdr focuses by direction, so it finds the
// direction in which to is the neighbor of from.
func (c *CLI) Focus(from, to string) error {
	for _, dir := range []string{"right", "left", "down", "up"} {
		var v struct {
			Result struct {
				Neighbor struct {
					// Absent when no pane lies in that direction; pane_id is
					// the pane the question was about.
					PaneID string `json:"neighbor_pane_id"`
				}
			}
		}
		if err := c.call(&v, "pane", "neighbor", "--pane", from, "--direction", dir); err != nil {
			return err
		}
		if v.Result.Neighbor.PaneID == to {
			return c.call(nil, "pane", "focus", "--pane", from, "--direction", dir)
		}
	}
	return notNextTo(from, to)
}

// Notify implements Client.
func (c *CLI) Notify(title, body string) error {
	return c.call(nil, "notification", "show", title, "--body="+body)
}

var _ Client = (*CLI)(nil)
