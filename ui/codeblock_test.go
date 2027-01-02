package ui

import (
	"slices"
	"strings"
	"testing"
)

const blockDoc = "# T\n\n[1]: http://x.y\n\n```sh\nfor i in 1 2; do\n\techo \"$i\"\n\ndone\n```\n~~~~\n```\nnested\n```\n~~~~\n\n- item\n\n  ```yaml\n  a:\n    b: 1\n  ```\n\n- ```\n  on marker\n  ```\n\n> ```go\n> quoted()\n> ```\n\n```\n```\n\n```\nunclosed"

var wantBlocks = []string{
	"for i in 1 2; do\n\techo \"$i\"\n\ndone",
	"```\nnested\n```",
	"a:\n  b: 1",
	"on marker",
	"quoted()",
	"unclosed",
}

func blockTexts(markdown string) []string {
	var got []string
	for _, b := range findCodeBlocks([]byte(markdown)) {
		got = append(got, strings.TrimRight(strings.Join(b.lines, ""), "\n"))
	}
	return got
}

func TestCodeBlocks(t *testing.T) {
	if got := blockTexts(blockDoc); !slices.Equal(got, wantBlocks) {
		t.Fatalf("source: %q", got)
	}
	// Numbering must quote the blocks without changing what they hold.
	numbered := numberCodeBlocks(blockDoc)
	if got := blockTexts(numbered); !slices.Equal(got, wantBlocks) {
		t.Fatalf("numbered: %q\n%s", got, numbered)
	}

	m := navPager(t, blockDoc)
	lines := plainLines(m.content)
	labels := labelLines(lines)
	if len(labels) != len(wantBlocks) {
		t.Fatalf("labels=%v\n%s", labels, strings.Join(lines, "\n"))
	}
	if m = press(m, "}"); m.viewport.YOffset() != labels[0] {
		t.Fatalf("jump: %d", m.viewport.YOffset())
	}
	if m = press(m, typed("y9")...); !strings.Contains(m.statusMessage, "there are 6") {
		t.Fatalf("status=%q", m.statusMessage)
	}
}
