package codeview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/theme"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		want []Span
	}{
		{"", nil},
		{"plain", []Span{{"plain", ""}}},
		{"<i class=k>func</i> main()", []Span{{"func", "k"}, {" main()", ""}}},
		{"a &lt; b &amp;&amp; c &gt; d", []Span{{"a < b && c > d", ""}}},
		{"x<i class=s>&quot;&lt;a&gt;</i>y", []Span{{"x", ""}, {"&quot;<a>", "s"}, {"y", ""}}},
		{"<i class=k>a</i><i class=c>b</i>", []Span{{"a", "k"}, {"b", "c"}}},
		{"<i class=k>unterminated", []Span{{"<i class=k>unterminated", ""}}},
		{"<i class=k", []Span{{"<i class=k", ""}}},
	}
	for _, c := range cases {
		got := Parse(c.in)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("Parse(%q) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := Plain("<i class=k>if</i> a &lt; b"); got != "if a < b" {
		t.Errorf("Plain = %q", got)
	}
}

func TestAlignFollowsTheRawLines(t *testing.T) {
	// What the engine's highlighter returns for "a<b\n// x\ry\nvar z\nend":
	// it broke the comment at the lone carriage return, so the markup after
	// it is one line late and the last line fell off.
	markup := []string{"a&lt;b", "<i class=c>// x</i>", "y", "<i class=k>var</i> z"}
	raw := []string{"a<b", "// x\ry", "var z", "end"}
	got := Align(markup, raw)
	want := []string{"a&lt;b", "// x\ry", "var z", "end"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("Align = %q, want %q", got, want)
	}
	for i, l := range got {
		if Plain(l) != raw[i] {
			t.Errorf("line %d says %q, want %q", i+1, Plain(l), raw[i])
		}
	}
	// A line the highlighter got right keeps its colors.
	ok := Align([]string{"<i class=k>func</i> f(a &amp; b)"}, []string{"func f(a & b)"})
	if len(ok) != 1 || ok[0] != "<i class=k>func</i> f(a &amp; b)" {
		t.Errorf("matching line = %q", ok)
	}
	// Raw text that looks like markup stays text.
	if got := Align(nil, []string{"<i class=k>x</i>"}); Plain(got[0]) != "<i class=k>x</i>" {
		t.Errorf("escaped raw = %q", got)
	}
}

func TestClassColor(t *testing.T) {
	th := theme.Mocha()
	seen := map[string]bool{}
	for _, c := range []string{"k", "kt", "nc", "na", "nf", "nt", "nd", "cp", "no", "m", "np", "nb", "nv", "s", "o", "p", "c", "gi", "gd", "err", "gh", "gs"} {
		col := ClassColor(c, th)
		if col == nil {
			t.Fatalf("no color for %s", c)
		}
		seen[theme.Hex(col)] = true
		if theme.Hex(col) == theme.Hex(th.Text) {
			t.Errorf("class %s falls through to plain text", c)
		}
	}
	if len(seen) < 6 {
		t.Errorf("only %d distinct colors", len(seen))
	}
	if ClassColor("", th) != th.Text || ClassColor("zzz", th) != th.Text {
		t.Error("unknown classes should use the text color")
	}
}

func lines(n int) func(int) (string, bool) {
	return func(i int) (string, bool) { return fmt.Sprintf("<i class=k>line</i> %d", i+1), true }
}

func TestRenderViewportOnly(t *testing.T) {
	th := theme.Mocha()
	calls := 0
	p := Params{Width: 40, Height: 5, Total: 1_000_000, Scroll: 500, Cursor: 502, Line: func(i int) (string, bool) {
		calls++
		return fmt.Sprintf("<i class=k>x</i> %d", i+1), true
	}}
	rows := Render(p, th)
	if len(rows) != 5 || calls != 5 {
		t.Fatalf("rows=%d calls=%d", len(rows), calls)
	}
	for i, r := range rows {
		if w := ansi.StringWidth(r); w != 40 {
			t.Errorf("row %d width %d", i, w)
		}
	}
	if got := ansi.Strip(rows[0]); !strings.HasPrefix(got, "     501 x 501") {
		t.Errorf("first row = %q", got)
	}
	if GutterWidth(1_000_000) != 9 || GutterWidth(0) != 3 {
		t.Errorf("gutter widths: %d %d", GutterWidth(1_000_000), GutterWidth(0))
	}
}

