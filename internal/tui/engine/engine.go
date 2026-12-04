// Package engine is the terminal UI's only window onto the px0 engine.
//
// The UI depends on the Client interface, never on the engine's internals:
// the production implementation (HTTP) speaks px0's existing JSON API, and
// tests use Fake. Everything here is plain data so views stay pure.
package engine

import (
	"context"
	"sort"
	"strings"
)

// Group says where in the git workflow a change currently sits.
type Group int

// The groups, in the order the file list shows them.
const (
	Staged Group = iota
	Unstaged
	Untracked
)

// Groups lists every group in display order.
var Groups = []Group{Staged, Unstaged, Untracked}

// String returns the group's heading.
func (g Group) String() string {
	switch g {
	case Staged:
		return "Staged"
	case Unstaged:
		return "Unstaged"
	case Untracked:
		return "Untracked"
	}
	return "Unknown"
}

// Change is one changed file in one group. A file that was staged and then
// edited again appears twice: once Staged, once Unstaged.
type Change struct {
	Path   string
	Group  Group
	Status string // single letter: M A D R C U !
}

// Key identifies a change across snapshots.
type Key struct {
	Path  string
	Group Group
}

// Key returns the change's identity.
func (c Change) Key() Key { return Key{c.Path, c.Group} }

// Snapshot is the repository's change list at one moment.
type Snapshot struct {
	Git     bool // false when the directory is not inside a git repository
	Branch  string
	Ahead   int
	Behind  int
	Changes []Change // ordered by group, then path
}

// Count returns how many changes sit in group g.
func (s Snapshot) Count(g Group) int {
	n := 0
	for _, c := range s.Changes {
		if c.Group == g {
			n++
		}
	}
	return n
}

// Find returns the change with the given key.
func (s Snapshot) Find(k Key) (Change, bool) {
	for _, c := range s.Changes {
		if c.Key() == k {
			return c, true
		}
	}
	return Change{}, false
}

// SortChanges orders changes by group, then path.
func SortChanges(cs []Change) {
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].Group != cs[j].Group {
			return cs[i].Group < cs[j].Group
		}
		return cs[i].Path < cs[j].Path
	})
}

// RowKind says how a diff row relates to the two versions of a file.
type RowKind int

// The row kinds.
const (
	Context RowKind = iota
	Add
	Del
)

// Row is one line of a diff.
type Row struct {
	Kind    RowKind
	OldLine int // 0 when the row has no old-side line
	NewLine int // 0 when the row has no new-side line
	Text    string
}

// Hunk is a run of rows that share a header.
type Hunk struct {
	OldStart int
	NewStart int
	Section  string // text after the second @@, usually the enclosing function
	Rows     []Row
}

// NoteKind says what a Note is, so views can color it.
type NoteKind int

// The note kinds.
const (
	NoteComment NoteKind = iota // a review comment already on the forge
	NoteDraft                   // a draft review comment not yet submitted
)

// Note is text a view shows under a diff line: a review comment, say. The
// engine itself never sets notes; a client that knows more than the diff
// (such as a pull request reviewer) adds them in Diff.
type Note struct {
	Line  int  // the line the note hangs under
	Old   bool // Line is on the old side of the diff
	Kind  NoteKind
	Head  string   // who wrote it, or "draft"
	Lines []string // the text, one entry per screen row
}

// FileDiff is one file's changes against a base: HEAD, the index, a commit's
// parent or a merge-base.
type FileDiff struct {
	Path   string
	Binary bool
	Hunks  []Hunk
	Notes  []Note // shown under their lines; see Note
}

// Meta describes the workspace the engine serves.
type Meta struct {
	Name  string
	Root  string
	Git   bool
	Ready bool // false while the engine is still scanning the workspace
}

// Update is one item on a Subscribe stream: a fresh snapshot, or, when Err is
// set, why the stream failed. The stream stays open after an error.
type Update struct {
	Snapshot Snapshot
	Err      error
}

// Client is everything the UI needs from the engine.
type Client interface {
	// Meta describes the workspace.
	Meta(ctx context.Context) (Meta, error)
	// Changes returns the current change list.
	Changes(ctx context.Context) (Snapshot, error)
	// Diff returns one file's diff for its group: Staged is the index against
	// HEAD, Unstaged the working tree against the index (against the merge-base
	// for a pull request). Untracked files come back as all-added.
	Diff(ctx context.Context, path string, group Group) (FileDiff, error)
	// Subscribe streams a snapshot now and again after every change until ctx
	// ends, when the channel is closed. Implementations reconnect on their own
	// and report each failure as an Update with Err set.
	Subscribe(ctx context.Context) (<-chan Update, error)
}

// IsControl reports whether r is a control character a terminal may act on
// instead of drawing: C0, DEL or C1.
func IsControl(r rune) bool {
	return r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f
}

// StripControl removes every control character but newline and tab from text
// that came from outside px0, such as the forge, so drawing it can never
// move the cursor, retitle the window or write the clipboard.
func StripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && IsControl(r) {
			return -1
		}
		return r
	}, s)
}
