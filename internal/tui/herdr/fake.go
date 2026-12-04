package herdr

import (
	"fmt"
	"slices"
	"strconv"
)

// Fake is a Client for tests. It keeps a pane list, records every call, and
// fails the calls named in Err.
type Fake struct {
	PaneList []Pane
	Procs    map[string][]Process // by pane id
	Err      map[string]error     // by method name: "Panes", "Processes", "Split", "Run", "SendText", "Focus", "Notify"
	Calls    []string             // one line per call, "Method arg arg"
	Focused  string               // the pane last passed to Focus
	Texts    map[string][]string  // what SendText typed, by pane id
	next     int
}

func (f *Fake) fail(method string) error { return f.Err[method] }

func (f *Fake) record(format string, a ...any) { f.Calls = append(f.Calls, fmt.Sprintf(format, a...)) }

// Panes implements Client.
func (f *Fake) Panes() ([]Pane, error) {
	f.record("Panes")
	if err := f.fail("Panes"); err != nil {
		return nil, err
	}
	return append([]Pane(nil), f.PaneList...), nil
}

// Processes implements Client.
func (f *Fake) Processes(pane string) ([]Process, error) {
	f.record("Processes %s", pane)
	if err := f.fail("Processes"); err != nil {
		return nil, err
	}
	return f.Procs[pane], nil
}

// Split implements Client. The new pane joins the tab of from.
func (f *Fake) Split(from, cwd string) (Pane, error) {
	f.record("Split %s %s", from, cwd)
	if err := f.fail("Split"); err != nil {
		return Pane{}, err
	}
	var tab string
	for _, p := range f.PaneList {
		if p.ID == from {
			tab = p.TabID
		}
	}
	f.next++
	p := Pane{ID: "new" + strconv.Itoa(f.next), TabID: tab, CWD: cwd}
	f.PaneList = append(f.PaneList, p)
	return p, nil
}

// Run implements Client.
func (f *Fake) Run(pane, command string) error {
	f.record("Run %s %s", pane, command)
	return f.fail("Run")
}

// SendText implements Client.
func (f *Fake) SendText(pane, text string) error {
	f.record("SendText %s", pane)
	if err := f.fail("SendText"); err != nil {
		return err
	}
	if f.Texts == nil {
		f.Texts = map[string][]string{}
	}
	f.Texts[pane] = append(f.Texts[pane], text)
	return nil
}

// Focus implements Client. Like herdr, it focuses any pane in the session, next
// to the focused one or not, and fails for a pane that does not exist.
func (f *Fake) Focus(pane string) error {
	f.record("Focus %s", pane)
	if err := f.fail("Focus"); err != nil {
		return err
	}
	if !slices.ContainsFunc(f.PaneList, func(p Pane) bool { return p.ID == pane }) {
		return &Error{Code: CodePaneNotFound, Message: "pane " + pane + " not found"}
	}
	f.Focused = pane
	return nil
}

// Notify implements Client.
func (f *Fake) Notify(title, body string) error {
	f.record("Notify %s %s", title, body)
	return f.fail("Notify")
}

var _ Client = (*Fake)(nil)
