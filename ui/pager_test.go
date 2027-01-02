package ui

import (
	"strings"
	"testing"
)

func TestGlamourRenderTextSizing(t *testing.T) {
	t.Setenv("GLOW_TEXT_SIZING", "on")

	common := &commonModel{
		cfg: Config{
			GlamourEnabled:  true,
			GlamourStyle:    "dark",
			GlamourMaxWidth: 80,
		},
		styles: newStyles(true),
		width:  80,
		height: 24,
	}
	m := newPagerModel(common)
	m.currentDocument = markdown{Note: "test.md"}
	m.setSize(80, 24)

	out, _, err := glamourRender(m, "# Hello\n\n## World\n", false)
	if err != nil {
		t.Fatal(err)
	}
	// The dark style's H1 has a background color, which renders broken when
	// scaled, so it is left at normal size.
	if strings.Contains(out, "\x1b]66;s=3;") {
		t.Errorf("expected H1 with background to not be scaled, got %q", out)
	}
	if !strings.Contains(out, "Hello") {
		t.Errorf("expected H1 text in pager output, got %q", out)
	}
	if !strings.Contains(out, "\x1b]66;s=2;World\x1b\\") {
		t.Errorf("expected H2 at 2x scale in pager output, got %q", out)
	}
	if strings.Contains(out, "\x1b]6666;") {
		t.Errorf("expected no leftover markers in pager output, got %q", out)
	}
}

func TestIsRemoteURL(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"http://example.com/a.png", true},
		{"https://example.com/a.png", true},
		{"HTTP://example.com/a.png", true},
		{"HTTPS://example.com/a.png", true},
		{"Http://example.com/a.png", true},
		{"./local.png", false},
		{"ftp://example.com/a.png", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isRemoteURL(tc.url); got != tc.want {
			t.Errorf("isRemoteURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}
