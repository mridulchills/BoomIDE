package gitactions

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
)

// push publishes the branch. The engine never forces a push outside a PR
// review session, and the terminal UI cannot start one, so neither can this.
func (f *feature) push(h app.Host) tea.Cmd {
	return f.network(h, "Pushing…", "Pushed", "Push failed: ", func(ctx context.Context) (string, error) {
		return "", f.git.Push(ctx)
	})
}

// pull fast-forwards the branch onto its upstream; it never merges.
func (f *feature) pull(h app.Host) tea.Cmd {
	return f.network(h, "Pulling…", "Pulled", "Pull failed: ", f.git.Pull)
}

// fetch updates the remote the graph's base lives on, so the base lane moves.
// The reviewer asks for it with a key; nothing fetches in the background.
func (f *feature) fetch(h app.Host) tea.Cmd {
	return f.network(h, "Fetching…", "Fetched", "Fetch failed: ", f.git.Fetch)
}

// network runs a push, pull or fetch: one at a time, with a progress notice while it
// runs and the engine's own error text if it fails.
func (f *feature) network(h app.Host, busy, done, failed string, call func(ctx context.Context) (string, error)) tea.Cmd {
	if f.syncing {
		notify(h, app.NoticeInfo, "Another push or pull is still running")
		return nil
	}
	f.syncing = true
	notify(h, app.NoticeBusy, busy)
	return async(networkTimeout, func(ctx context.Context) func(app.Host) tea.Cmd {
		msg, err := call(ctx)
		return func(h app.Host) tea.Cmd {
			f.syncing = false
			if err != nil {
				notify(h, app.NoticeError, failed+err.Error())
			} else if msg != "" {
				notify(h, app.NoticeInfo, done+": "+msg)
			} else {
				notify(h, app.NoticeInfo, done)
			}
			return reload(h)
		}
	})
}
