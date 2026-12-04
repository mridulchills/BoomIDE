package main

import (
	"encoding/json"
	"testing"
)

// GitHub sends line=null for a review comment whose line was edited after the
// comment was made, and for a comment on a whole file. The first must be
// marked outdated; the second must not claim a line. The commits each line is
// counted in are passed on, so a client can tell which commit a line is from.
func TestGHReviewCommentOutdatedAndFileLevel(t *testing.T) {
	tests := []struct {
		name     string
		json     string
		want     PRComment
		jsonKeys []string
	}{
		{"current", `{"id":1,"path":"a.go","line":7,"original_line":3,"commit_id":"new","original_commit_id":"old","side":"RIGHT"}`,
			PRComment{ID: 1, Kind: "review", Path: "a.go", Line: 7, Side: "RIGHT", CommitID: "new", OriginalCommitID: "old", OriginalLine: 3},
			[]string{"commitId", "originalCommitId", "originalLine"}},
		{"outdated", `{"id":2,"path":"a.go","line":null,"original_line":3,"commit_id":"new","original_commit_id":"old","side":"RIGHT"}`,
			PRComment{ID: 2, Kind: "review", Path: "a.go", Line: 3, Side: "RIGHT", Outdated: true, CommitID: "new", OriginalCommitID: "old", OriginalLine: 3},
			[]string{"outdated", "commitId", "originalCommitId", "originalLine"}},
		{"file level", `{"id":3,"path":"a.go","line":null,"original_line":null,"subject_type":"file"}`,
			PRComment{ID: 3, Kind: "review", Path: "a.go"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c ghReviewComment
			if err := json.Unmarshal([]byte(tt.json), &c); err != nil {
				t.Fatal(err)
			}
			got := c.toPRComment()
			if got != tt.want {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
			b, _ := json.Marshal(got)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			for _, k := range []string{"outdated", "commitId", "originalCommitId", "originalLine"} {
				want := false
				for _, w := range tt.jsonKeys {
					want = want || w == k
				}
				if _, has := m[k]; has != want {
					t.Errorf("JSON field %q present = %v, want %v (%s)", k, has, want, b)
				}
			}
		})
	}
}
