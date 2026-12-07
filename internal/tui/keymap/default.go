package keymap

// Built-in action names. Planned chords (Cmd+P, Cmd+Shift+F, Cmd+Enter) are
// deliberately absent: later features register them with Map.Register.
const (
	Quit        Action = "quit"
	Help        Action = "help"
	FocusToggle Action = "focus.toggle"
	ViewToggle  Action = "view.toggle"
	FileNext    Action = "file.next"
	FilePrev    Action = "file.prev"

	ListDown  Action = "list.down"
	ListUp    Action = "list.up"
	ListFirst Action = "list.first"
	ListLast  Action = "list.last"
	ListOpen  Action = "list.open"

	DiffDown     Action = "diff.down"
	DiffUp       Action = "diff.up"
	DiffHalfDown Action = "diff.half-down"
	DiffHalfUp   Action = "diff.half-up"
	DiffPageDown Action = "diff.page-down"
	DiffPageUp   Action = "diff.page-up"
	DiffTop      Action = "diff.top"
	DiffBottom   Action = "diff.bottom"
	HunkNext     Action = "hunk.next"
	HunkPrev     Action = "hunk.prev"
	SideOld      Action = "diff.side-old"
	SideNew      Action = "diff.side-new"
	SelectToggle Action = "select.toggle"
	DiffBack     Action = "diff.back"
	// GoToDef opens the definition of the word on the cursor line. Its key
	// is the two-key chord `gd`, which the views recognise themselves (a
	// binding holds one key); the entry exists so the help overlay lists it.
	GoToDef Action = "def.goto"

	// Layout and sideways scrolling.
	ScrollLeft   Action = "hscroll.left"
	ScrollRight  Action = "hscroll.right"
	ScrollReset  Action = "hscroll.reset"
	ListNarrow   Action = "layout.list-narrower"
	ListWiden    Action = "layout.list-wider"
	ListToggle   Action = "layout.list-toggle"
	SplitOldNarr Action = "layout.old-narrower"
	SplitOldWide Action = "layout.old-wider"

	// The branch graph panel under the file list.
	GraphToggle   Action = "graph.toggle"
	GraphDown     Action = "graph.down"
	GraphUp       Action = "graph.up"
	GraphFirst    Action = "graph.first"
	GraphLast     Action = "graph.last"
	GraphPageDown Action = "graph.page-down"
	GraphPageUp   Action = "graph.page-up"
	GraphOpen     Action = "graph.open"
	GraphBack     Action = "graph.back"

	OverlayClose Action = "overlay.close"
	OverlayDown  Action = "overlay.down"
	OverlayUp    Action = "overlay.up"
)

// Default returns the built-in bindings.
func Default() *Map {
	m := &Map{}
	for _, b := range []Binding{
		{[]string{"q", "ctrl+c"}, Quit, Global, "quit"},
		{[]string{"?"}, Help, Global, "show this help"},
		{[]string{"tab"}, FocusToggle, Global, "switch between files, branch graph and diff"},
		{[]string{"v"}, ViewToggle, Global, "toggle side-by-side / unified"},
		{[]string{"]"}, FileNext, Global, "next changed file"},
		{[]string{"["}, FilePrev, Global, "previous changed file"},
		{[]string{"<"}, ListNarrow, Global, "narrower file list"},
		{[]string{">"}, ListWiden, Global, "wider file list"},
		{[]string{"ctrl+b"}, ListToggle, Global, "hide / show the file list"},
		{[]string{"ctrl+g"}, GraphToggle, Global, "hide / show the branch graph under the file list"},
		{[]string{"-"}, SplitOldNarr, Global, "narrower old column (side by side)"},
		{[]string{"=", "+"}, SplitOldWide, Global, "wider old column (side by side)"},

		{[]string{"j", "down"}, ListDown, Files, "next file"},
		{[]string{"k", "up"}, ListUp, Files, "previous file"},
		{[]string{"g", "home"}, ListFirst, Files, "first file"},
		{[]string{"G", "end"}, ListLast, Files, "last file"},
		{[]string{"enter", "l", "right"}, ListOpen, Files, "focus the diff"},
		{[]string{"shift+left"}, ScrollLeft, Files, "scroll the file names left"},
		{[]string{"shift+right"}, ScrollRight, Files, "scroll the file names right"},
		{[]string{"0"}, ScrollReset, Files, "scroll back to the start of the names"},

		{[]string{"j", "down"}, DiffDown, Diff, "cursor down"},
		{[]string{"k", "up"}, DiffUp, Diff, "cursor up"},
		{[]string{"ctrl+d"}, DiffHalfDown, Diff, "half page down"},
		{[]string{"ctrl+u"}, DiffHalfUp, Diff, "half page up"},
		{[]string{"pgdown", "space"}, DiffPageDown, Diff, "page down"},
		{[]string{"pgup"}, DiffPageUp, Diff, "page up"},
		{[]string{"g", "home"}, DiffTop, Diff, "top of diff"},
		{[]string{"G", "end"}, DiffBottom, Diff, "bottom of diff"},
		{[]string{"n"}, HunkNext, Diff, "next hunk"},
		{[]string{"N"}, HunkPrev, Diff, "previous hunk"},
		{[]string{"h", "left"}, SideOld, Diff, "cursor to old (left) column"},
		{[]string{"l", "right"}, SideNew, Diff, "cursor to new (right) column"},
		{[]string{"shift+left"}, ScrollLeft, Diff, "scroll the diff left"},
		{[]string{"shift+right"}, ScrollRight, Diff, "scroll the diff right"},
		{[]string{"0"}, ScrollReset, Diff, "scroll back to the first column"},
		{[]string{"V"}, SelectToggle, Diff, "start / end line selection"},
		{[]string{"gd"}, GoToDef, Diff, "open the definition of the word on the line (or alt+click, ctrl+click a word)"},
		{[]string{"esc"}, DiffBack, Diff, "clear selection, then back to files"},

		{[]string{"j", "down"}, GraphDown, Graph, "next commit"},
		{[]string{"k", "up"}, GraphUp, Graph, "previous commit"},
		{[]string{"g", "home"}, GraphFirst, Graph, "newest commit"},
		{[]string{"G", "end"}, GraphLast, Graph, "oldest commit"},
		{[]string{"pgdown", "ctrl+d"}, GraphPageDown, Graph, "page down"},
		{[]string{"pgup", "ctrl+u"}, GraphPageUp, Graph, "page up"},
		{[]string{"enter", "l", "right"}, GraphOpen, Graph, "open the commit's files and diff"},
		{[]string{"esc", "h", "left"}, GraphBack, Graph, "back to the file list"},

		{[]string{"esc", "?", "q"}, OverlayClose, Overlay, "close"},
		{[]string{"j", "down"}, OverlayDown, Overlay, "scroll down"},
		{[]string{"k", "up"}, OverlayUp, Overlay, "scroll up"},
	} {
		m.Register(b)
	}
	return m
}
