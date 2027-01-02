package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIConfigFile(t *testing.T) {
	if os.Getenv("GLOW_TEST_CONFIG_FILE") == "1" {
		rootCmd.SetArgs(os.Args[3:])
		if err := rootCmd.Execute(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	const text = "The quick brown fox jumps over the lazy dog and keeps running down the road.\n"
	dir := t.TempDir()
	writeConfig := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	writeConfig("glow.yml", "width: 72\n")
	custom := writeConfig("custom.yml", "width: 25\n")
	malformed := writeConfig("malformed.yml", "width: [\n")

	run := func(args ...string) (string, error) {
		t.Helper()
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestCLIConfigFile$", "--", "-s", "notty", "--images=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GLOW_TEST_CONFIG_FILE=1", "GLOW_CONFIG_HOME="+dir, "GLOW_TEXT_SIZING=off", "GLOW_WIDTH=", "GLOW_PAGER=false", "GLOW_TUI=false")
		cmd.Stdin = strings.NewReader(text)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	mustRun := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("glow %v: %v\n%s", args, err, out)
		}
		return out
	}

	wide, narrow := mustRun(), mustRun("--width", "25")
	if narrow == wide {
		t.Fatal("test inputs should produce different output widths")
	}
	if got := mustRun("--config", custom); got != narrow {
		t.Errorf("--config ignored configured width:\ngot:\n%s\nwant:\n%s", got, narrow)
	}
	if got := mustRun("--config", custom, "--width", "72"); got != wide {
		t.Errorf("--width did not override --config:\ngot:\n%s\nwant:\n%s", got, wide)
	}
	for _, file := range []string{filepath.Join(dir, "missing.yml"), malformed} {
		if out, err := run("--config", file); err == nil || !strings.Contains(out, file) {
			t.Errorf("expected an error naming the explicit config path %q, got %v: %s", file, err, out)
		}
	}
}
