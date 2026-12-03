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
	Next     map[string][]string  // the panes next to each pane; when set, Focus fails between panes that are not neighbors, as herdr does
	Err      map[string]error     // by method name: "Panes", "Processes", "Split", "Run", "SendText", "Focus", "Notify"
	Calls    []string             // one line per call, "Method arg arg"
	Focused  string               // the pane last passed as Focus's second argument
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

// Focus implements Client.
func (f *Fake) Focus(from, to string) error {
	f.record("Focus %s %s", from, to)
	if err := f.fail("Focus"); err != nil {
		return err
	}
	if f.Next != nil && !slices.Contains(f.Next[from], to) {
		return notNextTo(from, to)
	}
	f.Focused = to
	return nil
}

// Notify implements Client.
func (f *Fake) Notify(title, body string) error {
	f.record("Notify %s %s", title, body)
	return f.fail("Notify")
}

var _ Client = (*Fake)(nil)
