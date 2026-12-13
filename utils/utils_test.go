package utils

import "testing"

func TestHyperlinksEnabled(t *testing.T) {
	tmux := []string{"TERM_PROGRAM=tmux", "TERM=tmux-256color"}
	kitty := []string{"TERM_PROGRAM=kitty"}
	apple := []string{"TERM_PROGRAM=Apple_Terminal"}
	for _, tc := range []struct {
		setting string
		env     []string
		want    bool
	}{
		{HyperlinksAuto, tmux, false},  // tmux hides the outer terminal
		{HyperlinksAuto, kitty, true},  // detected
		{HyperlinksAlways, tmux, true}, // forced on
		{HyperlinksAlways, apple, true},
		{HyperlinksNever, kitty, false}, // forced off
		{"", kitty, true},               // unset behaves as auto
		// FORCE_HYPERLINK (supports-hyperlinks convention) overrides detection in auto only.
		{HyperlinksAuto, append(tmux, "FORCE_HYPERLINK=1"), true},
		{HyperlinksAuto, append(kitty, "FORCE_HYPERLINK=0"), false},
		{HyperlinksAuto, append(tmux, "FORCE_HYPERLINK="), true},
		{HyperlinksAuto, append(apple, "FORCE_HYPERLINK=1"), true},
		{HyperlinksNever, append(kitty, "FORCE_HYPERLINK=1"), false},
		{HyperlinksAlways, append(tmux, "FORCE_HYPERLINK=0"), true},
	} {
		if got := HyperlinksEnabled(tc.setting, tc.env); got != tc.want {
			t.Errorf("HyperlinksEnabled(%q, %v) = %v, want %v", tc.setting, tc.env, got, tc.want)
		}
	}
}
