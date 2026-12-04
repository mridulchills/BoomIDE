package prreview

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

var th = theme.Mocha()

// ---------------------------------------------------------------- editor

func TestEditorTyping(t *testing.T) {
	var e editor
	for _, r := range "hello" {
		if !e.HandleKey(keyMsg(string(r))) {
			t.Fatalf("typing %q was not handled", r)
		}
	}
	e.HandleKey(keyMsg("left"))
	e.HandleKey(keyMsg("left"))
	e.HandleKey(keyMsg("X"))
	if e.Value() != "helXlo" {
		t.Errorf("insert in the middle: %q", e.Value())
	}
	e.HandleKey(keyMsg("backspace"))
	e.HandleKey(keyMsg("delete"))
	if e.Value() != "hel"+"o" {
		t.Errorf("backspace and delete: %q", e.Value())
	}
	e.HandleKey(keyMsg("home"))
	e.HandleKey(keyMsg("backspace")) // nothing before the cursor
	e.HandleKey(keyMsg("end"))
	e.HandleKey(keyMsg("delete")) // nothing after the cursor
	e.HandleKey(keyMsg("right"))  // already at the end
	if e.Value() != "helo" {
		t.Errorf("edges: %q", e.Value())
	}
	e.HandleKey(keyMsg("ctrl+j"))
	e.Insert("two words")
	e.HandleKey(keyMsg("ctrl+w"))
	e.HandleKey(keyMsg("ctrl+w"))
	if e.Value() != "helo\n" {
		t.Errorf("ctrl+w: %q", e.Value())
	}
	e.HandleKey(keyMsg("ctrl+a")) // start of the (empty) last line
	e.HandleKey(keyMsg("ctrl+e"))
	e.Insert("tail")
	e.HandleKey(keyMsg("ctrl+a"))
	e.Insert(">")
	if e.Value() != "helo\n>tail" {
		t.Errorf("line start: %q", e.Value())
	}
	e.HandleKey(keyMsg("ctrl+u"))
	if e.Value() != "" {
		t.Errorf("ctrl+u: %q", e.Value())
	}
	for _, k := range []string{"enter", "tab", "esc", "ctrl+c"} {
		if e.HandleKey(keyMsg(k)) {
			t.Errorf("%s belongs to the panel", k)
		}
	}
	if e.HandleKey(tea.KeyPressMsg{Code: 'x', Mod: tea.ModAlt, Text: "x"}) {
		t.Error("alt+x is not text")
	}
	e.Reset()
}

func TestEditorInsertCleansPastedText(t *testing.T) {
	var e editor
	e.Insert("a\r\nb\rc\td\x1b[31m\x07")
	if got := e.Value(); got != "a\nb\nc    d[31m" {
		t.Errorf("Value = %q", got)
	}
}

func TestEditorViewWrapsAndShowsCursor(t *testing.T) {
	var e editor
	e.Insert("abcdefgh\nij")
	rows := e.View(5, th, false)
	var plain []string
	for _, r := range rows {
		plain = append(plain, strings.TrimRight(ansi.Strip(r), " "))
	}
	if !reflect.DeepEqual(plain, []string{"abcde", "fgh", "ij"}) {
		t.Errorf("rows = %q", plain)
	}
	if !strings.Contains(rows[2], "\x1b[") {
		t.Error("the cursor cell should be styled")
	}
	e.pos = 8 // on the newline between the lines
	if got := e.View(20, th, false); len(got) != 2 {
		t.Errorf("rows with the cursor on a newline = %d", len(got))
	}
	e.pos = 0
	masked := ansi.Strip(strings.Join(e.View(20, th, true), "|"))
	if strings.ContainsAny(masked, "abcdefghij") || !strings.Contains(masked, "••") {
		t.Errorf("masked = %q", masked)
	}
	// A width too small to matter still renders.
	if rows := e.View(0, th, false); len(rows) == 0 {
		t.Error("no rows")
	}
	var empty editor
	if rows := empty.View(10, th, false); len(rows) != 1 {
		t.Errorf("empty editor rows = %d", len(rows))
	}
}

// ---------------------------------------------------------------- store

