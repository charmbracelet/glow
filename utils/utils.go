// Package utils provides utility functions.
package utils

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"
	"github.com/mitchellh/go-homedir"
)

// RemoveFrontmatter removes the front matter header of a markdown file.
func RemoveFrontmatter(content []byte) []byte {
	if frontmatterBoundaries := detectFrontmatter(content); frontmatterBoundaries[0] == 0 {
		return content[frontmatterBoundaries[1]:]
	}
	return content
}

var yamlPattern = regexp.MustCompile(`(?m)^---\r?\n(\s*\r?\n)?`)

func detectFrontmatter(c []byte) []int {
	if matches := yamlPattern.FindAllIndex(c, 2); len(matches) > 1 {
		return []int{matches[0][0], matches[1][1]}
	}
	return []int{-1, -1}
}

// ExpandPath expands tilde and all environment variables from the given path.
func ExpandPath(path string) string {
	s, err := homedir.Expand(path)
	if err == nil {
		return os.ExpandEnv(s)
	}
	return os.ExpandEnv(path)
}

// WrapCodeBlock wraps a string in a code block with the given language.
func WrapCodeBlock(s, language string) string {
	return "```" + language + "\n" + s + "```"
}

var markdownExtensions = []string{
	".md", ".mdown", ".mkdn", ".mkd", ".markdown",
}

// IsMarkdownFile returns whether the filename has a markdown extension.
func IsMarkdownFile(filename string) bool {
	ext := filepath.Ext(filename)

	if ext == "" {
		// By default, assume it's a markdown file.
		return true
	}

	for _, v := range markdownExtensions {
		if strings.EqualFold(ext, v) {
			return true
		}
	}

	// Has an extension but not markdown
	// so assume this is a code file.
	return false
}

// GlamourStyle returns a glamour.TermRendererOption based on the given style.
func GlamourStyle(style string, isCode bool) glamour.TermRendererOption {
	return func(tr *glamour.TermRenderer) error {
		styleConfig, err := styleConfigFor(style, isCode)
		if err != nil {
			return err
		}
		if !isCode && TextSizingEnabled() {
			AddHeadingSizeMarkers(&styleConfig)
		}
		if err := glamour.WithStyles(styleConfig)(tr); err != nil {
			return fmt.Errorf("glamour: error applying styles: %w", err)
		}
		return nil
	}
}

func styleConfigFor(style string, isCode bool) (ansi.StyleConfig, error) {
	if !isCode {
		if style == "auto" {
			style = styles.DarkStyle
		}
		if cfg, ok := styles.DefaultStyles[style]; ok {
			return *cfg, nil
		}
		return styleConfigFromFile(style)
	}

	// If we are rendering a pure code block, we need to modify the style to
	// remove the indentation.
	switch style {
	case "auto":
		if lipgloss.HasDarkBackground(os.Stdin, os.Stdout) {
			style = styles.DarkStyle
		} else {
			style = styles.LightStyle
		}
	case styles.TokyoNightStyle:
		style = styles.DraculaStyle
	case styles.DarkStyle, styles.LightStyle, styles.PinkStyle,
		styles.NoTTYStyle, styles.DraculaStyle:
	default:
		return styleConfigFromFile(style)
	}

	styleConfig := *styles.DefaultStyles[style]

	var margin uint
	styleConfig.CodeBlock.Margin = &margin

	return styleConfig, nil
}

func styleConfigFromFile(path string) (ansi.StyleConfig, error) {
	jsonBytes, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return ansi.StyleConfig{}, fmt.Errorf("glamour: error reading file: %w", err)
	}

	var styleConfig ansi.StyleConfig
	if err := json.Unmarshal(jsonBytes, &styleConfig); err != nil {
		return ansi.StyleConfig{}, fmt.Errorf("glamour: error parsing style file: %w", err)
	}
	return styleConfig, nil
}

// Values of the hyperlinks setting.
const (
	// HyperlinksAuto uses OSC 8 hyperlinks when SupportsHyperlinks detects a
	// terminal known to support them, or when FORCE_HYPERLINK asks for them.
	HyperlinksAuto = "auto"
	// HyperlinksAlways always renders links as OSC 8 hyperlinks on their
	// text, for terminals the detection cannot see, e.g. inside tmux or
	// screen, which hide the outer terminal.
	HyperlinksAlways = "always"
	// HyperlinksNever always prints the link text followed by its URL.
	HyperlinksNever = "never"
)

// HyperlinksEnabled reports whether links should be rendered as OSC 8
// hyperlinks on their text only, given the hyperlinks setting (auto, always or
// never) and the environment.
func HyperlinksEnabled(setting string, env []string) bool {
	switch setting {
	case HyperlinksAlways:
		return true
	case HyperlinksNever:
		return false
	default:
		return SupportsHyperlinks(env)
	}
}

// SupportsHyperlinks reports whether the terminal is known to support OSC 8
// hyperlinks, based on environment variables.
//
// FORCE_HYPERLINK, when set, overrides the detection as in the
// supports-hyperlinks npm package: 0 disables hyperlinks, any other value
// (including empty) enables them.
func SupportsHyperlinks(env []string) bool {
	lookup := func(key string) (string, bool) {
		for _, e := range env {
			if k, v, ok := strings.Cut(e, "="); ok && k == key {
				return v, true
			}
		}
		return "", false
	}
	get := func(key string) string {
		v, _ := lookup(key)
		return v
	}

	if v, ok := lookup("FORCE_HYPERLINK"); ok {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return err != nil || n != 0
	}

	// Explicit opt-out.
	if get("TERM_PROGRAM") == "Apple_Terminal" {
		return false
	}
	// Terminals known to support OSC 8 hyperlinks.
	switch get("TERM_PROGRAM") {
	case "iTerm.app", "WezTerm", "kitty", "alacritty", "Hyper", "ghostty", "vscode", "Tabby", " Rio":
		return true
	}
	if get("WT_SESSION") != "" { // Windows Terminal
		return true
	}
	if get("KONSOLE_VERSION") != "" { // Konsole
		return true
	}
	if get("VTE_VERSION") != "" { // GNOME Terminal, Tilix, etc.
		return true
	}
	if get("TERM") == "xterm-kitty" {
		return true
	}
	return false
}
