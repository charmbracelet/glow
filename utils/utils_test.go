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

func TestStripHyperlinks(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"terminated by BEL", "a \x1b]8;id=1;https://example.com\x07link\x1b]8;;\x07 b", "a link b"},
		{"terminated by ST", "a \x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\ b", "a link b"},
		{"other sequences", "\x1b[1mbold\x1b[m \x1b]66;s=2;big\x1b\\", "\x1b[1mbold\x1b[m \x1b]66;s=2;big\x1b\\"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StripHyperlinks(tt.in); got != tt.want {
				t.Errorf("StripHyperlinks(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
