package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"px0/internal/tui/engine"
)

func tuiRepo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("a.txt", "one\ntwo\nthree\n")
	write("b.txt", "keep\n")
	git("add", "-A")
	git("commit", "-q", "-m", "init")
	write("a.txt", "one\nTWO\nthree\nfour\n")
	write("b.txt", "keep\nmore\n")
	git("add", "b.txt")
	write("fresh.txt", "brand new\n")
	return dir
}

// TestTUIEngineOverHTTP drives the real engine through the terminal UI's HTTP
// client: the same path `px0 tui` takes.
func TestTUIEngineOverHTTP(t *testing.T) {
	root := tuiRepo(t)
	base, stop, err := startTUIEngine(root)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := engine.NewHTTP(base, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	ch, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The engine scans in the background and announces the changes on the stream.
	var snap engine.Snapshot
	for u := range ch {
		if u.Err != nil {
			t.Fatalf("change stream: %v", u.Err)
		}
		if snap = u.Snapshot; len(snap.Changes) > 0 {
			break
		}
	}
	got := map[engine.Key]string{}
	for _, ch := range snap.Changes {
		got[ch.Key()] = ch.Status
	}
	for k, st := range map[engine.Key]string{
		{Path: "b.txt", Group: engine.Staged}:        "M",
		{Path: "a.txt", Group: engine.Unstaged}:      "M",
		{Path: "fresh.txt", Group: engine.Untracked}: "U",
	} {
		if got[k] != st {
			t.Errorf("change %v = %q, want %q (all: %v)", k, got[k], st, got)
		}
	}
	if snap.Branch == "" {
		t.Error("branch missing from the snapshot")
	}

	meta, err := c.Meta(ctx)
	if err != nil || !meta.Git || meta.Name != filepath.Base(root) {
		t.Errorf("meta = %+v, %v", meta, err)
	}
	if s, err := c.Changes(ctx); err != nil || len(s.Changes) != len(snap.Changes) {
		t.Errorf("Changes = %+v, %v", s, err)
	}

	fd, err := c.Diff(ctx, "a.txt", engine.Unstaged)
	if err != nil || len(fd.Hunks) != 1 {
		t.Fatalf("diff = %+v, %v", fd, err)
	}
	var adds, dels int
	for _, r := range fd.Hunks[0].Rows {
		switch r.Kind {
		case engine.Add:
			adds++
		case engine.Del:
			dels++
		}
	}
	if adds != 2 || dels != 1 {
		t.Errorf("a.txt diff has +%d -%d, want +2 -1", adds, dels)
	}
	fresh, err := c.Diff(ctx, "fresh.txt", engine.Untracked)
	if err != nil || len(fresh.Hunks) != 1 || fresh.Hunks[0].Rows[0].Text != "brand new" {
		t.Errorf("untracked diff = %+v, %v", fresh, err)
	}

	// The stream reports a change made after startup.
	if err := os.WriteFile(filepath.Join(root, "later.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for u := range ch {
		if u.Err != nil {
			t.Fatalf("change stream: %v", u.Err)
		}
		if _, ok := u.Snapshot.Find(engine.Key{Path: "later.txt", Group: engine.Untracked}); ok {
			return
		}
	}
	t.Fatal("stream closed before reporting the new file")
}

func TestStartTUIEngineStops(t *testing.T) {
	base, stop, err := startTUIEngine(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := engine.NewHTTP(base, nil)
	if _, err := c.Meta(context.Background()); err != nil {
		t.Fatal(err)
	}
	stop()
	if _, err := c.Meta(context.Background()); err == nil {
		t.Error("engine still answering after stop")
	}
}

func TestStartTUIEngineStopEndsItsGitWatcher(t *testing.T) {
	watchers := func() int {
		buf := make([]byte, 1<<22)
		return strings.Count(string(buf[:runtime.Stack(buf, true)]), "(*GitWatcher).loop(")
	}
	before := watchers()
	_, stop, err := startTUIEngine(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stop()
	for deadline := time.Now().Add(5 * time.Second); watchers() > before; {
		if time.Now().After(deadline) {
			t.Fatalf("git watchers = %d after stop, want at most %d", watchers(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func BenchmarkStartTUIEngine(b *testing.B) {
	root := b.TempDir()
	for i := 0; i < b.N; i++ {
		_, stop, err := startTUIEngine(root)
		if err != nil {
			b.Fatal(err)
		}
		stop()
	}
}

// unsetenv clears name for the rest of the test and restores it afterwards.
func unsetenv(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "")
	os.Unsetenv(name)
}

func TestDisableGitPrompts(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	unsetenv(t, "GIT_SSH")
	unsetenv(t, "GIT_SSH_COMMAND")
	root := tuiRepo(t)

	disableGitPrompts(root)
	if got := os.Getenv("GIT_TERMINAL_PROMPT"); got != "0" {
		t.Errorf("GIT_TERMINAL_PROMPT = %q, want 0", got)
	}
	if got := os.Getenv("GIT_SSH_COMMAND"); got != "ssh -o BatchMode=yes" {
		t.Errorf("GIT_SSH_COMMAND = %q", got)
	}

	t.Setenv("GIT_SSH_COMMAND", "ssh -i ~/.ssh/work")
	disableGitPrompts(root)
	if got := os.Getenv("GIT_SSH_COMMAND"); got != "ssh -i ~/.ssh/work" {
		t.Errorf("a GIT_SSH_COMMAND the user set was replaced: %q", got)
	}

	unsetenv(t, "GIT_SSH_COMMAND")
	t.Setenv("GIT_SSH", "plink")
	disableGitPrompts(root)
	if got, ok := os.LookupEnv("GIT_SSH_COMMAND"); ok {
		t.Errorf("GIT_SSH_COMMAND = %q would override GIT_SSH", got)
	}

	unsetenv(t, "GIT_SSH")
	if out, err := exec.Command("git", "-C", root, "config", "core.sshCommand", "ssh -i ~/.ssh/id_work").CombinedOutput(); err != nil {
		t.Fatalf("git config: %v\n%s", err, out)
	}
	disableGitPrompts(root)
	if got, ok := os.LookupEnv("GIT_SSH_COMMAND"); ok {
		t.Errorf("GIT_SSH_COMMAND = %q would override core.sshCommand", got)
	}
}
