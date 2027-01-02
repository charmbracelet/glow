package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/glow/v3/ui"
	"github.com/caarlos0/env/v11"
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

// TestDefaultConfigDoesNotPinWidth checks that the default config leaves
// width unset so glow keeps auto-detecting the terminal width (up to 120).
func TestDefaultConfigDoesNotPinWidth(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(defaultConfig)); err != nil {
		t.Fatalf("defaultConfig is not valid YAML: %v", err)
	}
	if v.IsSet("width") {
		t.Errorf("defaultConfig should not set width, got %d", v.GetUint("width"))
	}
}

// TestSetupConfigUsesGeneratedConfig checks that setupConfig creates the
// default config file and reads it back on the same invocation, and that a
// later invocation reads the existing file.
func TestSetupConfigUsesGeneratedConfig(t *testing.T) {
	dir := t.TempDir()
	oldConfigFile := configFile
	t.Cleanup(func() { configFile = oldConfigFile })

	v := viper.New()
	if err := setupConfig(v, []string{dir}); err != nil {
		t.Fatalf("setupConfig() error = %v", err)
	}

	wantPath := filepath.Join(dir, "glow.yml")
	if got := v.ConfigFileUsed(); got != wantPath {
		t.Errorf("v.ConfigFileUsed() = %q, want %q", got, wantPath)
	}
	if configFile != wantPath {
		t.Errorf("configFile = %q, want %q", configFile, wantPath)
	}
	if got := v.GetUint("width"); got != 0 {
		t.Errorf("v.GetUint(\"width\") = %d, want 0 (auto-detect)", got)
	}

	got, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("reading generated config: %v", err)
	}
	if string(got) != defaultConfig {
		t.Errorf("generated config = %q, want defaultConfig", got)
	}

	v2 := viper.New()
	if err := setupConfig(v2, []string{dir}); err != nil {
		t.Fatalf("second setupConfig() error = %v", err)
	}
	if got := v2.ConfigFileUsed(); got != wantPath {
		t.Errorf("second v.ConfigFileUsed() = %q, want %q", got, wantPath)
	}
}
