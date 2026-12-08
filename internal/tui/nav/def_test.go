package nav

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/engine"
)

// defFiles is a small workspace for go to definition: a file that calls into
// other packages, and the places those calls land.
func defFiles() map[string][]string {
	trace := make([]string, 30)
	for i := range trace {
		trace[i] = fmt.Sprintf("// line %d of trace.go", i+1)
	}
	trace[11] = "func Start(ctx Context) Span {"
	other := make([]string, 20)
	for i := range other {
		other[i] = fmt.Sprintf("// line %d of other.go", i+1)
	}
	other[4] = "func helper(a, b int) int {"
	return map[string][]string{
		"src/main.go": {
			"package main",                        // 1
			"",                                    // 2
			`import "example.com/tracing"`,        // 3
			"",                                    // 4
			"func run(ctx Context) {",             // 5
			"\tspan := tracing.Start(ctx)",        // 6
			"\t// call Start later",               // 7
			"\tname := \"Start\"",                 // 8
			"\treturn helper(span, name)",         // 9
			"\tfmt.Println(span)",                 // 10
			"\tvalue := lookup(x).Field",          // 11
			"\tnothing()",                         // 12
			"}",                                   // 13
			"",                                    // 14
			"func lookup(x int) int { return x }", // 15
		},
		"pkg/tracing/trace.go": trace,
		"src/other.go":         other,
		"src/helper.go":        {"package main", "", "func helper() {}"},
	}
}

func defDefs() map[string]engine.DefResponse {
	return map[string]engine.DefResponse{
		"tracing.Start": {Defs: []engine.Definition{{Path: "pkg/tracing/trace.go", Line: 12, Text: "func Start(ctx Context) Span {"}}},
		"helper": {Defs: []engine.Definition{
			{Path: "src/other.go", Line: 5, Text: "func helper(a, b int) int {"},
			{Path: "src/helper.go", Line: 3, Text: "func helper() {}"},
		}},
		"Println": {External: "fmt"},
		"lookup":  {Defs: []engine.Definition{{Path: "src/main.go", Line: 15, Text: "func lookup(x int) int { return x }"}}},
	}
}

func defHarness(t testing.TB) *harness {
	t.Helper()
	h := newHarness(t, defFiles())
	h.files.Defs = defDefs()
	h.start(140, 40)
	return h
}

// at is the screen cell of the n-th rune of the first screen row containing
// substr, as mouse coordinates.
func (h *harness) at(substr string, n int) (x, y int) {
	h.t.Helper()
	for y, row := range strings.Split(h.screen(), "\n") {
		if i := strings.Index(row, substr); i >= 0 {
			return len([]rune(row[:i])) + n, y
		}
	}
	h.t.Fatalf("screen lacks %q:\n%s", substr, h.screen())
	return 0, 0
}

func (h *harness) click(x, y int, mod tea.KeyMod) {
	h.mouse(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: mod})
	h.mouse(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: mod})
}

func (h *harness) hover(x, y int, mod tea.KeyMod) {
	h.mouse(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseNone, Mod: mod})
}

// underlined returns the text the screen draws with an underline, one string
// per run.
func (h *harness) underlined() []string {
	return underlinedRuns(h.m.View().Content)
}

var sgr = regexp.MustCompile("\x1b\\[([0-9;:]*)m")

// underlinedRuns walks SGR sequences and collects the text drawn while the
// underline attribute is on.
func underlinedRuns(s string) []string {
	var out []string
	on := false
	pos := 0
	cur := strings.Builder{}
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, loc := range sgr.FindAllStringSubmatchIndex(s, -1) {
		if on {
			cur.WriteString(ansi.Strip(s[pos:loc[0]]))
		}
		pos = loc[1]
		ps := strings.Split(s[loc[2]:loc[3]], ";")
		for i := 0; i < len(ps); i++ {
			switch ps[i] {
			case "", "0":
				if on {
					flush()
				}
				on = false
			case "4":
				on = true
			case "24":
				if on {
					flush()
				}
				on = false
			case "38", "48":
				if i+1 < len(ps) && ps[i+1] == "2" {
					i += 4
				} else {
					i += 2
				}
			}
		}
	}
	if on {
		cur.WriteString(ansi.Strip(s[pos:]))
	}
	flush()
	return out
}

