package herdr

import (
	"strings"
	"unicode"

	"px0/internal/tui/selection"
)

// Bracketed paste markers. The message is sent as one paste so the agent's
// prompt inserts it as text: newlines stay newlines instead of submitting, and
// a leading "/" or "@" does not trigger completion.
const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// FormatMessage is the text typed into the agent's prompt: the file and line
// range, the selected code in a fenced block, then the reviewer's comment.
//
//	a/b.go:10-14
//	```
//	code
//	```
//	comment
//
// Lines from the old (HEAD) side say so after the range. A selection may also
// carry a context (printed first), a note (after the reference) and may be a
// whole-file reference with no code; then the fenced block is left out. Control characters
// are removed from everything, so code from a repository cannot put escape
// sequences, and in particular the paste end marker, into the agent's terminal.
func FormatMessage(sel selection.Selection, comment string) string {
	ref := clean(sel.Ref())
	if sel.Side == selection.Old && !sel.FileOnly {
		ref += " (old version)"
	}
	if n := strings.TrimSpace(clean(sel.Note)); n != "" {
		ref += " (" + n + ")"
	}
	code := clean(sel.Text)

	var b strings.Builder
	if c := strings.TrimSpace(clean(sel.Context)); c != "" {
		b.WriteString(c)
		b.WriteString("\n")
	}
	b.WriteString(ref)
	b.WriteString("\n")
	if code != "" {
		fence := strings.Repeat("`", max(3, longestRun(code, '`')+1))
		for _, part := range []string{fence, "\n", code, "\n", fence, "\n"} {
			b.WriteString(part)
		}
	}
	if c := strings.TrimSpace(clean(comment)); c != "" {
		b.WriteString(c)
	}
	return b.String()
}

// paste wraps text in bracketed paste markers.
func paste(text string) string { return pasteStart + text + pasteEnd }

// clean drops carriage returns and control characters except newline and tab.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r' || unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// longestRun is the length of the longest run of c in s.
func longestRun(s string, c byte) int {
	best, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			run++
			best = max(best, run)
		} else {
			run = 0
		}
	}
	return best
}
