package utils

import "testing"

func TestSupportsHyperlinksRio(t *testing.T) {
	// Rio sets TERM_PROGRAM=rio (rioterm/src/main.rs).
	if !SupportsHyperlinks([]string{"TERM_PROGRAM=rio"}) {
		t.Error("Rio (TERM_PROGRAM=rio) should be detected as supporting hyperlinks")
	}
}
