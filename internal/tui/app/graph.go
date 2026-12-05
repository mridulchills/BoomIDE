package app

import (
	"errors"
	"reflect"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/branchgraph"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
)

// defaultRefresh is how often the branch graph and a refreshable file view
// (the B view) are re-read, since the engine's change stream does not report
// every move of HEAD, the branch, its base or its upstream.
const defaultRefresh = 2 * time.Second

type (
	graphMsg struct {
		g   engine.Graph
		err error
	}
	viewMsg struct {
		from *FileView
		to   FileView
		err  error
	}
	refreshTickMsg struct{}
)

// graphState is the branch graph panel's state.
type graphState struct {
	graph    engine.Graph
	gLines   []branchgraph.Line
	gLoaded  bool   // a read has succeeded
	gFailed  string // the last read's error, shown while nothing has loaded
	gCursor  int    // commit index, -1 for none
	gTouched bool   // the reviewer moved the cursor; until then it follows the newest commit
	gScroll  int
	gBusy    bool // a read is in flight
	gDirty   bool // a change arrived while a read was in flight: read again
	viewBusy bool // a file view refresh is in flight
}

// graphOn reports whether the branch graph panel exists and is shown.
func (m *Model) graphOn() bool { return m.lay.hasGraph() }

// graphWanted reports whether a graph source is configured and the reviewer
// has not hidden the panel.
func (m *Model) graphWanted() bool { return m.cfg.Graph != nil && !m.sz.graphHidden }

// kickGraph reads the graph unless a read is already running; then it asks for
// another read when that one ends, so a change that lands mid-read is never
// lost.
func (m *Model) kickGraph() tea.Cmd {
	if m.cfg.Graph == nil {
		return nil
	}
	if m.gBusy {
		m.gDirty = true
		return nil
	}
	m.gBusy = true
	src := m.cfg.Graph
	return func() tea.Msg {
		g, err := src.Graph(m.ctx)
		return graphMsg{g, err}
	}
}

// pollGraph reads the graph when the panel is on screen. A hidden panel is
// not read: showing it with ctrl+g reads it, and otherwise the next refresh
// tick does.
func (m *Model) pollGraph() tea.Cmd {
	if !m.graphOn() {
		return nil
	}
	return m.kickGraph()
}

// applyGraph installs a read graph. Nothing is disturbed when it equals the
// one shown; otherwise the cursor stays on the same commit when it still
// exists, and follows the newest commit while the reviewer has not moved it.
func (m *Model) applyGraph(msg graphMsg) tea.Cmd {
	m.gBusy = false
	var again tea.Cmd
	if m.gDirty {
		m.gDirty = false
		again = m.kickGraph()
	}
	if msg.err != nil {
		m.gFailed = msg.err.Error()
		if errors.Is(msg.err, engine.ErrNoGraph) && m.gLoaded {
			// The engine changed under the panel (a pull request opened): its
			// graph is not the one shown.
			m.graph, m.gLoaded, m.gLines, m.gCursor, m.gScroll = engine.Graph{}, false, nil, -1, 0
		}
		return again
	}
	m.gFailed = ""
	if m.gLoaded && reflect.DeepEqual(m.graph, msg.g) {
		return again
	}
	var keep string
	if m.gCursor >= 0 && m.gCursor < len(m.graph.Commits) {
		keep = m.graph.Commits[m.gCursor].Hash
	}
	old := m.gCursor
	m.graph, m.gLoaded = msg.g, true
	m.gLines = branchgraph.Lines(m.graph)
	switch i := branchgraph.IndexOf(m.graph, keep); {
	case !m.gTouched || len(m.graph.Commits) == 0:
		m.gCursor = min(0, len(m.graph.Commits)-1)
	case i >= 0:
		m.gCursor = i
	default:
		m.gCursor = min(max(old, 0), len(m.graph.Commits)-1)
	}
	m.ensureGraph()
	return again
}

// ensureGraph keeps the graph cursor in view and the scroll in range.
func (m *Model) ensureGraph() {
	m.gScroll = branchgraph.EnsureVisible(m.gLines, m.gScroll, m.gCursor, m.lay.graphRows())
}

// moveGraph moves the graph cursor by delta commits.
func (m *Model) moveGraph(delta int) {
	m.gCursor = branchgraph.Move(m.graph, m.gCursor, delta)
	m.gTouched = true
	m.ensureGraph()
}

// openGraphCommit opens the commit under the graph cursor, through the hook
// the git feature installed.
func (m *Model) openGraphCommit() tea.Cmd {
	if m.cfg.OpenCommit == nil || m.gCursor < 0 || m.gCursor >= len(m.graph.Commits) {
		return nil
	}
	return m.cfg.OpenCommit(m, m.graph.Commits[m.gCursor].Commit())
}

// graphClick handles a click on screen row y of the graph.
func (m *Model) graphClick(y int) tea.Cmd {
	m.focus = keymap.Graph
	i, ok := branchgraph.Locate(m.gLines, m.gScroll, y-m.lay.graphTop-1)
	if !ok {
		return nil
	}
	m.gCursor, m.gTouched = i, true
	m.ensureGraph()
	return m.openGraphCommit()
}

// setGraphHeight sizes the graph panel so its title sits on screen row y.
func (m *Model) setGraphHeight(y int) {
	m.sz.graphH = max(m.lay.bodyTop+m.lay.bodyH-y, 1)
	m.relayout()
}

// toggleGraph hides or shows the graph panel.
func (m *Model) toggleGraph() tea.Cmd {
	m.sz.graphHidden = !m.sz.graphHidden
	m.relayout()
	return m.pollGraph()
}

// refreshView re-reads the open file view (the B view) when it knows how.
func (m *Model) refreshView() tea.Cmd {
	fv := m.fv
	if fv == nil || fv.Refresh == nil || m.viewBusy {
		return nil
	}
	m.viewBusy = true
	return func() tea.Msg {
		nv, err := fv.Refresh(m.ctx)
		return viewMsg{fv, nv, err}
	}
}

// applyView installs a refreshed file view if it is still the one open and
// differs from it, keeping the open file selected while it is listed.
func (m *Model) applyView(msg viewMsg) tea.Cmd {
	m.viewBusy = false
	if m.fv != msg.from || msg.err != nil {
		return nil
	}
	old := m.fv
	nv := msg.to
	if nv.Refresh == nil {
		nv.Refresh = old.Refresh
	}
	if nv.Rev == old.Rev && nv.Title == old.Title && reflect.DeepEqual(nv.Files, old.Files) {
		return nil
	}
	m.fv = &nv
	return m.applySnapshot(m.snap)
}

// refreshTick is the timer that re-reads whatever shows git state.
func (m *Model) refreshTick() tea.Cmd {
	return tea.Tick(m.cfg.RefreshInterval, func(time.Time) tea.Msg { return refreshTickMsg{} })
}

// RefreshNow implements Workbench.
func (m *Model) RefreshNow() tea.Cmd {
	return tea.Batch(m.pollGraph(), m.refreshView())
}
