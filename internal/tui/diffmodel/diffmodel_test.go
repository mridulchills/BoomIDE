package diffmodel

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"px0/internal/tui/engine"
)

func words(text string, spans []Span) []string {
	var out []string
	for _, s := range spans {
		out = append(out, text[s.Start:s.End])
	}
	return out
}

func TestWordDiff(t *testing.T) {
	tests := []struct {
		name         string
		old, new     string
		wantO, wantN []string
	}{
		{"one word", `return "hello, " + name`, `return "hello, dear " + name`, nil, []string{"dear "}},
		{"replaced identifier", "x := foo(a)", "x := bar(a)", []string{"foo"}, []string{"bar"}},
		{"appended args", `Println("count", i)`, `Println("count:", i, "of", 3)`, nil, []string{":", ", \"of\", 3"}},
		{"nothing shared", "alpha", "beta", nil, nil},
		{"identical", "same line", "same line", nil, nil},
		{"whitespace only change", "a b", "a  b", []string{" "}, []string{"  "}},
		{"unicode", "héllo wörld", "héllo wörld!", nil, []string{"!"}},
		{"bridged changes", "a one two z", "a ONE TWO z", []string{"one two"}, []string{"ONE TWO"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o, n := WordDiff(tc.old, tc.new)
			gotO, gotN := words(tc.old, o), words(tc.new, n)
			if tc.name == "nothing shared" {
				if o != nil || n != nil {
					t.Errorf("want no spans, got %v %v", gotO, gotN)
				}
				return
			}
			if !reflect.DeepEqual(gotO, tc.wantO) && !(len(gotO) == 0 && len(tc.wantO) == 0) {
				t.Errorf("old = %q, want %q", gotO, tc.wantO)
			}
			if !reflect.DeepEqual(gotN, tc.wantN) && !(len(gotN) == 0 && len(tc.wantN) == 0) {
				t.Errorf("new = %q, want %q", gotN, tc.wantN)
			}
		})
	}
}

func TestWordDiffLimits(t *testing.T) {
	if o, n := WordDiff("", "x"); o != nil || n != nil {
		t.Error("empty side must give no spans")
	}
	long := strings.Repeat("a ", maxTokens)
	if o, n := WordDiff(long, long+"b"); o != nil || n != nil {
		t.Error("over-long lines must give no spans")
	}
}

func fd(rows ...engine.Row) engine.FileDiff {
	return engine.FileDiff{Path: "f.go", Hunks: []engine.Hunk{{OldStart: 3, NewStart: 3, Section: "func f()", Rows: rows}}}
}

func ctx(o, n int, s string) engine.Row {
	return engine.Row{Kind: engine.Context, OldLine: o, NewLine: n, Text: s}
}
func del(o int, s string) engine.Row { return engine.Row{Kind: engine.Del, OldLine: o, Text: s} }
func add(n int, s string) engine.Row { return engine.Row{Kind: engine.Add, NewLine: n, Text: s} }

func TestNewAlignsReplacements(t *testing.T) {
	m := New(fd(
		ctx(3, 3, "keep"),
		del(4, "old one"), del(5, "old two"), del(6, "gone"),
		add(4, "new one"), add(5, "new two"),
		ctx(7, 6, "tail"),
	))
	if m.Side[0].Header != "@@ -3,5 +3,4 @@ func f()" {
		t.Errorf("header = %q", m.Side[0].Header)
	}
	// header, ctx, 3 aligned rows, ctx
	if len(m.Side) != 6 {
		t.Fatalf("side rows = %d", len(m.Side))
	}
	r := m.Side[2]
	if r.Left.Text != "old one" || r.Right.Text != "new one" || r.Left.Kind != engine.Del || r.Right.Kind != engine.Add {
		t.Errorf("pair = %+v", r)
	}
	if got := words(r.Right.Text, r.Right.Emph); !reflect.DeepEqual(got, []string{"new"}) {
		t.Errorf("emph = %q", got)
	}
	if last := m.Side[4]; last.Left.Text != "gone" || last.Right.Present {
		t.Errorf("unpaired deletion = %+v", last)
	}
	if m.MaxLine != 7 {
		t.Errorf("MaxLine = %d", m.MaxLine)
	}
	// Unified: header, ctx, 3 dels, 2 adds, ctx
	if len(m.Uni) != 8 || m.Uni[2].Kind != engine.Del || m.Uni[5].Kind != engine.Add || m.Uni[5].NewLine != 4 {
		t.Errorf("unified = %+v", m.Uni)
	}
	if m.Rows(true) != 8 || m.Rows(false) != 6 {
		t.Errorf("Rows = %d %d", m.Rows(true), m.Rows(false))
	}
}

