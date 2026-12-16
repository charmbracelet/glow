package ui

import (
	"image/color"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestIsDarkColorFGBG(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "empty", value: "", want: true},
		{name: "light bright white", value: "0;15", want: false},
		{name: "light white", value: "0;7", want: false},
		{name: "light three-field", value: "0;default;15", want: false},
		{name: "light bright color", value: "0;14", want: false},
		{name: "light with trailing space", value: "0;15 ", want: false},
		{name: "dark black", value: "15;0", want: true},
		{name: "dark bright black", value: "15;8", want: true},
		{name: "dark standard color", value: "15;4", want: true},
		{name: "dark three-field", value: "15;default;0", want: true},
		{name: "missing separator", value: "15", want: true},
		{name: "non-numeric background", value: "0;default", want: true},
		{name: "empty background", value: "0;", want: true},
		{name: "out-of-range background", value: "0;99", want: true},
		{name: "negative background", value: "0;-1", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := isDarkColorFGBG(tt.value); got != tt.want {
				t.Errorf("isDarkColorFGBG(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

func TestNewModelHonorsColorFGBG(t *testing.T) {
	t.Setenv("COLORFGBG", "0;15")

	m := newModel(Config{}, "# hello").(model)
	light := newStyles(false)
	dark := newStyles(true)

	got := m.common.styles.statusBarHelpStyle(" ? Help ")
	if want := light.statusBarHelpStyle(" ? Help "); got != want {
		t.Errorf("initial statusBarHelpStyle with COLORFGBG=0;15 = %q, want light %q", got, want)
	}

	// A terminal OSC 11 reply must still supersede the COLORFGBG fallback.
	updated, _ := m.Update(tea.BackgroundColorMsg{Color: color.RGBA{R: 0x10, G: 0x0f, B: 0x0f, A: 0xff}})
	m = updated.(model)
	got = m.common.styles.statusBarHelpStyle(" ? Help ")
	if want := dark.statusBarHelpStyle(" ? Help "); got != want {
		t.Errorf("statusBarHelpStyle after dark BackgroundColorMsg = %q, want dark %q", got, want)
	}
}
