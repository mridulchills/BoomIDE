// Package app is the terminal UI: a Bubble Tea model that shows the changed
// files and a diff for the selected one, wired to an engine.Client.
//
// All behavior hangs off three small seams: the engine.Client it reads from,
// the keymap.Map that says what keys mean, and the Host/Panel/ActionFunc
// extension points in extend.go.
package app

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/diffmodel"
	"px0/internal/tui/engine"
	"px0/internal/tui/filelist"
	"px0/internal/tui/keymap"
	"px0/internal/tui/selection"
	"px0/internal/tui/theme"
)

const (
	defaultPoll = 1500 * time.Millisecond
	wheelStep   = 3
	hStep       = 8 // cells per h / l press
	wheelHStep  = 4 // cells per sideways wheel notch
)

// messages
type (
	metaMsg       engine.Meta
	snapMsg       engine.Snapshot // from Changes
	streamMsg     engine.Update   // from the change stream
	subscribedMsg <-chan engine.Update
	streamEndMsg  struct{}
	errMsg        struct{ err error }
	subErrMsg     struct{ err error } // the change stream could not start
	pollMsg       struct{}
	diffMsg       struct {
		key engine.Key
		seq int
		fd  engine.FileDiff
		err error
	}
)

// divider names a pane edge the mouse is dragging.
type divider int

const (
	noDivider    divider = iota
	listDivider          // between the file list and the diff
	colDivider           // between the old and new columns
	graphDivider         // between the file list and the branch graph
)

// loaded is a file's diff prepared for display.
type loaded struct {
	key   engine.Key
	raw   engine.FileDiff
	model *diffmodel.Model
	err   error
	add   int
	del   int
}

// Model is the Bubble Tea model. It implements Host.
type Model struct {
	cfg     Config
	keys    *keymap.Map
	th      theme.Theme
	sink    selection.Sink
	actions map[keymap.Action]ActionFunc
	panels  map[string]Panel

	ctx    context.Context
	cancel context.CancelFunc

	w, h int
	lay  layout

	meta  engine.Meta
	snap  engine.Snapshot
	items []filelist.Item
	err   string

	sz       sizes // pane widths the reviewer chose
	divDrag  divider
	listLong int // width of the longest file row, for sideways scrolling
	fHScroll int // cells the file names are scrolled sideways
	dHScroll int // cells the diff text is scrolled sideways

	focus   keymap.Context
	cursor  int // item index of the open file, -1 for none
	fScroll int
	curKey  *engine.Key // the file whose diff is wanted
	cur     *loaded     // its diff, once loaded
	diffSeq int         // numbers diff requests in the order they were made
	diffAns int         // the newest request answered; below diffSeq one is in flight

	unified *bool // the reviewer's choice from v; nil lets the pane width decide
	effUni  bool  // the mode currently drawn
	dScroll int
	dCursor int
	dSide   selection.Side

	selActive bool
	selAnchor int
	selHead   int
	selection selection.Selection
	dragging  bool
	dragMoved bool

	panel  Panel
	stream <-chan engine.Update

	fv        *FileView // when set, the file list shows this instead of the working-tree changes
	notice    notice    // the footer message, empty when none
	noticeSeq int

	navState
	graphState
	defState
}

// New builds the model for cfg.
func New(cfg Config) *Model {
	m := &Model{cfg: cfg, keys: cfg.Keys, th: theme.Mocha(), sink: cfg.Sink, cursor: -1, focus: keymap.Files,
		actions: cfg.Actions, panels: map[string]Panel{}}
	if m.keys == nil {
		m.keys = keymap.Default()
	}
	if cfg.Theme != nil {
		m.th = *cfg.Theme
	}
	if m.sink == nil {
		m.sink = selection.Noop{}
	}
	if m.cfg.PollInterval == 0 {
		m.cfg.PollInterval = defaultPoll
	}
	help := &helpPanel{keys: m.keys, defs: cfg.GoToDef != nil}
	m.panels[help.ID()] = help
	for _, p := range cfg.Panels {
		m.panels[p.ID()] = p
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	if m.cfg.RefreshInterval == 0 {
		m.cfg.RefreshInterval = defaultRefresh
	}
	m.gCursor = -1
	m.lay = computeLayout(0, 0)
	return m
}

// Close stops the model's background work.
func (m *Model) Close() { m.cancel() }

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.loadMeta(), m.subscribe()}
	if m.cfg.PollInterval > 0 {
		cmds = append(cmds, m.tick())
	}
	if m.cfg.Graph != nil {
		cmds = append(cmds, m.kickGraph())
	}
	if m.cfg.RefreshInterval > 0 && m.cfg.Graph != nil {
		cmds = append(cmds, m.refreshTick())
	}
	return tea.Batch(cmds...)
}

func (m *Model) tick() tea.Cmd {
	return tea.Tick(m.cfg.PollInterval, func(time.Time) tea.Msg { return pollMsg{} })
}

