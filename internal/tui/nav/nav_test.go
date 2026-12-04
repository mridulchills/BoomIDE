package nav

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"px0/internal/tui/app"
	"px0/internal/tui/engine"
	"px0/internal/tui/keymap"
)

func projectFiles() map[string][]string {
	return map[string][]string{
		"src/main.go":      sourceFile(120),
		"src/util/text.go": {"package util", "func Trim() {}", "// Trim text", "var tracked = 1"},
		"README.md":        {"# demo", "see src/main.go", "run main"},
		"docs/guide.md":    {"intro", "main idea", "more"},
		"gone.go":          {"deleted"},
	}
}

func TestInstallRegistersKeysAndHelp(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("?")
	h.must("Anywhere") // draws once, so the help knows its own length
	for _, want := range []string{"open a file by name", "search the workspace", "view the current file", "edit the current file in Neovim", "⌘p", "⇧⌘f"} {
		h.must(want)
	}
	for i := 0; i < 90; i++ {
		h.send(keyMsg("j"))
	}
	h.settle()
	for _, want := range []string{"File finder and search", "Results (after tab)", "Search options", "File viewer", "toggle regular expression", "start / end line selection"} {
		h.must(want)
	}
}

func TestInstallKeepsExistingConfig(t *testing.T) {
	keys := keymap.Default()
	called := false
	cfg := app.Config{Keys: keys, Actions: map[keymap.Action]app.ActionFunc{"x": func(app.Host) tea.Cmd { called = true; return nil }}, Panels: nil}
	Install(&cfg, engine.NewNavFake(nil))
	if cfg.Keys != keys || len(cfg.Panels) != 3 || cfg.Actions["x"] == nil || cfg.Actions[ActFinder] == nil {
		t.Fatalf("config = %+v", cfg)
	}
	cfg.Actions["x"](nil)
	if !called {
		t.Fatal("existing action lost")
	}
	for _, k := range []string{"super+p", "shift+super+f", "o", "e"} {
		if _, ok := keys.Lookup(keymap.Files, k); !ok {
			t.Errorf("%s not bound", k)
		}
	}
	var empty app.Config
	Install(&empty, engine.NewNavFake(nil))
	if empty.Keys == nil || empty.Actions == nil {
		t.Fatal("Install should create the keymap and action table")
	}
}

func TestFinderOpensFilterAndViewer(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md") // the empty query lists files
	h.must("❯")
	h.typeText("txt")
	h.waitFor("src/util/text.go")
	h.mustNot("README.md")
	h.press("backspace", "backspace", "backspace")
	h.typeText("main")
	h.waitFor("src/main.go")
	h.press("enter")
	h.waitFor("package main")
	h.must(" src/main.go")
	h.must("120 lines")
	h.must("   1 package main")
	// esc goes back to the finder with the query intact, then closes it.
	h.press("esc")
	h.must("❯ main")
	h.press("esc")
	h.mustNot("❯ main")
	h.must("demo") // main screen again
}

func TestFinderKeyboardNavigation(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md")
	// Plain letters are text while the query box has focus, never movement.
	h.typeText("j")
	h.waitFor("no files match")
	h.must("❯ j")
	h.press("backspace")
	h.waitFor("README.md")
	res := h.finder.res
	if h.finder.list.cur != 0 {
		t.Fatalf("cursor = %d", h.finder.list.cur)
	}
	h.press("down", "ctrl+n", "ctrl+p") // down, down, up: the second result
	h.press("enter")
	h.waitFor("lines")
	h.must(" " + res[1].Path)
}

func TestFinderTabFocusAndListKeys(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md")
	res := h.finder.res
	h.press("tab")
	h.press("G")
	h.must("▸ " + res[len(res)-1].Path)
	h.press("g")
	h.must("▸ " + res[0].Path)
	h.press("j")
	h.must("▸ " + res[1].Path)
	h.press("k")
	h.must("▸ " + res[0].Path)
	h.press("pgdown", "pgup", "end", "home")
	h.press("i") // back to the query: letters type again
	h.typeText("x")
	h.must("❯ x")
	h.press("tab", "/")
	h.typeText("y")
	h.must("❯ xy")
	h.press("tab")
	h.press("q", "e", "o") // global keys do nothing inside the list
	h.must("❯ xy")
}

