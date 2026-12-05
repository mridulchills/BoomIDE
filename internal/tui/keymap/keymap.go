// Package keymap is the terminal UI's central, data-driven key table.
//
// Views never test for keys; they ask the Map which Action a key press means
// in their context. Later features add bindings with Register, without
// editing core views, and the help overlay is generated from the same table.
package keymap

import (
	"sort"
	"strings"
)

// Context is a scope for bindings. A binding in Global applies everywhere
// unless the focused context binds the same key differently.
type Context string

// The built-in contexts.
const (
	Global  Context = "global"
	Files   Context = "files"
	Diff    Context = "diff"
	Graph   Context = "graph"
	Overlay Context = "overlay"
)

// Action names what a key does. Handlers are looked up by name, so a binding
// can be added without code that knows who handles it.
type Action string

// Binding maps one or more keys to an action in a context.
type Binding struct {
	Keys    []string // key names as written by Canonical, e.g. "j", "super+p"
	Action  Action
	Context Context
	Help    string // shown in the help overlay; empty hides the binding
}

// Map is an ordered set of bindings. Later registrations win over earlier
// ones for the same key and context.
type Map struct {
	bindings []Binding
	titles   map[Context]string
}

// Canonical normalizes a key name: lower case, modifiers in the order
// ctrl, alt, shift, meta, hyper, super, and "cmd"/"command" meaning super.
func Canonical(key string) string {
	parts := strings.Split(key, "+")
	if len(parts) > 1 && parts[len(parts)-1] == "" { // "ctrl++" is ctrl and "+"
		parts = append(parts[:len(parts)-2], "+")
	}
	k := parts[len(parts)-1]
	if len(k) > 1 || len(parts) > 1 {
		k = strings.ToLower(k)
	}
	rank := map[string]int{"ctrl": 0, "alt": 1, "shift": 2, "meta": 3, "hyper": 4, "super": 5}
	mods := map[string]bool{}
	for _, m := range parts[:len(parts)-1] {
		m = strings.ToLower(m)
		switch m {
		case "cmd", "command", "win":
			m = "super"
		case "option", "opt":
			m = "alt"
		case "control":
			m = "ctrl"
		}
		mods[m] = true
	}
	ordered := make([]string, 0, len(mods))
	for m := range mods {
		ordered = append(ordered, m)
	}
	sort.Slice(ordered, func(i, j int) bool { return rank[ordered[i]] < rank[ordered[j]] })
	return strings.Join(append(ordered, k), "+")
}

// Register adds a binding; its keys are canonicalized.
func (m *Map) Register(b Binding) {
	keys := make([]string, len(b.Keys))
	for i, k := range b.Keys {
		keys[i] = Canonical(k)
	}
	b.Keys = keys
	m.bindings = append(m.bindings, b)
}

// Lookup resolves a pressed key (as bubbletea's Keystroke reports it) in ctx,
// falling back to Global.
func (m *Map) Lookup(ctx Context, key string) (Action, bool) {
	key = Canonical(key)
	for _, c := range []Context{ctx, Global} {
		for i := len(m.bindings) - 1; i >= 0; i-- {
			b := m.bindings[i]
			if b.Context != c {
				continue
			}
			for _, k := range b.Keys {
				if k == key {
					return b.Action, true
				}
			}
		}
		if ctx == Global {
			break
		}
	}
	return "", false
}

// Section is a context's visible bindings, for the help overlay.
type Section struct {
	Context  Context
	Bindings []Binding
}

// Help returns the bindings that have help text, grouped by context in the
// order given, skipping bindings that a later registration fully replaced.
func (m *Map) Help(order ...Context) []Section {
	var out []Section
	for _, c := range order {
		sec := Section{Context: c}
		seen := map[string]bool{}
		for i := len(m.bindings) - 1; i >= 0; i-- {
			b := m.bindings[i]
			if b.Context != c || b.Help == "" {
				continue
			}
			live := false
			for _, k := range b.Keys {
				if !seen[k] {
					live = true
				}
				seen[k] = true
			}
			if live {
				sec.Bindings = append([]Binding{b}, sec.Bindings...)
			}
		}
		if len(sec.Bindings) > 0 {
			out = append(out, sec)
		}
	}
	return out
}

// Label formats a binding's keys for display: "j / ↓".
func Label(b Binding) string {
	shown := make([]string, len(b.Keys))
	for i, k := range b.Keys {
		shown[i] = DisplayKey(k)
	}
	return strings.Join(shown, " / ")
}

// DisplayKey makes a canonical key name friendlier: "super+p" becomes "⌘P".
func DisplayKey(k string) string {
	repl := strings.NewReplacer(
		"super+", "⌘", "ctrl+", "⌃", "alt+", "⌥", "shift+", "⇧",
		"up", "↑", "down", "↓", "left", "←", "right", "→",
		"enter", "⏎", "esc", "Esc", "pgup", "PgUp", "pgdown", "PgDn", "tab", "Tab", "space", "Space", "home", "Home", "end", "End",
	)
	return repl.Replace(k)
}
