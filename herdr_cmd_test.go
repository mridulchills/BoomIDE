package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"px0/internal/tui/herdr"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestHerdrToggleReadsHerdrEnvironment(t *testing.T) {
	f := &herdr.Fake{PaneList: []herdr.Pane{{ID: "w1:p4", TabID: "w1:t2"}}}
	var out bytes.Buffer
	err := herdrCommand([]string{"toggle"}, env(map[string]string{
		"HERDR_ACTIVE_PANE_ID":  "w1:p4",
		"HERDR_ACTIVE_TAB_ID":   "w1:t2",
		"HERDR_ACTIVE_PANE_CWD": "/repo",
		"HERDR_PANE_ID":         "w1:p9", // the key command's own pane loses to the active one
	}), f, "/bin/px0", &out)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "opened new1" {
		t.Errorf("output = %q", got)
	}
	if got := f.Calls[len(f.Calls)-2]; got != "Split w1:p4 /repo" {
		t.Errorf("split call = %q", got)
	}
}

func TestHerdrToggleFlagsAndFallbacks(t *testing.T) {
	f := &herdr.Fake{PaneList: []herdr.Pane{{ID: "w1:p1", TabID: "w1:t1"}, {ID: "w1:p2", TabID: "w1:t1"}}}
	var out bytes.Buffer
	// Run by hand: HERDR_PANE_ID is the fallback, flags override.
	if err := herdrCommand([]string{"toggle", "--pane", "w1:p2", "--cwd", "/x"}, env(map[string]string{"HERDR_PANE_ID": "w1:p1"}), f, "px0", &out); err != nil {
		t.Fatal(err)
	}
	if got := f.Calls[len(f.Calls)-2]; got != "Split w1:p2 /x" {
		t.Errorf("flags ignored: %q", got)
	}
	f = &herdr.Fake{PaneList: []herdr.Pane{{ID: "w1:p1", TabID: "w1:t1"}}}
	if err := herdrCommand([]string{"toggle"}, env(map[string]string{"HERDR_PANE_ID": "w1:p1"}), f, "px0", &out); err != nil {
		t.Fatal(err)
	}
	if got := f.Calls[len(f.Calls)-2]; got != "Split w1:p1 " {
		t.Errorf("fallback pane ignored: %q", got)
	}
}

// A key command's output is not shown, so a failed toggle reaches the user as a
// herdr notification.
func TestHerdrToggleFailureShowsNotification(t *testing.T) {
	// The tab is [w1:p3 | w1:p1 | w1:p2], with px0 in w1:p2 opened from w1:p1.
	f := &herdr.Fake{
		PaneList: []herdr.Pane{{ID: "w1:p1", TabID: "w1:t1"}, {ID: "w1:p2", TabID: "w1:t1"}, {ID: "w1:p3", TabID: "w1:t1"}},
		Procs:    map[string][]herdr.Process{"w1:p2": {{Argv: []string{"px0", "tui", herdr.OriginFlag, "w1:p1"}}}},
		Next:     map[string][]string{"w1:p3": {"w1:p1"}, "w1:p1": {"w1:p3", "w1:p2"}, "w1:p2": {"w1:p1"}},
	}
	var out bytes.Buffer
	err := herdrCommand([]string{"toggle"}, env(map[string]string{"HERDR_ACTIVE_PANE_ID": "w1:p3"}), f, "px0", &out)
	if err == nil || !strings.Contains(err.Error(), "not next to") {
		t.Fatalf("err = %v", err)
	}
	if got, want := f.Calls[len(f.Calls)-1], "Notify px0 "+err.Error(); got != want {
		t.Errorf("last call = %q, want %q", got, want)
	}

	// When herdr cannot show the notification either, both errors are returned.
	f.Err = map[string]error{"Notify": errors.New("no socket")}
	err = herdrCommand([]string{"toggle"}, env(map[string]string{"HERDR_ACTIVE_PANE_ID": "w1:p3"}), f, "px0", &out)
	if err == nil || !strings.Contains(err.Error(), "not next to") || !strings.Contains(err.Error(), "no socket") {
		t.Errorf("err = %v", err)
	}
}

func TestHerdrCommandErrors(t *testing.T) {
	var out bytes.Buffer
	for _, args := range [][]string{nil, {"focus"}} {
		if err := herdrCommand(args, env(nil), &herdr.Fake{}, "px0", &out); err == nil || !strings.Contains(err.Error(), "usage: px0 herdr toggle") {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	if err := herdrCommand([]string{"toggle", "--nope"}, env(nil), &herdr.Fake{}, "px0", &out); err == nil {
		t.Error("an unknown flag should fail")
	}
	if err := herdrCommand([]string{"toggle"}, env(nil), &herdr.Fake{}, "px0", &out); err == nil || !strings.Contains(err.Error(), "no active pane") {
		t.Errorf("no pane: %v", err)
	}
	f := &herdr.Fake{Err: map[string]error{"Panes": errors.New("socket closed")}}
	if err := herdrCommand([]string{"toggle", "--pane", "w1:p1"}, env(nil), f, "px0", &out); err == nil || !strings.Contains(err.Error(), "socket closed") {
		t.Errorf("herdr failure: %v", err)
	}
}

func TestHerdrBin(t *testing.T) {
	if got := herdrBin(env(nil)); got != "herdr" {
		t.Errorf("default = %q", got)
	}
	if got := herdrBin(env(map[string]string{"HERDR_BIN_PATH": "/opt/herdr"})); got != "/opt/herdr" {
		t.Errorf("HERDR_BIN_PATH = %q", got)
	}
}

func TestParseTUIArgs(t *testing.T) {
	var out bytes.Buffer
	tests := []struct {
		args        []string
		dir, origin string
	}{
		{nil, ".", ""},
		{[]string{"/repo"}, "/repo", ""},
		{[]string{"--herdr-origin", "w1:p1"}, ".", "w1:p1"},
		{[]string{"--herdr-origin=w1:p1", "/repo"}, "/repo", "w1:p1"},
	}
	for _, tt := range tests {
		dir, origin, err := parseTUIArgs(tt.args, &out)
		if err != nil || dir != tt.dir || origin != tt.origin {
			t.Errorf("parseTUIArgs(%q) = %q, %q, %v", tt.args, dir, origin, err)
		}
	}
	if _, _, err := parseTUIArgs([]string{"--bogus"}, &out); err == nil {
		t.Error("an unknown flag should fail")
	}
}

func BenchmarkHerdrToggle(b *testing.B) {
	e := env(map[string]string{"HERDR_ACTIVE_PANE_ID": "w1:p1", "HERDR_ACTIVE_PANE_CWD": "/repo"})
	for b.Loop() {
		f := &herdr.Fake{PaneList: []herdr.Pane{{ID: "w1:p1", TabID: "w1:t1"}}}
		if err := herdrCommand([]string{"toggle"}, e, f, "px0", &bytes.Buffer{}); err != nil {
			b.Fatal(err)
		}
	}
}
