package keymap

// Contexts lists every context that has a binding, in the order each first
// appeared, so views that document the keymap can include contexts that
// features registered later.
func (m *Map) Contexts() []Context {
	var out []Context
	seen := map[Context]bool{}
	for _, b := range m.bindings {
		if !seen[b.Context] {
			seen[b.Context] = true
			out = append(out, b.Context)
		}
	}
	return out
}

// SetTitle names a context for the help overlay.
func (m *Map) SetTitle(c Context, title string) {
	if m.titles == nil {
		m.titles = map[Context]string{}
	}
	m.titles[c] = title
}

// Title returns the name set for c, or "" when none was set.
func (m *Map) Title(c Context) string { return m.titles[c] }