func TestNewPureAddAndDelete(t *testing.T) {
	m := New(fd(add(1, "a"), add(2, "b")))
	if len(m.Side) != 3 || m.Side[1].Left.Present || !m.Side[1].Right.Present {
		t.Errorf("pure add = %+v", m.Side)
	}
	m = New(fd(del(1, "a")))
	if len(m.Side) != 2 || !m.Side[1].Left.Present || m.Side[1].Right.Present {
		t.Errorf("pure delete = %+v", m.Side)
	}
}

func TestNewHeaderWithoutSectionAndBinary(t *testing.T) {
	m := New(engine.FileDiff{Path: "p", Binary: true, Hunks: []engine.Hunk{{OldStart: 0, NewStart: 1, Rows: []engine.Row{add(1, "x")}}}})
	if !m.Binary || m.Side[0].Header != "@@ -0,0 +1,1 @@" {
		t.Errorf("model = %+v", m.Side[0])
	}
	if e := New(engine.FileDiff{}); e.Rows(false) != 0 || e.MaxLine != 0 {
		t.Errorf("empty = %+v", e)
	}
}

func TestHunks(t *testing.T) {
	f := engine.FileDiff{Hunks: []engine.Hunk{
		{OldStart: 1, NewStart: 1, Rows: []engine.Row{ctx(1, 1, "a"), add(2, "b")}},
		{OldStart: 9, NewStart: 10, Rows: []engine.Row{del(9, "c")}},
	}}
	m := New(f)
	if got := m.Hunks(false); !reflect.DeepEqual(got, []int{0, 3}) {
		t.Errorf("side hunks = %v", got)
	}
	if got := m.Hunks(true); !reflect.DeepEqual(got, []int{0, 3}) {
		t.Errorf("unified hunks = %v", got)
	}
}

func TestExpandTabs(t *testing.T) {
	for in, want := range map[string]string{
		"plain":           "plain",
		"\tx":             "    x",
		"ab\tc":           "ab  c",
		"abcd\te":         "abcd    e",
		"a\r":             "a",
		"a\x1b[31mb":      "a[31mb",
		"tab\there\n":     "tab here",
		"a\x0eb\x7fc\x01": "abc",
	} {
		if got := ExpandTabs(in); got != want {
			t.Errorf("ExpandTabs(%q) = %q, want %q", in, got, want)
		}
	}
}

func BenchmarkNew(b *testing.B) {
	var rows []engine.Row
	for i := 1; i <= 5000; i++ {
		switch i % 4 {
		case 0:
			rows = append(rows, del(i, fmt.Sprintf("old line number %d with some words", i)), add(i, fmt.Sprintf("new line number %d with other words", i)))
		default:
			rows = append(rows, ctx(i, i, fmt.Sprintf("context line %d", i)))
		}
	}
	f := fd(rows...)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = New(f)
	}
}

func BenchmarkWordDiff(b *testing.B) {
	for i := 0; i < b.N; i++ {
		WordDiff(`func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {`, `func (m *Model) Update(message tea.Msg) (tea.Model, tea.Cmd, error) {`)
	}
}