func TestFinderTypeAheadDoesNotBlock(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.files.FindDelay = 80 * time.Millisecond
	h.start(140, 40)
	h.press("cmd+p")
	// A key press must return at once, however slow the engine is.
	start := time.Now()
	for _, r := range "readme" {
		h.send(keyMsg(string(r)))
	}
	if d := time.Since(start); d > 60*time.Millisecond {
		t.Fatalf("typing blocked for %v", d)
	}
	h.waitFor("README.md")
	h.mustNot("docs/guide.md")
	// Every key started a query, and the answers to the older ones were dropped.
	if n := len(h.files.FindQueries); n < 7 {
		t.Errorf("queries = %v", h.files.FindQueries)
	}
	if !slices.Contains(h.files.FindQueries, "readme") {
		t.Errorf("queries = %v", h.files.FindQueries)
	}
}

func TestFinderErrorsAndEmptyStates(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md")
	h.typeText("zzzz")
	h.waitFor("no files match")
	h.press("enter") // nothing to open
	h.must("no files match")
	h.files.Indexing = true
	h.press("a")
	h.waitFor("indexing the workspace")
	h.press("backspace", "backspace", "backspace", "backspace", "backspace")
	h.waitFor("still indexing")
	h.files.FindErr = fmt.Errorf("engine down")
	h.press("a")
	h.waitFor("error: engine down")
}

// While the engine indexes, the finder asks again on its own, so files the
// index adds appear without a key press, also after a trip to the viewer.
func TestFinderRefreshesWhileIndexing(t *testing.T) {
	all := projectFiles()
	h := newHarness(t, all)
	h.files.Files = map[string][]string{"docs/guide.md": all["docs/guide.md"]}
	h.files.Indexing = true
	h.start(140, 40)
	h.press("cmd+p")
	h.typeText("readme")
	h.waitFor("indexing the workspace")
	h.settle()
	h.files.Files, h.files.Indexing = all, false // the index finishes
	h.waitFor("1 of 1 shown")
	h.must("README.md")
	h.mustNot("still indexing")

	// Partial results, then the viewer, which drops the finder's messages.
	h.press("esc")
	h.files.Files = map[string][]string{"README.md": all["README.md"]}
	h.files.Indexing = true
	h.press("cmd+p")
	h.typeText("md")
	h.waitFor("1 of 1 shown · still indexing")
	h.press("enter")
	h.waitFor("lines")
	h.files.Files, h.files.Indexing = all, false
	time.Sleep(600 * time.Millisecond)
	h.settle()
	h.press("esc")
	h.waitFor("1 of 2 shown")
	h.mustNot("still indexing")

	// Enter while the query is on its way and its answer, still indexing, is
	// empty: nothing opens, and the panel keeps asking until the index is ready.
	h.press("esc")
	h.files.Files = map[string][]string{"docs/guide.md": all["docs/guide.md"]}
	h.files.Indexing = true
	h.press("cmd+p")
	for _, k := range []string{"r", "e", "a", "d", "m", "e", "enter"} {
		h.send(keyMsg(k))
	}
	h.waitFor("indexing the workspace")
	h.settle()
	h.files.Files, h.files.Indexing = all, false
	h.waitFor("1 of 1 shown")
	h.must("README.md")
	h.must("❯ readme")
	h.mustNot("lines")
}

// A refresh while indexing can insert better matches above the selected row.
// The cursor stays on the file the reviewer chose.
func TestFinderRefreshKeepsCursorOnTheChosenFile(t *testing.T) {
	line := []string{"x"}
	h := newHarness(t, map[string][]string{"cmd/main.go": line, "web/main.go": line})
	h.files.Indexing = true
	h.start(140, 40)
	h.press("cmd+p")
	h.typeText("main")
	h.waitFor("still indexing")
	h.press("down")
	h.must("2 of 2 shown")
	// The index finishes with a better match that sorts above both.
	h.files.Files = map[string][]string{"main.go": line, "cmd/main.go": line, "web/main.go": line}
	h.files.Indexing = false
	h.waitFor("of 3 shown")
	h.press("enter")
	h.waitFor("web/main.go")
}

