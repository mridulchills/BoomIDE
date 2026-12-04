package main

import (
	"encoding/json"
	"testing"
)

// GitHub sends line=null for a review comment whose line was edited after the
// comment was made, and for a comment on a whole file. The first must be
// marked outdated; the second must not claim a line.
func TestGHReviewCommentOutdatedAndFileLevel(t *testing.T) {
	tests := []struct {
		name     string
		json     string
		line     int
		outdated bool
	}{
		{"current", `{"id":1,"path":"a.go","line":7,"original_line":3,"side":"RIGHT"}`, 7, false},
		{"outdated", `{"id":2,"path":"a.go","line":null,"original_line":3,"side":"RIGHT"}`, 3, true},
		{"file level", `{"id":3,"path":"a.go","line":null,"original_line":null,"subject_type":"file"}`, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c ghReviewComment
			if err := json.Unmarshal([]byte(tt.json), &c); err != nil {
				t.Fatal(err)
			}
			got := c.toPRComment()
			if got.Line != tt.line || got.Outdated != tt.outdated {
				t.Errorf("line=%d outdated=%v, want %d %v", got.Line, got.Outdated, tt.line, tt.outdated)
			}
			b, _ := json.Marshal(got)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			if _, has := m["outdated"]; has != tt.outdated {
				t.Errorf("outdated JSON field present = %v, want %v (%s)", has, tt.outdated, b)
			}
		})
	}
}
