package utils

import "testing"

func TestSupportsHyperlinks(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want bool
	}{
		{"rio", []string{"TERM_PROGRAM=rio"}, true},
		{"rex", []string{"TERM_PROGRAM=rex"}, true},
		{"witty", []string{"TERM_PROGRAM=witty"}, true},
		{"wezterm", []string{"TERM_PROGRAM=WezTerm"}, true},
		{"windows terminal", []string{"WT_SESSION=1"}, true},
		{"konsole", []string{"KONSOLE_VERSION=1"}, true},
		{"vte", []string{"VTE_VERSION=1"}, true},
		{"apple terminal opt-out", []string{"TERM_PROGRAM=Apple_Terminal"}, false},
		{"unknown terminal", []string{"TERM_PROGRAM=unknown"}, false},
		{"empty env", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SupportsHyperlinks(tt.env); got != tt.want {
				t.Errorf("SupportsHyperlinks(%v) = %v, want %v", tt.env, got, tt.want)
			}
		})
	}
}