func TestRenderStatesAndTail(t *testing.T) {
	th := theme.Mocha()
	p := Params{Width: 30, Height: 6, Total: 4, Cursor: 1, Sel: true, SelLo: 2, SelHi: 3, Line: func(i int) (string, bool) {
		if i == 3 {
			return "", false
		}
		return "a\tb", true
	}}
	rows := Render(p, th)
	if got := ansi.Strip(rows[0]); !strings.Contains(got, "a   b") { // tab to the next stop
		t.Errorf("tab not expanded: %q", got)
	}
	if got := ansi.Strip(rows[3]); !strings.Contains(got, "…") {
		t.Errorf("unloaded line should show a placeholder: %q", got)
	}
	if got := strings.TrimSpace(ansi.Strip(rows[5])); got != "" {
		t.Errorf("rows past the end should be blank: %q", got)
	}
	if rows[1] == rows[0] || rows[2] == rows[0] {
		t.Error("cursor and selection rows should be styled differently")
	}
}

func TestRenderDropsControlCharacters(t *testing.T) {
	th := theme.Mocha()
	rows := Render(Params{Width: 40, Height: 1, Total: 1, Cursor: -1, Line: func(int) (string, bool) {
		return "x\x1b[31mFAIL\x1b[0m\r\x0edone\x7f\u009b\tend", true
	}}, th)
	r := rows[0]
	for _, c := range []string{"\x1b[31mFAIL", "\r", "\x0e", "\x7f", "\u009b"} {
		if strings.Contains(r, c) {
			t.Errorf("row holds %q from the file: %q", c, r)
		}
	}
	if got := ansi.Strip(r); !strings.Contains(got, "x[31mFAIL[0mdone    end") {
		t.Errorf("row = %q", got)
	}
	if w := ansi.StringWidth(r); w != 40 {
		t.Errorf("row width %d, want 40", w)
	}
}

func TestRenderTruncatesLongAndWideLines(t *testing.T) {
	th := theme.Mocha()
	long := strings.Repeat("abcdefghij", 20)
	rows := Render(Params{Width: 24, Height: 2, Total: 2, Cursor: -1, Line: func(i int) (string, bool) {
		if i == 0 {
			return "<i class=s>" + long + "</i>", true
		}
		return "日本語日本語日本語日本語日本語日本語", true
	}}, th)
	for i, r := range rows {
		if w := ansi.StringWidth(r); w != 24 {
			t.Errorf("row %d width %d: %q", i, w, ansi.Strip(r))
		}
	}
	if got := ansi.Strip(rows[0]); !strings.HasSuffix(got, "…") {
		t.Errorf("cut line should end with an ellipsis: %q", got)
	}
	// A pane narrower than its own gutter must not overflow.
	for _, r := range Render(Params{Width: 3, Height: 1, Total: 100000, Cursor: -1, Line: lines(1)}, th) {
		if ansi.StringWidth(r) > 3 {
			t.Errorf("overflow: %q", ansi.Strip(r))
		}
	}
	if got := lineBody(nil, 0, th.Base, th, [2]int{}); got != "" {
		t.Errorf("zero width = %q", got)
	}
}

func TestLocate(t *testing.T) {
	p := Params{Height: 4, Total: 10, Scroll: 8}
	if i, ok := Locate(p, 1); !ok || i != 9 {
		t.Errorf("Locate(1) = %d, %v", i, ok)
	}
	for _, y := range []int{-1, 2, 4} {
		if _, ok := Locate(p, y); ok {
			t.Errorf("Locate(%d) should miss", y)
		}
	}
}

func BenchmarkRender(b *testing.B) {
	th := theme.Mocha()
	p := Params{Width: 120, Height: 50, Total: 200000, Scroll: 90000, Cursor: 90010, Line: func(i int) (string, bool) {
		return `<i class=k>func</i> <i class=nf>handle</i>(w http.ResponseWriter, r *http.Request) { <i class=c>// comment</i>`, true
	}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Render(p, th)
	}
}

func BenchmarkParse(b *testing.B) {
	line := `<i class=k>func</i> <i class=nf>handle</i>(w http.ResponseWriter, r *http.Request) { <i class=c>// comment</i>`
	for i := 0; i < b.N; i++ {
		_ = Parse(line)
	}
}
