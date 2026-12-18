package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"charm.land/glow/v3/ui"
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

// TestStdinDoesNotOverrideExplicitSource checks that a piped stdin is used
// only when glow is given no source, or the explicit "-" source. A filename
// is always the document, including when that file is missing.
func TestStdinDoesNotOverrideExplicitSource(t *testing.T) {
	t.Setenv("GLOW_TEXT_SIZING", "off")
	t.Setenv("GLOW_IMAGE_PROTOCOL", "none")

	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("requested.md", []byte("REQUESTED_FILE\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// main exits 1 when rootCmd.Execute returns an error. Silence the
	// expected missing-file error so a passing run stays quiet.
	silence := rootCmd.SilenceErrors
	rootCmd.SilenceErrors = true
	t.Cleanup(func() { rootCmd.SilenceErrors = silence })

	t.Run("file argument", func(t *testing.T) {
		out, code, err := runGlow(t, []byte("STDIN_CONTENT\n"), "requested.md")
		if err != nil || code != 0 {
			t.Fatalf("exit %d: %v\noutput: %q", code, err, out)
		}
		if !strings.Contains(out, "REQUESTED_FILE") || strings.Contains(out, "STDIN_CONTENT") {
			t.Fatalf("expected requested.md, got %q", out)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		out, code, err := runGlow(t, nil, "missing.md")
		if code == 0 || err == nil {
			t.Fatalf("expected nonzero exit for missing.md, got exit %d output %q", code, out)
		}
		if !strings.Contains(err.Error(), "missing.md") {
			t.Fatalf("expected an open error for missing.md, got %v\noutput: %q", err, out)
		}
	})

	t.Run("dash", func(t *testing.T) {
		out, code, err := runGlow(t, []byte("DASH_STDIN\n"), "-")
		if err != nil || code != 0 {
			t.Fatalf("exit %d: %v\noutput: %q", code, err, out)
		}
		if !strings.Contains(out, "DASH_STDIN") {
			t.Fatalf("expected stdin via -, got %q", out)
		}
	})

	t.Run("no arguments", func(t *testing.T) {
		out, code, err := runGlow(t, []byte("PIPE_STDIN\n"))
		if err != nil || code != 0 {
			t.Fatalf("exit %d: %v\noutput: %q", code, err, out)
		}
		if !strings.Contains(out, "PIPE_STDIN") {
			t.Fatalf("expected piped stdin, got %q", out)
		}
	})
}

// runGlow runs the root command with stdin replaced by a pipe containing
// content (an empty pipe when content is nil) and returns what the command
// wrote, the exit status main would use, and the error from Execute.
func runGlow(t *testing.T, content []byte, args ...string) (string, int, error) {
	t.Helper()

	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStdin := os.Stdin
	os.Stdin = inR

	outR, outW, err := os.Pipe()
	if err != nil {
		os.Stdin = origStdin
		inR.Close()
		t.Fatal(err)
	}
	origStdout := os.Stdout
	os.Stdout = outW

	defer func() {
		os.Stdin = origStdin
		os.Stdout = origStdout
		inR.Close()
		outW.Close()
		outR.Close()
	}()

	if len(content) > 0 {
		if _, err := inW.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}

	rootCmd.SetArgs(append([]string{
		"--images=false",
		"--pager=false",
		"--tui=false",
		"-s", "notty",
		"-w", "80",
	}, args...))
	runErr := rootCmd.Execute()

	if err := outW.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, outR); err != nil {
		t.Fatal(err)
	}

	if runErr != nil {
		return buf.String(), 1, runErr
	}
	return buf.String(), 0, nil
}