func TestViewerAltClickOpensDefinitionAndEscGoesBack(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	h.must("tracing.Start(ctx)")
	x, y := h.at("tracing.Start(ctx)", 9) // on "Start"
	h.click(x, y, tea.ModAlt)
	h.waitFor("pkg/tracing/trace.go")
	h.waitFor("Ln 12/30")
	if got := h.files.DefCalls(); len(got) != 1 || got[0] != (engine.DefQuery{Path: "src/main.go", Word: "Start", Qual: "tracing", Line: 6}) {
		t.Fatalf("queries = %+v", got)
	}
	h.must("func Start(ctx Context) Span {")

	// esc returns to the line the click was on, not to the top of the file.
	h.press("esc")
	h.waitFor("src/main.go")
	h.must("Ln 6/15")
	// A second esc leaves the viewer for the main screen.
	h.press("esc")
	h.mustNot("Ln 6/15")
	h.must("@@ -40")
}

func TestViewerCtrlClickOpensDefinition(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("tracing.Start(ctx)", 10)
	h.click(x, y, tea.ModCtrl)
	h.waitFor("Ln 12/30")
}

func TestViewerPlainClickDoesNotJump(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, 0)
	h.click(x, y, tea.ModShift)
	h.must("Ln 6/15") // the cursor moved to the clicked line
	h.settle()
	if len(h.files.DefCalls()) != 0 {
		t.Fatalf("a plain click asked the engine: %+v", h.files.DefCalls())
	}
	h.must(" src/main.go")
}

func TestViewerClickOnNothingDoesNotLookUp(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("span := tracing.Start(ctx)", 0)
	for _, c := range []struct {
		name string
		x, y int
	}{
		{"leading tab", x - 1, y},
		{"space", x + 4, y},       // between span and :=
		{"keyword", 8, 5},         // "func" in `func run(ctx Context) {` is at x=gutter+0
		{"punctuation", x + 5, y}, // ":" of :=
		{"line number", 1, y},
		{"past the end", 100, y},
		{"comment", 0, 0},
		{"string", 0, 0},
	} {
		switch c.name {
		case "keyword":
			c.x, c.y = h.at("func run", 1)
		case "comment":
			c.x, c.y = h.at("// call Start later", 10)
		case "string":
			c.x, c.y = h.at(`"Start"`, 2)
		}
		h.click(c.x, c.y, tea.ModAlt)
		if got := h.files.DefCalls(); len(got) != 0 {
			t.Fatalf("%s: alt+click on nothing asked for %+v", c.name, got)
		}
	}
	h.must(" src/main.go") // still in the file
}

func TestViewerNoDefinitionAndExternalNotices(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("nothing()", 2)
	h.click(x, y, tea.ModAlt)
	h.waitFor("no definition found for nothing")

	x, y = h.at("fmt.Println(span)", 6)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Println is in fmt, outside the workspace")
	h.must(" src/main.go")
}

func TestViewerSeveralDefinitionsOpenAPicker(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("helper(span, name)", 2)
	h.click(x, y, tea.ModAlt)
	h.waitFor("2 definitions of helper")
	h.must("src/other.go:5")
	h.must("src/helper.go:3")
	h.must("func helper(a, b int) int {")

	// esc closes the picker and shows the viewer as it was.
	h.press("esc")
	h.mustNot("2 definitions of helper")
	h.must("Ln 9/15")

	// Choose the second candidate.
	h.click(x, y, tea.ModAlt)
	h.waitFor("2 definitions of helper")
	h.press("j", "enter")
	h.waitFor("src/helper.go")
	h.must("Ln 3/3")
	// esc walks back to where the click was.
	h.press("esc")
	h.waitFor("src/main.go")
	h.must("Ln 9/15")
}

