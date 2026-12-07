// Package nav adds code navigation to the terminal UI: a fuzzy file finder,
// a workspace search, a file viewer and the hand-off to an external editor.
//
// It plugs into the app through its extension points only (keymap bindings,
// app.Config.Actions and app.Config.Panels) and reads the engine through the
// small engine.Navigator interface. Install wires all of it with one call.
package nav

import (
	"context"
	"os/exec"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
)

// Actions and key contexts this package adds to the keymap.
const (
	ActFinder keymap.Action = "nav.finder" // open the file finder
	ActSearch keymap.Action = "nav.search" // open the workspace search
	ActOpen   keymap.Action = "nav.open"   // view the current file
	ActEdit   keymap.Action = "nav.edit"   // edit the current file in Neovim

	// Keys shared by the finder and the search panel.
	PickClose  keymap.Action = "picker.close"
	PickAccept keymap.Action = "picker.accept"
	PickNext   keymap.Action = "picker.next"
	PickPrev   keymap.Action = "picker.prev"
	PickPgDown keymap.Action = "picker.page-down"
	PickPgUp   keymap.Action = "picker.page-up"
	PickFirst  keymap.Action = "picker.first"
	PickLast   keymap.Action = "picker.last"
	PickFocus  keymap.Action = "picker.focus"
	PickInput  keymap.Action = "picker.input"

	SearchRegex keymap.Action = "search.regex"
	SearchCase  keymap.Action = "search.case"
	SearchWord  keymap.Action = "search.word"

	ViewDown     keymap.Action = "viewer.down"
	ViewUp       keymap.Action = "viewer.up"
	ViewHalfDown keymap.Action = "viewer.half-down"
	ViewHalfUp   keymap.Action = "viewer.half-up"
	ViewPgDown   keymap.Action = "viewer.page-down"
	ViewPgUp     keymap.Action = "viewer.page-up"
	ViewTop      keymap.Action = "viewer.top"
	ViewBottom   keymap.Action = "viewer.bottom"
	ViewSelect   keymap.Action = "viewer.select"
	ViewBack     keymap.Action = "viewer.back"

	CtxPicker     keymap.Context = "picker"      // finder and search, always
	CtxPickerList keymap.Context = "picker.list" // finder and search, results focused
	CtxSearch     keymap.Context = "search"
	CtxViewer     keymap.Context = "viewer"
)

// Panel ids; the viewer's origin names the panel to return to.
const (
	finderID = "finder"
	searchID = "search"
	viewerID = "viewer"
)

// Options replace the parts of the environment that tests cannot use for
// real. The zero value is the real thing.
type Options struct {
	LookPath func(string) (string, error)
	// Exec hands the terminal to a command, as tea.ExecProcess does.
	Exec func(*exec.Cmd, tea.ExecCallback) tea.Cmd
}

// hub ties the panels together: they share the engine, the keymap and the
// editor, and open one another.
type hub struct {
	ctx  context.Context
	nav  engine.Navigator
	eng  engine.Client
	keys *keymap.Map
	ed   editor
	// actions is the app's action table, so the viewer can run actions other
	// features bind globally (such as sending its selection to the agent).
	actions map[keymap.Action]app.ActionFunc

	finder *finder
	search *search
	viewer *viewer
	picker *defPicker

	// Go to definition: the newest lookup (older answers are dropped), its
	// cancel, and the places to return to.
	defSeq    int
	defCancel context.CancelFunc
	back      []backEntry
}

// Install adds navigation to cfg: key bindings, actions and panels. cfg.Engine
// is used for the workspace root; nav serves find, search and file reads.
func Install(cfg *app.Config, nav engine.Navigator) { InstallWith(cfg, nav, Options{}) }

// InstallWith is Install with the environment replaced, for tests.
func InstallWith(cfg *app.Config, nav engine.Navigator, o Options) {
	if cfg.Keys == nil {
		cfg.Keys = keymap.Default()
	}
	if cfg.Actions == nil {
		cfg.Actions = map[keymap.Action]app.ActionFunc{}
	}
	hb := &hub{ctx: context.Background(), nav: nav, eng: cfg.Engine, keys: cfg.Keys, ed: newEditor(o), actions: cfg.Actions}
	hb.finder = newFinder(hb)
	hb.search = newSearch(hb)
	hb.viewer = newViewer(hb)
	hb.picker = newDefPicker(hb)
	registerKeys(cfg.Keys)
	cfg.Panels = append(cfg.Panels, hb.finder, hb.search, hb.viewer, hb.picker)
	if _, ok := nav.(engine.Definer); ok {
		cfg.GoToDef = func(h app.Host, r app.DefRequest) tea.Cmd { return hb.lookup(h, r, false) }
	}
	cfg.Actions[ActFinder] = hb.openFinder
	cfg.Actions[ActSearch] = hb.openSearch
	cfg.Actions[ActOpen] = hb.openCurrent
	cfg.Actions[ActEdit] = hb.editCurrent
}

