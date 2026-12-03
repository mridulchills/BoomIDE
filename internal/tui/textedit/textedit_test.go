package textedit

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"px0/internal/tui/theme"
)

func TestTypingAndNewlines(t *testing.T) {
	e := New("")
	e.Insert("fix: thing")
	e.Press("enter")
	e.Press("enter")
	e.Insert("body\there\x1b")
	if got, want := e.Text(), "fix: thing\n\nbody    here"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	if e.Empty() {
		t.Error("not empty")
	}
}

func TestEditingKeys(t *testing.T) {
	e := New("abc\ndef")
	e.Press("up")    // row 0 col 3
	e.Press("left")  // col 2
	e.Press("left")  // col 1
	e.Insert("X")    // aXbc
	e.Press("home")  // col 0
	e.Press("right") // col 1
	e.Press("delete")
	if got := e.Text(); got != "abc\ndef" {
		t.Errorf("after delete = %q", got)
	}
	e.Press("end")
	e.Press("delete") // joins the next line
	if got := e.Text(); got != "abcdef" {
		t.Errorf("join by delete = %q", got)
	}
	e.Press("backspace")
	e.Press("left")
	e.Press("left")
	e.Press("left")
	e.Press("left")
	e.Press("left")
	e.Press("left")
	e.Press("left") // clamps at the start
	e.Press("backspace")
	if got := e.Text(); got != "abdef" {
		t.Errorf("backspace = %q", got)
	}
	e = New("a\nb")
	e.Press("home")
	e.Press("backspace") // joins up
	if got := e.Text(); got != "ab" {
		t.Errorf("join by backspace = %q", got)
	}
	e.Press("right")
	e.Press("right")
	e.Press("right")
	e.Press("down")
	e.Press("up")
	if e.Press("tab") {
		t.Error("tab is not an editing key")
	}
}

func TestRightWrapsAndDownClamps(t *testing.T) {
	e := New("ab\nc")
	e.Press("up")
	e.Press("end")
	e.Press("right") // to the next line
	e.Insert("X")
	if got := e.Text(); got != "ab\nXc" {
		t.Errorf("text = %q", got)
	}
	e.Press("up")
	e.Press("down")
	e.Press("left")
	e.Press("left") // wraps to the end of the previous line
	e.Insert("Y")
	if got := e.Text(); got != "abY\nXc" {
		t.Errorf("text = %q", got)
	}
}

func TestSetTextAndZeroValue(t *testing.T) {
	var e Editor
	e.Insert("hi")
	if e.Text() != "hi" {
		t.Errorf("zero value text = %q", e.Text())
	}
	var z Editor
	if z.Press("backspace"); z.Text() != "" || !z.Empty() {
		t.Error("zero value press")
	}
	e.SetText("a\r\nb\rc")
	if e.Text() != "a\nb\nc" {
		t.Errorf("SetText = %q", e.Text())
	}
}

func TestRender(t *testing.T) {
	th := theme.Mocha()
	e := New("hello\nworld")
	rows := e.Render(12, 4, th)
	if len(rows) != 4 {
		t.Fatalf("rows = %d", len(rows))
	}
	for i, r := range rows {
		if w := ansi.StringWidth(r); w != 12 {
			t.Errorf("row %d width %d", i, w)
		}
	}
	if !strings.Contains(ansi.Strip(rows[0]), "hello") || !strings.Contains(ansi.Strip(rows[1]), "world") {
		t.Errorf("rows = %q", rows)
	}
	// A long line scrolls horizontally to keep the cursor in view; more lines
	// than rows scroll vertically.
	e = New(strings.Repeat("x", 40) + "\n1\n2\n3\n4")
	rows = e.Render(10, 2, th)
	if got := ansi.Strip(rows[1]); !strings.HasPrefix(got, "4") {
		t.Errorf("vertical scroll rows = %q", rows)
	}
	e.Press("up")
	e.Press("up")
	e.Press("up")
	e.Press("up")
	e.Press("end")
	rows = e.Render(10, 2, th)
	if got := ansi.Strip(rows[0]); !strings.HasSuffix(strings.TrimRight(got, " "), "x") {
		t.Errorf("horizontal scroll rows = %q", rows)
	}
	if e.Render(0, 3, th) != nil || e.Render(5, 0, th) != nil {
		t.Error("zero size renders nothing")
	}
}

func BenchmarkRender(b *testing.B) {
	th := theme.Mocha()
	e := New(strings.Repeat("a commit message line that is fairly long\n", 30))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.Render(72, 10, th)
	}
}

func BenchmarkInsert(b *testing.B) {
	e := New("")
	for i := 0; i < b.N; i++ {
		e.Insert("x")
		if i%60 == 59 {
			e.Insert("\n")
		}
	}
}
