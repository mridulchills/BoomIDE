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
)

// messages
type (
	metaMsg       engine.Meta
	snapMsg       engine.Snapshot // from Changes
	streamMsg     engine.Snapshot // from the change stream
	subscribedMsg <-chan engine.Snapshot
	streamEndMsg  struct{}
	errMsg        struct{ err error }
	subErrMsg     struct{ err error } // the change stream could not start
	pollMsg       struct{}
	diffMsg       struct {
		key engine.Key
		fd  engine.FileDiff
		err error
	}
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

	focus   keymap.Context
	cursor  int // item index of the open file, -1 for none
	fScroll int
	curKey  *engine.Key // the file whose diff is wanted
	cur     *loaded     // its diff, once loaded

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
	stream <-chan engine.Snapshot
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
	help := &helpPanel{keys: m.keys}
	m.panels[help.ID()] = help
	for _, p := range cfg.Panels {
		m.panels[p.ID()] = p
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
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

func waitSnapshot(ch <-chan engine.Snapshot) tea.Cmd {
	return func() tea.Msg {
		s, ok := <-ch
		if !ok {
			return streamEndMsg{}
		}
		return streamMsg(s)
	}
}

func (m *Model) loadDiff(k engine.Key) tea.Cmd {
	return func() tea.Msg {
		fd, err := m.cfg.Engine.Diff(m.ctx, k.Path, k.Group)
		return diffMsg{k, fd, err}
	}
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.lay = computeLayout(m.w, m.h)
		m.syncMode()
		m.clampAll()
		return m, nil
	case metaMsg:
		m.meta = engine.Meta(msg)
		return m, nil
	case errMsg:
		m.err = msg.err.Error()
		return m, nil
	case subErrMsg:
		// No live updates: say so, and fall back to a one-off read so the
		// reviewer still sees the current changes.
		m.err = msg.err.Error()
		return m, m.loadChanges()
	case subscribedMsg:
		m.stream = msg
		return m, waitSnapshot(msg)
	case streamEndMsg:
		return m, nil
	case snapMsg:
		return m, tea.Batch(m.applySnapshot(engine.Snapshot(msg)), m.refreshMeta())
	case streamMsg:
		m.err = ""
		return m, tea.Batch(m.applySnapshot(engine.Snapshot(msg)), m.refreshMeta(), waitSnapshot(m.stream))
	case diffMsg:
		m.applyDiff(msg)
		return m, nil
	case pollMsg:
		var cmd tea.Cmd
		if m.curKey != nil {
			cmd = m.loadDiff(*m.curKey)
		}
		if m.cfg.PollInterval > 0 {
			return m, tea.Batch(cmd, m.tick())
		}
		return m, cmd
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.MouseClickMsg:
		return m, m.click(msg.Mouse())
	case tea.MouseMotionMsg:
		m.drag(msg.Mouse())
		return m, nil
	case tea.MouseReleaseMsg:
		m.release()
		return m, nil
	case tea.MouseWheelMsg:
		m.wheel(msg.Mouse())
		return m, nil
	}
	if m.panel != nil {
		return m, m.panel.Update(msg, m)
	}
	return m, nil
}

var _ tea.Model = (*Model)(nil)
