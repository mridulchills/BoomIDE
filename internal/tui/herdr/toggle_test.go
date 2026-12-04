package herdr

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// viewerProc is how a running `px0 tui` shows up in a pane's processes.
func viewerProc(origin string) []Process {
	return []Process{{Argv: []string{"sh", "-c", "px0 tui"}}, {Argv: []string{"/bin/px0", "tui", OriginFlag, origin}}}
}

func TestToggleOpensPx0BesideActivePane(t *testing.T) {
	f := &Fake{PaneList: []Pane{{ID: "w1:p1", TabID: "w1:t1", CWD: "/repo"}, {ID: "w1:p2", TabID: "w1:t1"}}}
	out, err := Toggle(f, Active{Pane: "w1:p1", CWD: "/repo/sub"}, "/usr/local/bin/px0")
	if err != nil {
		t.Fatal(err)
	}
	if out != (Outcome{Opened, "new1"}) {
		t.Errorf("outcome = %+v", out)
	}
	cmd := startCommand("/usr/local/bin/px0", "w1:p1")
	want := []string{"Panes", "Processes w1:p1", "Processes w1:p2", "Split w1:p1 /repo/sub", "Run new1 " + cmd}
	if strings.Join(f.Calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(f.Calls, "\n"), strings.Join(want, "\n"))
	}
}

// The tab is [w1:p3 | w1:p1 | w1:p2], with px0 in w1:p2 opened from w1:p1.
var (
	threePanes = []Pane{{ID: "w1:p1", TabID: "w1:t1"}, {ID: "w1:p2", TabID: "w1:t1"}, {ID: "w1:p3", TabID: "w1:t1"}}
	threeProcs = map[string][]Process{"w1:p2": viewerProc("w1:p1")}
)

func TestToggleFocusesBetweenPx0AndOrigin(t *testing.T) {
	f := &Fake{PaneList: threePanes, Procs: threeProcs}
	out, err := Toggle(f, Active{Pane: "w1:p1"}, "px0")
	if err != nil || out != (Outcome{FocusedViewer, "w1:p2"}) || f.Focused != "w1:p2" {
		t.Errorf("from the agent pane: %+v %v focused=%q", out, err, f.Focused)
	}

	f = &Fake{PaneList: threePanes, Procs: threeProcs}
	out, err = Toggle(f, Active{Pane: "w1:p2"}, "px0")
	if err != nil || out != (Outcome{FocusedOrigin, "w1:p1"}) || f.Focused != "w1:p1" {
		t.Errorf("from px0: %+v %v focused=%q", out, err, f.Focused)
	}
	if got := f.Calls[len(f.Calls)-1]; got != "Focus w1:p1" {
		t.Errorf("last call = %q", got)
	}
}

// Focus is by pane id, so Cmd+E reaches px0 from a pane that is not next to it.
// With focus by direction this failed with "pane w1:p2 is not next to pane
// w1:p3".
func TestToggleFocusesPx0FromAPaneThatIsNotItsNeighbor(t *testing.T) {
	f := &Fake{PaneList: threePanes, Procs: threeProcs}
	out, err := Toggle(f, Active{Pane: "w1:p3"}, "px0")
	if err != nil || out != (Outcome{FocusedViewer, "w1:p2"}) || f.Focused != "w1:p2" {
		t.Errorf("out = %+v, err = %v, focused = %q", out, err, f.Focused)
	}
}

// px0 returns to its origin after the user split the origin pane, which puts
// the new pane between the two: [w1:p3 | w1:p1 | w1:p4 | w1:p2].
func TestToggleReturnsToOriginAfterItWasSplit(t *testing.T) {
	panes := append([]Pane{{ID: "w1:p4", TabID: "w1:t1"}}, threePanes...)
	f := &Fake{PaneList: panes, Procs: threeProcs}
	out, err := Toggle(f, Active{Pane: "w1:p2"}, "px0")
	if err != nil || out != (Outcome{FocusedOrigin, "w1:p1"}) || f.Focused != "w1:p1" {
		t.Errorf("out = %+v, err = %v, focused = %q", out, err, f.Focused)
	}
}