func newTestStore() (*store, *engine.FakePR, *time.Time) {
	api := &engine.FakePR{Existing: []engine.PRComment{
		{ID: 1, Path: "a.go", Line: 9, Author: "ann", Body: "late"},
		{ID: 2, Path: "a.go", Line: 2, Author: "bob", Body: "first\nsecond"},
		{ID: 3, Path: "a.go", Line: 2, Old: true, ReplyTo: 2, Author: "ann", Body: "reply"},
		{ID: 4, Path: "b.go", Line: 1, Author: "cy", Body: "other file"},
		{ID: 5, Path: "a.go", Line: 0, Author: "zed", Body: "no line"},
	}}
	now := time.Unix(1000, 0)
	s := newStore(api, "")
	s.now = func() time.Time { return now }
	return s, api, &now
}

func TestStoreNotes(t *testing.T) {
	s, _, _ := newTestStore()
	if err := s.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.addDraft(context.Background(), engine.PRDraft{Path: "a.go", Line: 2, Body: "mine"}); err != nil {
		t.Fatal(err)
	}
	notes := s.notesFor("a.go")
	var got []string
	for _, n := range notes {
		got = append(got, fmt.Sprintf("%d%s:%s:%v", n.Line, map[bool]string{true: "o", false: "n"}[n.Old], n.Head, n.Lines))
	}
	want := []string{"2n:@bob:[first second]", "2o:@ann (reply):[reply]", "2n:draft:[mine]", "9n:@ann:[late]"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("notes = %q\nwant   %q", got, want)
	}
	if notes[0].Kind != engine.NoteComment || notes[2].Kind != engine.NoteDraft {
		t.Errorf("kinds = %v %v", notes[0].Kind, notes[2].Kind)
	}
	if n := s.notesFor("none.go"); len(n) != 0 {
		t.Errorf("notes for an unknown file = %v", n)
	}
	posted, drafts := s.counts()
	if posted != 5 || drafts != 1 {
		t.Errorf("counts = %d %d", posted, drafts)
	}
	ap, ad := s.all()
	ap[0].Body, ad[0].Body = "changed", "changed"
	if p2, d2 := s.all(); p2[0].Body == "changed" || d2[0].Body == "changed" {
		t.Error("all must return copies")
	}
}

func TestStoreDraftsSubmitAndErrors(t *testing.T) {
	s, api, _ := newTestStore()
	ctx := context.Background()
	d1, _ := s.addDraft(ctx, engine.PRDraft{Path: "a.go", Line: 1, Body: "one"})
	s.addDraft(ctx, engine.PRDraft{Path: "a.go", Line: 2, Body: "two"})
	if err := s.deleteDraft(ctx, d1.ID); err != nil {
		t.Fatal(err)
	}
	if _, drafts := s.counts(); drafts != 1 {
		t.Errorf("drafts = %d", drafts)
	}
	if err := s.deleteDraft(ctx, 999); err == nil { // the engine does not know it
		t.Error("deleting an unknown draft should fail")
	}
	n, err := s.submit(ctx, engine.VerdictComment, "hi")
	if err != nil || n != 1 {
		t.Fatalf("submit = %d, %v", n, err)
	}
	if _, drafts := s.counts(); drafts != 0 {
		t.Error("submit should clear the drafts")
	}
	if posted, _ := s.counts(); posted != 5 {
		t.Errorf("submit should re-read the posted comments, have %d", posted)
	}

	boom := errors.New("boom")
	api.AddErr, api.SubmitErr, api.DeleteErr = boom, boom, boom
	if _, err := s.addDraft(ctx, engine.PRDraft{}); err != boom {
		t.Error("addDraft error")
	}
	if _, err := s.submit(ctx, "", ""); err != boom {
		t.Error("submit error")
	}
	if err := s.deleteDraft(ctx, 1); err != boom {
		t.Error("deleteDraft error")
	}
	api.CommentsErr, api.DraftsErr = boom, boom
	if err := s.load(ctx); err == nil {
		t.Error("load should report a failure")
	}
	api.CommentsErr = nil
	if err := s.load(ctx); err != boom { // drafts fail, comments load
		t.Errorf("load = %v", err)
	}
}

