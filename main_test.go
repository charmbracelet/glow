package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pipeStdin replaces os.Stdin with a pipe that holds content for the
// duration of the test.
func pipeStdin(t *testing.T, content string) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = old
		_ = r.Close()
	})
}

// captureStdout runs fn with os.Stdout replaced by a pipe and returns
// everything fn wrote to it.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	old := os.Stdout
	os.Stdout = w

	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()

	fn()

	os.Stdout = old
	_ = w.Close()
	out := <-done
	_ = r.Close()

	return out
}

// resetCLIOptions puts the globals executeCLI reads into a known,
// non-interactive state, so these tests do not depend on the order in which
// tests run.
func resetCLIOptions(t *testing.T) {
	t.Helper()

	pager, tui, images = false, false, false
	style = "notty"
	width = 80
	for _, name := range []string{"pager", "tui"} {
		if f := rootCmd.Flags().Lookup(name); f != nil {
			f.Changed = false
		}
	}
}

// A file passed on the command line is rendered even when stdin is a pipe
// that holds different markdown.
func TestExecuteRendersFileArgumentWhenStdinIsPiped(t *testing.T) {
	resetCLIOptions(t)

	file := filepath.Join(t.TempDir(), "requested.md")
	if err := os.WriteFile(file, []byte("# Requested document\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pipeStdin(t, "# Other document\n")

	var err error
	out := captureStdout(t, func() {
		err = execute(rootCmd, []string{file})
	})

	if err != nil {
		t.Fatalf("execute returned an error: %v", err)
	}
	if !strings.Contains(out, "Requested document") {
		t.Errorf("expected the requested file to be rendered, got %q", out)
	}
	if strings.Contains(out, "Other document") {
		t.Errorf("piped stdin was rendered instead of the requested file: %q", out)
	}
}

// A missing file is an error even when stdin is an empty pipe.
func TestExecuteFailsForMissingFileWhenStdinIsPiped(t *testing.T) {
	resetCLIOptions(t)

	missing := filepath.Join(t.TempDir(), "missing.md")
	pipeStdin(t, "")

	var err error
	out := captureStdout(t, func() {
		err = execute(rootCmd, []string{missing})
	})

	if err == nil {
		t.Fatal("expected an error for a missing file")
	}
	if out != "" {
		t.Errorf("expected no output for a missing file, got %q", out)
	}
}

// An explicit - keeps reading from stdin.
func TestExecuteReadsStdinForDashArgument(t *testing.T) {
	resetCLIOptions(t)
	pipeStdin(t, "# Piped document\n")

	var err error
	out := captureStdout(t, func() {
		err = execute(rootCmd, []string{"-"})
	})

	if err != nil {
		t.Fatalf("execute returned an error: %v", err)
	}
	if !strings.Contains(out, "Piped document") {
		t.Errorf("expected stdin to be rendered for -, got %q", out)
	}
}

// Without a source argument, piped stdin is still the implicit source.
func TestExecuteReadsImplicitStdinWithoutArguments(t *testing.T) {
	resetCLIOptions(t)
	pipeStdin(t, "# Piped document\n")

	var err error
	out := captureStdout(t, func() {
		err = execute(rootCmd, nil)
	})

	if err != nil {
		t.Fatalf("execute returned an error: %v", err)
	}
	if !strings.Contains(out, "Piped document") {
		t.Errorf("expected stdin to be rendered without arguments, got %q", out)
	}
}
