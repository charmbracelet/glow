package utils

import (
	"strings"
	"testing"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/styles"
)

func TestWrapCodeBlockPreservesLiteralFences(t *testing.T) {
	const source = "fixture = \"\"\"\n```python\nprint('literal')\n```\n````markdown\n## Literal heading\n````\n\"\"\""

	for _, ending := range []struct {
		name, newline string
	}{
		{"with final newline", "\n"},
		{"without final newline", ""},
	} {
		t.Run(ending.name, func(t *testing.T) {
			renderer, err := glamour.NewTermRenderer(GlamourStyle(styles.NoTTYStyle, true), glamour.WithWordWrap(0))
			if err != nil {
				t.Fatal(err)
			}
			rendered, err := renderer.Render(WrapCodeBlock(source+ending.newline, ".py"))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(rendered, "\n")
			for i := range lines {
				lines[i] = strings.TrimSpace(lines[i])
			}
			if got := strings.TrimSpace(strings.Join(lines, "\n")); got != source {
				t.Errorf("rendered code = %q, want %q", got, source)
			}
		})
	}
}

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