func TestStoreRefreshesStaleCommentsInTheBackground(t *testing.T) {
	s, api, now := newTestStore()
	if err := s.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := func() int {
		n := 0
		for _, c := range api.Calls {
			if c == "Comments" {
				n++
			}
		}
		return n
	}
	before := calls()
	s.maybeRefresh() // fresh: nothing happens
	time.Sleep(20 * time.Millisecond)
	if calls() != before {
		t.Fatal("fresh comments must not be re-read")
	}
	*now = now.Add(commentTTL + time.Second)
	api.Existing = append(api.Existing, engine.PRComment{ID: 6, Path: "a.go", Line: 3, Author: "new", Body: "arrived"})
	s.maybeRefresh()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if p, _ := s.counts(); p == 6 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if p, _ := s.counts(); p != 6 {
		t.Fatal("a stale store should pick up new comments")
	}
	// A second call while one is running does not start another.
	s.mu.Lock()
	s.refreshing = true
	s.fetched = time.Time{}
	s.mu.Unlock()
	n := calls()
	s.maybeRefresh()
	time.Sleep(20 * time.Millisecond)
	if calls() != n {
		t.Error("only one refresh may run at a time")
	}
}

func TestAtHead(t *testing.T) {
	const head = "h1"
	tests := []struct {
		name string
		in   engine.PRComment
		line int
		old  bool // outdated
	}{
		{"counted in the checkout", engine.PRComment{Line: 7, Commit: head, OriginalCommit: "h0", OriginalLine: 3}, 7, false},
		{"written on the checkout, forge moved on", engine.PRComment{Line: 17, Commit: "h2", OriginalCommit: head, OriginalLine: 3}, 3, false},
		{"forge outdated, written on the checkout", engine.PRComment{Line: 3, Outdated: true, Commit: "h2", OriginalCommit: head, OriginalLine: 3}, 3, false},
		{"forge outdated but its old head is the checkout", engine.PRComment{Line: 3, Outdated: true, Commit: head, OriginalCommit: "h0", OriginalLine: 3}, 3, true},
		{"written after a push", engine.PRComment{Line: 5, Commit: "h2", OriginalCommit: "h2", OriginalLine: 4}, 4, true},
		{"forge gives no commits", engine.PRComment{Line: 5}, 5, false},
		{"file comment", engine.PRComment{Commit: "h2", OriginalCommit: "h2"}, 0, false},
	}
	for _, tt := range tests {
		got := atHead(tt.in, head)
		if got.Line != tt.line || got.Outdated != tt.old {
			t.Errorf("%s: line %d outdated %v, want %d %v", tt.name, got.Line, got.Outdated, tt.line, tt.old)
		}
	}
}

func TestWrapText(t *testing.T) {
	long := strings.Repeat("word ", 40)
	rows := wrapText(long + "\n\nend\r\n")
	for _, r := range rows {
		if ansi.StringWidth(r) > noteWidth {
			t.Errorf("row too wide: %q", r)
		}
	}
	if rows[len(rows)-1] != "end" || len(rows) < 3 {
		t.Errorf("rows = %q", rows)
	}
}

// ---------------------------------------------------------------- client

func TestNotedClient(t *testing.T) {
	s, _, _ := newTestStore()
	s.load(context.Background())
	inner := engine.NewFake(engine.Meta{Name: "tmp"}, engine.Snapshot{}, map[engine.Key]engine.FileDiff{
		{Path: "a.go", Group: engine.Unstaged}: {Path: "a.go"},
	})
	n := &noted{Client: inner, st: s, name: "PR #7 Add A"}
	ctx := context.Background()
	if m, err := n.Meta(ctx); err != nil || m.Name != "PR #7 Add A" {
		t.Errorf("meta = %+v %v", m, err)
	}
	fd, err := n.Diff(ctx, "a.go", engine.Unstaged)
	if err != nil || len(fd.Notes) != 3 {
		t.Fatalf("diff = %+v %v", fd, err)
	}
	if _, err := n.Diff(ctx, "missing.go", engine.Unstaged); err == nil {
		t.Error("a diff error should pass through")
	}
	inner.DiffErr = errors.New("x")
	if _, err := n.Diff(ctx, "a.go", engine.Unstaged); err == nil {
		t.Error("a diff error should pass through")
	}
	inner2 := &metaFail{Fake: inner}
	n2 := &noted{Client: inner2, st: s, name: "x"}
	if _, err := n2.Meta(ctx); err == nil {
		t.Error("a meta error should pass through")
	}
}

type metaFail struct{ *engine.Fake }

func (*metaFail) Meta(context.Context) (engine.Meta, error) { return engine.Meta{}, errors.New("meta") }

// ---------------------------------------------------------------- reviewer

