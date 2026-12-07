package codeview

import (
	"strings"
	"testing"

	"px0/internal/tui/theme"
)

func TestTokenAt(t *testing.T) {
	cases := []struct {
		name string
		text string
		col  int
		want Token // zero Word means no token
	}{
		{"plain word", "result := compute(a)", 12, Token{Word: "compute", Start: 10, End: 17}},
		{"first cell of a word", "result := compute(a)", 10, Token{Word: "compute", Start: 10, End: 17}},
		{"last cell of a word", "result := compute(a)", 16, Token{Word: "compute", Start: 10, End: 17}},
		{"qualified, on the name", "x := tracing.Start(ctx)", 14, Token{Word: "Start", Qual: "tracing", Start: 13, End: 18}},
		{"qualified, on the qualifier", "x := tracing.Start(ctx)", 8, Token{Word: "tracing", Start: 5, End: 12}},
		{"method on a call result", "x := f(a).Start()", 12, Token{Word: "Start", Qual: "_", Start: 10, End: 15}},
		{"method on an index", "x := a[0].Start()", 11, Token{Word: "Start", Qual: "_", Start: 10, End: 15}},
		{"method on a field", "s.config.Load()", 10, Token{Word: "Load", Qual: "_", Start: 9, End: 13}},
		{"the field itself keeps its qualifier", "s.config.Load()", 3, Token{Word: "config", Qual: "s", Start: 2, End: 8}},
		{"tab counts to the next stop", "\tfoo(1)", 5, Token{Word: "foo", Start: 4, End: 7}},
		{"two tabs", "\t\tfoo", 8, Token{Word: "foo", Start: 8, End: 11}},
		{"inside the tab itself", "\tfoo(1)", 2, Token{}},
		{"after text, a tab stops at 4", "ab\tcd", 5, Token{Word: "cd", Start: 4, End: 6}},
		{"underscore and digits", "my_var2 = 1", 3, Token{Word: "my_var2", Start: 0, End: 7}},
		{"unicode letters", "naïve := 1", 2, Token{Word: "naïve", Start: 0, End: 5}},
		{"wide character before the word", "日本 foo", 6, Token{Word: "foo", Start: 5, End: 8}},
		{"on the wide character itself", "日本 foo", 1, Token{Word: "日本", Start: 0, End: 4}},
		{"whitespace", "a  b", 1, Token{}},
		{"punctuation", "a(b)", 1, Token{}},
		{"past the end", "abc", 9, Token{}},
		{"negative", "abc", -1, Token{}},
		{"a number", "x := 12345", 8, Token{}},
		{"a number with a letter suffix", "x := 0xff", 7, Token{}},
		{"keyword", "func run() {", 2, Token{}},
		{"predeclared", "x := len(a)", 7, Token{}},
		{"nil", "return nil", 8, Token{}},
		{"inside a string", `x := "hello world"`, 9, Token{}},
		{"inside a raw string", "x := `hello`", 8, Token{}},
		{"after a string closes", `x := "a" + foo`, 12, Token{Word: "foo", Start: 11, End: 14}},
		{"escaped quote stays in the string", `x := "a\"b" + c`, 8, Token{}},
		{"inside a line comment", "x := 1 // call foo", 15, Token{}},
		{"inside a block comment start", "/* foo */", 4, Token{}},
		{"hash comment line", "  # foo bar", 6, Token{}},
		{"hash is not a comment mid-line", "x = a[#foo]", 8, Token{Word: "foo", Start: 7, End: 10}},
		{"char literal", "c := 'x' + y", 6, Token{}},
		{"empty line", "", 0, Token{}},
	}
	for _, c := range cases {
		got, ok := TokenAt(c.text, c.col)
		if c.want.Word == "" {
			if ok {
				t.Errorf("%s: TokenAt(%q, %d) = %+v, want none", c.name, c.text, c.col, got)
			}
			continue
		}
		if !ok || got != c.want {
			t.Errorf("%s: TokenAt(%q, %d) = %+v ok=%v, want %+v", c.name, c.text, c.col, got, ok, c.want)
		}
	}
}

func TestPrimary(t *testing.T) {
	cases := map[string]string{
		"x := tracing.Start(ctx)":             "Start",
		"if err := run(a); err != nil {":      "run",
		"return helper(span, name)":           "helper",
		"func (s *Svc) Handle(ctx Context) {": "Handle",
		"var cfg Config":                      "Config",
		"x = y":                               "x",
		"\treturn foo(bar(baz))":              "foo",
		"fmt.Println(x)":                      "Println",
		"// just a comment":                   "",
		"    ":                                "",
		"}":                                   "",
		"return nil":                          "",
	}
	for text, want := range cases {
		got, ok := Primary(text)
		if want == "" {
			if ok {
				t.Errorf("Primary(%q) = %+v, want none", text, got)
			}
			continue
		}
		if !ok || got.Word != want {
			t.Errorf("Primary(%q) = %+v ok=%v, want %q", text, got, ok, want)
		}
	}
	if got, _ := Primary("x := tracing.Start(ctx)"); got.Qual != "tracing" {
		t.Errorf("qualifier = %q", got.Qual)
	}
}

func TestIsKeyword(t *testing.T) {
	for _, w := range []string{"func", "if", "return", "nil", "string", "class"} {
		if !IsKeyword(w) {
			t.Errorf("%q should be a keyword", w)
		}
	}
	for _, w := range []string{"Start", "run", "helper", "mod", "use", "from"} {
		if IsKeyword(w) {
			t.Errorf("%q should not be a keyword", w)
		}
	}
}

// The underline covers exactly the marked columns, including after a tab.
func TestRenderUnderlinesOnlyTheMarkedWord(t *testing.T) {
	th := theme.Mocha()
	lines := []string{"\tspan := tracing.Start(ctx)", "other line"}
	rows := Render(Params{
		Width: 60, Height: 2, Total: 2, Cursor: -1,
		Line:      func(i int) (string, bool) { return lines[i], true },
		Underline: &Underline{Line: 0, Start: 20, End: 25}, // "Start" after the tab expands to 4 columns
	}, th)
	if !strings.Contains(rows[0], "\x1b[4m") {
		t.Fatalf("no underline in %q", rows[0])
	}
	if got := underlinedText(rows[0]); got != "Start" {
		t.Errorf("underlined %q, want Start", got)
	}
	if strings.Contains(rows[1], "\x1b[4m") {
		t.Errorf("an unmarked line was underlined: %q", rows[1])
	}
	// No underline asked: none drawn.
	rows = Render(Params{Width: 60, Height: 1, Total: 2, Cursor: -1, Line: func(i int) (string, bool) { return lines[i], true }}, th)
	if strings.Contains(rows[0], "\x1b[4m") {
		t.Error("underline drawn without being asked")
	}
}

// underlinedText returns the text that follows an underline sequence up to the
// next reset.
func underlinedText(row string) string {
	i := strings.Index(row, "\x1b[4m")
	if i < 0 {
		return ""
	}
	rest := row[i+len("\x1b[4m"):]
	var sb strings.Builder
	for len(rest) > 0 {
		if strings.HasPrefix(rest, "\x1b[") {
			j := strings.IndexByte(rest, 'm')
			if j < 0 {
				break
			}
			if rest[:j+1] == "\x1b[m" || rest[:j+1] == "\x1b[0m" {
				break
			}
			rest = rest[j+1:]
			continue
		}
		sb.WriteByte(rest[0])
		rest = rest[1:]
	}
	return sb.String()
}
