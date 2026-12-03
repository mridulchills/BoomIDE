package theme

import (
	"image/color"
	"strings"
	"testing"
)

func TestHexAndRGB(t *testing.T) {
	if got := Hex(RGB(0x1e1e2e)); got != "#1e1e2e" {
		t.Errorf("Hex = %q", got)
	}
}

func TestBlend(t *testing.T) {
	a, b := RGB(0x000000), RGB(0xffffff)
	if got := Hex(Blend(a, b, 0)); got != "#000000" {
		t.Errorf("t=0: %s", got)
	}
	if got := Hex(Blend(a, b, 1)); got != "#ffffff" {
		t.Errorf("t=1: %s", got)
	}
	if got := Hex(Blend(a, b, 0.5)); got != "#808080" {
		t.Errorf("t=.5: %s", got)
	}
}

func TestMochaPalette(t *testing.T) {
	m := Mocha()
	for name, c := range map[string]color.Color{"base": m.Base, "text": m.Text, "red": m.Red, "green": m.Green, "mauve": m.Mauve, "lavender": m.Lavender} {
		want := map[string]string{"base": "#1e1e2e", "text": "#cdd6f4", "red": "#f38ba8", "green": "#a6e3a1", "mauve": "#cba6f7", "lavender": "#b4befe"}[name]
		if Hex(c) != want {
			t.Errorf("%s = %s, want %s", name, Hex(c), want)
		}
	}
	// Tints: added is greener than base, removed is redder, and the word-level
	// emphasis is stronger than the line wash.
	gr := func(c color.Color) (r, g, b uint32) { r, g, b, _ = c.RGBA(); return r >> 8, g >> 8, b >> 8 }
	_, bg, _ := gr(m.Base)
	_, ag, _ := gr(m.AddBg)
	_, eg, _ := gr(m.AddEmphBg)
	if !(ag > bg && eg > ag) {
		t.Errorf("add tints not graded: base %d wash %d emph %d", bg, ag, eg)
	}
	br, _, _ := gr(m.Base)
	dr, _, _ := gr(m.DelBg)
	er, _, _ := gr(m.DelEmphBg)
	if !(dr > br && er > dr) {
		t.Errorf("del tints not graded: base %d wash %d emph %d", br, dr, er)
	}
}

func TestPaint(t *testing.T) {
	m := Mocha()
	out := Paint("hi", m.Red, m.Base, true)
	if !strings.Contains(out, "hi") || !strings.Contains(out, "\x1b[") {
		t.Errorf("Paint = %q", out)
	}
	if plain := Paint("hi", nil, nil, false); !strings.Contains(plain, "hi") {
		t.Errorf("plain = %q", plain)
	}
}

func BenchmarkPaint(b *testing.B) {
	m := Mocha()
	for i := 0; i < b.N; i++ {
		Paint("some text", m.Text, m.AddBg, false)
	}
}

func BenchmarkBlend(b *testing.B) {
	m := Mocha()
	for i := 0; i < b.N; i++ {
		Blend(m.Base, m.Green, 0.3)
	}
}
