package utils

import (
	"strings"
	"sync"
	"testing"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/styles"
)

func renderPlainAndSized(t *testing.T, markdown string, wordWrap int) (string, string) {
	t.Helper()

	cfg := styles.DarkStyleConfig
	// Headings with a background are not scaled, so drop the dark style's
	// H1 background to exercise H1 scaling.
	cfg.H1.BackgroundColor = nil

	r, err := glamour.NewTermRenderer(
		glamour.WithStyles(cfg),
		glamour.WithWordWrap(wordWrap),
	)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := r.Render(markdown)
	if err != nil {
		t.Fatal(err)
	}

	AddHeadingSizeMarkers(&cfg)
	r, err = glamour.NewTermRenderer(
		glamour.WithStyles(cfg),
		glamour.WithWordWrap(wordWrap),
	)
	if err != nil {
		t.Fatal(err)
	}
	marked, err := r.Render(markdown)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(marked, markerPrefix) {
		t.Fatal("rendered output does not contain heading markers")
	}

	return plain, ApplyTextSizing(marked)
}

func TestAddHeadingSizeMarkersSkipsBackground(t *testing.T) {
	cfg := styles.DarkStyleConfig
	AddHeadingSizeMarkers(&cfg)

	if strings.Contains(cfg.H1.Prefix, markerPrefix) || strings.Contains(cfg.H1.Suffix, markerPrefix) {
		t.Errorf("expected H1 with background color to be left unmarked, got %q/%q", cfg.H1.Prefix, cfg.H1.Suffix)
	}
	if !strings.HasPrefix(cfg.H2.Prefix, markerOpen(2)) {
		t.Errorf("expected H2 to be marked, got %q", cfg.H2.Prefix)
	}
	if !strings.HasPrefix(cfg.H3.Prefix, markerOpen(3)) {
		t.Errorf("expected H3 to be marked, got %q", cfg.H3.Prefix)
	}
}

func TestApplyTextSizingPassthrough(t *testing.T) {
	in := "hello \x1b[1mworld\x1b[0m"
	if got := ApplyTextSizing(in); got != in {
		t.Errorf("expected output unchanged, got %q", got)
	}
}

func TestApplyTextSizingMalformedMarker(t *testing.T) {
	in := "a" + markerPrefix // truncated marker at end of string
	if got := ApplyTextSizing(in); got != in {
		t.Errorf("expected malformed marker preserved verbatim, got %q", got)
	}
	in = "a" + markerPrefix + "x" // non-digit level
	if got := ApplyTextSizing(in); got != in {
		t.Errorf("expected malformed marker preserved verbatim, got %q", got)
	}
}

func TestApplyTextSizingLevels(t *testing.T) {
	_, sized := renderPlainAndSized(t, "# Hello\n\n## World\n\n### Third\n", 80)

	if !strings.Contains(sized, "\x1b]66;s=3;Hello\x1b\\") {
		t.Errorf("expected H1 text at 3x scale, got %q", sized)
	}
	if !strings.Contains(sized, "\x1b]66;s=3; \x1b\\") {
		t.Errorf("expected H1 prefix space at 3x scale, got %q", sized)
	}
	if !strings.Contains(sized, "\x1b]66;s=2;World\x1b\\") {
		t.Errorf("expected H2 text at 2x scale, got %q", sized)
	}
	if !strings.Contains(sized, "\x1b]66;s=2:n=3:d=4:w=3;Thir\x1b\\") {
		t.Errorf("expected H3 chunks at tight 1.5x scale, got %q", sized)
	}
	if !strings.Contains(sized, "\x1b]66;s=2:n=3:d=4:w=1;d\x1b\\") {
		t.Errorf("expected H3 remainder chunk at tight 1.5x scale, got %q", sized)
	}
	if strings.Contains(sized, markerPrefix) {
		t.Errorf("expected all markers to be replaced, got %q", sized)
	}
}

func TestApplyTextSizingCompensationLines(t *testing.T) {
	plain, sized := renderPlainAndSized(t, "# Hello\n\n## World\n\n### Third\n\nparagraph\n", 80)

	if diff := strings.Count(sized, "\n") - strings.Count(plain, "\n"); diff != 4 {
		t.Errorf("expected 4 extra newlines (2 for H1, 1 each for H2/H3), got %d", diff)
	}
}

