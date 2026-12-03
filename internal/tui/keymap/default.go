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
		{[]string{"tab"}, FocusToggle, Global, "switch between files and diff"},
		{[]string{"v"}, ViewToggle, Global, "toggle side-by-side / unified"},
		{[]string{"]"}, FileNext, Global, "next changed file"},
		{[]string{"["}, FilePrev, Global, "previous changed file"},

		{[]string{"j", "down"}, ListDown, Files, "next file"},
		{[]string{"k", "up"}, ListUp, Files, "previous file"},
		{[]string{"g", "home"}, ListFirst, Files, "first file"},
		{[]string{"G", "end"}, ListLast, Files, "last file"},
		{[]string{"enter", "l", "right"}, ListOpen, Files, "focus the diff"},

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
		{[]string{"V"}, SelectToggle, Diff, "start / end line selection"},
		{[]string{"esc"}, DiffBack, Diff, "clear selection, then back to files"},

		{[]string{"esc", "?", "q"}, OverlayClose, Overlay, "close"},
		{[]string{"j", "down"}, OverlayDown, Overlay, "scroll down"},
		{[]string{"k", "up"}, OverlayUp, Overlay, "scroll up"},
	} {
		m.Register(b)
	}
	return m
}
