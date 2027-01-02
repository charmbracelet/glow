package utils

import (
	"bytes"
	"testing"
)

func TestRemoveFrontmatterOpeningMarker(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"", ""},
		{"--", "--"},
		{"# Heading\n---\nbody\n---\n", "# Heading\n---\nbody\n---\n"},
		{"---\ntitle: Test\n---\n\nbody", "body"},
		{"---\r\ntitle: Test\r\n---\r\nbody", "body"},
		{"---\nbody", "---\nbody"},
	} {
		if got := string(RemoveFrontmatter([]byte(tc.input))); got != tc.want {
			t.Errorf("RemoveFrontmatter(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func BenchmarkRemoveFrontmatter(b *testing.B) {
	body := bytes.Repeat([]byte("## Usage\n\nRun the following command to build the project.\n\n    go build ./...\n\n"), 100)
	for _, tc := range []struct {
		name string
		doc  []byte
	}{
		{"markdown", body},
		{"with_header", append([]byte("---\ntitle: Example\n---\n"), body...)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				RemoveFrontmatter(tc.doc)
			}
		})
	}
}