func (m *Model) loadMeta() tea.Cmd {
	return func() tea.Msg {
		meta, err := m.cfg.Engine.Meta(m.ctx)
		if err != nil {
			return errMsg{err}
		}
		return metaMsg(meta)
	}
}

// refreshMeta re-reads the workspace description while the engine is still
// scanning, so the "Scanning" notice clears once it is ready.
func (m *Model) refreshMeta() tea.Cmd {
	if m.meta.Ready {
		return nil
	}
	return m.loadMeta()
}

func (m *Model) loadChanges() tea.Cmd {
	return func() tea.Msg {
		s, err := m.cfg.Engine.Changes(m.ctx)
		if err != nil {
			return errMsg{err}
		}
		return snapMsg(s)
	}
}

func (m *Model) subscribe() tea.Cmd {
	return func() tea.Msg {
		ch, err := m.cfg.Engine.Subscribe(m.ctx)
		if err != nil {
			return subErrMsg{err}
		}
		return subscribedMsg(ch)
	}
}

func waitSnapshot(ch <-chan engine.Update) tea.Cmd {
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return streamEndMsg{}
		}
		return streamMsg(u)
	}
}

// loadDiff asks for k's diff, numbering the request so applyDiff can drop
// answers that arrive out of order.
func (m *Model) loadDiff(k engine.Key) tea.Cmd {
	m.diffSeq++
	seq := m.diffSeq
	fv := m.fv
	return func() tea.Msg {
		var fd engine.FileDiff
		var err error
		if fv != nil {
			fd, err = fv.Diff(m.ctx, k.Path)
		} else {
			fd, err = m.cfg.Engine.Diff(m.ctx, k.Path, k.Group)
		}
		return diffMsg{k, seq, fd, err}
	}
}

// Update implements tea.Model. Key presses go to the open panel, if any;
// every other message is handled by the app and then passed to the panel.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		return m, m.key(k)
	}
	cmd := m.update(msg)
	if m.panel != nil && m.panelWants(msg) {
		cmd = tea.Batch(cmd, m.panel.Update(msg, m))
	}
	return m, cmd
}

// panelWants reports whether the open panel should see msg. A panel in the
// diff pane sees the mouse only over its pane (and any button-held motion and
// the release, so a drag that started there ends there); the file list and
// the branch graph around it are the app's.
func (m *Model) panelWants(msg tea.Msg) bool {
	if !m.paneOpen() {
		return true
	}
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		return m.inPane(msg.X, msg.Y)
	case tea.MouseWheelMsg:
		return m.inPane(msg.X, msg.Y)
	}
	return true
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.relayout()
	case metaMsg:
		m.meta = engine.Meta(msg)
	case errMsg:
		m.err = msg.err.Error()
	case subErrMsg:
		// No live updates: say so, and fall back to a one-off read so the
		// reviewer still sees the current changes.
		m.err = msg.err.Error()
		return m.loadChanges()
	case subscribedMsg:
		m.stream = msg
		return waitSnapshot(msg)
	case snapMsg:
		return tea.Batch(m.applySnapshot(engine.Snapshot(msg)), m.refreshMeta(), m.pollGraph())
	case streamMsg:
		if msg.Err != nil {
			m.err = msg.Err.Error()
			return waitSnapshot(m.stream)
		}
		m.err = ""
		return tea.Batch(m.applySnapshot(msg.Snapshot), m.refreshMeta(), m.pollGraph(), waitSnapshot(m.stream))
	case graphMsg:
		return m.applyGraph(msg)
	case viewMsg:
		return m.applyView(msg)
	case refreshTickMsg:
		return tea.Batch(m.pollGraph(), m.refreshView(), m.refreshTick())
	case diffMsg:
		m.applyDiff(msg)
	case NoticeMsg:
		cmd := m.showNotice(msg)
		if msg.Reload {
			cmd = tea.Batch(cmd, m.loadMeta())
			if m.curKey != nil {
				cmd = tea.Batch(cmd, m.loadDiff(*m.curKey))
			}
		}
		return cmd
	case noticeClearMsg:
		m.clearNotice(msg.seq)
	case RefreshMsg:
		if msg.Notice != "" {
			return tea.Batch(m.showNotice(NoticeMsg{Text: msg.Notice, Err: true}), m.loadChanges())
		}
		return m.loadChanges()
	case pollMsg:
		var cmd tea.Cmd
		if m.curKey != nil && m.diffAns == m.diffSeq {
			cmd = m.loadDiff(*m.curKey)
		}
		if m.cfg.PollInterval > 0 {
			return tea.Batch(cmd, m.tick())
		}
		return cmd
	case Callback:
		return msg(m)
	case tea.MouseClickMsg:
		return m.click(msg.Mouse())
	case tea.MouseMotionMsg:
		if ev := msg.Mouse(); ev.Button == tea.MouseNone {
			m.hoverMotion(ev)
		} else {
			m.drag(ev)
		}
	case tea.MouseReleaseMsg:
		m.release()
	case tea.MouseWheelMsg:
		m.wheel(msg.Mouse())
	}
	return nil
}

var _ tea.Model = (*Model)(nil)
