package main

import (
	"path/filepath"
	"testing"

	"charm.land/glow/v3/ui"
	"charm.land/glow/v3/utils"
	"github.com/caarlos0/env/v11"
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

// TestTUIArgs checks that local files pass raw bytes to the TUI so the pager
// does not double-wrap code files, while remote URLs keep wrapped content.
func TestTUIArgs(t *testing.T) {
	const (
		code = "package main\nfunc main() {}\n"
		md   = "# Hello\n"
	)
	localCode := filepath.Join("dir", "main.go")
	localMD := filepath.Join("dir", "README.md")

	tests := []struct {
		name        string
		srcURL      string
		raw         string
		wantPath    string
		wantContent string
	}{
		{"local code", localCode, code, localCode, code},
		{"windows local code", `C:\repo\main.go`, code, `C:\repo\main.go`, code},
		{"local markdown", localMD, md, localMD, md},
		{"remote markdown", "https://example.com/README.md", md, "", md},
		{"remote code url", "https://example.com/main.go", code, "", utils.WrapCodeBlock(code, ".go")},
		{"stdin", "", md, "", md},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			content := tc.raw
			if !utils.IsMarkdownFile(tc.srcURL) {
				content = utils.WrapCodeBlock(tc.raw, filepath.Ext(tc.srcURL))
			}
			gotPath, gotContent := tuiArgs(tc.srcURL, []byte(tc.raw), content)
			if gotPath != tc.wantPath || gotContent != tc.wantContent {
				t.Errorf("tuiArgs(%q) = (%q, %q), want (%q, %q)",
					tc.srcURL, gotPath, gotContent, tc.wantPath, tc.wantContent)
			}
		})
	}
}
