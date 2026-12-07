// Package theme holds the terminal UI's colors: the Catppuccin Mocha palette
// (the one the herdr setup uses) and the diff tints derived from it.
package theme

import (
	"fmt"
	"image/color"

	"charm.land/lipgloss/v2"
)

// Theme is a palette plus the colors the views need.
type Theme struct {
	Name string

	// Base palette.
	Base, Mantle, Crust       color.Color
	Text, Subtext, Overlay    color.Color
	Surface0, Surface1        color.Color
	Surface2                  color.Color
	Red, Green, Yellow, Blue  color.Color
	Mauve, Peach, Teal, Sky   color.Color
	Lavender, Pink, Rosewater color.Color

	// Diff tints: a faint wash for whole lines, a stronger one for the words
	// that changed inside them.
	AddBg, AddEmphBg color.Color
	DelBg, DelEmphBg color.Color
	HunkBg           color.Color // hunk header rows
	SelectBg         color.Color // selected diff rows
	CursorBg         color.Color // the diff or list cursor row
	GutterFg         color.Color // line numbers
}

// RGB returns an opaque color from 0xRRGGBB.
func RGB(hex uint32) color.Color {
	return color.RGBA{R: uint8(hex >> 16), G: uint8(hex >> 8), B: uint8(hex), A: 0xff}
}

// Blend mixes b into a: t=0 gives a, t=1 gives b.
func Blend(a, b color.Color, t float64) color.Color {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	mix := func(x, y uint32) uint8 {
		return uint8((float64(x>>8)*(1-t) + float64(y>>8)*t) + 0.5)
	}
	return color.RGBA{R: mix(ar, br), G: mix(ag, bg), B: mix(ab, bb), A: 0xff}
}

// Hex formats c as #rrggbb.
func Hex(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

// Mocha returns the Catppuccin Mocha theme.
func Mocha() Theme {
	t := Theme{
		Name:      "catppuccin-mocha",
		Base:      RGB(0x1e1e2e),
		Mantle:    RGB(0x181825),
		Crust:     RGB(0x11111b),
		Text:      RGB(0xcdd6f4),
		Subtext:   RGB(0xa6adc8),
		Overlay:   RGB(0x6c7086),
		Surface0:  RGB(0x313244),
		Surface1:  RGB(0x45475a),
		Surface2:  RGB(0x585b70),
		Red:       RGB(0xf38ba8),
		Green:     RGB(0xa6e3a1),
		Yellow:    RGB(0xf9e2af),
		Blue:      RGB(0x89b4fa),
		Mauve:     RGB(0xcba6f7),
		Peach:     RGB(0xfab387),
		Teal:      RGB(0x94e2d5),
		Sky:       RGB(0x89dceb),
		Lavender:  RGB(0xb4befe),
		Pink:      RGB(0xf5c2e7),
		Rosewater: RGB(0xf5e0dc),
	}
	t.AddBg = Blend(t.Base, t.Green, 0.16)
	t.AddEmphBg = Blend(t.Base, t.Green, 0.42)
	t.DelBg = Blend(t.Base, t.Red, 0.16)
	t.DelEmphBg = Blend(t.Base, t.Red, 0.42)
	t.HunkBg = Blend(t.Base, t.Blue, 0.14)
	t.SelectBg = Blend(t.Base, t.Mauve, 0.34)
	t.CursorBg = t.Surface0
	t.GutterFg = t.Overlay
	return t
}

// Paint renders s with the given colors; a nil color leaves that side to the
// terminal.
func Paint(s string, fg, bg color.Color, bold bool) string {
	return paint(s, fg, bg, bold)
}

// PaintUnderline is Paint with an underline, for text that can be clicked. It
// asks for the underline itself rather than through lipgloss, which styles an
// underlined string one character at a time.
func PaintUnderline(s string, fg, bg color.Color, bold bool) string {
	return "\x1b[4m" + Paint(s, fg, bg, bold)
}

func paint(s string, fg, bg color.Color, bold bool) string {
	st := lipgloss.NewStyle()
	if fg != nil {
		st = st.Foreground(fg)
	}
	if bg != nil {
		st = st.Background(bg)
	}
	if bold {
		st = st.Bold(true)
	}
	return st.Render(s)
}
