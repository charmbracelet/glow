package utils

import "testing"

func TestSupportsHyperlinks(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want bool
	}{
		{"empty", nil, false},
		{"unknown terminal", []string{"TERM_PROGRAM=unknown"}, false},
		{"apple terminal", []string{"TERM_PROGRAM=Apple_Terminal"}, false},
		{"iterm", []string{"TERM_PROGRAM=iTerm.app"}, true},
		{"wezterm", []string{"TERM_PROGRAM=WezTerm"}, true},
		{"ghostty", []string{"TERM_PROGRAM=ghostty"}, true},
		{"rio", []string{"TERM_PROGRAM=rio"}, true},
		{"windows terminal", []string{"WT_SESSION=1"}, true},
		{"konsole", []string{"KONSOLE_VERSION=230800"}, true},
		{"vte", []string{"VTE_VERSION=7600"}, true},
		{"kitty term", []string{"TERM=xterm-kitty"}, true},
		{"plain xterm", []string{"TERM=xterm-256color"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SupportsHyperlinks(tt.env); got != tt.want {
				t.Errorf("SupportsHyperlinks(%q) = %v, want %v", tt.env, got, tt.want)
			}
		})
	}
}
