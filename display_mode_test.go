package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDisabledDisplayMode(t *testing.T) {
	if mode := os.Getenv("GLOW_TEST_DISABLED_MODE"); mode != "" {
		rootCmd.SetArgs([]string{"--" + mode + "=false"})
		if err := rootCmd.Execute(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	for _, mode := range []string{"pager", "tui"} {
		t.Run(mode, func(t *testing.T) {
			configDir := t.TempDir()
			config := mode + ": true\n"
			if err := os.WriteFile(filepath.Join(configDir, "glow.yml"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDisabledDisplayMode$")
			cmd.Env = append(os.Environ(),
				"GLOW_TEST_DISABLED_MODE="+mode,
				"GLOW_CONFIG_HOME="+configDir,
				"GLOW_PAGER=",
				"GLOW_TUI=",
				"PAGER="+filepath.Join(configDir, "missing-pager"),
			)
			const input = "Plain Markdown output"
			cmd.Stdin = strings.NewReader(input)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("disabling %s failed: %v\n%s", mode, err, out)
			}
			if got := strings.TrimSpace(string(out)); got != input {
				t.Fatalf("output = %q, want %q", got, input)
			}
		})
	}
}
