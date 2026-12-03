package keymap

import "testing"

func TestCanonical(t *testing.T) {
	for in, want := range map[string]string{
		"j":                  "j",
		"G":                  "G",
		"Enter":              "enter",
		"cmd+P":              "super+p",
		"Command+shift+f":    "shift+super+f",
		"super+shift+ctrl+a": "ctrl+shift+super+a",
		"option+x":           "alt+x",
		"control+d":          "ctrl+d",
		"ctrl++":             "ctrl++",
		"+":                  "+",
		"win+k":              "super+k",
	} {
		if got := Canonical(in); got != want {
			t.Errorf("Canonical(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLookupContextsAndOverride(t *testing.T) {
	m := &Map{}
	m.Register(Binding{Keys: []string{"x"}, Action: "global-x", Context: Global})
	m.Register(Binding{Keys: []string{"x"}, Action: "files-x", Context: Files})
	m.Register(Binding{Keys: []string{"y"}, Action: "y1", Context: Global})
	m.Register(Binding{Keys: []string{"y"}, Action: "y2", Context: Global}) // later wins
	m.Register(Binding{Keys: []string{"cmd+p"}, Action: "finder", Context: Global})

	for _, tc := range []struct {
		ctx  Context
		key  string
		want Action
		ok   bool
	}{
		{Files, "x", "files-x", true},
		{Diff, "x", "global-x", true},
		{Global, "x", "global-x", true},
		{Diff, "y", "y2", true},
		{Diff, "super+p", "finder", true},
		{Diff, "nope", "", false},
		{Global, "nope", "", false},
	} {
		got, ok := m.Lookup(tc.ctx, tc.key)
		if got != tc.want || ok != tc.ok {
			t.Errorf("Lookup(%s, %q) = %q,%v want %q,%v", tc.ctx, tc.key, got, ok, tc.want, tc.ok)
		}
	}
}

func TestHelp(t *testing.T) {
	m := &Map{}
	m.Register(Binding{Keys: []string{"a"}, Action: "old", Context: Files, Help: "old help"})
	m.Register(Binding{Keys: []string{"b"}, Action: "hidden", Context: Files}) // no help text
	m.Register(Binding{Keys: []string{"a"}, Action: "new", Context: Files, Help: "new help"})
	m.Register(Binding{Keys: []string{"c", "d"}, Action: "cd", Context: Files, Help: "cd help"})
	m.Register(Binding{Keys: []string{"q"}, Action: "quit", Context: Global, Help: "quit"})

	secs := m.Help(Global, Diff, Files)
	if len(secs) != 2 || secs[0].Context != Global || secs[1].Context != Files {
		t.Fatalf("sections = %+v", secs)
	}
	files := secs[1].Bindings
	if len(files) != 2 || files[0].Help != "new help" || files[1].Help != "cd help" {
		t.Errorf("files help = %+v (overridden binding must be dropped, order kept)", files)
	}
}

func TestLabels(t *testing.T) {
	b := Binding{Keys: []string{"j", "down", "super+p", "ctrl+shift+f", "pgup", "esc"}}
	if got := Label(b); got != "j / ↓ / ⌘p / ⌃⇧f / PgUp / Esc" {
		t.Errorf("Label = %q", got)
	}
}

func TestDefault(t *testing.T) {
	m := Default()
	for _, tc := range []struct {
		ctx  Context
		key  string
		want Action
	}{
		{Files, "q", Quit}, {Diff, "ctrl+c", Quit}, {Files, "?", Help}, {Diff, "v", ViewToggle},
		{Files, "j", ListDown}, {Diff, "j", DiffDown}, {Files, "G", ListLast}, {Diff, "V", SelectToggle},
		{Overlay, "esc", OverlayClose}, {Overlay, "j", OverlayDown}, {Diff, "n", HunkNext},
	} {
		if got, ok := m.Lookup(tc.ctx, tc.key); !ok || got != tc.want {
			t.Errorf("Lookup(%s,%q) = %q,%v want %q", tc.ctx, tc.key, got, ok, tc.want)
		}
	}
	if _, ok := m.Lookup(Files, "super+p"); ok {
		t.Error("Cmd+P is a later feature and must not be bound by default")
	}
}

func BenchmarkLookup(b *testing.B) {
	m := Default()
	for i := 0; i < b.N; i++ {
		m.Lookup(Diff, "ctrl+d")
	}
}