func TestApplyTextSizingWrappedHeading(t *testing.T) {
	plain, sized := renderPlainAndSized(t, "# aaa bbb ccc\n\npara\n", 8)

	plainLines := strings.Split(plain, "\n")
	sizedLines := strings.Split(sized, "\n")

	plainHead := lineIndex(t, plainLines, "aaa")
	plainPara := lineIndex(t, plainLines, "para")
	sizedHead := lineIndex(t, sizedLines, "aaa")
	sizedPara := lineIndex(t, sizedLines, "para")

	headLines := plainPara - plainHead - 1
	if headLines < 2 {
		t.Fatalf("expected heading to wrap, got %d line(s)", headLines)
	}
	if got, want := sizedPara-sizedHead, headLines*3+1; got != want {
		t.Errorf("expected wrapped heading to occupy %d rows, got %d", want, got)
	}
}

func TestApplyTextSizingNestedStyles(t *testing.T) {
	_, sized := renderPlainAndSized(t, "# Hello *World*\n", 80)

	if !strings.Contains(sized, "\x1b]66;s=3;Hello \x1b\\") {
		t.Errorf("expected first chunk at 3x scale, got %q", sized)
	}
	if !strings.Contains(sized, "\x1b]66;s=3;World\x1b\\") {
		t.Errorf("expected emphasized chunk at 3x scale, got %q", sized)
	}
}

func TestDetectTextSizingEnvOverride(t *testing.T) {
	t.Setenv("TMUX", "")
	t.Setenv("GLOW_TEXT_SIZING", "off")
	if detectTextSizing() {
		t.Error("expected detection to be disabled")
	}
	t.Setenv("GLOW_TEXT_SIZING", "on")
	if !detectTextSizing() {
		t.Error("expected detection to be forced on")
	}
}

// TestDetectTextSizingTmux checks that text sizing is off inside tmux, even
// when forced on: tmux drops OSC 66 sequences along with their text.
func TestDetectTextSizingTmux(t *testing.T) {
	const tmux = "/tmp/tmux-1000/default,1234,0"
	tt := []struct {
		name   string
		env    string
		tmux   string
		expect bool
	}{
		{"forced on in tmux", "on", tmux, false},
		{"forced on (yes) in tmux", "yes", tmux, false},
		{"forced off in tmux", "off", tmux, false},
		{"auto in tmux", "", tmux, false},
		{"forced on outside tmux", "on", "", true},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GLOW_TEXT_SIZING", tc.env)
			t.Setenv("TMUX", tc.tmux)
			if got := detectTextSizing(); got != tc.expect {
				t.Errorf("detectTextSizing() with GLOW_TEXT_SIZING=%q TMUX=%q = %v, want %v",
					tc.env, tc.tmux, got, tc.expect)
			}
		})
	}
}

func TestGlamourStyleTextSizing(t *testing.T) {
	render := func(t *testing.T) string {
		t.Helper()
		r, err := glamour.NewTermRenderer(
			GlamourStyle(styles.DarkStyle, false),
			glamour.WithWordWrap(80),
		)
		if err != nil {
			t.Fatal(err)
		}
		out, err := r.Render("# Hello\n\n## World\n")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	t.Setenv("TMUX", "")
	textSizingEnabled = sync.OnceValue(detectTextSizing)
	t.Setenv("GLOW_TEXT_SIZING", "off")
	if out := render(t); strings.Contains(out, markerPrefix) {
		t.Errorf("expected no heading markers when disabled, got %q", out)
	}

	textSizingEnabled = sync.OnceValue(detectTextSizing)
	t.Setenv("GLOW_TEXT_SIZING", "on")
	out := render(t)
	if strings.Contains(out, markerOpen(1)) {
		t.Errorf("expected no H1 markers (background color), got %q", out)
	}
	if !strings.Contains(out, markerOpen(2)) {
		t.Errorf("expected H2 markers when enabled, got %q", out)
	}
	sized := ApplyTextSizing(out)
	if strings.Contains(sized, "\x1b]66;s=3;") {
		t.Errorf("expected no 3x scaling for H1, got %q", sized)
	}
	if !strings.Contains(sized, "\x1b]66;s=2;") {
		t.Errorf("expected OSC 66 sequences after ApplyTextSizing, got %q", sized)
	}
}

func TestScanEscape(t *testing.T) {
	tt := []struct{ in, want string }{
		{"\x1b[1;31mfoo", "\x1b[1;31m"},
		{"\x1b[0m", "\x1b[0m"},
		{"\x1b]66;s=2;hi\a rest", "\x1b]66;s=2;hi\a"},
		{"\x1b]6666;1\x1b\\x", "\x1b]6666;1\x1b\\"},
		{"\x1b(B", "\x1b(B"},
	}
	for _, tc := range tt {
		if got := scanEscape(tc.in); got != tc.want {
			t.Errorf("scanEscape(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func lineIndex(t *testing.T, lines []string, substr string) int {
	t.Helper()
	for i, ln := range lines {
		if strings.Contains(ln, substr) {
			return i
		}
	}
	t.Fatalf("no line contains %q", substr)
	return -1
}
