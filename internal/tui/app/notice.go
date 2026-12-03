package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// noticeTTL is how long a notice stays in the footer.
var noticeTTL = 4 * time.Second

// NoticeMsg asks the app to show Text in the footer for a few seconds. Panels
// and actions return Notify or NotifyError instead of drawing their own
// status line, so every feature reports back in the same place. Reload also
// re-reads the workspace description and the open file's diff, for features
// that change what they show.
type NoticeMsg struct {
	Text   string
	Err    bool // draw as an error
	Reload bool
}

// noticeClearMsg removes the notice numbered seq, unless a newer one replaced it.
type noticeClearMsg struct{ seq int }

// Notify returns a command that shows text in the footer.
func Notify(text string) tea.Cmd {
	return func() tea.Msg { return NoticeMsg{Text: text} }
}

// NotifyError returns a command that shows text in the footer as an error.
func NotifyError(text string) tea.Cmd {
	return func() tea.Msg { return NoticeMsg{Text: text, Err: true} }
}

// showNotice installs n and schedules its removal.
func (m *Model) showNotice(n NoticeMsg) tea.Cmd {
	kind := NoticeInfo
	if n.Err {
		kind = NoticeError
	}
	m.Notify(kind, n.Text)
	seq := m.noticeSeq
	return tea.Tick(noticeTTL, func(time.Time) tea.Msg { return noticeClearMsg{seq} })
}

// clearNotice removes the notice numbered seq if it is still showing.
func (m *Model) clearNotice(seq int) {
	if seq == m.noticeSeq {
		m.notice = notice{}
	}
}