func registerKeys(m *keymap.Map) {
	for _, b := range []keymap.Binding{
		{Keys: []string{"cmd+p"}, Action: ActFinder, Context: keymap.Global, Help: "open a file by name"},
		{Keys: []string{"cmd+shift+f"}, Action: ActSearch, Context: keymap.Global, Help: "search the workspace"},
		{Keys: []string{"o"}, Action: ActOpen, Context: keymap.Global, Help: "view the current file"},
		{Keys: []string{"e"}, Action: ActEdit, Context: keymap.Global, Help: "edit the current file in Neovim"},

		{Keys: []string{"esc"}, Action: PickClose, Context: CtxPicker, Help: "close"},
		{Keys: []string{"enter"}, Action: PickAccept, Context: CtxPicker, Help: "open the selected result"},
		{Keys: []string{"down", "ctrl+n"}, Action: PickNext, Context: CtxPicker, Help: "next result"},
		{Keys: []string{"up", "ctrl+p"}, Action: PickPrev, Context: CtxPicker, Help: "previous result"},
		{Keys: []string{"pgdown"}, Action: PickPgDown, Context: CtxPicker, Help: "page down"},
		{Keys: []string{"pgup"}, Action: PickPgUp, Context: CtxPicker, Help: "page up"},
		{Keys: []string{"tab"}, Action: PickFocus, Context: CtxPicker, Help: "move between the query and the results"},

		{Keys: []string{"j"}, Action: PickNext, Context: CtxPickerList, Help: "next result"},
		{Keys: []string{"k"}, Action: PickPrev, Context: CtxPickerList, Help: "previous result"},
		{Keys: []string{"g", "home"}, Action: PickFirst, Context: CtxPickerList, Help: "first result"},
		{Keys: []string{"G", "end"}, Action: PickLast, Context: CtxPickerList, Help: "last result"},
		{Keys: []string{"/", "i"}, Action: PickInput, Context: CtxPickerList, Help: "back to the query"},

		{Keys: []string{"alt+r"}, Action: SearchRegex, Context: CtxSearch, Help: "toggle regular expression"},
		{Keys: []string{"alt+c"}, Action: SearchCase, Context: CtxSearch, Help: "toggle case sensitive"},
		{Keys: []string{"alt+w"}, Action: SearchWord, Context: CtxSearch, Help: "toggle whole word"},

		{Keys: []string{"j", "down"}, Action: ViewDown, Context: CtxViewer, Help: "cursor down"},
		{Keys: []string{"k", "up"}, Action: ViewUp, Context: CtxViewer, Help: "cursor up"},
		{Keys: []string{"ctrl+d"}, Action: ViewHalfDown, Context: CtxViewer, Help: "half page down"},
		{Keys: []string{"ctrl+u"}, Action: ViewHalfUp, Context: CtxViewer, Help: "half page up"},
		{Keys: []string{"pgdown", "space"}, Action: ViewPgDown, Context: CtxViewer, Help: "page down"},
		{Keys: []string{"pgup"}, Action: ViewPgUp, Context: CtxViewer, Help: "page up"},
		{Keys: []string{"g", "home"}, Action: ViewTop, Context: CtxViewer, Help: "top of file"},
		{Keys: []string{"G", "end"}, Action: ViewBottom, Context: CtxViewer, Help: "bottom of file"},
		{Keys: []string{"V"}, Action: ViewSelect, Context: CtxViewer, Help: "start / end line selection"},
		{Keys: []string{"gd"}, Action: keymap.GoToDef, Context: CtxViewer, Help: "open the definition of the word on the line (or alt+click, ctrl+click a word)"},
		{Keys: []string{"esc"}, Action: ViewBack, Context: CtxViewer, Help: "clear selection, then back to where you jumped from, then close"},
	} {
		m.Register(b)
	}
	m.SetTitle(CtxPicker, "File finder and search")
	m.SetTitle(CtxPickerList, "Results (after tab)")
	m.SetTitle(CtxSearch, "Search options")
	m.SetTitle(CtxViewer, "File viewer")
}

// route returns the action key k means for a panel in context ctx, or "".
func (hb *hub) route(ctx keymap.Context, k string) keymap.Action {
	a, _ := hb.keys.Lookup(ctx, k)
	return a
}

// global runs the chords that work from every nav panel, switching to the
// finder or the search. It reports whether act was one of them.
func (hb *hub) global(act keymap.Action, h app.Host) (tea.Cmd, bool) {
	switch act {
	case ActFinder:
		return hb.openFinder(h), true
	case ActSearch:
		return hb.openSearch(h), true
	}
	return nil, false
}

func (hb *hub) openFinder(h app.Host) tea.Cmd {
	cmd := hb.finder.reset()
	h.OpenPanel(finderID)
	return cmd
}

func (hb *hub) openSearch(h app.Host) tea.Cmd {
	hb.search.reset()
	h.OpenPanel(searchID)
	return nil
}

// locate is the file and line the reviewer is looking at.
func (hb *hub) locate(h app.Host) (string, int, bool) {
	if l, ok := h.(app.Locator); ok {
		return l.Location()
	}
	if c, ok := h.Current(); ok {
		return c.Path, 1, true
	}
	return "", 0, false
}

func (hb *hub) openCurrent(h app.Host) tea.Cmd {
	path, line, ok := hb.locate(h)
	if !ok {
		return app.Notify("no file to open")
	}
	cmd := hb.viewer.open(path, line, "")
	h.OpenPanel(viewerID)
	return cmd
}

func (hb *hub) editCurrent(h app.Host) tea.Cmd {
	path, line, ok := hb.locate(h)
	if !ok {
		return app.Notify("no file to edit")
	}
	cmd, msg := hb.edit(path, line)
	if msg != "" {
		return app.Notify(msg)
	}
	return cmd
}

// edit hands the terminal to the editor on path at line. When the editor
// cannot run it returns a message for the footer instead of a command. The
// workspace root is asked for on every use: it changes when the app switches
// between the local workspace and a pull request.
func (hb *hub) edit(path string, line int) (tea.Cmd, string) {
	root := ""
	if hb.eng != nil {
		ctx, cancel := context.WithTimeout(hb.ctx, 2*time.Second)
		if meta, err := hb.eng.Meta(ctx); err == nil {
			root = meta.Root
		}
		cancel()
	}
	return hb.ed.run(root, path, line)
}

// withTimeout bounds one engine call.
func (hb *hub) withTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(hb.ctx, d)
}
