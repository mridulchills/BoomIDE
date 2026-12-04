package herdr

import (
	"errors"
	"testing"
)

func TestFake(t *testing.T) {
	boom := errors.New("boom")
	f := &Fake{PaneList: []Pane{{ID: "w1:p1", TabID: "w1:t1"}}, Procs: map[string][]Process{"w1:p1": {{Argv: []string{"x"}}}}}
	if p, err := f.Panes(); err != nil || len(p) != 1 {
		t.Errorf("Panes = %v, %v", p, err)
	}
	if p, err := f.Processes("w1:p1"); err != nil || len(p) != 1 {
		t.Errorf("Processes = %v, %v", p, err)
	}
	a, _ := f.Split("w1:p1", "/x")
	b, _ := f.Split("w1:p1", "/x")
	if a.ID == b.ID || a.TabID != "w1:t1" || len(f.PaneList) != 3 {
		t.Errorf("Split ids %q %q tab %q", a.ID, b.ID, a.TabID)
	}
	if err := f.Run("w1:p1", "ls"); err != nil {
		t.Error(err)
	}
	if err := f.SendText("w1:p1", "t"); err != nil || f.Texts["w1:p1"][0] != "t" {
		t.Errorf("SendText: %v %v", err, f.Texts)
	}
	if err := f.Focus(a.ID); err != nil || f.Focused != a.ID {
		t.Errorf("Focus: %v %q", err, f.Focused)
	}
	var he *Error
	if err := f.Focus("w1:p9"); !errors.As(err, &he) || he.Code != CodePaneNotFound || f.Focused != a.ID {
		t.Errorf("Focus of a missing pane: %v %q", err, f.Focused)
	}
	if err := f.Notify("px0", "body"); err != nil || f.Calls[len(f.Calls)-1] != "Notify px0 body" {
		t.Errorf("Notify: %v %q", err, f.Calls)
	}

	f.Err = map[string]error{"Panes": boom, "Processes": boom, "Split": boom, "Run": boom, "SendText": boom, "Focus": boom, "Notify": boom}
	if _, err := f.Panes(); err != boom {
		t.Error("Panes should fail")
	}
	if _, err := f.Processes("p"); err != boom {
		t.Error("Processes should fail")
	}
	if _, err := f.Split("p", ""); err != boom {
		t.Error("Split should fail")
	}
	for name, err := range map[string]error{"Run": f.Run("p", ""), "SendText": f.SendText("p", ""), "Focus": f.Focus("q"), "Notify": f.Notify("t", "b")} {
		if err != boom {
			t.Errorf("%s should fail", name)
		}
	}
}