func TestViewerPickerClickChoosesARow(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("helper(span, name)", 2)
	h.click(x, y, tea.ModAlt)
	h.waitFor("2 definitions of helper")
	px, py := h.at("src/helper.go:3", 3)
	h.click(px, py, 0)
	h.waitFor("Ln 3/3")
}

func TestBackStackWalksEveryJump(t *testing.T) {
	h := defHarness(t)
	h.files.Defs["trace"] = engine.DefResponse{Defs: []engine.Definition{{Path: "src/other.go", Line: 5, Text: "func helper(a, b int) int {"}}}
	h.files.Files["pkg/tracing/trace.go"][11] = "func Start(ctx Context) Span { trace() }"
	h.files.Defs["trace"] = engine.DefResponse{Defs: []engine.Definition{{Path: "src/other.go", Line: 5, Text: "x"}}}
	h.openViewer("src/main.go", 1)

	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, tea.ModAlt) // main.go:6 -> trace.go:12
	h.waitFor("Ln 12/30")
	x, y = h.at("trace() }", 1)
	h.click(x, y, tea.ModAlt) // trace.go:12 -> other.go:5
	h.waitFor("Ln 5/20")

	h.press("esc")
	h.waitFor("Ln 12/30")
	h.press("esc")
	h.waitFor("Ln 6/15")
	h.press("esc")
	h.mustNot("Ln 6/15")
	h.must("@@ -40")
}

func TestJumpWithinTheSameFileMovesTheCursor(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	calls := h.files.FileCallCount()
	x, y := h.at("lookup(x).Field", 1)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 15/15")
	after := h.files.FileCallCount()
	if after != calls {
		t.Errorf("jumping inside the open file read it again (%d -> %d file calls)", calls, after)
	}
	h.press("esc")
	h.must("Ln 11/15")
	if got := h.files.DefCalls()[0]; got.Qual != "" || got.Word != "lookup" {
		t.Errorf("query = %+v", got)
	}
}

func TestMethodCallQualifierIsSent(t *testing.T) {
	h := defHarness(t)
	h.files.Defs["span.End"] = engine.DefResponse{}
	h.files.Files["src/main.go"][11] = "\tspan.End()"
	h.openViewer("src/main.go", 1)
	x, y := h.at("span.End()", 6)
	h.click(x, y, tea.ModAlt)
	h.waitFor("no definition found for End")
	if got := h.files.DefCalls()[0]; got.Word != "End" || got.Qual != "span" {
		t.Errorf("query = %+v", got)
	}
	// A dot after a call has no name to send: the qualifier says "a value".
	h.files.Files["src/main.go"][11] = "\tf(x).End()"
	h.openViewer("src/main.go", 1)
	x, y = h.at("f(x).End()", 6)
	h.click(x, y, tea.ModAlt)
	h.waitFor("no definition found for End")
	if got := h.files.DefCalls()[1]; got.Qual != "_" {
		t.Errorf("query = %+v", got)
	}
}

func TestViewerGDOpensTheDefinitionOfTheLine(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 6)
	h.press("g", "d")
	h.waitFor("Ln 12/30")
	if got := h.files.DefCalls(); len(got) != 1 || got[0].Word != "Start" || got[0].Qual != "tracing" {
		t.Fatalf("queries = %+v", got)
	}
	h.press("esc")
	h.must("Ln 6/15") // gd did not leave the cursor at the top
}

func TestViewerGDUsesTheWordClickedOnThatLine(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("helper(span, name)", 10) // on "span", an argument
	h.files.Defs["span"] = engine.DefResponse{Defs: []engine.Definition{{Path: "src/other.go", Line: 2, Text: "span"}}}
	h.click(x, y, 0)
	h.press("g", "d")
	h.waitFor("Ln 2/20")
	if got := h.files.DefCalls(); len(got) != 1 || got[0].Word != "span" {
		t.Fatalf("queries = %+v", got)
	}
}

func TestViewerGAloneStillGoesToTheTop(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 9)
	h.press("g")
	h.must("Ln 1/15")
	h.press("j")
	h.must("Ln 2/15")
	h.press("d") // no longer right after g: nothing happens
	h.settle()
	if len(h.files.DefCalls()) != 0 {
		t.Fatalf("a stray d asked the engine: %+v", h.files.DefCalls())
	}
}

