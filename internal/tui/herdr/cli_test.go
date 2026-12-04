package herdr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scripted is a Runner that answers from a table keyed by the joined args and
// records every command.
type scripted struct {
	answers map[string]string
	errs    map[string]error
	ran     []string
}

func (s *scripted) run(args ...string) ([]byte, error) {
	key := strings.Join(args, " ")
	s.ran = append(s.ran, key)
	if err := s.errs[key]; err != nil {
		return nil, err
	}
	a, ok := s.answers[key]
	if !ok {
		return nil, errors.New("unexpected command: " + key)
	}
	return []byte(a), nil
}

const (
	paneListJSON = `{"id":"cli:pane:list","result":{"panes":[{"cwd":"/r","pane_id":"w1:p1","tab_id":"w1:t1"},{"cwd":"/r/x","pane_id":"w1:p2","tab_id":"w1:t1"}],"type":"pane_list"}}`
	procJSON     = `{"result":{"process_info":{"foreground_processes":[{"argv":["sh","-c","x"]},{"argv":["px0","tui"]}],"pane_id":"w1:p2"}}}`
	splitJSON    = `{"result":{"pane":{"cwd":"/r","pane_id":"w1:p3","tab_id":"w1:t1"},"type":"pane_info"}}`
)

// neighborJSON is herdr's answer to `pane neighbor --pane from`: pane_id is
// always from, neighbor_pane_id is there only when a pane is in that direction.
func neighborJSON(from, id string) string {
	if id == "" {
		return `{"result":{"neighbor":{"direction":"x","pane_id":"` + from + `"},"type":"pane_neighbor"}}`
	}
	return `{"result":{"neighbor":{"direction":"x","neighbor_pane_id":"` + id + `","pane_id":"` + from + `"},"type":"pane_neighbor"}}`
}

func TestCLICommands(t *testing.T) {
	s := &scripted{answers: map[string]string{
		"pane list":                      paneListJSON,
		"pane process-info --pane w1:p2": procJSON,
		"pane split w1:p1 --direction right --ratio 0.5 --focus --cwd /r": splitJSON,
		"pane split w1:p1 --direction right --ratio 0.5 --focus":          splitJSON,
		"pane run w1:p3 exec px0":                                         `{"result":{}}`,
		"pane send-text w1:p1 hello":                                      ``,
		"notification show px0 --body -boom":                              `{"result":{}}`,
	}}
	c := NewCLI(s.run)

	panes, err := c.Panes()
	if err != nil || len(panes) != 2 || panes[1] != (Pane{ID: "w1:p2", TabID: "w1:t1", CWD: "/r/x"}) {
		t.Errorf("Panes = %+v, %v", panes, err)
	}
	procs, err := c.Processes("w1:p2")
	if err != nil || len(procs) != 2 || procs[1].Argv[0] != "px0" {
		t.Errorf("Processes = %+v, %v", procs, err)
	}
	for _, cwd := range []string{"/r", ""} {
		p, err := c.Split("w1:p1", cwd)
		if err != nil || p.ID != "w1:p3" || p.TabID != "w1:t1" {
			t.Errorf("Split(%q) = %+v, %v", cwd, p, err)
		}
	}
	if err := c.Run("w1:p3", "exec px0"); err != nil {
		t.Error(err)
	}
	if err := c.SendText("w1:p1", "hello"); err != nil {
		t.Error(err)
	}
	if err := c.Notify("px0", "-boom"); err != nil {
		t.Error(err)
	}
	wantRan := []string{"pane list", "pane process-info --pane w1:p2",
		"pane split w1:p1 --direction right --ratio 0.5 --focus --cwd /r",
		"pane split w1:p1 --direction right --ratio 0.5 --focus",
		"pane run w1:p3 exec px0", "pane send-text w1:p1 hello",
		"notification show px0 --body -boom"}
	if strings.Join(s.ran, "|") != strings.Join(wantRan, "|") {
		t.Errorf("ran %q\nwant %q", s.ran, wantRan)
	}
}

// herdr 0.9 rejects `--body=<text>` with "unknown option", so the body must
// be its own argument after `--body`, even when it starts with a hyphen.
func TestCLINotifyPassesBodyAsSeparateArgument(t *testing.T) {
	var got []string
	run := func(args ...string) ([]byte, error) {
		got = append([]string(nil), args...)
		return []byte(`{"result":{}}`), nil
	}
	if err := NewCLI(run).Notify("px0", "-pane w1:p4 is not next to pane w1:p1"); err != nil {
		t.Fatal(err)
	}
	want := []string{"notification", "show", "px0", "--body", "-pane w1:p4 is not next to pane w1:p1"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args = %q, want %q", got, want)
	}
}

