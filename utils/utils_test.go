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
		{"kitty", []string{"TERM_PROGRAM=kitty"}, true},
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