func TestToggleIgnoresPx0InOtherTabs(t *testing.T) {
	f := &Fake{
		PaneList: []Pane{{ID: "w1:p1", TabID: "w1:t1"}, {ID: "w1:p9", TabID: "w1:t2"}},
		Procs:    map[string][]Process{"w1:p9": viewerProc("w1:p8")},
	}
	out, err := Toggle(f, Active{Pane: "w1:p1", Tab: "w1:t1"}, "px0")
	if err != nil || out.Kind != Opened {
		t.Fatalf("%+v %v", out, err)
	}
	for _, c := range f.Calls {
		if c == "Processes w1:p9" {
			t.Error("looked at a pane in another tab")
		}
	}
}

func TestToggleErrors(t *testing.T) {
	two := []Pane{{ID: "w1:p1", TabID: "w1:t1"}, {ID: "w1:p2", TabID: "w1:t1"}}
	boom := errors.New("boom")
	tests := []struct {
		name   string
		f      *Fake
		active Active
		want   string
	}{
		{"no active pane", &Fake{}, Active{}, "no active pane"},
		{"unknown pane", &Fake{PaneList: two}, Active{Pane: "w9:p9"}, "pane w9:p9 not found"},
		{"list fails", &Fake{Err: map[string]error{"Panes": boom}}, Active{Pane: "w1:p1"}, "boom"},
		{"split fails", &Fake{PaneList: two, Err: map[string]error{"Split": boom}}, Active{Pane: "w1:p1"}, "boom"},
		{"run fails", &Fake{PaneList: two, Err: map[string]error{"Run": boom}}, Active{Pane: "w1:p1"}, "start BoomIDE in pane new1: boom"},
		{"focus px0 fails", &Fake{PaneList: two, Procs: map[string][]Process{"w1:p2": viewerProc("w1:p1")}, Err: map[string]error{"Focus": boom}}, Active{Pane: "w1:p1"}, "boom"},
		{"origin gone", &Fake{PaneList: two[1:], Procs: map[string][]Process{"w1:p2": viewerProc("w1:p1")}}, Active{Pane: "w1:p2"}, "w1:p1) is gone"},
		{"focus origin fails", &Fake{PaneList: two, Procs: map[string][]Process{"w1:p2": viewerProc("w1:p1")}, Err: map[string]error{"Focus": boom}}, Active{Pane: "w1:p2"}, "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Toggle(tt.f, tt.active, "px0")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestToggleSkipsPanesItCannotInspect(t *testing.T) {
	f := &Fake{PaneList: []Pane{{ID: "w1:p1", TabID: "w1:t1"}}, Err: map[string]error{"Processes": errors.New("closing")}}
	if out, err := Toggle(f, Active{Pane: "w1:p1"}, "px0"); err != nil || out.Kind != Opened {
		t.Errorf("%+v %v", out, err)
	}
}

func TestOriginOf(t *testing.T) {
	tests := []struct {
		argv []string
		want string
		ok   bool
	}{
		{[]string{"px0", "tui", "--herdr-origin", "w1:p1"}, "w1:p1", true},
		{[]string{"px0", "tui", "--herdr-origin=w1:p1", "."}, "w1:p1", true},
		{[]string{"px0", "tui", ".", "--herdr-origin", "w2:p3"}, "w2:p3", true},
		// A pane started as boomide, by path or by name, is found like a px0 one.
		{[]string{"boomide", "tui", "--herdr-origin", "w1:p1"}, "w1:p1", true},
		{[]string{"/usr/local/bin/boomide", "tui", "--herdr-origin=w1:p4", "."}, "w1:p4", true},
		{[]string{"px0", "tui"}, "", false},
		{[]string{"px0", "tui", "--herdr-origin"}, "", false},
		{[]string{"px0", "tui", "--herdr-origin="}, "", false},
		{[]string{"px0", "tui", "--herdr-origin", ""}, "", false},
		{[]string{"px0", "serve", "--herdr-origin", "w1:p1"}, "", false},
		{[]string{"px0"}, "", false},
		{nil, "", false},
	}
	for _, tt := range tests {
		if got, ok := originOf(tt.argv); got != tt.want || ok != tt.ok {
			t.Errorf("originOf(%q) = %q, %v; want %q, %v", tt.argv, got, ok, tt.want, tt.ok)
		}
	}
}

func TestShQuote(t *testing.T) {
	for in, want := range map[string]string{"px0": `'px0'`, "a b": `'a b'`, "it's": `'it'\''s'`, "": `''`} {
		if got := shQuote(in); got != want {
			t.Errorf("shQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

// writeScript writes an executable shell script and returns its path.
func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// The start command is typed into whatever shell the pane runs, so run it the
// way a shell would, with a px0 path that needs quoting.
func TestStartCommandRunsPx0(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "it's a dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "args")

	t.Run("success closes at once", func(t *testing.T) {
		px0 := writeScript(t, dir, "px0", `printf '%s\n' "$@" > "$PX0_LOG"`)
		cmd := exec.Command("sh", "-c", startCommand(px0, "w1:p1"))
		cmd.Env = append(os.Environ(), "PX0_LOG="+log)
		out, err := cmd.CombinedOutput()
		if err != nil || len(out) != 0 {
			t.Fatalf("err=%v output=%q", err, out)
		}
		b, _ := os.ReadFile(log)
		if got := string(b); got != "tui\n--herdr-origin\nw1:p1\n" {
			t.Errorf("px0 got args %q", got)
		}
	})

	t.Run("failure waits for Enter and shows the status", func(t *testing.T) {
		px0 := writeScript(t, dir, "px0fail", `echo boom >&2; exit 3`)
		cmd := exec.Command("sh", "-c", startCommand(px0, "w1:p1"))
		cmd.Stdin = strings.NewReader("\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		if s := string(out); !strings.Contains(s, "boom") || !strings.Contains(s, "BoomIDE exited with status 3") {
			t.Errorf("output = %q", s)
		}
	})
}

func BenchmarkToggleOpen(b *testing.B) {
	for b.Loop() {
		f := &Fake{PaneList: []Pane{{ID: "w1:p1", TabID: "w1:t1"}, {ID: "w1:p2", TabID: "w1:t1"}}}
		if _, err := Toggle(f, Active{Pane: "w1:p1", CWD: "/repo"}, "/bin/px0"); err != nil {
			b.Fatal(err)
		}
	}
}

func splitCWD(f *Fake) string {
	for _, c := range f.Calls {
		if rest, ok := strings.CutPrefix(c, "Split w1:p1 "); ok {
			return rest
		}
	}
	return "<no split>"
}

func TestToggleOpensInAgentCWD(t *testing.T) {
	agent, other := t.TempDir(), t.TempDir()
	panes := []Pane{{ID: "w1:p1", TabID: "w1:t1", CWD: "/primary"}}
	procs := func(ps ...Process) *Fake {
		return &Fake{PaneList: panes, Procs: map[string][]Process{"w1:p1": ps}}
	}
	missing := agent + "/gone"
	tests := []struct {
		name string
		f    *Fake
		a    Active
		want string
	}{
		{"agent cwd beats pane cwd", procs(Process{PID: 10, PGID: 20, CWD: other}, Process{PID: 20, PGID: 20, CWD: agent}), Active{Pane: "w1:p1", PaneCWD: "/primary"}, agent},
		{"no group leader: first usable cwd", procs(Process{PID: 10, PGID: 99}, Process{PID: 11, PGID: 99, CWD: agent}), Active{Pane: "w1:p1", PaneCWD: "/primary"}, agent},
		{"no usable cwd: pane cwd", procs(Process{PID: 10, PGID: 10}, Process{PID: 11, PGID: 10, CWD: missing}), Active{Pane: "w1:p1", PaneCWD: "/primary"}, "/primary"},
		{"leader cwd missing: next usable", procs(Process{PID: 10, PGID: 10, CWD: missing}, Process{PID: 11, PGID: 10, CWD: agent}), Active{Pane: "w1:p1", PaneCWD: "/primary"}, agent},
		{"process info fails: pane cwd", &Fake{PaneList: panes, Err: map[string]error{"Processes": errors.New("closing")}}, Active{Pane: "w1:p1", PaneCWD: "/primary"}, "/primary"},
		{"nothing known: inherit", procs(), Active{Pane: "w1:p1"}, ""},
		{"explicit cwd wins", procs(Process{PID: 20, PGID: 20, CWD: agent}), Active{Pane: "w1:p1", CWD: "/explicit", PaneCWD: "/primary"}, "/explicit"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Toggle(tc.f, tc.a, "px0"); err != nil {
				t.Fatal(err)
			}
			if got := splitCWD(tc.f); got != tc.want {
				t.Errorf("split cwd = %q, want %q", got, tc.want)
			}
		})
	}
}
