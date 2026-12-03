package engine

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestGroupString(t *testing.T) {
	for g, want := range map[Group]string{Staged: "Staged", Unstaged: "Unstaged", Untracked: "Untracked", Group(9): "Unknown"} {
		if got := g.String(); got != want {
			t.Errorf("Group(%d) = %q, want %q", g, got, want)
		}
	}
}

func TestSnapshotHelpers(t *testing.T) {
	cs := []Change{
		{"b.go", Untracked, "U"},
		{"z.go", Staged, "A"},
		{"a.go", Unstaged, "M"},
		{"a.go", Staged, "M"},
	}
	SortChanges(cs)
	want := []Key{{"a.go", Staged}, {"z.go", Staged}, {"a.go", Unstaged}, {"b.go", Untracked}}
	for i, c := range cs {
		if c.Key() != want[i] {
			t.Fatalf("order[%d] = %v, want %v", i, c.Key(), want[i])
		}
	}
	s := Snapshot{Changes: cs}
	if s.Count(Staged) != 2 || s.Count(Untracked) != 1 {
		t.Errorf("counts wrong: %d %d", s.Count(Staged), s.Count(Untracked))
	}
	if c, ok := s.Find(Key{"z.go", Staged}); !ok || c.Status != "A" {
		t.Errorf("Find = %v %v", c, ok)
	}
	if _, ok := s.Find(Key{"nope", Staged}); ok {
		t.Error("Find found a missing key")
	}
}

func TestFake(t *testing.T) {
	k := Key{"a.go", Unstaged}
	f := NewFake(Meta{Name: "r"}, Snapshot{Changes: []Change{{"a.go", Unstaged, "M"}}}, nil)
	f.Set(k, FileDiff{Path: "a.go"})
	ctx, cancel := context.WithCancel(context.Background())

	if m, _ := f.Meta(ctx); m.Name != "r" {
		t.Errorf("meta = %v", m)
	}
	if s, _ := f.Changes(ctx); len(s.Changes) != 1 {
		t.Errorf("changes = %v", s)
	}
	if d, err := f.Diff(ctx, "a.go", Unstaged); err != nil || d.Path != "a.go" {
		t.Errorf("diff = %v, %v", d, err)
	}
	if _, err := f.Diff(ctx, "missing", Unstaged); err == nil {
		t.Error("want error for unknown diff")
	}
	f.DiffErr = errors.New("boom")
	if _, err := f.Diff(ctx, "a.go", Unstaged); err == nil || f.DiffHits != 3 {
		t.Errorf("DiffErr not returned (hits %d)", f.DiffHits)
	}

	ch, err := f.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u := <-ch; u.Err != nil || len(u.Snapshot.Changes) != 1 {
		t.Errorf("first update = %v", u)
	}
	f.Push(Snapshot{})
	if u := <-ch; u.Err != nil || len(u.Snapshot.Changes) != 0 {
		t.Errorf("pushed update = %v", u)
	}
	f.Fail(errors.New("stream broke"))
	if u := <-ch; u.Err == nil || u.Err.Error() != "stream broke" {
		t.Errorf("failure update = %v", u)
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("channel delivered after cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("channel not closed after cancel")
	}
	// Push after unsubscribe must not panic.
	time.Sleep(10 * time.Millisecond)
	f.Push(Snapshot{})
}

func BenchmarkSortChanges(b *testing.B) {
	cs := make([]Change, 5000)
	for i := range cs {
		cs[i] = Change{Path: string(rune('a'+i%26)) + "/" + string(rune('a'+i%7)), Group: Group(i % 3)}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c := append([]Change(nil), cs...)
		SortChanges(c)
	}
}
