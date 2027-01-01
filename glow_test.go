package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"charm.land/glow/v3/ui"
	"github.com/caarlos0/env/v11"
	"github.com/spf13/cobra"
)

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

// TestHyperlinksInPipedOutput checks that the notty style writes no escape
// sequences when the output is not a terminal, and that URLs stay visible.
func TestHyperlinksInPipedOutput(t *testing.T) {
	oldStyle, oldWidth, oldPager, oldTUI, oldImages := style, width, pager, tui, images
	t.Cleanup(func() {
		style, width, pager, tui, images = oldStyle, oldWidth, oldPager, oldTUI, oldImages
	})
	width, pager, tui, images = 80, false, false, false
	t.Setenv("GLOW_TEXT_SIZING", "off")

	const doc = `[link](https://example.com/link)

![image](https://example.com/image.png)

| table |
| --- |
| [cell](https://example.com/cell) |
`
	urls := []string{
		"https://example.com/link",
		"https://example.com/image.png",
		"https://example.com/cell",
	}

	tt := []struct {
		name        string
		style       string
		termProgram string
		escapes     bool
	}{
		{"notty", "notty", "Apple_Terminal", false},
		{"notty in a terminal with hyperlink support", "notty", "WezTerm", false},
		{"explicit style", "dark", "Apple_Terminal", true},
	}
	for _, v := range tt {
		t.Run(v.name, func(t *testing.T) {
			t.Setenv("TERM_PROGRAM", v.termProgram)
			style = v.style

			var buf bytes.Buffer
			src := &source{reader: io.NopCloser(strings.NewReader(doc))}
			if err := executeCLI(&cobra.Command{}, src, &buf); err != nil {
				t.Fatal(err)
			}
			out := buf.String()

			if v.escapes {
				if !strings.Contains(out, "\x1b]8;") {
					t.Errorf("expected hyperlink sequences, got %q", out)
				}
				return
			}
			if strings.Contains(out, "\x1b") {
				t.Errorf("expected no escape sequences, got %q", out)
			}
			for _, u := range urls {
				if strings.Count(out, u) != 1 {
					t.Errorf("expected %s once, got %q", u, out)
				}
			}
		})
	}
}
