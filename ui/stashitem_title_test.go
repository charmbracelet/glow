package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStashItemTitleShowsFilename(t *testing.T) {
	for _, path := range []string{
		"src/this-is-a-long-directory/unique.md",
		"源代码/这是个很长的目录/项目.md",
	} {
		filename := path[strings.LastIndexByte(path, '/')+1:]
		const width = 16
		got := stashItemTitle(path, width)
		if !strings.HasPrefix(got, ellipsis) || !strings.HasSuffix(got, filename) || ansi.StringWidth(got) > width {
			t.Fatalf("stashItemTitle(%q, %d) = %q, want %q visible within the width", path, width, got, filename)
		}
	}
}

func TestStashItemTitlePreservesShortPaths(t *testing.T) {
	path := "repo/README.md"
	if got := stashItemTitle(path, 30); got != path {
		t.Fatalf("got %q, want %q", got, path)
	}
	for _, width := range []int{-2, 0, 1} {
		if got := stashItemTitle(path, width); ansi.StringWidth(got) > max(0, width) {
			t.Fatalf("width %d: got %q which is too wide", width, got)
		}
	}
}
