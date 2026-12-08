package nav

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
)

// Go to definition. The hub owns the lookup: it asks the engine's index
// (never a language server, never a new process), then opens the answer in
// the viewer, or in a short picker when several places declare the name. The
// places the reviewer jumped from are kept in a small back stack, so esc in
// the viewer walks back the way they came.

const (
	defTimeout = 10 * time.Second
	// backMax bounds the back stack; older entries are dropped.
	backMax = 64
)

const defsID = "defs"

// backEntry is a place to return to: a file and 1-based line, and the panel
// the viewer returns to when the stack is empty.
type backEntry struct {
	path   string
	line   int
	origin string
}

// lookup asks the engine where r.Word is defined and opens the answer.
// fromViewer says the request came from the file viewer, so the place it came
// from goes on the back stack; a request from the diff starts a new trail.
func (hb *hub) lookup(h app.Host, r app.DefRequest, fromViewer bool) tea.Cmd {
	def, ok := hb.nav.(engine.Definer)
	if !ok {
		return app.Notify("go to definition is not available with this engine")
	}
	hb.defSeq++
	seq := hb.defSeq
	if hb.defCancel != nil {
		hb.defCancel()
	}
	ctx, cancel := hb.withTimeout(defTimeout)
	hb.defCancel = cancel
	if wb, ok := h.(app.Workbench); ok {
		wb.Notify(app.NoticeBusy, "looking up "+r.Word)
	}
	q := engine.DefQuery{Path: r.Path, Word: r.Word, Qual: r.Qual, Line: r.Line}
	return func() tea.Msg {
		defer cancel()
		resp, err := def.Definition(ctx, q)
		return app.Callback(func(h app.Host) tea.Cmd {
			return hb.answer(h, seq, r, fromViewer, resp, err)
		})
	}
}

// answer applies a finished lookup on the app's goroutine.
func (hb *hub) answer(h app.Host, seq int, r app.DefRequest, fromViewer bool, resp engine.DefResponse, err error) tea.Cmd {
	if seq != hb.defSeq {
		return nil // a newer lookup replaced this one
	}
	if wb, ok := h.(app.Workbench); ok {
		wb.Notify(app.NoticeInfo, "") // the "looking up" notice is done
	}
	hb.viewer.lookupDone()
	switch {
	case err != nil:
		return app.NotifyError("go to definition: " + err.Error())
	case resp.External != "":
		return app.Notify(fmt.Sprintf("%s is in %s, outside the workspace", r.Word, resp.External))
	case len(resp.Defs) == 0:
		return app.Notify("no definition found for " + r.Word)
	case len(resp.Defs) == 1:
		return hb.jump(h, fromViewer, resp.Defs[0])
	}
	hb.picker.show(r.Word, resp.Defs, fromViewer)
	h.OpenPanel(defsID)
	return nil
}

// jump opens d in the viewer at its line. A jump from the viewer may move
// within the file it shows; any other jump reads the file afresh, since what
// the viewer kept from an earlier visit may be out of date.
func (hb *hub) jump(h app.Host, fromViewer bool, d engine.Definition) tea.Cmd {
	v := hb.viewer
	var cmd tea.Cmd
	if fromViewer {
		if v.path != "" {
			hb.pushBack(backEntry{v.path, v.cur + 1, v.origin})
		}
		cmd = v.openKeep(d.Path, d.Line, v.origin)
	} else {
		cmd = v.open(d.Path, d.Line, "")
	}
	h.OpenPanel(viewerID)
	return cmd
}

// pushBack records a place to return to, dropping the oldest past backMax.
func (hb *hub) pushBack(e backEntry) {
	if n := len(hb.back); n > 0 && hb.back[n-1] == e {
		return // jumping again from the same place adds nothing
	}
	hb.back = append(hb.back, e)
	if len(hb.back) > backMax {
		hb.back = append(hb.back[:0:0], hb.back[len(hb.back)-backMax:]...)
	}
}

// popBack removes and returns the most recent place to return to.
func (hb *hub) popBack() (backEntry, bool) {
	n := len(hb.back)
	if n == 0 {
		return backEntry{}, false
	}
	e := hb.back[n-1]
	hb.back = hb.back[:n-1]
	return e, true
}
