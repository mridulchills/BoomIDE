package herdr

import (
	"errors"
	"strings"
	"testing"

	"px0/internal/tui/selection"
)

var sel = selection.Selection{Path: "a.go", StartLine: 2, EndLine: 3, Text: "one\ntwo"}

func TestSinkSendsPasteToOriginWithoutEnter(t *testing.T) {
	f := &Fake{}
	if err := NewSink(f, "w1:p1").Send(sel, "nit: rename"); err != nil {
		t.Fatal(err)
	}
	got := f.Texts["w1:p1"]
	want := "\x1b[200~a.go:2-3\n```\none\ntwo\n```\nnit: rename\x1b[201~"
	if len(got) != 1 || got[0] != want {
		t.Fatalf("typed %q, want %q", got, want)
	}
	if strings.Contains(got[0], "\r") {
		t.Error("the message must not press Enter")
	}
	if len(f.Calls) != 1 {
		t.Errorf("calls = %v, want a single send-text", f.Calls)
	}
}

func TestSinkErrors(t *testing.T) {
	big := selection.Selection{Path: "a.go", StartLine: 1, EndLine: 1, Text: strings.Repeat("x", maxMessage)}
	tests := []struct {
		name   string
		sink   *Sink
		sel    selection.Selection
		want   string
		is     error
		sentTo int
	}{
		{"nothing selected", NewSink(&Fake{}, "w1:p1"), selection.Selection{}, "nothing selected", nil, 0},
		{"started outside herdr", NewSink(&Fake{}, ""), sel, "", ErrNoOrigin, 0},
		{"no client", NewSink(nil, "w1:p1"), sel, "", ErrNoOrigin, 0},
		{"too large", NewSink(&Fake{}, "w1:p1"), big, "selection too large", nil, 0},
		{"origin gone", NewSink(&Fake{Err: map[string]error{"SendText": &Error{Code: CodePaneNotFound}}}, "w1:p1"), sel, "agent pane w1:p1 is gone", nil, 1},
		{"other failure", NewSink(&Fake{Err: map[string]error{"SendText": errors.New("boom")}}, "w1:p1"), sel, "send to agent pane w1:p1: boom", nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.sink.Send(tt.sel, "")
			if err == nil {
				t.Fatal("expected an error")
			}
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("err = %v, want %v", err, tt.is)
			}
			if tt.want != "" && !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %q, want it to contain %q", err, tt.want)
			}
			if f, ok := tt.sink.c.(*Fake); ok && len(f.Calls) != tt.sentTo {
				t.Errorf("calls = %v, want %d", f.Calls, tt.sentTo)
			}
		})
	}
}

func BenchmarkSinkSend(b *testing.B) {
	s := NewSink(&Fake{}, "w1:p1")
	for b.Loop() {
		_ = s.Send(sel, "comment")
	}
}