func TestViewerGDOnALineWithNoName(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 2)
	h.press("g", "d")
	h.waitFor("no name on this line to look up")
	if len(h.files.DefCalls()) != 0 {
		t.Fatalf("queries = %+v", h.files.DefCalls())
	}
}

func TestHoverUnderlinesOnlyTheWordUnderThePointer(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("tracing.Start(ctx)", 9)

	// No modifier: nothing is underlined.
	h.hover(x, y, 0)
	if got := h.underlined(); len(got) != 0 {
		t.Fatalf("underlined without a modifier: %q", got)
	}
	// alt (or ctrl) held and the pointer moving: the word, not the line.
	h.hover(x, y, tea.ModAlt)
	if got := h.underlined(); len(got) != 1 || got[0] != "Start" {
		t.Fatalf("underlined = %q, want just Start", got)
	}
	h.hover(x-8, y, tea.ModCtrl) // on "tracing", the qualifier
	if got := h.underlined(); len(got) != 1 || got[0] != "tracing" {
		t.Fatalf("underlined = %q, want just tracing", got)
	}
	// Off a word, or the modifier let go: gone.
	h.hover(x-2, y, tea.ModAlt) // the dot
	if got := h.underlined(); len(got) != 0 {
		t.Fatalf("underlined on punctuation: %q", got)
	}
	h.hover(x, y, tea.ModAlt)
	h.hover(x+1, y, 0)
	if got := h.underlined(); len(got) != 0 {
		t.Fatalf("underline stayed after the modifier was released: %q", got)
	}
	// A keyword, a string and a comment are not underlined.
	for _, s := range []struct {
		text string
		n    int
	}{{"func run", 1}, {`"Start"`, 2}, {"// call Start later", 10}} {
		hx, hy := h.at(s.text, s.n)
		h.hover(hx, hy, tea.ModAlt)
		if got := h.underlined(); len(got) != 0 {
			t.Fatalf("underlined inside %q: %q", s.text, got)
		}
	}
	// Hovering never asks the engine for anything.
	h.settle()
	if len(h.files.DefCalls()) != 0 {
		t.Fatalf("hover asked the engine: %+v", h.files.DefCalls())
	}
}

func TestHoverRedrawsOnlyWhenTheWordChanges(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("tracing.Start(ctx)", 8)
	m := h.viewer
	if !m.Hover(tea.Mouse{X: x, Y: y, Mod: tea.ModAlt}, h.m) {
		t.Fatal("moving onto a word did not report a change")
	}
	if m.Hover(tea.Mouse{X: x + 2, Y: y, Mod: tea.ModAlt}, h.m) {
		t.Error("moving inside the same word reported a change")
	}
	if !m.Hover(tea.Mouse{X: x + 2, Y: y, Mod: 0}, h.m) {
		t.Error("letting go of the modifier did not report a change")
	}
	if m.Hover(tea.Mouse{X: x + 3, Y: y, Mod: 0}, h.m) {
		t.Error("moving with nothing underlined reported a change")
	}
}

func TestMouseModeFollowsTheScreen(t *testing.T) {
	h := defHarness(t)
	if got := h.m.View().MouseMode; got != tea.MouseModeAllMotion {
		t.Errorf("main screen with a diff: mode %v, want all motion (the diff has hover)", got)
	}
	h.press("cmd+p")
	h.waitFor("src/helper.go")
	if got := h.m.View().MouseMode; got != tea.MouseModeCellMotion {
		t.Errorf("finder: mode %v, want cell motion", got)
	}
	h.press("esc")
	h.openViewer("src/main.go", 1)
	if got := h.m.View().MouseMode; got != tea.MouseModeAllMotion {
		t.Errorf("viewer: mode %v, want all motion", got)
	}
	h.press("esc")
	h.press("cmd+shift+f")
	if got := h.m.View().MouseMode; got != tea.MouseModeCellMotion {
		t.Errorf("search: mode %v, want cell motion", got)
	}
}

