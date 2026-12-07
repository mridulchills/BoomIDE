package engine

import (
	"context"
	"errors"
	"testing"
	"time"
)

func snapOf(branch string) Snapshot { return Snapshot{Git: true, Branch: branch} }

func recv(t *testing.T, ch <-chan Update) Update {
	t.Helper()
	select {
	case u, ok := <-ch:
		if !ok {
			t.Fatal("stream closed")
		}
		return u
	case <-time.After(5 * time.Second):
		t.Fatal("no update")
	}
	return Update{}
}

func TestSwitchForwardsCalls(t *testing.T) {
	a := NewFake(Meta{Name: "a"}, snapOf("a"), map[Key]FileDiff{{"x", Unstaged}: {Path: "x"}})
	b := NewFake(Meta{Name: "b"}, snapOf("b"), map[Key]FileDiff{{"y", Unstaged}: {Path: "y"}})
	sw := NewSwitch(a)
	ctx := context.Background()
	if sw.Current() != Client(a) {
		t.Fatal("Current should be the first client")
	}
	if m, _ := sw.Meta(ctx); m.Name != "a" {
		t.Errorf("meta = %v", m)
	}
	if s, _ := sw.Changes(ctx); s.Branch != "a" {
		t.Errorf("changes = %v", s)
	}
	if d, err := sw.Diff(ctx, "x", Unstaged); err != nil || d.Path != "x" {
		t.Errorf("diff = %v %v", d, err)
	}
	sw.Swap(b)
	if m, _ := sw.Meta(ctx); m.Name != "b" {
		t.Errorf("after swap meta = %v", m)
	}
	if _, err := sw.Diff(ctx, "x", Unstaged); err == nil {
		t.Error("the old client's file should be unknown after a swap")
	}
	if d, err := sw.Diff(ctx, "y", Unstaged); err != nil || d.Path != "y" {
		t.Errorf("diff = %v %v", d, err)
	}
	if s, _ := sw.Changes(ctx); s.Branch != "b" {
		t.Errorf("changes = %v", s)
	}
}

func TestSwitchStreamFollowsSwap(t *testing.T) {
	a := NewFake(Meta{}, snapOf("a1"), nil)
	b := NewFake(Meta{}, snapOf("b1"), nil)
	sw := NewSwitch(a)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := sw.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u := recv(t, ch); u.Snapshot.Branch != "a1" {
		t.Fatalf("first = %v", u)
	}
	a.Push(snapOf("a2"))
	if u := recv(t, ch); u.Snapshot.Branch != "a2" {
		t.Fatalf("push = %v", u)
	}
	sw.Swap(b)
	if u := recv(t, ch); u.Snapshot.Branch != "b1" {
		t.Fatalf("after swap = %v", u)
	}
	// The abandoned client no longer reaches the stream.
	a.Push(snapOf("a3"))
	b.Push(snapOf("b2"))
	if u := recv(t, ch); u.Snapshot.Branch != "b2" {
		t.Fatalf("stale update leaked: %v", u)
	}
	a.Fail(errors.New("old"))
	b.Fail(errors.New("new"))
	if u := recv(t, ch); u.Err == nil || u.Err.Error() != "new" {
		t.Fatalf("error = %v", u)
	}
	cancel()
	for range ch {
	}
}

type failingClient struct{ *Fake }

func (*failingClient) Subscribe(context.Context) (<-chan Update, error) {
	return nil, errors.New("cannot subscribe")
}

func TestSwitchSubscribeErrors(t *testing.T) {
	sw := NewSwitch(&failingClient{NewFake(Meta{}, Snapshot{}, nil)})
	if _, err := sw.Subscribe(context.Background()); err == nil {
		t.Fatal("a first subscription failure should be returned")
	}

	// A failure after a swap arrives on the stream; the next swap recovers it.
	good := NewFake(Meta{}, snapOf("g"), nil)
	sw = NewSwitch(good)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := sw.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recv(t, ch)
	sw.Swap(&failingClient{NewFake(Meta{}, Snapshot{}, nil)})
	if u := recv(t, ch); u.Err == nil {
		t.Fatalf("want the subscribe failure on the stream, got %v", u)
	}
	sw.Swap(good)
	if u := recv(t, ch); u.Snapshot.Branch != "g" {
		t.Fatalf("recovered = %v", u)
	}
}

