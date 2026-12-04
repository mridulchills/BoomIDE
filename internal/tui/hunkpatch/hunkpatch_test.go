package hunkpatch

import (
	"os"
	"os/exec"
	"path/filepath"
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
	// pick old1 (1) and new1 (3): old2 stays after new1, new2/new3 are left out.
	got, ok := Build(hunk(), map[int]bool{1: true, 3: true}, engine.HunkStage)
	want := "@@ -10,4 +10,4 @@ func f()\n keep\n-old1\n+new1\n old2\n tail"
	if !ok || got != want {
		t.Errorf("got %q ok=%v", got, ok)
	}
}

func TestUnstagePartial(t *testing.T) {
	h := hunk()
	h.NewStart = 20
	// pick old2 (2) and new3 (5): old1 stays deleted, new1/new2 stay in the
	// index, and old2 comes back between them, where it was paired.
	got, ok := Build(h, map[int]bool{2: true, 5: true}, engine.HunkUnstage)
	want := "@@ -20,5 +20,5 @@ func f()\n keep\n new1\n-old2\n new2\n+new3\n tail"
	if !ok || got != want {
		t.Errorf("got %q ok=%v", got, ok)
	}
}

// replaced is the hunk git prints for f3, f4 replaced by f3', f4' in a
// six-line file; each side-by-side row pairs fN with fN'.
func replaced() engine.Hunk {
	return engine.Hunk{OldStart: 1, NewStart: 1, Rows: []engine.Row{
		{Kind: engine.Context, OldLine: 1, NewLine: 1, Text: "f1"},
		{Kind: engine.Context, OldLine: 2, NewLine: 2, Text: "f2"},
		{Kind: engine.Del, OldLine: 3, Text: "f3"},
		{Kind: engine.Del, OldLine: 4, Text: "f4"},
		{Kind: engine.Add, NewLine: 3, Text: "f3'"},
		{Kind: engine.Add, NewLine: 4, Text: "f4'"},
		{Kind: engine.Context, OldLine: 5, NewLine: 5, Text: "f5"},
		{Kind: engine.Context, OldLine: 6, NewLine: 6, Text: "f6"},
	}}
}

// applyToIndex stages index as calc.txt in a fresh repository, applies patch
// to the index the way the engine does, and returns the index's calc.txt.
func applyToIndex(t *testing.T, index, patch string, action engine.HunkAction) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	git := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("", "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "calc.txt"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	git("", "add", "calc.txt")
	full := "diff --git a/calc.txt b/calc.txt\n--- a/calc.txt\n+++ b/calc.txt\n" + patch + "\n"
	args := []string{"apply", "--unidiff-zero", "--whitespace=nowarn", "--cached"}
	if action == engine.HunkUnstage {
		args = append(args, "-R")
	}
	git(full, append(args, "-")...)
	return git("", "show", ":calc.txt")
}

func TestStageOneRowKeepsLineOrder(t *testing.T) {
	// The index holds HEAD; stage only the f3 -> f3' row.
	patch, ok := Build(replaced(), map[int]bool{2: true, 4: true}, engine.HunkStage)
	if !ok {
		t.Fatal("no patch")
	}
	got := applyToIndex(t, "f1\nf2\nf3\nf4\nf5\nf6\n", patch, engine.HunkStage)
	if want := "f1\nf2\nf3'\nf4\nf5\nf6\n"; got != want {
		t.Errorf("index = %q, want %q\npatch:\n%s", got, want, patch)
	}
}

func TestUnstageOneRowKeepsLineOrder(t *testing.T) {
	// The whole replacement is staged; unstage only the f4 -> f4' row.
	patch, ok := Build(replaced(), map[int]bool{3: true, 5: true}, engine.HunkUnstage)
	if !ok {
		t.Fatal("no patch")
	}
	got := applyToIndex(t, "f1\nf2\nf3'\nf4'\nf5\nf6\n", patch, engine.HunkUnstage)
	if want := "f1\nf2\nf3'\nf4\nf5\nf6\n"; got != want {
		t.Errorf("index = %q, want %q\npatch:\n%s", got, want, patch)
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
