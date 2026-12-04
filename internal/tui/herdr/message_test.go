package herdr

import (
	"strings"
	"testing"

	"px0/internal/tui/selection"
)

func TestFormatMessage(t *testing.T) {
	tests := []struct {
		name    string
		sel     selection.Selection
		comment string
		want    string
	}{
		{
			name:    "range with comment",
			sel:     selection.Selection{Path: "a/b.go", StartLine: 10, EndLine: 12, Text: "x := 1\ny := 2\nz := 3"},
			comment: "  why is this here?  ",
			want:    "a/b.go:10-12\n```\nx := 1\ny := 2\nz := 3\n```\nwhy is this here?",
		},
		{
			name: "single line, no comment",
			sel:  selection.Selection{Path: "main.go", StartLine: 7, EndLine: 7, Text: "return nil"},
			want: "main.go:7\n```\nreturn nil\n```\n",
		},
		{
			name: "old side says so",
			sel:  selection.Selection{Path: "a.go", Side: selection.Old, StartLine: 3, EndLine: 4, Text: "gone\nlines"},
			want: "a.go:3-4 (old version)\n```\ngone\nlines\n```\n",
		},
		{
			name: "fence grows past backticks in the code",
			sel:  selection.Selection{Path: "r.md", StartLine: 1, EndLine: 3, Text: "```go\nx\n```"},
			want: "r.md:1-3\n````\n```go\nx\n```\n````\n",
		},
		{
			name:    "context first, note after the reference",
			sel:     selection.Selection{Path: "a.go", StartLine: 3, EndLine: 3, Text: "x", Context: "PR #7 (h -> main, head abc1234)\nPaths: /w", Note: "n"},
			comment: "c",
			want:    "PR #7 (h -> main, head abc1234)\nPaths: /w\na.go:3 (n)\n```\nx\n```\nc",
		},
		{
			name:    "outdated comment: location and note, no code",
			sel:     selection.Selection{Path: "a.go", StartLine: 12, EndLine: 12, Note: "outdated"},
			comment: "@bob: why",
			want:    "a.go:12 (outdated)\n@bob: why",
		},
		{
			name:    "file reference has no line and no old-version label",
			sel:     selection.Selection{Path: "a.go", Side: selection.Old, FileOnly: true},
			comment: "c",
			want:    "a.go\nc",
		},
		{
			name:    "control characters and carriage returns are dropped, tabs kept",
			sel:     selection.Selection{Path: "t\x1b.go", StartLine: 1, EndLine: 1, Text: "a\x1b[201~b\r\n\tc\x00"},
			comment: "ok\x1b[201~\x07",
			want:    "t.go:1\n```\na[201~b\n\tc\n```\nok[201~",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatMessage(tt.sel, tt.comment); got != tt.want {
				t.Errorf("FormatMessage:\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestFormatMessageHasNoEscapes(t *testing.T) {
	sel := selection.Selection{Path: "a", StartLine: 1, EndLine: 1, Text: "\x1b[201~\x1b[200~\x1b]0;x\x07"}
	if got := FormatMessage(sel, "\x1b[201~"); strings.ContainsRune(got, '\x1b') {
		t.Errorf("message carries an escape: %q", got)
	}
}

func TestPaste(t *testing.T) {
	if got := paste("hi"); got != "\x1b[200~hi\x1b[201~" {
		t.Errorf("paste = %q", got)
	}
}

func TestLongestRun(t *testing.T) {
	for s, want := range map[string]int{"": 0, "abc": 0, "a`b": 1, "``a```b`": 3} {
		if got := longestRun(s, '`'); got != want {
			t.Errorf("longestRun(%q) = %d, want %d", s, got, want)
		}
	}
}

func BenchmarkFormatMessage(b *testing.B) {
	sel := selection.Selection{Path: "internal/tui/app/app.go", StartLine: 1, EndLine: 200,
		Text: strings.Repeat("func x() { return `a` }\n", 200)}
	b.SetBytes(int64(len(sel.Text)))
	for b.Loop() {
		_ = FormatMessage(sel, "please check this")
	}
}
