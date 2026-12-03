package engine

import (
	"context"
	"errors"
	"sync"
)

// FakePR is an in-memory PRAPI for tests. Set the exported fields before use;
// the *Err fields make the matching call fail, and Calls records what was
// asked of it. Safe for concurrent use.
type FakePR struct {
	mu sync.Mutex

	Summaries []PRSummary
	More      bool // List says there are older pull requests than Summaries
	PR        PRInfo
	ForgeInfo PRForge
	Existing  []PRComment
	Status    PRMergeStatus
	Submitted []Submission
	Merged    []MergeCall

	ListErr, InfoErr, ForgeErr, CommentsErr, DraftsErr error
	AddErr, DeleteErr, SubmitErr, StatusErr, MergeErr  error

	drafts []PRDraft
	nextID int64
	Calls  []string
}

// Submission is one Submit call.
type Submission struct {
	Verdict string
	Body    string
	Drafts  []PRDraft
}

// MergeCall is one Merge call.
type MergeCall struct {
	Method string
	Msg    MergeText
}

func (f *FakePR) note(name string) { f.Calls = append(f.Calls, name) }

// List implements PRAPI.
func (f *FakePR) List(context.Context) (PRList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("List")
	return PRList{PRs: append([]PRSummary(nil), f.Summaries...), More: f.More}, f.ListErr
}

// Info implements PRAPI.
func (f *FakePR) Info(context.Context) (PRInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("Info")
	return f.PR, f.InfoErr
}

// Forge implements PRAPI.
func (f *FakePR) Forge(context.Context) (PRForge, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("Forge")
	return f.ForgeInfo, f.ForgeErr
}

// Comments implements PRAPI.
func (f *FakePR) Comments(context.Context) ([]PRComment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("Comments")
	return append([]PRComment(nil), f.Existing...), f.CommentsErr
}

// Drafts implements PRAPI.
func (f *FakePR) Drafts(context.Context) ([]PRDraft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("Drafts")
	return append([]PRDraft(nil), f.drafts...), f.DraftsErr
}

// AddDraft implements PRAPI.
func (f *FakePR) AddDraft(_ context.Context, d PRDraft) (PRDraft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("AddDraft")
	if f.AddErr != nil {
		return PRDraft{}, f.AddErr
	}
	f.nextID++
	d.ID = f.nextID
	f.drafts = append(f.drafts, d)
	return d, nil
}

// DeleteDraft implements PRAPI.
func (f *FakePR) DeleteDraft(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("DeleteDraft")
	if f.DeleteErr != nil {
		return f.DeleteErr
	}
	for i, d := range f.drafts {
		if d.ID == id {
			f.drafts = append(f.drafts[:i], f.drafts[i+1:]...)
			return nil
		}
	}
	return errors.New("no such draft")
}

// Submit implements PRAPI: it records the verdict and drops the drafts, as
// the engine does.
func (f *FakePR) Submit(_ context.Context, verdict, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("Submit")
	if f.SubmitErr != nil {
		return f.SubmitErr
	}
	f.Submitted = append(f.Submitted, Submission{verdict, body, append([]PRDraft(nil), f.drafts...)})
	f.drafts = nil
	return nil
}

// MergeStatus implements PRAPI.
func (f *FakePR) MergeStatus(context.Context) (PRMergeStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("MergeStatus")
	return f.Status, f.StatusErr
}

// Merge implements PRAPI.
func (f *FakePR) Merge(_ context.Context, method string, msg MergeText) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("Merge")
	if f.MergeErr != nil {
		return f.MergeErr
	}
	f.Merged = append(f.Merged, MergeCall{method, msg})
	return nil
}

var _ PRAPI = (*FakePR)(nil)