func TestReviewerOpenFailures(t *testing.T) {
	ctx := context.Background()
	if _, err := New(Config{}).Open(ctx, prURL, nil); err == nil {
		t.Error("no opener should fail")
	}

	w := newWorld()
	rv := New(Config{Switch: engine.NewSwitch(w.local), Opener: w.opener})
	w.opener.err = errors.New("clone failed")
	if _, err := rv.Open(ctx, prURL, nil); err == nil || err.Error() != "clone failed" {
		t.Errorf("opener error = %v", err)
	}
	w.opener.err = nil

	w.prAPI.InfoErr = errors.New("no meta")
	if _, err := rv.Open(ctx, prURL, nil); err == nil {
		t.Error("an Info failure should fail")
	}
	if w.opener.closedCount() != 1 {
		t.Errorf("a failed open must close its session, closed %d", w.opener.closedCount())
	}
	w.prAPI.InfoErr = nil

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := rv.Open(cctx, prURL, nil); err == nil {
		t.Error("a cancelled context should fail")
	}
	if w.opener.closedCount() != 2 {
		t.Errorf("a cancelled open must close its session, closed %d", w.opener.closedCount())
	}
	if _, ok := rv.Active(); ok {
		t.Error("nothing should be active after failures")
	}

	// Forge and comment failures are not fatal: the diff is the point.
	w.prAPI.ForgeErr = errors.New("no forge")
	w.prAPI.CommentsErr = errors.New("no comments")
	if _, err := rv.Open(ctx, prURL, nil); err != nil {
		t.Errorf("forge/comment failures should not fail the open: %v", err)
	}
	rv.Leave()
	rv.Leave() // leaving twice is harmless
	rv.Close()
	if _, err := rv.Open(ctx, prURL, nil); err != nil {
		t.Fatal(err)
	}
	rv.Close()
	if w.opener.closedCount() != 4 {
		t.Errorf("closed = %d", w.opener.closedCount())
	}
}

func TestReviewerOpenSwapsTheSwitch(t *testing.T) {
	w := newWorld()
	sw := engine.NewSwitch(w.local)
	rv := New(Config{Switch: sw, Local: w.localAPI, Opener: w.opener})
	ctx := context.Background()
	info, err := rv.Open(ctx, prURL, nil)
	if err != nil || info.Number != 7 {
		t.Fatal(info, err)
	}
	if m, _ := sw.Meta(ctx); m.Name != "PR #7 Add A" {
		t.Errorf("meta name = %q", m.Name)
	}
	fd, err := sw.Diff(ctx, "a.go", engine.Unstaged)
	if err != nil || len(fd.Notes) != 1 || fd.Notes[0].Head != "@bob" {
		t.Errorf("diff = %+v, %v", fd, err)
	}
	if rv.listAPI() != engine.PRAPI(w.prAPI) {
		t.Error("while reviewing, the list comes from the pull request's engine")
	}
	rv.Leave()
	if sw.Current() != engine.Client(w.local) {
		t.Error("Leave should restore the local client")
	}
	if rv.listAPI() != engine.PRAPI(w.localAPI) {
		t.Error("after leaving, the list comes from the workspace")
	}
	// A reviewer with no switch still tracks the pull request.
	bare := New(Config{Opener: w.opener})
	if _, err := bare.Open(ctx, prURL, nil); err != nil {
		t.Fatal(err)
	}
	bare.Leave()
}

func TestExtendKeepsWhatIsThere(t *testing.T) {
	rv := New(Config{})
	existing := func(app.Host) tea.Cmd { return nil }
	cfg := app.Config{Actions: map[keymap.Action]app.ActionFunc{"other": existing}}
	rv.Extend(&cfg)
	if cfg.Keys == nil || cfg.Actions["other"] == nil {
		t.Fatal("Extend must keep existing actions and create the keys")
	}
	for _, a := range []keymap.Action{ActList, ActComment, ActApprove, ActRequestChanges, ActMerge, ActComments, ActFix} {
		if cfg.Actions[a] == nil {
			t.Errorf("action %s is not registered", a)
		}
	}
	ids := map[string]bool{}
	for _, p := range cfg.Panels {
		ids[p.ID()] = true
	}
	for _, id := range []string{panelList, panelComment, panelSubmit, panelMerge, panelComments, panelMessage} {
		if !ids[id] {
			t.Errorf("panel %s is not registered", id)
		}
	}
	for key, want := range map[string]keymap.Action{"R": ActList, "A": ActApprove, "X": ActRequestChanges, "M": ActMerge, "C": ActComments, "f": ActFix} {
		if got, _ := cfg.Keys.Lookup(keymap.Files, key); got != want {
			t.Errorf("%s in the file list = %q, want %q", key, got, want)
		}
	}
	if got, _ := cfg.Keys.Lookup(keymap.Diff, "c"); got != ActComment {
		t.Errorf("c in the diff = %q", got)
	}
	if got, _ := cfg.Keys.Lookup(keymap.Files, "c"); got == ActComment {
		t.Error("c belongs to the diff only: the file list's c is another feature's")
	}
}

