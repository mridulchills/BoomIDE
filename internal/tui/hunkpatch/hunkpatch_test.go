package hunkpatch

import (
	"strings"
	"testing"

	"px0/internal/tui/engine"
)

func hunk() engine.Hunk {
	return engine.Hunk{OldStart: 10, NewStart: 10, Section: "func f()", Rows: []engine.Row{
		{Kind: engine.Context, OldLine: 10, NewLine: 10, Text: "keep"},
		{Kind: engine.Del, OldLine: 11, Text: "old1"},
		{Kind: engine.Del, OldLine: 12, Text: "old2"},
		{Kind: engine.Add, NewLine: 11, Text: "new1"},
		{Kind: engine.Add, NewLine: 12, Text: "new2"},
		{Kind: engine.Add, NewLine: 13, Text: "new3"},
		{Kind: engine.Context, OldLine: 13, NewLine: 14, Text: "tail"},
	}}
}

func TestWholeHunk(t *testing.T) {
	for _, a := range []engine.HunkAction{engine.HunkStage, engine.HunkUnstage} {
		got, ok := Build(hunk(), nil, a)
		want := "@@ -10,4 +10,5 @@ func f()\n keep\n-old1\n-old2\n+new1\n+new2\n+new3\n tail"
		if !ok || got != want {
			t.Errorf("%s: got %q ok=%v", a, got, ok)
		}
	}
}

func TestStagePartial(t *testing.T) {
	// pick old1 (1) and new1 (3): old2 stays, new2/new3 are left out.
	got, ok := Build(hunk(), map[int]bool{1: true, 3: true}, engine.HunkStage)
	want := "@@ -10,4 +10,4 @@ func f()\n keep\n-old1\n old2\n+new1\n tail"
	if !ok || got != want {
		t.Errorf("got %q ok=%v", got, ok)
	}
}

func TestUnstagePartial(t *testing.T) {
	h := hunk()
	h.NewStart = 20
	// pick old2 (2) and new3 (5): old1 stays deleted, new1/new2 stay in the index.
	got, ok := Build(h, map[int]bool{2: true, 5: true}, engine.HunkUnstage)
	want := "@@ -20,5 +20,5 @@ func f()\n keep\n-old2\n new1\n new2\n+new3\n tail"
	if !ok || got != want {
		t.Errorf("got %q ok=%v", got, ok)
	}
}

func TestNothingPicked(t *testing.T) {
	if p, ok := Build(hunk(), map[int]bool{}, engine.HunkStage); ok || p != "" {
		t.Errorf("empty pick gave %q", p)
	}
	// only a context row picked
	if _, ok := Build(hunk(), map[int]bool{0: true}, engine.HunkUnstage); ok {
		t.Error("context-only pick produced a patch")
	}
}

func TestNoSection(t *testing.T) {
	h := engine.Hunk{OldStart: 1, NewStart: 1, Rows: []engine.Row{{Kind: engine.Add, NewLine: 1, Text: "x"}}}
	got, ok := Build(h, nil, engine.HunkStage)
	if !ok || !strings.HasPrefix(got, "@@ -1,0 +1,1 @@\n") || strings.HasSuffix(got, "\n") {
		t.Errorf("got %q", got)
	}
}

func BenchmarkBuild(b *testing.B) {
	h := engine.Hunk{OldStart: 1, NewStart: 1}
	for i := 0; i < 500; i++ {
		h.Rows = append(h.Rows, engine.Row{Kind: engine.Add, NewLine: i + 1, Text: "some added line of code"})
	}
	pick := map[int]bool{}
	for i := 0; i < 250; i++ {
		pick[i] = true
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Build(h, pick, engine.HunkStage)
	}
}
