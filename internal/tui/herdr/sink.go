package herdr

import (
	"errors"
	"fmt"

	"px0/internal/tui/selection"
)

// maxMessage caps what is typed into the agent pane. The text travels as one
// command-line argument, and a selection this large is not a review comment.
const maxMessage = 64 << 10

// ErrNoOrigin is returned when px0 was not opened from a herdr pane, so there
// is no agent to send to.
var ErrNoOrigin = errors.New("no agent pane: open px0 with Cmd+E from the agent's pane")

// Sink is a selection.Sink that types selections into the agent pane px0 was
// opened from. It never presses Enter: the reviewer submits in the agent pane.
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
	if err := s.c.SendText(s.origin, paste(msg)); err != nil {
		var he *Error
		if errors.As(err, &he) && he.Code == CodePaneNotFound {
			return fmt.Errorf("agent pane %s is gone: reopen px0 with Cmd+E", s.origin)
		}
		return fmt.Errorf("send to agent pane %s: %w", s.origin, err)
	}
	return nil
}

var _ selection.Sink = (*Sink)(nil)
