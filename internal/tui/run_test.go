package tui

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
)

func fake() *engine.Fake {
	return engine.NewFake(engine.Meta{Name: "demo", Git: true, Ready: true},
		engine.Snapshot{Git: true, Changes: []engine.Change{{Path: "a.go", Group: engine.Unstaged, Status: "M"}}},
		map[engine.Key]engine.FileDiff{{Path: "a.go", Group: engine.Unstaged}: {Path: "a.go", Hunks: []engine.Hunk{{
			OldStart: 1, NewStart: 1, Rows: []engine.Row{{Kind: engine.Add, NewLine: 1, Text: "hello"}},
		}}}})
}

func TestRunNeedsEngine(t *testing.T) {
	if err := Run(Options{}); err == nil {
		t.Fatal("Run without an engine should fail")
	}
}

func TestRunQuits(t *testing.T) {
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- Run(Options{
			App: app.Config{Engine: fake(), PollInterval: -1},
			In:  strings.NewReader("q"), Out: &out, Width: 100, Height: 20,
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after q")
	}
	if !strings.Contains(out.String(), "BoomIDE") {
		t.Errorf("nothing was drawn: %q", out.String())
	}
}

func BenchmarkRunStartup(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = Run(Options{
			App: app.Config{Engine: fake(), PollInterval: -1},
			In:  strings.NewReader("q"), Out: io.Discard, Width: 120, Height: 40,
		})
	}
}
