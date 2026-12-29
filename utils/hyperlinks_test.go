package utils

import "testing"

func TestHyperlinkDetection(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want bool
	}{
		{"iTerm2", []string{"TERM_PROGRAM=iTerm.app"}, true},
		{"WezTerm", []string{"TERM_PROGRAM=WezTerm"}, true},
		{"kitty", []string{"TERM_PROGRAM=kitty"}, true},
		{"Alacritty", []string{"TERM_PROGRAM=alacritty"}, true},
		{"Hyper", []string{"TERM_PROGRAM=Hyper"}, true},
		{"Ghostty", []string{"TERM_PROGRAM=ghostty"}, true},
		{"Rex", []string{"TERM_PROGRAM=rex"}, true},
		{"VS Code", []string{"TERM_PROGRAM=vscode"}, true},
		{"Tabby", []string{"TERM_PROGRAM=Tabby"}, true},
		{"Windows Terminal", []string{"WT_SESSION=1"}, true},
		{"Konsole", []string{"KONSOLE_VERSION=240800"}, true},
		{"VTE", []string{"VTE_VERSION=7600"}, true},
		{"kitty via TERM", []string{"TERM=xterm-kitty"}, true},
		{"Apple Terminal", []string{"TERM_PROGRAM=Apple_Terminal", "TERM=xterm-256color"}, false},
		{"Apple Terminal with inherited VTE hint", []string{"TERM_PROGRAM=Apple_Terminal", "VTE_VERSION=7600"}, false},
		{"empty environment", nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SupportsHyperlinks(tt.env); got != tt.want {
				t.Errorf("SupportsHyperlinks(%q) = %t, want %t", tt.env, got, tt.want)
			}
		})
	}
}
