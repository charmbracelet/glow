package main

import (
	"io"
	"strings"
	"testing"

	"charm.land/glow/v3/ui"
	"github.com/caarlos0/env/v11"
	"github.com/spf13/cobra"
)

func TestRemoteMarkdownLinks(t *testing.T) {
	oldPager, oldTUI, oldImages, oldStyle, oldWidth := pager, tui, images, style, width
	t.Cleanup(func() {
		pager, tui, images, style, width = oldPager, oldTUI, oldImages, oldStyle, oldWidth
	})
	pager, tui, images, style, width = false, false, false, "notty", 120

	for _, document := range []string{
		"https://example.org/docs/guide.md",
		"https://example.org/docs/guide.md?ref=main",
	} {
		src := &source{
			URL:    document,
			reader: io.NopCloser(strings.NewReader("[intro](#intro)\n\n[next](next.md)\n\n![logo](img/logo.png)")),
		}
		var out strings.Builder
		if err := executeCLI(&cobra.Command{}, src, &out); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			document + "#intro",
			"https://example.org/docs/next.md",
			"https://example.org/docs/img/logo.png",
		} {
			if !strings.Contains(out.String(), want) || strings.Contains(out.String(), want+"?") {
				t.Errorf("rendering %s: expected %q in output %q", document, want, out.String())
			}
		}
	}
}

func TestGlowFlags(t *testing.T) {
	tt := []struct {
		args  []string
		check func() bool
	}{
		{
			args: []string{"-p"},
			check: func() bool {
				return pager
			},
		},
		{
			args: []string{"-s", "light"},
			check: func() bool {
				return style == "light"
			},
		},
		{
			args: []string{"-w", "40"},
			check: func() bool {
				return width == 40
			},
		},
	}

	for _, v := range tt {
		err := rootCmd.ParseFlags(v.args)
		if err != nil {
			t.Fatal(err)
		}
		if !v.check() {
			t.Errorf("Parsing flag failed: %s", v.args)
		}
	}
}

// TestLoadRemoteImagesEnv checks the environment variable that enables
// loading remote images.
func TestLoadRemoteImagesEnv(t *testing.T) {
	t.Setenv("GLOW_LOAD_REMOTE_IMAGES", "false")
	cfg, err := env.ParseAs[ui.Config]()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LoadRemoteImages {
		t.Error("expected remote image loading to be disabled by default")
	}

	t.Setenv("GLOW_LOAD_REMOTE_IMAGES", "true")
	cfg, err = env.ParseAs[ui.Config]()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LoadRemoteImages {
		t.Error("expected GLOW_LOAD_REMOTE_IMAGES to enable remote image loading")
	}
}