// A query edit starts the cursor at the top match, even when the old top
// still matches the new query further down.
func TestFinderQueryEditStartsAtTheTopMatch(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.typeText("main")
	h.waitFor("1 of 1 shown")
	h.must("src/main.go")
	h.press("backspace", "backspace", "backspace")
	h.waitFor("of 3 shown")
	h.must("1 of 3 shown")
	top := h.finder.res[0].Path
	if top == "src/main.go" {
		t.Fatalf("fixture: top match for m is %q, want another file", top)
	}
	h.press("enter")
	h.waitFor("lines")
	h.must(" " + top)

	// Enter typed ahead of the answer opens its top match too.
	h.press("esc")
	h.must("❯ m")
	h.typeText("ain")
	h.waitFor("1 of 1 shown")
	h.files.FindDelay = 100 * time.Millisecond
	for range "ain" {
		h.send(keyMsg("backspace"))
	}
	h.send(keyMsg("enter"))
	h.waitFor("Ln 1/")
	if h.viewer.path != top {
		t.Errorf("opened %q, want %q, the top match for m", h.viewer.path, top)
	}
}

func TestFinderMouse(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md")
	x, y, _, _ := h.m.PanelRect()
	h.mouse(tea.MouseWheelMsg{X: x + 5, Y: y + 4, Button: tea.MouseWheelDown})
	h.mouse(tea.MouseWheelMsg{X: x + 5, Y: y + 4, Button: tea.MouseWheelUp})
	h.mouse(tea.MouseClickMsg{X: x - 3, Y: y + 2, Button: tea.MouseLeft}) // outside: ignored
	h.mouse(tea.MouseClickMsg{X: x + 5, Y: y + 2, Button: tea.MouseRight})
	h.must("❯")
	second := h.finder.res[1].Path
	h.mouse(tea.MouseClickMsg{X: x + 5, Y: y + 3, Button: tea.MouseLeft}) // second result
	h.waitFor("lines")
	h.must(" " + second)
}

func TestFinderPaste(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md")
	h.send(tea.PasteMsg{Content: "guide\n"})
	h.settle()
	h.waitFor("docs/guide.md")
	h.mustNot("README.md")
	h.send(tea.PasteMsg{Content: ""})
	h.settle()
}

func TestChordsSwitchBetweenPanels(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md")
	h.press("cmd+shift+f")
	h.must("type to search the workspace")
	h.press("cmd+p")
	h.waitFor("README.md")
	h.press("enter")
	h.waitFor("lines")
	h.press("cmd+shift+f") // from the viewer too
	h.must("type to search the workspace")
	h.press("esc")
	h.mustNot("type to search")
}

func TestSearchGroupsByFileAndOpensAtLine(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+shift+f")
	h.typeText("main")
	h.waitFor("docs/guide.md")
	h.must("4 matches in 3 files")
	h.must("▾ README.md")
	h.must("▾ src/main.go")
	h.must("    2 see src/main.go")
	h.must("    3 run main")
	// The cursor starts on the first match, below its header.
	h.must("▸     2 see src/main.go")
	h.press("down", "down") // README 2 -> README 3 -> guide 2
	h.must("▸     2 main idea")
	h.press("up", "ctrl+n", "ctrl+p")
	h.press("down")
	h.press("enter")
	h.waitFor("main idea")
	h.must(" docs/guide.md")
	h.must("Ln 2/3")
	h.press("esc") // back to the search, results intact
	h.must("4 matches in 3 files")
	h.must("▸     2 main idea")
	h.press("esc")
	h.mustNot("5 matches")
}

func TestSearchOpenAtMatchLineInBigFile(t *testing.T) {
	files := projectFiles()
	big := sourceFile(3000)
	big[2499] = "needle on line 2500"
	files["big.txt"] = big
	h := newHarness(t, files)
	h.start(140, 40)
	h.press("cmd+shift+f")
	h.typeText("needle")
	h.waitFor("2500")
	h.press("enter")
	h.waitFor("needle on line 2500")
	h.must("Ln 2500/3000")
	// Only the chunk holding the match was fetched, not the whole file.
	calls := h.files.FileCalls
	if len(calls) == 0 || calls[0] != [2]int{2000, 1000} {
		t.Errorf("file calls = %v", calls)
	}
}

