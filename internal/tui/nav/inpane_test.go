package nav

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// col is the screen column of the divider between the file list and the pane.
func (h *harness) divider() int {
	h.t.Helper()
	for _, row := range strings.Split(h.screen(), "\n") {
		if i := strings.Index(row, "│"); i >= 0 {
			return len([]rune(row[:i]))
		}
	}
	h.t.Fatalf("no divider on screen:\n%s", h.screen())
	return 0
}

func TestDefinitionShowsInTheDiffPaneOnly(t *testing.T) {
	h := diffHarness(t)
	h.must("@@ -5")
	div := h.divider()
	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 12/30")
	h.must("pkg/tracing/trace.go")
	h.must("func Start(ctx Context) Span {")

	// The file list stays on screen, the same width, and the diff is gone.
	h.must("Unstaged")
	h.must("gone.go")
	h.mustNot("@@ -5")
	if got := h.divider(); got != div {
		t.Errorf("file list width changed: divider at %d, was %d", div, got)
	}
	px, py, pw, ph := h.m.PanelRect()
	if px != div+1 || py != 1 || px+pw != 140 || ph != 38 {
		t.Errorf("pane rect = %d,%d %dx%d, want the diff pane right of column %d", px, py, pw, ph, div)
	}
	// Nothing of the viewer is drawn over the list.
	for i, row := range strings.Split(h.screen(), "\n") {
		if strings.Contains(row, "Ln 12/30") && strings.Index(row, "Ln 12/30") < div {
			t.Errorf("row %d draws the viewer over the file list: %q", i, row)
		}
	}

	// esc returns the pane to the diff, where the click was.
	h.press("esc")
	h.must("@@ -5")
	h.mustNot("Ln 12/30")
	h.must("Unstaged")
	if got := h.divider(); got != div {
		t.Errorf("file list width changed after esc: %d, was %d", got, div)
	}
}

func TestEscUnwindsChainedJumpsInThePane(t *testing.T) {
	h := diffHarness(t)
	x, y := h.at("tracing.Start(ctx)", 9)
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 12/30")
	h.press("esc")
	h.must("@@ -5")
	h.mustNot("pkg/tracing/trace.go")
	h.must("Unstaged")

	// A jump from inside the shown file, then back.
	h.openViewer("src/main.go", 1)
	vx, vy := h.at("tracing.Start(ctx)", 9)
	h.click(vx, vy, tea.ModAlt)
	h.waitFor("Ln 12/30")
	h.must("Unstaged")
	h.press("esc")
	h.waitFor("Ln 6/15")
	h.must("Unstaged")
	h.press("esc")
	h.must("@@ -5")
}

func TestPickerStaysInTheDiffPane(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	div := h.divider()
	x, y := h.at("helper(span, name)", 2)
	h.click(x, y, tea.ModAlt)
	h.waitFor("2 definitions of helper")
	h.must("Unstaged")
	h.must("gone.go")
	h.mustNot("╭") // no box over the screen
	if got := h.divider(); got != div {
		t.Errorf("file list width changed: %d, was %d", got, div)
	}
	for _, row := range strings.Split(h.screen(), "\n") {
		if i := strings.Index(row, "2 definitions of helper"); i >= 0 && i <= div {
			t.Errorf("picker title starts at column %d, inside the file list: %q", i, row)
		}
	}
	h.press("esc")
	h.mustNot("2 definitions of helper")
	h.must("Ln 9/15")
	h.must("Unstaged")
}

func TestFocusAndResizeKeysWorkWhileADefinitionIsShown(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	div := h.divider()

	// > widens the file list; the viewer stays and fits the smaller pane.
	h.press(">")
	if got := h.divider(); got != div+2 {
		t.Errorf("divider at %d after >, want %d", got, div+2)
	}
	h.must("Ln 1/15")
	h.press("<")
	if got := h.divider(); got != div {
		t.Errorf("divider at %d after <, want %d", got, div)
	}

	// tab leaves the pane for the file list: keys act on the list now.
	h.press("tab")
	h.press("j")
	h.mustNot("Ln 1/15") // the list opened the next file, replacing the viewer
	h.must("Unstaged")
}

func TestTabReturnsFocusToTheShownFile(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	h.press("tab") // files
	h.must("Ln 1/15")
	h.press("tab") // diff pane, with the graph hidden: back to the viewer
	h.press("j")
	h.must("Ln 2/15")
}

func TestClickOnAFileReplacesTheShownDefinition(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	h.must("Ln 1/15")
	x, y := h.at("M main.go", 3)
	h.click(x, y, 0)
	h.mustNot("Ln 1/15")
	h.must("@@ -40")
	h.must("Unstaged")
}

func TestHoverAndAltClickWorkInTheShownDefinition(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 1)
	x, y := h.at("tracing.Start(ctx)", 9)
	h.hover(x, y, tea.ModAlt)
	if got := h.underlined(); len(got) != 1 || got[0] != "Start" {
		t.Fatalf("underlined = %q, want just Start", got)
	}
	// Over the file list nothing is underlined.
	lx, ly := h.at("M main.go", 3)
	h.hover(lx, ly, tea.ModAlt)
	if got := h.underlined(); len(got) != 0 {
		t.Fatalf("underlined over the file list: %q", got)
	}
	h.click(x, y, tea.ModAlt)
	h.waitFor("Ln 12/30")
	h.must("Unstaged")
}

func TestClickOnTheFileListDoesNotMoveTheViewerCursor(t *testing.T) {
	h := defHarness(t)
	h.openViewer("src/main.go", 5)
	h.must("Ln 5/15")
	x, y := h.at("gone.go", 2)
	h.click(x, y, 0)
	if h.viewer.cur != 4 || h.viewer.selActive {
		t.Errorf("viewer cursor = %d, selecting = %v after a click on the list", h.viewer.cur, h.viewer.selActive)
	}
}
