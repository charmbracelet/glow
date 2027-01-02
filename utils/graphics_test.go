package utils

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"charm.land/glamour/v2/ansi"
)

func TestProtocolFromEnvironment(t *testing.T) {
	// Clear the variables the detection looks at so tests don't depend on
	// the environment they run in.
	clearEnv := func(env map[string]string) {
		for _, k := range []string{"TERM", "TERM_PROGRAM", "KITTY_WINDOW_ID", "GHOSTTY_RESOURCES_DIR"} {
			if _, ok := env[k]; !ok {
				t.Setenv(k, "")
			}
		}
	}

	tests := []struct {
		name     string
		env      map[string]string
		protocol ansi.ImageProtocol
		known    bool
	}{
		{
			name:     "kitty via KITTY_WINDOW_ID",
			env:      map[string]string{"KITTY_WINDOW_ID": "1"},
			protocol: ansi.ImageProtocolKitty,
			known:    true,
		},
		{
			name:     "kitty via TERM",
			env:      map[string]string{"TERM": "xterm-kitty"},
			protocol: ansi.ImageProtocolKitty,
			known:    true,
		},
		{
			name:     "ghostty via TERM",
			env:      map[string]string{"TERM": "ghostty"},
			protocol: ansi.ImageProtocolKitty,
			known:    true,
		},
		{
			name:     "wezterm via TERM_PROGRAM",
			env:      map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "WezTerm"},
			protocol: ansi.ImageProtocolKitty,
			known:    true,
		},
		{
			name:     "foot",
			env:      map[string]string{"TERM": "foot-extra"},
			protocol: ansi.ImageProtocolSixel,
			known:    true,
		},
		{
			name:     "unknown terminal",
			env:      map[string]string{"TERM": "xterm-256color"},
			protocol: ansi.ImageProtocolNone,
			known:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(tc.env)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			protocol, known := protocolFromEnvironment()
			if protocol != tc.protocol {
				t.Errorf("expected protocol %v, got %v", tc.protocol, protocol)
			}
			if known != tc.known {
				t.Errorf("expected known %v, got %v", tc.known, known)
			}
		})
	}
}

func TestParseQueryResponse(t *testing.T) {
	tests := []struct {
		name     string
		resp     string
		hasKitty bool
		hasSixel bool
	}{
		{
			name:     "kitty",
			resp:     "\x1b_Gi=31;OK\x1b\\\x1b[?62;c",
			hasKitty: true,
		},
		{
			name:     "kitty with other ids",
			resp:     "\x1b_Gi=1;OK\x1b\\\x1b_Gi=31;OK\x1b\\\x1b[?62;c",
			hasKitty: true,
		},
		{
			name:     "sixel only",
			resp:     "\x1b[?62;4;6;9;15;16;17;18;21c",
			hasSixel: true,
		},
		{
			name: "no graphics support",
			resp: "\x1b[?1;2c",
		},
		{
			name: "kitty error response",
			resp: "\x1b_Gi=31;EN\x1b\\\x1b[?62;c",
		},
		{
			name:     "sixel before kitty",
			resp:     "\x1b[?62;4c\x1b_Gi=31;OK\x1b\\",
			hasKitty: true,
			hasSixel: true,
		},
		{
			name:     "sixel with trailing bytes",
			resp:     "\x1b[?62;4c\r\n",
			hasSixel: true,
		},
		{
			name:     "kitty with extra options",
			resp:     "\x1b_Ga=q,i=31;OK\x1b\\\x1b[?62;c",
			hasKitty: true,
		},
		{
			name: "kitty query id prefix mismatch",
			resp: "\x1b_Gi=310;OK\x1b\\\x1b[?62;c",
		},
		{
			name: "plain text without escape sequences",
			resp: "i=31;OK 4c",
		},
		{
			name: "non-DA1 CSI private sequence",
			resp: "\x1b[?2004h;4c",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hasKitty, hasSixel := parseQueryResponse(tc.resp)
			if hasKitty != tc.hasKitty {
				t.Errorf("expected kitty %v, got %v", tc.hasKitty, hasKitty)
			}
			if hasSixel != tc.hasSixel {
				t.Errorf("expected sixel %v, got %v", tc.hasSixel, hasSixel)
			}
		})
	}
}

func TestHasDA1Response(t *testing.T) {
	if !hasDA1Response([]byte("\x1b[?62;4c")) {
		t.Error("expected DA1 response to be detected")
	}
	if hasDA1Response([]byte("\x1b_Gi=31;OK\x1b\\")) {
		t.Error("expected no DA1 response to be detected")
	}
	if hasDA1Response([]byte("garbage")) {
		t.Error("expected no DA1 response to be detected")
	}
}

func TestFileBaseURL(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		// Windows-style absolute paths resolve the same everywhere.
		{"C:/Users/x/test.md", "file:///C:/Users/x/"},
	}
	// Unix-style absolute paths are absolute only on Unix; on Windows they
	// resolve against the current drive.
	if runtime.GOOS != "windows" {
		tests = append(tests, struct {
			path string
			want string
		}{"/tmp/docs/test.md", "file:///tmp/docs/"})
	}

	for _, tc := range tests {
		if got := FileBaseURL(tc.path); got != tc.want {
			t.Errorf("FileBaseURL(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}

	// Relative paths resolve against the working directory. The expected
	// URL is built from os.Getwd, since the working directory is only
	// known at runtime, and may differ from the temp dir path on platforms
	// with symlinked temporary directories, like macOS.
	dir := t.TempDir()
	t.Chdir(dir)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	// Build the expected URL the same way FileBaseURL does: the path is
	// slash-separated, and drive-letter paths get a leading slash.
	want := fileURL(wd) + "/"
	for _, path := range []string{"", "test.md", "./test.md", "sub/../test.md"} {
		if got := FileBaseURL(path); got != want {
			t.Errorf("FileBaseURL(%q) = %q, want %q", path, got, want)
		}
	}

	want = fileURL(filepath.Join(wd, "img")) + "/"
	for _, path := range []string{"sub/../img/test.md"} {
		if got := FileBaseURL(path); got != want {
			t.Errorf("FileBaseURL(%q) = %q, want %q", path, got, want)
		}
	}

	want = fileURL(filepath.Join(wd, "..", "img")) + "/"
	for _, path := range []string{"../img/test.md"} {
		if got := FileBaseURL(path); got != want {
			t.Errorf("FileBaseURL(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestGraphicsQuery(t *testing.T) {
	q := graphicsQuery()
	if want := "\x1b_Gf=24,i=31,s=1,v=1,a=q;AAAA\x1b\\"; q != want+"\x1b[c" {
		t.Errorf("unexpected query %q", q)
	}
}

// fileURL returns the file URL of a slash-separated path, adding the leading
// slash that drive-letter paths need (see FileBaseURL).
func fileURL(path string) string {
	s := filepath.ToSlash(path)
	if isWindowsDrivePath(s) {
		s = "/" + s
	}
	return (&url.URL{Scheme: "file", Path: s}).String()
}
