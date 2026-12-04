// Package selection defines what a reviewer picked in a diff and where it can
// be sent. The value is produced by mouse drag or keyboard; consumers (an
// agent pane, a comment box, a clipboard) receive it through a Sink.
package selection

import "strconv"

// Side says which version of the file the selected lines belong to.
type Side int

// The sides.
const (
	New Side = iota // the working-tree version
	Old             // the HEAD version
)

// String names the side.
func (s Side) String() string {
	if s == Old {
		return "old"
	}
	return "new"
}

// Selection is a contiguous range of lines on one side of one file's diff.
type Selection struct {
	Path      string
	Side      Side
	StartLine int    // 1-based, inclusive, on Side
	EndLine   int    // 1-based, inclusive, on Side
	Text      string // the selected lines joined with newlines

	// The fields below are set by senders, never by a drag or by V.

	// Context is text sent before the reference, such as which pull request
	// the path belongs to.
	Context string
	// Note is said after the reference, in parentheses.
	Note string
	// FileOnly makes the selection a reference to the whole file: Path is
	// enough, and no line numbers or text are sent.
	FileOnly bool
}

// Empty reports whether nothing is selected.
func (s Selection) Empty() bool {
	if s.FileOnly {
		return s.Path == ""
	}
	return s.Path == "" || s.StartLine <= 0 || s.EndLine < s.StartLine
}

// Lines returns how many lines the selection spans.
func (s Selection) Lines() int {
	if s.Empty() || s.FileOnly {
		return 0
	}
	return s.EndLine - s.StartLine + 1
}

// Ref formats the selection as a path:line reference, "a/b.go:10-14".
func (s Selection) Ref() string {
	if s.Empty() {
		return ""
	}
	if s.FileOnly {
		return s.Path
	}
	if s.StartLine == s.EndLine {
		return s.Path + ":" + strconv.Itoa(s.StartLine)
	}
	return s.Path + ":" + strconv.Itoa(s.StartLine) + "-" + strconv.Itoa(s.EndLine)
}

// Sink receives selections the reviewer sends onward, for example to a coding
// agent. The comment is the reviewer's note about the selection and may be
// empty. The terminal UI holds a Sink and never knows what is behind it.
type Sink interface {
	Send(sel Selection, comment string) error
}

// Noop is the default Sink: it accepts and discards every selection.
type Noop struct{}

// Send implements Sink.
func (Noop) Send(Selection, string) error { return nil }
