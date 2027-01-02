package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/glow/v3/ui"
	"github.com/caarlos0/env/v11"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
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

func TestConfiguredTUIOptions(t *testing.T) {
	tests := []struct {
		name       string
		config     string
		envTUI     string
		args       []string
		isTerminal bool
		wantPager  bool
		wantTUI    bool
		wantError  bool
	}{
		{
			name:       "configured tui on tty",
			config:     "tui: true",
			isTerminal: true,
			wantTUI:    true,
		},
		{
			name:       "configured tui falls back on non-tty stdout",
			config:     "tui: true",
			isTerminal: false,
			wantTUI:    false,
		},
		{
			name:       "env tui falls back on non-tty stdout",
			envTUI:     "true",
			isTerminal: false,
			wantTUI:    false,
		},
		{
			name:       "explicit tui preserved on non-tty stdout",
			args:       []string{"-t"},
			isTerminal: false,
			wantTUI:    true,
		},
		{
			name:       "explicit short pager overrides configured tui",
			config:     "tui: true",
			args:       []string{"-p"},
			isTerminal: true,
			wantPager:  true,
		},
		{
			name:       "explicit long pager overrides configured tui",
			config:     "tui: true",
			args:       []string{"--pager=true"},
			isTerminal: true,
			wantPager:  true,
		},
		{
			name:       "explicit pager overrides env tui",
			envTUI:     "true",
			args:       []string{"-p"},
			isTerminal: true,
			wantPager:  true,
		},
		{
			name:       "explicitly disabled pager keeps configured tui",
			config:     "tui: true",
			args:       []string{"--pager=false"},
			isTerminal: true,
			wantTUI:    true,
		},
		{
			name:       "explicit pager and tui still conflict",
			args:       []string{"-p", "-t"},
			isTerminal: true,
			wantError:  true,
		},
		{
			name:       "configured pager and tui conflict even on non-tty",
			config:     "pager: true\ntui: true",
			isTerminal: false,
			wantError:  true,
		},
	}

	origIsStdoutTerminal := isStdoutTerminal
	t.Cleanup(func() {
		isStdoutTerminal = origIsStdoutTerminal
	})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GLOW_PAGER", "")
			t.Setenv("GLOW_TUI", tt.envTUI)
			t.Setenv("GLOW_STYLE", "dark")
			t.Setenv("GLOW_WIDTH", "80")

			isStdoutTerminal = func() bool { return tt.isTerminal }

			viper.Reset()
			t.Cleanup(viper.Reset)

			configPath := filepath.Join(t.TempDir(), "glow.yml")
			if err := os.WriteFile(configPath, []byte("style: dark\n"+tt.config+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			viper.SetConfigFile(configPath)
			if err := viper.ReadInConfig(); err != nil {
				t.Fatal(err)
			}
			viper.SetEnvPrefix("GLOW")
			viper.AutomaticEnv()

			cmd := &cobra.Command{Use: "glow"}
			cmd.Flags().BoolP("pager", "p", false, "")
			cmd.Flags().BoolP("tui", "t", false, "")
			cmd.Flags().StringP("style", "s", "auto", "")
			cmd.Flags().UintP("width", "w", 0, "")
			for _, name := range []string{"pager", "tui", "style", "width"} {
				if err := viper.BindPFlag(name, cmd.Flags().Lookup(name)); err != nil {
					t.Fatal(err)
				}
			}

			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatal(err)
			}

			err := validateOptions(cmd)
			if tt.wantError {
				if err == nil || err.Error() != "cannot use both pager and tui" {
					t.Fatalf("expected display mode conflict, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if pager != tt.wantPager || tui != tt.wantTUI {
				t.Errorf("pager=%v, tui=%v; want pager=%v, tui=%v", pager, tui, tt.wantPager, tt.wantTUI)
			}
		})
	}
}

func TestConfiguredTUIPagerHelper(t *testing.T) {
	if os.Getenv("GLOW_TEST_PAGER_HELPER") != "1" {
		return
	}
	b, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	_, _ = os.Stdout.WriteString("PAGER:" + strings.TrimSpace(string(b)) + "\n")
	os.Exit(0)
}

func TestConfiguredTUICLI(t *testing.T) {
	if argsEnv, ok := os.LookupEnv("GLOW_TEST_CLI_ARGS"); ok {
		var args []string
		if err := json.Unmarshal([]byte(argsEnv), &args); err != nil {
			os.Exit(2)
		}
		rootCmd.SetArgs(args)
		if err := rootCmd.Execute(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	const input = "Plain Markdown output"
	docPath := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(docPath, []byte(input+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	pagerCmd := "'" + strings.ReplaceAll(os.Args[0], "'", "'\\''") + "' -test.run=^TestConfiguredTUIPagerHelper$"

	tests := []struct {
		name    string
		args    []string
		stdin   string
		pager   string
		wantOut string
	}{
		{
			name:    "file arg on non-tty stdout falls back to CLI",
			args:    []string{docPath},
			wantOut: input,
		},
		{
			name:    "piped stdin on non-tty stdout falls back to CLI",
			stdin:   input + "\n",
			wantOut: input,
		},
		{
			name:    "explicit pager overrides configured tui",
			args:    []string{"-p", docPath},
			pager:   pagerCmd,
			wantOut: "PAGER:" + input,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(configDir, "glow.yml"), []byte("tui: true\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			argsJSON, err := json.Marshal(tt.args)
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConfiguredTUICLI$")
			cmd.Env = append(os.Environ(),
				"GLOW_TEST_CLI_ARGS="+string(argsJSON),
				"GLOW_TEST_PAGER_HELPER=1",
				"GLOW_CONFIG_HOME="+configDir,
				"GLOW_PAGER=",
				"GLOW_TUI=",
				"PAGER="+tt.pager,
			)
			if tt.stdin != "" {
				cmd.Stdin = strings.NewReader(tt.stdin)
			}

			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("command failed: %v\n%s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != tt.wantOut {
				t.Fatalf("output = %q, want %q", got, tt.wantOut)
			}
		})
	}
}