func TestSearchOptionsAndErrors(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+shift+f")
	h.typeText("zebra")
	h.waitFor("no results for \"zebra\"")

	h.press("ctrl+u")
	h.typeText("TRIM")
	h.waitFor("2 matches in 1 file")
	h.press("alt+c") // case sensitive: no match for TRIM
	h.waitFor("no results for \"TRIM\"")
	h.press("alt+c")
	h.waitFor("2 matches in 1 file")

	h.press("ctrl+u")
	h.typeText("zebra(")
	h.waitFor("no results") // literal "(" is fine
	h.press("alt+r")        // as a regex it is invalid
	h.waitFor("invalid regular expression")
	h.must(".*")
	h.press("alt+r")
	h.waitFor("no results")

	h.press("ctrl+u")
	h.typeText("Tr.m")
	h.waitFor("no results")
	h.press("alt+r")
	h.waitFor("2 matches in 1 file")
	h.press("alt+w") // whole word: "Tr.m" still matches Trim? no: Trim is a word, Tr.m matches it
	h.waitFor("matches in 1 file")

	h.files.SearchErr = fmt.Errorf("engine down")
	h.press("ctrl+u")
	h.typeText("x")
	h.waitFor("search failed: engine down")

	h.press("ctrl+u") // an empty query clears everything
	h.must("type to search the workspace")
	h.press("alt+r") // toggling with nothing typed does nothing
	h.must("type to search the workspace")
}

func TestSearchDebouncesAndDropsStaleAnswers(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+shift+f")
	// Typing is instant and shows "searching…" until the pause.
	for _, r := range "trim" {
		h.send(keyMsg(string(r)))
	}
	h.must("searching…")
	h.waitFor("2 matches in 1 file")
	// A due-timer for an older query does nothing.
	h.send(searchDueMsg{seq: 0})
	h.send(searchMsg{seq: 0, resp: engine.SearchResponse{Total: 99}})
	h.settle()
	h.mustNot("99")
}

func TestSearchTabFocusListKeysAndMouse(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+shift+f")
	h.typeText("main")
	h.waitFor("4 matches in 3 files")
	h.press("tab", "G")
	h.must("▸     1 package main")
	h.press("g")
	h.must("▸     2 see src/main.go")
	h.press("pgdown", "pgup", "end", "home", "j", "k", "/")
	h.typeText("x")
	h.must("mainx")
	h.press("backspace")
	h.waitFor("4 matches in 3 files")

	x, y, _, _ := h.m.PanelRect()
	h.mouse(tea.MouseWheelMsg{X: x + 3, Y: y + 4, Button: tea.MouseWheelDown})
	h.mouse(tea.MouseWheelMsg{X: x + 3, Y: y + 4, Button: tea.MouseWheelUp})
	h.mouse(tea.MouseClickMsg{X: x + 3, Y: y + 2, Button: tea.MouseLeft}) // a file header: ignored
	h.must("4 matches")
	h.mouse(tea.MouseClickMsg{X: x + 3, Y: y + 3, Button: tea.MouseLeft}) // first match
	h.waitFor("see src/main.go")
	h.must("Ln 2/3")
}

func TestSearchTruncatedAndPaste(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+shift+f")
	h.send(tea.PasteMsg{Content: "trim"})
	h.waitFor("2 matches in 1 file")
	h.send(searchMsg{seq: h.search.seq, resp: engine.SearchResponse{Total: 1, Truncated: true, Files: []engine.FileHits{{Path: "a", Hits: []engine.Hit{{Line: 1, Mid: "x"}}}}}})
	h.settle()
	h.must("limit reached")
	h.must("1 match in 1 file")
}

func TestFinderEnterWaitsForTheQueryItAccepts(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md")
	x, y, _, _ := h.m.PanelRect()
	h.files.FindDelay = 100 * time.Millisecond
	for _, r := range "text" {
		h.send(keyMsg(string(r)))
	}
	// The rows on screen still answer the empty query: neither a click on
	// one nor Enter may open it.
	h.send(tea.MouseClickMsg{X: x + 5, Y: y + 2, Button: tea.MouseLeft})
	h.send(keyMsg("enter"))
	h.waitFor("Ln 1/4")
	h.must(" src/util/text.go")
	h.press("esc") // back to the finder, showing the answer to its query
	h.must("❯ text")
	if len(h.finder.res) != 1 || h.finder.res[0].Path != "src/util/text.go" {
		t.Errorf("finder after esc shows %v", h.finder.res)
	}
}

