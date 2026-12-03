package nav

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/engine"
	"px0/internal/tui/theme"
)

func benchHarness(b *testing.B) *harness {
	b.Helper()
	files := map[string][]string{"big.go": sourceFile(100000)}
	for i := 0; i < 500; i++ {
		files[fmt.Sprintf("pkg%d/file%d.go", i%20, i)] = []string{"package x", "func Handler() {}"}
	}
	return newHarness(b, files)
}

func BenchmarkFinderView(b *testing.B) {
	h := benchHarness(b)
	h.finder.res = make([]engine.FindResult, 100)
	for i := range h.finder.res {
		h.finder.res[i] = engine.FindResult{Path: fmt.Sprintf("internal/pkg%d/handler_%d.go", i, i), Pos: []int{9, 10, 11}}
	}
	th := theme.Mocha()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.finder.View(80, 30, th)
	}
}

func BenchmarkSearchView(b *testing.B) {
	h := benchHarness(b)
	s := h.search
	for f := 0; f < 40; f++ {
		fh := engine.FileHits{Path: fmt.Sprintf("pkg/file%d.go", f)}
		for i := 0; i < 5; i++ {
			fh.Hits = append(fh.Hits, engine.Hit{Line: i*10 + 1, Pre: "func ", Mid: "Handler", Post: "(w http.ResponseWriter) {"})
		}
		s.resp.Files = append(s.resp.Files, fh)
	}
	for fi, f := range s.resp.Files {
		s.rows = append(s.rows, srow{fi, -1})
		for hi := range f.Hits {
			s.rows = append(s.rows, srow{fi, hi})
		}
	}
	s.state = searchDone
	th := theme.Mocha()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.View(80, 30, th)
	}
}

// BenchmarkViewerView draws a frame of a 100,000-line file: the cost is the
// viewport's, not the file's.
func BenchmarkViewerView(b *testing.B) {
	h := benchHarness(b)
	cmd := h.viewer.open("big.go", 50000, "")
	h.viewer.Update(cmd().(chunkMsg), h.m)
	th := theme.Mocha()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.viewer.View(120, 50, th)
	}
}

func BenchmarkViewerScroll(b *testing.B) {
	h := benchHarness(b)
	cmd := h.viewer.open("big.go", 1, "")
	h.viewer.Update(cmd().(chunkMsg), h.m)
	down := tea.KeyPressMsg{Code: 'j', Text: "j"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.viewer.key(down, h.m)
		if h.viewer.cur > 900 {
			h.viewer.moveTo(0)
		}
	}
}

func BenchmarkInputEdit(b *testing.B) {
	var in input
	k := tea.KeyPressMsg{Code: 'a', Text: "a"}
	for i := 0; i < b.N; i++ {
		in.edit(k)
		if len(in.text) > 200 {
			in.Set("")
		}
	}
}
