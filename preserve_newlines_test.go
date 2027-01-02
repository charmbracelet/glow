package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

func renderWithFlags(t *testing.T, args ...string) string {
	t.Helper()
	resetFlags := func() {
		rootCmd.Flags().VisitAll(func(f *pflag.Flag) {
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		})
	}
	resetFlags()
	t.Cleanup(resetFlags)

	if err := rootCmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	if err := validateOptions(rootCmd); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	src := &source{
		reader: io.NopCloser(strings.NewReader("one\ntwo\n")),
		URL:    "test.md",
	}
	if err := executeCLI(rootCmd, src, &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestPreserveNewLinesDefault(t *testing.T) {
	got := renderWithFlags(t, "--style=notty", "--width=80")
	if strings.Contains(got, "one two") {
		t.Errorf("expected line breaks to be kept, got %q", got)
	}
}
func TestPreserveNewLinesTrue(t *testing.T) {
	got := renderWithFlags(t, "--style=notty", "--width=80", "-n")
	if strings.Contains(got, "one two") {
		t.Errorf("expected line breaks to be kept, got %q", got)
	}
}
func TestPreserveNewLinesFalse(t *testing.T) {
	got := renderWithFlags(t, "--style=notty", "--width=80", "--preserve-new-lines=false")
	if !strings.Contains(got, "one two") {
		t.Errorf("expected line to be joined, got %q", got)
	}
}