// ---------------------------------------------------------------- the agent hand-off

func TestFixHandsTheCommentToTheAgent(t *testing.T) {
	w := newWorld()
	w.prAPI.Existing = append(w.prAPI.Existing, engine.PRComment{ID: 6, Path: "a.go", Line: 1, Old: true, Author: "cy", Body: "what was here?"})
	w.pr.Set(engine.Key{Path: "a.go", Group: engine.Unstaged}, engine.FileDiff{Path: "a.go", Hunks: []engine.Hunk{{OldStart: 1, NewStart: 1, Rows: []engine.Row{
		{Kind: engine.Del, OldLine: 1, Text: "old text"},
		{Kind: engine.Add, NewLine: 1, Text: "new text"},
		{Kind: engine.Context, OldLine: 2, NewLine: 2, Text: "same"},
	}}}})
	h := newHarness(t, w)
	h.openPR()
	host := &agentHost{}

	if cmd := h.rv.actComments(host); cmd != nil {
		t.Fatal("opening the list needs no command")
	}
	if !reflect.DeepEqual(host.opened, []string{panelComments}) {
		t.Fatalf("opened = %v", host.opened)
	}
	p := h.rv.comments
	if len(p.items) != 2 || p.items[0].line != 1 || p.items[1].line != 2 {
		t.Fatalf("items = %+v", p.items)
	}
	out := ansi.Strip(strings.Join(p.View(80, 20, th), "\n"))
	for _, want := range []string{"Review comments on #7", "a.go:1", "@cy", "what was here?", "a.go:2", "@bob", "f/enter send to agent"} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q:\n%s", want, out)
		}
	}

	// Enter on the old-side comment: the selection is the old line.
	cmd := p.Update(keyMsg("enter"), host)
	if cmd == nil {
		t.Fatal("enter should read the line")
	}
	msg := cmd()
	if _, ok := msg.(textMsg); !ok {
		t.Fatalf("msg = %T", msg)
	}
	if got := p.Update(msg, host); got == nil {
		t.Fatal("a sent comment should produce a notice")
	} else if n, ok := got().(app.NoticeMsg); !ok || n.Err || !strings.Contains(n.Text, "a.go:1") {
		t.Errorf("notice = %+v", n)
	}
	want := selection.Selection{Path: "a.go", Side: selection.Old, StartLine: 1, EndLine: 1, Text: "old text"}
	if host.sentSel != want || host.sentMsg != "@cy: what was here?" {
		t.Errorf("sent %+v %q", host.sentSel, host.sentMsg)
	}
	if host.closed != 1 {
		t.Error("the panel should close after sending")
	}

	// The second comment is on the new side.
	p.cursor = 1
	msg = p.Update(keyMsg("f"), host)()
	p.Update(msg, host)
	want = selection.Selection{Path: "a.go", Side: selection.New, StartLine: 2, EndLine: 2, Text: "same"}
	if host.sentSel != want {
		t.Errorf("sent %+v", host.sentSel)
	}
}

func TestFixErrorsAndEdges(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.openPR()
	host := &agentHost{err: errors.New("no pane")}
	h.rv.actComments(host)
	p := h.rv.comments

	msg := p.Update(keyMsg("enter"), host)()
	if cmd := p.Update(msg, host); cmd != nil || !strings.Contains(p.err, "agent: no pane") || host.closed != 0 {
		t.Errorf("an agent failure stays in the panel: err=%q closed=%d", p.err, host.closed)
	}

	// A line that is not in the diff is still sent, with no text.
	if got := lineText(context.Background(), w.pr, entry{path: "a.go", line: 77}); got != "" {
		t.Errorf("text = %q", got)
	}
	if got := lineText(context.Background(), w.pr, entry{path: "nope.go", line: 1}); got != "" {
		t.Errorf("text = %q", got)
	}
	w.pr.DiffErr = errors.New("x")
	if got := lineText(context.Background(), w.pr, entry{path: "a.go", line: 2}); got != "" {
		t.Errorf("text = %q", got)
	}
	if got := lineText(context.Background(), &changesFail{w.pr}, entry{path: "a.go", line: 2}); got != "" {
		t.Errorf("text = %q", got)
	}

	h.rv.Leave()
	if n, ok := h.rv.actComments(host)().(app.NoticeMsg); !ok || !n.Err || n.Text != notReviewing {
		t.Errorf("notice = %+v", n)
	}
}

