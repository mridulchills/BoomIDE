package selection

import "testing"

func TestSelection(t *testing.T) {
	s := Selection{Path: "a/b.go", Side: New, StartLine: 10, EndLine: 14, Text: "x"}
	if s.Empty() || s.Lines() != 5 || s.Ref() != "a/b.go:10-14" {
		t.Errorf("multi = %v %d %q", s.Empty(), s.Lines(), s.Ref())
	}
	one := Selection{Path: "a.go", StartLine: 7, EndLine: 7}
	if one.Ref() != "a.go:7" || one.Lines() != 1 {
		t.Errorf("single = %q %d", one.Ref(), one.Lines())
	}
	for _, e := range []Selection{{}, {Path: "p"}, {Path: "p", StartLine: 5, EndLine: 3}} {
		if !e.Empty() || e.Lines() != 0 || e.Ref() != "" {
			t.Errorf("%+v should be empty", e)
		}
	}
	file := Selection{Path: "a.go", FileOnly: true}
	if file.Empty() || file.Lines() != 0 || file.Ref() != "a.go" || !(Selection{FileOnly: true}).Empty() {
		t.Errorf("file-only = %v %d %q", file.Empty(), file.Lines(), file.Ref())
	}
	if New.String() != "new" || Old.String() != "old" {
		t.Error("Side.String")
	}
}

func TestNoop(t *testing.T) {
	var s Sink = Noop{}
	if err := s.Send(Selection{Path: "a", StartLine: 1, EndLine: 1}, "note"); err != nil {
		t.Errorf("Noop.Send = %v", err)
	}
}

func BenchmarkRef(b *testing.B) {
	s := Selection{Path: "internal/tui/app/app.go", StartLine: 120, EndLine: 187}
	for i := 0; i < b.N; i++ {
		_ = s.Ref()
	}
}