// A stream whose client closes it waits for the next swap instead of ending.
func TestSwitchStreamSurvivesClosedClientStream(t *testing.T) {
	a := NewFake(Meta{}, snapOf("a"), nil)
	b := NewFake(Meta{}, snapOf("b"), nil)
	sw := NewSwitch(a)
	ctx, cancel := context.WithCancel(context.Background())
	ch, _ := sw.Subscribe(ctx)
	recv(t, ch)
	// Closing the inner stream: Fake closes it when its context ends, which a
	// swap does. Swapping twice quickly must still land on the newest client.
	sw.Swap(NewFake(Meta{}, snapOf("mid"), nil))
	sw.Swap(b)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case u := <-ch:
			if u.Snapshot.Branch == "b" {
				cancel()
				return
			}
		case <-deadline:
			t.Fatal("never reached the newest client")
		}
	}
}

func BenchmarkSwitchDiff(b *testing.B) {
	f := NewFake(Meta{}, snapOf("a"), map[Key]FileDiff{{"x", Unstaged}: {Path: "x"}})
	sw := NewSwitch(f)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := sw.Diff(ctx, "x", Unstaged); err != nil {
			b.Fatal(err)
		}
	}
}

type navClient struct {
	Client
	*NavFake
}

func TestSwitchForwardsNavigationToCurrentClient(t *testing.T) {
	a := navClient{NewFake(Meta{Name: "a"}, snapOf("a"), nil), NewNavFake(map[string][]string{"local.go": {"x"}})}
	b := navClient{NewFake(Meta{Name: "b"}, snapOf("b"), nil), NewNavFake(map[string][]string{"pr.go": {"y"}})}
	sw := NewSwitch(a)
	ctx := context.Background()
	if r, err := sw.Find(ctx, "go", 10); err != nil || len(r.Results) != 1 || r.Results[0].Path != "local.go" {
		t.Fatalf("find = %+v, %v", r, err)
	}
	sw.Swap(b)
	if r, err := sw.Find(ctx, "go", 10); err != nil || len(r.Results) != 1 || r.Results[0].Path != "pr.go" {
		t.Fatalf("find after swap = %+v, %v", r, err)
	}
	if r, err := sw.Search(ctx, SearchOpts{Query: "y"}); err != nil || r.Total != 1 {
		t.Errorf("search after swap = %+v, %v", r, err)
	}
	if c, err := sw.File(ctx, "pr.go", 0, 10); err != nil || c.Total != 1 {
		t.Errorf("file after swap = %+v, %v", c, err)
	}
	if _, err := sw.File(ctx, "local.go", 0, 10); err == nil {
		t.Error("the old client's file should be unknown after a swap")
	}
	sw.Swap(NewFake(Meta{}, snapOf(""), nil))
	if _, err := sw.Find(ctx, "go", 10); err == nil {
		t.Error("a client without navigation should report an error")
	}
}

func TestSwitchForwardsDefinitionToCurrentClient(t *testing.T) {
	a := navClient{NewFake(Meta{Name: "a"}, snapOf("a"), nil), NewNavFake(nil)}
	b := navClient{NewFake(Meta{Name: "b"}, snapOf("b"), nil), NewNavFake(nil)}
	a.Defs = map[string]DefResponse{"X": {Defs: []Definition{{Path: "a.go", Line: 1}}}}
	b.Defs = map[string]DefResponse{"X": {Defs: []Definition{{Path: "b.go", Line: 2}}}}
	sw := NewSwitch(a)
	var _ Definer = sw // the app installs go to definition when the engine has it
	ctx := context.Background()
	if r, err := sw.Definition(ctx, DefQuery{Path: "f.go", Word: "X"}); err != nil || len(r.Defs) != 1 || r.Defs[0].Path != "a.go" {
		t.Fatalf("definition = %+v, %v", r, err)
	}
	sw.Swap(b)
	if r, err := sw.Definition(ctx, DefQuery{Path: "f.go", Word: "X"}); err != nil || len(r.Defs) != 1 || r.Defs[0].Path != "b.go" {
		t.Fatalf("definition after swap = %+v, %v", r, err)
	}
	sw.Swap(NewFake(Meta{}, snapOf(""), nil))
	if _, err := sw.Definition(ctx, DefQuery{Word: "X"}); err == nil {
		t.Error("a client without definitions should report an error")
	}
}