type changesFail struct{ *engine.Fake }

func (*changesFail) Changes(context.Context) (engine.Snapshot, error) {
	return engine.Snapshot{}, errors.New("no changes")
}

func TestCommentsPanelDraftsAndNavigation(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.openPR()
	a := h.rv.active()
	ctx := context.Background()
	a.store.addDraft(ctx, engine.PRDraft{Path: "a.go", Line: 3, Body: "my draft"})
	a.store.addDraft(ctx, engine.PRDraft{Path: "b.go", Line: 1, Body: "second draft"})
	host := &agentHost{}
	p := h.rv.comments

	// The cursor starts on the comment under the selected lines.
	p.start(a, "a.go", selection.Selection{Path: "a.go", StartLine: 3, EndLine: 4})
	if p.items[p.cursor].body != "my draft" {
		t.Errorf("cursor on %+v", p.items[p.cursor])
	}
	// Else on the first comment of the open file.
	p.start(a, "b.go", selection.Selection{})
	if p.items[p.cursor].path != "b.go" {
		t.Errorf("cursor on %+v", p.items[p.cursor])
	}
	p.start(a, "a.go", selection.Selection{})
	if p.cursor != 0 {
		t.Errorf("cursor = %d", p.cursor)
	}

	p.Update(keyMsg("j"), host)
	p.Update(keyMsg("down"), host)
	p.Update(keyMsg("j"), host)
	p.Update(keyMsg("j"), host) // stops at the last
	if p.cursor != 2 {
		t.Errorf("cursor = %d", p.cursor)
	}
	p.Update(keyMsg("k"), host)
	p.Update(keyMsg("up"), host)
	p.Update(keyMsg("k"), host)
	if p.cursor != 0 {
		t.Errorf("cursor = %d", p.cursor)
	}

	// Enter on a draft explains; d on a posted comment explains.
	p.cursor = 1
	if p.Update(keyMsg("enter"), host) != nil || !strings.Contains(p.err, "not on GitHub yet") {
		t.Errorf("err = %q", p.err)
	}
	p.cursor = 0
	p.Update(keyMsg("d"), host)
	if !strings.Contains(p.err, "only your own drafts") {
		t.Errorf("err = %q", p.err)
	}

	// d deletes the draft.
	p.cursor = 1
	cmd := p.Update(keyMsg("d"), host)
	if cmd == nil || !p.busy {
		t.Fatal("d should start deleting")
	}
	if p.Update(keyMsg("j"), host) != nil { // busy: keys are ignored
		t.Error("keys are ignored while busy")
	}
	done := p.Update(cmd(), host)
	if n, ok := done().(app.NoticeMsg); !ok || n.Text != "Draft deleted" || !n.Reload {
		t.Errorf("notice = %+v", n)
	}
	if len(p.items) != 2 || p.busy {
		t.Errorf("items = %d busy = %v", len(p.items), p.busy)
	}
	if _, drafts := a.store.counts(); drafts != 1 {
		t.Errorf("drafts = %d", drafts)
	}

	// A failed delete leaves the row and says why.
	w.prAPI.DeleteErr = errors.New("gone already")
	p.cursor = 1
	p.Update(p.Update(keyMsg("d"), host)(), host)
	if !strings.Contains(p.err, "gone already") || len(p.items) != 2 {
		t.Errorf("err = %q items = %d", p.err, len(p.items))
	}

	// Late answers for an earlier opening are ignored.
	p.Update(deletedMsg{seq: p.seq - 1}, host)
	p.Update(textMsg{seq: p.seq - 1}, host)
	p.Update(keyMsg("esc"), host)
	if host.closed != 1 {
		t.Errorf("closed = %d", host.closed)
	}
	p.items, p.cursor = nil, 0
	p.Update(keyMsg("enter"), host) // nothing to act on
	if out := ansi.Strip(strings.Join(p.View(60, 12, th), "\n")); !strings.Contains(out, "No review comments yet.") {
		t.Errorf("view = %s", out)
	}
	p.refill()
}