func TestSearchEnterWaitsForThePendingSearch(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+shift+f")
	h.typeText("main")
	h.waitFor("matches in")
	x, y, _, _ := h.m.PanelRect()
	for range "main" {
		h.send(keyMsg("backspace"))
	}
	for _, r := range "tracked" {
		h.send(keyMsg(string(r)))
	}
	// Inside the debounce the rows are the ones found for "main".
	h.send(tea.MouseClickMsg{X: x + 5, Y: y + 3, Button: tea.MouseLeft})
	h.send(keyMsg("enter"))
	h.waitFor("Ln 4/4")
	h.must(" src/util/text.go")
	h.press("esc")
	h.must("1 match in 1 file")
}

func TestFinderEnterOpensTheTopOfTheAnswerAfterCursorKeys(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md")
	h.files.FindDelay = 100 * time.Millisecond
	h.send(keyMsg("m"))
	// The rows on screen answer the empty query; moving over them must not
	// pick a row of the answer for "m".
	h.send(keyMsg("down"))
	h.send(keyMsg("ctrl+n"))
	h.send(keyMsg("enter"))
	h.waitFor("Ln 1/")
	if h.viewer.path != "README.md" {
		t.Errorf("opened %q, want README.md, the top match for m", h.viewer.path)
	}
}

func TestFinderEnterIsDroppedWhenTheQueryChanges(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+p")
	h.waitFor("README.md")
	h.files.FindDelay = 100 * time.Millisecond
	h.send(keyMsg("t"))
	h.send(keyMsg("enter")) // waits for the answer to "t"
	h.send(keyMsg("e"))     // ...but the query is now "te"
	h.waitFor("1 of 1 shown")
	h.must("❯ te")

	h.send(keyMsg("x"))
	h.send(keyMsg("enter"))
	h.send(tea.PasteMsg{Content: "q"}) // a paste changes the query too
	h.waitFor("no files match")
	h.must("❯ texq")

	h.press("backspace")
	h.waitFor("1 of 1 shown")
	h.press("enter")
	h.waitFor("Ln 1/4")
	h.must(" src/util/text.go")
}

func TestSearchEnterIsDroppedWhenTheQueryOrAnOptionChanges(t *testing.T) {
	h := newHarness(t, projectFiles())
	h.start(140, 40)
	h.press("cmd+shift+f")
	h.send(keyMsg("t"))
	h.send(keyMsg("r"))
	h.send(keyMsg("enter")) // waits for the search for "tr"
	h.send(keyMsg("a"))     // ...but the query is now "tra"
	h.waitFor("1 match in 1 file")
	h.must("❯ tra")

	h.send(keyMsg("c"))
	h.send(keyMsg("enter"))
	h.send(keyMsg("alt+c")) // so does an option
	h.waitFor("1 match in 1 file")
	h.must("❯ trac")

	h.send(keyMsg("k"))
	h.send(keyMsg("enter"))
	h.send(tea.PasteMsg{Content: "e"}) // and a paste
	h.waitFor("1 match in 1 file")
	h.must("❯ tracke")

	h.press("enter")
	h.waitFor("Ln 4/4")
	h.must(" src/util/text.go")
}

func TestNavPanelsDrawNoControlCharacters(t *testing.T) {
	name := "odd\x07name.go"
	h := newHarness(t, map[string][]string{
		"src/main.go": sourceFile(10),
		name:          {"x\x1b[31mFAIL\x1b[0m\r tail"},
	})
	h.start(140, 40)
	clean := func(where string) {
		t.Helper()
		raw := h.m.View().Content
		for _, c := range []string{"\x07", "\r", "\x1b[31mFAIL"} {
			if strings.Contains(raw, c) {
				t.Errorf("%s: the frame holds %q from the workspace", where, c)
			}
		}
	}
	h.openViewer(name, 1)
	h.waitFor("[31mFAIL[0m tail")
	h.must(" oddname.go")
	clean("viewer")

	h.press("esc", "cmd+shift+f")
	h.typeText("FAIL")
	h.waitFor("1 match in 1 file")
	h.must("▾ oddname.go")
	h.must("[31mFAIL[0m tail")
	clean("search")

	h.press("esc", "cmd+p")
	h.typeText("odd")
	h.waitFor("oddname.go")
	clean("finder")
}