func TestMouseModeIsCellMotionWithoutADiff(t *testing.T) {
	h := newHarness(t, defFiles())
	h.files.Defs = defDefs()
	h.eng.Push(engine.Snapshot{Git: true})
	h.start(140, 40)
	if got := h.m.View().MouseMode; got != tea.MouseModeCellMotion {
		t.Errorf("no diff on screen: mode %v, want cell motion", got)
	}
}

// diffWith is a diff of src/main.go whose rows carry code to click on.
func diffWith() engine.FileDiff {
	return engine.FileDiff{Path: "src/main.go", Hunks: []engine.Hunk{{OldStart: 5, NewStart: 5, Rows: []engine.Row{
		{Kind: engine.Context, OldLine: 5, NewLine: 5, Text: "func run(ctx Context) {"},
		{Kind: engine.Del, OldLine: 6, Text: "\tspan := tracing.Begin(ctx)"},
		{Kind: engine.Add, NewLine: 6, Text: "\tspan := tracing.Start(ctx)"},
		{Kind: engine.Context, OldLine: 7, NewLine: 7, Text: "\treturn helper(span, name)"},
	}}}}
}

func diffHarness(t testing.TB) *harness {
	t.Helper()
	h := newHarnessDiff(t, defFiles(), diffWith())
	h.files.Defs = defDefs()
	h.files.Defs["tracing.Begin"] = engine.DefResponse{Defs: []engine.Definition{{Path: "pkg/tracing/trace.go", Line: 3, Text: "func Begin() {"}}}
	h.start(140, 40)
	h.must("tracing.Start(ctx)")
	return h
}

func TestDiffAltClickSideBySideBothSides(t *testing.T) {
	h := diffHarness(t)
	// The right (new) column.
	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 12/30")
	h.must("pkg/tracing/trace.go")
	h.press("esc") // back to the diff, where it was
	h.must("@@ -5")
	h.mustNot("Ln 12/30")

	// The left (old) column: the old line's own word.
	x, y = h.at("tracing.Begin(ctx)", 9)
	h.click(x, y, tea.ModCtrl)
	h.waitFor("Ln 3/30")
	got := h.files.DefCalls()
	// The new side carries its line in the file; the deleted line has none on
	// disk, so the old side sends 0.
	if len(got) != 2 || got[0] != (engine.DefQuery{Path: "src/main.go", Word: "Start", Qual: "tracing", Line: 6}) ||
		got[1] != (engine.DefQuery{Path: "src/main.go", Word: "Begin", Qual: "tracing"}) {
		t.Fatalf("queries = %+v", got)
	}
}

func TestDiffAltClickUnified(t *testing.T) {
	h := diffHarness(t)
	h.press("v")
	h.must("tracing.Start(ctx)")
	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 12/30")
	h.press("esc")
	h.must("@@ -5")
	h.press("v") // and the deleted line, in the unified view too
	h.press("v")
	x, y = h.at("tracing.Begin(ctx)", 9)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 3/30")
}