func TestCommentsPanelScrollsLongLists(t *testing.T) {
	a := &active{info: engine.PRInfo{Number: 1}, store: newStore(&engine.FakePR{}, "")}
	for i := 1; i <= 40; i++ {
		a.store.posted = append(a.store.posted, engine.PRComment{ID: int64(i), Path: "f.go", Line: i, Author: "a", Body: fmt.Sprintf("comment %d", i)})
	}
	p := &commentsPanel{r: New(Config{})}
	p.start(a, "f.go", selection.Selection{})
	host := &agentHost{}
	for range 30 {
		p.Update(keyMsg("j"), host)
	}
	out := ansi.Strip(strings.Join(p.View(70, 14, th), "\n"))
	if !strings.Contains(out, "comment 31") || strings.Contains(out, "comment 1 ") {
		t.Errorf("view should follow the cursor:\n%s", out)
	}
	for range 30 {
		p.Update(keyMsg("k"), host)
	}
	if out := ansi.Strip(strings.Join(p.View(70, 14, th), "\n")); !strings.Contains(out, "comment 1") {
		t.Errorf("view should scroll back:\n%s", out)
	}
}

// ---------------------------------------------------------------- panels that ignore late answers

func TestPanelsIgnoreStaleAnswers(t *testing.T) {
	w := newWorld()
	h := newHarness(t, w)
	h.openPR()
	host := &agentHost{}
	r := h.rv
	a := r.active()

	r.list.start()
	r.list.Update(listMsg{seq: r.list.seq - 1, err: errors.New("old")}, host)
	r.list.Update(openedMsg{seq: r.list.seq - 1, err: errors.New("old")}, host)
	r.list.Update(progressMsg{seq: r.list.seq - 1}, host)
	if r.list.err != "" || host.closed != 0 {
		t.Errorf("stale list answers were applied: %q", r.list.err)
	}

	r.comment.start(selection.Selection{Path: "a.go", StartLine: 1, EndLine: 1})
	r.comment.Update(draftMsg{seq: r.comment.seq - 1, err: errors.New("old")}, host)
	r.comment.Update(tea.PasteMsg{Content: "pasted"}, host)
	if r.comment.err != "" || r.comment.ed.Value() != "pasted" {
		t.Errorf("comment panel: err=%q text=%q", r.comment.err, r.comment.ed.Value())
	}
	r.comment.busy = true
	r.comment.Update(tea.PasteMsg{Content: "more"}, host)
	r.comment.Update(keyMsg("x"), host)
	if r.comment.ed.Value() != "pasted" {
		t.Error("a busy panel takes no input")
	}

	r.submit.start(a, engine.VerdictApprove)
	r.submit.Update(submitMsg{seq: r.submit.seq - 1, err: errors.New("old")}, host)
	r.submit.Update(tea.PasteMsg{Content: "summary"}, host)
	r.submit.busy = true
	r.submit.Update(tea.PasteMsg{Content: "no"}, host)
	r.submit.Update(keyMsg("x"), host)
	if r.submit.err != "" || r.submit.ed.Value() != "summary" {
		t.Errorf("submit panel: err=%q text=%q", r.submit.err, r.submit.ed.Value())
	}

	r.merge.start(a)
	r.merge.Update(statusMsg{seq: r.merge.seq - 1, err: errors.New("old")}, host)
	r.merge.Update(mergedMsg{seq: r.merge.seq - 1, err: errors.New("old")}, host)
	if r.merge.err != "" || !r.merge.loading {
		t.Errorf("merge panel applied a stale answer: %q", r.merge.err)
	}
	r.merge.busy = true
	if r.merge.Update(keyMsg("esc"), host) != nil || host.closed != 0 {
		t.Error("a busy merge panel takes no input")
	}

	// A comment saved after the pull request was left cannot be sent.
	r.Leave()
	r.comment.busy = false
	r.comment.ed.Insert("late")
	r.comment.save()
	if !strings.Contains(r.comment.err, "not reviewing") {
		t.Errorf("err = %q", r.comment.err)
	}
}

func TestMessagePanel(t *testing.T) {
	p := &messagePanel{}
	p.set("Title", "some words that explain what to do next")
	out := ansi.Strip(strings.Join(p.View(20, 10, th), "\n"))
	if !strings.Contains(out, "Title") || !strings.Contains(out, "esc close") {
		t.Errorf("view = %s", out)
	}
	host := &agentHost{}
	p.Update(keyMsg("x"), host)
	p.Update(tea.WindowSizeMsg{}, host)
	for _, k := range []string{"esc", "enter", "q"} {
		p.Update(keyMsg(k), host)
	}
	if host.closed != 3 {
		t.Errorf("closed = %d", host.closed)
	}
	if got := firstLine("  one\ntwo"); got != "one" {
		t.Errorf("firstLine = %q", got)
	}
}

