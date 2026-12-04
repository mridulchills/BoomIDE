package prreview

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/engine"
)

const (
	// commentTTL is how long posted comments are trusted before the next diff
	// read refreshes them in the background. Other reviewers comment while one
	// reads, but the forge is not asked on every redraw.
	commentTTL = 60 * time.Second
	// noteWidth is where comment text wraps; a narrower pane truncates.
	noteWidth = 100
	callLimit = 30 * time.Second
)

// store holds what the reviewer needs to show a pull request's comments: the
// ones already posted and the drafts waiting for the review to be submitted.
// Diff reads happen every second or so, so they are answered from here.
type store struct {
	api engine.PRAPI
	// head is the commit the pull request is checked out at: the diff, and
	// so every line number shown or sent, belongs to it.
	head string
	now  func() time.Time

	mu         sync.Mutex
	posted     []engine.PRComment
	drafts     []engine.PRDraft
	fetched    time.Time
	refreshing bool
}

func newStore(api engine.PRAPI, head string) *store {
	return &store{api: api, head: head, now: time.Now}
}

// load reads the posted comments and the drafts. A failure to read posted
// comments is returned, but the drafts are loaded regardless.
func (s *store) load(ctx context.Context) error {
	drafts, derr := s.api.Drafts(ctx)
	s.mu.Lock()
	if derr == nil {
		s.drafts = drafts
	}
	s.mu.Unlock()
	if err := s.refreshComments(ctx); err != nil {
		return err
	}
	return derr
}

// refreshComments re-reads the posted comments from the forge. A line already
// known to be counted in the checkout's commit stays: the checkout does not
// move, so a later push that the forge counts lines in cannot change it.
func (s *store) refreshComments(ctx context.Context) error {
	posted, err := s.api.Comments(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fetched = s.now() // an error is not retried on every redraw either
	if err == nil {
		known := map[int64]int{}
		for _, c := range s.posted {
			if !c.Outdated && c.Line > 0 && c.Commit == s.head {
				known[c.ID] = c.Line
			}
		}
		for i := range posted {
			c := atHead(posted[i], s.head)
			if line, ok := known[c.ID]; ok && c.Outdated {
				c.Line, c.Commit, c.Outdated = line, s.head, false
			}
			posted[i] = c
		}
		s.posted = posted
	}
	return err
}

// atHead re-decides where a posted comment is for the checkout at head. The
// forge counts a comment's line in its own newest head, which moves with every
// push while the checkout stays where it was opened; a line is kept only when
// it is counted in head, and otherwise the comment is outdated here, at the
// line where it was written. A comment the forge gives no commits for is kept
// as the forge says.
func atHead(c engine.PRComment, head string) engine.PRComment {
	if c.Line <= 0 || c.Commit == "" && c.OriginalCommit == "" {
		return c
	}
	switch {
	case !c.Outdated && c.Commit == head:
	case c.OriginalCommit == head:
		c.Line, c.Commit, c.Outdated = c.OriginalLine, c.OriginalCommit, false
	default:
		c.Line, c.Commit, c.Outdated = c.OriginalLine, c.OriginalCommit, true
	}
	return c
}

// maybeRefresh starts a background refresh when the posted comments are
// older than commentTTL and none is already running.
func (s *store) maybeRefresh() {
	s.mu.Lock()
	if s.refreshing || s.now().Sub(s.fetched) < commentTTL {
		s.mu.Unlock()
		return
	}
	s.refreshing = true
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), callLimit)
		defer cancel()
		_ = s.refreshComments(ctx)
		s.mu.Lock()
		s.refreshing = false
		s.mu.Unlock()
	}()
}

// addDraft keeps a comment on the engine until the review is submitted.
func (s *store) addDraft(ctx context.Context, d engine.PRDraft) (engine.PRDraft, error) {
	got, err := s.api.AddDraft(ctx, d)
	if err != nil {
		return got, err
	}
	s.mu.Lock()
	s.drafts = append(s.drafts, got)
	s.mu.Unlock()
	return got, nil
}

// deleteDraft drops a draft.
func (s *store) deleteDraft(ctx context.Context, id int64) error {
	if err := s.api.DeleteDraft(ctx, id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, d := range s.drafts {
		if d.ID == id {
			s.drafts = append(s.drafts[:i], s.drafts[i+1:]...)
			break
		}
	}
	return nil
}

// submit sends the review. On success the drafts are gone and the posted
// comments are re-read, so what was just sent shows as posted. It returns how
// many drafts went with the review.
func (s *store) submit(ctx context.Context, verdict, body string) (int, error) {
	if err := s.api.Submit(ctx, verdict, body); err != nil {
		return 0, err
	}
	s.mu.Lock()
	n := len(s.drafts)
	s.drafts = nil
	s.mu.Unlock()
	_ = s.refreshComments(ctx)
	return n, nil
}

// counts returns how many comments are posted and how many drafts wait.
func (s *store) counts() (posted, drafts int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.posted), len(s.drafts)
}

// all returns copies of the posted comments and the drafts.
func (s *store) all() ([]engine.PRComment, []engine.PRDraft) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]engine.PRComment(nil), s.posted...), append([]engine.PRDraft(nil), s.drafts...)
}

// notesFor returns the notes to show in path's diff: posted comments, then
// drafts, each under its line in line order.
func (s *store) notesFor(path string) []engine.Note {
	s.mu.Lock()
	defer s.mu.Unlock()
	var notes []engine.Note
	for _, c := range s.posted {
		// An outdated comment's line number is from another commit, so it
		// has no place in this diff: the comments panel lists it.
		if c.Path == path && c.Line > 0 && !c.Outdated {
			head := "@" + c.Author
			if c.ReplyTo != 0 {
				head += " (reply)"
			}
			notes = append(notes, engine.Note{Line: c.Line, Old: c.Old, Kind: engine.NoteComment, Head: head, Lines: wrapText(c.Body)})
		}
	}
	for _, d := range s.drafts {
		if d.Path == path && d.Line > 0 {
			notes = append(notes, engine.Note{Line: d.Line, Old: d.Old, Kind: engine.NoteDraft, Head: "draft", Lines: wrapText(d.Body)})
		}
	}
	sort.SliceStable(notes, func(i, j int) bool { return notes[i].Line < notes[j].Line })
	return notes
}

// wrapText splits a comment into screen rows of at most noteWidth cells.
func wrapText(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		out = append(out, strings.Split(ansi.Wrap(strings.TrimRight(l, "\r"), noteWidth, ""), "\n")...)
	}
	return out
}
