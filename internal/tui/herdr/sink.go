package herdr

import (
	"errors"
	"fmt"
	"path/filepath"

	"px0/internal/tui/selection"
)

// maxMessage caps what is typed into the agent pane. The text travels as one
// command-line argument, and a selection this large is not a review comment.
const maxMessage = 64 << 10

// ErrNoOrigin is returned when px0 was not opened from a herdr pane, so there
// is no agent to send to.
var ErrNoOrigin = errors.New("no agent pane: open BoomIDE with Cmd+E from the agent's pane")

// agents are the coding agents herdr recognizes (`herdr agent start --kind`),
// by executable name.
var agents = map[string]bool{
	"pi": true, "claude": true, "codex": true, "gemini": true, "cursor": true, "devin": true,
	"agy": true, "cline": true, "omp": true, "mastracode": true, "opencode": true, "copilot": true,
	"kimi": true, "kiro": true, "droid": true, "amp": true, "grok": true, "hermes": true,
	"kilo": true, "qodercli": true, "qwen": true, "maki": true, "muse": true,
}

// agentRunning reports whether a coding agent is among a pane's foreground
// processes: the executable, or the script an interpreter runs (`node
// .../claude`), is named after an agent herdr recognizes.
func agentRunning(procs []Process) bool {
	for _, p := range procs {
		for _, a := range p.Argv[:min(len(p.Argv), 2)] {
			if agents[filepath.Base(a)] {
				return true
			}
		}
	}
	return false
}

// Sink is a selection.Sink that types selections into the agent pane px0 was
// opened from. It types only while a coding agent is in that pane's
// foreground, so the code never lands at a shell prompt, and it never presses
// Enter: the reviewer submits in the agent pane.
type Sink struct {
	c      Client
	origin string
}

// NewSink returns a Sink that sends to the pane origin. An empty origin (px0
// started outside herdr) makes every Send return ErrNoOrigin.
func NewSink(c Client, origin string) *Sink { return &Sink{c: c, origin: origin} }

// Send implements selection.Sink.
func (s *Sink) Send(sel selection.Selection, comment string) error {
	if sel.Empty() {
		return errors.New("nothing selected")
	}
	if s.origin == "" || s.c == nil {
		return ErrNoOrigin
	}
	msg := FormatMessage(sel, comment)
	if len(msg) > maxMessage {
		return fmt.Errorf("selection too large to send (%d KB, limit %d KB): select fewer lines", len(msg)>>10, maxMessage>>10)
	}
	procs, err := s.c.Processes(s.origin)
	if err == nil {
		if !agentRunning(procs) {
			return fmt.Errorf("no coding agent is running in pane %s: start it there, then send again", s.origin)
		}
		err = s.c.SendText(s.origin, paste(msg))
	}
	if err != nil {
		var he *Error
		if errors.As(err, &he) && he.Code == CodePaneNotFound {
			return fmt.Errorf("agent pane %s is gone: reopen BoomIDE with Cmd+E", s.origin)
		}
		return fmt.Errorf("send to agent pane %s: %w", s.origin, err)
	}
	return nil
}

var _ selection.Sink = (*Sink)(nil)