// The engine reads the file on disk, so the line sent with a lookup is the
// line in that file: the new line of an added or context row, and none for a
// deleted line, whose old number points at a different line of the file.
func TestDiffClickSendsTheLineInTheFileOnDisk(t *testing.T) {
	h := diffHarness(t)
	// Side by side: the added line, then the old column of a context row.
	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 12/30")
	h.press("esc")
	h.must("@@ -5")
	x, y = h.at("return helper(span, name)", 8) // the left column comes first on the row
	h.click(x, y, tea.ModAlt)
	h.waitFor("2 definitions of helper")
	h.press("esc")
	h.must("@@ -5")
	// Unified: the deleted line.
	h.press("v")
	x, y = h.at("tracing.Begin(ctx)", 9)
	h.click(x, y, tea.ModAlt)
	h.settle()
	got := h.files.DefCalls()
	want := []engine.DefQuery{
		{Path: "src/main.go", Word: "Start", Qual: "tracing", Line: 6},
		{Path: "src/main.go", Word: "helper", Line: 7},
		{Path: "src/main.go", Word: "Begin", Qual: "tracing"},
	}
	if len(got) != len(want) {
		t.Fatalf("queries = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("query %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestDiffAltClickLeavesSelectionAndIgnoresNonWords(t *testing.T) {
	h := diffHarness(t)
	x, y := h.at("tracing.Start(ctx)", 9)
	// Whitespace, the keyword, and the gutter do nothing.
	kx, ky := h.at("func run(ctx Context) {", 1)
	h.click(kx, ky, tea.ModAlt)
	h.click(x-9-3, y, tea.ModAlt) // the sign column
	h.settle()
	if len(h.files.DefCalls()) != 0 {
		t.Fatalf("queries = %+v", h.files.DefCalls())
	}
	// A plain click selects as before and does not look anything up.
	h.click(x, y, 0)
	h.settle()
	if len(h.files.DefCalls()) != 0 {
		t.Fatalf("plain click: %+v", h.files.DefCalls())
	}
}

func TestDiffHoverUnderlinesTheWord(t *testing.T) {
	h := diffHarness(t)
	x, y := h.at("tracing.Start(ctx)", 9)
	h.hover(x, y, tea.ModAlt)
	if got := h.underlined(); len(got) != 1 || got[0] != "Start" {
		t.Fatalf("underlined = %q", got)
	}
	h.hover(x, y, 0)
	if got := h.underlined(); len(got) != 0 {
		t.Fatalf("underlined = %q after letting go", got)
	}
	// The old column too.
	x, y = h.at("tracing.Begin(ctx)", 9)
	h.hover(x, y, tea.ModCtrl)
	if got := h.underlined(); len(got) != 1 || got[0] != "Begin" {
		t.Fatalf("underlined = %q", got)
	}
	// Scrolling or pressing a key drops it: the row under the pointer moved.
	h.press("j")
	if got := h.underlined(); len(got) != 0 {
		t.Fatalf("underline survived a key: %q", got)
	}
	if len(h.files.DefCalls()) != 0 {
		t.Fatalf("hover asked the engine: %+v", h.files.DefCalls())
	}
}

func TestDiffGD(t *testing.T) {
	h := diffHarness(t)
	h.press("tab") // focus the diff
	h.press("j", "j", "l")
	h.press("g", "d") // the new column, on the row of tracing.Start
	h.waitFor("Ln 12/30")
	if got := h.files.DefCalls(); len(got) != 1 || got[0].Word != "Start" {
		t.Fatalf("queries = %+v", got)
	}
	h.press("esc")
	h.must("@@ -5")
	// g alone still goes to the top of the diff.
	h.press("G", "g")
	h.mustNot("Ln 12/30")
}

func TestDiffGDUsesTheClickedWordAndTheOldSide(t *testing.T) {
	h := diffHarness(t)
	x, y := h.at("tracing.Begin(ctx)", 9) // plain click on "Begin" in the old column
	h.click(x, y, 0)
	h.press("g", "d")
	h.waitFor("Ln 3/30")
	if got := h.files.DefCalls(); len(got) != 1 || got[0].Word != "Begin" {
		t.Fatalf("queries = %+v", got)
	}
}

func TestStaleLookupIsDropped(t *testing.T) {
	h := defHarness(t)
	h.files.DefDelay = 150 * time.Millisecond
	h.openViewer("src/main.go", 1)
	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, tea.ModAlt) // slow lookup 1
	hx, hy := h.at("helper(span, name)", 2)
	h.click(hx, hy, tea.ModAlt) // lookup 2 replaces it
	h.waitFor("2 definitions of helper")
	time.Sleep(250 * time.Millisecond)
	h.settle()
	h.must("2 definitions of helper") // the first answer did not take over
	h.mustNot("pkg/tracing/trace.go:12")
}

func TestLookupErrorIsReported(t *testing.T) {
	h := defHarness(t)
	h.files.DefErr = fmt.Errorf("engine is down")
	h.openViewer("src/main.go", 1)
	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, tea.ModAlt)
	h.waitFor("engine is down")
	h.must(" src/main.go")
}

func TestHelpListsGoToDefinitionGestures(t *testing.T) {
	h := defHarness(t)
	h.press("?")
	h.must("Anywhere")
	for i := 0; i < 90; i++ {
		h.send(keyMsg("j"))
	}
	h.settle()
	h.must("alt+click")
	h.must("ctrl+click")
	h.must("gd")
	h.must("cmd+click is not possible")
}

func TestBackStackIsBounded(t *testing.T) {
	h := defHarness(t)
	for i := 0; i < backMax+30; i++ {
		h.hb().pushBack(backEntry{"f", i + 1, ""})
	}
	if n := len(h.hb().back); n != backMax {
		t.Fatalf("back stack has %d entries, want %d", n, backMax)
	}
	e, _ := h.hb().popBack()
	if e.line != backMax+30 {
		t.Errorf("newest entry = %d", e.line)
	}
	// Jumping again from the same place adds nothing.
	h.hb().back = nil
	h.hb().pushBack(backEntry{"f", 1, ""})
	h.hb().pushBack(backEntry{"f", 1, ""})
	if len(h.hb().back) != 1 {
		t.Errorf("duplicate entry kept: %v", h.hb().back)
	}
}

// hb is the hub the harness installed.
func (h *harness) hb() *hub { return h.viewer.hb }

func TestDiffJumpRereadsAFileTheViewerShowedBefore(t *testing.T) {
	h := diffHarness(t)
	h.openViewer("pkg/tracing/trace.go", 1)
	h.must("Ln 1/30")
	h.press("esc")
	h.must("@@ -5")
	// While the viewer is closed, lines are added above Start.
	added := []string{"// new 1", "// new 2", "// new 3", "// new 4", "// new 5"}
	h.files.Files["pkg/tracing/trace.go"] = append(added, h.files.Files["pkg/tracing/trace.go"]...)
	h.files.Defs["tracing.Start"] = engine.DefResponse{Defs: []engine.Definition{{Path: "pkg/tracing/trace.go", Line: 17, Text: "func Start(ctx Context) Span {"}}}
	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 17/35")
	_, row := h.at("func Start(ctx Context) Span {", 0)
	if line := strings.Split(h.screen(), "\n")[row]; !strings.Contains(line, "17") {
		t.Errorf("the declaration is drawn as %q, not as line 17", line)
	}
}

func TestViewerGDAfterTheTopDroppedTheCursorChunk(t *testing.T) {
	files := defFiles()
	big := make([]string, 8000)
	for i := range big {
		big[i] = fmt.Sprintf("// line %d of big.go", i+1)
	}
	big[2499] = "\tgoA()"
	big[4499] = "\tgoB()"
	big[6499] = "\tTarget()"
	files["big.go"] = big
	h := newHarness(t, files)
	h.files.Defs = map[string]engine.DefResponse{
		"goA": {Defs: []engine.Definition{{Path: "big.go", Line: 4500, Text: "\tgoB()"}}},
		"goB": {Defs: []engine.Definition{{Path: "big.go", Line: 6500, Text: "\tTarget()"}}},
	}
	h.start(140, 40)
	// Walk the file so the viewer holds as many chunks as it keeps, none of
	// them the top one.
	h.openViewer("big.go", 2500)
	h.waitFor("Ln 2500/8000")
	x, y := h.at("goA()", 1)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 4500/8000")
	x, y = h.at("goB()", 1)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 6500/8000")
	// g loads the top, which drops the chunks far from it, the cursor's too.
	h.press("g")
	h.must("Ln 1/8000")
	h.press("d")
	h.waitFor("no definition found for Target")
	if got := h.files.DefCalls(); got[len(got)-1].Word != "Target" {
		t.Fatalf("queries = %+v", got)
	}
	h.waitFor("Target()") // the lines under the cursor are drawn again
	_, row := h.at("Target()", 0)
	if line := strings.Split(h.screen(), "\n")[row]; !strings.Contains(line, "6500") {
		t.Errorf("Target() is drawn as %q, not as line 6500", line)
	}
}
