package keymap

import (
	"reflect"
	"testing"
)

func TestContextsAndTitles(t *testing.T) {
	m := &Map{}
	if len(m.Contexts()) != 0 || m.Title("x") != "" {
		t.Fatal("an empty map has no contexts or titles")
	}
	m.Register(Binding{Keys: []string{"a"}, Action: "a", Context: Files})
	m.Register(Binding{Keys: []string{"b"}, Action: "b", Context: "later"})
	m.Register(Binding{Keys: []string{"c"}, Action: "c", Context: Files})
	if got := m.Contexts(); !reflect.DeepEqual(got, []Context{Files, "later"}) {
		t.Errorf("contexts = %v", got)
	}
	m.SetTitle("later", "Later things")
	if m.Title("later") != "Later things" || m.Title(Files) != "" {
		t.Errorf("titles = %q %q", m.Title("later"), m.Title(Files))
	}
}