func TestListCursorWindowAndLongTitles(t *testing.T) {
	w := newWorld()
	w.localAPI.Summaries = nil
	for i := 1; i <= 40; i++ {
		w.localAPI.Summaries = append(w.localAPI.Summaries, engine.PRSummary{Number: i, Title: strings.Repeat("title ", 20), Author: "someone-with-a-long-name", URL: fmt.Sprintf("u%d", i)})
	}
	h := newHarness(t, w)
	h.key("R")
	for range 35 {
		h.key("j")
	}
	h.wantScreen("#36")
	h.wantNoScreen("#1  ")
	for range 35 {
		h.key("k")
	}
	h.wantScreen("#1 ")
	h.send(keyMsg("ctrl+c")) // ctrl+c still quits the program through the panel
}

func BenchmarkStoreNotesFor(b *testing.B) {
	api := &engine.FakePR{}
	for i := 0; i < 300; i++ {
		api.Existing = append(api.Existing, engine.PRComment{ID: int64(i), Path: fmt.Sprintf("f%d.go", i%10), Line: i + 1, Author: "a", Body: "a comment worth reading\nover two lines"})
	}
	s := newStore(api, "")
	if err := s.load(context.Background()); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.notesFor("f3.go")
	}
}

func BenchmarkEditorView(b *testing.B) {
	var e editor
	e.Insert(strings.Repeat("a line of review text that wraps around the box\n", 20))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = e.View(60, th, false)
	}
}

type navStub struct {
	engine.Client
	*engine.NavFake
}

func TestNotedForwardsNavigationToThePullRequestEngine(t *testing.T) {
	inner := navStub{engine.NewFake(engine.Meta{}, engine.Snapshot{}, nil), engine.NewNavFake(map[string][]string{"pr.go": {"x"}})}
	var c engine.Client = &noted{Client: inner}
	nv, ok := c.(engine.Navigator)
	if !ok {
		t.Fatal("noted must be an engine.Navigator")
	}
	ctx := context.Background()
	if r, err := nv.Find(ctx, "pr", 10); err != nil || len(r.Results) != 1 {
		t.Errorf("find = %+v, %v", r, err)
	}
	if _, err := nv.File(ctx, "pr.go", 0, 10); err != nil {
		t.Errorf("file: %v", err)
	}
	bare := &noted{Client: engine.NewFake(engine.Meta{}, engine.Snapshot{}, nil)}
	if _, err := bare.Find(ctx, "pr", 10); err == nil {
		t.Error("a client without navigation should report an error")
	}
}

// ctxBlindOpener is an Opener that, like the git commands in checkoutPR,
// does not stop when its context ends: it finishes only when released.
type ctxBlindOpener struct {
	*fakeOpener
	started chan struct{}
	release chan struct{}
}

func (o ctxBlindOpener) Open(ctx context.Context, url string, progress func(string)) (Session, error) {
	close(o.started)
	<-o.release
	return o.fakeOpener.Open(ctx, url, progress)
}

// Quitting while a pull request is still opening must cancel the open, wait for
// it and release what it checked out, so nothing is left in the user's repo.
func TestCloseWaitsForOpenInFlight(t *testing.T) {
	w := newWorld()
	op := ctxBlindOpener{fakeOpener: w.opener, started: make(chan struct{}), release: make(chan struct{})}
	rv := New(Config{Switch: engine.NewSwitch(w.local), Opener: op})

	openErr := make(chan error, 1)
	go func() { _, err := rv.Open(context.Background(), prURL, nil); openErr <- err }()
	<-op.started

	closed := make(chan struct{})
	go func() { rv.Close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("Close returned while an open was still running")
	case <-time.After(50 * time.Millisecond):
	}

	close(op.release)
	<-closed
	if err := <-openErr; err == nil {
		t.Error("an open cancelled by Close should fail")
	}
	if n := w.opener.closedCount(); n != 1 {
		t.Errorf("the in-flight session must be released exactly once, closed %d", n)
	}
	if _, ok := rv.Active(); ok {
		t.Error("no pull request may be active after Close")
	}
}