func TestCLIFocusFindsTheDirection(t *testing.T) {
	// From p2, p1 is on the left: right, then left are tried.
	s := &scripted{answers: map[string]string{
		"pane neighbor --pane w1:p2 --direction right": neighborJSON("w1:p2", ""),
		"pane neighbor --pane w1:p2 --direction left":  neighborJSON("w1:p2", "w1:p1"),
		"pane focus --pane w1:p2 --direction left":     `{"result":{}}`,
	}}
	if err := NewCLI(s.run).Focus("w1:p2", "w1:p1"); err != nil {
		t.Fatal(err)
	}
	want := "pane neighbor --pane w1:p2 --direction right|pane neighbor --pane w1:p2 --direction left|pane focus --pane w1:p2 --direction left"
	if got := strings.Join(s.ran, "|"); got != want {
		t.Errorf("ran %q", got)
	}

	// No direction reaches the pane.
	s = &scripted{answers: map[string]string{}}
	for _, d := range []string{"right", "left", "down", "up"} {
		s.answers["pane neighbor --pane w1:p2 --direction "+d] = neighborJSON("w1:p2", "")
	}
	if err := NewCLI(s.run).Focus("w1:p2", "w1:p9"); err == nil || !strings.Contains(err.Error(), "not next to") {
		t.Errorf("err = %v", err)
	}
}

func TestCLIErrors(t *testing.T) {
	boom := errors.New("boom")
	failing := func(cmd string) *CLI {
		return NewCLI((&scripted{errs: map[string]error{cmd: boom}}).run)
	}
	garbage := NewCLI((&scripted{answers: map[string]string{
		"pane list": "not json", "pane process-info --pane p": "x",
		"pane split p --direction right --ratio 0.5 --focus": `{"result":{"pane":{}}}`,
		"pane neighbor --pane p --direction right":           "x",
	}}).run)

	if _, err := failing("pane list").Panes(); err != boom {
		t.Errorf("Panes err = %v", err)
	}
	if _, err := garbage.Panes(); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Errorf("Panes garbage err = %v", err)
	}
	if _, err := failing("pane process-info --pane p").Processes("p"); err != boom {
		t.Errorf("Processes err = %v", err)
	}
	if _, err := garbage.Processes("p"); err == nil {
		t.Error("Processes garbage should fail")
	}
	if _, err := failing("pane split p --direction right --ratio 0.5 --focus").Split("p", ""); err != boom {
		t.Errorf("Split err = %v", err)
	}
	if _, err := garbage.Split("p", ""); err == nil || !strings.Contains(err.Error(), "no pane") {
		t.Errorf("Split empty err = %v", err)
	}
	if err := failing("pane run p x").Run("p", "x"); err != boom {
		t.Errorf("Run err = %v", err)
	}
	if err := failing("pane send-text p x").SendText("p", "x"); err != boom {
		t.Errorf("SendText err = %v", err)
	}
	if err := failing("pane neighbor --pane p --direction right").Focus("p", "q"); err != boom {
		t.Errorf("Focus err = %v", err)
	}
	if err := garbage.Focus("p", "q"); err == nil {
		t.Error("Focus garbage should fail")
	}
}

func TestError(t *testing.T) {
	if got := (&Error{Code: "pane_not_found", Message: "pane w1:p2 not found"}).Error(); got != "herdr: pane w1:p2 not found (pane_not_found)" {
		t.Errorf("Error() = %q", got)
	}
	if got := (&Error{Code: "x"}).Error(); got != "herdr: x" {
		t.Errorf("Error() = %q", got)
	}
}

func TestExecRunner(t *testing.T) {
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	ok := writeScript(t, dir, "herdr-ok", `printf '%s ' "$@" > `+args+`; echo '{"result":{}}'`)
	apiErr := writeScript(t, dir, "herdr-apierr", `echo '{"error":{"code":"pane_not_found","message":"pane w1:p2 not found"}}' >&2; exit 1`)
	plainErr := writeScript(t, dir, "herdr-plain", `echo oops >&2; exit 2`)

	out, err := ExecRunner(ok)("pane", "list")
	if err != nil || strings.TrimSpace(string(out)) != `{"result":{}}` {
		t.Fatalf("ok: %q %v", out, err)
	}
	if b, _ := os.ReadFile(args); string(b) != "pane list " {
		t.Errorf("args = %q", b)
	}

	_, err = ExecRunner(apiErr)("pane", "get", "w1:p2")
	var he *Error
	if !errors.As(err, &he) || he.Code != CodePaneNotFound {
		t.Errorf("api error = %v", err)
	}

	if _, err = ExecRunner(plainErr)("pane", "list"); err == nil || !strings.Contains(err.Error(), "oops") {
		t.Errorf("plain error = %v", err)
	}

	if _, err = ExecRunner(filepath.Join(dir, "missing"))("pane", "list"); err == nil || !strings.Contains(err.Error(), "herdr not found") {
		t.Errorf("missing binary = %v", err)
	}
}

func BenchmarkCLIPanes(b *testing.B) {
	c := NewCLI((&scripted{answers: map[string]string{"pane list": paneListJSON}}).run)
	for b.Loop() {
		if _, err := c.Panes(); err != nil {
			b.Fatal(err)
		}
	}
}
